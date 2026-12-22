package stream

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	corev1listers "k8s.io/client-go/listers/core/v1"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
)

func TestPodLogTailerUsesInformerListerWithoutNetworkList(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	eng := NewEngine(&Config{Now: func() time.Time { return now }})
	defer eng.Close()

	client := fake.NewClientset()
	var networkLists atomic.Int64
	client.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		networkLists.Add(1)
		return false, nil, nil
	})

	indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	if err := indexer.Add(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout-canary-1",
			Namespace: "prod",
			Labels:    map[string]string{"app": "checkout"},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "api"}},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{{Name: "api", Ready: false, RestartCount: 3}},
		},
	}); err != nil {
		t.Fatalf("seed pod indexer: %v", err)
	}
	lister := corev1listers.NewPodLister(indexer)

	tailer := NewPodLogTailer(eng)
	tailer.RegisterClusterWithLister("in-cluster", client, lister, func() bool { return true })
	defer tailer.stopAll()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Target with no matching pod must use the in-memory lister (0 network lists)
	// and activate negative backoff on immediate retries.
	emptyTarget := &FocusTarget{Key: "in-cluster/prod/missing-app", Cluster: "in-cluster", Namespace: "prod", Application: "missing-app"}
	if tailer.attachBestPodForTarget(ctx, emptyTarget) {
		t.Fatal("expected no pod attachment for missing-app")
	}
	if tailer.attachBestPodForTarget(ctx, emptyTarget) {
		t.Fatal("expected backed-off miss to return false")
	}
	if got := networkLists.Load(); got != 0 {
		t.Fatalf("network pod lists = %d, want 0 when synced PodLister is registered", got)
	}

	// Target matching seeded pod attaches straight from PodLister with 0 network lists.
	hotTarget := &FocusTarget{Key: "in-cluster/prod/checkout", Cluster: "in-cluster", Namespace: "prod", Application: "checkout"}
	if !tailer.attachBestPodForTarget(ctx, hotTarget) {
		t.Fatal("expected pod attachment from synced PodLister")
	}
	if got := networkLists.Load(); got != 0 {
		t.Fatalf("network pod lists after attach = %d, want 0", got)
	}
}
