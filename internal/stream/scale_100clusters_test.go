package stream

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func all10EmulatedCRDGVRs() []schema.GroupVersionResource {
	gvrs := make([]schema.GroupVersionResource, 0, len(fleetEmulated10CRDs))
	for _, spec := range fleetEmulated10CRDs {
		gvrs = append(gvrs, spec.GVR)
	}
	return gvrs
}

// triggerHitCount returns the hit count of the recording trigger id, or 0 if
// there is no such trigger.
func triggerHitCount(eng *Engine, id string) uint64 {
	rules := eng.RecordingTriggers().List()
	for i := range rules {
		if rules[i].ID == id {
			return rules[i].HitCount
		}
	}
	return 0
}

// TestFleetScale_100Clusters10CRDs_RealClientGoInformers exercises K8sStreamer
// against 100 independent HTTP/2 TLS emulated Kubernetes API servers speaking
// genuine `application/vnd.kubernetes.protobuf` (built-ins), protobuf
// `PartialObjectMetadata` (10 distinct CRDs), and dynamic JSON GETs (Tier-2
// promotions). Every informer runs the full client-go Reflector -> DeltaFIFO ->
// SharedIndexInformer -> stripBloatedMetadata -> event handler pipeline.
func TestFleetScale_100Clusters10CRDs_RealClientGoInformers(t *testing.T) {
	const (
		numClusters         = 100
		podsPerCluster      = 6
		crdInstancesPerType = 2
	)

	emu := newMultiClusterK8sEmulator(t, numClusters, fleetEmulated10CRDs)
	clusterNames := emu.ClusterNames()
	require.Len(t, clusterNames, numClusters)

	for _, cname := range clusterNames {
		emu.SeedClusterRealisticObjects(cname, podsPerCluster, crdInstancesPerType)
	}

	// Only pass the 7 non-default CRDs in ExtraCRDs (3 Paprika CRDs are already
	// in DefaultPaprikaCRDGVRs, plus 3 other Paprika CRDs = 13 CRD informers per
	// cluster + 4 built-in protobuf informers = 17 informers/cluster = 1,700 real
	// client-go SharedInformers across 100 clusters!).
	extraCRDs := all10EmulatedCRDGVRs()[3:]

	cfg := DefaultConfig()
	cfg.MaxBytes = 48 << 20
	cfg.MaxRecords = 16384
	cfg.MaxTrackedEntities = 1024
	cfg.MaxLogTails = 16
	cfg.MaxCRDFullPromotions = 16
	cfg.SubscriberBuffer = 1024
	cfg.DisableMetrics = true

	eng := NewEngine(&cfg)
	defer eng.Close()

	// Install a CEL trigger watching Certificate failures BEFORE attaching 100
	// clusters so we directly measure real startup scaling (discovery + trigger sync).
	_, err := eng.RecordingTriggers().Upsert(&RecordingTriggerRule{
		ID:            "trig-cert-failed",
		Name:          "Certificate issuance failure",
		Expression:    `kind == "Certificate" && api_version == "cert-manager.io/v1" && status.phase == "Failed"`,
		Enabled:       true,
		Severity:      SeverityError,
		PreWindow:     60 * time.Second,
		PostWindow:    30 * time.Second,
		Cooldown:      5 * time.Second,
		SealImmediate: true,
	})
	require.NoError(t, err)

	runtime.GC()
	var memBefore runtime.MemStats
	runtime.ReadMemStats(&memBefore)
	goroutinesBefore := runtime.NumGoroutine()

	streamer := NewK8sStreamer(eng)
	ctx, cancel := context.WithCancel(context.Background())

	attachStart := time.Now()
	for _, cname := range clusterNames {
		err := streamer.AttachCluster(ctx, &ClusterSource{
			Name:       cname,
			RestConfig: emu.RestConfigFor(cname),
			ExtraCRDs:  extraCRDs,
		})
		require.NoError(t, err)
	}
	attachElapsed := time.Since(attachStart)

	// Wait for all 1,700 real client-go HTTP/2 watch streams to connect.
	expectedProto := numClusters * 4
	expectedCRDMeta := numClusters * (len(DefaultPaprikaCRDGVRs) + len(extraCRDs))
	expectedTotalWatches := int64(expectedProto + expectedCRDMeta)

	require.Eventually(t, func() bool {
		return emu.TotalActiveWatches() >= expectedTotalWatches
	}, 20*time.Second, 50*time.Millisecond,
		"expected >= %d real client-go watches across %d clusters, got %d",
		expectedTotalWatches, numClusters, emu.TotalActiveWatches())
	syncElapsed := time.Since(attachStart)

	statsAfterSync := eng.Stats()
	require.Equal(t, expectedProto, statsAfterSync.ProtobufWatchers)
	require.Equal(t, expectedCRDMeta, statsAfterSync.CRDMetadataWatchers)

	// Subscribe to critical OOMs and a specific CRD (`ScaledObject`).
	subCritical := eng.Subscribe(&Filter{MinSeverity: SeverityCritical}, 0, false, 10)
	defer subCritical.Close()
	subScaled := eng.Subscribe(&Filter{Kinds: map[string]bool{"ScaledObject": true}}, 0, false, 10)
	defer subScaled.Close()

	var criticalRecv, scaledRecv atomic.Int64
	stopDrain := make(chan struct{})
	var drainWG sync.WaitGroup
	startDrainSub(subCritical, &criticalRecv, stopDrain, &drainWG)
	startDrainSub(subScaled, &scaledRecv, stopDrain, &drainWG)

	// Emit realistic multi-cluster live Kubernetes stream burst over real HTTP/2
	// protobuf + PartialObjectMetadata watches across ALL 100 clusters and ALL 10 CRDs:
	// - 100 clusters × 20 routine Normal K8s Events (2,000 routine events -> suppressed at ingress!)
	// - 100 clusters × 1 Critical Pod OOMKill update (100 real protobuf Pod WatchEvents)
	// - 100 clusters × 10 CRDs metadata/status updates (1,000 real PartialObjectMetadata WatchEvents)
	// - 10 clusters × 1 Certificate failure (gen bump + status.phase == "Failed" -> triggers CEL Flight Recorder!)
	burstStart := time.Now()
	var wg sync.WaitGroup
	for i, cname := range clusterNames {
		wg.Add(1)
		go func(idx int, clusterName string) {
			defer wg.Done()
			now := metav1.NewTime(time.Now().UTC())

			// 1. 20 noisy routine Normal events (should be dropped at informer ingress!)
			for r := range 20 {
				emu.EmitEvent(clusterName, &corev1.Event{
					ObjectMeta: metav1.ObjectMeta{
						Name:      fmt.Sprintf("ev-routine-%02d", r),
						Namespace: "commerce",
					},
					InvolvedObject: corev1.ObjectReference{
						Kind: "Pod", Name: fmt.Sprintf("svc-commerce-00-%02d-7c8b9", r%4), Namespace: "commerce", APIVersion: "v1",
					},
					Type:          corev1.EventTypeNormal,
					Reason:        "Pulled",
					Message:       "Successfully pulled image",
					LastTimestamp: now,
				})
			}

			// 2. 1 Critical OOMKilled pod transition over protobuf watch
			emu.EmitPodUpdate(clusterName, buildRealisticPod(
				"payments",
				fmt.Sprintf("payments-worker-%03d", idx),
				"payments-worker",
				clusterName+"-node-00",
				"",
				false,
				4,
				"",
				"OOMKilled",
			))

			// 3. Emit updates across ALL 10 distinct CRDs (metadata-only RV bumps on
			//    unwatched steady CRDs, generation bump on ScaledObject & Certificate)
			for cIdx, spec := range fleetEmulated10CRDs {
				ns := "commerce"
				name := spec.Singular + "-00"
				gen := int64(1)
				phase := "Healthy"
				msg := "Reconciled steadily"

				switch spec.Kind {
				case "Certificate":
					if idx < 10 {
						gen = 2
						phase = "Failed"
						msg = "ACME HTTP-01 challenge failed: timeout"
					}
				case "ScaledObject":
					if idx < 25 {
						gen = 2
						phase = "Fallback"
						msg = "Prometheus scaler unavailable, using fallback replicas"
					}
				case "Cluster":
					// CNPG PostgreSQL Cluster failover on 5 clusters
					if idx < 5 {
						gen = 2
						phase = "Degraded"
						msg = "Primary PostgreSQL pod switching over"
					}
				default:
					// Routine status/rv refresh without generation bump (stays Tier-1 metadata!)
					_ = cIdx
				}
				u := buildEmulatedCRDObject(spec, ns, name, gen, "", phase, phase, msg)
				emu.UpsertCRD(clusterName, spec.GVR, u)
			}
		}(i, cname)
	}
	wg.Wait()

	// Wait for all 100 critical OOMKills and 10 Certificate CEL trigger hits to flow
	// completely through real client-go informers -> K8sStreamer -> Engine -> FlightRecorder.
	// The 100 OOMKill capsules alone satisfy the capsule count, so the
	// Certificate trigger's own hit count is waited on as well: the tenth
	// promotion can still be in flight when everything else has arrived.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.GreaterOrEqual(c, criticalRecv.Load(), int64(numClusters), "criticalRecv")
		assert.GreaterOrEqual(c, scaledRecv.Load(), int64(25), "scaledRecv")
		assert.GreaterOrEqual(c, len(eng.FlightRecorder().List(nil, 200)), 10, "capsules")
		assert.GreaterOrEqual(c, triggerHitCount(eng, "trig-cert-failed"), uint64(10), "certTriggerHits")
	}, 20*time.Second, 50*time.Millisecond)
	burstElapsed := time.Since(burstStart)

	close(stopDrain)
	drainWG.Wait()

	runtime.GC()
	var memPeak runtime.MemStats
	runtime.ReadMemStats(&memPeak)
	goroutinesPeak := runtime.NumGoroutine()

	dbg := eng.DebugSnapshot()
	stats := dbg.Stats
	capsules := eng.FlightRecorder().List(nil, 200)
	certTriggerHits := triggerHitCount(eng, "trig-cert-failed")

	t.Logf("=== 100 Clusters × 10 CRDs Real client-go Informer Profile ===")
	t.Logf("  Startup: attach=%v, allWatchesConnected=%v (%d watches across %d clusters)",
		attachElapsed.Round(time.Millisecond), syncElapsed.Round(time.Millisecond), emu.TotalActiveWatches(), numClusters)
	t.Logf("  Burst:   processed in %v | watchEventsSent=%d | protoWatch=%.1f KiB | metaWatch=%.1f KiB | dynJSON=%.1f KiB",
		burstElapsed.Round(time.Millisecond), emu.stats.WatchEventsSent.Load(),
		float64(emu.stats.ProtoWatchBytes.Load())/1024,
		float64(emu.stats.MetaWatchBytes.Load())/1024,
		float64(emu.stats.DynamicJSONBytes.Load())/1024)
	t.Logf("  Wire:    listReqs=%d | dynGetReqs=%d | discoveryReqs=%d | crdListReqs=%d",
		emu.stats.ListRequests.Load(), emu.stats.DynamicGetRequests.Load(),
		emu.stats.DiscoveryRequests.Load(), emu.stats.CRDListRequests.Load())
	t.Logf("  Engine:  buffered=%d/%d | used=%.2f MiB | filteredIngress=%d | govShed=%d | promoReconciles=%d | certTriggerHits=%d | capsules=%d",
		stats.BufferedRecords, stats.MaxRecords, float64(stats.UsedBytes)/(1<<20),
		stats.FilteredIngressCount, dbg.Governor.ShedTotal, streamer.FleetPromotionReconciles(),
		certTriggerHits, len(capsules))
	t.Logf("  Runtime: heapInuse=%.2f MiB (delta %+.2f MiB) | goroutines=%d -> %d (%.1f/cluster)",
		float64(memPeak.HeapInuse)/(1<<20),
		(float64(memPeak.HeapInuse)-float64(memBefore.HeapInuse))/(1<<20),
		goroutinesBefore, goroutinesPeak, float64(goroutinesPeak-goroutinesBefore)/float64(numClusters))
	t.Logf("  CRDCache: entries=%d/%d | hits=%d | misses=%d | hitRatio=%.2f%%",
		dbg.CRDCache.Entries, dbg.CRDCache.MaxEntries, dbg.CRDCache.Hits, dbg.CRDCache.Misses, dbg.CRDCache.HitRatio*100)

	// Verify invariants:
	require.GreaterOrEqual(t, stats.FilteredIngressCount, uint64(1500), "routine Normal K8s events must be suppressed at informer ingress")
	require.GreaterOrEqual(t, criticalRecv.Load(), int64(numClusters), "all 100 clusters' OOMKilled pods must stream over protobuf")
	require.GreaterOrEqual(t, certTriggerHits, uint64(10), "CEL Certificate trigger must fire on all 10 failed certificates via Tier-2 promotion")
	require.Greater(t, emu.stats.ProtoWatchBytes.Load(), int64(0), "built-ins must stream over real Kubernetes protobuf")
	require.Greater(t, emu.stats.MetaWatchBytes.Load(), int64(0), "CRDs must stream over real PartialObjectMetadata protobuf")
	require.LessOrEqual(t, stats.UsedBytes, stats.MaxBytes, "Horizon memory must stay strictly bounded")

	// Clean teardown & goroutine leak check!
	cancel()
	streamer.Close()
	emu.Close()

	require.Eventually(t, func() bool {
		runtime.GC()
		return runtime.NumGoroutine() <= goroutinesBefore+40
	}, 10*time.Second, 100*time.Millisecond,
		"expected goroutines to unwind after detaching 100 clusters (before=%d, now=%d)",
		goroutinesBefore, runtime.NumGoroutine())
}

// BenchmarkFleetScale_100Clusters10CRDs_RealInformerBurst profiles CPU, heap
// allocations, and mutex contention across 100 real HTTP/2 client-go clusters
// streaming built-in protobuf pods/events and 10 CRDs simultaneously.
func BenchmarkFleetScale_100Clusters10CRDs_RealInformerBurst(b *testing.B) {
	const numClusters = 100
	emu := newMultiClusterK8sEmulator(b, numClusters, fleetEmulated10CRDs)
	clusterNames := emu.ClusterNames()
	for _, cname := range clusterNames {
		emu.SeedClusterRealisticObjects(cname, 4, 2)
	}
	extraCRDs := all10EmulatedCRDGVRs()[3:]

	cfg := DefaultConfig()
	cfg.MaxBytes = 48 << 20
	cfg.MaxRecords = 16384
	cfg.DisableMetrics = true

	eng := NewEngine(&cfg)
	defer eng.Close()

	_, _ = eng.RecordingTriggers().Upsert(&RecordingTriggerRule{
		ID:            "bench-cert-trigger",
		Name:          "Cert failure",
		Expression:    `kind == "Certificate" && status.phase == "Failed"`,
		Enabled:       true,
		Severity:      SeverityError,
		Cooldown:      5 * time.Second,
		SealImmediate: true,
	})

	streamer := NewK8sStreamer(eng)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		streamer.Close()
	}()

	for _, cname := range clusterNames {
		if err := streamer.AttachCluster(ctx, &ClusterSource{
			Name:       cname,
			RestConfig: emu.RestConfigFor(cname),
			ExtraCRDs:  extraCRDs,
		}); err != nil {
			b.Fatalf("attach %s: %v", cname, err)
		}
	}

	expectedWatches := int64(numClusters * (4 + len(DefaultPaprikaCRDGVRs) + len(extraCRDs)))
	deadline := time.Now().Add(20 * time.Second)
	for emu.TotalActiveWatches() < expectedWatches && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for iter := range b.N {
		var wg sync.WaitGroup
		for cIdx, cname := range clusterNames {
			wg.Add(1)
			go func(idx int, clusterName string) {
				defer wg.Done()
				// 1 protobuf Pod update + 10 CRD metadata updates (2 with gen bump)
				emu.EmitPodUpdate(clusterName, buildRealisticPod(
					"commerce", fmt.Sprintf("api-%03d", idx), "api", clusterName+"-node-00",
					"", idx%5 != 0, int32(min(iter+1, 1000)), "", "", //nolint:gosec // bounded benchmark counter
				))
				for sIdx, spec := range fleetEmulated10CRDs {
					gen := int64(1)
					if sIdx < 2 {
						gen = int64(iter + 2)
					}
					emu.UpsertCRD(clusterName, spec.GVR, buildEmulatedCRDObject(
						spec, "commerce", spec.Singular+"-00",
						gen, "", "Healthy", "Healthy", "Updated",
					))
				}
			}(cIdx, cname)
		}
		wg.Wait()
	}
	b.StopTimer()
	b.ReportMetric(float64(emu.stats.WatchEventsSent.Load())/float64(max(b.N, 1)), "watch_events/op")
	b.ReportMetric(float64(emu.stats.DynamicGetRequests.Load())/float64(max(b.N, 1)), "dyn_gets/op")
	b.ReportMetric(float64(emu.stats.DiscoveryRequests.Load()), "disc_reqs")
}

// TestK8sStreamer_OnDemandSubscriptionAndClusterScopedTriggerCRDWatching
// verifies real client-go HTTP/2 informer behavior when operators select/filter
// specific CRDs in the stream or define cluster-scoped CRD recording triggers:
//  1. Unreferenced third-party CRDs open ZERO informers by default.
//  2. Filtering a stream by `cluster:fleet-003 kind:ScaledObject` attaches a
//     PartialObjectMetadata informer STRICTLY on fleet-003 (0 on sibling clusters).
//  3. Filtering `crd:Cluster@postgresql.cnpg.io/v1` disambiguates the Kind
//     collision against `clusters.paprika.io/v1` and streams CNPG Cluster updates.
//  4. Creating a cluster-scoped CEL trigger on `fleet-007` watching ExternalSecret
//     attaches the informer strictly on `fleet-007`, promotes full JSON status,
//     and seals a Flight Recorder capsule.
func lookupEmulatedSpec(t *testing.T, gvr schema.GroupVersionResource) emulatedCRDSpec {
	t.Helper()
	for _, s := range fleetEmulated10CRDs {
		if s.GVR == gvr {
			return s
		}
	}
	t.Fatalf("emulated spec not found for %v", gvr)
	return emulatedCRDSpec{}
}

func assertOnlyClusterWatchesGVR(t *testing.T, emu *multiClusterK8sEmulator, clusterNames []string, targetCluster string, gvr schema.GroupVersionResource) {
	t.Helper()
	require.Eventually(t, func() bool {
		return emu.ActiveWatcherCountFor(targetCluster, gvr) >= 1
	}, 5*time.Second, 25*time.Millisecond, "watch for %s must attach on %s", gvr.Resource, targetCluster)
	for _, cname := range clusterNames {
		if cname != targetCluster {
			require.Equal(t, 0, emu.ActiveWatcherCountFor(cname, gvr),
				"cluster-scoped %s watch must NOT attach on %s", gvr.Resource, cname)
		}
	}
}

func TestK8sStreamer_OnDemandSubscriptionAndClusterScopedTriggerCRDWatching(t *testing.T) {
	const numClusters = 12
	emu := newMultiClusterK8sEmulator(t, numClusters, fleetEmulated10CRDs)
	clusterNames := emu.ClusterNames()
	for _, cname := range clusterNames {
		emu.SeedClusterRealisticObjects(cname, 2, 1)
	}

	cfg := DefaultConfig()
	cfg.DisableMetrics = true
	eng := NewEngine(&cfg)
	defer eng.Close()

	streamer := NewK8sStreamer(eng)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		streamer.Close()
	}()

	for _, cname := range clusterNames {
		require.NoError(t, streamer.AttachCluster(ctx, &ClusterSource{
			Name:       cname,
			RestConfig: emu.RestConfigFor(cname),
		}))
	}

	scaledGVR := schema.GroupVersionResource{Group: "keda.sh", Version: "v1alpha1", Resource: "scaledobjects"}
	cnpgGVR := schema.GroupVersionResource{Group: "postgresql.cnpg.io", Version: "v1", Resource: "clusters"}
	extSecretGVR := schema.GroupVersionResource{Group: "external-secrets.io", Version: "v1beta1", Resource: "externalsecrets"}

	// 1. Third-party CRDs have ZERO active watches before any subscription or trigger selects them.
	for _, cname := range clusterNames {
		require.Equal(t, 0, emu.ActiveWatcherCountFor(cname, scaledGVR))
		require.Equal(t, 0, emu.ActiveWatcherCountFor(cname, cnpgGVR))
		require.Equal(t, 0, emu.ActiveWatcherCountFor(cname, extSecretGVR))
	}

	// 2. Operator filters the live stream to ScaledObject strictly on fleet-003.
	subScaled := eng.Subscribe(&Filter{
		Clusters: map[string]bool{"fleet-003": true},
		Kinds:    map[string]bool{"ScaledObject": true},
	}, 0, false, 20)
	defer subScaled.Close()

	assertOnlyClusterWatchesGVR(t, emu, clusterNames, "fleet-003", scaledGVR)
	emu.UpsertCRD("fleet-003", scaledGVR, buildEmulatedCRDObject(
		lookupEmulatedSpec(t, scaledGVR), "commerce", "scaledobject-00", 2, "", "Fallback", "Degraded", "KEDA fallback active",
	))
	rec := awaitSubscriptionRecord(t, subScaled)
	require.Equal(t, "fleet-003", rec.Entity.Cluster)
	require.Equal(t, "ScaledObject", rec.Entity.Kind)
	require.Equal(t, "keda.sh/v1alpha1", rec.Entity.APIVersion)

	// 3. Operator filters CNPG Cluster by Kind@apiVersion (disambiguating from clusters.paprika.io/v1).
	subCNPG := eng.Subscribe(&Filter{
		Clusters: map[string]bool{"fleet-005": true},
		Search:   "crd:Cluster@postgresql.cnpg.io/v1",
	}, 0, false, 20)
	defer subCNPG.Close()

	assertOnlyClusterWatchesGVR(t, emu, clusterNames, "fleet-005", cnpgGVR)
	emu.UpsertCRD("fleet-005", cnpgGVR, buildEmulatedCRDObject(
		lookupEmulatedSpec(t, cnpgGVR), "data", "pg-main", 3, "", "Failing over", "Degraded", "Promoting replica pg-main-2",
	))
	recCNPG := awaitSubscriptionRecord(t, subCNPG)
	require.Equal(t, "fleet-005", recCNPG.Entity.Cluster)
	require.Equal(t, "Cluster", recCNPG.Entity.Kind)
	require.Equal(t, "postgresql.cnpg.io/v1", recCNPG.Entity.APIVersion)

	// Verify Query DSL api_version / group / crd filtering accurately isolates CNPG vs KEDA.
	snapCNPG := eng.Snapshot(&Filter{Search: "api_version:postgresql.cnpg.io/v1"}, 50)
	require.NotEmpty(t, snapCNPG.Records)
	require.Equal(t, "postgresql.cnpg.io/v1", snapCNPG.Records[0].Entity.APIVersion)
	snapKEDA := eng.Snapshot(&Filter{Search: "group:keda.sh"}, 50)
	require.NotEmpty(t, snapKEDA.Records)
	require.Equal(t, "ScaledObject", snapKEDA.Records[0].Entity.Kind)

	// 4. Cluster-scoped CEL recording trigger watching ExternalSecret strictly on fleet-007.
	trig, err := eng.RecordingTriggers().Upsert(&RecordingTriggerRule{
		ID:            "trig-fleet007-extsecret",
		Name:          "ExternalSecret sync failure on fleet-007",
		Expression:    `kind == "ExternalSecret" && api_version == "external-secrets.io/v1beta1" && status.phase == "SecretSyncedError"`,
		Cluster:       "fleet-007",
		Enabled:       true,
		Severity:      SeverityError,
		SealImmediate: true,
	})
	require.NoError(t, err)

	assertOnlyClusterWatchesGVR(t, emu, clusterNames, "fleet-007", extSecretGVR)
	emu.UpsertCRD("fleet-007", extSecretGVR, buildEmulatedCRDObject(
		lookupEmulatedSpec(t, extSecretGVR), "payments", "externalsecret-00", 1, "", "SecretSyncedError", "Failed", "Vault token expired",
	))
	require.Eventually(t, func() bool {
		cur, ok := eng.RecordingTriggers().Get(trig.ID)
		return ok && cur.HitCount >= 1 && cur.LastCapsuleID != ""
	}, 5*time.Second, 25*time.Millisecond, "cluster-scoped ExternalSecret CEL trigger must fire and seal capsule")

	stats := eng.Stats()
	require.Contains(t, stats.ObservedKinds, "ScaledObject")
	require.Contains(t, stats.ObservedKinds, "ExternalSecret")
}

func awaitSubscriptionRecord(t *testing.T, sub *Subscription) Record {
	t.Helper()
	select {
	case rec := <-sub.Records:
		return rec
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for live CRD record on subscription")
		return Record{}
	}
}
