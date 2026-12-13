package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
)

func newReleaseTrainTestServer(t *testing.T, authz auth.Authorizer, objs ...client.Object) (*PaprikaServer, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))

	cl := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	srv := NewPaprikaServer(cl, nil, WithAuthorizer(authz))
	srv.Clock = fixedPreflightClock{now: time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC)}
	return srv, cl
}

func TestReleaseTrainPlan_SaveGetDriftRefreshAndProjectIsolation(t *testing.T) {
	t.Parallel()

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "release-lead@acme.io"})
	stepMax := intstr.FromInt(1)
	ownerSet := &pipelinesv1alpha1.ApplicationSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "production", Name: "commerce-prod"},
		Spec: pipelinesv1alpha1.ApplicationSetSpec{
			Strategy: &pipelinesv1alpha1.ApplicationSetStrategy{
				Type: "RollingSync",
				RollingSync: &pipelinesv1alpha1.RollingSyncStrategy{
					Steps: []pipelinesv1alpha1.RollingSyncStep{
						{MatchLabels: map[string]string{"tier": "core"}, MaxUpdate: &stepMax},
					},
				},
			},
		},
	}
	checkout := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "production", Name: "checkout", UID: types.UID("uid-checkout"),
			Labels: map[string]string{engine.ApplicationSetOwnerLabelKey: "commerce-prod", "tier": "core"},
		},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "commerce",
			Source:  pipelinesv1alpha1.ApplicationSource{Type: "git", Revision: "v2.8.1", TargetNamespace: "production"},
			Stages:  []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "mel-prod", Ring: 1}},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Phase: pipelinesv1alpha1.ApplicationHealthy, ReleaseRef: "rel-281", CurrentStage: "mel-prod",
			Promotion: &pipelinesv1alpha1.ApplicationPromotionStatus{
				SourceRelease: "rel-281", SourceReleaseUID: "uid-rel-281", Revision: "v2.8.1", Phase: "Verifying",
			},
		},
	}
	payments := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "production", Name: "payments", UID: types.UID("uid-payments"),
			Labels: map[string]string{engine.ApplicationSetOwnerLabelKey: "commerce-prod", "tier": "core"},
		},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "commerce",
			Source:  pipelinesv1alpha1.ApplicationSource{Type: "git", Revision: "v1.14.0", TargetNamespace: "production"},
			Stages:  []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "mel-prod", Ring: 1}},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Phase: pipelinesv1alpha1.ApplicationHealthy, ReleaseRef: "rel-pay-114", CurrentStage: "mel-prod",
		},
	}
	relCheckout := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Namespace: "production", Name: "rel-281", UID: types.UID("uid-rel-281")},
		Status:     pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleaseVerifying},
	}
	relPayments := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Namespace: "production", Name: "rel-pay-114", UID: types.UID("uid-rel-pay-114")},
		Status:     pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleaseComplete},
	}

	srv, cl := newReleaseTrainTestServer(t, preflightTestAuthorizer{allowRead: true, allowWrite: true},
		ownerSet, checkout, payments, relCheckout, relPayments)

	memberKeys := []*paprikav1.FleetObjectKey{
		{Namespace: "production", Name: "checkout"},
		{Namespace: "production", Name: "payments"},
	}
	compat := []*paprikav1.ReleaseTrainCompatibilityInput{{
		FromNamespace: "production", FromName: "checkout",
		ToNamespace: "production", ToName: "payments",
		Status: paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_COMPATIBLE,
		Note:   "API v2 schema compatible",
	}}

	// 1. Read-only review before saving works and produces mixed readiness (Needs review).
	revResp, err := srv.ReviewReleaseTrainPlan(ctx, connect.NewRequest(&paprikav1.ReviewReleaseTrainPlanRequest{
		Namespace:                "production",
		Name:                     "train-2026.11",
		Project:                  "commerce",
		Members:                  memberKeys,
		CompatibilityAssumptions: compat,
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.ReleaseTrainPlanState_RELEASE_TRAIN_PLAN_STATE_NEEDS_REVIEW, revResp.Msg.Plan.PlanState)
	require.Equal(t, "commerce-prod · RollingSync", revResp.Msg.Plan.PrimaryOwnerLabel)
	require.Len(t, revResp.Msg.Plan.Members, 2)

	// 2. Save revision 1 cleanly.
	save1, err := srv.SaveReleaseTrainPlan(ctx, connect.NewRequest(&paprikav1.SaveReleaseTrainPlanRequest{
		Namespace:                "production",
		Name:                     "train-2026.11",
		Project:                  "commerce",
		Description:              "November commerce train",
		Members:                  memberKeys,
		CompatibilityAssumptions: compat,
		ExpectedRevision:         0,
	}))
	require.NoError(t, err)
	require.True(t, save1.Msg.RevisionCreated)
	require.False(t, save1.Msg.UnchangedNoop)
	require.Equal(t, uint32(1), save1.Msg.Plan.Revision)

	// 3. Re-saving unchanged pins is an idempotent no-op (no revision churn).
	saveNoop, err := srv.SaveReleaseTrainPlan(ctx, connect.NewRequest(&paprikav1.SaveReleaseTrainPlanRequest{
		Namespace:                "production",
		Name:                     "train-2026.11",
		Project:                  "commerce",
		Description:              "November commerce train",
		Members:                  memberKeys,
		CompatibilityAssumptions: compat,
		ExpectedRevision:         1,
	}))
	require.NoError(t, err)
	require.False(t, saveNoop.Msg.RevisionCreated)
	require.True(t, saveNoop.Msg.UnchangedNoop)
	require.Equal(t, uint32(1), saveNoop.Msg.Plan.Revision)

	// 4. Live candidate drift marks the saved plan stale without mutating it.
	var livePayments pipelinesv1alpha1.Application
	require.NoError(t, cl.Get(ctx, client.ObjectKey{Namespace: "production", Name: "payments"}, &livePayments))
	livePayments.Status.ReleaseRef = "rel-pay-115"
	livePayments.Spec.Source.Revision = "v1.15.0"
	require.NoError(t, cl.Update(ctx, &livePayments))

	getStale, err := srv.GetReleaseTrainPlan(ctx, connect.NewRequest(&paprikav1.GetReleaseTrainPlanRequest{
		Namespace: "production", Name: "train-2026.11", Project: "commerce",
	}))
	require.NoError(t, err)
	require.True(t, getStale.Msg.Plan.PlanStale)
	require.True(t, getStale.Msg.Plan.RefreshCreatesNewRevision)
	require.Equal(t, paprikav1.ReleaseTrainPlanState_RELEASE_TRAIN_PLAN_STATE_STALE, getStale.Msg.Plan.PlanState)

	// 5. Refreshing stale plan with wrong expected_revision is rejected; correct revision creates revision 2!
	_, err = srv.SaveReleaseTrainPlan(ctx, connect.NewRequest(&paprikav1.SaveReleaseTrainPlanRequest{
		Namespace: "production", Name: "train-2026.11", Project: "commerce",
		Members: memberKeys, ExpectedRevision: 99,
	}))
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	save2, err := srv.SaveReleaseTrainPlan(ctx, connect.NewRequest(&paprikav1.SaveReleaseTrainPlanRequest{
		Namespace: "production", Name: "train-2026.11", Project: "commerce",
		Description: "November commerce train", Members: memberKeys, CompatibilityAssumptions: compat,
		ExpectedRevision: 1,
	}))
	require.NoError(t, err)
	require.True(t, save2.Msg.RevisionCreated)
	require.Equal(t, uint32(2), save2.Msg.Plan.Revision)
	require.False(t, save2.Msg.Plan.PlanStale)

	// 6. ListReleaseTrainPlans returns the project-scoped plan.
	listResp, err := srv.ListReleaseTrainPlans(ctx, connect.NewRequest(&paprikav1.ListReleaseTrainPlansRequest{
		Namespace: "production", Project: "commerce",
	}))
	require.NoError(t, err)
	require.Len(t, listResp.Msg.Plans, 1)
	require.Equal(t, uint32(2), listResp.Msg.Plans[0].Revision)

	// 7. Cross-project overwrite is denied with PermissionDenied.
	_, err = srv.SaveReleaseTrainPlan(ctx, connect.NewRequest(&paprikav1.SaveReleaseTrainPlanRequest{
		Namespace: "production", Name: "train-2026.11", Project: "other-project",
		Members: memberKeys, ExpectedRevision: 2,
	}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}
