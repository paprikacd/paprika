package engine

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
)

func testCanaryRollout() *rolloutsv1alpha1.Rollout {
	return &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout-api",
			Namespace: "payments",
			Labels: map[string]string{
				"app.paprika.io/release":   "rls-1042",
				RolloutPolicyAnnotationKey: "rollout-policy-03",
			},
		},
		Spec: rolloutsv1alpha1.RolloutSpec{
			Replicas: ptr.To(int32(4)),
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
}

func TestEvaluateRolloutDecision_SyntheticFixtureAndInvariants(t *testing.T) {
	t.Parallel()

	ro := testCanaryRollout()
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

	errThresh := 1.0
	errObs := 0.8
	latThresh := 300.0
	latObs := 340.0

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
			Outcome:           rolloutsv1alpha1.RolloutCheckPass,
			Authority:         rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
			Eligible:          true,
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
			Outcome:           rolloutsv1alpha1.RolloutCheckFail,
			Authority:         rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
			Eligible:          true,
		},
		BuildReadyReplicasCheck(ro, now),
	}

	receipt := EvaluateRolloutDecision(ro, checks, "rollout-controller", now)
	require.Equal(t, "rls-1042", receipt.ReleaseName)
	require.Equal(t, "7d4f8a12", receipt.ReleaseRevision)
	require.Equal(t, "Canary — 5% of traffic", receipt.Stage)
	require.Equal(t, "rollout-policy-03", receipt.PolicyID)
	require.NotEmpty(t, receipt.PolicyHash)
	require.Equal(t, rolloutsv1alpha1.RolloutDecisionBlocked, receipt.Outcome)
	require.Equal(t, rolloutsv1alpha1.RolloutAuthorityAutomatedCheck, receipt.Authority)
	require.Equal(t, int32(2), receipt.PassedChecks)
	require.Equal(t, int32(1), receipt.FailedChecks)
	require.Equal(t, int32(0), receipt.IneligibleChecks)
}

func TestEvaluateRolloutDecision_IneligibleEvidenceNeverPasses(t *testing.T) {
	t.Parallel()

	ro := testCanaryRollout()
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

	nonPassOutcomes := []rolloutsv1alpha1.RolloutCheckOutcome{
		rolloutsv1alpha1.RolloutCheckMissing,
		rolloutsv1alpha1.RolloutCheckStale,
		rolloutsv1alpha1.RolloutCheckPartial,
		rolloutsv1alpha1.RolloutCheckError,
		rolloutsv1alpha1.RolloutCheckInconclusive,
	}

	for _, outcome := range nonPassOutcomes {
		t.Run(string(outcome), func(t *testing.T) {
			t.Parallel()
			checks := []rolloutsv1alpha1.RolloutCheckEvidence{
				{
					Name:      "Error ratio",
					CheckType: "prometheus",
					Outcome:   outcome,
					Authority: rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
					Eligible:  true, // intentionally wrong input to prove normalizer enforces false
				},
			}
			receipt := EvaluateRolloutDecision(ro, checks, "rollout-controller", now)
			require.Equal(t, rolloutsv1alpha1.RolloutDecisionInconclusive, receipt.Outcome)
			require.Equal(t, int32(0), receipt.PassedChecks)
			require.Equal(t, int32(1), receipt.IneligibleChecks)
			require.False(t, receipt.Checks[0].Eligible)
		})
	}
}

func TestEvaluateRolloutDecision_DistinctAuthoritiesAndDryRunNonBlocking(t *testing.T) {
	t.Parallel()

	ro := testCanaryRollout()
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

	checks := []rolloutsv1alpha1.RolloutCheckEvidence{
		BuildReadyReplicasCheck(ro, now),
		{
			Name:      "Shadow latency probe",
			CheckType: "prometheus",
			Outcome:   rolloutsv1alpha1.RolloutCheckFail,
			DryRun:    true,
			Eligible:  true,
		},
	}

	autoReceipt := EvaluateRolloutDecision(ro, checks, "rollout-controller", now)
	require.Equal(t, rolloutsv1alpha1.RolloutDecisionAllowed, autoReceipt.Outcome)
	require.Equal(t, rolloutsv1alpha1.RolloutAuthorityAutomatedCheck, autoReceipt.Authority)
	require.Equal(t, int32(1), autoReceipt.PassedChecks)
	require.Equal(t, int32(0), autoReceipt.FailedChecks)
	require.Equal(t, int32(1), autoReceipt.DryRunChecks)
	require.Equal(t, rolloutsv1alpha1.RolloutAuthorityDryRun, autoReceipt.Checks[1].Authority)

	humanReceipt := BuildHumanRolloutDecisionReceipt(
		ro,
		rolloutsv1alpha1.RolloutDecisionAllowed,
		"alice@example.com",
		"ManualPromote",
		"Operator promoted canary step after review",
		checks,
		now.Add(time.Minute),
	)
	require.Equal(t, rolloutsv1alpha1.RolloutAuthorityHumanApproval, humanReceipt.Authority)
	require.Equal(t, "alice@example.com", humanReceipt.Actor)
	require.Equal(t, rolloutsv1alpha1.RolloutDecisionAllowed, humanReceipt.Outcome)
}

func TestAppendRolloutDecisionReceipt_RetentionAndReauthorization(t *testing.T) {
	t.Parallel()

	ro := testCanaryRollout()
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

	// Consecutive identical automated receipts deduplicate.
	r1 := EvaluateRolloutDecision(ro, []rolloutsv1alpha1.RolloutCheckEvidence{BuildReadyReplicasCheck(ro, base)}, "rollout-controller", base)
	require.True(t, AppendRolloutDecisionReceipt(&ro.Status, &r1, 3))
	r1Dup := EvaluateRolloutDecision(ro, []rolloutsv1alpha1.RolloutCheckEvidence{BuildReadyReplicasCheck(ro, base.Add(10*time.Second))}, "rollout-controller", base.Add(10*time.Second))
	require.False(t, AppendRolloutDecisionReceipt(&ro.Status, &r1Dup, 3))
	require.Len(t, ro.Status.DecisionReceipts, 1)

	// Bounded retention evicts oldest beyond limit=3 and tracks oldest timestamp.
	for i := 1; i <= 4; i++ {
		ro.Status.CurrentStepIndex = int32(i)
		rec := EvaluateRolloutDecision(ro, []rolloutsv1alpha1.RolloutCheckEvidence{BuildReadyReplicasCheck(ro, base.Add(time.Duration(i)*time.Minute))}, "rollout-controller", base.Add(time.Duration(i)*time.Minute))
		require.True(t, AppendRolloutDecisionReceipt(&ro.Status, &rec, 3))
	}
	require.Len(t, ro.Status.DecisionReceipts, 3)
	require.Equal(t, int32(3), ro.Status.DecisionReceiptLimit)
	require.Equal(t, int64(2), ro.Status.DecisionReceiptsEvicted)
	require.NotNil(t, ro.Status.OldestRetainedDecisionAt)
	require.Equal(t, base.Add(2*time.Minute), ro.Status.OldestRetainedDecisionAt.Time)

	// Reauthorization catches policy or release drift.
	ok, reason := ValidateReceiptMatchesLiveRollout(ro, &ro.Status.DecisionReceipts[0])
	require.True(t, ok, reason)

	ro.Status.CurrentPodHash = "new-rev-9999"
	ok, reason = ValidateReceiptMatchesLiveRollout(ro, &ro.Status.DecisionReceipts[0])
	require.False(t, ok)
	require.Contains(t, reason, "release revision")

	ro.Status.CurrentPodHash = "7d4f8a12"
	ro.Spec.Replicas = ptr.To(int32(6))
	ok, reason = ValidateReceiptMatchesLiveRollout(ro, &ro.Status.DecisionReceipts[0])
	require.False(t, ok)
	require.Contains(t, reason, "policy hash")
}
