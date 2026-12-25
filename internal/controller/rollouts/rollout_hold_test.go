package controller

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/rollout/core"
)

// inFlight brings a harness to the first ten-minute step of its second version.
func inFlight(t *testing.T) *canaryHarness {
	t.Helper()
	h := newCanaryHarness(t)
	h.reconcile(2)
	h.promote()
	h.reconcile(2)
	h.promote()
	h.reconcile(4)
	h.ship("v2")
	ro := h.reconcile(3)
	require.Equal(t, int32(0), ro.Status.CurrentStepIndex)
	require.NotNil(t, ro.Status.CurrentStepStartedAt)
	return h
}

func (h *canaryHarness) edit(change func(*rolloutsv1alpha1.Rollout)) {
	h.t.Helper()
	ro := h.rollout()
	if ro.Annotations == nil {
		ro.Annotations = map[string]string{}
	}
	change(ro)
	require.NoError(h.t, h.c.Update(h.t.Context(), ro))
}

func (h *canaryHarness) hold(hold *core.Hold) {
	h.t.Helper()
	h.edit(func(ro *rolloutsv1alpha1.Rollout) { require.NoError(h.t, core.SetHold(ro, hold)) })
}

func TestHeldRolloutStaysAndThenServesTheRestOfItsStep(t *testing.T) {
	h := inFlight(t)
	pods := h.replicas()
	h.clk.Add(4 * time.Minute)
	h.hold(&core.Hold{By: "ben", Reason: "checking the graphs", At: h.clk.Now()})

	ro := h.reconcile(1)
	assert.Equal(t, rolloutsv1alpha1.RolloutPhasePaused, ro.Status.Phase)
	assert.Equal(t, "Held by ben: checking the graphs", ro.Status.Message)

	// Long past the end of the step, nothing has moved.
	h.clk.Add(3 * time.Hour)
	ro = h.reconcile(2)
	assert.Equal(t, int32(0), ro.Status.CurrentStepIndex)
	assert.Equal(t, pods, h.replicas())

	// Four of the step's ten minutes had passed, so six are left.
	h.edit(func(ro *rolloutsv1alpha1.Rollout) { delete(ro.Annotations, core.HoldAnnotation) })
	ro = h.reconcile(1)
	assert.Equal(t, rolloutsv1alpha1.RolloutPhaseProgressing, ro.Status.Phase)
	h.clk.Add(5 * time.Minute)
	assert.Equal(t, int32(0), h.reconcile(2).Status.CurrentStepIndex)
	h.clk.Add(time.Minute)
	assert.Equal(t, int32(1), h.reconcile(1).Status.CurrentStepIndex)
}

func TestHoldWithAnEndLiftsByItself(t *testing.T) {
	h := inFlight(t)
	until := h.clk.Now().Add(30 * time.Minute)
	h.hold(&core.Hold{At: h.clk.Now(), ExpiresAt: &until})

	result, err := h.rec.Reconcile(t.Context(), h.req)
	require.NoError(t, err)
	assert.Equal(t, 30*time.Minute+time.Second, result.RequeueAfter)

	h.clk.Add(result.RequeueAfter)
	ro := h.reconcile(1)
	assert.Equal(t, rolloutsv1alpha1.RolloutPhaseProgressing, ro.Status.Phase)
	assert.NotContains(t, ro.Annotations, core.HoldAnnotation)
	assert.Equal(t, int32(0), ro.Status.CurrentStepIndex)
}

func TestUnreadableHoldStillHolds(t *testing.T) {
	h := inFlight(t)
	h.edit(func(ro *rolloutsv1alpha1.Rollout) { ro.Annotations[core.HoldAnnotation] = "please wait" })
	h.clk.Add(time.Hour)
	ro := h.reconcile(2)
	assert.Equal(t, rolloutsv1alpha1.RolloutPhasePaused, ro.Status.Phase)
	assert.Equal(t, int32(0), ro.Status.CurrentStepIndex)
}

// Abort is the way out when something is wrong, and that is when people pause.
func TestAbortGoesThroughWhileHeldOrPaused(t *testing.T) {
	for name, stop := range map[string]func(*canaryHarness){
		"held":   func(h *canaryHarness) { h.hold(&core.Hold{By: "ben", At: h.clk.Now()}) },
		"paused": func(h *canaryHarness) { h.edit(func(ro *rolloutsv1alpha1.Rollout) { ro.Spec.Paused = true }) },
	} {
		t.Run(name, func(t *testing.T) {
			h := inFlight(t)
			stable := h.rollout().Status.StableRS
			stop(h)
			require.Equal(t, rolloutsv1alpha1.RolloutPhasePaused, h.reconcile(1).Status.Phase)

			h.edit(func(ro *rolloutsv1alpha1.Rollout) { ro.Annotations[core.AbortAnnotation] = "1" })
			ro := h.reconcile(2)
			assert.Equal(t, rolloutsv1alpha1.RolloutPhaseAborted, ro.Status.Phase)
			assert.NotContains(t, ro.Annotations, core.HoldAnnotation)
			assert.Equal(t, map[string]int32{stable: 4}, h.replicas())
		})
	}
}
