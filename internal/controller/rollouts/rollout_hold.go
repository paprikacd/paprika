package controller

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/rollout/core"
)

// pausedCondition is True while a Rollout is paused or held. Its transition
// time is when the clock stopped, so the wait is not counted against a step.
const pausedCondition = "RolloutPaused"

// reconcilePause keeps a paused or held Rollout where it is. It reports false
// when there is nothing to keep still, after giving the time spent waiting back
// to the step that was running. An abort always goes through.
func (r *RolloutReconciler) reconcilePause(ctx context.Context, ro *rolloutsv1alpha1.Rollout) (bool, ctrl.Result, error) {
	now := r.nowUTC()
	hold := core.HoldOf(ro)
	held := hold.Active(now)
	aborted := core.IsAborted(ro, &ro.Status)
	if aborted || (!held && !ro.Spec.Paused) {
		// An abort ends the hold too, or the next version would start held.
		if hold != nil && (aborted || !held) {
			if err := r.clearHold(ctx, ro); err != nil {
				return false, ctrl.Result{}, err
			}
		}
		restartClock(ro, now)
		return false, ctrl.Result{}, nil
	}

	reason, message := "Paused", "Paused by spec.paused"
	if held {
		reason, message = "Held", hold.Message()
	}
	ro.Status.Phase = rolloutsv1alpha1.RolloutPhasePaused
	ro.Status.Message = message
	meta.SetStatusCondition(&ro.Status.Conditions, metav1.Condition{
		Type:               pausedCondition,
		Status:             metav1.ConditionTrue,
		Reason:             reason,
		Message:            message,
		LastTransitionTime: metav1.NewTime(now),
	})
	if err := r.patchStatus(ctx, ro); err != nil {
		return true, ctrl.Result{}, err
	}
	r.publishRolloutEvent(ctx, ro)

	result := ctrl.Result{}
	if held && hold.ExpiresAt != nil {
		// A second late rather than a moment early, when the hold still stands.
		result.RequeueAfter = hold.ExpiresAt.Sub(now) + time.Second
	}
	return true, result, nil
}

// clearHold removes a hold that is over, so it can't be mistaken for a live one.
func (r *RolloutReconciler) clearHold(ctx context.Context, ro *rolloutsv1alpha1.Rollout) error {
	// The write answers with the stored object, so it goes through a copy: ro
	// already carries status this reconcile has yet to save.
	updated := ro.DeepCopy()
	delete(updated.Annotations, core.HoldAnnotation)
	patch := client.MergeFromWithOptions(ro.DeepCopy(), client.MergeFromWithOptimisticLock{})
	if err := r.Client.Patch(ctx, updated, patch); err != nil {
		return fmt.Errorf("clearing finished hold: %w", err)
	}
	ro.Annotations = updated.Annotations
	ro.ResourceVersion = updated.ResourceVersion
	return nil
}

// restartClock moves the timers a strategy waits on past the time the Rollout
// stood still. Otherwise a step whose wait ran out during a hold would move on
// the moment the hold was lifted.
func restartClock(ro *rolloutsv1alpha1.Rollout, now time.Time) {
	paused := meta.FindStatusCondition(ro.Status.Conditions, pausedCondition)
	if paused == nil {
		return
	}
	for _, started := range []*metav1.Time{ro.Status.CurrentStepStartedAt, ro.Status.PreviewHealthyAt} {
		if started == nil {
			continue
		}
		since := paused.LastTransitionTime.Time
		if started.After(since) {
			since = started.Time
		}
		if stood := now.Sub(since); stood > 0 {
			*started = metav1.NewTime(started.Add(stood))
		}
	}
	removeCondition(ro, pausedCondition)
}
