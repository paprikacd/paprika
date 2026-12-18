package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/benebsworth/paprika/internal/insights"
)

func resolveLocalRecordsProviderID(ctx context.Context, cli *http.Client, insightsURL, token string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, insightsURL+"/api/providers", http.NoBody)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Paprika-Observe-Token", "paprika-local-observe-token")
	resp, err := cli.Do(req)
	if err != nil {
		return ""
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			slog.Debug("close providers response failed", "error", closeErr)
		}
	}()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return ""
	}
	var payload struct {
		Providers []struct {
			ID          string `json:"id"`
			ProviderRef string `json:"providerRef"`
			Type        string `json:"type"`
		} `json:"providers"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return ""
	}
	for _, p := range payload.Providers {
		if p.ProviderRef == "observability/analytics-pg" || p.Type == "postgresql" {
			return p.ID
		}
	}
	return ""
}

func seedInsightsSavedQueries(ctx context.Context, cli *http.Client, insightsURL, token, recordsProviderID string) error {
	if recordsProviderID == "" {
		return nil
	}
	for _, sq := range buildSeededSavedQueries(recordsProviderID) {
		id, ok := sq["id"].(string)
		if !ok || id == "" {
			continue
		}
		body, err := json.Marshal(sq)
		if err != nil {
			return fmt.Errorf("marshal saved query %s: %w", id, err)
		}
		if err := insightsReq(ctx, cli, http.MethodPut, insightsURL+"/api/saved-queries/"+id, token, body); err != nil {
			return fmt.Errorf("seed saved query %s: %w", id, err)
		}
	}
	return nil
}

func buildSeededSavedQueries(recordsProviderID string) []map[string]any {
	return []map[string]any{
		savedRecordQuery("local-service-topology", "Service Trace Call Topology", "Live service-to-service trace edges with latency, error rate, and sparkline trends.", recordsProviderID,
			`{"sql":"SELECT source, target, value, status, latency_ms, error_pct, trend FROM reporting.service_topology"}`,
			[]string{"tracing", "topology", "correlation"}),
		savedRecordQuery("local-span-operations", "Top Failing Trace Span Operations", "Ranked trace operations with error rate, p95 latency, sample trace ID, and trend sparklines.", recordsProviderID,
			`{"sql":"SELECT operation, service, status, error_pct, p95_ms, calls_per_sec, trace_id, trend, observed_at, duration_ms FROM reporting.span_operations"}`,
			[]string{"tracing", "spans", "operations"}),
		savedRecordQuery("local-lock-contention", "Postgres Pool & Lock Contention Tree", "Blocking transaction hierarchy behind checkout-api canary pgxpool timeouts.", recordsProviderID,
			`{"sql":"SELECT id, parent, label, mode, value, detail, table, status FROM reporting.lock_contention"}`,
			[]string{"postgres", "locks", "checkout"}),
		savedRecordQuery("local-incident-feed", "Correlated Incident & Alert Narrative Feed", "Deploy, trace anomaly, and alert firing cards with deep links.", recordsProviderID,
			`{"sql":"SELECT title, subtitle, body, metric, status, url, emoji FROM reporting.incident_feed"}`,
			[]string{"incidents", "alerts", "correlation"}),
		savedRecordQuery("local-latency-outliers", "Service Tail Latency vs Error Rate Outliers", "Per-service p99 latency, 5xx error percentage, and throughput for quadrant triage.", recordsProviderID,
			`{"sql":"SELECT service, p99_ms, error_pct, rps, project, status FROM reporting.latency_outliers"}`,
			[]string{"outliers", "latency", "errors"}),
		savedRecordQuery("local-timeline-annotations", "Correlated Deploy, Incident & Alert Overlay", "Timestamped deploy markers and shaded incident bands for time-series annotationSource overlays.", recordsProviderID,
			`{"sql":"SELECT timestamp, end_timestamp, label, severity FROM reporting.timeline_events"}`,
			[]string{"annotations", "events", "correlation"}),
		savedRecordQuery("local-edge-pops", "Global Edge PoP Traffic & Health", "Geographic PoP coordinates, request volume, and health status for connection-map and geo-heatmap.", recordsProviderID,
			`{"sql":"SELECT latitude, longitude, location, requests, status FROM reporting.edge_pops"}`,
			[]string{"edge", "geo", "map"}),
		savedRecordQuery("local-incident-calendar", "Daily Incident & Alert History Calendar", "Daily incident and alert counts for incident-calendar visualizations.", recordsProviderID,
			`{"sql":"SELECT date, count, label, status FROM reporting.incident_history"}`,
			[]string{"incidents", "calendar", "history"}),
	}
}

func savedRecordQuery(id, name, desc, providerID, query string, tags []string) map[string]any {
	return map[string]any{
		"schemaVersion": 1,
		"id":            id,
		"name":          name,
		"description":   desc,
		"tags":          tags,
		"providerId":    providerID,
		"kind":          "records",
		"query":         query,
	}
}

func tracingAlertCorrelationDoc(recordsProviderID string) map[string]any {
	widgets := append(tracingCorrelationKPIWidgets(), tracingCorrelationVisualWidgets(recordsProviderID)...)
	return map[string]any{
		"schemaVersion":   1,
		"id":              "tracing-alert-correlation",
		"title":           "Distributed Tracing, Alerts & Event Correlation",
		"description":     "Showcase root-cause workspace correlating distributed trace waterfalls, latency heatmaps, live service topology, SLO error budget burn, firing alerts, lock contention, and deployment event overlays.",
		"folder":          "Commerce",
		"project":         "commerce",
		"timeRange":       "1h",
		"refreshInterval": 15,
		"variables": []map[string]any{
			{"name": "service", "label": "Service", "defaultValue": "checkout-api", "options": []string{"checkout-api", "search-indexer", "payments-ledger", "cart-service", "edge-gateway"}},
			{"name": "namespace", "label": "Namespace", "defaultValue": "commerce", "options": []string{"commerce", "search", "payments", "platform"}},
		},
		"covers": map[string]any{
			"applications": []map[string]any{
				{"namespace": "commerce", "name": "checkout-api"},
				{"namespace": "search", "name": "search-indexer"},
				{"namespace": "payments", "name": "payments-ledger"},
				{"namespace": "platform", "name": "edge-gateway"},
			},
			"variables":     map[string]string{"service": "name", "namespace": "namespace"},
			"summaryWidget": "span-error-rate-stat",
		},
		"widgets": widgets,
	}
}

func tracingCorrelationKPIWidgets() []map[string]any {
	return []map[string]any{
		{
			"id": "span-error-rate-stat", "title": "Trace span error rate", "type": "stat",
			"providerId": "prometheus-local",
			"query":      `100 * sum(rate(traces_spanmetrics_calls_total{service=~{{service}},namespace={{namespace}},status_code="STATUS_CODE_ERROR"}[5m])) / sum(rate(traces_spanmetrics_calls_total{service=~{{service}},namespace={{namespace}}}[5m]))`,
			"unit":       "%",
			"options": map[string]any{
				"decimals": 2, "showSparkline": true, "sparklinePlacement": "side", "statTone": "subtle-fill",
				"compare": map[string]any{"window": "previous", "good": "down"},
				"thresholds": []map[string]any{
					{"value": 0, "status": "ok", "label": "Healthy"},
					{"value": 1, "status": "warning", "label": "Elevated"},
					{"value": 5, "status": "critical", "label": "Breaching"},
				},
			},
			"layout": map[string]any{"x": 0, "y": 0, "w": 3, "h": 2},
		},
		{
			"id": "trace-p99-stat", "title": "Canary trace p99", "type": "stat",
			"providerId": "prometheus-local",
			"query":      `1000 * histogram_quantile(0.99, sum by (le) (rate(traces_spanmetrics_duration_milliseconds_bucket{service=~{{service}},namespace={{namespace}}}[5m])))`,
			"unit":       "ms",
			"options": map[string]any{
				"decimals": 0, "showSparkline": true, "sparklinePlacement": "side", "statTone": "subtle-fill",
				"compare": map[string]any{"window": "previous", "good": "down"},
				"thresholds": []map[string]any{
					{"value": 0, "status": "ok", "label": "Nominal"},
					{"value": 250, "status": "warning", "label": "Slow"},
					{"value": 500, "status": "critical", "label": "SLO Breach"},
				},
			},
			"layout": map[string]any{"x": 3, "y": 0, "w": 3, "h": 2},
		},
		{
			"id": "trace-throughput-stat", "title": "Traced spans / sec", "type": "stat",
			"providerId": "prometheus-local",
			"query":      `sum(rate(traces_spanmetrics_calls_total{service=~{{service}},namespace={{namespace}}}[5m]))`,
			"unit":       "req/s",
			"options": map[string]any{
				"decimals": 1, "showSparkline": true, "sparklinePlacement": "side",
				"compare": map[string]any{"window": "previous"},
			},
			"layout": map[string]any{"x": 6, "y": 0, "w": 3, "h": 2},
		},
		{
			"id": "canary-weight-gauge", "title": "Canary traffic weight", "type": "plugin",
			"pluginId":   "threshold-gauge",
			"dataKind":   "metrics",
			"providerId": "prometheus-local",
			"query":      `paprika_rollout_canary_weight{service=~{{service}},namespace={{namespace}}}`,
			"unit":       "%",
			"config":     map[string]any{"display": "segmented", "orientation": "horizontal", "segments": 20, "showThresholds": false},
			"options": map[string]any{
				"min": 0, "max": 100, "decimals": 0,
				"thresholds": []map[string]any{
					{"value": 0, "status": "info", "label": "Stable"},
					{"value": 1, "status": "warning", "label": "Canary"},
					{"value": 90, "status": "ok", "label": "Promoted"},
				},
			},
			"layout": map[string]any{"x": 9, "y": 0, "w": 3, "h": 2},
		},
	}
}

func tracingCorrelationVisualWidgets(recordsProviderID string) []map[string]any {
	widgets := make([]map[string]any, 0, 10)
	widgets = append(widgets,
		map[string]any{
			"id": "trace-latency-heatmap", "title": "Trace latency distribution (drag slow tail → Tempo)",
			"type": "plugin", "pluginId": "distribution-heatmap", "dataKind": "metrics",
			"providerId": "prometheus-local",
			"query":      `sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}},namespace={{namespace}}}[5m]))`,
			"unit":       "s",
			"config": map[string]any{
				"bucketLabel": "le", "bucketUnit": "s", "densityUnit": "obs/s", "colorScale": "logarithmic",
				"traces": map[string]any{"providerId": "tempo-local", "filter": `resource.service.name = "checkout-api"`},
			},
			"options": map[string]any{"decimals": 2, "showLegend": true, "showTooltip": true},
			"layout":  map[string]any{"x": 0, "y": 2, "w": 8, "h": 4},
		},
		map[string]any{
			"id": "checkout-slo-summary", "title": "30d availability & multi-window burn",
			"type": "plugin", "pluginId": "slo-summary", "dataKind": "metrics",
			"providerId": "prometheus-local",
			"query":      `sum(rate(http_requests_total{service="checkout-api",namespace="commerce"}[5m]))`,
			"unit":       "%",
			"config": map[string]any{
				"objective":  99.9,
				"period":     "30d",
				"total":      `http_requests_total{service="checkout-api",namespace="commerce"}`,
				"bad":        `http_requests_total{service="checkout-api",namespace="commerce",code=~"5.."}`,
				"burnAlerts": "multiwindow",
			},
			"layout": map[string]any{"x": 8, "y": 2, "w": 4, "h": 4},
		},
		map[string]any{
			"id": "trace-waterfall", "title": "Distributed trace waterfall (click span for attributes & events)",
			"type":       "traces",
			"providerId": "tempo-local",
			"query":      `{ resource.service.name = {{service}} }`,
			"unit":       "ms",
			"options":    richTraceWidgetOptions(),
			"layout":     map[string]any{"x": 6, "y": 6, "w": 6, "h": 5},
		},
		map[string]any{
			"id": "span-latency-overlay", "title": "Span latency quantiles + incident & deploy overlay",
			"type":       "timeseries",
			"providerId": "prometheus-local",
			"query":      `label_replace(histogram_quantile(0.50, sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}},namespace={{namespace}}}[5m]))), "quantile", "p50", "", "") or label_replace(histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}},namespace={{namespace}}}[5m]))), "quantile", "p95", "", "") or label_replace(histogram_quantile(0.99, sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}},namespace={{namespace}}}[5m]))), "quantile", "p99", "", "")`,
			"unit":       "s",
			"options": map[string]any{
				"min": 0, "decimals": 3, "curve": "monotone", "lineWidth": 2, "legendStats": true,
				"referenceLines": []map[string]any{
					{"value": 0.25, "label": "p99 target 250ms"},
					{"value": 0.50, "label": "Alert breach 500ms"},
				},
				"thresholds": []map[string]any{
					{"value": 0, "status": "ok"},
					{"value": 0.25, "status": "warning", "label": "Slow"},
					{"value": 0.50, "status": "critical", "label": "Breach"},
				},
				"seriesColors": []map[string]any{
					{"label": "quantile", "value": "p50", "role": "p50"},
					{"label": "quantile", "value": "p95", "role": "p95"},
					{"label": "quantile", "value": "p99", "role": "p99"},
				},
			},
			"layout": map[string]any{"x": 0, "y": 11, "w": 7, "h": 4},
		},
		map[string]any{
			"id": "service-health-lanes", "title": "Service & canary health state lanes",
			"type": "plugin", "pluginId": "status-history", "dataKind": "metrics",
			"providerId": "prometheus-local",
			"query":      `paprika_service_health_status`,
			"unit":       "",
			"config":     map[string]any{"labelField": "service", "maxSeries": 8, "maxPoints": 48, "segmented": true, "showTimeAxis": true},
			"options": map[string]any{
				"thresholds": []map[string]any{
					{"value": 0, "status": "critical", "label": "Alerting"},
					{"value": 0.5, "status": "warning", "label": "Degraded"},
					{"value": 1, "status": "ok", "label": "Healthy"},
				},
			},
			"layout": map[string]any{"x": 7, "y": 11, "w": 5, "h": 4},
		},
	)

	if recordsProviderID == "" {
		return widgets
	}
	// Attach live incident/deploy annotationSource overlay onto the span latency time-series.
	widgets[3]["annotationSource"] = map[string]any{
		"queryRef":        map[string]any{"id": "local-timeline-annotations"},
		"timestampColumn": "timestamp",
		"endColumn":       "end_timestamp",
		"labelColumn":     "label",
		"severityColumn":  "severity",
	}
	return append(widgets, tracingCorrelationRecordWidgets(recordsProviderID)...)
}

func tracingCorrelationRecordWidgets(recordsProviderID string) []map[string]any {
	return []map[string]any{
		{
			"id": "service-call-topology", "title": "Live service trace call graph",
			"type": "plugin", "pluginId": "pipeline-topology", "dataKind": "records",
			"providerId": recordsProviderID,
			"query":      `{"sql":"SELECT source, target, value, status, latency_ms, error_pct, trend FROM reporting.service_topology"}`,
			"queryRef":   map[string]any{"id": "local-service-topology"},
			"unit":       "req/s",
			"config":     map[string]any{"source": "source", "target": "target", "value": "value", "status": "status", "maxNodes": 16, "maxEdges": 32},
			"options":    map[string]any{"pipelineStyle": "flow", "decimals": 1, "showTooltip": true},
			"layout":     map[string]any{"x": 0, "y": 6, "w": 6, "h": 5},
		},
		{
			"id": "failing-span-operations", "title": "Top failing trace operations (ranked)",
			"type": "plugin", "pluginId": "record-table", "dataKind": "records",
			"providerId": recordsProviderID,
			"query":      `{"sql":"SELECT operation, service, status, error_pct, p95_ms, calls_per_sec, trace_id, trend, observed_at, duration_ms FROM reporting.span_operations"}`,
			"queryRef":   map[string]any{"id": "local-span-operations"},
			"unit":       "",
			"config": map[string]any{
				"columns":        []string{"operation", "service", "status", "error_pct", "p95_ms", "trend"},
				"density":        "compact",
				"pageSize":       8,
				"showSearch":     true,
				"showRowNumbers": true,
				"rank":           map[string]any{"status": "status", "value": "p95_ms", "order": "descending", "limit": 10, "rail": true},
				"timeSelection":  map[string]any{"start": "observed_at", "duration": "duration_ms", "durationUnit": "milliseconds", "paddingSeconds": 120},
				"cellStyles": []map[string]any{
					{
						"column": "status", "display": "status-badge",
						"mappings": []map[string]any{
							{"value": "Critical", "status": "critical"},
							{"value": "Degraded", "status": "warning"},
							{"value": "Healthy", "status": "ok"},
						},
					},
					{
						"column": "error_pct", "display": "color-text", "unit": "%",
						"thresholds": []map[string]any{
							{"value": 0, "status": "ok"},
							{"value": 1, "status": "warning"},
							{"value": 5, "status": "critical"},
						},
					},
					{
						"column": "p95_ms", "display": "bar", "min": 0, "max": 750, "unit": "ms", "barColorMode": "value",
						"thresholds": []map[string]any{
							{"value": 0, "status": "ok"},
							{"value": 150, "status": "warning"},
							{"value": 300, "status": "critical"},
						},
					},
					{"column": "trend", "display": "sparkline", "thresholdColumn": "p95_ms", "unit": "ms"},
				},
			},
			"options": map[string]any{"recordSparklineStyle": "area"},
			"layout":  map[string]any{"x": 0, "y": 15, "w": 7, "h": 5},
		},
		{
			"id": "postgres-lock-tree", "title": "Postgres connection pool & lock contention",
			"type": "plugin", "pluginId": "lock-tree", "dataKind": "records",
			"providerId": recordsProviderID,
			"query":      `{"sql":"SELECT id, parent, label, mode, value, detail, table, status FROM reporting.lock_contention"}`,
			"queryRef":   map[string]any{"id": "local-lock-contention"},
			"unit":       "ms",
			"config":     map[string]any{"id": "id", "parent": "parent", "label": "label", "mode": "mode", "value": "value", "detail": "detail", "table": "table", "status": "status", "valueLabel": "wait"},
			"layout":     map[string]any{"x": 7, "y": 15, "w": 5, "h": 5},
		},
		{
			"id": "service-outlier-quadrant", "title": "Latency vs error rate outliers",
			"type": "plugin", "pluginId": "scatter-quadrant", "dataKind": "records",
			"providerId": recordsProviderID,
			"query":      `{"sql":"SELECT service, p99_ms, error_pct, rps, project, status FROM reporting.latency_outliers"}`,
			"queryRef":   map[string]any{"id": "local-latency-outliers"},
			"unit":       "",
			"config": map[string]any{
				"label": "service", "x": "p99_ms", "y": "error_pct", "size": "rps", "group": "project",
				"xLabel": "p99 latency (ms)", "yLabel": "5xx error rate (%)", "sizeLabel": "req/s",
				"xSplit": 200, "ySplit": 2,
				"quadrantLabels": []string{"Fast + Failing", "Critical Outliers", "Healthy Nominal", "Slow + Stable"},
			},
			"layout": map[string]any{"x": 0, "y": 20, "w": 6, "h": 4},
		},
		{
			"id": "correlated-incident-feed", "title": "Correlated deploy → trace → alert narrative",
			"type": "plugin", "pluginId": "record-list", "dataKind": "records",
			"providerId": recordsProviderID,
			"query":      `{"sql":"SELECT title, subtitle, body, metric, status, url, emoji FROM reporting.incident_feed"}`,
			"queryRef":   map[string]any{"id": "local-incident-feed"},
			"unit":       "",
			"config":     map[string]any{"title": "title", "subtitle": "subtitle", "body": "body", "metric": "metric", "status": "status", "url": "url", "emoji": "emoji"},
			"options":    map[string]any{"recordCardStyle": "editorial"},
			"layout":     map[string]any{"x": 6, "y": 20, "w": 6, "h": 4},
		},
	}
}

func richTraceWidgetOptions() map[string]any {
	return map[string]any{
		"traceView":      "waterfall",
		"traceColorMode": "service",
		"traceIconMode":  "icons",
		"traceIcons": []map[string]any{
			{"match": "postgres*", "kind": "icon", "value": "database", "label": "PostgreSQL"},
			{"match": "ledger-db", "kind": "icon", "value": "database", "label": "Ledger DB"},
			{"match": "redis*", "kind": "icon", "value": "cache", "label": "Redis Cache"},
			{"match": "edge-gateway", "kind": "icon", "value": "globe", "label": "Edge Gateway"},
			{"match": "auth-*", "kind": "icon", "value": "shield", "label": "Auth"},
			{"match": "search-*", "kind": "icon", "value": "search", "label": "Search"},
		},
	}
}

func tracingCorrelationAlertRules() []insights.AlertRule {
	return []insights.AlertRule{
		{
			ID:               "checkout-trace-db-span-errors",
			Name:             "Checkout Trace Waterfall: pgxpool.Acquire Span Error Burst",
			Description:      "Fires when OTel trace span errors for checkout-api exceed 2% — correlates directly to Tempo trace 4bf92f35 and canary v2.15.0-rc2 DB pool exhaustion.",
			ProviderID:       "prometheus-local",
			Query:            `100 * sum(rate(traces_spanmetrics_calls_total{service="checkout-api",namespace="commerce",status_code="STATUS_CODE_ERROR"}[5m])) / sum(rate(traces_spanmetrics_calls_total{service="checkout-api",namespace="commerce"}[5m]))`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        2.0,
			Unit:             "%",
			ForMinutes:       0,
			Severity:         "critical",
			Channels:         []string{"webhook", "pagerduty", "slack"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "commerce", Name: "checkout-api"},
			DashboardID:      "tracing-alert-correlation",
			DashboardPanelID: "trace-waterfall",
			Service:          "checkout-api",
			Owner:            "commerce-sre",
			Visual:           &insights.AlertVisualConfig{Emoji: "🧬"},
			RunbookURL:       "https://runbooks.acme.internal/services/checkout-api#trace-db-span-errors",
			Tags:             []string{"tracing", "otel", "pgxpool", "canary", "trace:4bf92f3577b34da6a3ce929d0e0e4736"},
			Labels:           map[string]string{"service": "checkout-api", "namespace": "commerce", "signal": "traces"},
			RunbookSteps: []string{
				"Open Distributed Tracing, Alerts & Event Correlation dashboard and inspect trace 4bf92f3577b34da6a3ce929d0e0e4736",
				"Verify pgxpool.Acquire span event db.pool.wait_timeout (active=12/12, waiting=41) on pod checkout-api-canary-6d9a2e1f8-z8q1",
				"Check Postgres Connection Pool & Lock Contention tree and abort canary rollout v2.15.0-rc2",
			},
		},
		{
			ID:               "checkout-trace-tail-latency",
			Name:             "Distributed Trace Tail Latency > 500ms (Canary)",
			Description:      "Fires when OTel trace p99 span duration breaches 500ms on checkout-api canary pods.",
			ProviderID:       "prometheus-local",
			Query:            `1000 * histogram_quantile(0.99, sum by (le) (rate(traces_spanmetrics_duration_milliseconds_bucket{service="checkout-api",namespace="commerce"}[5m])))`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        500,
			Unit:             "ms",
			ForMinutes:       0,
			Severity:         "warning",
			Channels:         []string{"webhook", "slack"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "commerce", Name: "checkout-api"},
			DashboardID:      "tracing-alert-correlation",
			DashboardPanelID: "trace-latency-heatmap",
			Service:          "checkout-api",
			Owner:            "commerce-sre",
			Visual:           &insights.AlertVisualConfig{Emoji: "🌡️"},
			RunbookURL:       "https://runbooks.acme.internal/services/checkout-api#trace-tail-latency",
			Tags:             []string{"tracing", "tail-latency", "heatmap", "canary"},
			Labels:           map[string]string{"service": "checkout-api", "namespace": "commerce", "signal": "traces"},
			RunbookSteps: []string{
				"Brush the >500ms upper band in Trace Latency Distribution heatmap to pull slow Tempo traces",
				"Compare canary trace 4bf92f35 against stable baseline trace b2f510cd (64ms)",
			},
		},
		{
			ID:               "search-shard-trace-fanout",
			Name:             "Search Fan-out Trace Latency Spike (Shard 3)",
			Description:      "Fires when search-indexer distributed fan-out span duration exceeds 120ms during shard-3 compaction.",
			ProviderID:       "prometheus-local",
			Query:            `1000 * histogram_quantile(0.99, sum by (le) (rate(traces_spanmetrics_duration_milliseconds_bucket{service="search-indexer",namespace="search"}[5m])))`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        120,
			Unit:             "ms",
			ForMinutes:       0,
			Severity:         "warning",
			Channels:         []string{"webhook", "slack"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "search", Name: "search-indexer"},
			DashboardID:      "tracing-alert-correlation",
			DashboardPanelID: "service-call-topology",
			Service:          "search-indexer",
			Owner:            "search-team",
			Visual:           &insights.AlertVisualConfig{Emoji: "🕸️"},
			Tags:             []string{"tracing", "search", "fanout", "shard-3", "trace:c4d218ef92a14b60883e19a044b51e93"},
			Labels:           map[string]string{"service": "search-indexer", "namespace": "search", "signal": "traces"},
			RunbookSteps: []string{
				"Inspect trace c4d218ef92a14b60883e19a044b51e93 to confirm shard-3 compaction stall vs healthy shards 0 & 1",
				"Hold search-indexer canary at 50% until search-indexer-2 compaction finishes",
			},
		},
	}
}

func tracingCorrelationChartEvents(now time.Time) []map[string]any {
	return []map[string]any{
		{
			"id":          "evt-trace-canary-pr418",
			"title":       "PR #418 deployed: checkout-api v2.15.0-rc2 (pgxpool max_conns 64→12)",
			"description": "Commit a93f1c2 rolled out to 25% canary weight on commerce/checkout-api; immediately preceded pgxpool.Acquire span error burst in trace 4bf92f35.",
			"category":    "deployment",
			"severity":    "info",
			"timestamp":   now.Add(-42 * time.Minute).Format(time.RFC3339),
			"tags":        []string{"app:commerce/checkout-api", "commit:a93f1c2", "canary", "tracing"},
			"dashboardId": "tracing-alert-correlation",
			"service":     "checkout-api",
			"author":      "paprika-rollout-controller",
			"source":      "deploy",
		},
		{
			"id":           "evt-trace-incident-band",
			"title":        "Incident: Distributed trace span errors & DB pool exhaustion (commerce/checkout-api)",
			"description":  "Correlated incident window linking canary deploy a93f1c2 → Tempo traces 4bf92f35/7ac81e24 (510ms pgxpool.Acquire wait) → 5 firing alerts across HTTP 5xx, latency, and OTel spanmetrics.",
			"category":     "incident",
			"severity":     "critical",
			"timestamp":    now.Add(-38 * time.Minute).Format(time.RFC3339),
			"endTimestamp": now.Format(time.RFC3339),
			"tags":         []string{"app:commerce/checkout-api", "trace:4bf92f3577b34da6a3ce929d0e0e4736", "pgxpool", "tracing"},
			"dashboardId":  "tracing-alert-correlation",
			"service":      "checkout-api",
			"author":       "paprika-health-controller",
			"source":       "system",
		},
		{
			"id":          "evt-trace-sre-triage",
			"title":       "SRE triage: trace 4bf92f35 isolates 510ms stall to pgxpool.Acquire; rollout held",
			"description": "Confirmed stable v2.14.3 baseline trace b2f510cd completes in 64ms with 0 span errors. Rollout held at step 1 pending pool config revert.",
			"category":    "annotation",
			"severity":    "warning",
			"timestamp":   now.Add(-28 * time.Minute).Format(time.RFC3339),
			"tags":        []string{"app:commerce/checkout-api", "trace:4bf92f3577b34da6a3ce929d0e0e4736", "triage"},
			"dashboardId": "tracing-alert-correlation",
			"service":     "checkout-api",
			"author":      "commerce-sre",
			"source":      "manual",
		},
	}
}
