package stream

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	runtimepkg "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"

	"github.com/benebsworth/paprika/internal/testutil"
)

func TestGovernor_FairShareAndPriorityBypass(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 7, 0, 0, 0, time.UTC)
	gov := NewAdmissionGovernor(&GovernorConfig{
		NamespaceBurst:         10,
		NamespaceRatePerSec:    5,
		PressureInfoThreshold:  0.70,
		PressureWarnThreshold:  0.88,
		DuplicateBurst:         4,
		DuplicateRollupEvery:   8,
		DuplicateWindow:        2 * time.Second,
		MaxTrackedBuckets:      256,
		MaxTrackedFingerprints: 512,
	}, func() time.Time { return now })

	// 1. Pressure gate drops cold unwatched Info at pressure >= 0.70, but allows
	//    Error, Critical, Anomaly, Hot, Pinned, and Subscribed records.
	coldInfo := &Record{
		Signal: SignalLog, Severity: SeverityInfo,
		Entity:  EntityKey{Cluster: "c01", Namespace: "ns-quiet", Application: "app-a"},
		Summary: "healthcheck ok",
	}
	ok, reason, _ := gov.Evaluate(coldInfo, AdmissionContext{Now: now, Pressure: 0.78})
	require.False(t, ok)
	require.Equal(t, ShedPressureInfo, reason)

	ok, _, _ = gov.Evaluate(coldInfo, AdmissionContext{Now: now, Pressure: 0.92, IsPinned: true})
	require.True(t, ok, "pinned entity must bypass pressure shedding")

	ok, _, _ = gov.Evaluate(coldInfo, AdmissionContext{Now: now, Pressure: 0.92, IsSubscribed: true})
	require.True(t, ok, "actively subscribed entity must bypass pressure shedding")

	ok, _, _ = gov.Evaluate(&Record{
		Signal: SignalK8sEvent, Severity: SeverityCritical,
		Entity:  EntityKey{Cluster: "c01", Namespace: "ns-quiet", Application: "app-a"},
		Summary: "OOMKilled",
	}, AdmissionContext{Now: now, Pressure: 0.96})
	require.True(t, ok, "critical records must bypass pressure shedding")

	// 2. Duplicate burst allows first 4 occurrences, suppresses next 7, then emits
	//    periodic rollup with CoalescedCount == 9.
	var admittedDups, rollups int
	var maxCoalesced uint32
	for i := range 20 {
		admit, r, coalesced := gov.Evaluate(&Record{
			Signal: SignalK8sEvent, Severity: SeverityWarning,
			Entity:      EntityKey{Cluster: "c02", Namespace: "ns-probe", Application: "web"},
			Summary:     "Readiness probe failed",
			Fingerprint: "probe-fail-web",
		}, AdmissionContext{Now: now.Add(time.Duration(i) * 10 * time.Millisecond), Pressure: 0.30})
		if admit {
			admittedDups++
			if coalesced > 1 {
				rollups++
				maxCoalesced = max(maxCoalesced, coalesced)
			}
		} else {
			require.Equal(t, ShedDuplicateCoalesced, r)
		}
	}
	require.Equal(t, 4+2, admittedDups, "expected 4 initial burst + 2 periodic rollups out of 20 duplicates")
	require.GreaterOrEqual(t, rollups, 1)
	require.Equal(t, uint32(9), maxCoalesced)

	// 3. Noisy neighbor namespace exhausts its own fair-share bucket while sibling
	//    namespace on the same cluster stays 100% admitted.
	var noisyShed int
	for i := range 40 {
		admit, r, _ := gov.Evaluate(&Record{
			Signal: SignalLog, Severity: SeverityInfo,
			Entity:      EntityKey{Cluster: "c03", Namespace: "ns-noisy", Application: "spammer"},
			Summary:     fmt.Sprintf("unique noisy line %d", i),
			Fingerprint: fmt.Sprintf("noisy-%d", i),
		}, AdmissionContext{Now: now, Pressure: 0.30})
		if !admit && r == ShedNamespaceQuota {
			noisyShed++
		}
	}
	require.Greater(t, noisyShed, 20, "noisy namespace must hit fair-share quota")

	siblingAdmitted := 0
	for i := range 8 {
		admit, _, _ := gov.Evaluate(&Record{
			Signal: SignalLog, Severity: SeverityInfo,
			Entity:      EntityKey{Cluster: "c03", Namespace: "ns-healthy", Application: "checkout"},
			Summary:     fmt.Sprintf("healthy line %d", i),
			Fingerprint: fmt.Sprintf("healthy-%d", i),
		}, AdmissionContext{Now: now, Pressure: 0.30})
		if admit {
			siblingAdmitted++
		}
	}
	require.Equal(t, 8, siblingAdmitted, "sibling namespace must remain completely unaffected by noisy neighbor")
}

type fleetScaleCounters struct {
	totalRawEvents       atomic.Int64
	routineIngressDrop   atomic.Int64
	criticalIngested     atomic.Int64
	criticalAnomaliesHit atomic.Int64
	pinnedIngested       atomic.Int64
	watchedIngested      atomic.Int64
}

func startDrainSub(sub *Subscription, counter *atomic.Int64, stop <-chan struct{}, wg *sync.WaitGroup) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case _, ok := <-sub.Records:
				if !ok {
					return
				}
				counter.Add(1)
			case _, ok := <-sub.Anomalies:
				if !ok {
					return
				}
			case <-stop:
				return
			}
		}
	}()
}

func emitClusterBackgroundTraffic(eng *Engine, clusterIdx, namespacesPerCluster, appsPerNamespace int, c *fleetScaleCounters) {
	clusterName := fmt.Sprintf("fleet-c%02d", clusterIdx)
	routineReasons := [5]string{"Scheduled", "Pulling", "Pulled", "Created", "Started"}

	for ns := range namespacesPerCluster {
		nsName := fmt.Sprintf("ns-%03d", ns)
		appName := fmt.Sprintf("svc-%02d-%03d-%d", clusterIdx, ns, ns%appsPerNamespace)
		podName := appName + "-6d8f9c-x9p2"
		entity := EntityKey{
			Cluster: clusterName, Namespace: nsName, Application: appName,
			Kind: "Pod", Name: podName, Pod: podName,
		}

		for r := range 10 {
			c.totalRawEvents.Add(1)
			reason := routineReasons[r%len(routineReasons)]
			if !eng.ShouldAdmitK8sEvent(&entity, reason, SeverityInfo) {
				c.routineIngressDrop.Add(1)
				continue
			}
			eng.Ingest(&Record{
				Signal: SignalK8sEvent, Severity: SeverityInfo,
				Entity: entity, Source: "k8s/events", WireEncoding: WireK8sProtobuf,
				Summary: fmt.Sprintf("[%s] %s", reason, podName),
				Labels:  map[string]string{"reason": reason},
			})
		}
		for j := range 4 {
			c.totalRawEvents.Add(1)
			eng.Ingest(&Record{
				Signal: SignalLog, Severity: SeverityInfo,
				Entity: entity, Source: "k8s/pod-logs", WireEncoding: WireTelemetry,
				Summary:     fmt.Sprintf("GET /api/v1/items %d 200 OK", j),
				Fingerprint: fmt.Sprintf("log-%s-%s-%d", clusterName, nsName, j),
			})
		}
		if ns%10 == 0 {
			c.totalRawEvents.Add(1)
			eng.Ingest(&Record{
				Signal: SignalK8sEvent, Severity: SeverityWarning,
				Entity: entity, Source: "k8s/events", WireEncoding: WireK8sProtobuf,
				Summary:     "[Unhealthy] readiness probe slow",
				Labels:      map[string]string{"reason": "Unhealthy"},
				Fingerprint: fmt.Sprintf("probe-%s-%s", clusterName, nsName),
			})
		}
	}
}

func emitClusterNoisyStorm(eng *Engine, clusterIdx, burst int, c *fleetScaleCounters) {
	if clusterIdx != 5 && clusterIdx != 19 {
		return
	}
	clusterName := fmt.Sprintf("fleet-c%02d", clusterIdx)
	noisyNS := "ns-007"
	if clusterIdx == 19 {
		noisyNS = "ns-055"
	}
	noisyEntity := EntityKey{
		Cluster: clusterName, Namespace: noisyNS, Application: "runaway-batch",
		Kind: "Pod", Name: "runaway-batch-7f9a-0001", Pod: "runaway-batch-7f9a-0001",
	}
	for i := range burst {
		c.totalRawEvents.Add(1)
		sev := SeverityInfo
		fp := fmt.Sprintf("storm-unique-%d", i)
		if i%2 == 0 {
			sev = SeverityWarning
			fp = "storm-duplicate-probe"
		}
		eng.Ingest(&Record{
			Signal: SignalK8sEvent, Severity: sev,
			Entity: noisyEntity, Source: "k8s/events", WireEncoding: WireK8sProtobuf,
			Summary: fmt.Sprintf("noisy storm frame %d", i),
			Labels:  map[string]string{"reason": "BackOff"}, Fingerprint: fp,
		})
	}
}

func emitClusterCriticalAndProtected(eng *Engine, clusterIdx int, c *fleetScaleCounters) {
	clusterName := fmt.Sprintf("fleet-c%02d", clusterIdx)
	critEntity := EntityKey{
		Cluster: clusterName, Namespace: "ns-099",
		Application: fmt.Sprintf("critical-api-%02d", clusterIdx),
		Kind:        "Pod", Name: fmt.Sprintf("critical-api-%02d-9c8b-k2p1", clusterIdx),
		Pod: fmt.Sprintf("critical-api-%02d-9c8b-k2p1", clusterIdx),
	}
	c.totalRawEvents.Add(1)
	stored, anom := eng.Ingest(&Record{
		Signal: SignalK8sEvent, Severity: SeverityCritical,
		Entity: critEntity, Source: "k8s/events", WireEncoding: WireK8sProtobuf,
		Summary:     fmt.Sprintf("[OOMKilled] Pod/%s killed (exit code 137)", critEntity.Name),
		Labels:      map[string]string{"reason": "OOMKilled"},
		Fingerprint: "oom-" + clusterName,
	})
	if stored.Sequence > 0 {
		c.criticalIngested.Add(1)
	}
	if anom != nil {
		c.criticalAnomaliesHit.Add(1)
	}

	switch clusterIdx {
	case 17:
		emitProtectedBatch(eng, EntityKey{Cluster: "fleet-c17", Namespace: "ns-042", Application: "payments-api"}, "watched-pay", c, &c.watchedIngested)
	case 3:
		emitProtectedBatch(eng, EntityKey{Cluster: "fleet-c03", Namespace: "ns-088", Application: "billing-api"}, "watched-bill", c, &c.watchedIngested)
	case 24:
		emitProtectedBatch(eng, EntityKey{Cluster: "fleet-c24", Namespace: "ns-011", Application: "ledger-core"}, "pinned-ledger", c, &c.pinnedIngested)
	}
}

func emitProtectedBatch(eng *Engine, entity EntityKey, prefix string, c *fleetScaleCounters, admitted *atomic.Int64) {
	for i := range 12 {
		c.totalRawEvents.Add(1)
		st, _ := eng.Ingest(&Record{
			Signal: SignalLog, Severity: SeverityInfo,
			Entity: entity, Summary: fmt.Sprintf("%s #%d", prefix, i),
			Fingerprint: fmt.Sprintf("%s-%d", prefix, i),
		})
		if st.Sequence > 0 {
			admitted.Add(1)
		}
	}
}

func TestFleetScale_30Clusters100Namespaces_AdaptiveSheddingAndSurvival(t *testing.T) {
	const (
		numClusters           = 30
		namespacesPerCluster  = 100 // 3,000 distinct namespaces total!
		appsPerNamespace      = 3   // 9,000 workloads
		noisyBurstPerNeighbor = 15000
	)

	cfg := DefaultConfig()
	cfg.MaxBytes = 32 << 20
	cfg.MaxRecords = 8192
	cfg.MaxTrackedEntities = 512
	cfg.MaxLogTails = 12
	cfg.MaxCRDFullPromotions = 8
	cfg.SubscriberBuffer = 512
	cfg.DisableMetrics = true

	eng := NewEngine(&cfg)
	defer eng.Close()

	eng.SetFocusPin("fleet-c24", "ns-011", "ledger-core", true, 0)

	subPayments := eng.Subscribe(&Filter{Search: "cluster:fleet-c17 ns:ns-042"}, 0, false, 20)
	defer subPayments.Close()
	subBilling := eng.Subscribe(&Filter{Search: "cluster:fleet-c03 ns:ns-088"}, 0, false, 20)
	defer subBilling.Close()
	subIncidents := eng.Subscribe(&Filter{Search: "severity>=error"}, 0, false, 50)
	defer subIncidents.Close()

	var paymentsRecv, billingRecv, incidentsRecv atomic.Int64
	stopDrain := make(chan struct{})
	var drainWG sync.WaitGroup
	startDrainSub(subPayments, &paymentsRecv, stopDrain, &drainWG)
	startDrainSub(subBilling, &billingRecv, stopDrain, &drainWG)
	startDrainSub(subIncidents, &incidentsRecv, stopDrain, &drainWG)

	var memBefore runtime.MemStats
	runtime.ReadMemStats(&memBefore)
	start := time.Now()

	var counters fleetScaleCounters
	var wg sync.WaitGroup
	for c := range numClusters {
		wg.Add(1)
		go func(clusterIdx int) {
			defer wg.Done()
			emitClusterBackgroundTraffic(eng, clusterIdx, namespacesPerCluster, appsPerNamespace, &counters)
			emitClusterNoisyStorm(eng, clusterIdx, noisyBurstPerNeighbor, &counters)
			emitClusterCriticalAndProtected(eng, clusterIdx, &counters)
		}(c)
	}

	wg.Wait()
	elapsed := time.Since(start)

	time.Sleep(30 * time.Millisecond)
	close(stopDrain)
	drainWG.Wait()

	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)

	dbg := eng.DebugSnapshot()
	stats := dbg.Stats
	gov := dbg.Governor
	plan := eng.Attention().Plan(eng.cfg.Now())
	anomalies := eng.Detector().Anomalies(nil)

	rawTotal := counters.totalRawEvents.Load()
	throughput := float64(rawTotal) / elapsed.Seconds()

	t.Logf("30×100 Fleet Scale Run (%d clusters, %d namespaces, %d raw events in %v -> %.0f events/sec):",
		numClusters, numClusters*namespacesPerCluster, rawTotal, elapsed.Round(time.Millisecond), throughput)
	t.Logf("  Ingress & Governor: routineDropped=%d, govAdmitted=%d, govShedTotal=%d (pressureInfo=%d, pressureWarn=%d, nsQuota=%d, dupCoalesced=%d), trackedNS=%d",
		counters.routineIngressDrop.Load(), gov.Admitted, gov.ShedTotal, gov.ShedPressureInfo, gov.ShedPressureWarning, gov.ShedNamespaceQuota, gov.CoalescedDuplicates, gov.TrackedNamespaces)
	t.Logf("  Horizon: buffered=%d/%d, used=%.2f MiB/%.0f MiB, pressure=%.3f, evicted=%d, coalesced=%d, clusters=%d, namespaces=%d",
		stats.BufferedRecords, stats.MaxRecords, float64(stats.UsedBytes)/(1<<20), float64(stats.MaxBytes)/(1<<20),
		stats.MemoryPressureRatio, stats.EvictedCount, stats.CoalescedCount, len(stats.ObservedClusters), len(stats.ObservedNamespaces))
	t.Logf("  Attention & Detector: trackedEntities=%d/%d, hot=%d, warm=%d, anomalies=%d, logTails=%d/%d, crdPromos=%d/%d, heapInuse=%.2f MiB",
		len(plan.Targets), cfg.MaxTrackedEntities, plan.HotCount, plan.WarmCount, len(anomalies),
		len(plan.LogTailTargets), cfg.MaxLogTails, len(plan.CRDFullPromotions), cfg.MaxCRDFullPromotions,
		float64(dbg.Resources.HeapInuseBytes)/(1<<20))

	require.LessOrEqual(t, stats.UsedBytes, stats.MaxBytes, "Horizon UsedBytes must never exceed MaxBytes")
	require.LessOrEqual(t, stats.BufferedRecords, stats.MaxRecords, "Horizon BufferedRecords must never exceed MaxRecords")
	require.Greater(t, counters.routineIngressDrop.Load(), int64(25000), "cold routine K8s events must be suppressed at ingress")

	require.Greater(t, gov.ShedTotal, uint64(25000), "adaptive governor must shed noisy storm load")
	require.Greater(t, gov.ShedPressureInfo, uint64(1000), "elevated pressure must shed cold unwatched Info before creating buckets")
	require.Greater(t, gov.ShedNamespaceQuota, uint64(5000), "noisy-neighbor namespaces must hit fair-share quota")
	require.Greater(t, gov.CoalescedDuplicates, uint64(10000), "storm duplicate events must be coalesced at ingress")
	require.GreaterOrEqual(t, gov.TrackedNamespaces, int64(1000), "governor bucket LRU must track >1,000 namespaces before pressure gate short-circuits cold Info")

	noisySnap := eng.Snapshot(&Filter{Search: "cluster:fleet-c05,fleet-c19 ns:ns-007,ns-055"}, 5000)
	noisyShare := float64(len(noisySnap.Records)) / float64(max(stats.BufferedRecords, 1))
	t.Logf("  Noisy-neighbor horizon share: %d / %d records (%.2f%%)", len(noisySnap.Records), stats.BufferedRecords, noisyShare*100)
	require.Less(t, noisyShare, 0.10, "2 noisy-neighbor namespaces must be capped well below 10%% of horizon capacity")

	require.Equal(t, int64(numClusters), counters.criticalIngested.Load(), "100%% of critical incidents across all 30 clusters must be admitted")
	require.Equal(t, int64(numClusters), counters.criticalAnomaliesHit.Load(), "100%% of critical incidents must surface as anomalies")
	critSnap := eng.Snapshot(&Filter{Search: "signal:k8s_event severity>=critical reason:OOMKilled"}, 100)
	require.Len(t, critSnap.Records, numClusters, "all 30 clusters' critical OOMKill K8s events must remain in horizon")
	critDerived := eng.Snapshot(&Filter{Search: "signal:anomaly severity>=critical reason:OOMKilled"}, 100)
	require.Len(t, critDerived.Records, numClusters, "all 30 clusters' derived OOMKill anomaly records must remain in horizon")
	critAnoms := 0
	for i := range anomalies {
		if anomalies[i].Severity == SeverityCritical && anomalies[i].Detector == "k8s_oomkill" {
			critAnoms++
		}
	}
	require.Equal(t, numClusters, critAnoms, "all 30 Critical OOMKill anomalies must survive severity-prioritized Detector eviction despite 300 Warning anomalies")
	require.GreaterOrEqual(t, incidentsRecv.Load(), int64(numClusters), "fleet incident subscriber must receive all critical incidents")

	require.Equal(t, int64(24), counters.watchedIngested.Load(), "100%% of watched operator namespace events must bypass pressure shedding")
	require.Equal(t, int64(12), counters.pinnedIngested.Load(), "100%% of pinned target events must bypass pressure & quota")
	require.GreaterOrEqual(t, paymentsRecv.Load(), int64(12), "payments subscriber must receive all 12 watched events")
	require.GreaterOrEqual(t, billingRecv.Load(), int64(12), "billing subscriber must receive all 12 watched events")

	require.LessOrEqual(t, len(plan.Targets), cfg.MaxTrackedEntities, "AttentionController must stay bounded by MaxTrackedEntities")
	require.LessOrEqual(t, len(plan.LogTailTargets), cfg.MaxLogTails)
	require.LessOrEqual(t, len(plan.CRDFullPromotions), cfg.MaxCRDFullPromotions)
	require.NotEmpty(t, plan.Targets)
	require.True(t, plan.Targets[0].Pinned, "pinned entity must rank #1 even under 30-cluster storm")
	require.Equal(t, "fleet-c24/ns-011/ledger-core", plan.Targets[0].Key)
	require.LessOrEqual(t, dbg.DetectorCache.Entries, int64(dbg.DetectorCache.MaxEntries))
}

func TestFleetScale_30Clusters_LiveK8sStreamerInformersAndDebouncedPromotions(t *testing.T) {
	const numClusters = 30

	cfg := DefaultConfig()
	cfg.MaxCRDFullPromotions = 8
	cfg.MaxLogTails = 12
	cfg.DisableMetrics = true

	eng := NewEngine(&cfg)
	defer eng.Close()

	streamer := NewK8sStreamer(eng)
	defer streamer.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	metaScheme := metadatafake.NewTestScheme()
	require.NoError(t, metav1.AddMetaToScheme(metaScheme))
	dynScheme := runtimepkg.NewScheme()
	customListKinds := make(map[schema.GroupVersionResource]string, len(DefaultPaprikaCRDGVRs))
	for _, gvr := range DefaultPaprikaCRDGVRs {
		customListKinds[gvr] = singularCRDTitle(gvr.Resource) + "List"
	}

	// Attach 30 independent clusters -> 30×4 = 120 protobuf built-in informers
	// + 30×6 = 180 CRD metadata informers = 300 active SharedInformers!
	for c := range numClusters {
		clusterName := fmt.Sprintf("fleet-c%02d", c)
		err := streamer.AttachCluster(ctx, &ClusterSource{
			Name:     clusterName,
			Typed:    k8sfake.NewClientset(),
			Metadata: metadatafake.NewSimpleMetadataClient(metaScheme),
			Dynamic:  dynamicfake.NewSimpleDynamicClientWithCustomListKinds(dynScheme, customListKinds),
		})
		require.NoError(t, err)
	}

	attached := streamer.AttachedClusters()
	require.Len(t, attached, numClusters)

	stats := eng.Stats()
	require.Equal(t, numClusters*4, stats.ProtobufWatchers, "expected 30 × 4 = 120 protobuf built-in informers")
	require.Equal(t, numClusters*len(DefaultPaprikaCRDGVRs), stats.CRDMetadataWatchers, "expected 30 × 6 = 180 CRD metadata informers")

	// Trigger a burst of 30 rapid Critical tier promotions across all 30 clusters.
	// Centralized debounced fleet promotion loop must coalesce them instead of
	// running 30 × 30 = 900 redundant full-fleet Attention.Plan() reconciles!
	beforeReconciles := streamer.FleetPromotionReconciles()
	for c := range numClusters {
		eng.Ingest(&Record{
			Signal: SignalK8sEvent, Severity: SeverityCritical,
			Entity: EntityKey{
				Cluster:     fmt.Sprintf("fleet-c%02d", c),
				Namespace:   "ns-001",
				Application: fmt.Sprintf("app-%02d", c),
				Kind:        "Pod",
				Name:        fmt.Sprintf("app-%02d-0", c),
			},
			Summary: "[OOMKilled] container killed",
			Labels:  map[string]string{"reason": "OOMKilled"},
		})
	}

	require.Eventually(t, func() bool {
		return eng.Stats().CRDFullPromotions == cfg.MaxCRDFullPromotions
	}, 5*time.Second, 20*time.Millisecond, "centralized fleet reconciler must allocate exactly MaxCRDFullPromotions=8 across 30 clusters")

	reconcileDelta := streamer.FleetPromotionReconciles() - beforeReconciles
	t.Logf("30-cluster live K8sStreamer (300 informers): 30 rapid tier promotions coalesced into %d fleet reconcile(s) (budget: %d CRD promotions)",
		reconcileDelta, eng.Stats().CRDFullPromotions)
	maxReconciles := uint64(6)
	if testutil.RaceEnabled() {
		// Race instrumentation slows the 30-iteration ingest loop across multiple
		// debounce windows; still assert strong coalescing well below O(clusters).
		maxReconciles = 15
	}
	require.LessOrEqual(t, reconcileDelta, maxReconciles, "debounced fleet reconciler must prevent O(clusters) thundering herd")

	// Detach cleanly and confirm zero watchers remain.
	streamer.Close()
	require.Empty(t, streamer.AttachedClusters())
	afterStats := eng.Stats()
	require.Equal(t, 0, afterStats.ProtobufWatchers)
	require.Equal(t, 0, afterStats.CRDMetadataWatchers)
	require.Equal(t, 0, afterStats.CRDFullPromotions)
}

func BenchmarkFleetScale_30Clusters100Namespaces_Ingest(b *testing.B) {
	const (
		numClusters          = 30
		namespacesPerCluster = 100
	)
	cfg := DefaultConfig()
	cfg.DisableMetrics = true
	eng := NewEngine(&cfg)
	defer eng.Close()

	// Pre-build 3,000 (cluster, namespace) entities so benchmark measures engine cost,
	// not fmt.Sprintf test fixture construction.
	entities := make([]EntityKey, numClusters*namespacesPerCluster)
	for c := range numClusters {
		cluster := fmt.Sprintf("fleet-c%02d", c)
		for ns := range namespacesPerCluster {
			idx := c*namespacesPerCluster + ns
			nsName := fmt.Sprintf("ns-%03d", ns)
			appName := fmt.Sprintf("svc-%02d-%03d", c, ns)
			entities[idx] = EntityKey{
				Cluster:     cluster,
				Namespace:   nsName,
				Application: appName,
				Kind:        "Pod",
				Name:        appName + "-6d8f9c-x9p2",
				Pod:         appName + "-6d8f9c-x9p2",
			}
		}
	}

	// Keep 4 scoped operator subscriptions active across the 30-cluster fleet.
	subs := []*Subscription{
		eng.Subscribe(&Filter{Search: "cluster:fleet-c03 ns:ns-010"}, 0, false, 10),
		eng.Subscribe(&Filter{Search: "cluster:fleet-c12 ns:ns-042"}, 0, false, 10),
		eng.Subscribe(&Filter{Search: "cluster:fleet-c25 ns:ns-088"}, 0, false, 10),
		eng.Subscribe(&Filter{Search: "severity>=error"}, 0, false, 10),
	}
	stop := make(chan struct{})
	var drainWG sync.WaitGroup
	for _, s := range subs {
		drainWG.Add(1)
		go func(sub *Subscription) {
			defer drainWG.Done()
			for {
				select {
				case _, ok := <-sub.Records:
					if !ok {
						return
					}
				case _, ok := <-sub.Anomalies:
					if !ok {
						return
					}
				case <-stop:
					return
				}
			}
		}(s)
	}
	defer func() {
		close(stop)
		for _, s := range subs {
			s.Close()
		}
		drainWG.Wait()
	}()

	var seq atomic.Uint64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := seq.Add(1)
			ent := entities[n%uint64(len(entities))]
			switch n & 15 {
			case 0, 1, 2, 3, 4, 5, 6, 7: // 50% routine K8s normal events (ingress-filtered)
				if eng.ShouldAdmitK8sEvent(&ent, "Scheduled", SeverityInfo) {
					eng.Ingest(&Record{Signal: SignalK8sEvent, Severity: SeverityInfo, Entity: ent, Summary: "Scheduled"})
				}
			case 8, 9, 10, 11, 12: // ~31% Info pod logs across 3,000 namespaces (pressure-governed)
				eng.Ingest(&Record{Signal: SignalLog, Severity: SeverityInfo, Entity: ent, Source: "k8s/pod-logs", Summary: "GET /healthz 200 OK"})
			case 13, 14: // ~12.5% Warning K8s events (dedup/quota-governed)
				eng.Ingest(&Record{
					Signal: SignalK8sEvent, Severity: SeverityWarning, Entity: ent,
					Source: "k8s/events", Summary: "[Unhealthy] probe failed",
					Fingerprint: "probe-fail",
				})
			default: // ~6.25% High-priority Errors (priority-admitted)
				eng.Ingest(&Record{
					Signal: SignalLog, Severity: SeverityError, Entity: ent,
					Source: "k8s/pod-logs", Summary: "ERROR upstream timeout 503",
					Fingerprint: "err-503",
				})
			}
		}
	})
}

func BenchmarkGovernor_AdmitParallel_3000Namespaces(b *testing.B) {
	gov := NewAdmissionGovernor(nil, nil)
	now := time.Now().UTC()
	recs := make([]Record, 3000)
	for c := range 30 {
		cluster := fmt.Sprintf("fleet-c%02d", c)
		for ns := range 100 {
			idx := c*100 + ns
			recs[idx] = Record{
				Signal:      SignalLog,
				Severity:    SeverityInfo,
				Entity:      EntityKey{Cluster: cluster, Namespace: fmt.Sprintf("ns-%03d", ns), Application: "web"},
				Summary:     "request completed",
				Fingerprint: "req-ok",
			}
		}
	}
	actx := AdmissionContext{Now: now, Pressure: 0.45}
	var seq atomic.Uint64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			i := seq.Add(1) % uint64(len(recs))
			_, _, _ = gov.Evaluate(&recs[i], actx)
		}
	})
}
