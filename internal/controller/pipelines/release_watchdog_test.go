package pipelines

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/clock"
)

func TestReleaseReconciler_refreshReleaseProgressCondition_marksStalled(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	r := &ReleaseReconciler{Clock: clock.NewFake(now)}
	release := &paprikav1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "app-release",
			Namespace:         "default",
			CreationTimestamp: metav1.NewTime(now.Add(-30 * time.Minute)),
		},
		Status: paprikav1.ReleaseStatus{
			Phase:        paprikav1.ReleasePromoting,
			CurrentStage: "app-prod",
			PromotionHistory: []paprikav1.PromotionEntry{{
				Stage:     "app-prod",
				Result:    "Pending",
				Timestamp: metav1.NewTime(now.Add(-11 * time.Minute)),
			}},
		},
	}

	changed, stalled := r.refreshReleaseProgressCondition(context.Background(), release)
	require.True(t, changed)
	require.True(t, stalled)

	cond := meta.FindStatusCondition(release.Status.Conditions, releaseProgressingCondition)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, releaseStalledReason, cond.Reason)

	changed, stalled = r.refreshReleaseProgressCondition(context.Background(), release)
	require.False(t, changed)
	require.True(t, stalled)
}

func TestReleaseReconciler_refreshReleaseProgressCondition_usesCanaryStepStart(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	stepStartedAt := metav1.NewTime(now.Add(-5 * time.Minute))
	r := &ReleaseReconciler{Clock: clock.NewFake(now)}
	release := &paprikav1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "app-release",
			Namespace:         "default",
			CreationTimestamp: metav1.NewTime(now.Add(-2 * time.Hour)),
		},
		Status: paprikav1.ReleaseStatus{
			Phase:               paprikav1.ReleaseCanarying,
			CanaryStepStartedAt: &stepStartedAt,
		},
	}

	changed, stalled := r.refreshReleaseProgressCondition(context.Background(), release)
	require.True(t, changed)
	require.False(t, stalled)

	cond := meta.FindStatusCondition(release.Status.Conditions, releaseProgressingCondition)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
	require.Equal(t, releaseProgressingReason, cond.Reason)
}

func TestReleaseReconciler_refreshReleaseProgressCondition_marksTerminal(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	r := &ReleaseReconciler{Clock: clock.NewFake(now)}
	release := &paprikav1.Release{
		ObjectMeta: metav1.ObjectMeta{Name: "app-release", Namespace: "default"},
		Status:     paprikav1.ReleaseStatus{Phase: paprikav1.ReleaseComplete},
	}

	changed, stalled := r.refreshReleaseProgressCondition(context.Background(), release)
	require.True(t, changed)
	require.False(t, stalled)

	cond := meta.FindStatusCondition(release.Status.Conditions, releaseProgressingCondition)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
	require.Equal(t, releaseTerminalReason, cond.Reason)
}

func TestReleaseResultWithWatchdogRequeue(t *testing.T) {
	t.Parallel()

	got := releaseResultWithWatchdogRequeue(ctrl.Result{}, true)
	require.Equal(t, releaseWatchdogRequeue, got.RequeueAfter)

	existing := ctrl.Result{RequeueAfter: 5 * time.Second}
	got = releaseResultWithWatchdogRequeue(existing, true)
	require.Equal(t, existing, got)

	got = releaseResultWithWatchdogRequeue(ctrl.Result{}, false)
	require.Equal(t, ctrl.Result{}, got)
}

func TestReleaseProgressStartedAtUsesResyncCondition(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	resyncedAt := metav1.NewTime(now.Add(-1 * time.Minute))
	release := &paprikav1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "app-release",
			Namespace:         "default",
			CreationTimestamp: metav1.NewTime(now.Add(-2 * time.Hour)),
		},
		Status: paprikav1.ReleaseStatus{
			Phase: paprikav1.ReleasePending,
			Conditions: []metav1.Condition{{
				Type:               releaseProgressingCondition,
				Status:             metav1.ConditionTrue,
				Reason:             releaseResyncReason,
				Message:            "release was reset for resync",
				LastTransitionTime: resyncedAt,
			}},
		},
	}

	require.Equal(t, resyncedAt.Time, releaseProgressStartedAt(release, now))
}
