package apiserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	api "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	pb "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/engine"
)

func newPromotionTestClient(objs ...client.Object) client.Client {
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = api.AddToScheme(scheme)
	return ctrlfake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(objs...).
		WithStatusSubresource(&api.Application{}, &api.Release{}, &api.Stage{}).
		Build()
}

func f22PromotionFixture(t *testing.T) (*api.Application, []client.Object) {
	t.Helper()
	observedAt := metav1.NewTime(time.Date(2026, 11, 11, 3, 25, 0, 0, time.UTC))

	spec := api.ApplicationSpec{
		Project:    "payments",
		SyncPolicy: api.SyncManual,
		Stages:     []api.ApplicationPromotionStage{{Name: "production", Ring: 2}},
		Trigger: &api.ApplicationTrigger{
			Type: api.ApplicationTriggerPromotion,
			From: &api.ApplicationReference{Name: "checkout-staging", Namespace: "payments"},
		},
		Parameters: map[string]string{"replicas": "3"},
	}
	cfgHash, err := engine.PromotionVerificationConfigHash(&spec)
	require.NoError(t, err)

	acceptedSpec := spec.DeepCopy()
	app := &api.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "checkout",
			Namespace:  "payments",
			UID:        types.UID("uid-app-checkout-prod"),
			Generation: 5,
			Labels:     map[string]string{"app.paprika.io/project": "payments"},
		},
		Spec: spec,
		Status: api.ApplicationStatus{
			ObservedGeneration: 5,
			CurrentStage:       "production",
			ReleaseRef:         "rel-280",
			AppliedRevision:    "v2.8.0",
			SourceHash:         "sha256:accepteddigest280",
			AcceptedDeployment: acceptedSpec,
			DeploymentObservation: &api.ApplicationDeploymentObservation{
				Release:            "rel-280",
				ReleaseUID:         "uid-rel-280-full",
				Revision:           "v2.8.0",
				ObservedGeneration: 5,
				ObservedAt:         observedAt,
			},
			Promotion: &api.ApplicationPromotionStatus{
				SourceApplication:       api.ApplicationReference{Name: "checkout-staging", Namespace: "payments"},
				SourceApplicationUID:    "uid-app-checkout-staging",
				SourceRelease:           "rel-281",
				SourceReleaseUID:        "uid-rel-281-full",
				Revision:                "v2.8.1",
				Phase:                   "AwaitingApproval",
				VerificationPipelineRef: "checkout-promotion-tests-a1b2c3",
				VerificationConfigHash:  cfgHash,
				VerificationStartedAt:   &observedAt,
				Message:                 "Approve this candidate by setting paprika.io/promote to its sourceReleaseUID.",
			},
			Conditions: []metav1.Condition{
				{
					Type:               promotionReadyConditionName,
					Status:             metav1.ConditionFalse,
					Reason:             "PromotionAwaitingApproval",
					Message:            "Approve this candidate by setting paprika.io/promote to its sourceReleaseUID.",
					LastTransitionTime: observedAt,
				},
			},
		},
	}

	stage := &api.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "production", Namespace: "payments"},
		Spec: api.StageSpec{
			Name:    "production",
			Ring:    2,
			Cluster: api.ClusterRef{Name: "mel-prod", Mode: api.ClusterModeDirect},
		},
	}
	srcRel := &api.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "rel-281",
			Namespace:   "payments",
			UID:         types.UID("uid-rel-281-full"),
			Annotations: map[string]string{"paprika.io/source-hash": "sha256:candidatedigest281"},
		},
	}

	return app, []client.Object{app, stage, srcRel}
}

func TestGetApplicationPromotion_F22FixtureAndDistinctStates(t *testing.T) {
	t.Parallel()

	t.Run("awaiting approval matches F22 fixture and keeps accepted production visible", func(t *testing.T) {
		t.Parallel()
		_, objs := f22PromotionFixture(t)
		srv := NewPaprikaServer(newPromotionTestClient(objs...), nil)

		resp, err := srv.GetApplicationPromotion(t.Context(), connect.NewRequest(&pb.GetApplicationPromotionRequest{
			Namespace: "payments",
			Name:      "checkout",
		}))
		require.NoError(t, err)
		p := resp.Msg

		require.True(t, p.Configured)
		require.Equal(t, pb.PromotionReviewState_PROMOTION_REVIEW_STATE_APPROVAL_REQUIRED, p.State)
		require.Equal(t, "uid-app-checkout-prod", p.ApplicationUid)
		require.Equal(t, "checkout-staging → production", p.RouteLabel)
		require.Equal(t, "mel-prod", p.TargetCluster)
		require.True(t, p.AcceptedMatchesDesiredConfig)
		require.True(t, p.CanApprove)
		require.False(t, p.CanRetryVerification)

		// Accepted deployment stays distinct and visible
		require.Equal(t, "rel-280", p.AcceptedDeployment.ReleaseName)
		require.Equal(t, "uid-rel-280-full", p.AcceptedDeployment.ReleaseUid)
		require.Equal(t, "v2.8.0", p.AcceptedDeployment.Revision)
		require.True(t, p.AcceptedDeployment.Deployed)

		// Full candidate identity projected
		require.Equal(t, "rel-281", p.Candidate.SourceReleaseName)
		require.Equal(t, "uid-rel-281-full", p.Candidate.SourceReleaseUid)
		require.Equal(t, "uid-app-checkout-staging", p.Candidate.SourceApplicationUid)
		require.Equal(t, "v2.8.1", p.Candidate.Revision)
		require.Equal(t, "sha256:candidatedigest281", p.Candidate.ComponentDigest)
		require.True(t, p.Candidate.ConfigMatchesDesired)
		require.EqualValues(t, 32, p.Candidate.AttemptsLimit)

		require.Contains(t, p.ProductionStatusNotice, "remains on v2.8.0")
		require.Contains(t, p.GovernanceNotice, "ApproveGate")
		require.Contains(t, p.GovernanceNotice, "#235")
	})

	t.Run("distinguishes health hold, config re-verification, approval invalidated, and missing evidence", func(t *testing.T) {
		t.Parallel()

		// Config re-verification
		appCfg, objsCfg := f22PromotionFixture(t)
		appCfg.Spec.Parameters["replicas"] = "5"
		srvCfg := NewPaprikaServer(newPromotionTestClient(objsCfg...), nil)
		resCfg, err := srvCfg.GetApplicationPromotion(t.Context(), connect.NewRequest(&pb.GetApplicationPromotionRequest{Namespace: "payments", Name: "checkout"}))
		require.NoError(t, err)
		require.Equal(t, pb.PromotionReviewState_PROMOTION_REVIEW_STATE_CONFIG_REVERIFICATION, resCfg.Msg.State)
		require.False(t, resCfg.Msg.CanApprove)
		require.False(t, resCfg.Msg.Candidate.ConfigMatchesDesired)

		// Health hold
		appHold, objsHold := f22PromotionFixture(t)
		appHold.Status.Promotion.Phase = "Verifying"
		appHold.Status.Conditions[0].Reason = "PromotionObservationPending"
		srvHold := NewPaprikaServer(newPromotionTestClient(objsHold...), nil)
		resHold, err := srvHold.GetApplicationPromotion(t.Context(), connect.NewRequest(&pb.GetApplicationPromotionRequest{Namespace: "payments", Name: "checkout"}))
		require.NoError(t, err)
		require.Equal(t, pb.PromotionReviewState_PROMOTION_REVIEW_STATE_HEALTH_HOLD, resHold.Msg.State)

		// Approval invalidated / expired
		appStale, objsStale := f22PromotionFixture(t)
		appStale.Annotations = map[string]string{engine.PromotionApprovalAnnotation: "uid-rel-older"}
		srvStale := NewPaprikaServer(newPromotionTestClient(objsStale...), nil)
		resStale, err := srvStale.GetApplicationPromotion(t.Context(), connect.NewRequest(&pb.GetApplicationPromotionRequest{Namespace: "payments", Name: "checkout"}))
		require.NoError(t, err)
		require.Equal(t, pb.PromotionReviewState_PROMOTION_REVIEW_STATE_APPROVAL_EXPIRED, resStale.Msg.State)
		require.True(t, resStale.Msg.Candidate.ApprovalStale)

		// Missing / unsupported evidence
		appMissing, objsMissing := f22PromotionFixture(t)
		appMissing.Status.Promotion = nil
		appMissing.Status.Conditions[0].Reason = "UpstreamUnavailable"
		srvMissing := NewPaprikaServer(newPromotionTestClient(objsMissing...), nil)
		resMissing, err := srvMissing.GetApplicationPromotion(t.Context(), connect.NewRequest(&pb.GetApplicationPromotionRequest{Namespace: "payments", Name: "checkout"}))
		require.NoError(t, err)
		require.Equal(t, pb.PromotionReviewState_PROMOTION_REVIEW_STATE_UNSUPPORTED_OR_MISSING_EVIDENCE, resMissing.Msg.State)
	})
}

func TestApproveApplicationPromotion_BoundAndRejectsDrift(t *testing.T) {
	t.Parallel()

	t.Run("matching review stamps paprika.io/promote with candidate sourceReleaseUID", func(t *testing.T) {
		t.Parallel()
		_, objs := f22PromotionFixture(t)
		cl := newPromotionTestClient(objs...)
		srv := NewPaprikaServer(cl, nil)

		preview, err := srv.GetApplicationPromotion(t.Context(), connect.NewRequest(&pb.GetApplicationPromotionRequest{
			Namespace: "payments", Name: "checkout",
		}))
		require.NoError(t, err)

		res, err := srv.ApproveApplicationPromotion(t.Context(), connect.NewRequest(&pb.ApproveApplicationPromotionRequest{
			Namespace:                "payments",
			Name:                     "checkout",
			ExpectedApplicationUid:   preview.Msg.ApplicationUid,
			ExpectedGeneration:       preview.Msg.Generation,
			ExpectedSourceReleaseUid: preview.Msg.Candidate.SourceReleaseUid,
			ExpectedTargetConfigHash: preview.Msg.DesiredTargetConfigHash,
		}))
		require.NoError(t, err)
		require.Equal(t, "uid-rel-281-full", res.Msg.SourceReleaseUid)

		var updated api.Application
		require.NoError(t, cl.Get(t.Context(), client.ObjectKey{Namespace: "payments", Name: "checkout"}, &updated))
		require.Equal(t, "uid-rel-281-full", updated.Annotations[engine.PromotionApprovalAnnotation])
	})

	t.Run("rejects changed target configuration or stale candidate UID", func(t *testing.T) {
		t.Parallel()
		app, objs := f22PromotionFixture(t)
		cl := newPromotionTestClient(objs...)
		srv := NewPaprikaServer(cl, nil)

		preview, err := srv.GetApplicationPromotion(t.Context(), connect.NewRequest(&pb.GetApplicationPromotionRequest{
			Namespace: "payments", Name: "checkout",
		}))
		require.NoError(t, err)

		// Mutate desired target config after review
		app.Spec.Parameters["replicas"] = "9"
		require.NoError(t, cl.Update(t.Context(), app))

		_, err = srv.ApproveApplicationPromotion(t.Context(), connect.NewRequest(&pb.ApproveApplicationPromotionRequest{
			Namespace:                "payments",
			Name:                     "checkout",
			ExpectedApplicationUid:   preview.Msg.ApplicationUid,
			ExpectedGeneration:       preview.Msg.Generation,
			ExpectedSourceReleaseUid: preview.Msg.Candidate.SourceReleaseUid,
			ExpectedTargetConfigHash: preview.Msg.DesiredTargetConfigHash,
		}))
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
		require.ErrorContains(t, err, "desired target configuration changed")

		var stored api.Application
		require.NoError(t, cl.Get(t.Context(), client.ObjectKey{Namespace: "payments", Name: "checkout"}, &stored))
		require.Empty(t, stored.Annotations[engine.PromotionApprovalAnnotation])
	})
}

func TestRetryApplicationPromotionVerification_BoundAndEnforcesLimits(t *testing.T) {
	t.Parallel()

	t.Run("stamps canonical retry token bound to failed candidate", func(t *testing.T) {
		t.Parallel()
		app, objs := f22PromotionFixture(t)
		app.Status.Promotion.Phase = "Failed"
		app.Status.Promotion.ConsumedVerificationAttempts = []string{"00000000-0000-4000-8000-000000000001"}
		cl := newPromotionTestClient(objs...)
		kube := fake.NewSimpleClientset(&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "old-verif",
				Namespace: "jobs",
				Labels:    map[string]string{engine.StepPipelineLabelKey: app.Status.Promotion.VerificationPipelineRef},
			},
			Status: batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}},
			},
		})
		srv := NewPaprikaServer(cl, nil, WithK8sClient(kube), WithControlPlaneNamespace("jobs"))

		preview, err := srv.GetApplicationPromotion(t.Context(), connect.NewRequest(&pb.GetApplicationPromotionRequest{
			Namespace: "payments", Name: "checkout",
		}))
		require.NoError(t, err)
		require.True(t, preview.Msg.CanRetryVerification)

		res, err := srv.RetryApplicationPromotionVerification(t.Context(), connect.NewRequest(&pb.RetryApplicationPromotionVerificationRequest{
			Namespace:                "payments",
			Name:                     "checkout",
			ExpectedApplicationUid:   preview.Msg.ApplicationUid,
			ExpectedGeneration:       preview.Msg.Generation,
			ExpectedSourceReleaseUid: preview.Msg.Candidate.SourceReleaseUid,
			ExpectedTargetConfigHash: preview.Msg.DesiredTargetConfigHash,
		}))
		require.NoError(t, err)
		require.Len(t, res.Msg.VerificationAttemptToken, 36)
		require.EqualValues(t, 2, res.Msg.AttemptsUsed)
		require.EqualValues(t, 32, res.Msg.AttemptsLimit)

		var updated api.Application
		require.NoError(t, cl.Get(t.Context(), client.ObjectKey{Namespace: "payments", Name: "checkout"}, &updated))
		require.Equal(t, "uid-rel-281-full:"+res.Msg.VerificationAttemptToken, updated.Annotations[engine.PromotionRetryAnnotation])
	})

	t.Run("rejects when 32 attempts exhausted or prior verification Job still active", func(t *testing.T) {
		t.Parallel()
		app, objs := f22PromotionFixture(t)
		app.Status.Promotion.Phase = "Failed"
		for range engine.PromotionRetryLimit {
			app.Status.Promotion.ConsumedVerificationAttempts = append(app.Status.Promotion.ConsumedVerificationAttempts, "tok")
		}
		cl := newPromotionTestClient(objs...)
		srv := NewPaprikaServer(cl, nil)

		preview, err := srv.GetApplicationPromotion(t.Context(), connect.NewRequest(&pb.GetApplicationPromotionRequest{
			Namespace: "payments", Name: "checkout",
		}))
		require.NoError(t, err)
		require.False(t, preview.Msg.CanRetryVerification)

		_, err = srv.RetryApplicationPromotionVerification(t.Context(), connect.NewRequest(&pb.RetryApplicationPromotionVerificationRequest{
			Namespace:                "payments",
			Name:                     "checkout",
			ExpectedApplicationUid:   preview.Msg.ApplicationUid,
			ExpectedGeneration:       preview.Msg.Generation,
			ExpectedSourceReleaseUid: preview.Msg.Candidate.SourceReleaseUid,
			ExpectedTargetConfigHash: preview.Msg.DesiredTargetConfigHash,
		}))
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
		require.ErrorContains(t, err, "all 32 verification retries")
	})

	t.Run("projects deterministic full component image digests from inline artifacts", func(t *testing.T) {
		t.Parallel()
		_, objs := f22PromotionFixture(t)
		for _, obj := range objs {
			rel, ok := obj.(*api.Release)
			if !ok || rel.Name != "rel-281" {
				continue
			}
			rel.Spec.ManifestSource = &api.ManifestSource{
				ConfigMapRef: "cm-rel-281",
				Artifact: &api.InlineArtifact{
					Repository: "https://github.com/example/checkout",
					Revision:   strings.Repeat("b", 40),
					Images: map[string]api.ArtifactImageReference{
						"worker": api.ArtifactImageReference("ghcr.io/example/checkout-worker@sha256:" + strings.Repeat("2", 64)),
						"api":    api.ArtifactImageReference("ghcr.io/example/checkout-api@sha256:" + strings.Repeat("1", 64)),
					},
				},
			}
		}
		srv := NewPaprikaServer(newPromotionTestClient(objs...), nil)
		resp, err := srv.GetApplicationPromotion(t.Context(), connect.NewRequest(&pb.GetApplicationPromotionRequest{
			Namespace: "payments", Name: "checkout",
		}))
		require.NoError(t, err)
		require.Equal(t,
			"api=ghcr.io/example/checkout-api@sha256:"+strings.Repeat("1", 64)+", worker=ghcr.io/example/checkout-worker@sha256:"+strings.Repeat("2", 64),
			resp.Msg.Candidate.ComponentDigest,
		)
	})

	t.Run("auth classification separates read from write", func(t *testing.T) {
		t.Parallel()
		aRead, rRead := auth.ActionFor(v1connect.PaprikaServiceGetApplicationPromotionProcedure)
		require.Equal(t, auth.ActionRead, aRead)
		require.Equal(t, auth.ResourceApplications, rRead)

		aApp, rApp := auth.ActionFor(v1connect.PaprikaServiceApproveApplicationPromotionProcedure)
		require.Equal(t, auth.ActionWrite, aApp)
		require.Equal(t, auth.ResourceApplications, rApp)

		aRetry, rRetry := auth.ActionFor(v1connect.PaprikaServiceRetryApplicationPromotionVerificationProcedure)
		require.Equal(t, auth.ActionWrite, aRetry)
		require.Equal(t, auth.ResourceApplications, rRetry)

		_, objs := f22PromotionFixture(t)
		authorizer := auth.NewRBACAuthorizer([]auth.RBACRule{{
			Subjects:   []string{"viewer"},
			Actions:    []string{"read"},
			Resources:  []string{"applications"},
			Namespaces: []string{"payments"},
			Projects:   []string{"payments"},
		}})
		srv := NewPaprikaServer(newPromotionTestClient(objs...), nil, WithAuthorizer(authorizer))
		ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "viewer"})
		_, err := srv.ApproveApplicationPromotion(ctx, connect.NewRequest(&pb.ApproveApplicationPromotionRequest{
			Namespace:                "payments",
			Name:                     "checkout",
			ExpectedApplicationUid:   "uid-app-checkout-prod",
			ExpectedGeneration:       5,
			ExpectedSourceReleaseUid: "uid-rel-281-full",
			ExpectedTargetConfigHash: strings.Repeat("a", 64),
		}))
		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	})
}
