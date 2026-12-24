package pipelines

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/analysis"
	"github.com/benebsworth/paprika/internal/engine"
	trafficmocks "github.com/benebsworth/paprika/internal/traffic/mocks"
)

// buildFailingCanary is a canary whose pods are healthy at 10% and whose one
// check fails.
func buildFailingCanary(t *testing.T, rollbackOnFail bool) (*ReleaseReconciler, *pipelinesv1alpha1.Release) {
	t.Helper()
	cfg := &pipelinesv1alpha1.CanaryConfig{
		Steps:           []int{10, 50, 100},
		IntervalSeconds: 30,
		Analysis: &pipelinesv1alpha1.AnalysisConfig{
			Checks:         []pipelinesv1alpha1.AnalysisCheck{{Name: "errors", Type: "http", URL: "http://web-canary/status"}},
			RollbackOnFail: rollbackOnFail,
		},
	}
	r, _, release := buildCanaryReadinessReconciler(t, cfg, 1, 10, 40*time.Second, testLiveDeployment(2, 2, 2, 2, 2, 2))
	release.Labels = map[string]string{engine.ApplicationNameLabelKey: "web"}
	require.NoError(t, r.client.Update(t.Context(), release))
	r.Analyzer = &releaseFakeAnalyzer{results: []analysis.Result{{Name: "errors", Type: "http", Passed: false, Message: "error rate 9%"}}}
	return r, release
}

func storedRelease(t *testing.T, r *ReleaseReconciler, name string) *pipelinesv1alpha1.Release {
	t.Helper()
	var out pipelinesv1alpha1.Release
	require.NoError(t, r.client.Get(t.Context(), types.NamespacedName{Namespace: "default", Name: name}, &out))
	return &out
}

// A failed check stops the canary whatever rollbackOnFail says. That setting
// only decides whether the previous release is put back.
func TestReleaseReconciler_failedCanaryCheckStopsTheRelease(t *testing.T) {
	t.Parallel()
	for name, rollbackOnFail := range map[string]bool{"stops": false, "stops and restores": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, release := buildFailingCanary(t, rollbackOnFail)
			var result string
			res, err := r.reconcileCanary(t.Context(), release, time.Now(), &result)
			require.NoError(t, err)
			require.Zero(t, res.RequeueAfter)

			got := storedRelease(t, r, "web-release")
			require.Equal(t, pipelinesv1alpha1.ReleaseFailed, got.Status.Phase)
			require.Equal(t, 10, got.Status.CanaryWeight, "no further step may be applied")
			require.Equal(t, 1, got.Status.CanaryStepIndex)
			last := got.Status.Conditions[len(got.Status.Conditions)-1]
			require.Equal(t, "CanaryFailed", last.Type)
			require.Contains(t, last.Message, "error rate 9%")
			require.Equal(t, rollbackOnFail, r.shouldRollback(got))
		})
	}
}

func TestReleaseReconciler_failedCanaryOutsideAnApplicationStaysFailed(t *testing.T) {
	t.Parallel()
	r, release := buildFailingCanary(t, true)
	release.Labels = nil
	require.NoError(t, r.client.Update(t.Context(), release))
	var result string
	_, err := r.reconcileCanary(t.Context(), release, time.Now(), &result)
	require.NoError(t, err)
	got := storedRelease(t, r, "web-release")
	require.Equal(t, pipelinesv1alpha1.ReleaseFailed, got.Status.Phase)
	require.False(t, r.shouldRollback(got), "there is no earlier release to look for")
}

func TestReleaseReconciler_rollbackReturnsTrafficAndManifests(t *testing.T) {
	t.Parallel()
	r, release := buildFailingCanary(t, true)
	ctx := t.Context()
	previous := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Name: "web-release-0", Namespace: "default", Labels: release.Labels},
		Spec:       pipelinesv1alpha1.ReleaseSpec{Target: "web-stage"},
	}
	require.NoError(t, r.client.Create(ctx, previous))
	previous.Status.Phase = pipelinesv1alpha1.ReleaseComplete
	previous.Status.RenderedManifestSnapshot = "web-snapshot-0"
	require.NoError(t, r.client.Status().Update(ctx, previous))
	require.NoError(t, r.client.Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "web-snapshot-0", Namespace: "default"},
		Data:       map[string]string{"manifests.yaml": canaryTestDeploymentManifest},
	}))
	require.NoError(t, r.client.Create(ctx, &pipelinesv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"}}))

	var result string
	_, err := r.reconcileCanary(ctx, release, time.Now(), &result)
	require.NoError(t, err)

	var stage pipelinesv1alpha1.Stage
	require.NoError(t, r.client.Get(ctx, types.NamespacedName{Namespace: "default", Name: "web-stage"}, &stage))
	stage.Spec.TrafficRouter = &pipelinesv1alpha1.TrafficRouter{Provider: "istio", Istio: &pipelinesv1alpha1.IstioRouterConfig{StableService: "web", CanaryService: "web-canary"}}
	require.NoError(t, r.client.Update(ctx, &stage))
	router := trafficmocks.NewMockWeightRouter(gomock.NewController(t))
	r.TrafficRouterFactory = mockTrafficRouterFactory(router, nil)

	// The route can't be written at first. The release isn't called rolled back
	// until it can.
	router.EXPECT().RemoveCanary(gomock.Any()).Return(errors.New("conflict"))
	_, err = r.handleFailedRollback(ctx, storedRelease(t, r, "web-release"), &result)
	require.ErrorContains(t, err, "return traffic to stable")
	require.True(t, r.shouldRollback(storedRelease(t, r, "web-release")))

	router.EXPECT().RemoveCanary(gomock.Any()).Return(nil)
	_, err = r.handleFailedRollback(context.Background(), storedRelease(t, r, "web-release"), &result)
	require.NoError(t, err)
	got := storedRelease(t, r, "web-release")
	require.Equal(t, pipelinesv1alpha1.ReleaseRolledBack, got.Status.Phase)
	require.Equal(t, "web-release-0", got.Status.RolledBackTo)
	require.False(t, r.shouldRollback(got))
}
