package stream

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func makeTestCapsule(id, cluster, ns, app string, ts time.Time, payloadRepeat int) *IncidentCapsule {
	recs := make([]Record, 0, payloadRepeat)
	for i := range payloadRepeat {
		recs = append(recs, Record{
			Sequence:  uint64(i + 1),
			ID:        fmt.Sprintf("%s-rec-%d", id, i),
			Timestamp: ts.Add(time.Duration(i) * time.Second),
			Signal:    SignalLog,
			Severity:  SeverityError,
			Entity:    EntityKey{Cluster: cluster, Namespace: ns, Application: app, Kind: "Pod", Name: app + "-0"},
			Source:    "k8s/pod-logs",
			Summary:   fmt.Sprintf("ERROR upstream timeout #%d on %s/%s", i, ns, app),
			Body:      strings.Repeat("stack-frame-checkout-payment-grpc-deadline-exceeded ", 4),
		})
	}
	return &IncidentCapsule{
		Summary: IncidentCapsuleSummary{
			ID:            id,
			Status:        CapsuleSealed,
			TriggerKind:   TriggerAnomaly,
			TriggerReason: "OOMKilled",
			Title:         "Incident on " + app,
			Severity:      SeverityCritical,
			Entity:        EntityKey{Cluster: cluster, Namespace: ns, Application: app},
			TriggeredAt:   ts,
			SealedAt:      ts.Add(time.Minute),
			WindowStart:   ts.Add(-time.Minute),
			WindowEnd:     ts.Add(time.Minute),
			RecordCount:   len(recs),
		},
		Records: recs,
	}
}

func TestPersistentCapsuleStore_DiskLRUEvictionPinningAndRestartReload(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	var evictedIDs []string
	var evictMu sync.Mutex
	store, err := NewPersistentCapsuleStore(&PersistentStoreConfig{
		Dir:          dir,
		MaxDiskBytes: 6 << 10, // 6 KiB tight disk cap forces continuous LRU byte eviction!
		MaxCapsules:  4,
		MaxAge:       2 * time.Hour,
		Now:          getNow,
		OnEvict: func(sum IncidentCapsuleSummary, _ string) {
			evictMu.Lock()
			evictedIDs = append(evictedIDs, sum.ID)
			evictMu.Unlock()
		},
	})
	require.NoError(t, err)

	// Write 3 capsules (~800-1200B compressed each).
	for i := 1; i <= 3; i++ {
		sum, putErr := store.Put(makeTestCapsule(fmt.Sprintf("cap-%d", i), "prod-eu", "commerce", fmt.Sprintf("svc-%d", i), getNow().Add(time.Duration(i)*time.Minute), 12))
		require.NoError(t, putErr)
		require.Greater(t, sum.UncompressedBytes, sum.CompressedBytes, "gzip compression must shrink capsule size")
	}

	// Read cap-1 to promote it to MRU, and pin cap-1 so it survives LRU eviction.
	got1, ok, err := store.Get("cap-1")
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, got1.Records, 12)
	_, ok, err = store.SetPinned("cap-1", true)
	require.NoError(t, err)
	require.True(t, ok)

	// Write 10 more capsules -> must continuously evict unpinned LRU entries on disk
	// while keeping cap-1 intact and staying <= MaxCapsules & <= MaxDiskBytes!
	for i := 4; i <= 13; i++ {
		_, putErr := store.Put(makeTestCapsule(fmt.Sprintf("cap-%d", i), "prod-eu", "commerce", fmt.Sprintf("svc-%d", i), getNow().Add(time.Duration(i)*time.Minute), 12))
		require.NoError(t, putErr)
		st := store.Stats()
		require.LessOrEqual(t, st.StoredCapsules, 4, "stored capsules must never exceed MaxCapsules")
		require.LessOrEqual(t, st.UsedDiskBytes, int64(6<<10), "disk bytes must never exceed MaxDiskBytes")
	}

	st := store.Stats()
	require.True(t, st.Persistent)
	require.Greater(t, st.EvictedCount, uint64(8))
	require.Greater(t, st.CompressionRatio, 2.0, "expected strong gzip compression ratio on telemetry JSON")

	// Pinned cap-1 must still be readable; unpinned cap-2 must have been evicted!
	_, ok1, err := store.Get("cap-1")
	require.NoError(t, err)
	require.True(t, ok1, "pinned cap-1 must survive continuous LRU eviction")
	_, ok2, err := store.Get("cap-2")
	require.NoError(t, err)
	require.False(t, ok2, "unpinned LRU cap-2 must have been evicted")

	// Verify actual files on disk match StoredCapsules 1:1.
	files, err := os.ReadDir(filepath.Join(dir, capsulesSubdirName))
	require.NoError(t, err)
	require.Len(t, files, st.StoredCapsules)

	// Plant an orphan file and simulate process restart by reopening store from dir!
	orphanPath := filepath.Join(dir, capsulesSubdirName, "cap-orphan.cap.gz")
	require.NoError(t, os.WriteFile(orphanPath, []byte("orphan"), 0o600))

	reloaded, err := NewPersistentCapsuleStore(&PersistentStoreConfig{
		Dir:          dir,
		MaxDiskBytes: 6 << 10,
		MaxCapsules:  4,
		MaxAge:       2 * time.Hour,
		Now:          getNow,
	})
	require.NoError(t, err)
	require.Equal(t, st.StoredCapsules, reloaded.Stats().StoredCapsules, "reloaded store must preserve exact capsule count")
	_, statErr := os.Stat(orphanPath)
	require.True(t, os.IsNotExist(statErr), "startup reload must prune orphan capsule files")

	// Verify reloaded cap-1 decodes cleanly from disk and remains pinned.
	reloadedCap1, found, err := reloaded.Get("cap-1")
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, reloadedCap1.Summary.Pinned)
	require.Len(t, reloadedCap1.Records, 12)
	require.GreaterOrEqual(t, reloaded.Stats().DiskReads, uint64(1))

	// Advance past MaxAge -> SweepExpired evicts unpinned capsules while preserving pinned cap-1.
	advance(4 * time.Hour)
	swept := reloaded.SweepExpired()
	require.GreaterOrEqual(t, swept, 1)
	require.Equal(t, 1, reloaded.Stats().StoredCapsules, "only pinned cap-1 should remain after TTL expiration")
}

func TestFlightRecorder_AnomalyAndAppFailureTriggersPrePostAndCausal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	eng := NewEngine(&Config{
		DisableMetrics: true,
		MaxRecords:     128,
		FlightRecorder: FlightRecorderConfig{
			Dir:               dir,
			MaxDiskBytes:      2 << 20,
			MaxCapsules:       32,
			PreTriggerWindow:  90 * time.Second,
			PostTriggerWindow: 60 * time.Second,
		},
		Now: getNow,
	})
	defer eng.Close()

	checkout := EntityKey{
		Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api",
		Kind: "Pod", Name: "checkout-api-6d8f-x1p2", Pod: "checkout-api-6d8f-x1p2",
	}

	// 1. Seed a Rollout change 60s before the incident + pre-trigger context in Horizon.
	eng.Ingest(&Record{
		Timestamp: getNow(), Signal: SignalRollout, Severity: SeverityInfo,
		Entity: checkout, Source: "k8s/crd-full/rollouts", WireEncoding: WireCRDFullJSON,
		Summary: "Rollout commerce/checkout-api promoted canary to 50% (rev-88)",
		Labels:  map[string]string{"revision": "rev-88"},
	})
	advance(30 * time.Second)
	eng.Ingest(&Record{
		Timestamp: getNow(), Signal: SignalTrace, Severity: SeverityWarning,
		Entity: checkout, Source: "tempo",
		Summary: "Slow trace POST /v1/checkout (820ms)", TraceID: "trace-deadbeef01", SpanDurationMs: 820,
	})
	eng.Ingest(&Record{
		Timestamp: getNow(), Signal: SignalLog, Severity: SeverityInfo,
		Entity: checkout, Source: "k8s/pod-logs",
		Summary: "pre-crash connection pool at 90% utilization", TraceID: "trace-deadbeef01",
	})

	// 2. Trigger automatic Black-Box capture via Critical OOMKill anomaly!
	advance(30 * time.Second)
	_, anom := eng.Ingest(&Record{
		Timestamp: getNow(), Signal: SignalK8sEvent, Severity: SeverityCritical,
		Entity: checkout, Source: "k8s/events", WireEncoding: WireK8sProtobuf,
		Summary: "[OOMKilled] Pod/checkout-api-6d8f-x1p2 killed (exit code 137)",
		Labels:  map[string]string{"reason": "OOMKilled"},
	})
	require.NotNil(t, anom)
	require.True(t, eng.FlightRecorder().IsCapturing(&checkout), "critical anomaly must open active lossless capture")

	// Verify entity was automatically elevated to FocusHot in AttentionController.
	tier, _ := eng.Attention().EntityTier(&checkout)
	require.GreaterOrEqual(t, tier, FocusHot)

	// 3. Emit post-trigger Info logs & shared-TraceID downstream error while capturing
	//    (must bypass governor shedding and attach to the active capsule!).
	advance(5 * time.Second)
	eng.Ingest(&Record{
		Timestamp: getNow(), Signal: SignalLog, Severity: SeverityError,
		Entity: checkout, Source: "k8s/pod-logs",
		Summary: "ERROR panic: out of memory allocating 64MB buffer req=987654",
		TraceID: "trace-deadbeef01",
	})
	eng.Ingest(&Record{
		Timestamp: getNow(), Signal: SignalLog, Severity: SeverityError,
		Entity:  EntityKey{Cluster: "prod-eu", Namespace: "payments", Application: "payments-gateway"},
		Source:  "k8s/pod-logs",
		Summary: "downstream payments-gateway received RST_STREAM from checkout-api",
		TraceID: "trace-deadbeef01",
	})

	// Seal the capsule and inspect full forensic contents!
	caps := eng.FlightRecorder().List(nil, 10)
	require.Len(t, caps, 1)
	require.Equal(t, CapsuleCapturing, caps[0].Status)

	sealedSum, ok := eng.FlightRecorder().Seal(caps[0].ID)
	require.True(t, ok)
	require.Equal(t, CapsuleSealed, sealedSum.Status)
	require.False(t, eng.FlightRecorder().IsCapturing(&checkout))

	full, found, err := eng.FlightRecorder().Get(sealedSum.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.GreaterOrEqual(t, full.Summary.PreTriggerCount, 3, "must freeze pre-trigger rollout, trace, and log")
	require.GreaterOrEqual(t, full.Summary.PostTriggerCount, 2, "must capture post-trigger panic & downstream shared-trace log")
	require.Contains(t, full.Summary.TraceIDs, "trace-deadbeef01")
	require.NotEmpty(t, full.Summary.SuspectChanges, "must rank recent Rollout rev-88 as suspect change")
	require.Equal(t, "rev-88", full.Summary.SuspectChanges[0].Revision)
	require.NotEmpty(t, full.CausalEdges)
	require.NotEmpty(t, full.NovelLogTemplates)
	require.NotEmpty(t, full.Summary.Brief)

	// 4. Test Top-Level Application Failure Trigger (NotifyApplicationHealth)!
	billing := EntityKey{Cluster: "prod-us", Namespace: "finance", Application: "billing-app", Kind: "Application", Name: "billing-app"}
	appCap, triggered := eng.NotifyApplicationHealth(&billing, "Degraded", "Degraded", "SyncFailed", "Deployment rollout stalled with 0/3 ready")
	require.True(t, triggered, "top-level Application degradation must trigger Flight Recorder capture")
	require.Equal(t, TriggerAppFailure, appCap.TriggerKind)
	require.True(t, eng.FlightRecorder().IsCapturing(&billing))
}

func TestContagionTracker_CrossClusterSpreadAndCapsuleLinking(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	eng := NewEngine(&Config{
		DisableMetrics: true,
		Now:            func() time.Time { return now },
	})
	defer eng.Close()

	clusters := []string{"staging-apac", "prod-eu-west", "prod-us-east"}
	for i, cl := range clusters {
		ts := now.Add(time.Duration(i*30) * time.Second)
		eng.Ingest(&Record{
			Timestamp: ts, Signal: SignalK8sEvent, Severity: SeverityCritical,
			Entity: EntityKey{
				Cluster: cl, Namespace: "commerce", Application: "checkout-api",
				Kind: "Pod", Name: "checkout-api-6d8f-0",
			},
			Source: "k8s/events", WireEncoding: WireK8sProtobuf,
			Summary: "[OOMKilled] container checkout killed (exit code 137)",
			Labels:  map[string]string{"reason": "OOMKilled"},
		})
	}

	contagions := eng.Contagion().Active()
	require.Len(t, contagions, 1, "identical OOMKilled signature across 3 clusters must produce 1 ContagionAlert")
	c := contagions[0]
	require.Len(t, c.AffectedClusters, 3)
	require.Equal(t, "staging-apac", c.AffectedClusters[0].Cluster, "patient zero cluster must be ordered first")
	require.Equal(t, "prod-eu-west", c.AffectedClusters[1].Cluster)
	require.Equal(t, "prod-us-east", c.AffectedClusters[2].Cluster)
	require.Greater(t, c.SpreadVelocityPerMin, 0.0)
	require.GreaterOrEqual(t, len(c.CapsuleIDs), 2, "Flight Recorder capsules must be linked onto the ContagionAlert")
}

func TestFlightRecorder_OTelCapsuleMetricsExport(t *testing.T) {
	t.Parallel()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()

	eng := NewEngine(&Config{
		Meter: mp.Meter("paprika"),
		FlightRecorder: FlightRecorderConfig{
			Dir:          t.TempDir(),
			MaxDiskBytes: 2 << 20,
			MaxCapsules:  2, // force eviction on 3rd capsule
		},
	})
	defer eng.Close()

	for i := range 4 {
		_, err := eng.TriggerCapture(&CaptureTriggerRequest{
			TriggerKind:   TriggerManual,
			TriggerReason: fmt.Sprintf("manual test #%d", i),
			Entity:        EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: fmt.Sprintf("svc-%d", i)},
			Severity:      SeverityError,
			SealImmediate: true,
		})
		require.NoError(t, err)
	}

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	names := make(map[string]bool)
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			names[m.Name] = true
		}
	}
	require.True(t, names["paprika.stream.capsules.stored"])
	require.True(t, names["paprika.stream.capsules.evicted"])
	require.True(t, names["paprika.stream.disk.usage"])
}

func TestTruncateTextAndCapsuleBrief_AlwaysValidUTF8(t *testing.T) {
	// Multi-byte UTF-8 punctuation (em-dash —, ellipsis …, sigma σ, multiply ×)
	// placed around byte 72 (formatCapsuleBrief cut point) and arbitrary invalid
	// binary log bytes must never yield invalid UTF-8 that breaks proto.Marshal.
	tricky := "Rollout commerce/checkout-api paused at canary 25% (rev-42) — error budget — 4.5σ × 3…"
	for cut := range len(tricky) + 2 {
		out := truncateText(tricky, cut)
		require.True(t, utf8.ValidString(out), "truncateText at cut=%d produced invalid UTF-8: %q", cut, out)
		pref := truncateUTF8Prefix(tricky, cut)
		require.True(t, utf8.ValidString(pref), "truncateUTF8Prefix at cut=%d produced invalid UTF-8: %q", cut, pref)
		require.LessOrEqual(t, len(pref), cut)
	}

	rawBinary := "2026-12-17T08:00:00Z ERROR crash \xff\xfe\xfd tail — end"
	rec := parseLogLine(rawBinary, &EntityKey{Cluster: "local", Namespace: "commerce", Application: "checkout-api", Pod: "p1"}, time.Now().UTC())
	require.True(t, utf8.ValidString(rec.Summary))
	require.True(t, utf8.ValidString(rec.Body))

	// Regression: exact boundary where em-dash straddles byte 72 in formatCapsuleBrief.
	pad := strings.Repeat("a", 71) + "— trailing text"
	brief := formatCapsuleBrief(&IncidentCapsuleSummary{
		Severity: SeverityCritical,
		Title:    "CrashLoopBackOff",
		Entity:   EntityKey{Cluster: "local-k8s", Namespace: "commerce", Application: "checkout-api"},
		SuspectChanges: []SuspectChange{
			{Kind: "Rollout", Confidence: 0.9, LeadSeconds: 12, Summary: pad},
		},
	}, []NovelLogSignature{{Sample: pad, Count: 3}}, nil, time.Now().UTC())
	require.True(t, utf8.ValidString(brief), "capsule brief must always be valid UTF-8: %q", brief)
}
