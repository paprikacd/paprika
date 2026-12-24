package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/engine"
)

func newRolloutTestServer(t *testing.T, now time.Time, objs ...runtime.Object) *PaprikaServer {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, rolloutsv1alpha1.AddToScheme(scheme))

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithRuntimeObjects(objs...).
		WithStatusSubresource(&rolloutsv1alpha1.Rollout{}).
		Build()

	return NewPaprikaServer(cl, nil, WithClock(clock.NewFake(now)))
}

func sampleF20Rollout(now time.Time) *rolloutsv1alpha1.Rollout {
	ro := &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "checkout-api",
			Namespace:         "payments",
			CreationTimestamp: metav1.NewTime(now.Add(-5 * time.Minute)),
			Labels: map[string]string{
				engine.ApplicationNameLabelKey:    "checkout-api",
				"app.paprika.io/release":          "rls-1042",
				engine.RolloutPolicyAnnotationKey: "rollout-policy-03",
			},
		},
		Spec: rolloutsv1alpha1.RolloutSpec{
			Replicas: ptr(int32(4)),
			Target:   rolloutsv1alpha1.RolloutTarget{Kind: "Deployment", Name: "checkout-api"},
			Strategy: rolloutsv1alpha1.RolloutStrategy{
				Type: "Canary",
				Canary: &rolloutsv1alpha1.CanaryStrategy{
					Steps: []rolloutsv1alpha1.CanaryStep{
						{SetWeight: 5},
						{SetWeight: 25},
					},
				},
			},
		},
		Status: rolloutsv1alpha1.RolloutStatus{
			Phase:               rolloutsv1alpha1.RolloutPhasePaused,
			CurrentStepIndex:    0,
			CurrentStepWeight:   5,
			CurrentPodHash:      "7d4f8a12",
			StableRS:            "checkout-api-stable-6b9c",
			CanaryRS:            "checkout-api-canary-7d4f8a12",
			StableReadyReplicas: 3,
			CanaryReadyReplicas: 1,
		},
	}

	errThresh := 1.0
	errObs := 0.8
	latThresh := 300.0
	latObs := 340.0
	cov := 100.0
	fresh := int64(15)
	obsAt := metav1.NewTime(now.Add(-15 * time.Second))

	checks := []rolloutsv1alpha1.RolloutCheckEvidence{
		{
			Name:              "Error ratio",
			CheckType:         "prometheus",
			Metric:            "error_ratio",
			Unit:              "%",
			ThresholdOperator: "<=",
			ThresholdValue:    &errThresh,
			ObservedValue:     &errObs,
			Samples:           10000,
			Failures:          80,
			CoveragePercent:   &cov,
			WindowSeconds:     300,
			FreshnessSeconds:  &fresh,
			Source:            "svc-gateway",
			Outcome:           rolloutsv1alpha1.RolloutCheckPass,
			Authority:         rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
			Eligible:          true,
			ObservedAt:        &obsAt,
			Summary:           "Observed 80 failures across 10,000 requests (0.8%), within threshold <= 1%.",
		},
		{
			Name:              "Latency p95",
			CheckType:         "prometheus",
			Metric:            "latency_p95",
			Unit:              "ms",
			ThresholdOperator: "<=",
			ThresholdValue:    &latThresh,
			ObservedValue:     &latObs,
			Samples:           10000,
			CoveragePercent:   &cov,
			WindowSeconds:     300,
			FreshnessSeconds:  &fresh,
			Source:            "svc-gateway",
			Outcome:           rolloutsv1alpha1.RolloutCheckFail,
			Authority:         rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
			Eligible:          true,
			ObservedAt:        &obsAt,
			Summary:           "Observed latency p95 (340 ms) exceeds the threshold (<= 300 ms).",
		},
		engine.BuildReadyReplicasCheck(ro, now),
	}

	// Add an older receipt first, then the current blocked receipt.
	older := engine.EvaluateRolloutDecision(ro, []rolloutsv1alpha1.RolloutCheckEvidence{engine.BuildReadyReplicasCheck(ro, now.Add(-2*time.Minute))}, "rollout-controller", now.Add(-2*time.Minute))
	engine.AppendRolloutDecisionReceipt(&ro.Status, &older, 32)
	current := engine.EvaluateRolloutDecision(ro, checks, "rollout-controller", now)
	engine.AppendRolloutDecisionReceipt(&ro.Status, &current, 32)
	return ro
}

func TestGetRolloutDecisionEvidence_TypedReceiptAndHistoricalNonAuthorization(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	ro := sampleF20Rollout(now)
	srv := newRolloutTestServer(t, now, ro)

	resp, err := srv.GetRolloutDecisionEvidence(context.Background(), connect.NewRequest(&paprikav1.GetRolloutDecisionEvidenceRequest{
		Namespace: "payments",
		Name:      "checkout-api",
	}))
	require.NoError(t, err)
	msg := resp.Msg
	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, msg.State)
	require.Equal(t, int32(5), msg.CanaryTrafficPercent)
	require.Equal(t, "rls-1042", msg.LiveReleaseName)
	require.Equal(t, "rollout-policy-03", msg.LivePolicyId)
	require.Equal(t, engine.RolloutDecisionGovernanceNotice, msg.GovernanceNotice)
	require.True(t, msg.SelectedMatchesLive)
	require.False(t, msg.AdvanceAvailable)
	require.Equal(t, "Unavailable — decision is Blocked.", msg.AdvanceUnavailableReason)

	require.NotNil(t, msg.CurrentReceipt)
	require.True(t, msg.CurrentReceipt.Persisted)
	require.Equal(t, paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_BLOCKED, msg.CurrentReceipt.Outcome)
	require.Equal(t, paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_AUTOMATED_CHECK, msg.CurrentReceipt.Authority)
	require.Equal(t, uint32(2), msg.CurrentReceipt.PassedChecks)
	require.Equal(t, uint32(1), msg.CurrentReceipt.FailedChecks)
	require.Len(t, msg.CurrentReceipt.Checks, 3)
	require.Len(t, msg.Receipts, 2)
	require.Equal(t, uint32(32), msg.RetentionLimit)

	// Selecting the older receipt (which had Allowed outcome) must NEVER authorize advance.
	olderID := msg.Receipts[1].Id
	histResp, err := srv.GetRolloutDecisionEvidence(context.Background(), connect.NewRequest(&paprikav1.GetRolloutDecisionEvidenceRequest{
		Namespace: "payments",
		Name:      "checkout-api",
		ReceiptId: olderID,
	}))
	require.NoError(t, err)
	require.Equal(t, olderID, histResp.Msg.CurrentReceipt.Id)
	require.Equal(t, paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_ALLOWED, histResp.Msg.CurrentReceipt.Outcome)
	require.False(t, histResp.Msg.AdvanceAvailable)
	require.Contains(t, histResp.Msg.AdvanceUnavailableReason, "historical receipt")
}

func TestGetRolloutDecisionEvidence_SynthesizedMissingNeverPasses(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	ro := &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{Name: "billing", Namespace: "payments"},
		Spec: rolloutsv1alpha1.RolloutSpec{
			Replicas: ptr(int32(2)),
			Strategy: rolloutsv1alpha1.RolloutStrategy{
				Type: "Canary",
				Canary: &rolloutsv1alpha1.CanaryStrategy{
					Steps: []rolloutsv1alpha1.CanaryStep{{SetWeight: 10}},
					Analysis: &rolloutsv1alpha1.RolloutAnalysis{
						Checks: []rolloutsv1alpha1.AnalysisCheck{
							{Name: "Error rate", Type: "prometheus", Address: "http://prom:9090", Query: "err", Threshold: "0.01"},
						},
					},
				},
			},
		},
		Status: rolloutsv1alpha1.RolloutStatus{
			Phase:               rolloutsv1alpha1.RolloutPhaseProgressing,
			StableRS:            "billing-stable-111",
			StableReadyReplicas: 2,
		},
	}
	srv := newRolloutTestServer(t, now, ro)

	resp, err := srv.GetRolloutDecisionEvidence(context.Background(), connect.NewRequest(&paprikav1.GetRolloutDecisionEvidenceRequest{
		Namespace: "payments",
		Name:      "billing",
	}))
	require.NoError(t, err)
	require.False(t, resp.Msg.CurrentReceipt.Persisted)
	require.Equal(t, paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_INCONCLUSIVE, resp.Msg.CurrentReceipt.Outcome)
	require.Equal(t, paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_MISSING, resp.Msg.CurrentReceipt.Checks[0].Outcome)
	require.False(t, resp.Msg.CurrentReceipt.Checks[0].Eligible)
	require.False(t, resp.Msg.AdvanceAvailable)
}

func TestPromoteAndAbortRecordHumanAuthorityAndLiveHistory(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	ro := sampleF20Rollout(now)
	srv := newRolloutTestServer(t, now.Add(time.Minute), ro)

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{
		Subject: "sre-alice@example.com",
	})

	_, err := srv.PromoteRollout(ctx, connect.NewRequest(&paprikav1.PromoteRolloutRequest{
		Namespace: "payments",
		Name:      "checkout-api",
	}))
	require.NoError(t, err)

	evResp, err := srv.GetRolloutDecisionEvidence(ctx, connect.NewRequest(&paprikav1.GetRolloutDecisionEvidenceRequest{
		Namespace: "payments",
		Name:      "checkout-api",
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_HUMAN_APPROVAL, evResp.Msg.CurrentReceipt.Authority)
	require.Equal(t, "sre-alice@example.com", evResp.Msg.CurrentReceipt.Actor)
	require.Equal(t, paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_ALLOWED, evResp.Msg.CurrentReceipt.Outcome)
	require.Len(t, evResp.Msg.Receipts, 3)

	// ListRolloutHistory now returns live durable records with retention horizon and stats.
	ns := "payments"
	histResp, err := srv.ListRolloutHistory(ctx, connect.NewRequest(&paprikav1.ListRolloutHistoryRequest{
		Namespace: &ns,
		PageSize:  10,
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, histResp.Msg.State)
	require.Equal(t, uint32(32), histResp.Msg.RetentionLimit)
	require.Len(t, histResp.Msg.Entries, 3)
	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, histResp.Msg.Stats.State)
	require.Equal(t, uint64(3), histResp.Msg.Stats.Total)
	require.Equal(t, "sre-alice@example.com", histResp.Msg.Entries[0].TriggeredBy)

	// Abort records a distinct human abort decision and blocks further promotion.
	_, err = srv.AbortRollout(ctx, connect.NewRequest(&paprikav1.AbortRolloutRequest{
		Namespace: "payments",
		Name:      "checkout-api",
	}))
	require.NoError(t, err)

	// Simulate controller latching phase=Aborted and verify PromoteRollout refuses.
	var latest rolloutsv1alpha1.Rollout
	require.NoError(t, srv.client.Get(ctx, client.ObjectKey{Namespace: "payments", Name: "checkout-api"}, &latest))
	latest.Status.Phase = rolloutsv1alpha1.RolloutPhaseAborted
	latest.Status.Abort = true
	require.NoError(t, srv.client.Status().Update(ctx, &latest))

	_, err = srv.PromoteRollout(ctx, connect.NewRequest(&paprikav1.PromoteRolloutRequest{
		Namespace: "payments",
		Name:      "checkout-api",
	}))
	require.Error(t, err)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestPromoteRefusesARollingUpdate(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	ro := sampleF20Rollout(now)
	ro.Spec.Strategy = rolloutsv1alpha1.RolloutStrategy{Type: "Rolling", Rolling: &rolloutsv1alpha1.RollingStrategy{}}
	srv := newRolloutTestServer(t, now.Add(time.Minute), ro)

	_, err := srv.PromoteRollout(context.Background(), connect.NewRequest(&paprikav1.PromoteRolloutRequest{
		Namespace: "payments",
		Name:      "checkout-api",
	}))
	require.Error(t, err)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	require.ErrorContains(t, err, "nothing to promote")

	var latest rolloutsv1alpha1.Rollout
	require.NoError(t, srv.client.Get(context.Background(), client.ObjectKey{Namespace: "payments", Name: "checkout-api"}, &latest))
	require.NotContains(t, latest.Annotations, "paprika.io/promote")
}
