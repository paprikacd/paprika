package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	k8sptr "k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/engine"
)

const (
	f23Revision   = "f7b4d6a0123456789abcdef0123456789abcdef0"
	f23APIImage   = "ghcr.io/example/checkout-api@sha256:8ac40000000000000000000000000000000000000000000000000000000091bf"
	f23WorkImage  = "ghcr.io/example/checkout-worker@sha256:0ed200000000000000000000000000000000000000000000000000000000b462"
	f23BadAPIImg  = "ghcr.io/example/checkout-api@sha256:9999000000000000000000000000000000000000000000000000000000001111"
	f23Repository = "https://github.com/example/checkout"
)

func f23TargetManifestYAML(ns string, replicas string) string {
	return `apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: ` + ns + `
  labels:
    app.kubernetes.io/component: checkout-api
spec:
  replicas: ` + replicas + `
  template:
    spec:
      containers:
        - name: checkout-api
          image: ` + f23APIImage + `
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-worker
  namespace: ` + ns + `
  labels:
    app.kubernetes.io/component: checkout-worker
spec:
  replicas: ` + replicas + `
  template:
    spec:
      containers:
        - name: checkout-worker
          image: ` + f23WorkImage + `
`
}

func f23ProtoArtifact() *paprikav1.VersionedArtifactIdentity {
	return &paprikav1.VersionedArtifactIdentity{
		Repository: f23Repository + ".git",
		Revision:   f23Revision,
		Version:    "v2.8.1",
		Components: []*paprikav1.ArtifactComponentImage{
			{Name: "checkout-api", Image: f23APIImage},
			{Name: "checkout-worker", Image: f23WorkImage},
		},
	}
}

func f23InlineArtifact() *pipelinesv1alpha1.InlineArtifact {
	return &pipelinesv1alpha1.InlineArtifact{
		Repository: f23Repository,
		Revision:   f23Revision,
		Images: map[string]pipelinesv1alpha1.ArtifactImageReference{
			"checkout-api":    f23APIImage,
			"checkout-worker": f23WorkImage,
		},
	}
}

func newArtifactComposerTestServer(
	t *testing.T,
	objs []client.Object,
	funcs interceptor.Funcs,
	opts ...ServerOption,
) (*PaprikaServer, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))

	cl := ctrlfake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(objs...).
		WithInterceptorFuncs(funcs).
		WithStatusSubresource(&pipelinesv1alpha1.Application{}, &pipelinesv1alpha1.Release{}).
		Build()

	srv := NewPaprikaServer(cl, nil, opts...)
	srv.Clock = fixedPreflightClock{now: time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)}
	return srv, cl
}

func TestArtifactComposer_ReviewPublishIdempotencyAndApplyBundleGuard(t *testing.T) {
	t.Parallel()

	stgYAML := f23TargetManifestYAML("staging", "2")
	stgHash := engine.ComputeArtifactManifestHash([]byte(stgYAML))
	stgCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-stg-snap", Namespace: "pipeline-stg"},
		Immutable:  k8sptr.To(true),
		Data:       map[string]string{"manifests.yaml": stgYAML},
	}
	stgApp := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "checkout",
			Namespace:   "pipeline-stg",
			UID:         types.UID("uid-stg-1"),
			Annotations: map[string]string{artifactVersionAnnotation: "v2.8.1"},
		},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "payments",
			Stages:  []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "staging", Ring: 0}},
			Source: pipelinesv1alpha1.ApplicationSource{
				Type:            pipelinesv1alpha1.SourceTypeInline,
				TargetNamespace: "staging",
				Inline: &pipelinesv1alpha1.InlineSourceSpec{
					ConfigMapRef: "checkout-stg-snap",
					ManifestHash: stgHash,
					Artifact:     f23InlineArtifact(),
				},
			},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			CurrentStage: "staging",
			ReleaseRef:   "checkout-stg-r1",
		},
	}
	stgRelease := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout-stg-r1",
			Namespace: "pipeline-stg",
			Annotations: map[string]string{
				artifactPromotionSourceRevAnnotation: f23Revision,
				artifactPromotionSourceHashAnnot:     stgHash,
			},
		},
		Spec: pipelinesv1alpha1.ReleaseSpec{
			ManifestSource: &pipelinesv1alpha1.ManifestSource{
				ConfigMapRef: "checkout-stg-snap",
				Artifact:     f23InlineArtifact(),
			},
		},
	}

	prodApp := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout",
			Namespace: "pipeline-prod",
			UID:       types.UID("uid-prod-1"),
		},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project:    "payments",
			SyncPolicy: pipelinesv1alpha1.SyncManual,
			Stages:     []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "production", Ring: 1}},
			Trigger: &pipelinesv1alpha1.ApplicationTrigger{
				Type: pipelinesv1alpha1.ApplicationTriggerPromotion,
				From: &pipelinesv1alpha1.ApplicationReference{Namespace: "pipeline-stg", Name: "checkout"},
			},
			Source: pipelinesv1alpha1.ApplicationSource{
				Type:            pipelinesv1alpha1.SourceTypeInline,
				TargetNamespace: "production",
			},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{CurrentStage: "production"},
	}

	srv, cl := newArtifactComposerTestServer(
		t,
		[]client.Object{stgCM, stgApp, stgRelease, prodApp},
		interceptor.Funcs{},
		WithAuthorizer(preflightTestAuthorizer{allowRead: true, allowWrite: true}),
	)

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "release-eng@acme.io"})

	// 1. GetArtifactComposer walks staging -> production and keeps shared identity separate from target manifests.
	compResp, err := srv.GetArtifactComposer(ctx, connect.NewRequest(&paprikav1.GetArtifactComposerRequest{
		Namespace: "pipeline-prod",
		Name:      "checkout",
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, compResp.Msg.State)
	require.Equal(t, f23Repository, compResp.Msg.Artifact.Repository)
	require.Equal(t, f23Revision, compResp.Msg.Artifact.Revision)
	require.Len(t, compResp.Msg.Targets, 2)
	require.Equal(t, "staging", compResp.Msg.Targets[0].TargetName)
	require.Equal(t, paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_PUBLISHED, compResp.Msg.Targets[0].PublicationState)
	require.Equal(t, "production", compResp.Msg.Targets[1].TargetName)
	require.Equal(t, paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_NOT_PUBLISHED, compResp.Msg.Targets[1].PublicationState)
	require.NotEqual(t, compResp.Msg.Targets[0].ConfigHash, compResp.Msg.Targets[1].ConfigHash)

	// 2. ReviewArtifactPublication for production (4 replicas, production ns — distinct from staging!).
	prodYAML := f23TargetManifestYAML("production", "4")
	revResp, err := srv.ReviewArtifactPublication(ctx, connect.NewRequest(&paprikav1.ReviewArtifactPublicationRequest{
		ApplicationNamespace: "pipeline-prod",
		ApplicationName:      "checkout",
		Artifact:             f23ProtoArtifact(),
		ManifestsYaml:        prodYAML,
	}))
	require.NoError(t, err)
	rev := revResp.Msg
	require.True(t, rev.ReadyToPublish)
	require.Empty(t, rev.ValidationIssues)
	require.NotEmpty(t, rev.ReviewToken)
	require.NotEqual(t, stgHash, rev.ManifestHash)
	require.Contains(t, rev.UnifiedDiff, "replicas: 4")

	// 3. PublishVersionedArtifact binds exact review token, creates immutable ConfigMap, updates spec.source.inline ONLY.
	pubReq := &paprikav1.PublishVersionedArtifactRequest{
		ApplicationNamespace:        "pipeline-prod",
		ApplicationName:             "checkout",
		Artifact:                    f23ProtoArtifact(),
		ConfigMapName:               rev.ConfigMapName,
		ManifestsYaml:               prodYAML,
		ReviewToken:                 rev.ReviewToken,
		ExpectedApplicationUid:      rev.ExpectedApplicationUid,
		ExpectedResourceVersion:     rev.ExpectedResourceVersion,
		ExpectedCurrentManifestHash: rev.ExpectedCurrentManifestHash,
		ExpectedCurrentConfigMap:    rev.ExpectedCurrentConfigMap,
		IdempotencyKey:              "idem-checkout-v281-prod",
	}
	pubResp, err := srv.PublishVersionedArtifact(ctx, connect.NewRequest(pubReq))
	require.NoError(t, err)
	require.True(t, pubResp.Msg.Published)
	require.False(t, pubResp.Msg.IdempotentReplay)
	require.True(t, pubResp.Msg.ConfigMapCreated)
	require.Contains(t, pubResp.Msg.PublicationNotice, "does not request deployment")

	// Verify immutable ConfigMap exists and no Release was created (publishing alone does not deploy!).
	var createdCM corev1.ConfigMap
	require.NoError(t, cl.Get(ctx, client.ObjectKey{Namespace: "pipeline-prod", Name: rev.ConfigMapName}, &createdCM))
	require.NotNil(t, createdCM.Immutable)
	require.True(t, *createdCM.Immutable)
	require.Equal(t, prodYAML, createdCM.Data["manifests.yaml"])

	var prodReleases pipelinesv1alpha1.ReleaseList
	require.NoError(t, cl.List(ctx, &prodReleases, client.InNamespace("pipeline-prod")))
	require.Empty(t, prodReleases.Items, "publishing alone must never create a Release")

	// 4. Replay with same IdempotencyKey after ResourceVersion changed succeeds idempotently.
	replayResp, err := srv.PublishVersionedArtifact(ctx, connect.NewRequest(pubReq))
	require.NoError(t, err)
	require.True(t, replayResp.Msg.Published)
	require.True(t, replayResp.Msg.IdempotentReplay)
	require.False(t, replayResp.Msg.ConfigMapCreated)

	// 5. Legacy ApplyBundle guard MUST still reject the versioned-artifact Application!
	_, applyErr := srv.ApplyBundle(ctx, connect.NewRequest(&paprikav1.ApplyBundleRequest{
		Namespace: "pipeline-prod",
		Name:      "checkout",
		Manifests: []byte(prodYAML),
	}))
	require.Error(t, applyErr)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(applyErr))
	require.Contains(t, applyErr.Error(), "ApplyBundle cannot overwrite")
}

func TestArtifactComposer_ValidationCollisionsCleanupAndAuth(t *testing.T) {
	t.Parallel()

	prodYAML := f23TargetManifestYAML("production", "4")
	prodHash := engine.ComputeArtifactManifestHash([]byte(prodYAML))

	// Mutable existing snapshot ConfigMap -> blocks review.
	mutableCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "mutable-snap", Namespace: "pipeline-prod"},
		Immutable:  k8sptr.To(false),
		Data:       map[string]string{"manifests.yaml": prodYAML},
	}
	// Immutable collision ConfigMap with different bytes -> blocks review.
	collisionCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "collision-snap", Namespace: "pipeline-prod"},
		Immutable:  k8sptr.To(true),
		Data:       map[string]string{"manifests.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: other\n"},
	}
	prodApp := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout",
			Namespace: "pipeline-prod",
			UID:       types.UID("uid-prod-2"),
		},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "payments",
			Source:  pipelinesv1alpha1.ApplicationSource{Type: pipelinesv1alpha1.SourceTypeInline, TargetNamespace: "production"},
		},
	}

	failUpdateConflict := false
	srv, cl := newArtifactComposerTestServer(
		t,
		[]client.Object{mutableCM, collisionCM, prodApp},
		interceptor.Funcs{
			Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				if failUpdateConflict {
					return apierrors.NewConflict(schema.GroupResource{Group: "pipelines.paprika.io", Resource: "applications"}, obj.GetName(), nil)
				}
				return c.Update(ctx, obj, opts...)
			},
		},
		WithAuthorizer(preflightTestAuthorizer{allowRead: true, allowWrite: true}),
	)

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "release-eng@acme.io"})

	// Mutable snapshot blocked.
	mutRev, err := srv.ReviewArtifactPublication(ctx, connect.NewRequest(&paprikav1.ReviewArtifactPublicationRequest{
		ApplicationNamespace: "pipeline-prod",
		ApplicationName:      "checkout",
		Artifact:             f23ProtoArtifact(),
		ConfigMapName:        "mutable-snap",
		ManifestsYaml:        prodYAML,
	}))
	require.NoError(t, err)
	require.False(t, mutRev.Msg.ReadyToPublish)
	require.Equal(t, "MUTABLE_SNAPSHOT", mutRev.Msg.ValidationIssues[0].Code)

	// Collision blocked.
	colRev, err := srv.ReviewArtifactPublication(ctx, connect.NewRequest(&paprikav1.ReviewArtifactPublicationRequest{
		ApplicationNamespace: "pipeline-prod",
		ApplicationName:      "checkout",
		Artifact:             f23ProtoArtifact(),
		ConfigMapName:        "collision-snap",
		ManifestsYaml:        prodYAML,
	}))
	require.NoError(t, err)
	require.False(t, colRev.Msg.ReadyToPublish)
	require.Equal(t, "COLLISION", colRev.Msg.ValidationIssues[0].Code)

	// Component digest mismatch blocked.
	badArt := f23ProtoArtifact()
	badArt.Components[0].Image = f23BadAPIImg
	badRev, err := srv.ReviewArtifactPublication(ctx, connect.NewRequest(&paprikav1.ReviewArtifactPublicationRequest{
		ApplicationNamespace: "pipeline-prod",
		ApplicationName:      "checkout",
		Artifact:             badArt,
		ManifestsYaml:        prodYAML,
	}))
	require.NoError(t, err)
	require.False(t, badRev.Msg.ReadyToPublish)

	// Valid review followed by simulated concurrent Application Update conflict -> cleans up ONLY newly created ConfigMap!
	goodRev, err := srv.ReviewArtifactPublication(ctx, connect.NewRequest(&paprikav1.ReviewArtifactPublicationRequest{
		ApplicationNamespace: "pipeline-prod",
		ApplicationName:      "checkout",
		Artifact:             f23ProtoArtifact(),
		ManifestsYaml:        prodYAML,
	}))
	require.NoError(t, err)
	require.True(t, goodRev.Msg.ReadyToPublish)
	require.Equal(t, prodHash, goodRev.Msg.ManifestHash)

	failUpdateConflict = true
	_, pubErr := srv.PublishVersionedArtifact(ctx, connect.NewRequest(&paprikav1.PublishVersionedArtifactRequest{
		ApplicationNamespace:        "pipeline-prod",
		ApplicationName:             "checkout",
		Artifact:                    f23ProtoArtifact(),
		ConfigMapName:               goodRev.Msg.ConfigMapName,
		ManifestsYaml:               prodYAML,
		ReviewToken:                 goodRev.Msg.ReviewToken,
		ExpectedApplicationUid:      goodRev.Msg.ExpectedApplicationUid,
		ExpectedResourceVersion:     goodRev.Msg.ExpectedResourceVersion,
		ExpectedCurrentManifestHash: goodRev.Msg.ExpectedCurrentManifestHash,
		ExpectedCurrentConfigMap:    goodRev.Msg.ExpectedCurrentConfigMap,
	}))
	require.Error(t, pubErr)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(pubErr))
	require.Contains(t, pubErr.Error(), "cleaned up newly created ConfigMap")

	// Confirm newly created ConfigMap was cleaned up, while pre-existing ConfigMaps were untouched!
	var checkCM corev1.ConfigMap
	require.True(t, apierrors.IsNotFound(cl.Get(ctx, client.ObjectKey{Namespace: "pipeline-prod", Name: goodRev.Msg.ConfigMapName}, &checkCM)))
	require.NoError(t, cl.Get(ctx, client.ObjectKey{Namespace: "pipeline-prod", Name: "mutable-snap"}, &checkCM))
	require.NoError(t, cl.Get(ctx, client.ObjectKey{Namespace: "pipeline-prod", Name: "collision-snap"}, &checkCM))

	// Tampered token rejected before any write.
	failUpdateConflict = false
	_, tokErr := srv.PublishVersionedArtifact(ctx, connect.NewRequest(&paprikav1.PublishVersionedArtifactRequest{
		ApplicationNamespace:    "pipeline-prod",
		ApplicationName:         "checkout",
		Artifact:                f23ProtoArtifact(),
		ConfigMapName:           goodRev.Msg.ConfigMapName,
		ManifestsYaml:           prodYAML,
		ReviewToken:             "pub-tampered-token",
		ExpectedApplicationUid:  goodRev.Msg.ExpectedApplicationUid,
		ExpectedResourceVersion: goodRev.Msg.ExpectedResourceVersion,
	}))
	require.Error(t, tokErr)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(tokErr))

	// Auth and audit classification checks.
	a1, r1 := auth.ActionFor(v1connect.PaprikaServiceGetArtifactComposerProcedure)
	require.Equal(t, auth.ActionRead, a1)
	require.Equal(t, auth.ResourceApplications, r1)

	a2, r2 := auth.ActionFor(v1connect.PaprikaServiceReviewArtifactPublicationProcedure)
	require.Equal(t, auth.ActionRead, a2)
	require.Equal(t, auth.ResourceApplications, r2)

	a3, r3 := auth.ActionFor(v1connect.PaprikaServicePublishVersionedArtifactProcedure)
	require.Equal(t, auth.ActionWrite, a3)
	require.Equal(t, auth.ResourceApplications, r3)

	act, _, mutating := classifyAudit(v1connect.PaprikaServicePublishVersionedArtifactProcedure)
	require.True(t, mutating)
	require.Equal(t, "publish", act)

	// Read-only caller denied PublishVersionedArtifact.
	roSrv, _ := newArtifactComposerTestServer(
		t,
		[]client.Object{prodApp},
		interceptor.Funcs{},
		WithAuthorizer(preflightTestAuthorizer{allowRead: true, allowWrite: false}),
	)
	_, roErr := roSrv.PublishVersionedArtifact(ctx, connect.NewRequest(&paprikav1.PublishVersionedArtifactRequest{
		ApplicationNamespace:    "pipeline-prod",
		ApplicationName:         "checkout",
		Artifact:                f23ProtoArtifact(),
		ManifestsYaml:           prodYAML,
		ReviewToken:             goodRev.Msg.ReviewToken,
		ExpectedApplicationUid:  goodRev.Msg.ExpectedApplicationUid,
		ExpectedResourceVersion: goodRev.Msg.ExpectedResourceVersion,
	}))
	require.Error(t, roErr)
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(roErr))
}
