package stream

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"
	k8stesting "k8s.io/client-go/testing"
)

type mockK8sCluster struct {
	name     string
	typed    *k8sfake.Clientset
	meta     *metadatafake.FakeMetadataClient
	dynamic  *dynamicfake.FakeDynamicClient
	watchers map[string]*watch.FakeWatcher
	watchMu  sync.Mutex
}

func newMockK8sCluster(name string, objects ...runtime.Object) *mockK8sCluster {
	typed := k8sfake.NewClientset()
	metaScheme := metadatafake.NewTestScheme()
	_ = metav1.AddMetaToScheme(metaScheme)
	metaClient := metadatafake.NewSimpleMetadataClient(metaScheme)

	dynScheme := runtime.NewScheme()
	listKinds := map[schema.GroupVersionResource]string{
		{Group: "pipelines.paprika.io", Version: "v1", Resource: "applications"}:               "ApplicationList",
		{Group: "pipelines.paprika.io", Version: "v1", Resource: "releases"}:                   "ReleaseList",
		{Group: "rollouts.paprika.io", Version: "v1", Resource: "rollouts"}:                    "RolloutList",
		{Group: "pipelines.paprika.io", Version: "v1", Resource: "pipelines"}:                  "PipelineList",
		{Group: "clusters.paprika.io", Version: "v1", Resource: "clusters"}:                    "ClusterList",
		{Group: "observability.paprika.io", Version: "v1", Resource: "observabilityproviders"}: "ObservabilityProviderList",
	}
	dynClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(dynScheme, listKinds, objects...)

	c := &mockK8sCluster{
		name:     name,
		typed:    typed,
		meta:     metaClient,
		dynamic:  dynClient,
		watchers: make(map[string]*watch.FakeWatcher),
	}
	metaClient.PrependWatchReactor("*", func(action k8stesting.Action) (bool, watch.Interface, error) {
		res := action.GetResource().Resource
		return true, c.watcherFor(res), nil
	})
	return c
}

func (c *mockK8sCluster) watcherFor(resource string) *watch.FakeWatcher {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	if w, ok := c.watchers[resource]; ok {
		return w
	}
	w := watch.NewFakeWithChanSize(32, false)
	c.watchers[resource] = w
	return w
}

func (c *mockK8sCluster) emitCRDMetadata(gvr schema.GroupVersionResource, obj *metav1.PartialObjectMetadata) {
	c.watcherFor(gvr.Resource).Add(obj)
}

func (c *mockK8sCluster) source() *ClusterSource {
	return &ClusterSource{
		Name:     c.name,
		Typed:    c.typed,
		Metadata: c.meta,
		Dynamic:  c.dynamic,
	}
}

func (c *mockK8sCluster) emitEvent(t *testing.T, ns, name, evType, reason, kind, objName, msg string) {
	t.Helper()
	now := metav1.NewTime(time.Now().UTC())
	_, err := c.typed.CoreV1().Events(ns).Create(context.Background(), &corev1.Event{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       ns,
			ResourceVersion: "1",
		},
		InvolvedObject: corev1.ObjectReference{
			Kind:      kind,
			Name:      objName,
			Namespace: ns,
		},
		Type:          evType,
		Reason:        reason,
		Message:       msg,
		LastTimestamp: now,
	}, metav1.CreateOptions{})
	require.NoError(t, err)
}

func TestMultiClusterMockedK8s_EventsPodsDeploymentsNodesAndCRDs(t *testing.T) {
	t.Parallel()
	eng := NewEngine(nil)
	defer eng.Close()

	streamer := NewK8sStreamer(eng)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	appGVR := schema.GroupVersionResource{Group: "pipelines.paprika.io", Version: "v1", Resource: "applications"}

	euAppFull := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "pipelines.paprika.io/v1",
			"kind":       "Application",
			"metadata": map[string]any{
				"name":       "checkout-api",
				"namespace":  "commerce",
				"generation": int64(4),
			},
			"status": map[string]any{
				"phase":        "Degraded",
				"healthStatus": "Degraded",
				"message":      "EU canary error budget exceeded",
			},
		},
	}

	us := newMockK8sCluster("prod-us-east")
	eu := newMockK8sCluster("prod-eu-west", euAppFull)
	staging := newMockK8sCluster("staging-apac")

	require.NoError(t, streamer.AttachCluster(ctx, us.source()))
	require.NoError(t, streamer.AttachCluster(ctx, eu.source()))
	require.NoError(t, streamer.AttachCluster(ctx, staging.source()))

	// Verify fleet-wide watcher stats and observed clusters across all 3 clusters.
	stats := eng.Stats()
	require.Equal(t, 12, stats.ProtobufWatchers, "4 built-in protobuf informers per cluster")
	require.Equal(t, 18, stats.CRDMetadataWatchers, "6 CRD metadata informers per cluster")
	require.Equal(t, []string{"prod-eu-west", "prod-us-east", "staging-apac"}, stats.ObservedClusters)

	// Wait briefly for fake informers to start watching before emitting live objects.
	time.Sleep(80 * time.Millisecond)

	// Cluster 1 (prod-us-east): Pod OOMKilled + Deployment rollout stall.
	_, err := us.typed.CoreV1().Pods("commerce").Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout-api-7f9a-us1",
			Namespace: "commerce",
			Labels:    map[string]string{"app.paprika.io/name": "checkout-api"},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:         "checkout",
				RestartCount: 3,
				LastTerminationState: corev1.ContainerState{
					Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137},
				},
			}},
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)

	// Deployment starts healthy, then updates with unavailable replicas & ProgressDeadlineExceeded -> rollout stall.
	desired := int32(3)
	usDeploy, err := us.typed.AppsV1().Deployments("payments").Create(ctx, &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "payments-ledger", Namespace: "payments"},
		Spec:       appsv1.DeploymentSpec{Replicas: &desired},
		Status:     appsv1.DeploymentStatus{Replicas: 3, ReadyReplicas: 3, UnavailableReplicas: 0},
	}, metav1.CreateOptions{})
	require.NoError(t, err)
	time.Sleep(40 * time.Millisecond)
	usDeploy.Status.ReadyReplicas = 1
	usDeploy.Status.UnavailableReplicas = 2
	usDeploy.Status.Conditions = []appsv1.DeploymentCondition{{
		Type:    appsv1.DeploymentProgressing,
		Status:  corev1.ConditionFalse,
		Reason:  "ProgressDeadlineExceeded",
		Message: "ReplicaSet payments-ledger-7c9f has timed out progressing.",
	}}
	_, err = us.typed.AppsV1().Deployments("payments").UpdateStatus(ctx, usDeploy, metav1.UpdateOptions{})
	require.NoError(t, err)

	// Cluster 2 (prod-eu-west): Same app name commerce/checkout-api fails independently
	// AND its Application CRD promotes to Tier-2 full JSON inspection while staging stays Tier-1 meta.
	eu.emitEvent(t, "commerce", "eu-ev-1", corev1.EventTypeWarning, "BackOff", "Pod", "checkout-api-9c2d-eu1", "Back-off restarting failed container checkout")
	eng.SetFocusPin("prod-eu-west", "commerce", "checkout-api", true, 0)
	time.Sleep(40 * time.Millisecond)
	eu.emitCRDMetadata(appGVR, &metav1.PartialObjectMetadata{
		TypeMeta: metav1.TypeMeta{APIVersion: "pipelines.paprika.io/v1", Kind: "Application"},
		ObjectMeta: metav1.ObjectMeta{
			Name:            "checkout-api",
			Namespace:       "commerce",
			Generation:      4,
			ResourceVersion: "401",
		},
	})

	// Cluster 3 (staging-apac): Node MemoryPressure + cool CRD metadata-only sync.
	_, err = staging.typed.CoreV1().Nodes().Create(ctx, &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "apac-gpu-node-01"},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{
				{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
				{Type: corev1.NodeMemoryPressure, Status: corev1.ConditionTrue, Message: "kubelet has memory pressure"},
			},
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)

	staging.emitCRDMetadata(appGVR, &metav1.PartialObjectMetadata{
		TypeMeta: metav1.TypeMeta{APIVersion: "pipelines.paprika.io/v1", Kind: "Application"},
		ObjectMeta: metav1.ObjectMeta{
			Name:            "embed-worker",
			Namespace:       "ml-inference",
			Generation:      1,
			ResourceVersion: "11",
		},
	})
	staging.watcherFor(appGVR.Resource).Modify(&metav1.PartialObjectMetadata{
		TypeMeta: metav1.TypeMeta{APIVersion: "pipelines.paprika.io/v1", Kind: "Application"},
		ObjectMeta: metav1.ObjectMeta{
			Name:            "embed-worker",
			Namespace:       "ml-inference",
			Generation:      1,
			ResourceVersion: "12",
		},
	})

	// Verify multi-cluster anomalies and wire encodings arrive cleanly and remain isolated per cluster.
	require.Eventually(t, func() bool {
		usSnap := eng.Snapshot(&Filter{Clusters: map[string]bool{"prod-us-east": true}}, 50)
		euSnap := eng.Snapshot(&Filter{Clusters: map[string]bool{"prod-eu-west": true}}, 50)
		stSnap := eng.Snapshot(&Filter{Clusters: map[string]bool{"staging-apac": true}}, 50)

		var sawEUFull, sawStagingMeta bool
		for i := range euSnap.Records {
			if euSnap.Records[i].WireEncoding == WireCRDFullJSON && euSnap.Records[i].Entity.Application == "checkout-api" {
				sawEUFull = true
			}
		}
		for i := range stSnap.Records {
			if stSnap.Records[i].WireEncoding == WireCRDMetadataProto && stSnap.Records[i].Entity.Namespace == "ml-inference" {
				sawStagingMeta = true
			}
		}
		return len(usSnap.Anomalies) >= 2 && len(euSnap.Anomalies) >= 1 && len(stSnap.Anomalies) >= 1 && sawEUFull && sawStagingMeta
	}, 4*time.Second, 30*time.Millisecond)

	// Confirm cluster-scoped snapshots NEVER leak records, anomalies, or focus targets across clusters.
	for _, clusterName := range []string{"prod-us-east", "prod-eu-west", "staging-apac"} {
		snap := eng.Snapshot(&Filter{Clusters: map[string]bool{clusterName: true}}, 100)
		require.NotEmpty(t, snap.Records, "cluster %s should have records", clusterName)
		require.NotEmpty(t, snap.Anomalies, "cluster %s should have anomalies", clusterName)
		require.NotEmpty(t, snap.FocusTargets, "cluster %s should have focus targets", clusterName)
		for i := range snap.Records {
			require.Equal(t, clusterName, snap.Records[i].Entity.Cluster)
		}
		for i := range snap.Anomalies {
			require.Equal(t, clusterName, snap.Anomalies[i].Entity.Cluster)
		}
		for i := range snap.FocusTargets {
			require.Equal(t, clusterName, snap.FocusTargets[i].Cluster)
		}
	}

	finalStats := eng.Stats()
	require.Contains(t, finalStats.ObservedNamespaces, "commerce")
	require.Contains(t, finalStats.ObservedNamespaces, "payments")
	require.Contains(t, finalStats.ObservedNamespaces, "ml-inference")
	require.Contains(t, finalStats.ObservedKinds, "Pod")
	require.Contains(t, finalStats.ObservedKinds, "Node")
	require.Contains(t, finalStats.ObservedKinds, "Application")
}

func TestQueryHorizon_IntelligentK8sIngressFilteringAndSubscriptionDemand(t *testing.T) {
	t.Parallel()
	eng := NewEngine(nil)
	defer eng.Close()

	streamer := NewK8sStreamer(eng)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	us := newMockK8sCluster("prod-us-east")
	eu := newMockK8sCluster("prod-eu-west")
	require.NoError(t, streamer.AttachCluster(ctx, us.source()))
	require.NoError(t, streamer.AttachCluster(ctx, eu.source()))
	time.Sleep(80 * time.Millisecond)

	// 1. With NO active subscribers, emit 12 noisy routine Normal events on cold
	// namespaces + 1 real Warning event.
	for i := range 6 {
		us.emitEvent(t, "batch", fmt.Sprintf("us-sched-%d", i), corev1.EventTypeNormal, "Scheduled", "Pod", fmt.Sprintf("job-%d", i), "Successfully assigned batch/job to node-1")
		eu.emitEvent(t, "kube-system", fmt.Sprintf("eu-pull-%d", i), corev1.EventTypeNormal, "Pulled", "Pod", fmt.Sprintf("agent-%d", i), "Container image already present on machine")
	}
	us.emitEvent(t, "batch", "us-warn-1", corev1.EventTypeWarning, "FailedScheduling", "Pod", "gpu-job-1", "0/6 nodes are available: insufficient nvidia.com/gpu")

	require.Eventually(t, func() bool {
		stats := eng.Stats()
		snap := eng.Snapshot(nil, 50)
		return stats.FilteredIngressCount >= 12 && len(snap.Anomalies) >= 1
	}, 3*time.Second, 25*time.Millisecond)

	// Confirm NONE of the 12 noisy routine Normal events polluted the horizon.
	snap := eng.Snapshot(&Filter{Signals: map[string]bool{string(SignalK8sEvent): true}}, 100)
	for i := range snap.Records {
		require.NotEqual(t, "Scheduled", snap.Records[i].Labels["reason"])
		require.NotEqual(t, "Pulled", snap.Records[i].Labels["reason"])
	}

	// 2. Open a subscription explicitly targeting cluster:prod-eu-west namespace:batch.
	// Routine Normal events in prod-eu-west/batch should now be admitted immediately,
	// while unwatched prod-us-east/batch Normal events remain suppressed at ingress!
	euSub := eng.Subscribe(&Filter{
		Search: "cluster:prod-eu-west namespace:batch",
	}, 0, false, 10)
	require.NotNil(t, euSub)
	defer euSub.Close()
	require.Equal(t, 1, eng.Stats().ActiveSubscriptions)

	beforeFiltered := eng.Stats().FilteredIngressCount
	eu.emitEvent(t, "batch", "eu-watched-sched", corev1.EventTypeNormal, "Scheduled", "Pod", "etl-worker-1", "Successfully assigned batch/etl-worker-1")
	us.emitEvent(t, "batch", "us-unwatched-sched", corev1.EventTypeNormal, "Scheduled", "Pod", "etl-worker-9", "Successfully assigned batch/etl-worker-9")

	select {
	case rec := <-euSub.Records:
		require.Equal(t, "prod-eu-west", rec.Entity.Cluster)
		require.Equal(t, "batch", rec.Entity.Namespace)
		require.Equal(t, "Scheduled", rec.Labels["reason"])
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for watched eu batch Scheduled event")
	}

	require.Eventually(t, func() bool {
		return eng.Stats().FilteredIngressCount > beforeFiltered
	}, 2*time.Second, 25*time.Millisecond, "unwatched prod-us-east routine event must still be filtered at ingress")

	// 3. Close the subscription and pin a target entity: routine Normal events on
	// a pinned entity must be admitted at full fidelity even with zero subscribers.
	euSub.Close()
	require.Equal(t, 0, eng.Stats().ActiveSubscriptions)
	eng.SetFocusPin("prod-us-east", "kube-system", "coredns", true, 0)

	us.emitEvent(t, "kube-system", "pinned-started", corev1.EventTypeNormal, "Started", "Pod", "coredns-5d78c9869d-abc12", "Started container coredns")
	require.Eventually(t, func() bool {
		pinnedSnap := eng.Snapshot(&Filter{Search: "cluster:prod-us-east ns:kube-system reason:Started"}, 10)
		return len(pinnedSnap.Records) == 1
	}, 3*time.Second, 25*time.Millisecond)
}

func TestQueryHorizon_StructuredDSLAndFilterEngine(t *testing.T) {
	t.Parallel()
	eng := NewEngine(nil)
	defer eng.Close()

	base := time.Now().UTC().Add(-2 * time.Minute)
	fixtures := []Record{
		{
			Timestamp: base, Signal: SignalK8sEvent, Severity: SeverityCritical,
			Entity: EntityKey{Cluster: "prod-us-east", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-api-7f9a-a1", Pod: "checkout-api-7f9a-a1"},
			Source: "k8s/events", WireEncoding: WireK8sProtobuf,
			Summary: "[OOMKilled] Container checkout exceeded 512Mi",
			Labels:  map[string]string{"reason": "OOMKilled", "team": "checkout"},
		},
		{
			Timestamp: base.Add(5 * time.Second), Signal: SignalLog, Severity: SeverityError,
			Entity: EntityKey{Cluster: "prod-eu-west", Namespace: "payments", Application: "payments-api", Kind: "Pod", Name: "payments-api-2c1b-e1", Pod: "payments-api-2c1b-e1"},
			Source: "k8s/pod-logs", WireEncoding: WireTelemetry,
			Summary: "ERROR stripe connection pool exhausted",
			TraceID: "4bf92f3577b34da6a3ce929d0e0e4736",
			Labels:  map[string]string{"team": "payments"},
		},
		{
			Timestamp: base.Add(10 * time.Second), Signal: SignalK8sResource, Severity: SeverityInfo,
			Entity: EntityKey{Cluster: "staging-apac", Namespace: "ml-inference", Application: "embed-worker", Kind: "Application", Name: "embed-worker"},
			Source: "k8s/crd-meta/applications", WireEncoding: WireCRDMetadataProto,
			Summary: "Application ml-inference/embed-worker metadata synced",
			Labels:  map[string]string{"resource": "applications", "team": "ml"},
		},
		{
			Timestamp: base.Add(15 * time.Second), Signal: SignalK8sResource, Severity: SeverityWarning,
			Entity: EntityKey{Cluster: "prod-eu-west", Namespace: "commerce", Application: "checkout-api", Kind: "Rollout", Name: "checkout-api"},
			Source: "k8s/crd-full/rollouts", WireEncoding: WireCRDFullJSON,
			Summary: "Rollout commerce/checkout-api degraded at canary 25%",
			Labels:  map[string]string{"phase": "Degraded", "team": "checkout"},
		},
		{
			Timestamp: base.Add(20 * time.Second), Signal: SignalK8sEvent, Severity: SeverityInfo,
			Entity: EntityKey{Cluster: "prod-us-east", Namespace: "kube-system", Application: "coredns", Kind: "Pod", Name: "coredns-0", Pod: "coredns-0"},
			Source: "k8s/events", WireEncoding: WireK8sProtobuf,
			Summary: "[Scheduled] Pod/coredns-0 scheduled",
			Labels:  map[string]string{"reason": "Scheduled"},
		},
	}
	for i := range fixtures {
		eng.Ingest(&fixtures[i])
	}

	cases := []struct {
		name      string
		filter    Filter
		wantCount int
		assertFn  func(t *testing.T, recs []Record)
	}{
		{
			name:      "cluster CSV OR filter",
			filter:    Filter{Search: "cluster:prod-eu-west,staging-apac -signal:anomaly"},
			wantCount: 3,
		},
		{
			name:      "exclude namespace and routine reason",
			filter:    Filter{Search: "cluster:prod-us-east -ns:kube-system -signal:anomaly"},
			wantCount: 1,
			assertFn: func(t *testing.T, recs []Record) {
				require.Equal(t, "commerce", recs[0].Entity.Namespace)
			},
		},
		{
			name:      "kind and reason query",
			filter:    Filter{Search: "kind:Pod reason:OOMKilled -signal:anomaly"},
			wantCount: 1,
			assertFn: func(t *testing.T, recs []Record) {
				require.Equal(t, "checkout-api", recs[0].Entity.Application)
			},
		},
		{
			name:      "wire crd-meta only",
			filter:    Filter{Search: "wire:crd-meta"},
			wantCount: 1,
			assertFn: func(t *testing.T, recs []Record) {
				require.Equal(t, WireCRDMetadataProto, recs[0].WireEncoding)
			},
		},
		{
			name:      "wire crd-full only",
			filter:    Filter{Search: "wire:crd-full"},
			wantCount: 1,
			assertFn: func(t *testing.T, recs []Record) {
				require.Equal(t, WireCRDFullJSON, recs[0].WireEncoding)
			},
		},
		{
			name:      "severity threshold >= error excluding anomalies",
			filter:    Filter{Search: "severity>=error -signal:anomaly"},
			wantCount: 2,
		},
		{
			name:      "label selector and trace id",
			filter:    Filter{Search: `label:team=payments trace:4bf92f35 "connection pool"`},
			wantCount: 1,
			assertFn: func(t *testing.T, recs []Record) {
				require.Equal(t, "payments-api", recs[0].Entity.Application)
			},
		},
		{
			name:      "signal:k8s alias matches events and resources",
			filter:    Filter{Search: "signal:k8s -ns:kube-system"},
			wantCount: 3,
		},
		{
			name: "structured Filter fields combined with ExcludeNamespaces",
			filter: Filter{
				Clusters:          map[string]bool{"prod-us-east": true},
				ExcludeNamespaces: map[string]bool{"kube-system": true},
				WireEncodings:     map[string]bool{string(WireK8sProtobuf): true},
			},
			wantCount: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := eng.Snapshot(&tc.filter, 50)
			require.Len(t, snap.Records, tc.wantCount)
			if tc.assertFn != nil {
				tc.assertFn(t, snap.Records)
			}
		})
	}
}

func TestSubscriptionManager_MultiClusterIsolationLiveUpdateAndBackpressure(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig()
	cfg.SubscriberBuffer = 64
	eng := NewEngine(&cfg)
	defer eng.Close()

	clusters := []string{"prod-us-east", "prod-eu-west", "staging-apac"}
	namespaces := []string{"commerce", "payments", "platform", "ml-inference"}

	// Create 12 healthy scoped subscribers (one per cluster x namespace).
	type subCase struct {
		cluster string
		ns      string
		sub     *Subscription
		got     int
		mu      sync.Mutex
	}
	healthy := make([]*subCase, 0, len(clusters)*len(namespaces))
	for _, cl := range clusters {
		for _, ns := range namespaces {
			s := eng.Subscribe(&Filter{
				Clusters:   map[string]bool{cl: true},
				Namespaces: map[string]bool{ns: true},
				Signals:    map[string]bool{string(SignalLog): true},
			}, 0, false, 10)
			require.NotNil(t, s)
			require.NotEmpty(t, s.ID)
			healthy = append(healthy, &subCase{cluster: cl, ns: ns, sub: s})
		}
	}

	// Plus 1 deliberately stalled slow subscriber that NEVER drains its channel.
	slowSub := eng.Subscribe(&Filter{Signals: map[string]bool{string(SignalLog): true}}, 0, false, 10)
	require.NotNil(t, slowSub)
	defer slowSub.Close()

	// Drain all healthy subscribers concurrently while verifying strict isolation.
	var drainWG sync.WaitGroup
	drainDone := make(chan struct{})
	for _, sc := range healthy {
		drainWG.Add(1)
		go func(c *subCase) {
			defer drainWG.Done()
			for {
				select {
				case rec, ok := <-c.sub.Records:
					if !ok {
						return
					}
					require.Equal(t, c.cluster, rec.Entity.Cluster, "cross-cluster leak detected")
					require.Equal(t, c.ns, rec.Entity.Namespace, "cross-namespace leak detected")
					c.mu.Lock()
					c.got++
					c.mu.Unlock()
				case <-drainDone:
					return
				}
			}
		}(sc)
	}

	// Blast 20 records per (cluster, namespace) = 240 total records concurrently across 3 clusters.
	const perScope = 20
	var emitWG sync.WaitGroup
	for _, cl := range clusters {
		emitWG.Add(1)
		go func(cluster string) {
			defer emitWG.Done()
			for _, ns := range namespaces {
				for i := range perScope {
					eng.Ingest(&Record{
						Signal:       SignalLog,
						Severity:     SeverityInfo,
						Entity:       EntityKey{Cluster: cluster, Namespace: ns, Application: ns + "-svc"},
						Source:       "k8s/pod-logs",
						WireEncoding: WireTelemetry,
						Summary:      fmt.Sprintf("ok %s/%s #%d", cluster, ns, i),
					})
				}
			}
		}(cl)
	}
	emitWG.Wait()

	// Every healthy subscriber must receive all 20 records with zero drops.
	require.Eventually(t, func() bool {
		for _, sc := range healthy {
			sc.mu.Lock()
			n := sc.got
			sc.mu.Unlock()
			if n < perScope {
				return false
			}
		}
		return true
	}, 4*time.Second, 20*time.Millisecond)

	// Slow subscriber must have overflowed without affecting healthy subscribers.
	select {
	case <-slowSub.Overflow:
	case <-time.After(time.Second):
		t.Fatal("expected slow subscriber overflow signal")
	}
	slowStats := slowSub.Stats()
	require.True(t, slowStats.Overflowed)
	require.Greater(t, slowStats.Dropped, uint64(0))

	close(drainDone)
	for _, sc := range healthy {
		require.Equal(t, uint64(0), sc.sub.Stats().Dropped, "healthy subscriber must have zero drops")
		sc.sub.Close()
	}
	drainWG.Wait()

	// Live UpdateFilter switches scope seamlessly without reconnecting.
	liveSub := eng.Subscribe(&Filter{Clusters: map[string]bool{"prod-us-east": true}}, 0, false, 5)
	defer liveSub.Close()
	liveSub.UpdateFilter(&Filter{Clusters: map[string]bool{"prod-eu-west": true}, Namespaces: map[string]bool{"payments": true}})

	eng.Ingest(&Record{
		Signal: SignalLog, Severity: SeverityInfo,
		Entity: EntityKey{Cluster: "prod-us-east", Namespace: "payments", Application: "pay"}, Summary: "old cluster ignored",
	})
	eng.Ingest(&Record{
		Signal: SignalLog, Severity: SeverityInfo,
		Entity: EntityKey{Cluster: "prod-eu-west", Namespace: "payments", Application: "pay"}, Summary: "new cluster matched",
	})

	select {
	case rec := <-liveSub.Records:
		require.Equal(t, "prod-eu-west", rec.Entity.Cluster)
		require.Equal(t, "new cluster matched", rec.Summary)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for updated-filter record")
	}
}

func TestHorizon_SubscriptionDemandProtectsWatchedScopeUnderPressure(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	clock := newTestClock(now)
	eng := NewEngine(&Config{
		MaxBytes:           64 << 10,
		MaxRecords:         30,
		HotWindow:          5 * time.Minute,
		WarmWindow:         30 * time.Minute,
		HighWatermarkRatio: 0.75,
		Governor:           GovernorConfig{Disabled: true}, // exercise Horizon eviction Pass 1 directly
		Now:                clock.Now,
	})
	defer eng.Close()

	// Operator actively subscribes to prod-eu-west/payments.
	sub := eng.Subscribe(&Filter{
		Clusters:   map[string]bool{"prod-eu-west": true},
		Namespaces: map[string]bool{"payments": true},
	}, 0, false, 5)
	defer sub.Close()

	// Ingest 6 records for the actively watched scope first.
	for i := range 6 {
		now = clock.Advance(time.Second)
		eng.Ingest(&Record{
			Timestamp: now, Signal: SignalLog, Severity: SeverityInfo,
			Entity:  EntityKey{Cluster: "prod-eu-west", Namespace: "payments", Application: "payments-api"},
			Summary: fmt.Sprintf("watched payment event %d", i),
		})
	}

	// Flood 50 cold unwatched staging-apac/batch records to force eviction.
	for i := range 50 {
		now = clock.Advance(time.Second)
		eng.Ingest(&Record{
			Timestamp: now, Signal: SignalLog, Severity: SeverityInfo,
			Entity:      EntityKey{Cluster: "staging-apac", Namespace: "batch", Application: "batch-job"},
			Summary:     fmt.Sprintf("cold batch event %d", i),
			Fingerprint: fmt.Sprintf("cold-%d", i),
		})
	}

	stats := eng.Stats()
	require.LessOrEqual(t, stats.BufferedRecords, 30)
	require.Greater(t, stats.EvictedCount, uint64(0))

	// All 6 records in the actively subscribed scope must survive eviction!
	watchedSnap := eng.Snapshot(&Filter{
		Clusters:   map[string]bool{"prod-eu-west": true},
		Namespaces: map[string]bool{"payments": true},
	}, 20)
	require.Len(t, watchedSnap.Records, 6, "actively subscribed scope must be protected over cold unwatched records")
}

func TestMultiCluster_DynamicAttachDetachAndCursorReplay(t *testing.T) {
	t.Parallel()
	eng := NewEngine(nil)
	defer eng.Close()

	streamer := NewK8sStreamer(eng)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	us := newMockK8sCluster("prod-us-east")
	dr := newMockK8sCluster("dr-ap-south")

	require.NoError(t, streamer.AttachCluster(ctx, us.source()))
	require.Equal(t, []string{"prod-us-east"}, streamer.AttachedClusters())
	require.Equal(t, 4, eng.Stats().ProtobufWatchers)

	// Dynamically attach a second cluster mid-flight.
	require.NoError(t, streamer.AttachCluster(ctx, dr.source()))
	require.Equal(t, []string{"dr-ap-south", "prod-us-east"}, streamer.AttachedClusters())
	require.Equal(t, 8, eng.Stats().ProtobufWatchers)
	time.Sleep(60 * time.Millisecond)

	dr.emitEvent(t, "disaster", "dr-warn-1", corev1.EventTypeWarning, "Unhealthy", "Pod", "failover-0", "Readiness probe failed")
	require.Eventually(t, func() bool {
		snap := eng.Snapshot(&Filter{Clusters: map[string]bool{"dr-ap-south": true}}, 10)
		return len(snap.Records) >= 1
	}, 3*time.Second, 25*time.Millisecond)

	// Capture cursor before more events arrive across both clusters, then replay scoped to dr-ap-south.
	cursor := eng.Stats().LatestSequence
	eng.Ingest(&Record{
		Signal: SignalLog, Severity: SeverityWarning,
		Entity: EntityKey{Cluster: "prod-us-east", Namespace: "commerce", Application: "shop"}, Summary: "us missed",
	})
	eng.Ingest(&Record{
		Signal: SignalLog, Severity: SeverityWarning,
		Entity: EntityKey{Cluster: "dr-ap-south", Namespace: "disaster", Application: "failover"}, Summary: "dr missed",
	})

	sub := eng.Subscribe(&Filter{Clusters: map[string]bool{"dr-ap-south": true}}, cursor, false, 50)
	require.NotNil(t, sub)
	defer sub.Close()
	require.False(t, sub.ResyncRequired)
	require.Len(t, sub.Replayed, 1)
	require.Equal(t, "dr-ap-south", sub.Replayed[0].Entity.Cluster)
	require.Equal(t, "dr missed", sub.Replayed[0].Summary)

	// Detach dr-ap-south cleanly and verify watcher counts drop immediately.
	streamer.DetachCluster("dr-ap-south")
	require.Equal(t, []string{"prod-us-east"}, streamer.AttachedClusters())
	require.Equal(t, 4, eng.Stats().ProtobufWatchers)
}
