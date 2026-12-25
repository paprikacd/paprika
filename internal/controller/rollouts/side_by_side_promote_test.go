package controller

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/rollout/core"
	"github.com/benebsworth/paprika/internal/rollout/hash"
)

// sideBySideStrategies run one new version beside the stable one until someone
// promotes it. canaryPods is how many of the harness's four pods it gets.
var sideBySideStrategies = []struct {
	name       string
	canaryPods int32
	strategy   rolloutsv1alpha1.RolloutStrategy
}{
	{name: "A/B test", canaryPods: 4, strategy: rolloutsv1alpha1.RolloutStrategy{
		Type: "ABTest",
		ABTest: &rolloutsv1alpha1.ABTestStrategy{Routes: []rolloutsv1alpha1.ABTestRoute{
			{Type: "Header", Name: "x-beta", Value: "1", Service: "canary"},
		}},
	}},
	{name: "mirror", canaryPods: 1, strategy: rolloutsv1alpha1.RolloutStrategy{
		Type:   "Mirror",
		Mirror: &rolloutsv1alpha1.MirrorStrategy{MirrorPercent: 10},
	}},
}

func TestSideBySidePromoteFinishesAndTheNextVersionIsTestedAgain(t *testing.T) {
	v1 := hash.Template(bgPodTemplate("v1").PodTemplateSpec())
	for _, tc := range sideBySideStrategies {
		t.Run(tc.name, func(t *testing.T) {
			h := newRolloutHarness(t, tc.strategy)

			// The first version has nothing to be compared with.
			ro := h.reconcile(3)
			require.Equal(t, rolloutsv1alpha1.RolloutPhaseHealthy, ro.Status.Phase)
			assert.Equal(t, map[string]int32{"shop-stable-" + v1: 4}, h.replicas())

			previous := v1
			for _, tag := range []string{"v2", "v3"} {
				// Each new version waits beside the one everyone has.
				next := h.ship(tag)
				ro = h.reconcile(4)
				require.Equal(t, rolloutsv1alpha1.RolloutPhasePaused, ro.Status.Phase, tag)
				assert.Equal(t, map[string]int32{
					"shop-stable-" + previous: 4, "shop-canary-" + next: tc.canaryPods,
				}, h.replicas(), tag)

				// One press takes it to everyone, and only its pods are left.
				h.promote()
				ro = h.reconcile(4)
				assert.Equal(t, rolloutsv1alpha1.RolloutPhaseHealthy, ro.Status.Phase, tag)
				assert.Equal(t, "shop-stable-"+next, ro.Status.StableRS, tag)
				assert.NotContains(t, ro.Annotations, core.PromoteAnnotation, tag)
				assert.Equal(t, map[string]int32{"shop-stable-" + next: 4}, h.replicas(), tag)
				previous = next
			}
		})
	}
}

func TestSideBySideOldPodsStayUntilTheNewOnesAreReady(t *testing.T) {
	v1 := hash.Template(bgPodTemplate("v1").PodTemplateSpec())
	for _, tc := range sideBySideStrategies {
		t.Run(tc.name, func(t *testing.T) {
			h := newRolloutHarness(t, tc.strategy)
			h.reconcile(3)
			v2 := h.ship("v2")
			h.reconcile(4)
			h.promote()

			// One pass brings the new stable pods up. None is ready yet on the next.
			_, err := h.rec.Reconcile(t.Context(), h.req)
			require.NoError(t, err)
			res, err := h.rec.Reconcile(t.Context(), h.req)
			require.NoError(t, err)
			assert.Equal(t, canaryPromoteRequeue, res.RequeueAfter)
			assert.Equal(t, rolloutsv1alpha1.RolloutPhaseProgressing, h.rollout().Status.Phase)
			assert.Equal(t, map[string]int32{
				"shop-stable-" + v1: 4, "shop-canary-" + v2: tc.canaryPods, "shop-stable-" + v2: 4,
			}, h.replicas())
		})
	}
}

func TestSideBySideVersionReplacedBeforeItsPromote(t *testing.T) {
	v1 := hash.Template(bgPodTemplate("v1").PodTemplateSpec())
	for _, tc := range sideBySideStrategies {
		t.Run(tc.name, func(t *testing.T) {
			h := newRolloutHarness(t, tc.strategy)
			h.reconcile(3)
			h.ship("v2")
			h.reconcile(4)

			// A newer version takes its place, and a press that was meant for the
			// old one doesn't move the new one.
			h.promote()
			v3 := h.ship("v3")
			ro := h.reconcile(4)
			assert.Equal(t, rolloutsv1alpha1.RolloutPhasePaused, ro.Status.Phase)
			assert.NotContains(t, ro.Annotations, core.PromoteAnnotation)
			assert.Equal(t, map[string]int32{
				"shop-stable-" + v1: 4, "shop-canary-" + v3: tc.canaryPods,
			}, h.replicas())

			// Going back to the version everyone has takes the new one away.
			h.ship("v1")
			ro = h.reconcile(2)
			assert.Equal(t, rolloutsv1alpha1.RolloutPhaseHealthy, ro.Status.Phase)
			assert.Equal(t, map[string]int32{"shop-stable-" + v1: 4}, h.replicas())
		})
	}
}
