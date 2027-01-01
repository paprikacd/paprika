package apiserver

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/controller/pipelines"
	"github.com/benebsworth/paprika/internal/engine"
)

// convertArtifactToArtifactRef maps a pipelines Artifact CR to the protobuf
// ArtifactRef. When cm is non-nil the configmap resolved key is used to build
// the resolved reference; otherwise the reference omits the key.
func convertArtifactToArtifactRef(a *pipelinesv1alpha1.Artifact, cm *corev1.ConfigMap) *paprikav1.ArtifactRef {
	phase, failedReason := artifactPhaseAndReason(a)
	return &paprikav1.ArtifactRef{
		Name:              a.Name,
		Path:              artifactPath(a),
		Kind:              a.Spec.Type,
		Reference:         a.Spec.Reference,
		ResolvedReference: artifactResolvedReference(a, cm),
		Digest:            artifactDigest(a),
		Phase:             phase,
		ProducingStep:     a.Spec.Provenance.Step,
		CreatedAt:         a.CreationTimestamp.Unix(),
		FailedReason:      failedReason,
	}
}

// artifactPath reconstructs the declared artifact path as "<type>://<reference>".
func artifactPath(a *pipelinesv1alpha1.Artifact) string {
	if a.Spec.Type == "" || a.Spec.Reference == "" {
		return ""
	}
	return a.Spec.Type + "://" + a.Spec.Reference
}

// artifactResolvedReference builds a best-effort resolved reference per the
// CRD-to-protobuf mapping: configmap references include the resolved key when a
// ConfigMap is available; oci references append the resolved digest when present.
func artifactResolvedReference(a *pipelinesv1alpha1.Artifact, cm *corev1.ConfigMap) string {
	switch a.Spec.Type {
	case "configmap":
		name, key, err := pipelines.ParseConfigMapReference(a.Spec.Reference)
		if err != nil {
			return ""
		}
		resolvedKey := key
		if cm != nil {
			if rk, err := pipelines.ResolveConfigMapKey(cm, key); err == nil {
				resolvedKey = rk
			}
		}
		ref := "configmap://" + a.Namespace + "/" + name
		if resolvedKey != "" {
			ref += "/" + resolvedKey
		}
		return ref
	case "oci":
		ref := "oci://" + a.Spec.Reference
		if a.Status.ResolvedDigest != "" {
			ref += "@" + a.Status.ResolvedDigest
		}
		return ref
	default:
		return ""
	}
}

// artifactDigest prefers the controller-resolved digest and falls back to the
// digest declared in the artifact spec.
func artifactDigest(a *pipelinesv1alpha1.Artifact) string {
	if a.Status.ResolvedDigest != "" {
		return a.Status.ResolvedDigest
	}
	return a.Spec.Digest
}

// artifactPhaseAndReason derives the lifecycle phase from the Ready condition.
// When the condition is False the artifact is Failed and the condition Reason
// is surfaced as the failure reason.
func artifactPhaseAndReason(a *pipelinesv1alpha1.Artifact) (phase, reason string) {
	for _, c := range a.Status.Conditions {
		if c.Type != conditionTypeReady {
			continue
		}
		switch c.Status {
		case metav1.ConditionTrue:
			return phaseReady, ""
		case metav1.ConditionFalse:
			return "Failed", c.Reason
		case metav1.ConditionUnknown:
			return "Pending", ""
		default:
			return "Pending", ""
		}
	}
	return "Pending", ""
}

// artifactDownloadURL returns a base64 JSON data URI for configmap artifacts
// when the resolved value fits within configMapDownloadLimit. It returns an
// empty string for oci artifacts or oversized configmap values.
//
// The data URI embeds a JSON object mapping the resolved ConfigMap key to its
// string value, e.g. data:application/json;base64,eyJteS1rZXkiOiJteS12YWx1ZSJ9.
// For binaryData keys, the raw bytes are re-encoded as a UTF-8 JSON string when
// valid UTF-8, otherwise as a base64 string.
func artifactDownloadURL(a *pipelinesv1alpha1.Artifact, cm *corev1.ConfigMap) string {
	if a.Spec.Type != "configmap" || cm == nil {
		return ""
	}
	_, key, err := pipelines.ParseConfigMapReference(a.Spec.Reference)
	if err != nil {
		return ""
	}
	resolvedKey, err := pipelines.ResolveConfigMapKey(cm, key)
	if err != nil {
		return ""
	}

	var jsonValue string
	var rawLen int
	if v, ok := cm.Data[resolvedKey]; ok {
		jsonValue = v
		rawLen = len(v)
	} else if raw, ok := cm.BinaryData[resolvedKey]; ok {
		rawLen = len(raw)
		if utf8.Valid(raw) {
			jsonValue = string(raw)
		} else {
			jsonValue = base64.StdEncoding.EncodeToString(raw)
		}
	} else {
		return ""
	}

	if rawLen > configMapDownloadLimit {
		return ""
	}

	data, err := json.Marshal(map[string]string{resolvedKey: jsonValue})
	if err != nil {
		return ""
	}
	return "data:application/json;base64," + base64.StdEncoding.EncodeToString(data)
}

func convertPipeline(p *pipelinesv1alpha1.Pipeline) *paprikav1.Pipeline {
	steps := make([]*paprikav1.Step, 0, len(p.Spec.Steps))
	for _, s := range p.Spec.Steps {
		steps = append(steps, &paprikav1.Step{
			Name:    s.Name,
			Image:   s.Image,
			Script:  s.Script,
			Depends: s.Depends,
		})
	}
	stepStatuses := make([]*paprikav1.StepStatus, 0, len(p.Status.StepStatuses))
	for _, s := range p.Status.StepStatuses {
		ss := &paprikav1.StepStatus{
			Name:  s.Name,
			Phase: string(s.Phase),
		}
		if s.StartedAt != nil {
			ss.StartedAt = ptr(s.StartedAt.Unix())
		}
		if s.CompletedAt != nil {
			ss.CompletedAt = ptr(s.CompletedAt.Unix())
		}
		stepStatuses = append(stepStatuses, ss)
	}
	artifacts := make([]*paprikav1.ArtifactRef, 0, len(p.Status.ArtifactRefs))
	for i := range p.Status.ArtifactRefs {
		artifacts = append(artifacts, convertPipelineArtifactRef(&p.Status.ArtifactRefs[i]))
	}
	return &paprikav1.Pipeline{
		Name:         p.Name,
		Namespace:    p.Namespace,
		CreatedAt:    p.CreationTimestamp.Unix(),
		Steps:        steps,
		MaxParallel:  safeInt32(p.Spec.MaxParallel),
		Phase:        string(p.Status.Phase),
		StepStatuses: stepStatuses,
		Artifacts:    artifacts,
	}
}

// convertPipelineArtifactRef maps a status PipelineArtifactRef to the protobuf
// ArtifactRef. PipelineArtifactRef.Reference stores the full "type://reference"
// path, so it populates both path and reference. failed_reason is not tracked at
// the pipeline-status level and is left empty.
func convertPipelineArtifactRef(ref *pipelinesv1alpha1.PipelineArtifactRef) *paprikav1.ArtifactRef {
	return &paprikav1.ArtifactRef{
		Name:              ref.Name,
		Path:              ref.Reference,
		Kind:              ref.Kind,
		Reference:         ref.Reference,
		ResolvedReference: ref.ResolvedReference,
		Digest:            ref.Digest,
		Phase:             string(ref.Phase),
		ProducingStep:     ref.ProducingStep,
		CreatedAt:         ref.CreatedAt,
	}
}

func convertRelease(r *pipelinesv1alpha1.Release) *paprikav1.Release {
	promos := make([]*paprikav1.Promotion, 0, len(r.Status.PromotionHistory))
	for _, ph := range r.Status.PromotionHistory {
		promos = append(promos, &paprikav1.Promotion{
			Stage:            ph.Stage,
			Result:           ph.Result,
			Timestamp:        ph.Timestamp.Unix(),
			ManifestSnapshot: ph.ManifestSnapshot,
		})
	}
	rel := &paprikav1.Release{
		Name:                     r.Name,
		Namespace:                r.Namespace,
		CreatedAt:                r.CreationTimestamp.Unix(),
		Pipeline:                 r.Spec.Pipeline,
		Target:                   r.Spec.Target,
		Phase:                    string(r.Status.Phase),
		CurrentStage:             r.Status.CurrentStage,
		PromotionHistory:         promos,
		Application:              r.Labels[engine.ApplicationNameLabelKey],
		RolledBackTo:             r.Status.RolledBackTo,
		ObservedGeneration:       r.Status.ObservedGeneration,
		Conditions:               convertConditions(r.Status.Conditions),
		RenderedManifestSnapshot: r.Status.RenderedManifestSnapshot,
		CanaryWeight:             safeInt32(r.Status.CanaryWeight),
		CanaryStepIndex:          safeInt32(r.Status.CanaryStepIndex),
		RolloutRef:               r.Status.RolloutRef,
		HookStatuses:             convertHookStatuses(r.Status.HookStatuses),
	}
	if r.Status.CanaryStepStartedAt != nil {
		rel.CanaryStepStartedAt = r.Status.CanaryStepStartedAt.Unix()
	}
	if r.Spec.ManifestSource != nil {
		rel.ManifestSource = &paprikav1.ManifestSource{
			ConfigMapRef: r.Spec.ManifestSource.ConfigMapRef,
		}
	}
	for _, check := range r.Spec.Verify {
		rel.VerificationChecks = append(rel.VerificationChecks, &paprikav1.VerificationCheck{
			Type: check.Type, Endpoint: healthEndpoint(check.Endpoint), TimeoutSeconds: safeInt32(check.Timeout),
		})
	}
	rel.PolicyResults = make([]*paprikav1.PolicyResult, 0, len(r.Status.PolicyResults))
	for _, pr := range r.Status.PolicyResults {
		rel.PolicyResults = append(rel.PolicyResults, &paprikav1.PolicyResult{
			Name:     pr.Name,
			Severity: pr.Severity,
			Action:   pr.Action,
			Passed:   pr.Passed,
			Message:  pr.Message,
		})
	}
	return rel
}

func convertHookStatuses(statuses []pipelinesv1alpha1.HookStatus) []*paprikav1.HookStatus {
	out := make([]*paprikav1.HookStatus, 0, len(statuses))
	for _, h := range statuses {
		converted := &paprikav1.HookStatus{
			Kind:      h.Kind,
			Name:      h.Name,
			Namespace: h.Namespace,
			Phase:     h.Phase,
			Status:    h.Status,
			Message:   h.Message,
			SyncWave:  h.SyncWave,
		}
		if h.StartedAt != nil {
			converted.StartedAt = h.StartedAt.Unix()
		}
		if h.CompletedAt != nil {
			converted.CompletedAt = h.CompletedAt.Unix()
		}
		out = append(out, converted)
	}
	return out
}

const (
	phaseReady         = "Ready"
	conditionTypeReady = "Ready"

	pipelineAPIVersion = "pipelines.paprika.io/v1alpha1"
	pipelineKind       = "Pipeline"

	// configMapDownloadLimit bounds the raw ConfigMap value size (256 KiB) for
	// which GetArtifact populates a download_url. Larger values are served out
	// of band to avoid bloating API responses.
	configMapDownloadLimit = 256 * 1024
)

func convertStage(st *pipelinesv1alpha1.Stage) *paprikav1.Stage {
	phase := "Pending"
	if st.Status.LastPromotion != nil {
		phase = phaseReady
	}
	return &paprikav1.Stage{
		Name:      st.Name,
		Namespace: st.Namespace,
		CreatedAt: st.CreationTimestamp.Unix(),
		Ring:      safeInt32(st.Spec.Ring),
		StageName: st.Spec.Name,
		Phase:     phase,
	}
}

func convertConditions(conds []metav1.Condition) []*paprikav1.Condition {
	out := make([]*paprikav1.Condition, 0, len(conds))
	for _, c := range conds {
		out = append(out, &paprikav1.Condition{
			Type:               c.Type,
			Status:             string(c.Status),
			ObservedGeneration: c.ObservedGeneration,
			LastTransitionTime: c.LastTransitionTime.Format(time.RFC3339),
			Reason:             c.Reason,
			Message:            c.Message,
		})
	}
	return out
}

func convertApplication(a *pipelinesv1alpha1.Application) *paprikav1.Application {
	stages := make([]*paprikav1.ApplicationStage, 0, len(a.Status.Stages))
	for _, s := range a.Status.Stages {
		stages = append(stages, &paprikav1.ApplicationStage{
			Name:     s.Name,
			Ring:     safeInt32(s.Ring),
			Phase:    s.Phase,
			Release:  s.Release,
			Revision: s.Revision,
		})
	}
	var source *paprikav1.ApplicationSource
	if a.Spec.Source.Type != "" {
		source = &paprikav1.ApplicationSource{
			Type:         a.Spec.Source.Type,
			RepoUrl:      a.Spec.Source.RepoURL,
			Revision:     a.Spec.Source.Revision,
			Path:         a.Spec.Source.Path,
			Bucket:       a.Spec.Source.Bucket,
			Key:          a.Spec.Source.Key,
			Region:       a.Spec.Source.Region,
			Endpoint:     a.Spec.Source.Endpoint,
			SecretRef:    a.Spec.Source.SecretRef,
			PollInterval: a.Spec.Source.PollInterval,
			Chart: &paprikav1.ChartRef{
				Repo:    a.Spec.Source.Chart.Repo,
				Name:    a.Spec.Source.Chart.Name,
				Version: a.Spec.Source.Chart.Version,
				Path:    a.Spec.Source.Chart.Path,
			},
		}
		if a.Spec.Source.Inline != nil {
			source.Inline = &paprikav1.InlineSource{
				ConfigMapRef: a.Spec.Source.Inline.ConfigMapRef,
			}
		}
		if a.Spec.Source.OCI != nil {
			source.Oci = &paprikav1.OCISource{
				Url:       a.Spec.Source.OCI.URL,
				Tag:       a.Spec.Source.OCI.Tag,
				Insecure:  a.Spec.Source.OCI.Insecure,
				SecretRef: a.Spec.Source.OCI.SecretRef,
			}
		}
	}
	return &paprikav1.Application{
		Name:                   a.Name,
		Namespace:              a.Namespace,
		Project:                a.Spec.Project,
		Phase:                  string(a.Status.Phase),
		CurrentStage:           a.Status.CurrentStage,
		Revision:               a.Status.Revision,
		Synced:                 a.Status.Synced,
		TemplateRef:            a.Status.TemplateRef,
		PipelineRef:            a.Status.PipelineRef,
		ReleaseRef:             a.Status.ReleaseRef,
		Stages:                 stages,
		Source:                 source,
		Strategy:               string(a.Spec.Strategy),
		SyncPolicy:             string(a.Spec.SyncPolicy),
		Parameters:             a.Spec.Parameters,
		SourceHash:             a.Status.SourceHash,
		SourceRevision:         a.Status.SourceRevision,
		AppliedRevision:        a.Status.AppliedRevision,
		AppliedParameters:      a.Status.AppliedParameters,
		LastReleaseError:       a.Status.LastReleaseError,
		Health:                 string(a.Status.Health),
		HealthChecks:           convertApplicationHealthChecks(a, time.Now()),
		HealthCheckDefinitions: convertHealthCheckDefinitions(a.Spec.HealthChecks),
		Operations:             convertOperations(a.Spec.Operations),
		OperationalMetadata:    convertOperationalMetadata(a.Spec.Operations),
		Resources:              convertResourceSyncs(a.Status.Resources),
		ResourceHealth:         convertResourceHealth(a.Status.ResourceHealth),
		OutOfSync:              safeInt32(a.Status.OutOfSync),
		PrunedResources:        safeInt32(a.Status.PrunedResources),
		Gates:                  convertGateStatuses(a.Status.Gates),
		Conditions:             convertConditions(a.Status.Conditions),
		AnalysisResults:        convertAnalysisResults(a.Status.AnalysisResults),
	}
}

func convertGateStatuses(statuses []pipelinesv1alpha1.GateStatus) []*paprikav1.GateStatus {
	out := make([]*paprikav1.GateStatus, 0, len(statuses))
	for i := range statuses {
		s := &statuses[i]
		out = append(out, &paprikav1.GateStatus{
			Name:       s.Name,
			Stage:      s.Stage,
			Type:       s.Type,
			Status:     s.Status,
			ApprovedBy: s.ApprovedBy,
			Message:    s.Message,
		})
	}
	return out
}

func convertApplicationSet(set *pipelinesv1alpha1.ApplicationSet) *paprikav1.ApplicationSet {
	phase := "NotReady"
	for _, c := range set.Status.Conditions {
		if c.Type == conditionTypeReady {
			if c.Status == "True" {
				phase = phaseReady
			}
			break
		}
	}
	out := &paprikav1.ApplicationSet{
		Name:         set.Name,
		Namespace:    set.Namespace,
		Applications: safeInt32(set.Status.Applications),
		Phase:        phase,
	}
	if p := set.Status.RollingSync; p != nil {
		out.RollingSync = &paprikav1.RollingSyncProgress{
			Step:       safeInt32(p.Step),
			Pending:    p.Pending,
			WaitingFor: p.WaitingFor,
		}
	}
	return out
}

func convertResourceSyncs(syncs []pipelinesv1alpha1.ResourceSync) []*paprikav1.ResourceSync {
	out := make([]*paprikav1.ResourceSync, 0, len(syncs))
	for _, s := range syncs {
		out = append(out, &paprikav1.ResourceSync{
			Kind:      s.Kind,
			Name:      s.Name,
			Namespace: s.Namespace,
			Status:    s.Status,
		})
	}
	return out
}

func convertResourceHealth(healths []pipelinesv1alpha1.ResourceHealth) []*paprikav1.ResourceHealth {
	out := make([]*paprikav1.ResourceHealth, 0, len(healths))
	for _, h := range healths {
		out = append(out, &paprikav1.ResourceHealth{
			Kind:      h.Kind,
			Name:      h.Name,
			Namespace: h.Namespace,
			Health:    h.Health,
			Message:   h.Message,
		})
	}
	return out
}

func convertAnalysisResults(results []pipelinesv1alpha1.AnalysisResult) []*paprikav1.AnalysisResult {
	out := make([]*paprikav1.AnalysisResult, 0, len(results))
	for _, r := range results {
		checkedAt := ""
		if r.CheckedAt != nil {
			checkedAt = r.CheckedAt.Format(time.RFC3339)
		}
		out = append(out, &paprikav1.AnalysisResult{
			Name:      r.Name,
			Phase:     string(r.Phase),
			Passed:    r.Passed,
			Message:   r.Message,
			CheckedAt: checkedAt,
		})
	}
	return out
}

func convertAnalysisRun(run *pipelinesv1alpha1.AnalysisRun) *paprikav1.AnalysisRun {
	out := &paprikav1.AnalysisRun{
		Name:               run.Name,
		Namespace:          run.Namespace,
		TemplateRef:        run.Spec.TemplateRef,
		ApplicationRef:     run.Spec.ApplicationRef,
		Args:               run.Spec.Args,
		Phase:              string(run.Status.Phase),
		CyclesExecuted:     safeInt32(run.Status.CyclesExecuted),
		ObservedGeneration: run.Status.ObservedGeneration,
		Results:            convertAnalysisRunResults(run.Status.Results),
		Conditions:         convertConditions(run.Status.Conditions),
	}
	if run.Status.StartedAt != nil {
		out.StartedAt = run.Status.StartedAt.Unix()
	}
	if run.Status.CompletedAt != nil {
		out.CompletedAt = run.Status.CompletedAt.Unix()
	}
	return out
}

func convertAnalysisRunResults(results []pipelinesv1alpha1.AnalysisRunResult) []*paprikav1.AnalysisRunResult {
	out := make([]*paprikav1.AnalysisRunResult, 0, len(results))
	for _, r := range results {
		checkedAt := ""
		if r.CheckedAt != nil {
			checkedAt = r.CheckedAt.Format(time.RFC3339)
		}
		out = append(out, &paprikav1.AnalysisRunResult{
			Name:      r.Name,
			Passed:    r.Passed,
			Message:   r.Message,
			Detail:    r.Detail,
			CheckedAt: checkedAt,
		})
	}
	return out
}

func convertHealthChecks(results []pipelinesv1alpha1.HealthCheckResult) []*paprikav1.HealthCheckResult {
	out := make([]*paprikav1.HealthCheckResult, 0, len(results))
	for i := range results {
		r := &results[i]
		hcr := &paprikav1.HealthCheckResult{
			Name:           r.Name,
			Status:         string(r.Status),
			Message:        r.Message,
			HttpStatusCode: safeInt32(r.HTTPStatusCode),
			HttpBody:       r.HTTPBody,
			Reason:         r.Reason,
			BodyTruncated:  r.BodyTruncated,
			DurationMillis: r.DurationMillis,
		}
		for _, failure := range r.RecentFailures {
			hcr.RecentFailures = append(hcr.RecentFailures, &paprikav1.HealthCheckFailure{
				CheckedAt: failure.CheckedAt.Unix(), Status: string(failure.Status), Reason: failure.Reason,
				Message: failure.Message, HttpStatusCode: safeInt32(failure.HTTPStatusCode),
				DurationMillis: failure.DurationMillis, HttpBody: failure.HTTPBody, BodyTruncated: failure.BodyTruncated,
			})
		}
		if r.CheckedAt != nil {
			hcr.CheckedAt = ptr(r.CheckedAt.Unix())
		}
		out = append(out, hcr)
	}
	return out
}

func ptr[T any](v T) *T {
	return &v
}

func safeInt32(v int) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	if v < math.MinInt32 {
		return math.MinInt32
	}
	return int32(v)
}

func decodeTemplate(sourceType string, data []byte) (*pipelinesv1alpha1.Template, error) {
	if len(data) == 0 {
		return nil, errors.New("empty spec json")
	}
	var spec pipelinesv1alpha1.TemplateSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		return nil, fmt.Errorf("unmarshal spec: %w", err)
	}
	spec.Type = sourceType
	return &pipelinesv1alpha1.Template{Spec: spec}, nil
}

func decodeValues(data []byte) (map[string]string, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var values map[string]string
	if err := json.Unmarshal(data, &values); err != nil {
		return nil, fmt.Errorf("unmarshal values: %w", err)
	}
	return values, nil
}

// healthEndpoint deliberately omits credentials and query/fragment values.
func healthEndpoint(endpoint string) string {
	if endpoint == "" {
		return ""
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "[invalid endpoint]"
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return parsed.String()
}

func convertHealthCheckDefinitions(checks []pipelinesv1alpha1.HealthCheck) []*paprikav1.HealthCheck {
	out := make([]*paprikav1.HealthCheck, 0, len(checks))
	for _, check := range checks {
		converted := &paprikav1.HealthCheck{Name: check.Name, Expression: check.Expression, Interval: check.Interval}
		if check.SLO != nil {
			converted.Slo = &paprikav1.AvailabilitySLO{TargetPercentage: check.SLO.TargetPercentage, Window: check.SLO.Window}
		}
		if probe := check.HTTPProbe; probe != nil {
			converted.HttpProbe = &paprikav1.HTTPProbe{Url: healthEndpoint(probe.URL), Method: probe.Method,
				ExpectedStatus: safeInt32(probe.ExpectedStatus), Timeout: safeInt32(probe.Timeout)}
		}
		out = append(out, converted)
	}
	return out
}
