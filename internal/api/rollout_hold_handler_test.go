package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/rollout/core"
)

func TestHoldAndResumeRollout(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	srv := newRolloutTestServer(t, now, sampleF20Rollout(now))
	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "sre-alice@example.com"})
	key := client.ObjectKey{Namespace: "payments", Name: "checkout-api"}

	held, err := srv.HoldRollout(ctx, connect.NewRequest(&paprikav1.HoldRolloutRequest{
		Namespace: key.Namespace, Name: key.Name, Reason: " error rate looks odd ",
	}))
	require.NoError(t, err)
	require.True(t, held.Msg.Rollout.Paused)
	require.True(t, held.Msg.Hold.Held)
	require.Equal(t, "sre-alice@example.com", held.Msg.Hold.HeldBy)
	require.Equal(t, "error rate looks odd", held.Msg.Hold.Reason)
	require.Equal(t, now.UnixMilli(), held.Msg.Hold.HeldAtUnixMs)
	require.Zero(t, held.Msg.Hold.ExpiresAtUnixMs)

	// The hold is the operator's, not the manifest's.
	var stored rolloutsv1alpha1.Rollout
	require.NoError(t, srv.client.Get(ctx, key, &stored))
	require.False(t, stored.Spec.Paused)
	require.Contains(t, stored.Annotations, core.HoldAnnotation)
	require.Equal(t, "ManualHold", stored.Status.DecisionReceipts[0].Reason)

	read, err := srv.GetRollout(ctx, connect.NewRequest(&paprikav1.GetRolloutRequest{Namespace: key.Namespace, Name: key.Name}))
	require.NoError(t, err)
	require.True(t, read.Msg.Rollout.Paused)

	// A promote would wait there and move the rollout on once it is resumed.
	_, err = srv.PromoteRollout(ctx, connect.NewRequest(&paprikav1.PromoteRolloutRequest{Namespace: key.Namespace, Name: key.Name}))
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	resumed, err := srv.ResumeRollout(ctx, connect.NewRequest(&paprikav1.ResumeRolloutRequest{Namespace: key.Namespace, Name: key.Name}))
	require.NoError(t, err)
	require.False(t, resumed.Msg.Rollout.Paused)
	require.NoError(t, srv.client.Get(ctx, key, &stored))
	require.NotContains(t, stored.Annotations, core.HoldAnnotation)

	_, err = srv.ResumeRollout(ctx, connect.NewRequest(&paprikav1.ResumeRolloutRequest{Namespace: key.Namespace, Name: key.Name}))
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	require.ErrorContains(t, err, "not held")
}

func TestHoldRolloutRefusals(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	tests := map[string]struct {
		change func(*rolloutsv1alpha1.Rollout)
		req    *paprikav1.HoldRolloutRequest
		want   connect.Code
	}{
		"finished": {
			change: func(ro *rolloutsv1alpha1.Rollout) { ro.Status.Phase = rolloutsv1alpha1.RolloutPhaseHealthy },
			req:    &paprikav1.HoldRolloutRequest{Namespace: "payments", Name: "checkout-api"},
			want:   connect.CodeFailedPrecondition,
		},
		"abort asked for": {
			change: func(ro *rolloutsv1alpha1.Rollout) {
				ro.Annotations = map[string]string{core.AbortAnnotation: "1"}
			},
			req:  &paprikav1.HoldRolloutRequest{Namespace: "payments", Name: "checkout-api"},
			want: connect.CodeFailedPrecondition,
		},
		"already over": {
			req:  &paprikav1.HoldRolloutRequest{Namespace: "payments", Name: "checkout-api", ExpiresAtUnixMs: now.UnixMilli()},
			want: connect.CodeInvalidArgument,
		},
		"missing": {
			req:  &paprikav1.HoldRolloutRequest{Namespace: "payments", Name: "nothing-here"},
			want: connect.CodeNotFound,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ro := sampleF20Rollout(now)
			if test.change != nil {
				test.change(ro)
			}
			_, err := newRolloutTestServer(t, now, ro).HoldRollout(context.Background(), connect.NewRequest(test.req))
			require.Equal(t, test.want, connect.CodeOf(err))
		})
	}
}

func TestExpiredHoldNoLongerCounts(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	over := now.Add(-time.Second)
	ro := sampleF20Rollout(now)
	require.NoError(t, core.SetHold(ro, &core.Hold{By: "alice", At: now.Add(-time.Hour), ExpiresAt: &over}))
	require.False(t, rolloutPaused(ro, now))
	require.False(t, rolloutHoldToProto(ro, now).Held)
}

func TestResumeLeavesAManifestPauseAlone(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	ro := sampleF20Rollout(now)
	ro.Spec.Paused = true
	_, err := newRolloutTestServer(t, now, ro).ResumeRollout(context.Background(), connect.NewRequest(&paprikav1.ResumeRolloutRequest{
		Namespace: "payments", Name: "checkout-api",
	}))
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	require.ErrorContains(t, err, "spec.paused")
}
