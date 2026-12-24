package stream

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	metafake "k8s.io/client-go/metadata/fake"
)

// TestLeakProof_LongHorizonChurnAndHeapPlateau exercises 10 waves of high-
// cardinality multi-cluster churn (unique pods, metrics, traces, log bursts,
// rollouts, anomalies, subscriptions, slow anomaly sinks, and persistent disk
// LRU capsule captures) and asserts:
//   - Live Go heap plateaus with zero unbounded growth across waves.
//   - Zero orphaned FlightRecorder captures, trace buckets, or capturePins.
//   - Zero disk orphan .cap.gz or .tmp files; disk usage stays strictly capped.
//   - Exact Detector map & activeTotal invariants (no focusKey enrichment drift).
//   - 100% idle TTL reclamation via PurgeExpiredCaches() + SweepExpired().
func TestLeakProof_LongHorizonChurnAndHeapPlateau(t *testing.T) {
	var clockNano atomic.Int64
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	clockNano.Store(base.UnixNano())
	nowFn := func() time.Time { return time.Unix(0, clockNano.Load()).UTC() }

	captureDir := t.TempDir()
	cfg := DefaultConfig()
	cfg.Now = nowFn
	cfg.DisableMetrics = true
	cfg.MaxBytes = 2 << 20
	cfg.MaxRecords = 1024
	cfg.MaxTrackedEntities = 128
	cfg.MaxAnomalies = 64
	cfg.FlightRecorder = FlightRecorderConfig{
		Dir:                  captureDir,
		MaxDiskBytes:         128 << 10, // 128 KiB strict persistent LRU disk ceiling
		MaxCapsules:          16,
		MaxAge:               30 * time.Minute,
		PreTriggerWindow:     30 * time.Second,
		PostTriggerWindow:    45 * time.Second,
		TriggerCooldown:      10 * time.Second,
		MaxRecordsPerCapsule: 120,
		MinTriggerSeverity:   SeverityError,
	}

	eng := NewEngine(&cfg)
	defer eng.Close()

	// Install a deliberately slow AnomalySink to prove the bounded sink queue
	// never explodes goroutines during anomaly floods.
	var sinkCalls atomic.Int64
	eng.SetAnomalySink(func(_ *AnomalyEvent) {
		sinkCalls.Add(1)
	})

	waves := 5
	eventsPerWave := 600
	if os.Getenv("PAPRIKA_FULL_SOAK") == "1" {
		waves = 10
		eventsPerWave = 2500
	}

	runWave := func(wave int) {
		sub := eng.Subscribe(&Filter{Search: fmt.Sprintf("cluster:wave-c-%d severity>=warning", wave%4)}, 0, false, 32)
		defer sub.Close()

		for i := range eventsPerWave {
			clockNano.Add(int64(20 * time.Millisecond))
			cluster := fmt.Sprintf("wave-c-%d", i%6)
			ns := fmt.Sprintf("ns-%d", (wave*50+i)%400)
			app := fmt.Sprintf("svc-%d", (wave*100+i)%800)
			pod := fmt.Sprintf("%s-7f9a-%04d", app, i)
			ent := EntityKey{
				Cluster: cluster, Namespace: ns, Application: app,
				Kind: "Pod", Name: pod, Pod: pod,
			}

			switch i % 10 {
			case 0:
				// Rollout change into Change Ledger.
				eng.Ingest(&Record{
					Timestamp: nowFn(), Signal: SignalRollout, Severity: SeverityInfo, Entity: ent,
					Source: "k8s/rollouts", Summary: fmt.Sprintf("Rollout %s rev-%d", app, wave*1000+i),
					Labels: map[string]string{"revision": fmt.Sprintf("rev-%d", i), "huge": strings.Repeat("x", 300)},
				})
			case 1:
				// Unique metric baseline churn.
				eng.Ingest(&Record{
					Timestamp: nowFn(), Signal: SignalMetric, Severity: SeverityInfo, Entity: ent,
					Source: "prometheus", Summary: "latency_ms",
					Metric: &MetricReading{MetricName: fmt.Sprintf("m_%d", i%300), Value: float64(10 + i%5), Unit: "ms"},
				})
			case 2:
				// High-cardinality log error burst (tests recentErrors cap & novel signatures).
				eng.Ingest(&Record{
					Timestamp: nowFn(), Signal: SignalLog, Severity: SeverityError, Entity: ent,
					Source: "k8s/pod-logs", Summary: fmt.Sprintf("ERROR panic: timeout on req=%d ip=10.0.%d.%d", i, wave, i%250),
					TraceID: fmt.Sprintf("trace-%d-%d", wave, i%50),
				})
			case 3:
				// Trace span with unique TraceID.
				eng.Ingest(&Record{
					Timestamp: nowFn(), Signal: SignalTrace, Severity: SeverityWarning, Entity: ent,
					Source: "tempo", Summary: "slow trace", TraceID: fmt.Sprintf("trace-%d-%d", wave, i%50),
					SpanDurationMs: 620,
				})
			case 4:
				// Anomaly enrichment drift test: first record has empty Application,
				// next record enriches Application; activeTotal & byEntity must never drift.
				noApp := ent
				noApp.Application = ""
				eng.Ingest(&Record{
					Timestamp: nowFn(), Signal: SignalK8sEvent, Severity: SeverityCritical, Entity: noApp,
					Source: "k8s/events", Summary: "OOMKilled container in " + pod,
					Labels: map[string]string{"reason": "OOMKilled"},
				})
				eng.Ingest(&Record{
					Timestamp: nowFn(), Signal: SignalK8sEvent, Severity: SeverityCritical, Entity: ent,
					Source: "k8s/events", Summary: "OOMKilled container in " + pod,
					Labels: map[string]string{"reason": "OOMKilled"},
				})
			default:
				eng.Ingest(&Record{
					Timestamp: nowFn(), Signal: SignalK8sEvent, Severity: SeverityInfo, Entity: ent,
					Source: "k8s/events", Summary: "Normal churn event " + strconv.Itoa(i),
					Body: strings.Repeat("payload-", 32),
				})
			}

			// Periodically exercise Query Horizon DSL compilation cache.
			if i%200 == 0 {
				_ = eng.CompileFilter(&Filter{Search: fmt.Sprintf("cluster:%s ns:%s severity>=warning", cluster, ns)})
				eng.RegisterDashboardHint(app, "dash-"+app)
			}
		}
		eng.FlightRecorder().SealAll()
	}

	// Warmup waves (1-2) to populate steady-state caches and ring buffers.
	for w := range 2 {
		runWave(w)
	}
	runtime.GC()
	debug.FreeOSMemory()
	var afterWarmup runtime.MemStats
	runtime.ReadMemStats(&afterWarmup)

	// Sustained soak waves (2..waves-1) after warmup.
	for w := 2; w < waves; w++ {
		runWave(w)
	}
	runtime.GC()
	debug.FreeOSMemory()
	var afterSoak runtime.MemStats
	runtime.ReadMemStats(&afterSoak)

	// 1. Live heap must plateau (no linear leak across 8x more unique entities/events).
	heapGrowthMiB := (float64(afterSoak.HeapAlloc) - float64(afterWarmup.HeapAlloc)) / (1 << 20)
	t.Logf("heap after warmup=%.2f MiB, after soak=%.2f MiB, delta=%+.2f MiB, sinkCalls=%d",
		float64(afterWarmup.HeapAlloc)/(1<<20), float64(afterSoak.HeapAlloc)/(1<<20),
		heapGrowthMiB, sinkCalls.Load())
	assert.Less(t, heapGrowthMiB, 12.0, "live heap must plateau under sustained high-cardinality churn")

	// 2. Horizon, Attention, Detector internal bounds & zero drift.
	hStats := eng.Horizon().Stats()
	assert.LessOrEqual(t, hStats.UsedBytes, cfg.MaxBytes)
	assert.LessOrEqual(t, hStats.BufferedRecords, cfg.MaxRecords)
	assert.LessOrEqual(t, int(eng.Attention().entityCount.Load()), cfg.MaxTrackedEntities)

	eng.Detector().mu.RLock()
	anomCount := len(eng.Detector().anomalies)
	byEntCount := len(eng.Detector().byEntity)
	fkCount := len(eng.Detector().anomalyFocusKey)
	actualUnresolved := 0
	for _, ev := range eng.Detector().anomalies {
		assert.LessOrEqual(t, len(ev.Evidence), maxEvidencePerAnomaly)
		assert.LessOrEqual(t, cap(ev.Evidence), maxEvidencePerAnomaly*2, "evidence slice backing array must stay bounded")
		if ev.Status != AnomalyResolved {
			actualUnresolved++
		}
	}
	eng.Detector().mu.RUnlock()
	assert.LessOrEqual(t, anomCount, cfg.MaxAnomalies)
	assert.LessOrEqual(t, byEntCount, cfg.MaxAnomalies)
	assert.Equal(t, anomCount, fkCount, "anomalyFocusKey map must match anomalies 1:1")
	assert.Equal(t, actualUnresolved, eng.Detector().ActiveTotal(), "activeTotal must never drift despite entity enrichment")

	// 3. Zero orphaned captures, trace entries, or Attention capturePins.
	// Active RolloutGuardian watches legitimately hold 1 pin each (bounded by
	// maxActiveRolloutWatches) until completion or TTL expiry; FlightRecorder
	// SealAll must release every capture pin immediately.
	fr := eng.FlightRecorder()
	assert.Equal(t, int64(0), fr.activeCount.Load())
	assert.Empty(t, fr.loadActiveMap(), "fr.activeSnap must be empty after SealAll")
	assertSyncMapEmpty(t, &fr.activeByID, "fr.activeByID")
	assertSyncMapEmpty(t, &fr.activeTrace, "fr.activeTrace")
	activeGuards := eng.RolloutGuardian().Active()
	assert.LessOrEqual(t, len(activeGuards), maxActiveRolloutWatches)
	guardedKeys := make(map[string]struct{}, len(activeGuards))
	for i := range activeGuards {
		g := &activeGuards[i]
		fk := (&EntityKey{Cluster: g.Cluster, Namespace: g.Namespace, Application: g.Application}).FocusKey()
		guardedKeys[fk] = struct{}{}
	}
	eng.Attention().forEachEntity(func(e *trackedEntity) bool {
		expectedPins := 0
		if _, guarded := guardedKeys[e.key]; guarded {
			expectedPins = 1
		}
		assert.Equal(t, expectedPins, e.loadState().capturePins, "only active rollout watches may retain a capturePin after SealAll")
		return true
	})

	// 4. Persistent disk LRU strictly enforces byte/count thresholds with zero orphan files.
	stStats := fr.Store().Stats()
	assert.LessOrEqual(t, stStats.StoredCapsules, cfg.FlightRecorder.MaxCapsules)
	assert.LessOrEqual(t, stStats.UsedDiskBytes, cfg.FlightRecorder.MaxDiskBytes)
	assert.Greater(t, stStats.EvictedCount, uint64(0), "continuous LRU eviction should have run during soak")

	diskFiles, err := os.ReadDir(filepath.Join(captureDir, capsulesSubdirName))
	require.NoError(t, err)
	assert.Equal(t, stStats.StoredCapsules, len(diskFiles), "disk .cap.gz count must match index 1:1 with zero orphans")
	for _, f := range diskFiles {
		assert.True(t, strings.HasSuffix(f.Name(), capsuleFileSuffix), "no leftover .tmp files on disk: %s", f.Name())
	}

	// 5. Idle TTL expiration: advance clock +2h and purge every bounded cache.
	// The recorder's own sweep may reach them first on a busy machine, so what
	// expired is counted from before and after, not from who removed it.
	assert.Positive(t, eng.queryCache.Stats().Entries+eng.Detector().CacheStats().Entries, "the soak must leave cache entries to expire")
	assert.Positive(t, stStats.StoredCapsules, "the soak must leave disk capsules to expire")
	clockNano.Add(int64(2 * time.Hour))
	eng.PurgeExpiredCaches()
	fr.Store().SweepExpired()
	assert.GreaterOrEqual(t, fr.Store().Stats().EvictedCount, stStats.EvictedCount+uint64(stStats.StoredCapsules), "every expired disk capsule must be evicted")
	assert.Equal(t, int64(0), eng.queryCache.Stats().Entries)
	assert.Equal(t, int64(0), eng.Detector().CacheStats().Entries)
	assert.Equal(t, 0, fr.Store().Stats().StoredCapsules)
	assert.Equal(t, int64(0), fr.Store().UsedDiskBytes())
	assert.Empty(t, eng.Contagion().Active())
	assert.Empty(t, eng.RolloutGuardian().Active())
	assert.Equal(t, 0, eng.WaveBreakers().TrippedCount())
	eng.Attention().forEachEntity(func(e *trackedEntity) bool {
		assert.Equal(t, 0, e.loadState().capturePins, "all capturePins (FlightRecorder + RolloutGuardian) must return to 0 after TTL expiry")
		return true
	})
}

// TestLeakProof_GoroutineZeroLeakAcrossFullLifecycle repeatedly creates and
// tears down full stacks (Engine + FlightRecorder + AnomalySink + K8sStreamer +
// PodLogTailer + TelemetryPoller + Subscriptions) and asserts goroutine count
// returns to baseline with zero leaked goroutines.
func TestLeakProof_GoroutineZeroLeakAcrossFullLifecycle(t *testing.T) {
	// Settle any runtime startup goroutines first.
	runtime.GC()
	time.Sleep(25 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	for cycle := range 15 {
		cfg := DefaultConfig()
		cfg.DisableMetrics = true
		cfg.FlightRecorder.Dir = t.TempDir()
		eng := NewEngine(&cfg)

		eng.SetAnomalySink(func(_ *AnomalyEvent) {})

		ctx, cancel := context.WithCancel(context.Background())
		ks := NewK8sStreamer(eng)
		typed := k8sfake.NewClientset()
		metaScheme := k8sruntime.NewScheme()
		_ = metav1.AddMetaToScheme(metaScheme)
		metaClient := metafake.NewSimpleMetadataClient(metaScheme)
		dynScheme := k8sruntime.NewScheme()
		dynClient := dynfake.NewSimpleDynamicClient(dynScheme)

		err := ks.AttachCluster(ctx, &ClusterSource{
			Name:     fmt.Sprintf("cycle-cluster-%d", cycle),
			Typed:    typed,
			Metadata: metaClient,
			Dynamic:  dynClient,
		})
		require.NoError(t, err)

		var auxWG sync.WaitGroup
		auxWG.Add(2)
		go func() {
			defer auxWG.Done()
			ks.RunLogTailer(ctx)
		}()
		poller := NewTelemetryPoller(eng, &TelemetryPollerConfig{BaseTick: time.Hour})
		go func() {
			defer auxWG.Done()
			poller.Run(ctx)
		}()

		// Open & close bursts of subscriptions and trigger captures.
		subs := make([]*Subscription, 0, 8)
		for s := range 8 {
			subs = append(subs, eng.Subscribe(&Filter{Search: fmt.Sprintf("ns:ns-%d", s)}, 0, false, 16))
		}
		_, err = eng.TriggerCapture(&CaptureTriggerRequest{
			TriggerKind: TriggerManual,
			Entity:      EntityKey{Cluster: fmt.Sprintf("cycle-cluster-%d", cycle), Namespace: "prod", Application: "api"},
			Severity:    SeverityError,
		})
		require.NoError(t, err)
		for _, sub := range subs {
			sub.Close()
		}

		// Clean teardown order: cancel context -> wait aux loops -> close streamer -> close engine.
		cancel()
		auxWG.Wait()
		ks.Close()
		eng.Close()
	}

	// Allow client-go fake reflector goroutines brief moment to observe stopCh.
	require.Eventually(t, func() bool {
		runtime.GC()
		return runtime.NumGoroutine() <= baseline+4
	}, 3*time.Second, 25*time.Millisecond, "goroutines leaked after 15 full lifecycle cycles (baseline=%d, now=%d)", baseline, runtime.NumGoroutine())
}

// TestLeakProof_ConcurrentFlightRecorderTriggerAndSealRace hammers the exact
// same focusKey and shared TraceID from 32 concurrent goroutines to verify
// atomic LoadOrStore prevents orphaned captures, pin leaks, status regression,
// or disk/index divergence.
func TestLeakProof_ConcurrentFlightRecorderTriggerAndSealRace(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.DisableMetrics = true
	cfg.FlightRecorder = FlightRecorderConfig{
		Dir:                dir,
		MaxDiskBytes:       512 << 10,
		MaxCapsules:        24,
		PreTriggerWindow:   30 * time.Second,
		PostTriggerWindow:  60 * time.Second,
		MinTriggerSeverity: SeverityError,
	}
	eng := NewEngine(&cfg)
	defer eng.Close()

	sharedEntity := EntityKey{Cluster: "prod-eu", Namespace: "payments", Application: "ledger-api", Kind: "Pod", Name: "ledger-api-0"}
	sharedTrace := "deadbeef00112233445566778899aabb"

	var wg sync.WaitGroup
	var capturedIDs sync.Map
	for g := range 32 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 25 {
				ent := sharedEntity
				if worker%4 == 0 {
					ent.Application = fmt.Sprintf("worker-app-%d", worker)
				}
				sum, err := eng.TriggerCapture(&CaptureTriggerRequest{
					TriggerKind:   TriggerManual,
					TriggerReason: fmt.Sprintf("worker-%d-iter-%d", worker, i),
					Entity:        ent,
					Severity:      SeverityCritical,
				})
				if err == nil && sum.ID != "" {
					capturedIDs.Store(sum.ID, struct{}{})
				}
				eng.Ingest(&Record{
					Signal: SignalLog, Severity: SeverityError, Entity: ent,
					Summary: fmt.Sprintf("worker=%d err=%d", worker, i), TraceID: sharedTrace,
				})
				if i%5 == 0 && sum.ID != "" {
					_, _, _ = eng.FlightRecorder().Get(sum.ID)
					_, _, _ = eng.FlightRecorder().SetPinned(sum.ID, i%10 == 0)
				}
				if i%7 == 0 && sum.ID != "" {
					_, _ = eng.FlightRecorder().Seal(sum.ID)
				}
			}
		}(g)
	}
	wg.Wait()
	eng.FlightRecorder().SealAll()

	fr := eng.FlightRecorder()
	assert.Equal(t, int64(0), fr.activeCount.Load(), "zero active captures must remain after SealAll")
	assert.Empty(t, fr.loadActiveMap(), "fr.activeSnap must be empty after SealAll")
	assertSyncMapEmpty(t, &fr.activeByID, "fr.activeByID")
	assertSyncMapEmpty(t, &fr.activeTrace, "fr.activeTrace")

	// Every remaining persisted capsule must be Sealed (never regressed to Capturing).
	listed := fr.List(nil, 100)
	require.NotEmpty(t, listed)
	for i := range listed {
		assert.Equal(t, CapsuleSealed, listed[i].Status, "capsule %s must not regress to Capturing", listed[i].ID)
	}

	// Re-open disk store from scratch to prove crash-safe index/file parity.
	reopened, err := NewPersistentCapsuleStore(&PersistentStoreConfig{
		Dir:          dir,
		MaxDiskBytes: cfg.FlightRecorder.MaxDiskBytes,
		MaxCapsules:  cfg.FlightRecorder.MaxCapsules,
	})
	require.NoError(t, err)
	assert.Equal(t, len(listed), reopened.Stats().StoredCapsules)
	for i := range listed {
		loaded, found, getErr := reopened.Get(listed[i].ID)
		require.NoError(t, getErr)
		require.True(t, found)
		assert.Equal(t, CapsuleSealed, loaded.Summary.Status)
	}
}

// TestLeakProof_K8sStreamerNodeAndPodDeletionCleanup verifies ephemeral Pods,
// Nodes (autoscaler churn), and CRDs are completely evicted from runner sync.Maps
// upon deletion so long-lived clusters never leak per-object snapshots.
func TestLeakProof_K8sStreamerNodeAndPodDeletionCleanup(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DisableMetrics = true
	eng := NewEngine(&cfg)
	defer eng.Close()

	ks := NewK8sStreamer(eng)
	defer ks.Close()

	runner := &clusterRunner{source: ClusterSource{Name: "autoscale-gke"}}
	emptyPromo := make(map[string]bool)
	runner.crdPromoted.Store(&emptyPromo)
	runner.seeded.Store(true)

	gvr := schema.GroupVersionResource{Group: "pipelines.paprika.io", Version: "v1", Resource: "applications"}
	for i := range 300 {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("job-pod-%d", i), Namespace: "batch"},
			Status:     corev1.PodStatus{Phase: corev1.PodRunning},
		}
		ks.handlePodObj(runner, pod, false)
		ks.handlePodDelete(runner, pod)

		node := &corev1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("gke-ephemeral-node-%d", i)},
			Status: corev1.NodeStatus{
				Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			},
		}
		ks.handleNodeObj(runner, node, false)
		ks.handleNodeDelete(runner, node)

		metaObj := &metav1.PartialObjectMetadata{
			ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("app-%d", i), Namespace: "batch", Generation: 1, ResourceVersion: "1"},
		}
		ks.handleCRDMetadataObj(context.Background(), runner, gvr, metaObj, false)
		ks.handleCRDMetadataDelete(runner, gvr, metaObj)
	}

	assertSyncMapEmpty(t, &runner.pods, "runner.pods")
	assertSyncMapEmpty(t, &runner.nodes, "runner.nodes")
	assertSyncMapEmpty(t, &runner.crdMeta, "runner.crdMeta")
}

// TestLeakProof_TelemetryPollerBoundedCaches verifies unique trace IDs and alert
// instance IDs stay strictly bounded under sustained cardinality churn.
func TestLeakProof_TelemetryPollerBoundedCaches(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DisableMetrics = true
	eng := NewEngine(&cfg)
	defer eng.Close()

	p := NewTelemetryPoller(eng, &TelemetryPollerConfig{ClusterName: "prod-us"})
	now := time.Now().UTC()
	for i := range 10_000 {
		_ = p.isTraceSeen(fmt.Sprintf("trace-%08d", i), now)
		_ = p.alertStateChanged(fmt.Sprintf("alert-inst-%08d", i), "firing")
	}

	assert.LessOrEqual(t, p.seenTraces.Stats().Entries, int64(2048))
	assert.LessOrEqual(t, p.seenAlerts.Stats().Entries, int64(4096))
}

func assertSyncMapEmpty(t *testing.T, m *sync.Map, label string) {
	t.Helper()
	count := 0
	m.Range(func(_, _ any) bool {
		count++
		return true
	})
	assert.Equal(t, 0, count, "%s must have 0 remaining entries", label)
}

func BenchmarkFlightRecorder_ObserveRecord_NoActiveCapture(b *testing.B) {
	cfg := DefaultConfig()
	cfg.DisableMetrics = true
	eng := NewEngine(&cfg)
	defer eng.Close()

	fr := eng.FlightRecorder()
	rec := &Record{
		Timestamp: time.Now().UTC(),
		Signal:    SignalK8sEvent,
		Severity:  SeverityInfo,
		Entity:    EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-api-0"},
		Summary:   "Normal event",
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		fr.ObserveRecord(rec)
	}
}

func BenchmarkFlightRecorder_ObserveRecord_ActiveCapture(b *testing.B) {
	cfg := DefaultConfig()
	cfg.DisableMetrics = true
	cfg.FlightRecorder.MaxRecordsPerCapsule = 1_000_000
	cfg.FlightRecorder.MaxBytesPerCapsule = 1 << 30
	eng := NewEngine(&cfg)
	defer eng.Close()

	fr := eng.FlightRecorder()
	ent := EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-api-0"}
	_, err := fr.Trigger(&CaptureTriggerRequest{
		TriggerKind: TriggerManual,
		Entity:      ent,
		Severity:    SeverityCritical,
		PostWindow:  time.Hour,
	})
	if err != nil {
		b.Fatal(err)
	}

	rec := &Record{
		Timestamp: time.Now().UTC(),
		Signal:    SignalLog,
		Severity:  SeverityWarning,
		Entity:    ent,
		Summary:   "upstream retry after 50ms",
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		fr.ObserveRecord(rec)
	}
}

func BenchmarkPersistentCapsuleStore_PutAndLRUEvict_Disk(b *testing.B) {
	dir := b.TempDir()
	store, err := NewPersistentCapsuleStore(&PersistentStoreConfig{
		Dir:          dir,
		MaxDiskBytes: 256 << 10,
		MaxCapsules:  16,
	})
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC()
	recs := make([]Record, 24)
	for i := range recs {
		recs[i] = Record{
			Sequence:  uint64(i + 1),
			Timestamp: now,
			Signal:    SignalLog,
			Severity:  SeverityError,
			Entity:    EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-api-0"},
			Summary:   "ERROR 503 upstream payments-api connection pool exhausted",
			Body:      `{"level":"error","msg":"upstream payments-api 503 deadline exceeded","pool_active":64,"pool_max":64}`,
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		i++
		capObj := &IncidentCapsule{
			Summary: IncidentCapsuleSummary{
				ID:          "cap-bench-" + strconv.Itoa(i),
				Status:      CapsuleSealed,
				TriggerKind: TriggerAnomaly,
				Title:       "Bench OOM",
				Severity:    SeverityCritical,
				Entity:      EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api"},
				TriggeredAt: now,
				SealedAt:    now,
			},
			Records: recs,
		}
		if _, err := store.Put(capObj); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPersistentCapsuleStore_Get_HotRAMHit(b *testing.B) {
	store, err := NewPersistentCapsuleStore(&PersistentStoreConfig{
		Dir:          b.TempDir(),
		MaxDiskBytes: 4 << 20,
		MaxCapsules:  32,
	})
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC()
	_, err = store.Put(&IncidentCapsule{
		Summary: IncidentCapsuleSummary{
			ID: "cap-hot-1", Status: CapsuleSealed, TriggerKind: TriggerAnomaly,
			Title: "Hot read", Severity: SeverityCritical, TriggeredAt: now, SealedAt: now,
		},
		Records: []Record{{Sequence: 1, Timestamp: now, Signal: SignalLog, Severity: SeverityError, Summary: "err"}},
	})
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, ok, err := store.Get("cap-hot-1"); err != nil || !ok {
			b.Fatalf("expected hit: ok=%v err=%v", ok, err)
		}
	}
}
