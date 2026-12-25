package apiserver

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"

	"connectrpc.com/connect"
	"github.com/pmezard/go-difflib/difflib"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	sigsyaml "sigs.k8s.io/yaml"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
)

const (
	severityError       = "error"
	severityWarning     = "warning"
	maxPipelineYAMLSize = 512 * 1024 // 512 KiB
)

type pipelineYAMLMetadata struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type pipelineYAMLDocument struct {
	APIVersion string                         `json:"apiVersion"`
	Kind       string                         `json:"kind"`
	Metadata   pipelineYAMLMetadata           `json:"metadata"`
	Spec       pipelinesv1alpha1.PipelineSpec `json:"spec"`
}

// ValidatePipelineYAML validates a Pipeline-as-Code YAML document (or loads an
// existing Pipeline CR into canonical YAML when yaml is empty and
// load_pipeline_name is set) and computes its topological DAG execution waves.
func (s *PaprikaServer) ValidatePipelineYAML(
	ctx context.Context,
	req *connect.Request[paprikav1.ValidatePipelineYAMLRequest],
) (*connect.Response[paprikav1.ValidatePipelineYAMLResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("request is required"))
	}

	rawYAML := strings.TrimSpace(req.Msg.Yaml)
	defaultNS := strings.TrimSpace(req.Msg.Namespace)
	loadName := strings.TrimSpace(req.Msg.LoadPipelineName)

	if rawYAML == "" && loadName != "" {
		return s.loadAndValidateExistingPipeline(ctx, defaultNS, loadName)
	}
	if rawYAML == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("yaml or load_pipeline_name is required"))
	}
	if len(rawYAML) > maxPipelineYAMLSize {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("pipeline YAML exceeds maximum size"))
	}

	_, resp := parseAndValidatePipelineYAML(rawYAML, defaultNS)
	return connect.NewResponse(resp), nil
}

func (s *PaprikaServer) loadAndValidateExistingPipeline(
	ctx context.Context,
	namespace, name string,
) (*connect.Response[paprikav1.ValidatePipelineYAMLResponse], error) {
	if namespace == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("namespace is required when loading a pipeline"))
	}
	pipeline, err := s.getPipeline(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	normalized, err := renderCanonicalPipelineYAML(pipeline)
	if err != nil {
		return nil, fmt.Errorf("rendering pipeline YAML: %w", err)
	}
	_, resp := parseAndValidatePipelineYAML(normalized, namespace)
	return connect.NewResponse(resp), nil
}

// ApplyPipelineYAML validates a Pipeline YAML manifest, computes a unified diff
// against any existing Pipeline CR, and creates or updates the CR when confirm is true.
func (s *PaprikaServer) ApplyPipelineYAML(
	ctx context.Context,
	req *connect.Request[paprikav1.ApplyPipelineYAMLRequest],
) (*connect.Response[paprikav1.ApplyPipelineYAMLResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("request is required"))
	}
	rawYAML := strings.TrimSpace(req.Msg.Yaml)
	if rawYAML == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("yaml is required"))
	}
	if len(rawYAML) > maxPipelineYAMLSize {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("pipeline YAML exceeds maximum size"))
	}

	desired, validation := parseAndValidatePipelineYAML(rawYAML, strings.TrimSpace(req.Msg.Namespace))
	if !validation.Valid {
		return connect.NewResponse(&paprikav1.ApplyPipelineYAMLResponse{
			Applied:    false,
			DryRun:     !req.Msg.Confirm,
			Action:     "invalid",
			Validation: validation,
		}), nil
	}

	project := resolvePipelineApplyProject(req.Msg.Project, desired)
	if err := s.authorizeNamespaceProject(ctx, desired.Namespace, project, auth.ActionWrite, auth.ResourcePipelines); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}

	applyPipelineProjectLabel(desired, project)
	afterYAML, err := renderCanonicalPipelineYAML(desired)
	if err != nil {
		return nil, fmt.Errorf("rendering proposed pipeline YAML: %w", err)
	}
	validation.NormalizedYaml = afterYAML

	return s.executePipelineYAMLApply(ctx, desired, afterYAML, validation, req.Msg.Confirm)
}

func (s *PaprikaServer) executePipelineYAMLApply(
	ctx context.Context,
	desired *pipelinesv1alpha1.Pipeline,
	afterYAML string,
	validation *paprikav1.ValidatePipelineYAMLResponse,
	confirm bool,
) (*connect.Response[paprikav1.ApplyPipelineYAMLResponse], error) {
	existing, exists, err := s.fetchExistingPipelineForApply(ctx, desired.Namespace, desired.Name)
	if err != nil {
		return nil, err
	}

	action, diff, err := computePipelineApplyPlan(existing, exists, afterYAML, validation)
	if err != nil {
		return nil, err
	}

	if !confirm {
		return connect.NewResponse(&paprikav1.ApplyPipelineYAMLResponse{
			Applied:    false,
			DryRun:     true,
			Action:     action,
			Validation: validation,
			Diff:       diff,
			Pipeline:   convertPipeline(desired),
		}), nil
	}

	appliedObj, err := s.persistPipelineApply(ctx, existing, desired, action)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.ApplyPipelineYAMLResponse{
		Applied:    action != "unchanged",
		DryRun:     false,
		Action:     action,
		Validation: validation,
		Diff:       diff,
		Pipeline:   convertPipeline(appliedObj),
	}), nil
}

func (s *PaprikaServer) fetchExistingPipelineForApply(
	ctx context.Context,
	namespace, name string,
) (*pipelinesv1alpha1.Pipeline, bool, error) {
	var existing pipelinesv1alpha1.Pipeline
	err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &existing)
	if apierrors.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("fetching existing pipeline %s/%s: %w", namespace, name, err)
	}
	if err := s.authorizeLabeledProject(ctx, auth.ActionWrite, auth.ResourcePipelines, &existing); err != nil {
		return nil, false, connect.NewError(connect.CodePermissionDenied, err)
	}
	return &existing, true, nil
}

func computePipelineApplyPlan(
	existing *pipelinesv1alpha1.Pipeline,
	exists bool,
	afterYAML string,
	validation *paprikav1.ValidatePipelineYAMLResponse,
) (action, diff string, err error) {
	if !exists {
		return "create", pipelineUnifiedDiff("", afterYAML), nil
	}
	if existing.Status.Phase != "" {
		validation.Issues = append(validation.Issues, &paprikav1.PipelineValidationIssue{
			Field:    "metadata.name",
			Severity: severityWarning,
			Message: fmt.Sprintf(
				"Existing Pipeline %q already entered phase %s; rename metadata.name to launch a new execution.",
				existing.Name, existing.Status.Phase,
			),
		})
	}
	beforeYAML, err := renderCanonicalPipelineYAML(existing)
	if err != nil {
		return "", "", fmt.Errorf("rendering existing pipeline YAML: %w", err)
	}
	if beforeYAML == afterYAML {
		return "unchanged", "", nil
	}
	return "update", pipelineUnifiedDiff(beforeYAML, afterYAML), nil
}

func (s *PaprikaServer) persistPipelineApply(
	ctx context.Context,
	existing, desired *pipelinesv1alpha1.Pipeline,
	action string,
) (*pipelinesv1alpha1.Pipeline, error) {
	switch action {
	case "unchanged":
		return existing, nil
	case "create":
		if err := s.client.Create(ctx, desired); err != nil {
			return nil, fmt.Errorf("creating pipeline %s/%s: %w", desired.Namespace, desired.Name, err)
		}
		return desired, nil
	default:
		updated := existing.DeepCopy()
		updated.Labels = mergeStringMaps(existing.Labels, desired.Labels)
		updated.Annotations = mergeStringMaps(existing.Annotations, desired.Annotations)
		updated.Spec = desired.Spec
		if err := s.client.Update(ctx, updated); err != nil {
			return nil, fmt.Errorf("updating pipeline %s/%s: %w", updated.Namespace, updated.Name, err)
		}
		return updated, nil
	}
}

func mergeStringMaps(base, overlay map[string]string) map[string]string {
	if len(base) == 0 && len(overlay) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(overlay))
	maps.Copy(out, base)
	maps.Copy(out, overlay)
	return out
}

func resolvePipelineApplyProject(reqProject string, desired *pipelinesv1alpha1.Pipeline) string {
	if p := strings.TrimSpace(reqProject); p != "" {
		return p
	}
	if desired != nil && desired.Labels != nil {
		if p := strings.TrimSpace(desired.Labels[projectLabelKey]); p != "" {
			return p
		}
	}
	return auth.DefaultProjectName
}

func applyPipelineProjectLabel(desired *pipelinesv1alpha1.Pipeline, project string) {
	if desired.Labels == nil {
		desired.Labels = make(map[string]string)
	}
	desired.Labels[projectLabelKey] = project
}

func parseAndValidatePipelineYAML(
	rawYAML, defaultNamespace string,
) (*pipelinesv1alpha1.Pipeline, *paprikav1.ValidatePipelineYAMLResponse) {
	var doc pipelineYAMLDocument
	if err := sigsyaml.UnmarshalStrict([]byte(rawYAML), &doc); err != nil {
		return nil, &paprikav1.ValidatePipelineYAMLResponse{
			Valid: false,
			Issues: []*paprikav1.PipelineValidationIssue{{
				Field:    "yaml",
				Severity: severityError,
				Message:  fmt.Sprintf("invalid YAML: %v", err),
			}},
		}
	}

	issues := validatePipelineDocument(&doc, defaultNamespace)
	pipeline := documentToPipeline(&doc, defaultNamespace)
	waves, dagIssues := resolvePipelineExecutionWaves(pipeline.Spec.Steps, hasDuplicateOrEmptyStepNames(pipeline.Spec.Steps))
	issues = append(issues, dagIssues...)

	valid := !hasErrorIssue(issues)
	normalized, err := renderCanonicalPipelineYAML(pipeline)
	if err != nil {
		normalized = rawYAML
	}

	return pipeline, &paprikav1.ValidatePipelineYAMLResponse{
		Valid:             valid,
		PipelineName:      pipeline.Name,
		PipelineNamespace: pipeline.Namespace,
		MaxParallel:       clampToInt32(pipeline.Spec.MaxParallel),
		Issues:            issues,
		Waves:             waves,
		NormalizedYaml:    normalized,
	}
}

func validatePipelineDocument(doc *pipelineYAMLDocument, defaultNamespace string) []*paprikav1.PipelineValidationIssue {
	var issues []*paprikav1.PipelineValidationIssue
	issues = append(issues, validatePipelineHeaderAndMeta(doc, defaultNamespace)...)
	issues = append(issues, validatePipelineSources(doc.Spec.Sources)...)
	issues = append(issues, validatePipelineSteps(doc.Spec.Steps)...)
	issues = append(issues, validatePipelineTopLevelArtifacts(doc.Spec.Artifacts, doc.Spec.Steps)...)
	if doc.Spec.MaxParallel < 0 {
		issues = append(issues, issueError("spec.maxParallel", "maxParallel must be >= 0"))
	}
	return issues
}

func validatePipelineHeaderAndMeta(doc *pipelineYAMLDocument, defaultNamespace string) []*paprikav1.PipelineValidationIssue {
	var issues []*paprikav1.PipelineValidationIssue
	if doc.APIVersion != "" && !isPipelinesAPIVersion(doc.APIVersion) {
		issues = append(issues, issueError("apiVersion", fmt.Sprintf("expected pipelines.paprika.io/v1 (or v1beta1/v1alpha1), got %q", doc.APIVersion)))
	}
	if doc.Kind != "" && doc.Kind != pipelineKind {
		issues = append(issues, issueError("kind", fmt.Sprintf("expected %q, got %q", pipelineKind, doc.Kind)))
	}

	name := strings.TrimSpace(doc.Metadata.Name)
	if name == "" {
		issues = append(issues, issueError("metadata.name", "metadata.name is required"))
	} else if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
		issues = append(issues, issueError("metadata.name", errs[0]))
	}
	return append(issues, validatePipelineNamespace(strings.TrimSpace(doc.Metadata.Namespace), defaultNamespace)...)
}

func validatePipelineNamespace(yamlNS, defaultNamespace string) []*paprikav1.PipelineValidationIssue {
	if yamlNS != "" && defaultNamespace != "" && yamlNS != defaultNamespace {
		return []*paprikav1.PipelineValidationIssue{
			issueError("metadata.namespace", fmt.Sprintf("metadata.namespace %q does not match target namespace %q", yamlNS, defaultNamespace)),
		}
	}
	resolvedNS := firstNonEmpty(yamlNS, defaultNamespace)
	if resolvedNS == "" {
		return []*paprikav1.PipelineValidationIssue{
			issueError("metadata.namespace", "metadata.namespace or target namespace is required"),
		}
	}
	if errs := validation.IsDNS1123Label(resolvedNS); len(errs) > 0 {
		return []*paprikav1.PipelineValidationIssue{issueError("metadata.namespace", errs[0])}
	}
	return nil
}

func validatePipelineSources(sources []pipelinesv1alpha1.Source) []*paprikav1.PipelineValidationIssue {
	var issues []*paprikav1.PipelineValidationIssue
	for i, src := range sources {
		prefix := fmt.Sprintf("spec.sources[%d]", i)
		if src.Type != "git" {
			issues = append(issues, issueError(prefix+".type", fmt.Sprintf("unsupported source type %q (expected \"git\")", src.Type)))
		}
		if strings.TrimSpace(src.URL) == "" {
			issues = append(issues, issueError(prefix+".url", "source url is required"))
		}
	}
	return issues
}

func validatePipelineSteps(steps []pipelinesv1alpha1.PipelineStep) []*paprikav1.PipelineValidationIssue {
	if len(steps) == 0 {
		return []*paprikav1.PipelineValidationIssue{issueError("spec.steps", "at least one step is required")}
	}
	var issues []*paprikav1.PipelineValidationIssue
	seen := make(map[string]struct{}, len(steps))
	for i := range steps {
		step := &steps[i]
		prefix := fmt.Sprintf("spec.steps[%d]", i)
		name := strings.TrimSpace(step.Name)
		if name == "" {
			issues = append(issues, issueError(prefix+".name", "step name is required"))
		} else if _, dup := seen[name]; dup {
			issues = append(issues, issueError(prefix+".name", fmt.Sprintf("duplicate step name %q", name)))
		} else {
			seen[name] = struct{}{}
		}
		issues = append(issues, validateSinglePipelineStep(prefix, step)...)
	}
	return issues
}

func validateSinglePipelineStep(prefix string, step *pipelinesv1alpha1.PipelineStep) []*paprikav1.PipelineValidationIssue {
	var issues []*paprikav1.PipelineValidationIssue
	if strings.TrimSpace(step.Image) == "" {
		issues = append(issues, issueError(prefix+".image", "container image is required"))
	}
	if strings.TrimSpace(step.Script) == "" {
		issues = append(issues, issueWarning(prefix+".script", "script is empty; container default entrypoint will be used"))
	}
	if step.Timeout < 0 {
		issues = append(issues, issueError(prefix+".timeout", "timeout must be >= 0"))
	}
	if step.Retry < 0 {
		issues = append(issues, issueError(prefix+".retry", "retry must be >= 0"))
	}
	for j, out := range step.Outputs {
		issues = append(issues, validatePipelineOutputField(fmt.Sprintf("%s.outputs[%d]", prefix, j), out)...)
	}
	return issues
}

func validatePipelineTopLevelArtifacts(artifacts []pipelinesv1alpha1.PipelineOutput, steps []pipelinesv1alpha1.PipelineStep) []*paprikav1.PipelineValidationIssue {
	stepNames := make(map[string]struct{}, len(steps))
	for _, st := range steps {
		if st.Name != "" {
			stepNames[st.Name] = struct{}{}
		}
	}
	var issues []*paprikav1.PipelineValidationIssue
	for i, out := range artifacts {
		prefix := fmt.Sprintf("spec.artifacts[%d]", i)
		issues = append(issues, validatePipelineOutputField(prefix, out)...)
		if out.Step != "" {
			if _, ok := stepNames[out.Step]; !ok {
				issues = append(issues, issueError(prefix+".step", fmt.Sprintf("references unknown step %q", out.Step)))
			}
		}
	}
	return issues
}

func validatePipelineOutputField(prefix string, out pipelinesv1alpha1.PipelineOutput) []*paprikav1.PipelineValidationIssue {
	var issues []*paprikav1.PipelineValidationIssue
	if strings.TrimSpace(out.Name) == "" {
		issues = append(issues, issueError(prefix+".name", "artifact output name is required"))
	}
	path := strings.TrimSpace(out.Path)
	if path == "" {
		issues = append(issues, issueError(prefix+".path", "artifact path is required"))
	} else if strings.TrimSpace(out.RepositoryRef) == "" && !strings.HasPrefix(path, "oci://") && !strings.HasPrefix(path, "configmap://") {
		issues = append(issues, issueError(prefix+".path", fmt.Sprintf("unsupported artifact scheme in %q (expected oci:// or configmap://, or set repositoryRef)", path)))
	}
	return issues
}

func hasDuplicateOrEmptyStepNames(steps []pipelinesv1alpha1.PipelineStep) bool {
	if len(steps) == 0 {
		return true
	}
	seen := make(map[string]struct{}, len(steps))
	for _, st := range steps {
		if strings.TrimSpace(st.Name) == "" {
			return true
		}
		if _, dup := seen[st.Name]; dup {
			return true
		}
		seen[st.Name] = struct{}{}
	}
	return false
}

func resolvePipelineExecutionWaves(
	steps []pipelinesv1alpha1.PipelineStep,
	skipDAG bool,
) ([]*paprikav1.PipelineExecutionWave, []*paprikav1.PipelineValidationIssue) {
	if skipDAG {
		return nil, nil
	}
	batches, err := engine.ResolveDAG(steps)
	if err != nil {
		return nil, []*paprikav1.PipelineValidationIssue{
			issueError("spec.steps", err.Error()),
		}
	}
	waves := make([]*paprikav1.PipelineExecutionWave, 0, len(batches))
	for idx, batch := range batches {
		names := make([]string, 0, len(batch))
		for _, st := range batch {
			names = append(names, st.Name)
		}
		sort.Strings(names)
		waves = append(waves, &paprikav1.PipelineExecutionWave{
			WaveIndex: int32(idx + 1),
			StepNames: names,
		})
	}
	return waves, nil
}

func documentToPipeline(doc *pipelineYAMLDocument, defaultNamespace string) *pipelinesv1alpha1.Pipeline {
	return &pipelinesv1alpha1.Pipeline{
		TypeMeta: metav1.TypeMeta{
			APIVersion: pipelineAPIVersion,
			Kind:       pipelineKind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:        strings.TrimSpace(doc.Metadata.Name),
			Namespace:   firstNonEmpty(strings.TrimSpace(doc.Metadata.Namespace), defaultNamespace),
			Labels:      maps.Clone(doc.Metadata.Labels),
			Annotations: maps.Clone(doc.Metadata.Annotations),
		},
		Spec: doc.Spec,
	}
}

func renderCanonicalPipelineYAML(pipeline *pipelinesv1alpha1.Pipeline) (string, error) {
	doc := pipelineYAMLDocument{
		APIVersion: pipelineAPIVersion,
		Kind:       pipelineKind,
		Metadata: pipelineYAMLMetadata{
			Name:        pipeline.Name,
			Namespace:   pipeline.Namespace,
			Labels:      maps.Clone(pipeline.Labels),
			Annotations: maps.Clone(pipeline.Annotations),
		},
		Spec: pipeline.Spec,
	}
	data, err := sigsyaml.Marshal(doc)
	if err != nil {
		return "", fmt.Errorf("marshal canonical pipeline YAML: %w", err)
	}
	return string(data), nil
}

func pipelineUnifiedDiff(before, after string) string {
	diff := difflib.UnifiedDiff{
		A:        difflib.SplitLines(before),
		B:        difflib.SplitLines(after),
		FromFile: "live",
		ToFile:   "proposed",
		Context:  3,
	}
	out, err := difflib.GetUnifiedDiffString(diff)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func hasErrorIssue(issues []*paprikav1.PipelineValidationIssue) bool {
	for _, issue := range issues {
		if issue.Severity == severityError {
			return true
		}
	}
	return false
}

func issueError(field, message string) *paprikav1.PipelineValidationIssue {
	return &paprikav1.PipelineValidationIssue{
		Field:    field,
		Severity: severityError,
		Message:  message,
	}
}

func issueWarning(field, message string) *paprikav1.PipelineValidationIssue {
	return &paprikav1.PipelineValidationIssue{
		Field:    field,
		Severity: severityWarning,
		Message:  message,
	}
}

func clampToInt32(v int) int32 {
	const maxI32 = int(^uint32(0) >> 1)
	if v > maxI32 {
		return int32(maxI32)
	}
	if v < 0 {
		return 0
	}
	return int32(v)
}
