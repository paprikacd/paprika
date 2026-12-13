package sandboxes

import (
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

func TestPipelineSandboxBridgeDefaultsToJobAndOptInPlansSandbox(t *testing.T) {
	step := &pipelinesv1alpha1.PipelineStep{
		Name:    "unit-tests",
		Image:   "alpine:3.20",
		Script:  "go test ./...",
		Timeout: 180,
		Outputs: []pipelinesv1alpha1.PipelineOutput{{Name: "junit", Path: "/out/junit.xml"}},
	}

	// Default pipeline without opt-in annotation stays on native Kubernetes Job path (#285).
	defaultPipe := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{Name: "ci-build", Namespace: "alpha-ns"},
	}
	plan, err := PlanPipelineStepExecution(defaultPipe, step, "exec-1")
	if err != nil {
		t.Fatalf("default plan: %v", err)
	}
	if plan.UseSandbox || plan.Sandbox != nil || plan.Run != nil {
		t.Fatalf("expected default Job execution, got sandbox plan=%+v", plan)
	}

	// Opt-in pipeline creates same-namespace Sandbox + SandboxRun with outputs mapped.
	optInPipe := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ci-sandbox",
			Namespace: "alpha-ns",
			Annotations: map[string]string{
				AnnotationStepExecutor:   "sandbox",
				AnnotationSandboxProject: "team-alpha",
				AnnotationSandboxEgress:  "deny",
			},
		},
	}
	plan, err = PlanPipelineStepExecution(optInPipe, step, "exec-42")
	if err != nil {
		t.Fatalf("opt-in plan: %v", err)
	}
	if !plan.UseSandbox || plan.Sandbox == nil || plan.Run == nil {
		t.Fatalf("expected sandbox step plan, got %+v", plan)
	}
	if plan.Sandbox.Namespace != "alpha-ns" || plan.Run.Namespace != "alpha-ns" {
		t.Fatalf("expected same-namespace Sandbox/Run, got %s / %s", plan.Sandbox.Namespace, plan.Run.Namespace)
	}
	if plan.Sandbox.Spec.Network.EgressPolicy != "deny" || string(plan.Sandbox.Spec.ProjectRef) != "team-alpha" {
		t.Fatalf("unexpected sandbox policy: %+v", plan.Sandbox.Spec)
	}
	if len(plan.Run.Spec.ArtifactPaths) != 1 || plan.Run.Spec.ArtifactPaths[0] != "/out/junit.xml" {
		t.Fatalf("expected artifact path forwarded, got %v", plan.Run.Spec.ArtifactPaths)
	}

	// Status + artifact mapping for Succeeded and Unknown outcomes.
	plan.Run.Status.Phase = sandboxv1alpha1.RunSucceeded
	plan.Run.Status.ArtifactRefs = []sandboxv1alpha1.LocalResourceName{"ci-sandbox-art-0"}
	st, arts := MapRunToStepStatus("unit-tests", plan.Run)
	if st.Phase != pipelinesv1alpha1.StepSucceeded || len(arts) != 1 || arts[0].ProducingStep != "unit-tests" {
		t.Fatalf("unexpected succeeded mapping: status=%+v arts=%+v", st, arts)
	}

	plan.Run.Status.Phase = sandboxv1alpha1.RunUnknown
	stUnk, _ := MapRunToStepStatus("unit-tests", plan.Run)
	if stUnk.Phase != pipelinesv1alpha1.StepFailed || !strings.Contains(stUnk.LogRef, "outcome=unknown-replay-blocked") {
		t.Fatalf("expected conservative failure on RunUnknown, got %+v", stUnk)
	}
}
