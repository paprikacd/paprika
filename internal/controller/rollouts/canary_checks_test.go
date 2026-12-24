package controller

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/analysis"
	"github.com/benebsworth/paprika/internal/rollout/core"
)

// startSecondVersion settles v1, then ships v2 up to its first step.
func (h *canaryHarness) startSecondVersion() (v1Stable, v2 string) {
	h.t.Helper()
	h.reconcile(2)
	h.promote()
	h.reconcile(2)
	h.promote()
	ro := h.reconcile(4)
	require.Equal(h.t, rolloutsv1alpha1.RolloutPhaseHealthy, ro.Status.Phase)
	v2 = h.ship("v2")
	h.reconcile(3)
	return ro.Status.StableRS, v2
}

func TestCanaryStopsAtAStepWhoseChecksFail(t *testing.T) {
	h := newCanaryHarness(t)
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "shop-canary-1", Namespace: "prod", Labels: map[string]string{"app": "shop-canary"}},
		Status:     corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "web", RestartCount: 5}}},
	}
	pods := k8sfake.NewClientset(pod)
	analyzer := analysis.NewCELAnalyzer(pods, "prod", nil, nil)
	analyzer.Now = h.clk.Now
	h.rec.Analyzer = analyzer
	_, v2 := h.startSecondVersion()

	ro := h.rollout()
	ro.Spec.Strategy.Canary.Analysis = &rolloutsv1alpha1.RolloutAnalysis{Checks: []rolloutsv1alpha1.AnalysisCheck{{
		Name: "restarts", Type: "podMetrics", Metric: "restartRate", PodSelector: "app=shop-canary", Threshold: "1",
	}}}
	require.NoError(t, h.c.Update(t.Context(), ro))

	// The step's ten minutes are long over, and it still doesn't move.
	h.clk.Add(time.Hour)
	ro = h.reconcile(3)
	assert.Equal(t, int32(0), ro.Status.CurrentStepIndex)
	assert.Equal(t, rolloutsv1alpha1.RolloutPhaseDegraded, ro.Status.Phase)
	assert.Contains(t, ro.Status.Message, "checks failed")
	assert.Equal(t, int32(1), h.replicas()["shop-canary-"+v2])
	res, err := h.rec.Reconcile(t.Context(), h.req)
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, res.RequeueAfter)

	// The checks are run again, and a pass lets it go on.
	pod.Status.ContainerStatuses[0].RestartCount = 0
	_, err = pods.CoreV1().Pods("prod").UpdateStatus(t.Context(), pod, metav1.UpdateOptions{})
	require.NoError(t, err)
	assert.Equal(t, int32(1), h.reconcile(1).Status.CurrentStepIndex)
}

func TestCanaryWithNoReadyPodWaitsForItsChecks(t *testing.T) {
	h := newCanaryHarness(t)
	h.startSecondVersion()
	ro := h.rollout()
	ro.Spec.Strategy.Canary.Analysis = &rolloutsv1alpha1.RolloutAnalysis{Checks: []rolloutsv1alpha1.AnalysisCheck{{Name: "up", Type: "http"}}}
	require.NoError(t, h.c.Update(t.Context(), ro))
	var canary appsv1.ReplicaSet
	require.NoError(t, h.c.Get(t.Context(), client.ObjectKey{Namespace: "prod", Name: ro.Status.CanaryRS}, &canary))
	canary.Status.ReadyReplicas = 0
	require.NoError(t, h.c.Status().Update(t.Context(), &canary))

	h.clk.Add(time.Hour)
	_, err := h.rec.Reconcile(t.Context(), h.req)
	require.NoError(t, err)
	ro = h.rollout()
	assert.Equal(t, int32(0), ro.Status.CurrentStepIndex)
	assert.Contains(t, ro.Status.Message, "no canary pod is ready yet")
}

// Every pass writes the stable ReplicaSet, and only its size may change: an
// abort scales it back up, and has to get the old version.
func TestCanaryAbortBringsTheOldVersionBack(t *testing.T) {
	h := newCanaryHarness(t)
	stable, _ := h.startSecondVersion()
	h.promote()
	h.reconcile(2)

	ro := h.rollout()
	if ro.Annotations == nil {
		ro.Annotations = map[string]string{}
	}
	ro.Annotations[core.AbortAnnotation] = "1"
	require.NoError(t, h.c.Update(t.Context(), ro))
	ro = h.reconcile(2)

	assert.Equal(t, rolloutsv1alpha1.RolloutPhaseAborted, ro.Status.Phase)
	assert.Equal(t, map[string]int32{stable: 4}, h.replicas())
	var rs appsv1.ReplicaSet
	require.NoError(t, h.c.Get(t.Context(), client.ObjectKey{Namespace: "prod", Name: stable}, &rs))
	assert.Equal(t, "ghcr.io/paprikacd/shop:v1", rs.Spec.Template.Spec.Containers[0].Image)
}
