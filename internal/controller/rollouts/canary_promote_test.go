package controller

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/rollout/core"
	"github.com/benebsworth/paprika/internal/rollout/hash"
)

// canaryHarness reconciles one Rollout against a fake cluster in which every pod
// that is asked for becomes ready.
type canaryHarness struct {
	t   *testing.T
	c   client.Client
	rec *RolloutReconciler
	clk *clock.Fake
	req ctrl.Request
}

func newCanaryHarness(t *testing.T) *canaryHarness {
	t.Helper()
	tenMinutes := &metav1.Duration{Duration: 10 * time.Minute}
	return newRolloutHarness(t, rolloutsv1alpha1.RolloutStrategy{
		Type: "Canary",
		Canary: &rolloutsv1alpha1.CanaryStrategy{Steps: []rolloutsv1alpha1.CanaryStep{
			{SetWeight: 25, Duration: tenMinutes},
			{SetWeight: 50, Duration: tenMinutes},
		}},
	})
}

func newRolloutHarness(t *testing.T, strategy rolloutsv1alpha1.RolloutStrategy) *canaryHarness {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, appsv1.AddToScheme(scheme))
	require.NoError(t, rolloutsv1alpha1.AddToScheme(scheme))
	ro := &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{Name: "shop", Namespace: "prod", Finalizers: []string{rolloutFinalizer}},
		Spec: rolloutsv1alpha1.RolloutSpec{
			Replicas: ptr.To(int32(4)),
			Strategy: strategy,
			Template: bgPodTemplate("v1"),
		},
	}
	clk := clock.NewFake(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(ro, &appsv1.ReplicaSet{}).WithObjects(ro).Build()
	return &canaryHarness{
		t: t, c: c, clk: clk,
		rec: &RolloutReconciler{Client: c, Scheme: scheme, Clock: clk},
		req: ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "prod", Name: "shop"}},
	}
}

func (h *canaryHarness) rollout() *rolloutsv1alpha1.Rollout {
	h.t.Helper()
	ro := &rolloutsv1alpha1.Rollout{}
	require.NoError(h.t, h.c.Get(h.t.Context(), h.req.NamespacedName, ro))
	return ro
}

// replicas returns the size of every ReplicaSet by name, leaving out empty ones.
func (h *canaryHarness) replicas() map[string]int32 {
	h.t.Helper()
	var list appsv1.ReplicaSetList
	require.NoError(h.t, h.c.List(h.t.Context(), &list, client.InNamespace("prod")))
	out := map[string]int32{}
	for i := range list.Items {
		if n := *list.Items[i].Spec.Replicas; n > 0 {
			out[list.Items[i].Name] = n
		}
	}
	return out
}

// reconcile runs n passes and makes every pod ready after each one.
func (h *canaryHarness) reconcile(n int) *rolloutsv1alpha1.Rollout {
	h.t.Helper()
	for range n {
		_, err := h.rec.Reconcile(h.t.Context(), h.req)
		require.NoError(h.t, err)
		var list appsv1.ReplicaSetList
		require.NoError(h.t, h.c.List(h.t.Context(), &list, client.InNamespace("prod")))
		for i := range list.Items {
			list.Items[i].Status.ReadyReplicas = *list.Items[i].Spec.Replicas
			require.NoError(h.t, h.c.Status().Update(h.t.Context(), &list.Items[i]))
		}
	}
	return h.rollout()
}

func (h *canaryHarness) promote() {
	h.t.Helper()
	ro := h.rollout()
	if ro.Annotations == nil {
		ro.Annotations = map[string]string{}
	}
	ro.Annotations[core.PromoteAnnotation] = "1"
	require.NoError(h.t, h.c.Update(h.t.Context(), ro))
}

func (h *canaryHarness) ship(tag string) string {
	h.t.Helper()
	ro := h.rollout()
	ro.Spec.Template = bgPodTemplate(tag)
	require.NoError(h.t, h.c.Update(h.t.Context(), ro))
	return hash.Template(ro.Spec.Template.PodTemplateSpec())
}

func TestCanaryPromoteTakesAVersionToEveryoneOnePressAtATime(t *testing.T) {
	h := newCanaryHarness(t)
	v1 := hash.Template(bgPodTemplate("v1").PodTemplateSpec())

	// The first version walks its own steps. Press through them.
	h.reconcile(2)
	h.promote()
	h.reconcile(2)
	h.promote()
	ro := h.reconcile(4)
	require.Equal(t, rolloutsv1alpha1.RolloutPhaseHealthy, ro.Status.Phase)
	assert.Equal(t, map[string]int32{"shop-stable-" + v1: 4}, h.replicas())

	// The second one starts at its first step, however the first one ended.
	v2 := h.ship("v2")
	ro = h.reconcile(3)
	assert.Equal(t, int32(0), ro.Status.CurrentStepIndex)
	assert.Equal(t, map[string]int32{"shop-stable-" + v1: 3, "shop-canary-" + v2: 1}, h.replicas())

	// One press moves it one step, and stays at that step.
	h.promote()
	ro = h.reconcile(3)
	assert.Equal(t, int32(1), ro.Status.CurrentStepIndex)
	assert.NotContains(t, ro.Annotations, core.PromoteAnnotation)
	assert.Equal(t, map[string]int32{"shop-stable-" + v1: 2, "shop-canary-" + v2: 2}, h.replicas())

	// The next press is past the last step: only the new version is left.
	h.promote()
	ro = h.reconcile(4)
	assert.Equal(t, rolloutsv1alpha1.RolloutPhaseHealthy, ro.Status.Phase)
	assert.Equal(t, "shop-stable-"+v2, ro.Status.StableRS)
	assert.Equal(t, map[string]int32{"shop-stable-" + v2: 4}, h.replicas())

	// A press on a finished rollout doesn't wait for the next version.
	h.promote()
	assert.NotContains(t, h.reconcile(1).Annotations, core.PromoteAnnotation)
}

func TestCanaryOldPodsStayUntilTheNewOnesAreReady(t *testing.T) {
	h := newCanaryHarness(t)
	v1 := hash.Template(bgPodTemplate("v1").PodTemplateSpec())
	h.reconcile(2)
	h.promote()
	h.reconcile(2)
	h.promote()
	h.reconcile(4)

	v2 := h.ship("v2")
	h.reconcile(3)
	h.promote()
	h.reconcile(2)
	h.promote()
	// One pass brings the new stable pods up. None is ready yet on the next.
	_, err := h.rec.Reconcile(t.Context(), h.req)
	require.NoError(t, err)
	res, err := h.rec.Reconcile(t.Context(), h.req)
	require.NoError(t, err)
	assert.Equal(t, canaryPromoteRequeue, res.RequeueAfter)
	assert.Equal(t, rolloutsv1alpha1.RolloutPhaseProgressing, h.rollout().Status.Phase)
	assert.Equal(t, map[string]int32{
		"shop-stable-" + v1: 2, "shop-canary-" + v2: 2, "shop-stable-" + v2: 4,
	}, h.replicas())
}
