package clusters

import (
	"context"
	"sync/atomic"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"
	k8stesting "k8s.io/client-go/testing"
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
