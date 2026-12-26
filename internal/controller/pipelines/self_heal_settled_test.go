package pipelines

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	api "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/health"
)

// settledFixture is an application that asks for rollback on failed health and
// whose service stops answering, as it does when its node goes away.
func settledFixture(t *testing.T, threshold int, releaseAge time.Duration) (*ApplicationReconciler, *api.Application, *time.Time) {
	t.Helper()
	stalled := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(stalled.Close)

	now := selfHealTestNow
	app := selfHealApp(api.ApplicationHealthy, api.HealthHealthy, 0)
	if threshold > 0 {
		setHealthFailureThreshold(t, app.Spec.SelfHeal, threshold)
	}
	app.Spec.HealthChecks = []api.HealthCheck{{
		Name: "api-health", Interval: "30s", Expression: "http.statusCode == 200",
		HTTPProbe: &api.HTTPProbe{URL: stalled.URL, Timeout: 1},
	}}
	release := selfHealReleaseWithOnFailure("release-1", api.ReleaseComplete, &api.FailureAction{Action: rollbackAction})
	release.CreationTimestamp = metav1.NewTime(now.Add(-releaseAge))

	scheme := runtime.NewScheme()
	require.NoError(t, api.AddToScheme(scheme))
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app, release).WithStatusSubresource(app, release).Build()
	r := selfHealReconciler(cl)
	r.HealthEval = health.NewCELEvaluator()
	r.now = func() time.Time { return now }
	return r, app, &now
}

func observeHealth(ctx context.Context, t *testing.T, r *ApplicationReconciler, app *api.Application) {
	t.Helper()
	require.NoError(t, r.reconcileHealthStatus(ctx, app))
	require.Equal(t, api.HealthDegraded, app.Status.Health)
	require.NoError(t, r.reconcileSelfHeal(ctx, app))
}

// One probe timed out twelve days after the release finished, because the
// node was failing. The release had nothing to do with it.
func TestSelfHealKeepsAnOldReleaseWhenOneProbeTimesOut(t *testing.T) {
	r, app, _ := settledFixture(t, 0, 12*24*time.Hour)
	observeHealth(t.Context(), t, r, app)
	requireNoAnnotation(t, r, rollbackAnnotation)
}

// The failure threshold alone doesn't help: a node that is away for a minute
// fails three checks in a row.
func TestSelfHealKeepsASettledReleaseThroughAnOutageLongerThanTheThreshold(t *testing.T) {
	r, app, now := settledFixture(t, 3, 12*time.Minute)
	for range 3 {
		observeHealth(t.Context(), t, r, app)
		*now = now.Add(30 * time.Second)
	}
	require.EqualValues(t, 3, app.Status.HealthChecks[0].ConsecutiveFailures)
	requireNoAnnotation(t, r, rollbackAnnotation)
	require.Nil(t, app.Status.LastSelfHealTime, "doing nothing must not start a cooldown")
	condition := meta.FindStatusCondition(app.Status.Conditions, selfHealConditionType)
	require.Equal(t, metav1.ConditionFalse, condition.Status)
	require.Equal(t, "ReleaseSettled", condition.Reason)
	recorder, ok := r.EventRecorder.(*record.FakeRecorder)
	require.True(t, ok)
	require.Len(t, recorder.Events, 1, "the reason is reported once, not on every check")
	require.Contains(t, <-recorder.Events, "was not rolled back")
}

func TestSelfHealRollsBackWithinTheHealthRevertWindow(t *testing.T) {
	for _, tc := range []struct {
		name       string
		window     string
		releaseAge time.Duration
	}{
		{"fresh release, default window", "", 5 * time.Minute},
		{"longer window", "24h", 12 * time.Hour},
		{"no limit", "0s", 12 * 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, app, _ := settledFixture(t, 0, tc.releaseAge)
			app.Spec.SelfHeal.HealthRevertWindow = tc.window
			observeHealth(t.Context(), t, r, app)
			requireAnnotation(t, r, rollbackAnnotation, strconv.FormatInt(selfHealTestNow.Unix(), 10))
		})
	}
}

// The window starts when the release completed, not when it was created: a
// release can wait days for an approval.
func TestReleaseSettledCountsFromCompletion(t *testing.T) {
	r := &ApplicationReconciler{now: func() time.Time { return selfHealTestNow }}
	app := selfHealApp(api.ApplicationHealthy, api.HealthDegraded, 0)
	release := selfHealRelease("release-1", api.ReleaseComplete)
	release.CreationTimestamp = metav1.NewTime(selfHealTestNow.Add(-72 * time.Hour))

	_, settled := r.releaseSettled(app, release)
	require.True(t, settled, "without a completion time, age counts")

	completed := metav1.NewTime(selfHealTestNow.Add(-time.Minute))
	release.Status.CompletedAt = &completed
	_, settled = r.releaseSettled(app, release)
	require.False(t, settled)
}

func TestReleaseRecordsWhenItCompletedAndARetryClearsIt(t *testing.T) {
	release := selfHealRelease("release-1", api.ReleaseVerifying)
	scheme := runtime.NewScheme()
	require.NoError(t, api.AddToScheme(scheme))
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(release).WithStatusSubresource(release).Build()
	r := &ReleaseReconciler{client: cl}
	result := resultSuccess

	_, err := r.completeRelease(t.Context(), release, &result)
	require.NoError(t, err)
	stored := &api.Release{}
	require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(release), stored))
	require.NotNil(t, stored.Status.CompletedAt)
	require.WithinDuration(t, time.Now(), stored.Status.CompletedAt.Time, time.Minute)

	stored.Annotations = map[string]string{resyncAnnotation: "1"}
	require.NoError(t, cl.Update(t.Context(), stored))
	_, handled, err := r.handleResyncAnnotation(t.Context(), stored, &result)
	require.NoError(t, err)
	require.True(t, handled)
	require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(release), stored))
	require.Nil(t, stored.Status.CompletedAt)
}

// A rollback spends the whole retry budget at once, so the message must not
// claim retries that never ran.
func TestRolledBackReleaseDoesNotClaimFailedRetries(t *testing.T) {
	app := selfHealApp(api.ApplicationRolledBack, api.HealthHealthy, 0)
	release := selfHealRelease("release-1", api.ReleaseRolledBack)
	release.Annotations = map[string]string{autoRetryCountAnnotation: "3"}
	setReleaseRetriesExhaustedCondition(app, release)
	message := meta.FindStatusCondition(app.Status.Conditions, releaseRetriesExhaustedCondition).Message
	require.Contains(t, message, "was rolled back and is not retried automatically")
	require.NotContains(t, message, "failed 3")

	release.Status.Phase = api.ReleaseFailed
	setReleaseRetriesExhaustedCondition(app, release)
	message = meta.FindStatusCondition(app.Status.Conditions, releaseRetriesExhaustedCondition).Message
	require.Contains(t, message, "failed 3 automatic retries")
}
