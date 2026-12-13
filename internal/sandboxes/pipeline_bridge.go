package sandboxes

import (
	"errors"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

const (
	// AnnotationStepExecutor selects the opt-in pipeline step backend ("job" default, or "sandbox") (#285).
	AnnotationStepExecutor = "sandboxes.paprika.io/executor"
	// AnnotationSandboxProject sets the AppProject used by opt-in pipeline sandbox steps.
	AnnotationSandboxProject = "sandboxes.paprika.io/project"
	// AnnotationSandboxEgress sets restricted or deny egress for pipeline sandbox steps.
	AnnotationSandboxEgress = "sandboxes.paprika.io/egress-policy"
	// AnnotationSandboxCPU overrides default CPU for pipeline sandbox steps.
	AnnotationSandboxCPU = "sandboxes.paprika.io/cpu"
	// AnnotationSandboxMemory overrides default memory for pipeline sandbox steps.
	AnnotationSandboxMemory = "sandboxes.paprika.io/memory"
)

// PipelineStepPlan captures the opt-in Sandbox and SandboxRun pair for one Pipeline step (#285).
type PipelineStepPlan struct {
	UseSandbox bool
	Sandbox    *sandboxv1alpha1.Sandbox
	Run        *sandboxv1alpha1.SandboxRun
}

// ShouldUseSandboxExecutor reports whether a Pipeline opts into sandbox execution.
// Native Kubernetes Job execution remains the unchanged default when not explicitly opted in (#285).
func ShouldUseSandboxExecutor(p *pipelinesv1alpha1.Pipeline) bool {
	if p == nil || p.Annotations == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(p.Annotations[AnnotationStepExecutor]), "sandbox")
}

// PlanPipelineStepExecution builds deterministic same-namespace Sandbox + SandboxRun objects for an opt-in step (#285).
func PlanPipelineStepExecution(p *pipelinesv1alpha1.Pipeline, step *pipelinesv1alpha1.PipelineStep, executionID string) (PipelineStepPlan, error) {
	if !ShouldUseSandboxExecutor(p) {
		return PipelineStepPlan{UseSandbox: false}, nil
	}
	if step == nil || strings.TrimSpace(step.Name) == "" {
		return PipelineStepPlan{}, errors.New("pipeline step name is required")
	}
	opts, err := parsePipelineSandboxAnnotations(p.Annotations)
	if err != nil {
		return PipelineStepPlan{}, err
	}
	sbName, runName := buildSandboxStepNames(p.Name, step.Name, executionID)
	timeout, maxLifetime := clampStepLifetime(step.Timeout)
	artifactPaths := collectStepArtifactPaths(step.Outputs)
	labels := map[string]string{
		"app.paprika.io/managed-by": "paprika",
		"app.paprika.io/pipeline":   p.Name,
		"app.paprika.io/step":       step.Name,
	}

	sbObj := &sandboxv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: sbName, Namespace: p.Namespace, Labels: labels},
		Spec: sandboxv1alpha1.SandboxSpec{
			ProjectRef: sandboxv1alpha1.LocalResourceName(opts.project),
			Runtime: sandboxv1alpha1.SandboxRuntime{
				Image:  step.Image,
				CPU:    intstr.FromString(opts.cpu),
				Memory: intstr.FromString(opts.mem),
			},
			Lifecycle: &sandboxv1alpha1.SandboxLifecycle{MaxLifetimeSeconds: maxLifetime},
			Network:   &sandboxv1alpha1.SandboxNetwork{EgressPolicy: opts.egress},
			Execution: &sandboxv1alpha1.SandboxExecution{AgentMode: "preferred"},
		},
	}
	runObj := &sandboxv1alpha1.SandboxRun{
		ObjectMeta: metav1.ObjectMeta{Name: runName, Namespace: p.Namespace, Labels: labels},
		Spec: sandboxv1alpha1.SandboxRunSpec{
			SandboxRef:     sandboxv1alpha1.SandboxReference{Name: sandboxv1alpha1.LocalResourceName(sbName)},
			Command:        []string{"/bin/sh", "-c", step.Script},
			TimeoutSeconds: timeout,
			RetryPolicy:    &sandboxv1alpha1.SandboxRunRetryPolicy{MaxAttempts: clampStepAttempts(step.Retry)},
			ArtifactPaths:  artifactPaths,
		},
	}
	return PipelineStepPlan{UseSandbox: true, Sandbox: sbObj, Run: runObj}, nil
}

type pipelineSandboxOptions struct {
	project string
	egress  string
	cpu     string
	mem     string
}

func parsePipelineSandboxAnnotations(ann map[string]string) (pipelineSandboxOptions, error) {
	project := strings.TrimSpace(ann[AnnotationSandboxProject])
	if project == "" {
		return pipelineSandboxOptions{}, fmt.Errorf("annotation %s is required when sandbox executor is enabled", AnnotationSandboxProject)
	}
	opts := pipelineSandboxOptions{
		project: project,
		egress:  strings.TrimSpace(ann[AnnotationSandboxEgress]),
		cpu:     strings.TrimSpace(ann[AnnotationSandboxCPU]),
		mem:     strings.TrimSpace(ann[AnnotationSandboxMemory]),
	}
	if opts.egress == "" {
		opts.egress = "restricted"
	}
	if opts.cpu == "" {
		opts.cpu = "1"
	}
	if opts.mem == "" {
		opts.mem = "1Gi"
	}
	return opts, nil
}

func buildSandboxStepNames(pipelineName, stepName, executionID string) (sbName, runName string) {
	sbName = fmt.Sprintf("%s-%s-%s", sanitizeLabelSegment(pipelineName), sanitizeLabelSegment(stepName), sanitizeLabelSegment(executionID))
	if len(sbName) > 63 {
		sbName = strings.TrimRight(sbName[:63], "-")
	}
	runName = sbName + "-run"
	if len(runName) > 63 {
		runName = strings.TrimRight(runName[:59], "-") + "-run"
	}
	return sbName, runName
}

func clampStepLifetime(timeoutSec int) (timeout, maxLifetime int32) {
	if timeoutSec <= 0 {
		timeoutSec = 600
	}
	if timeoutSec > 86400 {
		timeoutSec = 86400
	}
	timeout = int32(timeoutSec)
	maxLifetime = timeout + 300
	if maxLifetime > 86400 {
		maxLifetime = 86400
	}
	return timeout, maxLifetime
}

func clampStepAttempts(retry int) int32 {
	if retry <= 0 {
		return 1
	}
	if retry >= 2 {
		return 3
	}
	return int32(retry + 1)
}

func collectStepArtifactPaths(outputs []pipelinesv1alpha1.PipelineOutput) []string {
	artifactPaths := make([]string, 0, len(outputs))
	for _, out := range outputs {
		if strings.HasPrefix(out.Path, "/") {
			artifactPaths = append(artifactPaths, out.Path)
		}
	}
	return artifactPaths
}

// MapRunToStepStatus translates a SandboxRun status back into a Pipeline StepStatus and PipelineArtifactRefs (#285).
// RunUnknown is conservatively surfaced as StepFailed with an explicit non-replayed log reference.
func MapRunToStepStatus(stepName string, run *sandboxv1alpha1.SandboxRun) (pipelinesv1alpha1.StepStatus, []pipelinesv1alpha1.PipelineArtifactRef) {
	status := pipelinesv1alpha1.StepStatus{
		Name:        stepName,
		Phase:       pipelinesv1alpha1.StepPending,
		StartedAt:   run.Status.StartedAt,
		CompletedAt: run.Status.FinishedAt,
		LogRef:      fmt.Sprintf("sandboxrun://%s/%s", run.Namespace, run.Name),
	}
	switch run.Status.Phase {
	case sandboxv1alpha1.RunPending:
		status.Phase = pipelinesv1alpha1.StepPending
	case sandboxv1alpha1.RunRunning:
		status.Phase = pipelinesv1alpha1.StepRunning
	case sandboxv1alpha1.RunSucceeded:
		status.Phase = pipelinesv1alpha1.StepSucceeded
	case sandboxv1alpha1.RunFailed:
		status.Phase = pipelinesv1alpha1.StepFailed
	case sandboxv1alpha1.RunUnknown:
		status.Phase = pipelinesv1alpha1.StepFailed
		status.LogRef = fmt.Sprintf("sandboxrun://%s/%s?outcome=unknown-replay-blocked", run.Namespace, run.Name)
	default:
		status.Phase = pipelinesv1alpha1.StepPending
	}

	arts := make([]pipelinesv1alpha1.PipelineArtifactRef, 0, len(run.Status.ArtifactRefs))
	for _, ref := range run.Status.ArtifactRefs {
		arts = append(arts, pipelinesv1alpha1.PipelineArtifactRef{
			Name:          string(ref),
			Kind:          "sandbox-artifact",
			Reference:     string(ref),
			Phase:         pipelinesv1alpha1.PipelineArtifactPhaseReady,
			ProducingStep: stepName,
		})
	}
	return status, arts
}

func sanitizeLabelSegment(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "step"
	}
	return out
}
