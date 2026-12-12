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
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	api "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	pb "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/engine"
)

func newRollbackPlanTestClient(objs ...client.Object) client.Client {
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = api.AddToScheme(scheme)
	return ctrlfake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(objs...).
		WithStatusSubresource(&api.Release{}, &api.Application{}, &api.Stage{}).
		Build()
}

func f24RollbackFixtureObjects() []client.Object {
	base := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	app := &api.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout",
			Namespace: "payments",
			Labels:    map[string]string{"app.paprika.io/project": "payments"},
		},
		Spec: api.ApplicationSpec{
			Project:    "payments",
			SyncPolicy: "Auto",
		},
	}
	stage := &api.Stage{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "production",
			Namespace: "payments",
			UID:       types.UID("uid-stage-prod"),
		},
		Spec: api.StageSpec{
			Name:    "production",
			Ring:    2,
			Cluster: api.ClusterRef{Name: "mel-prod", Mode: api.ClusterModeDirect},
		},
	}
	rel281 := &api.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "rel-281",
			Namespace:         "payments",
			UID:               types.UID("uid-rel-281"),
			CreationTimestamp: metav1.NewTime(base.Add(2 * time.Hour)),
			Labels:            map[string]string{engine.ApplicationNameLabelKey: "checkout"},
			Annotations:       map[string]string{rollbackSourceRevisionAnnotation: "v2.8.1"},
		},
		Spec:   api.ReleaseSpec{Target: "production", Pipeline: "checkout-cd"},
		Status: api.ReleaseStatus{Phase: api.ReleaseComplete, RenderedManifestSnapshot: "snap-281"},
	}
	rel280 := &api.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "rel-280",
			Namespace:         "payments",
			UID:               types.UID("uid-rel-280"),
			CreationTimestamp: metav1.NewTime(base.Add(time.Hour)),
			Labels:            map[string]string{engine.ApplicationNameLabelKey: "checkout"},
			Annotations:       map[string]string{rollbackSourceRevisionAnnotation: "v2.8.0"},
		},
		Spec:   api.ReleaseSpec{Target: "production", Pipeline: "checkout-cd"},
		Status: api.ReleaseStatus{Phase: api.ReleaseComplete, RenderedManifestSnapshot: "snap-280"},
	}
	rel279 := &api.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "rel-279",
			Namespace:         "payments",
			UID:               types.UID("uid-rel-279"),
			CreationTimestamp: metav1.NewTime(base),
			Labels:            map[string]string{engine.ApplicationNameLabelKey: "checkout"},
			Annotations:       map[string]string{rollbackSourceRevisionAnnotation: "v2.7.9"},
		},
		Spec:   api.ReleaseSpec{Target: "production", Pipeline: "checkout-cd"},
		Status: api.ReleaseStatus{Phase: api.ReleaseSuperseded, RenderedManifestSnapshot: "snap-279"},
	}
	snap281 := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "snap-281", Namespace: "payments", UID: types.UID("uid-snap-281")},
		Data: map[string]string{
			"manifests.yaml": `apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: payments
spec:
  template:
    spec:
      containers:
        - name: api
          image: ghcr.io/acme/checkout@sha256:8ac491bf
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: checkout-config
  namespace: payments
data:
  release: config-42
---
apiVersion: v1
kind: Service
metadata:
  name: checkout
  namespace: payments
spec:
  ports:
    - port: 80
`,
		},
	}
	snap280 := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "snap-280", Namespace: "payments", UID: types.UID("uid-snap-280")},
		Data: map[string]string{
			"manifests.yaml": `apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: payments
spec:
  template:
    spec:
      containers:
        - name: api
          image: ghcr.io/acme/checkout@sha256:45b2d120
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: checkout-config
  namespace: payments
data:
  release: config-39
---
apiVersion: v1
kind: Service
metadata:
  name: checkout
  namespace: payments
spec:
  ports:
    - port: 80
`,
		},
	}
	snap279 := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "snap-279", Namespace: "payments", UID: types.UID("uid-snap-279")},
		Data: map[string]string{
			"manifests.yaml": `apiVersion: v1
kind: ConfigMap
metadata:
  name: checkout-config
  namespace: payments
data:
  release: config-38
`,
		},
	}
	return []client.Object{app, stage, rel281, rel280, rel279, snap281, snap280, snap279}
}

func TestGetReleaseRollbackPlan_F24FixtureAndDistinctIdentities(t *testing.T) {
	t.Parallel()
	cl := newRollbackPlanTestClient(f24RollbackFixtureObjects()...)
	srv := NewPaprikaServer(cl, nil)

	resp, err := srv.GetReleaseRollbackPlan(t.Context(), connect.NewRequest(&pb.GetReleaseRollbackPlanRequest{
		Namespace: "payments",
		Name:      "rel-281",
	}))
	require.NoError(t, err)
	plan := resp.Msg

	require.True(t, plan.Eligible)
	require.Equal(t, "checkout", plan.ApplicationName)
	require.Equal(t, engine.RollbackSelectionController, plan.SelectionMode)
	require.True(t, len(plan.PlanVersion) > 4 && plan.PlanVersion[:4] == "rbp-")
	require.NotZero(t, plan.ObservedAtUnixMs)

	// Distinct Current release vs Restore snapshot identities
	require.Equal(t, "rel-281", plan.CurrentRelease.Name)
	require.Equal(t, "uid-rel-281", plan.CurrentRelease.Uid)
	require.Equal(t, "v2.8.1", plan.CurrentRelease.Revision)

	require.Equal(t, "rel-280", plan.RestoreSnapshot.Name)
	require.Equal(t, "uid-rel-280", plan.RestoreSnapshot.Uid)
	require.Equal(t, "v2.8.0", plan.RestoreSnapshot.Revision)
	require.Equal(t, "snap-280", plan.RestoreSnapshot.SnapshotName)
	require.Equal(t, "uid-snap-280", plan.RestoreSnapshot.SnapshotUid)
	require.True(t, plan.RestoreSnapshot.SnapshotRetained)
	require.Contains(t, plan.RestoreSnapshot.SnapshotHash, "sha256:")

	// Target identity
	require.Equal(t, "production", plan.Target.StageName)
	require.Equal(t, "mel-prod", plan.Target.ClusterName)
	require.True(t, plan.Target.StageAvailable)
	require.Contains(t, plan.Target.TargetConfigHash, "sha256:")

	// Resource delta matches F24 fixture
	require.Len(t, plan.Changes, 3)
	byName := make(map[string]*pb.RollbackResourceDelta, len(plan.Changes))
	for _, ch := range plan.Changes {
		byName[ch.Name] = ch
	}
	require.Equal(t, "modify", byName["checkout-api"].ChangeKind)
	require.Equal(t, "Image", byName["checkout-api"].FieldSummary)
	require.Equal(t, "modify", byName["checkout-config"].ChangeKind)
	require.Equal(t, "config-42", byName["checkout-config"].BeforeSummary)
	require.Equal(t, "config-39", byName["checkout-config"].AfterSummary)
	require.Equal(t, "unchanged", byName["checkout"].ChangeKind)

	// Candidates & notices
	require.Len(t, plan.Candidates, 2)
	require.True(t, plan.Candidates[0].ControllerSelected)
	require.Contains(t, plan.ScopeNotice, "Resource rollback only")
	require.Contains(t, plan.SyncBehaviorNotice, "Auto sync")

	// Plan read must never mutate the Release.
	var stored api.Release
	require.NoError(t, cl.Get(t.Context(), client.ObjectKey{Namespace: "payments", Name: "rel-281"}, &stored))
	require.Empty(t, stored.Annotations[rollbackAnnotation])
	require.Empty(t, stored.Annotations[engine.RollbackBindingAnnotation])
}

func TestRollbackRelease_BoundExecutionAndStaleRejection(t *testing.T) {
	t.Parallel()

	t.Run("bound execution stamps binding annotation and returns distinct receipt", func(t *testing.T) {
		t.Parallel()
		cl := newRollbackPlanTestClient(f24RollbackFixtureObjects()...)
		srv := NewPaprikaServer(cl, nil)

		planResp, err := srv.GetReleaseRollbackPlan(t.Context(), connect.NewRequest(&pb.GetReleaseRollbackPlanRequest{
			Namespace: "payments",
			Name:      "rel-281",
		}))
		require.NoError(t, err)
		p := planResp.Msg

		execResp, err := srv.RollbackRelease(t.Context(), connect.NewRequest(&pb.RollbackReleaseRequest{
			Namespace:                 "payments",
			Name:                      "rel-281",
			ExpectedCurrentReleaseUid: ptr(p.CurrentRelease.Uid),
			RestoreReleaseName:        ptr(p.RestoreSnapshot.Name),
			ExpectedRestoreReleaseUid: ptr(p.RestoreSnapshot.Uid),
			ExpectedSnapshotName:      ptr(p.RestoreSnapshot.SnapshotName),
			ExpectedSnapshotUid:       ptr(p.RestoreSnapshot.SnapshotUid),
			ExpectedSnapshotHash:      ptr(p.RestoreSnapshot.SnapshotHash),
			ExpectedTargetConfigHash:  ptr(p.Target.TargetConfigHash),
			ExpectedPlanVersion:       ptr(p.PlanVersion),
		}))
		require.NoError(t, err)
		require.Equal(t, "rel-281", execResp.Msg.CurrentReleaseName)
		require.Equal(t, "uid-rel-281", execResp.Msg.CurrentReleaseUid)
		require.Equal(t, "rel-280", execResp.Msg.RestoreReleaseName)
		require.Equal(t, "uid-rel-280", execResp.Msg.RestoreReleaseUid)
		require.Equal(t, "snap-280", execResp.Msg.SnapshotName)
		require.Equal(t, p.RestoreSnapshot.SnapshotHash, execResp.Msg.SnapshotHash)
		require.Equal(t, p.PlanVersion, execResp.Msg.PlanVersion)

		var stored api.Release
		require.NoError(t, cl.Get(t.Context(), client.ObjectKey{Namespace: "payments", Name: "rel-281"}, &stored))
		require.NotEmpty(t, stored.Annotations[rollbackAnnotation])
		binding, err := engine.UnmarshalRollbackBinding(stored.Annotations[engine.RollbackBindingAnnotation])
		require.NoError(t, err)
		require.Equal(t, p.PlanVersion, binding.PlanVersion)
		require.Equal(t, "rel-280", binding.RestoreRelease)
		require.Equal(t, "snap-280", binding.SnapshotName)
	})

	t.Run("deleted snapshot or rerouted stage rejects stale plan before mutating", func(t *testing.T) {
		t.Parallel()
		cl := newRollbackPlanTestClient(f24RollbackFixtureObjects()...)
		srv := NewPaprikaServer(cl, nil)

		planResp, err := srv.GetReleaseRollbackPlan(t.Context(), connect.NewRequest(&pb.GetReleaseRollbackPlanRequest{
			Namespace: "payments",
			Name:      "rel-281",
		}))
		require.NoError(t, err)
		p := planResp.Msg

		// Reroute stage cluster after plan review
		var stage api.Stage
		require.NoError(t, cl.Get(t.Context(), client.ObjectKey{Namespace: "payments", Name: "production"}, &stage))
		stage.Spec.Cluster.Name = "syd-prod"
		require.NoError(t, cl.Update(t.Context(), &stage))

		_, err = srv.RollbackRelease(t.Context(), connect.NewRequest(&pb.RollbackReleaseRequest{
			Namespace:                 "payments",
			Name:                      "rel-281",
			ExpectedCurrentReleaseUid: ptr(p.CurrentRelease.Uid),
			RestoreReleaseName:        ptr(p.RestoreSnapshot.Name),
			ExpectedRestoreReleaseUid: ptr(p.RestoreSnapshot.Uid),
			ExpectedSnapshotName:      ptr(p.RestoreSnapshot.SnapshotName),
			ExpectedSnapshotUid:       ptr(p.RestoreSnapshot.SnapshotUid),
			ExpectedSnapshotHash:      ptr(p.RestoreSnapshot.SnapshotHash),
			ExpectedTargetConfigHash:  ptr(p.Target.TargetConfigHash),
			ExpectedPlanVersion:       ptr(p.PlanVersion),
		}))
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
		require.ErrorContains(t, err, "target Stage/Cluster routing changed")

		// Delete snapshot after plan review
		var snap corev1.ConfigMap
		require.NoError(t, cl.Get(t.Context(), client.ObjectKey{Namespace: "payments", Name: "snap-280"}, &snap))
		require.NoError(t, cl.Delete(t.Context(), &snap))

		_, err = srv.RollbackRelease(t.Context(), connect.NewRequest(&pb.RollbackReleaseRequest{
			Namespace:            "payments",
			Name:                 "rel-281",
			RestoreReleaseName:   ptr(p.RestoreSnapshot.Name),
			ExpectedSnapshotHash: ptr(p.RestoreSnapshot.SnapshotHash),
		}))
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
		require.ErrorContains(t, err, "missing or was garbage-collected")
	})

	t.Run("auth classification and project RBAC", func(t *testing.T) {
		t.Parallel()
		action, resource := auth.ActionFor(v1connect.PaprikaServiceGetReleaseRollbackPlanProcedure)
		require.Equal(t, auth.ActionRead, action)
		require.Equal(t, auth.ResourceReleases, resource)

		cl := newRollbackPlanTestClient(f24RollbackFixtureObjects()...)
		authorizer := auth.NewRBACAuthorizer([]auth.RBACRule{{
			Subjects:   []string{"dev@example.com"},
			Actions:    []string{"read"},
			Resources:  []string{"applications", "releases"},
			Namespaces: []string{"payments"},
			Projects:   []string{"other-project"},
		}})
		srv := NewPaprikaServer(cl, nil, WithAuthorizer(authorizer))
		ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "dev@example.com"})
		_, err := srv.GetReleaseRollbackPlan(ctx, connect.NewRequest(&pb.GetReleaseRollbackPlanRequest{
			Namespace: "payments",
			Name:      "rel-281",
		}))
		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	})
}
