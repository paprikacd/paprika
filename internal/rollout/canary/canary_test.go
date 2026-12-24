package canary

import (
	"context"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/rollout/core"
	"github.com/benebsworth/paprika/internal/rollout/hash"
	"github.com/benebsworth/paprika/internal/rollout/testutil"
)

func TestCanaryCreatesStable(t *testing.T) {
	s := NewStrategy(&rolloutsv1alpha1.CanaryStrategy{Steps: []rolloutsv1alpha1.CanaryStep{{SetWeight: 20}}})
	ro := makeRollout("r1", EmptyTemplate("v1"))
	status := rolloutsv1alpha1.RolloutStatus{}

	res, err := s.Sync(context.Background(), ro, &status, testutil.Inputs())
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if res.Action != core.ActionCreateStable {
		t.Fatalf("expected CreateStable, got %s", res.Action)
	}
}

func TestCanaryCreatesCanaryAndSteps(t *testing.T) {
	s := NewStrategy(&rolloutsv1alpha1.CanaryStrategy{Steps: []rolloutsv1alpha1.CanaryStep{{SetWeight: 20}, {SetWeight: 50}, {SetWeight: 100}}})
	tmpl1 := EmptyTemplate("v1")
	ro := makeRollout("r1", EmptyTemplate("v2"))
	status := rolloutsv1alpha1.RolloutStatus{StableRS: "r1-stable-" + hash.Template(tmpl1)}

	res, err := s.Sync(context.Background(), ro, &status, testutil.Inputs())
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if res.Action != core.ActionStep {
		t.Fatalf("expected Step, got %s", res.Action)
	}
	if len(res.ReplicaSets) != 2 {
		t.Fatalf("expected 2 ReplicaSets, got %d", len(res.ReplicaSets))
	}
}

func TestCanaryPromotesAfterLastStep(t *testing.T) {
	s := NewStrategy(&rolloutsv1alpha1.CanaryStrategy{Steps: []rolloutsv1alpha1.CanaryStep{{SetWeight: 100}}})
	tmpl1 := EmptyTemplate("v1")
	ro := makeRollout("r1", EmptyTemplate("v2"))
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS:         "r1-stable-" + hash.Template(tmpl1),
		CanaryRS:         "r1-canary-" + hash.Template(EmptyTemplate("v2")),
		CurrentStepIndex: 1,
	}

	res, err := s.Sync(context.Background(), ro, &status, testutil.Inputs())
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if res.Action != core.ActionPromote {
		t.Fatalf("expected Promote, got %s", res.Action)
	}
}

func makeRollout(name string, tmpl *corev1.PodTemplateSpec) *rolloutsv1alpha1.Rollout {
	return &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: rolloutsv1alpha1.RolloutSpec{
			Template: rolloutsv1alpha1.RolloutTemplateFromPodTemplate(*tmpl),
			Strategy: rolloutsv1alpha1.RolloutStrategy{Type: "Canary"},
		},
	}
}

func TestCanaryAdvancesAfterDuration(t *testing.T) {
	steps := []rolloutsv1alpha1.CanaryStep{
		{SetWeight: 25, Duration: durationFromSeconds(60)},
		{SetWeight: 50, Duration: durationFromSeconds(60)},
		{SetWeight: 100},
	}
	s := NewStrategy(&rolloutsv1alpha1.CanaryStrategy{Steps: steps})
	tmpl1 := EmptyTemplate("v1")
	ro := makeRollout("r1", EmptyTemplate("v2"))
	startedAt := testutil.TimeAt(-2 * time.Minute) // 120s ago, step duration is 60s
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS:             "r1-stable-" + hash.Template(tmpl1),
		CanaryRS:             "r1-canary-" + hash.Template(EmptyTemplate("v2")),
		CurrentStepIndex:     0,
		CurrentStepStartedAt: &startedAt,
	}

	res, err := s.Sync(context.Background(), ro, &status, testutil.Inputs())
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if status.CurrentStepIndex != 1 {
		t.Fatalf("expected CurrentStepIndex=1 after duration elapsed, got %d", status.CurrentStepIndex)
	}
	if res.Action != core.ActionStep {
		t.Fatalf("expected Step action for next step, got %s", res.Action)
	}
}

func TestCanaryDoesNotAdvanceBeforeDuration(t *testing.T) {
	steps := []rolloutsv1alpha1.CanaryStep{
		{SetWeight: 25, Duration: durationFromSeconds(60)},
		{SetWeight: 50},
	}
	s := NewStrategy(&rolloutsv1alpha1.CanaryStrategy{Steps: steps})
	tmpl1 := EmptyTemplate("v1")
	ro := makeRollout("r1", EmptyTemplate("v2"))
	startedAt := testutil.TimeAt(-10 * time.Second) // only 10s ago
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS:             "r1-stable-" + hash.Template(tmpl1),
		CanaryRS:             "r1-canary-" + hash.Template(EmptyTemplate("v2")),
		CurrentStepIndex:     0,
		CurrentStepStartedAt: &startedAt,
	}

	_, err := s.Sync(context.Background(), ro, &status, testutil.Inputs())
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if status.CurrentStepIndex != 0 {
		t.Fatalf("expected CurrentStepIndex=0 (duration not elapsed), got %d", status.CurrentStepIndex)
	}
}

func TestCanaryAdvancesImmediatelyWhenNoDuration(t *testing.T) {
	steps := []rolloutsv1alpha1.CanaryStep{
		{SetWeight: 25}, // no duration => advance immediately on first reconcile
		{SetWeight: 50},
	}
	s := NewStrategy(&rolloutsv1alpha1.CanaryStrategy{Steps: steps})
	tmpl1 := EmptyTemplate("v1")
	ro := makeRollout("r1", EmptyTemplate("v2"))
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS:         "r1-stable-" + hash.Template(tmpl1),
		CanaryRS:         "r1-canary-" + hash.Template(EmptyTemplate("v2")),
		CurrentStepIndex: 0,
		// CurrentStepStartedAt intentionally nil
	}

	res, err := s.Sync(context.Background(), ro, &status, testutil.Inputs())
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	// Implementation must advance a no-duration step on the SAME reconcile it
	// was entered (it doesn't need to stamp-and-wait).
	if status.CurrentStepIndex != 1 {
		t.Fatalf("expected CurrentStepIndex=1 (advance on no duration), got %d", status.CurrentStepIndex)
	}
	if res.Action != core.ActionStep {
		t.Fatalf("expected Step for next step, got %s", res.Action)
	}
}

func TestCanaryStampsCurrentStepStartedAt(t *testing.T) {
	steps := []rolloutsv1alpha1.CanaryStep{{SetWeight: 25, Duration: durationFromSeconds(60)}}
	s := NewStrategy(&rolloutsv1alpha1.CanaryStrategy{Steps: steps})
	tmpl1 := EmptyTemplate("v1")
	ro := makeRollout("r1", EmptyTemplate("v2"))
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS:         "r1-stable-" + hash.Template(tmpl1),
		CanaryRS:         "r1-canary-" + hash.Template(EmptyTemplate("v2")),
		CurrentStepIndex: 0,
	}

	_, err := s.Sync(context.Background(), ro, &status, testutil.Inputs())
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	// We did not advance (duration is 60s, started just now), but
	// CurrentStepStartedAt must now be set so the next reconcile can measure.
	if status.CurrentStepStartedAt == nil {
		t.Fatal("expected CurrentStepStartedAt to be set when entering a step")
	}
}

func TestCanaryAbortsOnAnnotation(t *testing.T) {
	s := NewStrategy(&rolloutsv1alpha1.CanaryStrategy{
		Steps: []rolloutsv1alpha1.CanaryStep{{SetWeight: 25}},
	})
	tmpl1 := EmptyTemplate("v1")
	ro := makeRollout("r1", EmptyTemplate("v2"))
	ro.Annotations = map[string]string{core.AbortAnnotation: ""}
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS:         "r1-stable-" + hash.Template(tmpl1),
		CanaryRS:         "r1-canary-" + hash.Template(EmptyTemplate("v2")),
		CurrentStepIndex: 0,
	}

	res, err := s.Sync(context.Background(), ro, &status, testutil.Inputs())
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.Action != core.ActionAbort {
		t.Fatalf("expected ActionAbort, got %s", res.Action)
	}
	if res.Phase != rolloutsv1alpha1.RolloutPhaseAborted {
		t.Fatalf("expected Phase=Aborted, got %s", res.Phase)
	}
	foundStable, foundScaledDown := false, false
	for _, rs := range res.ReplicaSets {
		if rs.Labels["rollouts.paprika.io/stable"] == "true" {
			foundStable = true
		}
		if rs.Labels["rollouts.paprika.io/canary"] == "true" && rs.Replicas == 0 {
			foundScaledDown = true
		}
	}
	if !foundStable {
		t.Error("abort result did not include stable RS")
	}
	if !foundScaledDown {
		t.Error("abort result did not scale canary RS to 0")
	}
}

// TestCanaryAbortsBeforeCanaryCreated covers the case where the user aborts
// before any canary RS exists. AbortResult must not include a canary action.
func TestCanaryAbortsBeforeCanaryCreated(t *testing.T) {
	s := NewStrategy(&rolloutsv1alpha1.CanaryStrategy{
		Steps: []rolloutsv1alpha1.CanaryStep{{SetWeight: 25}},
	})
	tmpl1 := EmptyTemplate("v1")
	ro := makeRollout("r1", tmpl1) // same template as stable — no canary yet
	ro.Annotations = map[string]string{core.AbortAnnotation: ""}
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS: "r1-stable-" + hash.Template(tmpl1),
		// CanaryRS intentionally empty
	}

	res, err := s.Sync(context.Background(), ro, &status, testutil.Inputs())
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.Action != core.ActionAbort {
		t.Fatalf("expected ActionAbort, got %s", res.Action)
	}
	if len(res.ReplicaSets) != 1 {
		t.Fatalf("expected exactly 1 RS action (stable only), got %d", len(res.ReplicaSets))
	}
}

func durationFromSeconds(s int) *metav1.Duration {
	return &metav1.Duration{Duration: time.Duration(s) * time.Second}
}

func threeSteps() *Strategy {
	return NewStrategy(&rolloutsv1alpha1.CanaryStrategy{Steps: []rolloutsv1alpha1.CanaryStep{
		{SetWeight: 25, Duration: durationFromSeconds(600)},
		{SetWeight: 50, Duration: durationFromSeconds(600)},
		{SetWeight: 100, Duration: durationFromSeconds(600)},
	}})
}

func TestCanaryPromoteSkipsTheWaitOfOneStep(t *testing.T) {
	ro := makeRollout("r1", EmptyTemplate("v2"))
	ro.Annotations = map[string]string{core.PromoteAnnotation: "1"}
	startedAt := testutil.TimeAt(-10 * time.Second)
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS:             "r1-stable-" + hash.Template(EmptyTemplate("v1")),
		CanaryRS:             "r1-canary-" + hash.Template(EmptyTemplate("v2")),
		CurrentStepIndex:     0,
		CurrentStepWeight:    25,
		CurrentStepStartedAt: &startedAt,
	}

	res, err := threeSteps().Sync(context.Background(), ro, &status, testutil.Inputs())
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if status.CurrentStepIndex != 1 || status.CurrentStepWeight != 50 {
		t.Fatalf("promote moved to step %d at %d%%, want step 1 at 50%%", status.CurrentStepIndex, status.CurrentStepWeight)
	}
	if !res.PromoteHandled {
		t.Fatal("promote was acted on but not reported as handled, so it would act again")
	}

	// The controller takes the annotation off. The next step waits as usual.
	delete(ro.Annotations, core.PromoteAnnotation)
	for range 3 {
		if res, err = threeSteps().Sync(context.Background(), ro, &status, testutil.Inputs()); err != nil {
			t.Fatalf("sync: %v", err)
		}
	}
	if status.CurrentStepIndex != 1 || res.PromoteHandled {
		t.Fatalf("one promote moved the rollout on to step %d", status.CurrentStepIndex)
	}
}

func TestCanaryPromoteWaitsForTheCanaryToExist(t *testing.T) {
	ro := makeRollout("r1", EmptyTemplate("v2"))
	ro.Annotations = map[string]string{core.PromoteAnnotation: "1"}
	status := rolloutsv1alpha1.RolloutStatus{StableRS: "r1-stable-" + hash.Template(EmptyTemplate("v1"))}

	res, err := threeSteps().Sync(context.Background(), ro, &status, testutil.Inputs())
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.PromoteHandled || status.CurrentStepIndex != 0 {
		t.Fatal("promote was used up before there was a canary to promote")
	}
}

// A finished rollout keeps its canary name and its last step index. The next
// version still has to go through every step.
func TestCanaryStartsTheNextVersionAtTheFirstStep(t *testing.T) {
	v2 := hash.Template(EmptyTemplate("v2"))
	ro := makeRollout("r1", EmptyTemplate("v3"))
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS:          "r1-stable-" + v2,
		CanaryRS:          "r1-canary-" + v2,
		CurrentStepIndex:  3,
		CurrentStepWeight: 100,
	}

	res, err := threeSteps().Sync(context.Background(), ro, &status, testutil.InputsReady(1, 0))
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.Action != core.ActionStep || status.CurrentStepIndex != 0 {
		t.Fatalf("next version got action %s at step %d, want Step at 0", res.Action, status.CurrentStepIndex)
	}
	if status.CurrentStepWeight != 0 {
		t.Fatalf("a canary with no pods yet was given %d%% of traffic", status.CurrentStepWeight)
	}
	last := res.ReplicaSets[len(res.ReplicaSets)-1]
	if want := "r1-canary-" + hash.Template(EmptyTemplate("v3")); last.Name != want {
		t.Fatalf("canary is %s, want %s", last.Name, want)
	}
}

func TestCanaryTemplateRevertedMidwayFinishesOnStable(t *testing.T) {
	v1 := hash.Template(EmptyTemplate("v1"))
	ro := makeRollout("r1", EmptyTemplate("v1"))
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS:         "r1-stable-" + v1,
		CanaryRS:         "r1-canary-" + hash.Template(EmptyTemplate("v2")),
		CurrentStepIndex: 1,
	}

	res, err := threeSteps().Sync(context.Background(), ro, &status, testutil.InputsReady(1, 1))
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.Action != core.ActionComplete || len(res.ReplicaSets) != 1 || res.ReplicaSets[0].Name != "r1-stable-"+v1 {
		t.Fatalf("got %s with %d ReplicaSets, want Complete on the stable one", res.Action, len(res.ReplicaSets))
	}
}

func TestCanaryCompletesOnlyOnceStableIsReady(t *testing.T) {
	v2 := hash.Template(EmptyTemplate("v2"))
	ro := makeRollout("r1", EmptyTemplate("v2"))
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS:         "r1-stable-" + v2,
		CanaryRS:         "r1-canary-" + v2,
		CurrentStepIndex: 3,
	}

	res, err := threeSteps().Sync(context.Background(), ro, &status, testutil.InputsReady(0, 1))
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.Action != core.ActionPromote || res.Phase != rolloutsv1alpha1.RolloutPhaseProgressing {
		t.Fatalf("got %s/%s with no stable pod ready, want Promote/Progressing", res.Action, res.Phase)
	}
	res, err = threeSteps().Sync(context.Background(), ro, &status, testutil.InputsReady(1, 1))
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.Action != core.ActionComplete {
		t.Fatalf("got %s with stable ready, want Complete", res.Action)
	}
}

func TestCanaryHoldsItsStepUntilTheChecksPass(t *testing.T) {
	v1, v2 := hash.Template(EmptyTemplate("v1")), hash.Template(EmptyTemplate("v2"))
	ro := makeRollout("r1", EmptyTemplate("v2"))
	startedAt := testutil.TimeAt(-time.Hour) // the wait is long over
	status := rolloutsv1alpha1.RolloutStatus{
		StableRS:             "r1-stable-" + v1,
		CanaryRS:             "r1-canary-" + v2,
		CurrentStepStartedAt: &startedAt,
	}
	sync := func(gate core.AnalysisGateStatus) *core.SyncResult {
		t.Helper()
		in := testutil.InputsReady(1, 1).WithPrePromotionAnalysis(core.AnalysisGateState{Status: gate, Message: "error rate 9%"})
		res, err := threeSteps().Sync(context.Background(), ro, &status, in)
		if err != nil {
			t.Fatalf("sync: %v", err)
		}
		return res
	}

	for gate, phase := range map[core.AnalysisGateStatus]rolloutsv1alpha1.RolloutPhase{
		core.AnalysisGateFailed:  rolloutsv1alpha1.RolloutPhaseDegraded,
		core.AnalysisGatePending: rolloutsv1alpha1.RolloutPhasePaused,
	} {
		res := sync(gate)
		if res.Action != core.ActionPause || res.Phase != phase || status.CurrentStepIndex != 0 {
			t.Fatalf("%s checks: got %s/%s at step %d, want Pause/%s at step 0", gate, res.Action, res.Phase, status.CurrentStepIndex, phase)
		}
		if !strings.Contains(res.Message, "error rate 9%") || len(res.ReplicaSets) != 2 {
			t.Fatalf("%s checks: message %q with %d ReplicaSets, want the reason and both", gate, res.Message, len(res.ReplicaSets))
		}
	}

	if sync(core.AnalysisGatePassed); status.CurrentStepIndex != 1 {
		t.Fatalf("passing checks left the canary at step %d, want 1", status.CurrentStepIndex)
	}

	ro.Annotations = map[string]string{core.PromoteAnnotation: "1"}
	if res := sync(core.AnalysisGateFailed); status.CurrentStepIndex != 2 || !res.PromoteHandled {
		t.Fatalf("a promote past failing checks left the canary at step %d, want 2", status.CurrentStepIndex)
	}
}
