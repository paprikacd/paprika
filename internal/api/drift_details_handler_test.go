package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func newDriftTestServer(t *testing.T, ctrlObjs []client.Object, liveObjs []runtime.Object, opts ...ServerOption) *PaprikaServer {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))
	require.NoError(t, clustersv1alpha1.AddToScheme(scheme))

	cl := ctrlfake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(ctrlObjs...).
		WithStatusSubresource(&pipelinesv1alpha1.Application{}, &pipelinesv1alpha1.Release{}, &clustersv1alpha1.Cluster{}).
		Build()

	dynScheme := runtime.NewScheme()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(dynScheme, map[schema.GroupVersionResource]string{
		{Group: "apps", Version: "v1", Resource: "deployments"}: "DeploymentList",
		{Group: "", Version: "v1", Resource: "services"}:        "ServiceList",
		{Group: "", Version: "v1", Resource: "configmaps"}:      "ConfigMapList",
	}, liveObjs...)

	allOpts := append([]ServerOption{WithDynamicClient(dyn)}, opts...)
	return NewPaprikaServer(cl, nil, allOpts...)
}

const f21CheckoutDesiredYAML = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-service
  namespace: payments
spec:
  replicas: 4
  template:
    spec:
      containers:
        - name: app
          image: ghcr.io/acme/checkout:v2.8.0
          resources:
            requests:
              cpu: 200m
              memory: 1Gi
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: checkout-missing-cm
  namespace: payments
data:
  mode: live
`

func f21LiveCheckoutDeployment(observedAt metav1.Time) *unstructured.Unstructured {
	u := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":            "checkout-service",
				"namespace":       "payments",
				"resourceVersion": "50421",
			},
			"spec": map[string]any{
				"replicas": int64(3),
				"template": map[string]any{
					"spec": map[string]any{
						"containers": []any{
							map[string]any{
								"name":  "app",
								"image": "ghcr.io/acme/checkout:v2.8.0",
								"resources": map[string]any{
									"requests": map[string]any{
										"cpu":    "250m",
										"memory": "1024Mi",
									},
								},
							},
						},
					},
				},
			},
		},
	}
	u.SetManagedFields([]metav1.ManagedFieldsEntry{
		{
			Manager:  "kube-controller-manager",
			Time:     &observedAt,
			FieldsV1: &metav1.FieldsV1{Raw: []byte(`{"f:spec":{"f:replicas":{}}}`)},
		},
	})
	return u
}

func TestListDriftDetails_AndDataSourceProbe(t *testing.T) {
	t.Parallel()

	observedAt := metav1.NewTime(time.Date(2026, 11, 10, 14, 15, 0, 0, time.UTC))
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "payments"},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "payments",
			Stages:  []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "prod", Ring: 1}},
			IgnoreDifferences: []pipelinesv1alpha1.IgnoreDiff{
				{
					Group:        "apps",
					Kind:         "Deployment",
					Name:         "checkout-service",
					Namespace:    "payments",
					JSONPointers: []string{"/spec/replicas"},
					Reason:       "HPA manages replicas",
				},
			},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			CurrentStage:    "prod",
			ReleaseRef:      "rel-280",
			AppliedRevision: "v2.8.0",
			Resources: []pipelinesv1alpha1.ResourceSync{
				{Kind: "Deployment", Name: "checkout-service", Namespace: "payments", Status: "OutOfSync"},
				{Kind: "ConfigMap", Name: "checkout-missing-cm", Namespace: "payments", Status: "Missing"},
			},
		},
	}
	rel := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Name: "rel-280", Namespace: "payments"},
		Spec:       pipelinesv1alpha1.ReleaseSpec{Target: "checkout-prod"},
		Status:     pipelinesv1alpha1.ReleaseStatus{RenderedManifestSnapshot: "snap-rel-280"},
	}
	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-prod", Namespace: "payments"},
	}
	snapCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "snap-rel-280", Namespace: "payments"},
		Data:       map[string]string{"manifests.yaml": f21CheckoutDesiredYAML},
	}

	srv := newDriftTestServer(t,
		[]client.Object{app, rel, stage, snapCM},
		[]runtime.Object{f21LiveCheckoutDeployment(observedAt)},
	)

	t.Run("GetDataSources reports DRIFT_DETAIL OK when collector is wired", func(t *testing.T) {
		t.Parallel()
		status := srv.driftDetailDataSourceStatus(driftDetailUnavailableReason)
		require.Equal(t, paprikav1.DataState_DATA_STATE_OK, status.State)
		require.Equal(t, driftDetailProviderName, status.Provider)
		require.Greater(t, status.ObservedAtUnixMs, int64(0))
		require.Empty(t, status.UnavailableReason)
	})

	t.Run("ListDriftDetails projects normalized fields, ignore classification, managedFields, and missing resources", func(t *testing.T) {
		t.Parallel()
		resp, err := srv.ListDriftDetails(t.Context(), connect.NewRequest(&paprikav1.ListDriftDetailsRequest{
			Namespace:     "payments",
			Application:   "checkout",
			IncludeFields: true,
			PageSize:      10,
		}))
		require.NoError(t, err)
		require.Equal(t, paprikav1.DataState_DATA_STATE_OK, resp.Msg.State)
		require.Equal(t, uint32(1), resp.Msg.DriftedCount)
		require.Equal(t, uint32(1), resp.Msg.MissingCount)
		require.Equal(t, uint32(0), resp.Msg.PrunedCount)
		require.Greater(t, resp.Msg.EvaluatedAtUnixMs, int64(0))
		require.Len(t, resp.Msg.Resources, 2)

		deploy := resp.Msg.Resources[0]
		require.Equal(t, "apps", deploy.Group)
		require.Equal(t, "v1", deploy.Version)
		require.Equal(t, "Deployment", deploy.Kind)
		require.Equal(t, "checkout-service", deploy.Name)
		require.Equal(t, paprikav1.FleetSyncState_FLEET_SYNC_STATE_OUT_OF_SYNC, deploy.Sync)
		require.Equal(t, paprikav1.DriftReason_DRIFT_REASON_FIELD_CHANGED, deploy.Reason)
		require.Equal(t, uint32(2), deploy.ChangedFieldCount)
		require.Equal(t, "kube-controller-manager", deploy.LastAppliedBy)
		require.Equal(t, observedAt.UnixMilli(), deploy.LastAppliedAtUnixMs)
		require.Len(t, deploy.Fields, 2)
		require.Len(t, resp.Msg.IgnoreRules, 1)
		require.Equal(t, "HPA manages replicas", resp.Msg.IgnoreRules[0].Reason)
		require.Equal(t, []string{"/spec/replicas"}, resp.Msg.IgnoreRules[0].JsonPointers)
		require.Equal(t, "/spec/replicas", deploy.Fields[0].Path)
		require.True(t, deploy.Fields[0].Ignored)
		require.Equal(t, "/spec/template/spec/containers/0/resources/requests/cpu", deploy.Fields[1].Path)
		require.False(t, deploy.Fields[1].Ignored)
		require.Equal(t, "200m", deploy.Fields[1].Desired)
		require.Equal(t, "250m", deploy.Fields[1].Live)

		missing := resp.Msg.Resources[1]
		require.Equal(t, "ConfigMap", missing.Kind)
		require.Equal(t, paprikav1.DriftReason_DRIFT_REASON_RESOURCE_MISSING, missing.Reason)
		require.Equal(t, paprikav1.DataState_DATA_STATE_OK, missing.DetailState)
	})

	t.Run("cursor pagination slices bounded pages cleanly", func(t *testing.T) {
		t.Parallel()
		page1, err := srv.ListDriftDetails(t.Context(), connect.NewRequest(&paprikav1.ListDriftDetailsRequest{
			Namespace: "payments", Application: "checkout", PageSize: 1,
		}))
		require.NoError(t, err)
		require.Len(t, page1.Msg.Resources, 1)
		require.Equal(t, "offset:1", page1.Msg.NextCursor)

		page2, err := srv.ListDriftDetails(t.Context(), connect.NewRequest(&paprikav1.ListDriftDetailsRequest{
			Namespace: "payments", Application: "checkout", PageSize: 1, Cursor: page1.Msg.NextCursor,
		}))
		require.NoError(t, err)
		require.Len(t, page2.Msg.Resources, 1)
		require.Empty(t, page2.Msg.NextCursor)
	})

	t.Run("unreachable satellite target never reports aligned/synced", func(t *testing.T) {
		t.Parallel()
		agentCluster := &clustersv1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "edge-sat", Namespace: "payments"},
			Spec:       clustersv1alpha1.ClusterSpec{Mode: clustersv1alpha1.ClusterModeAgent},
			Status:     clustersv1alpha1.ClusterStatus{Phase: clustersv1alpha1.ClusterPhaseHealthy},
		}
		agentStage := &pipelinesv1alpha1.Stage{
			ObjectMeta: metav1.ObjectMeta{Name: "sat-stage", Namespace: "payments"},
			Spec: pipelinesv1alpha1.StageSpec{
				Cluster: pipelinesv1alpha1.ClusterRef{Name: "edge-sat", Namespace: "payments"},
			},
		}
		satApp := &pipelinesv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: "sat-app", Namespace: "payments"},
			Spec:       pipelinesv1alpha1.ApplicationSpec{Project: "payments"},
			Status: pipelinesv1alpha1.ApplicationStatus{
				ReleaseRef: "rel-sat",
				Resources:  []pipelinesv1alpha1.ResourceSync{{Kind: "Deployment", Name: "edge-api", Namespace: "payments", Status: "Synced"}},
			},
		}
		satRel := &pipelinesv1alpha1.Release{
			ObjectMeta: metav1.ObjectMeta{Name: "rel-sat", Namespace: "payments"},
			Spec:       pipelinesv1alpha1.ReleaseSpec{Target: "sat-stage"},
		}
		satSrv := newDriftTestServer(t, []client.Object{agentCluster, agentStage, satApp, satRel}, nil)

		resp, err := satSrv.ListDriftDetails(t.Context(), connect.NewRequest(&paprikav1.ListDriftDetailsRequest{
			Namespace: "payments", Application: "sat-app", IncludeFields: true,
		}))
		require.NoError(t, err)
		require.Equal(t, paprikav1.DataState_DATA_STATE_NOT_AVAILABLE, resp.Msg.State)
		require.Len(t, resp.Msg.Resources, 1)
		require.Equal(t, paprikav1.FleetSyncState_FLEET_SYNC_STATE_UNKNOWN, resp.Msg.Resources[0].Sync)
		require.Equal(t, paprikav1.DataState_DATA_STATE_NOT_AVAILABLE, resp.Msg.Resources[0].DetailState)
	})
}

func TestGetFleetDriftReview_ClusterMatrixRecurrenceAndAuth(t *testing.T) {
	t.Parallel()

	observedAt := metav1.NewTime(time.Date(2026, 11, 10, 14, 15, 0, 0, time.UTC))

	// 2 apps in payments both drifting on CPU request 200m -> 250m (triggers cross-fleet recurrence)
	// plus 1 registered unhealthy cluster (must report UNREACHABLE, never ALIGNED)
	// plus 1 registered healthy cluster with no drifted apps (ALIGNED)
	// plus 1 unauthorized app in secret-ns (must be excluded by RBAC)
	healthyCluster := &clustersv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "clu-a1", Namespace: "payments"},
		Spec:       clustersv1alpha1.ClusterSpec{Mode: clustersv1alpha1.ClusterModeDirect},
		Status:     clustersv1alpha1.ClusterStatus{Phase: clustersv1alpha1.ClusterPhaseHealthy, LastHealthCheckTime: &observedAt},
	}
	unreachableCluster := &clustersv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "clu-d2", Namespace: "payments"},
		Spec:       clustersv1alpha1.ClusterSpec{Mode: clustersv1alpha1.ClusterModeDirect},
		Status: clustersv1alpha1.ClusterStatus{
			Phase:               clustersv1alpha1.ClusterPhaseUnhealthy,
			LastHealthCheckTime: &observedAt,
		},
	}
	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "prod-stage", Namespace: "payments"},
	}

	makeApp := func(name, ns, project, deployName string) (*pipelinesv1alpha1.Application, *pipelinesv1alpha1.Release, *corev1.ConfigMap, *unstructured.Unstructured) {
		desired := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: ` + deployName + `
  namespace: ` + ns + `
spec:
  replicas: 4
  template:
    spec:
      containers:
        - name: app
          resources:
            requests:
              cpu: 200m
`
		app := &pipelinesv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec: pipelinesv1alpha1.ApplicationSpec{
				Project: project,
				Operations: &pipelinesv1alpha1.ApplicationOperations{
					Owner:      "platform",
					OwnerLabel: "checkout",
					OnCall:     "#checkout",
				},
				IgnoreDifferences: []pipelinesv1alpha1.IgnoreDiff{
					{Group: "apps", Kind: "Deployment", Name: deployName, Namespace: ns, JSONPointers: []string{"/spec/replicas"}, Reason: "HPA"},
				},
			},
			Status: pipelinesv1alpha1.ApplicationStatus{
				ReleaseRef:      name + "-rel",
				AppliedRevision: "v2.8.0",
				Resources:       []pipelinesv1alpha1.ResourceSync{{Kind: "Deployment", Name: deployName, Namespace: ns, Status: "OutOfSync"}},
			},
		}
		rel := &pipelinesv1alpha1.Release{
			ObjectMeta: metav1.ObjectMeta{Name: name + "-rel", Namespace: ns},
			Spec:       pipelinesv1alpha1.ReleaseSpec{Target: "prod-stage"},
			Status:     pipelinesv1alpha1.ReleaseStatus{RenderedManifestSnapshot: name + "-snap"},
		}
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: name + "-snap", Namespace: ns},
			Data:       map[string]string{"manifests.yaml": desired},
		}
		live := f21LiveCheckoutDeployment(observedAt)
		live.SetName(deployName)
		live.SetNamespace(ns)
		return app, rel, cm, live
	}

	app1, rel1, cm1, live1 := makeApp("checkout", "payments", "payments", "checkout-service")
	app2, rel2, cm2, live2 := makeApp("orders", "payments", "payments", "orders-service")
	hiddenApp, hiddenRel, hiddenCM, hiddenLive := makeApp("vault", "secret-ns", "security", "vault-service")

	authorizer := auth.NewRBACAuthorizer([]auth.RBACRule{{
		Subjects:   []string{"alice"},
		Actions:    []string{"read"},
		Resources:  []string{"applications"},
		Namespaces: []string{"payments"},
		Projects:   []string{"payments"},
	}})

	srv := newDriftTestServer(t,
		[]client.Object{healthyCluster, unreachableCluster, stage, app1, rel1, cm1, app2, rel2, cm2, hiddenApp, hiddenRel, hiddenCM},
		[]runtime.Object{live1, live2, hiddenLive},
		WithAuthorizer(authorizer),
	)

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "alice"})
	resp, err := srv.GetFleetDriftReview(ctx, connect.NewRequest(&paprikav1.GetFleetDriftReviewRequest{
		IncludeFields: true,
		PageSize:      50,
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, resp.Msg.State)
	require.Equal(t, uint32(2), resp.Msg.TotalApplicationsScanned)
	require.Equal(t, uint32(3), resp.Msg.TotalClusters)
	require.Equal(t, uint32(1), resp.Msg.AlignedClusters)
	require.Equal(t, uint32(1), resp.Msg.DriftedClusters)
	require.Equal(t, uint32(1), resp.Msg.UnreachableClusters)
	require.Contains(t, resp.Msg.RecurrenceNotice, "current snapshot")

	// Unauthorized secret-ns app must not appear anywhere.
	require.Len(t, resp.Msg.Resources, 2)
	for _, r := range resp.Msg.Resources {
		require.Equal(t, "payments", r.ApplicationNamespace)
		require.Equal(t, "50421", r.ResourceVersion)
		require.Equal(t, "v2.8.0", r.DesiredRevision)
		require.Equal(t, uint32(1), r.ActionableFieldCount)
		require.Equal(t, uint32(1), r.IgnoredFieldCount)
		require.Equal(t, "platform", r.Owner)
		require.Equal(t, "#checkout", r.OnCall)
		require.Len(t, r.ExistingIgnoreRules, 1)
	}

	// Both deployments drifted on CPU 200m -> 250m and replicas 4 -> 3 => 2 recurrence groups.
	require.Len(t, resp.Msg.RecurringDifferences, 2)
	require.Equal(t, uint32(2), resp.Msg.RecurringDifferences[0].OccurrenceCount)

	// Verify auth classification treats GetFleetDriftReview as read-only on applications.
	act, res := auth.ActionFor(v1connect.PaprikaServiceGetFleetDriftReviewProcedure)
	require.Equal(t, auth.ActionRead, act)
	require.Equal(t, auth.ResourceApplications, res)
}
