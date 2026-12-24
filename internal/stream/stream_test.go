package stream

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"
)

func TestHorizonBoundedMemoryCompactionAndCursorResync(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 4, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	h := NewHorizon(&Config{
		MaxBytes:           16 << 10,
		MaxRecords:         60,
		HotWindow:          5 * time.Minute,
		MinHotWindow:       30 * time.Second,
		MaxHotWindow:       30 * time.Minute,
		WarmWindow:         30 * time.Minute,
		HighWatermarkRatio: 0.70,
		Now:                clock,
	})

	crit := h.Append(&Record{
		Timestamp:   clock(),
		Signal:      SignalAnomaly,
		Severity:    SeverityCritical,
		Entity:      EntityKey{Cluster: "prod", Namespace: "commerce", Application: "checkout-api"},
		Summary:     "Critical OOMKill on checkout-api",
		Fingerprint: "crit-oom",
	})

	for i := range 120 {
		if i == 25 {
			advance(6 * time.Minute)
		}
		h.Append(&Record{
			Timestamp:   clock(),
			Signal:      SignalLog,
			Severity:    SeverityInfo,
			Entity:      EntityKey{Cluster: "prod", Namespace: "commerce", Application: "catalog"},
			Source:      "k8s/pod-logs",
			Summary:     fmt.Sprintf("healthcheck ok #%d", i),
			Body:        "GET /healthz 200 OK payload-padding-to-exercise-byte-budget-cleanly",
			Fingerprint: "info-healthz",
		})
	}

	stats := h.Stats()
	require.LessOrEqual(t, stats.UsedBytes, stats.MaxBytes, "used bytes must never exceed hard MaxBytes")
	require.LessOrEqual(t, stats.BufferedRecords, stats.MaxRecords, "record count must never exceed MaxRecords")
	require.Greater(t, stats.CoalescedCount+stats.EvictedCount, uint64(0), "pressure must compact or evict records")
	require.Less(t, stats.HotWindow, 5*time.Minute, "high memory pressure should tighten effective hot window")

	snap, latest, oldest := h.Snapshot(nil, 100)
	require.Equal(t, uint64(121), latest)
	foundCrit := false
	for i := range snap {
		if snap[i].Sequence == crit.Sequence {
			foundCrit = true
		}
	}
	require.True(t, foundCrit, "critical anomaly record must be protected ahead of Info churn")

	if oldest > 2 {
		rep := h.ReplaySince(1, nil, 50)
		require.True(t, rep.ResyncRequired, "stale cursor behind oldest watermark must require resync")
	}
	repAhead := h.ReplaySince(latest+50, nil, 50)
	require.True(t, repAhead.ResyncRequired)

	require.Equal(t, 30*time.Second, h.SetHotWindow(5*time.Second))
	require.Equal(t, 30*time.Minute, h.SetHotWindow(2*time.Hour))
}

func TestAttentionControllerScoringHysteresisPinsAndBudgets(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 4, 0, 0, 0, time.UTC)
	ctrl := NewAttentionController(&Config{
		HalfLife:             60 * time.Second,
		MaxLogTails:          2,
		MaxCRDFullPromotions: 1,
		MaxTrackedEntities:   16,
		Now:                  func() time.Time { return now },
	})

	checkout := EntityKey{Cluster: "prod", Namespace: "commerce", Application: "checkout-api"}
	billing := EntityKey{Cluster: "prod", Namespace: "finance", Application: "billing-svc"}
	quiet := EntityKey{Cluster: "prod", Namespace: "infra", Application: "dns-cache"}

	ctrl.Observe(&Record{Timestamp: now, Signal: SignalK8sEvent, Severity: SeverityError, Entity: checkout, Summary: "BackOff restarting container"})
	ctrl.Observe(&Record{Timestamp: now, Signal: SignalLog, Severity: SeverityError, Entity: checkout, Summary: "503 upstream timeout"})
	ctrl.Observe(&Record{Timestamp: now, Signal: SignalLog, Severity: SeverityInfo, Entity: quiet, Summary: "ok"})

	plan := ctrl.Plan(now)
	require.Equal(t, 1, plan.HotCount)
	require.Equal(t, FocusHot, plan.Targets[0].Tier)
	require.Equal(t, checkout.FocusKey(), plan.Targets[0].Key)
	require.Equal(t, 5*time.Second, ctrl.TelemetryCadence(&checkout))
	require.Equal(t, 60*time.Second, ctrl.TelemetryCadence(&quiet))

	now = now.Add(60 * time.Second)
	plan = ctrl.Plan(now)
	require.Equal(t, FocusHot, plan.Targets[0].Tier, "hysteresis must keep Hot above demotion threshold 12")

	now = now.Add(120 * time.Second)
	plan = ctrl.Plan(now)
	require.Equal(t, FocusWarm, plan.Targets[0].Tier)
	require.Equal(t, 20*time.Second, ctrl.TelemetryCadence(&checkout))

	ctrl.SetPin("prod", "finance", "billing-svc", true)
	ctrl.Observe(&Record{Timestamp: now, Signal: SignalAnomaly, Severity: SeverityCritical, Entity: checkout, Summary: "OOMKilled"})
	ctrl.Observe(&Record{Timestamp: now, Signal: SignalAnomaly, Severity: SeverityCritical, Entity: quiet, Summary: "Node pressure"})

	plan = ctrl.Plan(now)
	require.Equal(t, billing.FocusKey(), plan.Targets[0].Key)
	require.True(t, plan.Targets[0].Pinned)
	require.Len(t, plan.LogTailTargets, 2, "must enforce MaxLogTails=2 budget")
	require.Len(t, plan.CRDFullPromotions, 1, "must enforce MaxCRDFullPromotions=1 budget")
	require.Equal(t, billing.FocusKey(), plan.CRDFullPromotions[0].Key)
}

func TestDetectorMultiSignalCorrelationMetricsLogsTracesAndDrilldowns(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 4, 0, 0, 0, time.UTC)
	clock := newTestClock(now)
	eng := NewEngine(&Config{Now: clock.Now})
	defer eng.Close()
	eng.RegisterDashboardHint("checkout-api", "checkout-api-overview")

	entity := EntityKey{
		Cluster:     "sfh-prod",
		Namespace:   "commerce",
		Application: "checkout-api",
		Kind:        "Pod",
		Name:        "checkout-api-canary-7c9f-x8q1",
		Pod:         "checkout-api-canary-7c9f-x8q1",
		Container:   "checkout",
	}

	eng.Ingest(&Record{
		Timestamp:    now,
		Signal:       SignalRollout,
		Severity:     SeverityInfo,
		Entity:       entity,
		Source:       "k8s/crd-full/rollouts",
		WireEncoding: WireCRDFullJSON,
		Summary:      "Canary weight advanced to 25% on rev-42",
		Labels:       map[string]string{"revision": "rev-42"},
	})
	now = clock.Advance(2 * time.Minute)

	for i := range 6 {
		eng.Ingest(&Record{
			Timestamp: now.Add(time.Duration(i) * time.Second),
			Signal:    SignalMetric,
			Severity:  SeverityInfo,
			Entity:    entity,
			Source:    "prometheus",
			Summary:   "error rate normal",
			Metric:    &MetricReading{MetricName: "http_5xx_ratio", Value: 0.4 + float64(i%2)*0.05, Unit: "%"},
		})
	}
	// Tiny steady-state jitter must not trigger a false-positive z-score anomaly.
	_, jitterAnom := eng.Ingest(&Record{
		Timestamp: now.Add(7 * time.Second),
		Signal:    SignalMetric,
		Severity:  SeverityInfo,
		Entity:    entity,
		Source:    "prometheus",
		Summary:   "error rate tiny jitter",
		Metric:    &MetricReading{MetricName: "http_5xx_ratio", Value: 0.48, Unit: "%"},
	})
	require.Nil(t, jitterAnom, "tiny steady-state jitter must not surface a false-positive anomaly")
	now = clock.Advance(10 * time.Second)
	_, anom1 := eng.Ingest(&Record{
		Timestamp: now,
		Signal:    SignalMetric,
		Severity:  SeverityWarning,
		Entity:    entity,
		Source:    "prometheus",
		Summary:   "http_5xx_ratio spike",
		Metric:    &MetricReading{MetricName: "http_5xx_ratio", Value: 14.8, Unit: "%"},
	})
	require.NotNil(t, anom1, "z-score metric spike should surface anomaly")
	require.Equal(t, "metric_zscore_spike", anom1.Detector)
	require.Contains(t, anom1.CausalityHint, "rev-42")

	for i := range 3 {
		eng.Ingest(&Record{
			Timestamp: now.Add(time.Duration(i) * time.Second),
			Signal:    SignalLog,
			Severity:  SeverityError,
			Entity:    entity,
			Source:    "k8s/pod-logs",
			Summary:   "ERROR 503 downstream stripe timeout trace_id=abcdef0123456789",
			TraceID:   "abcdef0123456789",
		})
	}
	_, anomTrace := eng.Ingest(&Record{
		Timestamp:      now.Add(5 * time.Second),
		Signal:         SignalTrace,
		Severity:       SeverityError,
		Entity:         entity,
		Source:         "tempo",
		Summary:        "POST /v1/checkout 503 (1480ms)",
		TraceID:        "abcdef0123456789",
		SpanDurationMs: 1480,
	})
	require.NotNil(t, anomTrace)
	require.Equal(t, anom1.ID, anomTrace.ID)
	require.Equal(t, "correlated_incident", anomTrace.Detector)

	_, anomOOM := eng.Ingest(&Record{
		Timestamp:    now.Add(8 * time.Second),
		Signal:       SignalK8sEvent,
		Severity:     SeverityCritical,
		Entity:       entity,
		Source:       "k8s/events",
		WireEncoding: WireK8sProtobuf,
		Summary:      "[OOMKilled] Pod/checkout-api-canary-7c9f-x8q1 container killed (exit code 137)",
		Labels:       map[string]string{"reason": "OOMKilled"},
	})
	require.NotNil(t, anomOOM)
	require.Equal(t, anom1.ID, anomOOM.ID)
	require.Equal(t, SeverityCritical, anomOOM.Severity)
	require.GreaterOrEqual(t, len(anomOOM.AffectedSignals), 4)
	require.Greater(t, anomOOM.Confidence, 0.90)

	kinds := map[DrilldownKind]string{}
	for _, link := range anomOOM.Drilldowns {
		kinds[link.Kind] = link.Href
	}
	require.Contains(t, kinds[DrilldownDashboard], "dashboard=checkout-api-overview")
	require.Contains(t, kinds[DrilldownApplication], "namespace=commerce")
	require.Contains(t, kinds[DrilldownApplication], "name=checkout-api")
	require.Contains(t, kinds[DrilldownLogs], "tab=resources")
	require.Contains(t, kinds[DrilldownAlerts], "panel=alerts")
	require.Contains(t, kinds[DrilldownEvents], "panel=events")

	acked, ok := eng.AcknowledgeAnomaly(anomOOM.ID, false)
	require.True(t, ok)
	require.Equal(t, AnomalyAcknowledged, acked.Status)

	resolved, ok := eng.AcknowledgeAnomaly(anomOOM.ID, true)
	require.True(t, ok)
	require.Equal(t, AnomalyResolved, resolved.Status)
}

func TestK8sStreamerProtobufAndCRDMetadataPromotion(t *testing.T) {
	t.Parallel()
	eng := NewEngine(nil)
	defer eng.Close()
	streamer := NewK8sStreamer(eng)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	typedClient := k8sfake.NewClientset()
	metaScheme := metadatafake.NewTestScheme()
	_ = metav1.AddMetaToScheme(metaScheme)
	metaClient := metadatafake.NewSimpleMetadataClient(metaScheme)

	appGVR := schema.GroupVersionResource{Group: "pipelines.paprika.io", Version: "v1", Resource: "applications"}
	dynScheme := runtime.NewScheme()
	dynClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(dynScheme, map[schema.GroupVersionResource]string{
		appGVR: "ApplicationList",
	}, &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "pipelines.paprika.io/v1",
			"kind":       "Application",
			"metadata": map[string]any{
				"name":       "checkout-api",
				"namespace":  "commerce",
				"generation": int64(4),
			},
			"status": map[string]any{
				"phase":   "Degraded",
				"health":  "Degraded",
				"message": "Canary error budget burn exceeded",
			},
		},
	})

	runner := &clusterRunner{
		source: ClusterSource{
			Name:     "omega-vke",
			Typed:    typedClient,
			Metadata: metaClient,
			Dynamic:  dynClient,
		},
	}
	runner.seeded.Store(true)
	initPromo := make(map[string]bool)
	runner.crdPromoted.Store(&initPromo)

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout-api-6d9a-z8q1",
			Namespace: "commerce",
			Labels:    map[string]string{"app.paprika.io/name": "checkout-api"},
			Annotations: map[string]string{
				lastAppliedConfigAnnotation: `{"huge":"json"}`,
			},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:         "checkout",
				RestartCount: 5,
				State: corev1.ContainerState{
					Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"},
				},
			}},
		},
	}
	stripped, err := stripBloatedMetadata(pod.DeepCopy())
	require.NoError(t, err)
	strippedPod, ok := stripped.(*corev1.Pod)
	require.True(t, ok)
	require.NotContains(t, strippedPod.Annotations, lastAppliedConfigAnnotation)

	streamer.handlePodObj(runner, pod, true)

	coolMeta := &metav1.PartialObjectMetadata{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "quiet-svc",
			Namespace:       "infra",
			Generation:      1,
			ResourceVersion: "100",
		},
	}
	runner.crdMeta.Store("pipelines.paprika.io/applications/infra/quiet-svc", crdMetaSnapshot{generation: 1, rv: "99"})
	streamer.handleCRDMetadataObj(ctx, runner, appGVR, coolMeta, true)

	promotedMap := map[string]bool{"omega-vke/commerce/checkout-api": true}
	runner.crdPromoted.Store(&promotedMap)
	hotMeta := &metav1.PartialObjectMetadata{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "checkout-api",
			Namespace:       "commerce",
			Generation:      4,
			ResourceVersion: "205",
		},
	}
	streamer.handleCRDMetadataObj(ctx, runner, appGVR, hotMeta, true)

	snap := eng.Snapshot(nil, 50)
	var sawProto, sawCRDMeta, sawCRDFull bool
	for i := range snap.Records {
		r := &snap.Records[i]
		switch r.WireEncoding {
		case WireK8sProtobuf:
			sawProto = true
		case WireCRDMetadataProto:
			sawCRDMeta = true
		case WireCRDFullJSON:
			sawCRDFull = true
			require.Contains(t, r.Summary, "Degraded")
		case WireTelemetry, WireDerived:
		}
	}
	require.True(t, sawProto, "expected built-in protobuf record")
	require.True(t, sawCRDMeta, "expected cool CRD protobuf PartialObjectMetadata record")
	require.True(t, sawCRDFull, "expected hot CRD promoted full JSON record")
	require.NotEmpty(t, snap.Anomalies)
}

func TestParseLogLineStructuredAndTraceExtraction(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	entity := EntityKey{Cluster: "prod", Namespace: "commerce", Application: "checkout-api", Pod: "checkout-0"}

	rec := parseLogLine(`2026-12-17T04:12:00.123456Z {"level":"error","msg":"payment gateway 503 timeout","trace_id":"4bf92f3577b34da6a3ce929d0e0e4736"}`, &entity, now)
	require.Equal(t, SeverityError, rec.Severity)
	require.Equal(t, "payment gateway 503 timeout", rec.Summary)
	require.Equal(t, "4bf92f3577b34da6a3ce929d0e0e4736", rec.TraceID)
	require.Equal(t, 2026, rec.Timestamp.Year())
}

func TestEngineConcurrentSubscribersAndBackpressure(t *testing.T) {
	t.Parallel()
	eng := NewEngine(&Config{SubscriberBuffer: 4})
	defer eng.Close()

	fastSub := eng.Subscribe(nil, 0, false, 10)
	defer fastSub.Close()
	slowSub := eng.Subscribe(nil, 0, false, 10)
	defer slowSub.Close()

	var wg sync.WaitGroup
	wg.Add(1)
	received := 0
	go func() {
		defer wg.Done()
		for range fastSub.Records {
			received++
			if received >= 20 {
				return
			}
		}
	}()

	for i := range 25 {
		eng.Ingest(&Record{
			Signal:  SignalLog,
			Entity:  EntityKey{Cluster: "c1", Namespace: "default", Application: "web"},
			Summary: fmt.Sprintf("msg-%d", i),
		})
	}

	select {
	case <-slowSub.Overflow:
	case <-time.After(time.Second):
		t.Fatal("expected overflow notification on slow subscriber")
	}
	fastSub.Close()
	wg.Wait()
	require.Greater(t, eng.Stats().DroppedCount, uint64(0))
}
