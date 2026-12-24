package clusters

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/event"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
)

func TestCountClusterPodsAndNamespacesUsesMetadataClientFastPath(t *testing.T) {
	ctx := context.Background()

	typed := k8sfake.NewClientset()
	var fullPodLists, fullNSLists atomic.Int64
	typed.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		fullPodLists.Add(1)
		return false, nil, nil
	})
	typed.PrependReactor("list", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
		fullNSLists.Add(1)
		return false, nil, nil
	})

	scheme := metadatafake.NewTestScheme()
	if err := metav1.AddMetaToScheme(scheme); err != nil {
		t.Fatalf("add meta to scheme: %v", err)
	}
	metaCli := metadatafake.NewSimpleMetadataClient(scheme)
	metaCli.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		la, ok := action.(k8stesting.ListAction)
		if !ok {
			return false, nil, nil
		}
		if la.GetListRestrictions().Fields.String() == "status.phase=Running" {
			return true, &metav1.List{
				Items: []runtime.RawExtension{
					{Object: &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: "p1", Namespace: "ns1"}}},
				},
			}, nil
		}
		return true, &metav1.List{
			Items: []runtime.RawExtension{
				{Object: &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: "p1", Namespace: "ns1"}}},
				{Object: &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: "p2", Namespace: "ns1"}}},
			},
		}, nil
	})
	metaCli.PrependReactor("list", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &metav1.List{
			Items: []runtime.RawExtension{
				{Object: &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: "ns1"}}},
			},
		}, nil
	})

	total, running, err := countClusterPods(ctx, typed, metaCli)
	if err != nil {
		t.Fatalf("countClusterPods(meta): %v", err)
	}
	if total != 2 || running != 1 {
		t.Fatalf("countClusterPods(meta) = (%d, %d), want (2, 1)", total, running)
	}
	nsCount, err := countClusterNamespaces(ctx, typed, metaCli)
	if err != nil {
		t.Fatalf("countClusterNamespaces(meta): %v", err)
	}
	if nsCount != 1 {
		t.Fatalf("countClusterNamespaces(meta) = %d, want 1", nsCount)
	}
	if fullPodLists.Load() != 0 || fullNSLists.Load() != 0 {
		t.Fatalf("expected 0 full typed lists when metadata client succeeds, got pods=%d ns=%d",
			fullPodLists.Load(), fullNSLists.Load())
	}

	// Fallback path when metadata client is nil.
	typedFallback := k8sfake.NewClientset(
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: "ns1"}, Status: corev1.PodStatus{Phase: corev1.PodRunning}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "b", Namespace: "ns1"}, Status: corev1.PodStatus{Phase: corev1.PodPending}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns1"}},
	)
	total, running, err = countClusterPods(ctx, typedFallback, nil)
	if err != nil || total != 2 || running != 1 {
		t.Fatalf("countClusterPods(fallback) = (%d, %d, %v), want (2, 1, nil)", total, running, err)
	}
	nsCount, err = countClusterNamespaces(ctx, typedFallback, nil)
	if err != nil || nsCount != 1 {
		t.Fatalf("countClusterNamespaces(fallback) = (%d, %v), want (1, nil)", nsCount, err)
	}
}

func TestCountMetadataFastUsesRemainingItemCount(t *testing.T) {
	scheme := metadatafake.NewTestScheme()
	if err := metav1.AddMetaToScheme(scheme); err != nil {
		t.Fatalf("add meta to scheme: %v", err)
	}
	metaCli := metadatafake.NewSimpleMetadataClient(scheme)
	remaining := int64(249)
	metaCli.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &metav1.List{
			ListMeta: metav1.ListMeta{
				Continue:           "opaque-token",
				RemainingItemCount: &remaining,
			},
			Items: []runtime.RawExtension{
				{Object: &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: "p-0", Namespace: "default"}}},
			},
		}, nil
	})
	got, ok := countMetadataFast(context.Background(), metaCli, podsInventoryGVR)
	if !ok || got != 250 {
		t.Fatalf("countMetadataFast = (%d, %v), want (250, true)", got, ok)
	}
}

func TestCountPodsTableFastUsesTableProjectionWithoutObjectPayload(t *testing.T) {
	var gotAccept, gotFieldSel, gotRV, gotIncludeObj string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/pods" {
			http.NotFound(w, r)
			return
		}
		gotAccept = r.Header.Get("Accept")
		gotFieldSel = r.URL.Query().Get("fieldSelector")
		gotRV = r.URL.Query().Get("resourceVersion")
		gotIncludeObj = r.URL.Query().Get("includeObject")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"Table","apiVersion":"meta.k8s.io/v1","rows":[{"cells":["p1"]},{"cells":["p2"]},{"cells":["p3"]}]}`))
	}))
	defer srv.Close()

	cli, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatalf("new clientset: %v", err)
	}
	got, ok := countPodsTableFast(context.Background(), cli)
	if !ok || got != 3 {
		t.Fatalf("countPodsTableFast = (%d, %v), want (3, true)", got, ok)
	}
	if gotAccept != k8sTableAcceptHeader {
		t.Fatalf("Accept = %q, want %q", gotAccept, k8sTableAcceptHeader)
	}
	if gotFieldSel != "status.phase=Running" || gotRV != "0" || gotIncludeObj != "None" {
		t.Fatalf("query params = (fieldSelector=%q, rv=%q, includeObject=%q)", gotFieldSel, gotRV, gotIncludeObj)
	}
}

func TestClusterUpdateFilterSuppressesObservationEchoes(t *testing.T) {
	pred := clusterUpdateFilter()
	now := metav1.Now()
	later := metav1.NewTime(now.Add(30 * time.Second))

	base := &clustersv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "in-cluster", Namespace: "paprika-e2e", Generation: 2},
		Status: clustersv1alpha1.ClusterStatus{
			Phase:               clustersv1alpha1.ClusterPhaseHealthy,
			LastHealthCheckTime: &now,
		},
	}

	// Self-inflicted observation status write must NOT re-trigger reconcile.
	statusEcho := base.DeepCopy()
	statusEcho.ResourceVersion = "2"
	statusEcho.Status.LastHealthCheckTime = &later
	if pred.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: statusEcho}) {
		t.Fatal("expected observation-only status echo to be filtered out")
	}

	// Spec change (Generation bump) must wake up immediately.
	specEdit := base.DeepCopy()
	specEdit.Generation = 3
	if !pred.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: specEdit}) {
		t.Fatal("expected generation bump to trigger reconcile")
	}

	// Satellite heartbeat (LastSeen / Sequence advance) must wake up immediately.
	satOld := base.DeepCopy()
	satOld.Status.Satellite = &clustersv1alpha1.SatelliteStatus{Sequence: 1, LastSeen: &now}
	satNew := base.DeepCopy()
	satNew.Status.Satellite = &clustersv1alpha1.SatelliteStatus{Sequence: 2, LastSeen: &later}
	if !pred.Update(event.UpdateEvent{ObjectOld: satOld, ObjectNew: satNew}) {
		t.Fatal("expected satellite report update to trigger reconcile")
	}
}
