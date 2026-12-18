package controller

import (
	"testing"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/rollout/core"
)

type stubRolloutStreamGuardian struct {
	ensured   int
	completed int
	verdict   string
	reason    string
	capsuleID string
}

func (s *stubRolloutStreamGuardian) EnsureRolloutWatch(_, _, _, _, _, _, _ string) {
	s.ensured++
}

func (s *stubRolloutStreamGuardian) EvaluateRolloutVerdict(_, _, _ string) (verdict, reason, capsuleID string) {
	return s.verdict, s.reason, s.capsuleID
}

func (s *stubRolloutStreamGuardian) CompleteRolloutWatch(_, _, _ string) {
	s.completed++
}

func TestRolloutReconciler_ApplyStreamGuardianClosedLoop(t *testing.T) {
	t.Run("rollback verdict aborts rollout with linked capsule", func(t *testing.T) {
		guard := &stubRolloutStreamGuardian{
			verdict:   "rollback",
			reason:    "2 novel canary-only error templates",
			capsuleID: "cap-oom-1234",
		}
		rec := &RolloutReconciler{StreamGuardian: guard}
		ro := &rolloutsv1alpha1.Rollout{
			ObjectMeta: metav1.ObjectMeta{Name: "checkout-api", Namespace: "commerce"},
			Spec: rolloutsv1alpha1.RolloutSpec{
				Target: rolloutsv1alpha1.RolloutTarget{Kind: "Deployment", Name: "checkout-api"},
			},
			Status: rolloutsv1alpha1.RolloutStatus{
				StableRS: "checkout-stable", CanaryRS: "checkout-canary", CurrentPodHash: "rev-42",
			},
		}
		res := &core.SyncResult{Action: core.ActionStep}
		rec.applyStreamGuardian(ro, res, logr.Discard())

		assert.Equal(t, 1, guard.ensured)
		assert.True(t, ro.Status.Abort)
		assert.Equal(t, core.ActionAbort, res.Action)
		require.NotEmpty(t, ro.Status.Conditions)
		assert.Equal(t, "StreamingGuardAbort", ro.Status.Conditions[0].Reason)
		assert.Contains(t, ro.Status.Conditions[0].Message, "cap-oom-1234")
	})

	t.Run("hold verdict pauses canary step advancement", func(t *testing.T) {
		guard := &stubRolloutStreamGuardian{
			verdict:   "hold",
			reason:    "1 novel canary-only error template",
			capsuleID: "cap-hold-99",
		}
		rec := &RolloutReconciler{StreamGuardian: guard}
		ro := &rolloutsv1alpha1.Rollout{
			ObjectMeta: metav1.ObjectMeta{Name: "checkout-api", Namespace: "commerce"},
		}
		res := &core.SyncResult{Action: core.ActionStep}
		rec.applyStreamGuardian(ro, res, logr.Discard())

		assert.False(t, ro.Status.Abort)
		assert.Equal(t, core.ActionPause, res.Action)
		require.NotEmpty(t, ro.Status.Conditions)
		assert.Equal(t, "StreamingGuardHold", ro.Status.Conditions[0].Reason)
	})

	t.Run("terminal action completes watch and releases pin", func(t *testing.T) {
		guard := &stubRolloutStreamGuardian{verdict: "healthy"}
		rec := &RolloutReconciler{StreamGuardian: guard}
		ro := &rolloutsv1alpha1.Rollout{
			ObjectMeta: metav1.ObjectMeta{Name: "checkout-api", Namespace: "commerce"},
		}
		rec.applyStreamGuardian(ro, &core.SyncResult{Action: core.ActionComplete}, logr.Discard())
		assert.Equal(t, 1, guard.completed)
		assert.Equal(t, 0, guard.ensured)
	})
}
