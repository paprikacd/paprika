package engine

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestEvaluateReleaseTrainPlan_CanonicalMixedReadinessAndRollingSyncOwner(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC) // Wednesday 15:00 UTC

	ownerSet := &pipelinesv1alpha1.ApplicationSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "production", Name: "commerce-prod"},
		Spec: pipelinesv1alpha1.ApplicationSetSpec{
			Strategy: &pipelinesv1alpha1.ApplicationSetStrategy{
				Type: "RollingSync",
				RollingSync: &pipelinesv1alpha1.RollingSyncStrategy{
					Steps: []pipelinesv1alpha1.RollingSyncStep{
						{MatchLabels: map[string]string{"tier": "core"}, MaxUpdate: ptrIntOrStr(intstr.FromInt(1))},
						{MatchLabels: map[string]string{"tier": "edge"}, MaxUpdate: ptrIntOrStr(intstr.FromString("50%"))},
					},
				},
			},
		},
		Status: pipelinesv1alpha1.ApplicationSetStatus{
			RollingSync: &pipelinesv1alpha1.RollingSyncProgress{
				Step:       1,
				Pending:    []string{"checkout", "inventory"},
				WaitingFor: "checkout",
			},
		},
	}

	checkout := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "production",
			Name:      "checkout",
			UID:       types.UID("uid-app-checkout"),
			Labels:    map[string]string{ApplicationSetOwnerLabelKey: "commerce-prod", "tier": "core"},
		},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "commerce",
			Source:  pipelinesv1alpha1.ApplicationSource{Type: "git", Revision: "v2.8.1", TargetNamespace: "production"},
			Stages:  []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "mel-prod", Ring: 1}},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Phase:        pipelinesv1alpha1.ApplicationHealthy,
			ReleaseRef:   "rel-281",
			CurrentStage: "mel-prod",
			Promotion: &pipelinesv1alpha1.ApplicationPromotionStatus{
				SourceApplication: pipelinesv1alpha1.ApplicationReference{Name: "checkout-staging"},
				SourceRelease:     "rel-281",
				SourceReleaseUID:  "uid-rel-281",
				Revision:          "v2.8.1",
				Phase:             "Verifying",
			},
		},
	}
	payments := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "production",
			Name:      "payments",
			UID:       types.UID("uid-app-payments"),
			Labels:    map[string]string{ApplicationSetOwnerLabelKey: "commerce-prod", "tier": "core"},
		},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "commerce",
			Source: pipelinesv1alpha1.ApplicationSource{
				Type:            "inline",
				Revision:        "v1.14.0",
				TargetNamespace: "production",
				Inline: &pipelinesv1alpha1.InlineSourceSpec{
					Artifact: &pipelinesv1alpha1.InlineArtifact{
						Repository: "https://github.com/acme/payments",
						Revision:   "1111111111111111111111111111111111111111",
						Images: map[string]pipelinesv1alpha1.ArtifactImageReference{
							"payments-api": "ghcr.io/acme/payments@sha256:1111111111111111111111111111111111111111111111111111111111111111",
						},
					},
				},
			},
			Stages: []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "mel-prod", Ring: 1}},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Phase:        pipelinesv1alpha1.ApplicationHealthy,
			ReleaseRef:   "rel-pay-114",
			CurrentStage: "mel-prod",
		},
	}
	inventory := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "production",
			Name:      "inventory",
			UID:       types.UID("uid-app-inventory"),
			Labels:    map[string]string{ApplicationSetOwnerLabelKey: "commerce-prod", "tier": "edge"},
		},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "commerce",
			Source:  pipelinesv1alpha1.ApplicationSource{Type: "git", Revision: "v3.6.2", TargetNamespace: "production"},
			Stages:  []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "mel-prod", Ring: 1}},
			SyncWindows: []pipelinesv1alpha1.SyncWindow{
				{Kind: pipelinesv1alpha1.SyncWindowBlock, Schedule: "0 14 * * *", Duration: "2h", Timezone: "UTC"},
			},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Phase:        pipelinesv1alpha1.ApplicationHealthy,
			ReleaseRef:   "rel-inv-362",
			CurrentStage: "mel-prod",
		},
	}

	relCheckout := &pipelinesv1alpha1.Release{ObjectMeta: metav1.ObjectMeta{Namespace: "production", Name: "rel-281", UID: "uid-rel-281"}, Status: pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleaseVerifying}}
	relPayments := &pipelinesv1alpha1.Release{ObjectMeta: metav1.ObjectMeta{Namespace: "production", Name: "rel-pay-114", UID: "uid-rel-pay-114"}, Status: pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleaseComplete}}
	relInventory := &pipelinesv1alpha1.Release{ObjectMeta: metav1.ObjectMeta{Namespace: "production", Name: "rel-inv-362", UID: "uid-rel-inv-362"}, Status: pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleaseComplete}}

	// Notice payments has RollingSync waiting on checkout in ownerSet.Status.RollingSync,
	// so clear WaitingFor here to match the canonical fixture where payments is Ready,
	// checkout is Verifying, and inventory is Blocked by window!
	ownerSet.Status.RollingSync.WaitingFor = ""

	members := []PinnedTrainMember{
		BuildPinnedTrainMember(checkout, relCheckout, ownerSet, now),
		BuildPinnedTrainMember(payments, relPayments, ownerSet, now),
		BuildPinnedTrainMember(inventory, relInventory, ownerSet, now),
	}

	eval := EvaluateReleaseTrainPlan(&ReleaseTrainEvaluationInput{
		Plan: ReleaseTrainPlanRecord{
			Namespace: "production",
			Name:      "train-2026.11",
			Project:   "commerce",
			Revision:  3,
			Members:   members,
			CompatibilityAssumptions: []DeclaredCompatibilityAssumption{{
				FromNamespace: "production", FromName: "checkout",
				ToNamespace: "production", ToName: "payments",
				Status: CompatibilityCompatible,
				Note:   "Checkout v2.8.x tested against Payments v1.14 API contract",
			}},
		},
		LiveApplications: map[string]*pipelinesv1alpha1.Application{
			"production/checkout":  checkout,
			"production/payments":  payments,
			"production/inventory": inventory,
		},
		LiveReleases: map[string]*pipelinesv1alpha1.Release{
			"production/rel-281":     relCheckout,
			"production/rel-pay-114": relPayments,
			"production/rel-inv-362": relInventory,
		},
		LiveAppSets: map[string]*pipelinesv1alpha1.ApplicationSet{
			"production/commerce-prod": ownerSet,
		},
		Now: now,
	})

	require.Equal(t, ReleaseTrainPlanStateNeedsReview, eval.PlanState)
	require.False(t, eval.PlanStale)
	require.Equal(t, "commerce-prod · RollingSync", eval.PrimaryOwnerLabel)
	require.Equal(t, "mel-prod / production", eval.TargetLabel)
	require.Len(t, eval.Members, 3)

	require.Equal(t, MemberReadinessVerifying, eval.Members[0].Readiness)
	require.Equal(t, MemberReadinessReady, eval.Members[1].Readiness)
	require.Equal(t, MemberReadinessBlockedByWindow, eval.Members[2].Readiness)
	require.Equal(t, int32(1), eval.Members[1].RollingSync.StepIndex)
	require.Equal(t, "1", eval.Members[1].RollingSync.MaxUpdate)
	require.Equal(t, int32(2), eval.Members[2].RollingSync.StepIndex)
	require.Equal(t, "50%", eval.Members[2].RollingSync.MaxUpdate)
	require.Contains(t, eval.Members[1].Links.PromotionURL, "tab=promotion")
	require.Contains(t, eval.PlanningOnlyNotice, "Planning only")
}

func TestEvaluateReleaseTrainPlan_CyclesUnknownCompatibilityAndDriftNeverBecomeReady(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC)
	appA := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "svc-a", UID: "uid-a"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{Project: "core", Source: pipelinesv1alpha1.ApplicationSource{Type: "git", Revision: "v1.0.0"}},
		Status:     pipelinesv1alpha1.ApplicationStatus{Phase: pipelinesv1alpha1.ApplicationHealthy, ReleaseRef: "rel-a-1"},
	}
	appB := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "svc-b", UID: "uid-b"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{Project: "core", Source: pipelinesv1alpha1.ApplicationSource{Type: "git", Revision: "v2.0.0"}},
		Status:     pipelinesv1alpha1.ApplicationStatus{Phase: pipelinesv1alpha1.ApplicationHealthy, ReleaseRef: "rel-b-1"},
	}

	pinnedA := BuildPinnedTrainMember(appA, nil, nil, now)
	pinnedB := BuildPinnedTrainMember(appB, nil, nil, now)

	// 1. Cycle + unknown compatibility + unresolved reference => Blocked (never Ready).
	cycleEval := EvaluateReleaseTrainPlan(&ReleaseTrainEvaluationInput{
		Plan: ReleaseTrainPlanRecord{
			Namespace: "prod", Name: "cycle-plan", Project: "core", Revision: 1,
			Members: []PinnedTrainMember{pinnedA, pinnedB},
			CompatibilityAssumptions: []DeclaredCompatibilityAssumption{
				{FromNamespace: "prod", FromName: "svc-a", ToNamespace: "prod", ToName: "svc-b", Status: CompatibilityCompatible},
				{FromNamespace: "prod", FromName: "svc-b", ToNamespace: "prod", ToName: "svc-a", Status: CompatibilityUnknown},
				{FromNamespace: "prod", FromName: "svc-a", ToNamespace: "prod", ToName: "missing-svc", Status: CompatibilityCompatible},
			},
		},
		LiveApplications: map[string]*pipelinesv1alpha1.Application{
			"prod/svc-a": appA,
			"prod/svc-b": appB,
		},
		Now: now,
	})
	require.Equal(t, ReleaseTrainPlanStateBlocked, cycleEval.PlanState)
	require.NotEqual(t, MemberReadinessReady, cycleEval.Members[0].Readiness)
	require.NotEqual(t, MemberReadinessReady, cycleEval.Members[1].Readiness)

	// 2. Candidate drift (release replaced live) marks plan Stale & creates new fingerprint.
	liveADrifted := appA.DeepCopy()
	liveADrifted.Status.ReleaseRef = "rel-a-2"
	liveADrifted.Spec.Source.Revision = "v1.1.0"
	driftEval := EvaluateReleaseTrainPlan(&ReleaseTrainEvaluationInput{
		Plan: ReleaseTrainPlanRecord{
			Namespace: "prod", Name: "drift-plan", Project: "core", Revision: 1,
			Members: []PinnedTrainMember{pinnedA, pinnedB},
		},
		LiveApplications: map[string]*pipelinesv1alpha1.Application{
			"prod/svc-a": liveADrifted,
			"prod/svc-b": appB,
		},
		Now: now,
	})
	require.Equal(t, ReleaseTrainPlanStateStale, driftEval.PlanState)
	require.True(t, driftEval.PlanStale)
	require.True(t, driftEval.RefreshCreatesNewRevision)
	require.Equal(t, MemberReadinessDrifted, driftEval.Members[0].Readiness)
	require.NotEmpty(t, driftEval.Members[0].Drift)

	fpBefore := ComputeReleaseTrainFingerprint([]PinnedTrainMember{pinnedA, pinnedB}, nil)
	fpAfter := ComputeReleaseTrainFingerprint([]PinnedTrainMember{BuildPinnedTrainMember(liveADrifted, nil, nil, now), pinnedB}, nil)
	require.NotEqual(t, fpBefore, fpAfter)
}

func ptrIntOrStr(v intstr.IntOrString) *intstr.IntOrString {
	return &v
}
