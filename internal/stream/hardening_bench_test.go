package stream

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/benebsworth/paprika/internal/testutil"
)

func TestShardedLRU_BoundsTTLEvictionAndConcurrency(t *testing.T) {
	t.Parallel()
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	var evictedCount atomic.Int64
	lru := NewShardedLRU[string, string](LRUOptions[string, string]{
		Shards:     1, // single shard for deterministic LRU eviction order check
		MaxEntries: 3,
		MaxBytes:   4096,
		TTL:        30 * time.Second,
		Now:        getNow,
		OnEvict:    func(_, _ string) { evictedCount.Add(1) },
	})

	lru.Put("a", "alpha", 32)
	lru.Put("b", "beta", 32)
	lru.Put("c", "gamma", 32)

	// Touch "a" so "b" becomes LRU.
	got, ok := lru.Get("a")
	require.True(t, ok)
	require.Equal(t, "alpha", got)

	// Adding "d" must evict "b", keeping "a", "c", "d".
	lru.Put("d", "delta", 32)
	_, ok = lru.Get("b")
	require.False(t, ok, "LRU key 'b' must have been evicted")
	_, ok = lru.Get("a")
	require.True(t, ok, "MRU key 'a' must remain cached")
	require.Equal(t, int64(1), evictedCount.Load())

	// Advance past TTL -> entries lazily expire.
	clockMu.Lock()
	now = now.Add(45 * time.Second)
	clockMu.Unlock()
	_, ok = lru.Get("a")
	require.False(t, ok, "expired entry must miss")
	require.GreaterOrEqual(t, lru.Stats().Expirations, uint64(1))

	// Byte-bounded eviction check.
	byteLRU := NewShardedLRU[string, string](LRUOptions[string, string]{
		Shards:     1,
		MaxEntries: 100,
		MaxBytes:   1024,
	})
	for i := range 20 {
		byteLRU.Put(fmt.Sprintf("k-%d", i), "payload", 256)
	}
	bStats := byteLRU.Stats()
	require.LessOrEqual(t, bStats.Bytes, int64(1024))
	require.Greater(t, bStats.Evictions, uint64(0))

	// 16-goroutine concurrent sharded stress test under -race.
	sharded := NewShardedLRU[string, int](LRUOptions[string, int]{
		Shards:     16,
		MaxEntries: 256,
		MaxBytes:   256 << 10,
	})
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 200 {
				key := fmt.Sprintf("key-%d-%d", id%4, i%40)
				sharded.Put(key, i, 64)
				_, _ = sharded.Get(key)
			}
		}(g)
	}
	wg.Wait()
	st := sharded.Stats()
	require.Greater(t, st.HitRatio, 0.5)
	require.LessOrEqual(t, st.Entries, int64(256))
	sharded.Purge()
	require.Equal(t, int64(0), sharded.Stats().Entries)
	require.Equal(t, int64(0), sharded.Stats().Bytes)
}

func TestInformerObjectTrimmingAndCRDCacheSingleflight(t *testing.T) {
	t.Parallel()

	// 1. Verify aggressive Pod, Deployment, and Node object trimming saves memory
	// while retaining essential status, node placement, and container names.
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:          "checkout-api-0",
			Namespace:     "commerce",
			ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "kubectl"}},
			Annotations:   map[string]string{lastAppliedConfigAnnotation: `{"huge":true}`, "keep": "yes"},
		},
		Spec: corev1.PodSpec{
			NodeName: "node-a",
			Volumes:  []corev1.Volume{{Name: "secret-vol"}},
			Containers: []corev1.Container{{
				Name:  "checkout",
				Image: "ghcr.io/paprika/checkout:v2",
				Env:   []corev1.EnvVar{{Name: "BIG_CONFIG", Value: "123456"}},
			}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	out, err := stripBloatedMetadata(pod)
	require.NoError(t, err)
	trimmedPod, ok := out.(*corev1.Pod)
	require.True(t, ok)
	require.Nil(t, trimmedPod.ManagedFields)
	require.NotContains(t, trimmedPod.Annotations, lastAppliedConfigAnnotation)
	require.Equal(t, "yes", trimmedPod.Annotations["keep"])
	require.Equal(t, "node-a", trimmedPod.Spec.NodeName)
	require.Empty(t, trimmedPod.Spec.Volumes)
	require.Len(t, trimmedPod.Spec.Containers, 1)
	require.Equal(t, "checkout", trimmedPod.Spec.Containers[0].Name)
	require.Empty(t, trimmedPod.Spec.Containers[0].Env)

	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "prod"},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "web"}}},
			},
		},
	}
	_, err = stripBloatedMetadata(dep)
	require.NoError(t, err)
	require.Empty(t, dep.Spec.Template.Spec.Containers)

	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "worker-1"},
		Status: corev1.NodeStatus{
			Images: []corev1.ContainerImage{{Names: []string{"img-1", "img-2"}}},
		},
	}
	_, err = stripBloatedMetadata(node)
	require.NoError(t, err)
	require.Empty(t, node.Status.Images)

	// 2. Verify CRD Tier-2 promotion cache + singleflight deduplication.
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()
	streamer := NewK8sStreamer(eng)

	appGVR := schema.GroupVersionResource{Group: "pipelines.paprika.io", Version: "v1", Resource: "applications"}
	dynScheme := runtime.NewScheme()
	dynClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(dynScheme, map[schema.GroupVersionResource]string{
		appGVR: "ApplicationList",
	}, &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "pipelines.paprika.io/v1",
			"kind":       "Application",
			"metadata": map[string]any{
				"name":            "checkout-api",
				"namespace":       "commerce",
				"resourceVersion": "777",
			},
			"status": map[string]any{"phase": "Degraded", "health": "Degraded"},
		},
	})

	var getCalls atomic.Int32
	dynClient.PrependReactor("get", "applications", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		getCalls.Add(1)
		time.Sleep(30 * time.Millisecond) // widen window so concurrent callers hit singleflight
		return false, nil, nil
	})

	runner := &clusterRunner{
		source: ClusterSource{Name: "prod-eu", Dynamic: dynClient},
	}
	entity := EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Application", Name: "checkout-api"}

	// Launch 12 simultaneous Tier-2 promotions for the exact same (entity, rv=777).
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec, promoted := streamer.promoteCRDFullRead(context.Background(), runner, appGVR, &entity, "777")
			require.True(t, promoted)
			require.Equal(t, WireCRDFullJSON, rec.WireEncoding)
		}()
	}
	wg.Wait()
	require.Equal(t, int32(1), getCalls.Load(), "singleflight must coalesce 12 concurrent Tier-2 CRD gets into 1 API call")

	// Subsequent call at same RV must be served straight from ShardedLRU CRDCache.
	rec, ok := streamer.promoteCRDFullRead(context.Background(), runner, appGVR, &entity, "777")
	require.True(t, ok)
	require.Equal(t, WireCRDFullJSON, rec.WireEncoding)
	require.Equal(t, int32(1), getCalls.Load(), "CRDCache hit must not call K8s API")
	require.GreaterOrEqual(t, streamer.CRDCache().Stats().Hits, uint64(1))

	// Advancing RV must fetch fresh state and overwrite the single object slot in
	// CRDCache instead of leaking historical snapshots per RV.
	rec2, ok := streamer.promoteCRDFullRead(context.Background(), runner, appGVR, &entity, "778")
	require.True(t, ok)
	require.Equal(t, WireCRDFullJSON, rec2.WireEncoding)
	require.Equal(t, int32(2), getCalls.Load(), "new RV must fetch fresh object")
	require.Equal(t, int64(1), streamer.CRDCache().Stats().Entries, "CRDCache must retain only latest snapshot per object")
}

func TestHorizon_IterAndUniqueStringInterning(t *testing.T) {
	t.Parallel()
	h := NewHorizon(nil)
	for i := range 10 {
		h.Append(&Record{
			Signal: SignalLog, Severity: SeverityInfo,
			Entity:  EntityKey{Cluster: "prod-us", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: fmt.Sprintf("pod-%d", i)},
			Source:  "k8s/pod-logs",
			Summary: fmt.Sprintf("line %d", i),
			Labels:  map[string]string{"env": "prod"},
		})
	}

	// Range-over-func iterator with early break.
	var seen []uint64
	for rec := range h.Iter(CompileFilter(&Filter{Search: "cluster:prod-us ns:commerce"})) {
		seen = append(seen, rec.Sequence)
		if len(seen) == 4 {
			break
		}
	}
	require.Equal(t, []uint64{1, 2, 3, 4}, seen)
}

func TestInstrumentation_OTelMetricsAndTracingExport(t *testing.T) {
	// Not parallel because it swaps global OTel tracer provider temporarily to verify span capture.
	spanRecorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spanRecorder))
	prevTP := otel.GetTracerProvider()
	prevTracer := streamTracer
	otel.SetTracerProvider(tp)
	streamTracer = tp.Tracer(streamTracerName)
	defer func() {
		streamTracer = prevTracer
		otel.SetTracerProvider(prevTP)
		_ = tp.Shutdown(context.Background())
	}()

	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()

	spillDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(spillDir, "checkpoint.bin"), make([]byte, 4096), 0o600))

	eng := NewEngine(&Config{
		Meter:        mp.Meter("paprika"),
		DiskSpillDir: spillDir,
	})
	defer eng.Close()

	// Exercise ingest, anomaly surfacing (span + counter), K8s ingress filtering, and query cache hits.
	eng.Ingest(&Record{
		Signal: SignalK8sEvent, Severity: SeverityCritical,
		Entity:       EntityKey{Cluster: "prod-us", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-0"},
		Source:       "k8s/events",
		WireEncoding: WireK8sProtobuf,
		Summary:      "[OOMKilled] container checkout killed (exit code 137)",
		Labels:       map[string]string{"reason": "OOMKilled"},
	})
	_ = eng.ShouldAdmitK8sEvent(&EntityKey{Cluster: "prod-us", Namespace: "batch", Kind: "Pod", Name: "job-0"}, "Scheduled", SeverityInfo)
	// Trigger at least one governor duplicate-coalesced shed so paprika.stream.records.shed exports.
	for range 10 {
		eng.Ingest(&Record{
			Signal: SignalLog, Severity: SeverityInfo,
			Entity:      EntityKey{Cluster: "prod-us", Namespace: "batch", Application: "cron-worker"},
			Summary:     "repetitive heartbeat log",
			Fingerprint: "cron-heartbeat",
		})
	}

	// Two identical DSL snapshots exercise ShardedLRU query cache miss -> hit.
	_ = eng.Snapshot(&Filter{Search: "cluster:prod-us"}, 20)
	_ = eng.Snapshot(&Filter{Search: "cluster:prod-us"}, 20)

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))

	metricNames := make(map[string]bool)
	var diskGaugeVal int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			metricNames[m.Name] = true
			if m.Name == "paprika.stream.disk.usage" {
				if g, ok := m.Data.(metricdata.Gauge[int64]); ok && len(g.DataPoints) > 0 {
					diskGaugeVal = g.DataPoints[0].Value
				}
			}
		}
	}

	expectedMetrics := []string{
		"paprika.stream.records.ingested",
		"paprika.stream.records.shed",
		"paprika.stream.ingest.duration",
		"paprika.stream.query.duration",
		"paprika.stream.anomalies.surfaced",
		"paprika.stream.k8s.ingress.filtered",
		"paprika.stream.horizon.memory",
		"paprika.stream.horizon.records",
		"paprika.stream.horizon.pressure",
		"paprika.stream.cpu.usage",
		"paprika.stream.disk.usage",
		"paprika.stream.cache.hit",
		"paprika.stream.subscriptions.active",
		"paprika.stream.watchers.active",
	}
	for _, name := range expectedMetrics {
		require.True(t, metricNames[name], "expected OTel metric %s to be exported", name)
	}
	require.GreaterOrEqual(t, diskGaugeVal, int64(4096), "disk usage gauge must report spill directory footprint")

	// Verify DebugSnapshot and ResourceProfile fields.
	dbg := eng.DebugSnapshot()
	require.Greater(t, dbg.Resources.HeapInuseBytes, int64(0))
	require.Greater(t, dbg.Resources.Goroutines, int64(0))
	require.GreaterOrEqual(t, dbg.Resources.DiskBytes, int64(4096))
	require.GreaterOrEqual(t, dbg.QueryCache.Hits, uint64(1))

	// Verify OTel tracing span recorded for anomaly surfacing.
	spans := spanRecorder.Ended()
	var sawAnomalySpan bool
	for _, sp := range spans {
		if sp.Name() == "stream.detector.surface_anomaly" {
			sawAnomalySpan = true
		}
	}
	require.True(t, sawAnomalySpan, "expected stream.detector.surface_anomaly tracing span")
}

func BenchmarkShardedLRU_ParallelGetPut(b *testing.B) {
	lru := NewShardedLRU[string, int](LRUOptions[string, int]{
		Shards:     16,
		MaxEntries: 4096,
		MaxBytes:   4 << 20,
	})
	keys := make([]string, 256)
	for i := range keys {
		keys[i] = fmt.Sprintf("prod-eu/commerce/checkout-api-%d", i)
		lru.Put(keys[i], i, 64)
	}
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			k := keys[i&255]
			if i%5 == 0 {
				lru.Put(k, i, 64)
			} else {
				_, _ = lru.Get(k)
			}
			i++
		}
	})
}

func BenchmarkHorizon_Append(b *testing.B) {
	h := NewHorizon(&Config{MaxBytes: 32 << 20, MaxRecords: 8192})
	rec := Record{
		Signal:       SignalLog,
		Severity:     SeverityInfo,
		Entity:       EntityKey{Cluster: "prod-us-east", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-0"},
		Source:       "k8s/pod-logs",
		WireEncoding: WireTelemetry,
		Summary:      "GET /v1/checkout 200 OK (14ms)",
		Labels:       map[string]string{"env": "prod", "tier": "api"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		h.Append(&rec)
	}
}

func BenchmarkHorizon_CompiledQuerySnapshot(b *testing.B) {
	h := NewHorizon(&Config{MaxBytes: 32 << 20, MaxRecords: 4096})
	for i := range 2000 {
		h.Append(&Record{
			Signal:   SignalK8sEvent,
			Severity: SeverityWarning,
			Entity: EntityKey{
				Cluster:     fmt.Sprintf("cluster-%d", i%3),
				Namespace:   fmt.Sprintf("ns-%d", i%5),
				Application: fmt.Sprintf("app-%d", i%8),
				Kind:        "Pod",
				Name:        fmt.Sprintf("pod-%d", i),
			},
			Summary: "Readiness probe failed",
			Labels:  map[string]string{"reason": "Unhealthy"},
		})
	}
	q := CompileFilter(&Filter{Search: "cluster:cluster-1 ns:ns-2 kind:Pod reason:Unhealthy"})
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _, _ = h.Query(q, 50)
	}
}

func BenchmarkEngine_IngestFanOut16Subscribers(b *testing.B) {
	eng := NewEngine(&Config{
		DisableMetrics:   true,
		SubscriberBuffer: 1024,
		Governor:         GovernorConfig{Disabled: true}, // measure raw fan-out throughput without governor shedding
	})
	defer eng.Close()

	subs := make([]*Subscription, 16)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := range subs {
		subs[i] = eng.Subscribe(&Filter{
			Search: fmt.Sprintf("cluster:cluster-%d", i%4),
		}, 0, false, 10)
		wg.Add(1)
		go func(s *Subscription) {
			defer wg.Done()
			for {
				select {
				case _, ok := <-s.Records:
					if !ok {
						return
					}
				case <-stop:
					return
				}
			}
		}(subs[i])
	}
	defer func() {
		close(stop)
		for _, s := range subs {
			s.Close()
		}
		wg.Wait()
	}()

	rec := Record{
		Signal:       SignalLog,
		Severity:     SeverityInfo,
		Entity:       EntityKey{Cluster: "cluster-1", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-0"},
		Source:       "k8s/pod-logs",
		WireEncoding: WireTelemetry,
		Summary:      "request completed",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		eng.Ingest(&rec)
	}
}

func BenchmarkShouldAdmitK8sEvent_LockFree(b *testing.B) {
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()
	sub := eng.Subscribe(&Filter{Search: "cluster:prod-eu ns:payments"}, 0, false, 5)
	defer sub.Close()

	coldEntity := EntityKey{Cluster: "prod-us", Namespace: "kube-system", Kind: "Pod", Name: "agent-0"}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_ = eng.ShouldAdmitK8sEvent(&coldEntity, "Scheduled", SeverityInfo)
		}
	})
}

func TestInformerTrimming_MeasuredFootprintReduction(t *testing.T) {
	t.Parallel()

	bigJSON := `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"checkout-api-6d8f9c-x9p2","annotations":{"blob":"` + strings.Repeat("x", 2048) + `"}}}`
	envs := make([]corev1.EnvVar, 20)
	for i := range envs {
		envs[i] = corev1.EnvVar{Name: fmt.Sprintf("APP_CONFIG_KEY_%d", i), Value: strings.Repeat("v", 128)}
	}
	vols := make([]corev1.Volume, 8)
	for i := range vols {
		vols[i] = corev1.Volume{Name: fmt.Sprintf("vol-%d", i)}
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout-api-6d8f9c-x9p2",
			Namespace: "commerce",
			Labels:    map[string]string{"app": "checkout-api", "tier": "backend"},
			ManagedFields: []metav1.ManagedFieldsEntry{
				{Manager: "kube-controller-manager", Operation: metav1.ManagedFieldsOperationUpdate, FieldsV1: &metav1.FieldsV1{Raw: []byte(`{"f:spec":{"f:containers":{}},"f:status":{"f:conditions":{}}}`)}},
				{Manager: "kubelet", Operation: metav1.ManagedFieldsOperationUpdate, FieldsV1: &metav1.FieldsV1{Raw: []byte(`{"f:status":{"f:containerStatuses":{},"f:podIP":{}}}`)}},
			},
			Annotations: map[string]string{lastAppliedConfigAnnotation: bigJSON, "paprika.io/app": "checkout-api"},
		},
		Spec: corev1.PodSpec{
			NodeName: "worker-eu-1a",
			Volumes:  vols,
			Containers: []corev1.Container{
				{Name: "checkout-api", Image: "ghcr.io/paprika/checkout:v2.4.1", Env: envs},
				{Name: "envoy-proxy", Image: "docker.io/envoyproxy/envoy:v1.31", Env: envs[:6]},
			},
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.244.2.41"},
	}

	rawPod, err := json.Marshal(pod)
	require.NoError(t, err)
	_, err = stripBloatedMetadata(pod)
	require.NoError(t, err)
	trimmedPod, err := json.Marshal(pod)
	require.NoError(t, err)

	images := make([]corev1.ContainerImage, 80)
	for i := range images {
		images[i] = corev1.ContainerImage{
			Names:     []string{fmt.Sprintf("ghcr.io/paprikacd/service-%d@sha256:%064x", i, i), fmt.Sprintf("ghcr.io/paprikacd/service-%d:v1.%d.0", i, i)},
			SizeBytes: 180 << 20,
		}
	}
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "worker-eu-1a",
			Annotations: map[string]string{lastAppliedConfigAnnotation: bigJSON},
			ManagedFields: []metav1.ManagedFieldsEntry{
				{Manager: "kubelet", FieldsV1: &metav1.FieldsV1{Raw: []byte(`{"f:status":{"f:images":"` + strings.Repeat("a", 1024) + `"}}`)}},
			},
		},
		Status: corev1.NodeStatus{
			Images: images,
			Conditions: []corev1.NodeCondition{
				{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
			},
		},
	}
	rawNode, err := json.Marshal(node)
	require.NoError(t, err)
	_, err = stripBloatedMetadata(node)
	require.NoError(t, err)
	trimmedNode, err := json.Marshal(node)
	require.NoError(t, err)

	podSavedPct := (1.0 - float64(len(trimmedPod))/float64(len(rawPod))) * 100
	nodeSavedPct := (1.0 - float64(len(trimmedNode))/float64(len(rawNode))) * 100
	t.Logf("Informer trimming savings: Pod %d B -> %d B (%.1f%% smaller), Node %d B -> %d B (%.1f%% smaller)",
		len(rawPod), len(trimmedPod), podSavedPct, len(rawNode), len(trimmedNode), nodeSavedPct)

	require.Greater(t, podSavedPct, 75.0, "Pod informer trimming must cut serialized footprint by >75%%")
	require.Greater(t, nodeSavedPct, 90.0, "Node informer trimming must cut serialized footprint by >90%%")
}

func BenchmarkShardedLRU_ParallelGetPut32(b *testing.B) {
	lru := NewShardedLRU[string, int](LRUOptions[string, int]{
		Shards:     32,
		MaxEntries: 4096,
		MaxBytes:   4 << 20,
	})
	keys := make([]string, 256)
	for i := range keys {
		keys[i] = fmt.Sprintf("prod-eu/commerce/checkout-api-%d", i)
		lru.Put(keys[i], i, 64)
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			k := keys[i&255]
			if i%5 == 0 {
				lru.Put(k, i, 64)
			} else {
				_, _ = lru.Get(k)
			}
			i++
		}
	})
}

func BenchmarkQueryCache_ColdVsHotDSL(b *testing.B) {
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()
	dsl := &Filter{Search: "cluster:prod-eu ns:commerce severity>=warning kind:Pod reason:OOMKilled,Unhealthy -ns:kube-system"}

	b.Run("ColdCompile", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			_ = CompileFilter(dsl)
		}
	})
	// Prime LRU cache once.
	_ = eng.CompileFilter(dsl)
	b.Run("HotCached", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			_ = eng.CompileFilter(dsl)
		}
	})
}

func BenchmarkHorizon_IterEarlyBreak(b *testing.B) {
	h := NewHorizon(&Config{MaxBytes: 32 << 20, MaxRecords: 4096})
	for i := range 2000 {
		h.Append(&Record{
			Signal:   SignalK8sEvent,
			Severity: SeverityWarning,
			Entity: EntityKey{
				Cluster:     fmt.Sprintf("cluster-%d", i%3),
				Namespace:   fmt.Sprintf("ns-%d", i%5),
				Application: fmt.Sprintf("app-%d", i%8),
				Kind:        "Pod",
				Name:        fmt.Sprintf("pod-%d", i),
			},
			Summary: "Readiness probe failed",
			Labels:  map[string]string{"reason": "Unhealthy"},
		})
	}
	q := CompileFilter(&Filter{Search: "cluster:cluster-1 ns:ns-2 kind:Pod reason:Unhealthy"})
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		seen := 0
		for range h.Iter(q) {
			seen++
			if seen == 10 {
				break
			}
		}
	}
}

func BenchmarkHorizon_AppendWithAgedErrorAtHead(b *testing.B) {
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	now := base.Add(2 * time.Hour)
	h := NewHorizon(&Config{
		MaxBytes:   32 << 20,
		MaxRecords: 4096,
		WarmWindow: 15 * time.Minute,
		Now:        func() time.Time { return now },
	})
	// Seed an aged protected Error record at index 0 followed by 2,000 recent records,
	// reproducing the steady-state production condition where h.records[0] stays older
	// than WarmWindow across subsequent ingests.
	h.Append(&Record{
		Timestamp: base,
		Signal:    SignalK8sEvent,
		Severity:  SeverityError,
		Entity:    EntityKey{Cluster: "in-cluster", Namespace: "prod", Application: "api", Kind: "Pod", Name: "api-0"},
		Summary:   "OOMKilled",
	})
	for i := range 2000 {
		h.Append(&Record{
			Timestamp: now.Add(-time.Minute),
			Signal:    SignalK8sEvent,
			Severity:  SeverityInfo,
			Entity:    EntityKey{Cluster: "in-cluster", Namespace: "prod", Application: "api", Kind: "Pod", Name: fmt.Sprintf("pod-%d", i%32)},
			Summary:   "Scheduled",
		})
	}
	rec := Record{
		Timestamp: now,
		Signal:    SignalLog,
		Severity:  SeverityInfo,
		Entity:    EntityKey{Cluster: "in-cluster", Namespace: "prod", Application: "api", Kind: "Pod", Name: "api-1"},
		Summary:   "request served 200",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		h.Append(&rec)
	}
}

func BenchmarkShardedLRU_PurgeExpired_Empty(b *testing.B) {
	lru := NewShardedLRU[string, string](LRUOptions[string, string]{
		Shards:     32,
		MaxEntries: 4096,
		MaxBytes:   16 << 20,
		TTL:        time.Minute,
	})
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = lru.PurgeExpired()
	}
}

func BenchmarkExtractTextSignals_PlainLogLine(b *testing.B) {
	summary := "controller reconciled application status without drift for workload checkout-worker"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rec := Record{Summary: summary}
		extractTextSignalsIntoRecord(&rec, summary, "")
	}
}

func BenchmarkExtractTextSignals_TimestampedLogLine(b *testing.B) {
	summary := "2026/12/23 16:52:30 info reconciled cluster/namespace status ok in worker loop"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rec := Record{Summary: summary}
		extractTextSignalsIntoRecord(&rec, summary, "")
	}
}

func BenchmarkNormalizeLogSignature(b *testing.B) {
	line := "ERROR 2026-12-23 request 550e8400-e29b-41d4-a716-446655440000 from 10.244.108.212:443 failed with code 503 after 1420ms trace 0123456789abcdef0123456789abcdef"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = normalizeLogSignature(line)
	}
}

func BenchmarkParseLogLine_JSON(b *testing.B) {
	raw := `2026-12-23T10:34:14.123456Z {"level":"info","msg":"reconciled application","method":"GET","path":"/api/v1/apps","status":200,"latency_ms":14.2,"component":"controller"}`
	entity := EntityKey{Cluster: "in-cluster", Namespace: "paprika-e2e", Application: "paprika", Kind: "Pod", Name: "paprika-api-0", Pod: "paprika-api-0", Container: "api-server"}
	now := time.Unix(1700000000, 0).UTC()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = parseLogLine(raw, &entity, now)
	}
}

func BenchmarkParseLogLine_Plain(b *testing.B) {
	raw := "2026-12-23T10:34:14.123456Z controller reconciled application status without drift for workload checkout-worker"
	entity := EntityKey{Cluster: "in-cluster", Namespace: "paprika-e2e", Application: "paprika", Kind: "Pod", Name: "paprika-mgr-0", Pod: "paprika-mgr-0", Container: "manager"}
	now := time.Unix(1700000000, 0).UTC()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = parseLogLine(raw, &entity, now)
	}
}

func BenchmarkStreamPipeline_ParseAndIngestJSONLog(b *testing.B) {
	eng := NewEngine(&Config{
		DisableMetrics: true,
		Governor:       GovernorConfig{Disabled: true},
	})
	defer eng.Close()
	raw := `2026-12-23T10:34:14.123456Z {"level":"info","msg":"reconciled application","method":"GET","path":"/api/v1/apps","status":200,"latency_ms":14.2,"component":"controller"}`
	entity := EntityKey{Cluster: "in-cluster", Namespace: "paprika-e2e", Application: "paprika", Kind: "Pod", Name: "paprika-api-0", Pod: "paprika-api-0", Container: "api-server"}
	now := time.Unix(1700000000, 0).UTC()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rec := parseLogLine(raw, &entity, now)
		eng.ingestOwned(&rec)
	}
}

// TestStreamPipeline_JSONLogIngest_AllocRegression locks in the low-allocation
// JSON log parsing and ingestOwned pipeline.
func TestStreamPipeline_JSONLogIngest_AllocRegression(t *testing.T) {
	testutil.SkipIfRace(t, "allocation counts are not stable under -race instrumentation")

	eng := NewEngine(&Config{
		DisableMetrics: true,
		Governor:       GovernorConfig{Disabled: true},
	})
	defer eng.Close()

	raw := `2026-12-23T10:34:14.123456Z {"level":"info","msg":"reconciled application","method":"GET","path":"/api/v1/apps","status":200,"latency_ms":14.2,"component":"controller"}`
	entity := EntityKey{Cluster: "in-cluster", Namespace: "paprika-e2e", Application: "paprika", Kind: "Pod", Name: "paprika-api-0", Pod: "paprika-api-0", Container: "api-server"}
	now := time.Unix(1700000000, 0).UTC()

	// Warm up interners and ring buffer state.
	for range 8 {
		rec := parseLogLine(raw, &entity, now)
		eng.ingestOwned(&rec)
	}

	testutil.AssertMaxAllocs(t, 50, 20, "JSON log parse+ingestOwned", func() {
		rec := parseLogLine(raw, &entity, now)
		eng.ingestOwned(&rec)
	})
}

// TestK8sStreamer_CRDCacheIdentityKeying_NoStaleSlotGrowth proves that repeated
// resourceVersion updates on the same CRD overwrite its single cache slot
// rather than leaking historical snapshots across the ShardedLRU.
func TestK8sStreamer_CRDCacheIdentityKeying_NoStaleSlotGrowth(t *testing.T) {
	t.Parallel()
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()
	streamer := NewK8sStreamer(eng)

	appGVR := schema.GroupVersionResource{Group: "paprika.io", Version: "v1alpha1", Resource: "applications"}
	scheme := runtime.NewScheme()
	obj := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "paprika.io/v1alpha1",
			"kind":       "Application",
			"metadata": map[string]any{
				"name":            "checkout-api",
				"namespace":       "commerce",
				"resourceVersion": "1",
			},
			"status": map[string]any{"phase": "Healthy"},
		},
	}
	dynClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
		appGVR: "ApplicationList",
	}, obj)
	runner := &clusterRunner{source: ClusterSource{Name: "prod-eu", Dynamic: dynClient}}
	entity := EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Application", Name: "checkout-api"}

	for rv := 1; rv <= 50; rv++ {
		rec, ok := streamer.promoteCRDFullRead(context.Background(), runner, appGVR, &entity, strconv.Itoa(rv))
		require.True(t, ok)
		require.Equal(t, WireCRDFullJSON, rec.WireEncoding)
	}
	require.Equal(t, int64(1), streamer.CRDCache().Stats().Entries, "50 RV updates on one CRD must occupy exactly 1 cache slot")
}

// TestSchemaCatalog_CachedSnapshot_AllocRegression verifies that SchemaCatalog
// reuses static schema slices and caches Horizon runtime snapshots by revision,
// while invalidating immediately when new records arrive.
func TestSchemaCatalog_CachedSnapshot_AllocRegression(t *testing.T) {
	testutil.SkipIfRace(t, "allocation counts are not stable under -race instrumentation")

	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()

	now := time.Now().UTC()
	eng.Ingest(&Record{
		Timestamp: now,
		Signal:    SignalK8sResource,
		Severity:  SeverityError,
		Entity:    EntityKey{Cluster: "prod-eu", Namespace: "edge", Application: "edge-gw", Kind: "Certificate", Name: "api-tls", APIVersion: "cert-manager.io/v1"},
		Summary:   "Certificate edge/api-tls not ready",
		Object: map[string]any{
			"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "False"}}},
		},
	})

	cat := eng.SchemaCatalog()
	ctx := t.Context()
	opts := SchemaFilterOptions{OmitFields: true}
	warm := cat.SnapshotFiltered(ctx, false, opts)
	require.NotEmpty(t, warm.Types)

	testutil.AssertMaxAllocs(t, 50, 40, "SchemaCatalog.SnapshotFiltered(OmitFields)", func() {
		snap := cat.SnapshotFiltered(ctx, false, opts)
		if len(snap.Types) == 0 {
			t.Fatal("empty schema snapshot")
		}
	})

	// Ingesting a new Kind must advance Horizon.Revision() and invalidate the cache.
	eng.Ingest(&Record{
		Timestamp: now.Add(time.Second),
		Signal:    SignalK8sResource,
		Severity:  SeverityWarning,
		Entity:    EntityKey{Cluster: "prod-eu", Namespace: "monitoring", Application: "prom", Kind: "Alertmanager", Name: "main", APIVersion: "monitoring.coreos.com/v1"},
		Summary:   "Alertmanager degraded",
		Object: map[string]any{
			"status": map[string]any{"replicas": 1},
		},
	})
	updated := cat.SnapshotFiltered(ctx, false, SchemaFilterOptions{Kind: "Alertmanager"})
	require.Len(t, updated.Types, 1, "expected newly ingested Kind to invalidate cached runtime snapshot")
	require.Equal(t, "Alertmanager", updated.Types[0].Kind)
}
