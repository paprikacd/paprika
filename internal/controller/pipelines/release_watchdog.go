package pipelines

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/metrics"
)

const (
	releaseProgressingCondition = "Progressing"
	releaseProgressingReason    = "WithinProgressBudget"
	releaseResyncReason         = "ResyncRequested"
	releaseTerminalReason       = "TerminalPhase"
	releaseStalledReason        = "WatchdogStalled"
	releaseWatchdogRequeue      = 30 * time.Second
)

func (r *ReleaseReconciler) refreshReleaseProgressCondition(ctx context.Context, release *paprikav1.Release) (changed, stalled bool) {
	now := r.releaseWatchdogNow()

	if r.isReleaseTerminal(release) {
		return setReleaseProgressCondition(release, metav1.ConditionTrue, releaseTerminalReason, fmt.Sprintf("release reached terminal phase %s", release.Status.Phase)), false
	}

	phase := release.Status.Phase
	budget := releaseProgressBudget(phase)
	startedAt := releaseProgressStartedAt(release, now)
	phaseLabel := releaseProgressPhaseLabel(phase)

	if budget > 0 && now.Sub(startedAt) > budget {
		changed := setReleaseProgressCondition(release, metav1.ConditionFalse, releaseStalledReason, fmt.Sprintf("release has been %s longer than %s", phaseLabel, budget))
		if changed {
			metrics.ReleaseWatchdogStalled.Add(ctx, 1, metric.WithAttributes(
				attribute.String("phase", string(phase)),
				attribute.String("namespace", release.Namespace),
			))
		}
		return changed, true
	}

	return setReleaseProgressCondition(release, metav1.ConditionTrue, releaseProgressingReason, "release is within progressing budget for "+phaseLabel), false
}

func setReleaseProgressCondition(release *paprikav1.Release, status metav1.ConditionStatus, reason, message string) bool {
	before := meta.FindStatusCondition(release.Status.Conditions, releaseProgressingCondition)
	beforeStatus := metav1.ConditionUnknown
	beforeReason := ""
	beforeMessage := ""
	if before != nil {
		beforeStatus = before.Status
		beforeReason = before.Reason
		beforeMessage = before.Message
	}

	meta.SetStatusCondition(&release.Status.Conditions, metav1.Condition{
		Type:               releaseProgressingCondition,
		Status:             status,
		Reason:             reason,
		Message:            message,
		LastTransitionTime: metav1.Now(),
	})
	return before == nil || beforeStatus != status || beforeReason != reason || beforeMessage != message
}

func (r *ReleaseReconciler) releaseWatchdogNow() time.Time {
	if r.Clock != nil {
		return r.Clock.Now()
	}
	return time.Now()
}

func releaseProgressBudget(phase paprikav1.ReleasePhase) time.Duration {
	switch phase {
	case "":
		return 2 * time.Minute
	case paprikav1.ReleasePending:
		return 2 * time.Minute
	case paprikav1.ReleasePromoting:
		return 10 * time.Minute
	case paprikav1.ReleaseAwaitingApproval:
		return 24 * time.Hour
	case paprikav1.ReleaseCanarying:
		return 30 * time.Minute
	case paprikav1.ReleaseVerifying:
		return 5 * time.Minute
	case paprikav1.ReleaseComplete, paprikav1.ReleaseFailed, paprikav1.ReleaseRolledBack, paprikav1.ReleaseSuperseded:
		return 0
	default:
		return 0
	}
}

//nolint:cyclop // the progress clock falls back through canary step, promotion history, resync marker and creation time.
func releaseProgressStartedAt(release *paprikav1.Release, fallback time.Time) time.Time {
	if release.Status.Phase == paprikav1.ReleaseCanarying && release.Status.CanaryStepStartedAt != nil {
		return release.Status.CanaryStepStartedAt.Time
	}

	for i := len(release.Status.PromotionHistory) - 1; i >= 0; i-- {
		entry := release.Status.PromotionHistory[i]
		if !entry.Timestamp.IsZero() && (release.Status.CurrentStage == "" || entry.Stage == release.Status.CurrentStage) {
			return entry.Timestamp.Time
		}
	}

	if cond := meta.FindStatusCondition(release.Status.Conditions, releaseProgressingCondition); cond != nil &&
		cond.Reason == releaseResyncReason &&
		!cond.LastTransitionTime.IsZero() {
		return cond.LastTransitionTime.Time
	}

	if !release.CreationTimestamp.IsZero() {
		return release.CreationTimestamp.Time
	}
	return fallback
}

func releaseProgressPhaseLabel(phase paprikav1.ReleasePhase) string {
	if phase == "" {
		return "initializing"
	}
	return string(phase)
}

func releaseResultWithWatchdogRequeue(result ctrl.Result, stalled bool) ctrl.Result {
	if !stalled || result.RequeueAfter > 0 {
		return result
	}
	result.RequeueAfter = releaseWatchdogRequeue
	return result
}
