package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/benebsworth/paprika/internal/stream"
)

func localServiceNamespaceMap() map[string]string {
	return map[string]string{
		"checkout-api":          "commerce",
		"cart-service":          "commerce",
		"inventory-worker":      "commerce",
		"payments-ledger":       "payments",
		"search-indexer":        "search",
		"edge-gateway":          "platform",
		"paprika-control-plane": "platform",
	}
}

func registerLocalDashboardHints(eng *stream.Engine, simState *SimState) {
	apps := simState.AllApps()
	for i := range apps {
		if apps[i].DashboardID != "" {
			eng.RegisterDashboardHint(apps[i].Name, apps[i].DashboardID)
		}
	}
	eng.RegisterDashboardHint("__node__", "fleet-golden-signals")
	eng.RegisterDashboardHint("*", "fleet-golden-signals")
}

func buildLocalTelemetryProbes() []stream.TelemetryProbe {
	return []stream.TelemetryProbe{
		{
			Name:       "fleet_http_5xx_ratio",
			MetricName: "http_5xx_ratio",
			Query:      `100 * sum by (service, namespace) (rate(http_requests_total{code=~"5.."}[5m])) / clamp_min(sum by (service, namespace) (rate(http_requests_total[5m])), 1e-6)`,
			Unit:       "%",
			Namespace:  "commerce",
		},
		{
			Name:       "fleet_http_p99_ms",
			MetricName: "http_request_duration_p99_ms",
			Query:      `1000 * histogram_quantile(0.99, sum by (le, service, namespace) (rate(http_request_duration_seconds_bucket[5m])))`,
			Unit:       "ms",
			Namespace:  "commerce",
		},
		{
			Name:       "fleet_pod_restarts",
			MetricName: "kube_pod_container_status_restarts_total",
			Query:      `sum by (service, namespace, pod) (kube_pod_container_status_restarts_total)`,
			Unit:       "restarts",
			Namespace:  "commerce",
		},
		{
			Name:       "fleet_http_rps",
			MetricName: "http_requests_per_sec",
			Query:      `sum by (service, namespace) (rate(http_requests_total[5m]))`,
			Unit:       "req/s",
			Namespace:  "commerce",
		},
	}
}

func startLocalStreamEngine(
	ctx context.Context,
	cluster *localCluster,
	telemetryURL, insightsURL string,
	simState *SimState,
) *stream.Engine {
	eng := stream.NewEngine(&stream.Config{
		DiskSpillDir: cluster.stateDir,
		FlightRecorder: stream.FlightRecorderConfig{
			MaxDiskBytes:      32 << 20, // 32 MiB persistent disk LRU cap for local demo
			MaxCapsules:       64,
			PreTriggerWindow:  3 * time.Minute,
			PostTriggerWindow: 45 * time.Second,
		},
	})
	go func() {
		<-ctx.Done()
		eng.Close()
	}()

	registerLocalDashboardHints(eng, simState)

	// Attach real envtest K8s API over Kubernetes protobuf (built-ins) +
	// protobuf PartialObjectMetadata (CRDs) + dynamic PodLogTailer, plus two
	// mocked fleet clusters (prod-eu-west, staging-apac) aligned to real apps.
	streamer := stream.NewK8sStreamer(eng)
	if err := streamer.AttachCluster(ctx, &stream.ClusterSource{
		Name:       "local-k8s",
		RestConfig: cluster.restConfig,
	}); err != nil {
		slog.Warn("local stream engine failed to attach envtest cluster", "error", err)
	} else {
		go streamer.RunLogTailer(ctx)
	}
	attachMockFleetClusters(ctx, eng, streamer)

	// Poll real local mock Prometheus, Tempo, and live Insights alert instances.
	poller := stream.NewTelemetryPoller(eng, &stream.TelemetryPollerConfig{
		PrometheusURL:     telemetryURL,
		TempoURL:          telemetryURL,
		InsightsURL:       insightsURL,
		InsightsToken:     localInsightsServiceToken,
		ClusterName:       "local-k8s",
		DefaultNS:         "commerce",
		ServiceNamespaces: localServiceNamespaceMap(),
		MetricProbes:      buildLocalTelemetryProbes(),
	})
	go poller.Run(ctx)

	seedLocalRecordingTriggers(eng)
	seedLocalSavedQueries(eng)
	seedLocalStreamActivity(eng)
	go runLocalStreamPulse(ctx, eng, simState)
	return eng
}

func seedLocalRecordingTriggers(eng *stream.Engine) {
	if len(eng.RecordingTriggers().List()) > 0 {
		return
	}
	defaults := []stream.RecordingTriggerRule{
		{
			ID:          "trig-slow-trace-500ms",
			Name:        "Slow trace tail > 500ms",
			Description: "Auto-record pre/post telemetry whenever any Tempo trace span exceeds 500ms.",
			Expression:  `signal == "trace" && span_duration_ms >= 500.0`,
			Enabled:     true,
			Severity:    stream.SeverityWarning,
			PreWindow:   2 * time.Minute,
			PostWindow:  45 * time.Second,
			Cooldown:    90 * time.Second,
		},
		{
			ID:          "trig-canary-pgxpool-5xx",
			Name:        "Canary 5xx & DB pool exhaustion",
			Description: "Capture checkout-api canary pods whenever error logs mention pgxpool or HTTP 503.",
			Expression:  `signal == "log" && severity_level >= 3 && (summary.contains("pgxpool") || summary.contains("503"))`,
			Enabled:     true,
			Namespace:   "commerce",
			Application: "checkout-api",
			Severity:    stream.SeverityError,
			PreWindow:   3 * time.Minute,
			PostWindow:  60 * time.Second,
			Cooldown:    60 * time.Second,
		},
		{
			ID:          "trig-pod-oom-crashloop",
			Name:        "Pod OOMKilled or CrashLoopBackOff",
			Description: "Freeze Kubernetes events, pod snapshots, and logs on any container OOMKill or crash loop.",
			Expression:  `(signal == "k8s_event" || signal == "k8s_resource") && (reason == "OOMKilled" || summary.contains("CrashLoopBackOff"))`,
			Enabled:     true,
			Severity:    stream.SeverityCritical,
			PreWindow:   3 * time.Minute,
			PostWindow:  60 * time.Second,
			Cooldown:    60 * time.Second,
		},
		{
			ID:          "trig-http-5xx-slo-breach",
			Name:        "HTTP 5xx ratio >= 5% SLO breach",
			Description: "Start a black-box capture when Prometheus http_5xx_ratio breaches 5%.",
			Expression:  `signal == "metric" && metric.name == "http_5xx_ratio" && metric.value >= 5.0`,
			Enabled:     true,
			Severity:    stream.SeverityError,
			PreWindow:   3 * time.Minute,
			PostWindow:  60 * time.Second,
			Cooldown:    120 * time.Second,
		},
		{
			ID:          "trig-cert-crd-watch",
			Name:        "Certificate CRD degraded or failed",
			Description: "Dynamically watch cert-manager Certificate CRDs across clusters and record renewal failures.",
			Expression:  `kind == "Certificate" && api_version == "cert-manager.io/v1" && severity_level >= 2`,
			Enabled:     true,
			Severity:    stream.SeverityWarning,
			PreWindow:   2 * time.Minute,
			PostWindow:  45 * time.Second,
			Cooldown:    120 * time.Second,
		},
	}
	for i := range defaults {
		if _, err := eng.RecordingTriggers().Upsert(&defaults[i]); err != nil {
			slog.Warn("failed to seed local CEL recording trigger", "id", defaults[i].ID, "error", err)
		}
	}
}

func seedLocalSavedQueries(eng *stream.Engine) {
	if len(eng.SavedQueries().List()) > 0 {
		return
	}
	defaults := []stream.SavedStreamQuery{
		{
			ID:          "canary-5xx-regressions",
			Name:        "Canary 5xx regressions",
			Description: "Follow commerce/checkout-api warnings and errors across logs, rollouts, traces, and alerts.",
			Tags:        []string{"canary", "commerce", "slo"},
			Pinned:      true,
			Filter: stream.SavedQueryFilter{
				Namespaces:   []string{"commerce"},
				Applications: []string{"checkout-api"},
				MinSeverity:  stream.SeverityWarning,
				Search:       "ns:commerce app:checkout-api",
			},
			HotWindowSeconds: 300,
			CreatedBy:        "local-dev",
		},
		{
			ID:              "cert-manager-crds",
			Name:            "Cert-Manager CRDs",
			Description:     "Watch cert-manager.io/v1 Certificate CRDs across clusters with background PartialObjectMetadata informers kept warm.",
			Tags:            []string{"crd", "tls", "cert-manager"},
			Pinned:          true,
			WatchBackground: true,
			Filter: stream.SavedQueryFilter{
				Kinds:       []string{"Certificate"},
				APIVersions: []string{"cert-manager.io/v1"},
				MinSeverity: stream.SeverityWarning,
			},
			HotWindowSeconds: 900,
			CreatedBy:        "local-dev",
		},
		{
			ID:          "pod-oom-and-crashes",
			Name:        "Pod OOM & crashes",
			Description: "Track container OOMKilled and CrashLoopBackOff events fleet-wide while excluding kube-system noise.",
			Tags:        []string{"k8s", "oom", "reliability"},
			Pinned:      true,
			Filter: stream.SavedQueryFilter{
				ExcludeNamespaces: []string{"kube-system"},
				MinSeverity:       stream.SeverityWarning,
				Search:            "-ns:kube-system OOMKilled",
			},
			HotWindowSeconds: 900,
			CreatedBy:        "local-dev",
		},
		{
			ID:          "fleet-critical-anomalies",
			Name:        "Fleet critical anomalies",
			Description: "High-signal view of critical anomalies, alerts, and rollout halts across all attached clusters.",
			Tags:        []string{"fleet", "incident"},
			Pinned:      false,
			Filter: stream.SavedQueryFilter{
				Signals:     []string{string(stream.SignalAnomaly), string(stream.SignalAlert), string(stream.SignalRollout)},
				MinSeverity: stream.SeverityError,
			},
			HotWindowSeconds: 1800,
			CreatedBy:        "local-dev",
		},
	}
	for i := range defaults {
		if _, err := eng.SavedQueries().Upsert(&defaults[i]); err != nil {
			slog.Warn("failed to seed local saved stream query", "id", defaults[i].ID, "error", err)
		}
	}
}

func seedLocalStreamActivity(eng *stream.Engine) {
	base := time.Now().UTC().Add(-4 * time.Minute)
	checkoutCanary := stream.EntityKey{
		Cluster: "local-k8s", Namespace: "commerce", Application: "checkout-api",
		Kind: "Pod", Name: "checkout-api-canary-6d9a2e1f8-z8q1", Pod: "checkout-api-canary-6d9a2e1f8-z8q1", Container: "checkout",
	}
	checkoutStable := stream.EntityKey{
		Cluster: "local-k8s", Namespace: "commerce", Application: "checkout-api",
		Kind: "Pod", Name: "checkout-api-stable-5a4c9f-m1p2", Pod: "checkout-api-stable-5a4c9f-m1p2", Container: "checkout",
	}
	payments := stream.EntityKey{
		Cluster: "local-k8s", Namespace: "payments", Application: "payments-ledger",
		Kind: "Pod", Name: "payments-ledger-preview-4b8d-k2p4", Pod: "payments-ledger-preview-4b8d-k2p4", Container: "ledger",
	}
	search := stream.EntityKey{
		Cluster: "local-k8s", Namespace: "search", Application: "search-indexer",
		Kind: "Pod", Name: "search-indexer-2", Pod: "search-indexer-2", Container: "indexer",
	}
	cart := stream.EntityKey{
		Cluster: "local-k8s", Namespace: "commerce", Application: "cart-service",
		Kind: "Deployment", Name: "cart-service",
	}
	infraNode := stream.EntityKey{
		Cluster: "local-k8s", Namespace: "kube-system", Application: "gke-prod-core-a1",
		Kind: "Node", Name: "gke-prod-core-a1",
	}

	seedCheckoutCanaryIncident(eng, base, &checkoutCanary, &checkoutStable)
	seedSearchIndexerIncident(eng, base, &search)
	seedLocalStreamContagionAndBaseline(eng, base, &payments, &cart, &infraNode)
}

func seedCheckoutCanaryIncident(eng *stream.Engine, base time.Time, canary, stable *stream.EntityKey) {
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(-10 * time.Second), Signal: stream.SignalRollout, Severity: stream.SeverityWarning,
		Entity: stream.EntityKey{
			Cluster: canary.Cluster, Namespace: canary.Namespace, Application: canary.Application,
			Kind: "Rollout", Name: "checkout-api-rollout", APIVersion: "rollouts.paprika.io/v1alpha1",
		},
		Source: "k8s/crd-full/rollouts", WireEncoding: stream.WireCRDFullJSON,
		Summary: "Rollout commerce/checkout-api paused at canary 25% (v2.15.0-rc2) — error budget burn elevated",
		Body:    "Canary v2.15.0-rc2 returning HTTP 503 on /api/v2/checkout due to postgres-primary pgxpool exhaustion",
		Labels:  map[string]string{"revision": "v2.15.0-rc2", "phase": "Paused", "weight": "25%", "dashboard_id": "checkout-api-overview"},
		Object: map[string]any{
			"apiVersion": "rollouts.paprika.io/v1",
			"kind":       "Rollout",
			"metadata": map[string]any{
				"name":        "checkout-api-rollout",
				"namespace":   "commerce",
				"annotations": map[string]string{"owner": "checkout-team", "paprika.io/tier": "tier-0"},
			},
			"spec": map[string]any{"replicas": int64(4), "paused": true},
			"status": map[string]any{
				"phase":             "Paused",
				"message":           "Canary 5xx error ratio 12.4% exceeded 2.0% threshold",
				"currentStepWeight": int64(25),
				"currentStepIndex":  int64(2),
				"readyReplicas":     int64(3),
				"availableReplicas": int64(3),
				"conditions": []any{
					map[string]any{"type": "Progressing", "status": "False", "reason": "AnalysisFailed", "message": "Canary error budget exceeded"},
					map[string]any{"type": "Healthy", "status": "False", "reason": "CanaryDegraded", "message": "5xx ratio 12.4%"},
				},
			},
		},
	})
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(5 * time.Second), Signal: stream.SignalTrace, Severity: stream.SeverityInfo, Entity: *stable,
		Source: "tempo", WireEncoding: stream.WireTelemetry,
		Summary: "Trace checkout-api stable POST /api/v2/checkout 200 (82ms)",
		Labels:  map[string]string{"role": "stable", "revision": "v2.14.3"}, SpanDurationMs: 82,
	})

	// Warm normal metric baseline before spiking.
	for i := range 6 {
		eng.Ingest(&stream.Record{
			Timestamp: base.Add(time.Duration(i*15) * time.Second), Signal: stream.SignalMetric, Severity: stream.SeverityInfo,
			Entity: *canary, Source: "prometheus", WireEncoding: stream.WireTelemetry,
			Summary: fmt.Sprintf("commerce/checkout-api http_5xx_ratio = %.2f%%", 0.35+float64(i%2)*0.08),
			Metric:  &stream.MetricReading{MetricName: "http_5xx_ratio", Value: 0.35 + float64(i%2)*0.08, Unit: "%"},
		})
	}

	// Correlated multi-signal incident on commerce/checkout-api linking real
	// Tempo trace IDs, Prometheus 5xx ratio, K8s probes, and real Insights alert rule IDs.
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(2 * time.Minute), Signal: stream.SignalMetric, Severity: stream.SeverityError,
		Entity: *canary, Source: "prometheus", WireEncoding: stream.WireTelemetry,
		Summary: "commerce/checkout-api http_5xx_ratio = 12.40%",
		Labels:  map[string]string{"role": "canary", "revision": "v2.15.0-rc2", "dashboard_id": "checkout-api-overview"},
		Metric:  &stream.MetricReading{MetricName: "http_5xx_ratio", Value: 12.40, Unit: "%"},
	})
	for i := range 3 {
		eng.Ingest(&stream.Record{
			Timestamp: base.Add(2*time.Minute + time.Duration(i*4)*time.Second), Signal: stream.SignalLog, Severity: stream.SeverityError,
			Entity: *canary, Source: "k8s/pod-logs", WireEncoding: stream.WireTelemetry,
			Summary: "ERROR 503 pgxpool acquire timeout calling postgres-primary:5432 (pool_active=64/64)",
			Body:    `{"level":"error","msg":"pgxpool acquire timeout","pool_active":64,"pool_max":64,"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736"}`,
			Labels:  map[string]string{"role": "canary", "revision": "v2.15.0-rc2"},
			TraceID: "4bf92f3577b34da6a3ce929d0e0e4736",
		})
	}
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(135 * time.Second), Signal: stream.SignalTrace, Severity: stream.SeverityError,
		Entity: *canary, Source: "tempo", WireEncoding: stream.WireTelemetry,
		Summary: "Trace checkout-api POST /api/v2/checkout 503 (640ms)",
		Body:    "root=edge-gateway span=pgxpool.Acquire status=ERROR duration=640ms",
		Labels:  map[string]string{"role": "canary", "revision": "v2.15.0-rc2", "dashboard_id": "tracing-alert-correlation"},
		TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", SpanDurationMs: 640,
	})
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(150 * time.Second), Signal: stream.SignalK8sEvent, Severity: stream.SeverityWarning,
		Entity: *canary, Source: "k8s/events", WireEncoding: stream.WireK8sProtobuf,
		Summary: "[Unhealthy] Pod/checkout-api-canary-6d9a2e1f8-z8q1: Readiness probe failed: HTTP 503",
		Body:    "Readiness probe failed: Get http://10.42.0.19:8080/readyz: context deadline exceeded",
		Labels:  map[string]string{"reason": "Unhealthy", "type": "Warning", "role": "canary"},
	})
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(165 * time.Second), Signal: stream.SignalAlert, Severity: stream.SeverityCritical,
		Entity: *canary, Source: "insights/alerts", WireEncoding: stream.WireTelemetry,
		Summary: "Alert [FIRING] Checkout API High 5xx Error Rate",
		Body:    "Canary 5xx error ratio 12.40% exceeds 5.0% SLO threshold on commerce/checkout-api",
		Labels: map[string]string{
			"alert_rule":         "Checkout API High 5xx Error Rate",
			"alert_rule_id":      "checkout-high-5xx",
			"dashboard_id":       "checkout-api-overview",
			"dashboard_panel_id": "error-ratio",
			"state":              "firing",
		},
	})
}

func seedSearchIndexerIncident(eng *stream.Engine, base time.Time, search *stream.EntityKey) {
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(140 * time.Second), Signal: stream.SignalTrace, Severity: stream.SeverityWarning,
		Entity: *search, Source: "tempo", WireEncoding: stream.WireTelemetry,
		Summary: "Trace search-indexer GET /api/v2/search shard-3 compaction stall (510ms)",
		Body:    "span=SearchShard.Query(shard=3) duration=510ms pod=search-indexer-2",
		Labels:  map[string]string{"service": "search-indexer", "namespace": "search", "dashboard_id": "search-indexer-overview"},
		TraceID: "c4d218ef92a14b60883e19a044b51e93", SpanDurationMs: 510,
	})
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(170 * time.Second), Signal: stream.SignalAlert, Severity: stream.SeverityWarning,
		Entity: *search, Source: "insights/alerts", WireEncoding: stream.WireTelemetry,
		Summary: "Alert [FIRING] Search Indexer Shard Latency Elevated",
		Body:    "p99 shard fanout latency 142ms exceeded 120ms threshold on search/search-indexer",
		Labels: map[string]string{
			"alert_rule":         "Search Indexer Shard Latency Elevated",
			"alert_rule_id":      "search-shard-latency",
			"dashboard_id":       "search-indexer-overview",
			"dashboard_panel_id": "latency",
			"state":              "firing",
		},
	})
}

func seedLocalStreamContagionAndBaseline(eng *stream.Engine, base time.Time, payments, cart, infraNode *stream.EntityKey) {
	// Cross-cluster contagion on real app payments/payments-ledger (local-k8s -> prod-eu-west)
	// so every contagion click opens the real payments/payments-ledger App, Alerts & Dashboard.
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(180 * time.Second), Signal: stream.SignalK8sResource, Severity: stream.SeverityCritical,
		Entity: *payments, Source: "k8s/pods", WireEncoding: stream.WireK8sProtobuf,
		Summary: "Pod payments/payments-ledger-preview-4b8d-k2p4 container OOMKilled (restarts=4)",
		Body:    "pod=payments-ledger-preview-4b8d-k2p4 container=ledger exitCode=137 reason=OOMKilled limit=1Gi",
		Labels:  map[string]string{"reason": "OOMKilled", "restarts": "4", "dashboard_id": "payments-ledger-overview"},
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Pod",
			"metadata": map[string]any{
				"name":        payments.Name,
				"namespace":   payments.Namespace,
				"annotations": map[string]string{"owner": "payments-core", "paprika.io/tier": "tier-0"},
			},
			"spec": map[string]any{"nodeName": "gke-prod-core-a1", "restartPolicy": "Always"},
			"status": map[string]any{
				"phase":            "Running",
				"ready":            false,
				"restarts":         int64(4),
				"waitingReason":    "CrashLoopBackOff",
				"terminatedReason": "OOMKilled",
				"qosClass":         "Burstable",
				"conditions": []any{
					map[string]any{"type": "Ready", "status": "False", "reason": "ContainersNotReady"},
				},
			},
		},
	})
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(205 * time.Second), Signal: stream.SignalK8sEvent, Severity: stream.SeverityCritical,
		Entity: stream.EntityKey{
			Cluster: "prod-eu-west", Namespace: "payments", Application: "payments-ledger",
			Kind: "Pod", Name: "payments-ledger-eu-4a9c-9x2k", Pod: "payments-ledger-eu-4a9c-9x2k", Container: "ledger",
		},
		Source: "k8s/events", WireEncoding: stream.WireK8sProtobuf,
		Summary: "[OOMKilled] Pod/payments-ledger-eu-4a9c-9x2k container killed (exit code 137)",
		Body:    "container=ledger exitCode=137 reason=OOMKilled limit=1Gi (matching local-k8s signature)",
		Labels:  map[string]string{"reason": "OOMKilled", "type": "Warning", "dashboard_id": "payments-ledger-overview"},
	})

	// Seal the initial seeded checkout-api capsule so operators see both a sealed
	// gzip persistent-LRU capsule AND active live recording capsules immediately.
	caps := eng.FlightRecorder().List(nil, 8)
	for i := range caps {
		if caps[i].Entity.Application == "checkout-api" {
			_, _ = eng.FlightRecorder().Seal(caps[i].ID)
			break
		}
	}

	// Cool entity using lightweight CRD protobuf metadata-only watch.
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(195 * time.Second), Signal: stream.SignalK8sResource, Severity: stream.SeverityInfo,
		Entity: *cart, Source: "k8s/crd-meta/applications", WireEncoding: stream.WireCRDMetadataProto,
		Summary: "Application commerce/cart-service OutOfSync drift observed (gen=4, ROUTING_MODE=strict)",
		Labels:  map[string]string{"generation": "4", "resource": "applications", "dashboard_id": "cart-service-overview"},
	})

	// Healthy real envtest node telemetry baseline.
	eng.Ingest(&stream.Record{
		Timestamp: base.Add(210 * time.Second), Signal: stream.SignalK8sResource, Severity: stream.SeverityInfo,
		Entity: *infraNode, Source: "k8s/nodes", WireEncoding: stream.WireK8sProtobuf,
		Summary: "Node gke-prod-core-a1 is Ready (allocatable cpu=8, mem=32Gi)",
		Labels:  map[string]string{"reason": "NodeReady"},
	})
}

func runLocalStreamPulse(ctx context.Context, eng *stream.Engine, simState *SimState) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	step := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			emitLiveSimPulseStep(eng, simState, step)
			step++
		}
	}
}

func emitLiveSimPulseStep(eng *stream.Engine, simState *SimState, step int) {
	now := time.Now().UTC()
	switch step % 7 {
	case 0:
		emitAppLiveLogPulse(eng, simState, "commerce", "checkout-api", "checkout-api-canary-6d9a2e1f8-z8q1", "checkout", "7ac81e2466a23cb5b2bd818c1f1f5847", now)
	case 1:
		emitAppLiveMetricPulse(eng, simState, "commerce", "checkout-api", now)
	case 2:
		emitAppLiveTracePulse(eng, simState, "search", "search-indexer", "c4d218ef92a14b60883e19a044b51e93", now)
	case 3:
		emitAppLiveMetricPulse(eng, simState, "payments", "payments-ledger", now)
	case 4:
		emitAppLiveLogPulse(eng, simState, "platform", "edge-gateway", "edge-gateway-5f7b9c-a1d2", "gateway", "4bf92f3577b34da6a3ce929d0e0e4736", now)
	case 5:
		emitAppLiveMetricPulse(eng, simState, "commerce", "cart-service", now)
	case 6:
		emitAppLiveMetricPulse(eng, simState, "commerce", "inventory-worker", now)
	}
}

func emitAppLiveLogPulse(eng *stream.Engine, simState *SimState, ns, appName, pod, container, traceID string, now time.Time) {
	prof, ok := simState.GetApp(ns, appName)
	if !ok {
		return
	}
	ent := stream.EntityKey{
		Cluster: "local-k8s", Namespace: ns, Application: appName,
		Kind: "Pod", Name: pod, Pod: pod, Container: container,
	}
	if !prof.Healthy {
		eng.Ingest(&stream.Record{
			Timestamp: now, Signal: stream.SignalLog, Severity: stream.SeverityError, Entity: ent,
			Source: "k8s/pod-logs", WireEncoding: stream.WireTelemetry,
			Summary: fmt.Sprintf("ERROR 503 %s (err=%.1f%%, p99=%.0fms)", prof.DegradedReason, prof.ErrorRatePct, prof.P99LatencyMs),
			Body:    fmt.Sprintf(`{"level":"error","service":"%s","error_pct":%.2f,"p99_ms":%.0f,"trace_id":"%s"}`, appName, prof.ErrorRatePct, prof.P99LatencyMs, traceID),
			Labels:  map[string]string{"role": "canary", "dashboard_id": prof.DashboardID},
			TraceID: traceID,
		})
		return
	}
	eng.Ingest(&stream.Record{
		Timestamp: now, Signal: stream.SignalLog, Severity: stream.SeverityInfo, Entity: ent,
		Source: "k8s/pod-logs", WireEncoding: stream.WireTelemetry,
		Summary:     fmt.Sprintf("POST /api/v2/%s 200 OK (%.0fms, %.0f req/s)", appName, prof.P99LatencyMs*0.35, prof.BaseRPS),
		Body:        fmt.Sprintf(`{"level":"info","service":"%s","status":200,"latency_ms":%.0f}`, appName, prof.P99LatencyMs*0.35),
		Labels:      map[string]string{"role": "stable", "dashboard_id": prof.DashboardID},
		Fingerprint: "live-ok-" + appName,
	})
}

func emitAppLiveMetricPulse(eng *stream.Engine, simState *SimState, ns, appName string, now time.Time) {
	prof, ok := simState.GetApp(ns, appName)
	if !ok {
		return
	}
	sev := stream.SeverityInfo
	if !prof.Healthy {
		sev = stream.SeverityError
	}
	eng.Ingest(&stream.Record{
		Timestamp: now, Signal: stream.SignalMetric, Severity: sev,
		Entity: stream.EntityKey{Cluster: "local-k8s", Namespace: ns, Application: appName, Kind: "Service", Name: appName},
		Source: "prometheus", WireEncoding: stream.WireTelemetry,
		Summary: fmt.Sprintf("%s/%s http_request_duration_p99_ms = %.1fms (5xx=%.2f%%)", ns, appName, prof.P99LatencyMs, prof.ErrorRatePct),
		Labels:  map[string]string{"service": appName, "namespace": ns, "dashboard_id": prof.DashboardID},
		Metric:  &stream.MetricReading{MetricName: "http_request_duration_p99_ms", Value: prof.P99LatencyMs, Unit: "ms"},
	})
}

func emitAppLiveTracePulse(eng *stream.Engine, simState *SimState, ns, appName, traceID string, now time.Time) {
	prof, ok := simState.GetApp(ns, appName)
	if !ok {
		return
	}
	sev := stream.SeverityInfo
	if !prof.Healthy || prof.P99LatencyMs > 120 {
		sev = stream.SeverityWarning
	}
	eng.Ingest(&stream.Record{
		Timestamp: now, Signal: stream.SignalTrace, Severity: sev,
		Entity: stream.EntityKey{Cluster: "local-k8s", Namespace: ns, Application: appName, Kind: "Service", Name: appName},
		Source: "tempo", WireEncoding: stream.WireTelemetry,
		Summary:        fmt.Sprintf("Trace %s GET /api/v2/%s (%.0fms)", appName, appName, prof.P99LatencyMs),
		Body:           fmt.Sprintf("service=%s namespace=%s duration_ms=%.0f error_pct=%.2f", appName, ns, prof.P99LatencyMs, prof.ErrorRatePct),
		Labels:         map[string]string{"service": appName, "namespace": ns, "dashboard_id": prof.DashboardID},
		TraceID:        traceID,
		SpanDurationMs: prof.P99LatencyMs,
	})
}
