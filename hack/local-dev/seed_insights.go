package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/benebsworth/paprika/internal/insights"
)

// seedInsightsWorkspace populates the real insights.Server via its own HTTP API
// (so every document passes real schema validation, coverage indexing, revision
// history, alert rule validation, and chart event storage).
func seedInsightsWorkspace(ctx context.Context, insightsURL, token string) error {
	now := time.Now().UTC()
	cli := &http.Client{Timeout: 10 * time.Second}

	recordsProviderID := resolveLocalRecordsProviderID(ctx, cli, insightsURL, token)
	if err := seedInsightsSavedQueries(ctx, cli, insightsURL, token, recordsProviderID); err != nil {
		return err
	}
	if err := seedInsightsDashboards(ctx, cli, insightsURL, token, recordsProviderID); err != nil {
		return err
	}
	if err := seedInsightsAlertRules(ctx, cli, insightsURL, token); err != nil {
		return err
	}
	if err := seedInsightsChartEvents(ctx, cli, insightsURL, token, now); err != nil {
		return err
	}

	// Trigger immediate evaluation across firing + baseline rules so alerts are already
	// firing, correlated, and delivering webhooks on first page load.
	for _, ruleID := range []string{
		"checkout-high-5xx",
		"checkout-p99-latency",
		"checkout-pod-restarts",
		"checkout-trace-db-span-errors",
		"checkout-trace-tail-latency",
		"search-shard-latency",
		"search-shard-trace-fanout",
		"payments-pod-restarts",
		"payments-p99-latency",
		"edge-gateway-errors",
		"inventory-worker-latency",
		"control-plane-p99-latency",
	} {
		if err := insightsReq(ctx, cli, http.MethodPost, insightsURL+"/api/alert-rules/"+ruleID+"/evaluate", token, []byte(`{}`)); err != nil {
			slog.Warn("initial alert evaluation returned error", "rule", ruleID, "error", err)
		}
	}
	// Silence cart-config-drift-errors for 60 minutes to demonstrate Silenced state alongside Firing & Normal.
	if err := insightsReq(ctx, cli, http.MethodPost, insightsURL+"/api/alert-rules/cart-config-drift-errors/silence", token, []byte(`{"minutes":60,"actor":"commerce-sre"}`)); err != nil {
		slog.Warn("initial alert silence returned error", "rule", "cart-config-drift-errors", "error", err)
	}
	return nil
}

func seedInsightsDashboards(ctx context.Context, cli *http.Client, insightsURL, token, recordsProviderID string) error {
	for _, d := range buildSeededDashboards(recordsProviderID) {
		id, ok := d["id"].(string)
		if !ok || id == "" {
			continue
		}
		body, err := json.Marshal(d)
		if err != nil {
			return fmt.Errorf("marshal dashboard %s: %w", id, err)
		}
		if err := insightsReq(ctx, cli, http.MethodPut, insightsURL+"/api/dashboards/"+id, token, body); err != nil {
			return fmt.Errorf("seed dashboard %s: %w", id, err)
		}
	}
	return nil
}

func seedInsightsAlertRules(ctx context.Context, cli *http.Client, insightsURL, token string) error {
	rules := buildSeededAlertRules()
	for i := range rules {
		rule := &rules[i]
		body, err := json.Marshal(rule)
		if err != nil {
			return fmt.Errorf("marshal alert rule %s: %w", rule.ID, err)
		}
		if err := insightsReq(ctx, cli, http.MethodPut, insightsURL+"/api/alert-rules/"+rule.ID, token, body); err != nil {
			return fmt.Errorf("seed alert rule %s: %w", rule.ID, err)
		}
	}
	return nil
}

func seedInsightsChartEvents(ctx context.Context, cli *http.Client, insightsURL, token string, now time.Time) error {
	for _, ev := range buildSeededChartEvents(now) {
		evID, ok := ev["id"].(string)
		if !ok || evID == "" {
			continue
		}
		body, err := json.Marshal(ev)
		if err != nil {
			return fmt.Errorf("marshal chart event %s: %w", evID, err)
		}
		if err := insightsReq(ctx, cli, http.MethodPut, insightsURL+"/api/events/"+evID, token, body); err != nil {
			return fmt.Errorf("seed chart event %s: %w", evID, err)
		}
	}
	return nil
}

func insightsReq(ctx context.Context, cli *http.Client, method, targetURL, token string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build insights request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Paprika-Observe-Token", "paprika-local-observe-token")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Insights-Revision-Author", "paprika-local-seed")
	resp, err := cli.Do(req)
	if err != nil {
		return fmt.Errorf("send insights request %s %s: %w", method, targetURL, err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			slog.Debug("close insights response body failed", "error", closeErr)
		}
	}()
	if resp.StatusCode >= 300 {
		msg, readErr := io.ReadAll(io.LimitReader(resp.Body, 2048))
		if readErr != nil {
			return fmt.Errorf("%s %s returned %d (body unreadable: %w)", method, targetURL, resp.StatusCode, readErr)
		}
		return fmt.Errorf("%s %s returned %d: %s", method, targetURL, resp.StatusCode, string(msg))
	}
	return nil
}

func buildSeededDashboards(recordsProviderID string) []map[string]any {
	return []map[string]any{
		tracingAlertCorrelationDoc(recordsProviderID),
		serviceDashboardDoc(
			"checkout-api-overview",
			"Checkout API — Live Service & Canary Overview",
			"Commerce",
			"commerce",
			"commerce",
			"checkout-api",
			"Real-time RED metrics, canary traffic weight, pod restarts, and distributed traces correlated to checkout-api health checks and rollouts.",
		),
		serviceDashboardDoc(
			"payments-ledger-overview",
			"Payments Ledger — Blue-Green & Settlement SLO",
			"Payments",
			"payments",
			"payments",
			"payments-ledger",
			"Live settlement request rate, error ratio, latency quantiles, and resource saturation for payments-ledger.",
		),
		serviceDashboardDoc(
			"platform-edge-gateway",
			"Edge Gateway — Global Ingress & Saturation",
			"Platform",
			"platform",
			"platform",
			"edge-gateway",
			"Global edge ingress throughput, status breakdown, p99 latency, and compute utilization.",
		),
		serviceDashboardDoc(
			"search-indexer-overview",
			"Search Indexer — Shard Throughput & Latency",
			"Search",
			"search",
			"search",
			"search-indexer",
			"Catalog indexing throughput, error ratio, latency, and stateful shard memory usage.",
		),
		serviceDashboardDoc(
			"cart-service-overview",
			"Cart Service — Cache Routing & Error Guard",
			"Commerce",
			"commerce",
			"commerce",
			"cart-service",
			"Live cart checkout throughput, 5xx error ratio, p99 latency, and adaptive cache routing traces.",
		),
		serviceDashboardDoc(
			"inventory-worker-overview",
			"Inventory Worker — Reservation Throughput & Latency",
			"Commerce",
			"commerce",
			"commerce",
			"inventory-worker",
			"Asynchronous stock reservation processing rate, error ratio, p99 latency, and distributed traces.",
		),
		fleetGoldenSignalsDoc(),
	}
}

func serviceDashboardDoc(id, title, folder, project, namespace, service, description string) map[string]any {
	return map[string]any{
		"schemaVersion":   1,
		"id":              id,
		"title":           title,
		"description":     description,
		"folder":          folder,
		"project":         project,
		"timeRange":       "1h",
		"refreshInterval": 15,
		"variables": []map[string]any{
			{"name": "service", "label": "Service", "defaultValue": service},
			{"name": "namespace", "label": "Namespace", "defaultValue": namespace},
		},
		"covers": map[string]any{
			"applications":  []map[string]any{{"namespace": namespace, "name": service}},
			"variables":     map[string]string{"service": "name", "namespace": "namespace"},
			"summaryWidget": "error-ratio",
		},
		"widgets": append(serviceKPIWidgets(), serviceDetailWidgets()...),
	}
}

func serviceKPIWidgets() []map[string]any {
	return []map[string]any{
		{
			"id": "request-rate", "title": "Request rate", "type": "stat",
			"providerId": "prometheus-local",
			"query":      `sum(rate(http_requests_total{service=~{{service}},namespace={{namespace}}}[5m]))`,
			"unit":       "req/s",
			"options":    map[string]any{"decimals": 1, "showSparkline": true},
			"layout":     map[string]any{"x": 0, "y": 0, "w": 3, "h": 2},
		},
		{
			"id": "error-ratio-stat", "title": "5xx error ratio", "type": "stat",
			"providerId": "prometheus-local",
			"query":      `100 * sum(rate(http_requests_total{service=~{{service}},namespace={{namespace}},code=~"5.."}[5m])) / sum(rate(http_requests_total{service=~{{service}},namespace={{namespace}}}[5m]))`,
			"unit":       "%",
			"options": map[string]any{
				"decimals": 2, "showSparkline": true,
				"thresholds": []map[string]any{
					{"value": 0, "status": "ok"},
					{"value": 1, "status": "warning"},
					{"value": 5, "status": "critical"},
				},
			},
			"layout": map[string]any{"x": 3, "y": 0, "w": 3, "h": 2},
		},
		{
			"id": "p99-latency-stat", "title": "p99 latency", "type": "stat",
			"providerId": "prometheus-local",
			"query":      `1000 * histogram_quantile(0.99, sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}},namespace={{namespace}}}[5m])))`,
			"unit":       "ms",
			"options": map[string]any{
				"decimals": 0, "showSparkline": true,
				"thresholds": []map[string]any{
					{"value": 0, "status": "ok"},
					{"value": 180, "status": "warning"},
					{"value": 300, "status": "critical"},
				},
			},
			"layout": map[string]any{"x": 6, "y": 0, "w": 3, "h": 2},
		},
		{
			"id": "canary-weight-stat", "title": "Canary weight", "type": "plugin",
			"pluginId":   "threshold-gauge",
			"dataKind":   "metrics",
			"providerId": "prometheus-local",
			"query":      `paprika_rollout_canary_weight{service=~{{service}},namespace={{namespace}}}`,
			"unit":       "%",
			"config":     map[string]any{"display": "segmented", "orientation": "horizontal", "segments": 20, "showThresholds": false},
			"options":    map[string]any{"min": 0, "max": 100, "decimals": 0},
			"layout":     map[string]any{"x": 9, "y": 0, "w": 3, "h": 2},
		},
	}
}

func serviceDetailWidgets() []map[string]any {
	return []map[string]any{
		{
			"id": "error-ratio", "title": "Error ratio over time (alert correlated)", "type": "timeseries",
			"providerId": "prometheus-local",
			"query":      `100 * sum(rate(http_requests_total{service=~{{service}},namespace={{namespace}},code=~"5.."}[5m])) / sum(rate(http_requests_total{service=~{{service}},namespace={{namespace}}}[5m]))`,
			"unit":       "%",
			"options": map[string]any{
				"min": 0, "decimals": 2,
				"thresholds": []map[string]any{
					{"value": 0, "status": "ok"},
					{"value": 1, "status": "warning", "label": "Warn 1%"},
					{"value": 5, "status": "critical", "label": "Crit 5%"},
				},
			},
			"layout": map[string]any{"x": 0, "y": 2, "w": 6, "h": 4},
		},
		{
			"id": "requests-by-status", "title": "Requests by HTTP status class", "type": "timeseries",
			"providerId": "prometheus-local",
			"query":      `sum by (status) (label_replace(rate(http_requests_total{service=~{{service}},namespace={{namespace}}}[5m]), "status", "${1}xx", "code", "([0-9]).."))`,
			"unit":       "req/s",
			"options": map[string]any{
				"min": 0, "decimals": 1,
				"seriesColors": []map[string]any{
					{"label": "status", "value": "2xx", "role": "success"},
					{"label": "status", "value": "4xx", "role": "client-error"},
					{"label": "status", "value": "5xx", "role": "server-error"},
				},
			},
			"layout": map[string]any{"x": 6, "y": 2, "w": 6, "h": 4},
		},
		{
			"id": "latency", "title": "Latency quantiles (p50 / p95 / p99)", "type": "timeseries",
			"providerId": "prometheus-local",
			"query":      `label_replace(histogram_quantile(0.50, sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}},namespace={{namespace}}}[5m]))), "quantile", "p50", "", "") or label_replace(histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}},namespace={{namespace}}}[5m]))), "quantile", "p95", "", "") or label_replace(histogram_quantile(0.99, sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}},namespace={{namespace}}}[5m]))), "quantile", "p99", "", "")`,
			"unit":       "s",
			"options": map[string]any{
				"min": 0, "decimals": 3,
				"seriesColors": []map[string]any{
					{"label": "quantile", "value": "p50", "role": "p50"},
					{"label": "quantile", "value": "p95", "role": "p95"},
					{"label": "quantile", "value": "p99", "role": "p99"},
				},
			},
			"layout": map[string]any{"x": 0, "y": 6, "w": 6, "h": 4},
		},
		{
			"id": "recent-traces", "title": "Distributed traces (Tempo waterfall)", "type": "traces",
			"providerId": "tempo-local",
			"query":      `{ resource.service.name = {{service}} }`,
			"unit":       "ms",
			"options":    richTraceWidgetOptions(),
			"layout":     map[string]any{"x": 6, "y": 6, "w": 6, "h": 4},
		},
	}
}

func fleetGoldenSignalsDoc() map[string]any {
	return map[string]any{
		"schemaVersion":   1,
		"id":              "fleet-golden-signals",
		"title":           "Fleet Golden Signals — Multi-Service Overview",
		"description":     "Cross-namespace request rate, error ratio, latency, and CPU utilization across all mocked Kubernetes services.",
		"folder":          "Platform",
		"project":         "platform",
		"timeRange":       "1h",
		"refreshInterval": 15,
		"covers": map[string]any{
			"applications":  []map[string]any{{"namespace": "platform", "name": "paprika-control-plane"}},
			"summaryWidget": "fleet-errors",
		},
		"widgets": []map[string]any{
			{
				"id": "fleet-rps", "title": "Fleet throughput by service", "type": "timeseries",
				"providerId": "prometheus-local",
				"query":      `sum by (service) (rate(http_requests_total[5m]))`,
				"unit":       "req/s",
				"options":    map[string]any{"min": 0, "decimals": 1},
				"layout":     map[string]any{"x": 0, "y": 0, "w": 6, "h": 4},
			},
			{
				"id": "fleet-errors", "title": "5xx error ratio by service", "type": "timeseries",
				"providerId": "prometheus-local",
				"query":      `100 * sum by (service) (rate(http_requests_total{code=~"5.."}[5m])) / sum by (service) (rate(http_requests_total[5m]))`,
				"unit":       "%",
				"options": map[string]any{
					"min": 0, "decimals": 2,
					"thresholds": []map[string]any{
						{"value": 0, "status": "ok"},
						{"value": 1, "status": "warning"},
						{"value": 5, "status": "critical"},
					},
				},
				"layout": map[string]any{"x": 6, "y": 0, "w": 6, "h": 4},
			},
			{
				"id": "fleet-cpu", "title": "CPU cores by service", "type": "bar",
				"providerId": "prometheus-local",
				"query":      `sum by (service) (rate(container_cpu_usage_seconds_total[5m]))`,
				"unit":       "cores",
				"options":    map[string]any{"min": 0, "decimals": 2},
				"layout":     map[string]any{"x": 0, "y": 4, "w": 6, "h": 4},
			},
			{
				"id": "fleet-memory", "title": "Working set memory by service", "type": "bar",
				"providerId": "prometheus-local",
				"query":      `sum by (service) (container_memory_working_set_bytes)`,
				"unit":       "bytes",
				"options":    map[string]any{"min": 0},
				"layout":     map[string]any{"x": 6, "y": 4, "w": 6, "h": 4},
			},
		},
	}
}

func buildSeededAlertRules() []insights.AlertRule {
	all := make([]insights.AlertRule, 0, 11)
	all = append(all, checkoutAlertRules()...)
	all = append(all, tracingCorrelationAlertRules()...)
	all = append(all, searchAndCartAlertRules()...)
	all = append(all, fleetAlertRules()...)
	all = append(all, workerAndControlPlaneAlertRules()...)
	return all
}

func checkoutAlertRules() []insights.AlertRule {
	return []insights.AlertRule{
		{
			ID:               "checkout-high-5xx",
			Name:             "Checkout API High 5xx Error Rate",
			Description:      "Fires when checkout-api 5xx error ratio exceeds 2.0% during active canary or steady-state traffic.",
			ProviderID:       "prometheus-local",
			Query:            `100 * sum(rate(http_requests_total{service="checkout-api",namespace="commerce",code=~"5.."}[5m])) / sum(rate(http_requests_total{service="checkout-api",namespace="commerce"}[5m]))`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        2.0,
			Unit:             "%",
			ForMinutes:       0,
			Severity:         "critical",
			Channels:         []string{"webhook", "slack", "pagerduty"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "commerce", Name: "checkout-api"},
			DashboardID:      "checkout-api-overview",
			DashboardPanelID: "error-ratio",
			Service:          "checkout-api",
			Owner:            "commerce-sre",
			Visual:           &insights.AlertVisualConfig{Emoji: "🔥"},
			RunbookURL:       "https://runbooks.acme.internal/services/checkout-api#high-5xx",
			Tags:             []string{"canary", "checkout", "slo", "pgxpool"},
			Labels:           map[string]string{"service": "checkout-api", "namespace": "commerce", "team": "commerce"},
			Grouping:         &insights.AlertGroupingConfig{GroupBy: []string{"service", "namespace"}, RepeatIntervalMinutes: 15, Deduplicate: true},
			RunbookSteps: []string{
				"Inspect checkout-api canary pod logs (checkout-api-canary-6d9a2e1f8-z8q1) for pgxpool timeout errors",
				"Review Rollout checkout-api-rollout decision receipt and AnalysisRun measurements",
				"Abort rollout to drain 25% canary traffic back to stable v2.14.3",
				"Verify 5xx ratio returns below 0.5% on Checkout API Overview dashboard",
			},
		},
		{
			ID:               "checkout-p99-latency",
			Name:             "Checkout API p99 Latency SLO Breach",
			Description:      "Fires when checkout-api p99 latency exceeds 250ms.",
			ProviderID:       "prometheus-local",
			Query:            `1000 * histogram_quantile(0.99, sum by (le) (rate(http_request_duration_seconds_bucket{service="checkout-api",namespace="commerce"}[5m])))`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        250,
			Unit:             "ms",
			ForMinutes:       0,
			Severity:         "warning",
			Channels:         []string{"webhook", "slack"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "commerce", Name: "checkout-api"},
			DashboardID:      "checkout-api-overview",
			DashboardPanelID: "latency",
			Service:          "checkout-api",
			Owner:            "commerce-sre",
			Visual:           &insights.AlertVisualConfig{Emoji: "⏱️"},
			RunbookURL:       "https://runbooks.acme.internal/services/checkout-api#latency",
			Tags:             []string{"latency", "checkout", "pgxpool"},
			Labels:           map[string]string{"service": "checkout-api", "namespace": "commerce"},
			RunbookSteps: []string{
				"Open Checkout API Overview latency panel and Tempo trace waterfall to isolate downstream DB contention",
				"Compare canary vs stable Pyroscope CPU profile in Workbenches for pgxpool.Acquire hot spots",
			},
		},
		{
			ID:               "checkout-pod-restarts",
			Name:             "Checkout API Canary Pod Restart Loop",
			Description:      "Fires when checkout-api canary container restarts exceed 2 within the evaluation window.",
			ProviderID:       "prometheus-local",
			Query:            `sum(kube_pod_container_status_restarts_total{service="checkout-api",namespace="commerce"})`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        2,
			Unit:             "restarts",
			ForMinutes:       0,
			Severity:         "critical",
			Channels:         []string{"webhook", "pagerduty"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "commerce", Name: "checkout-api"},
			DashboardID:      "checkout-api-overview",
			DashboardPanelID: "error-ratio",
			Service:          "checkout-api",
			Owner:            "commerce-sre",
			Visual:           &insights.AlertVisualConfig{Emoji: "💥"},
			Tags:             []string{"crashloop", "canary", "checkout"},
			Labels:           map[string]string{"service": "checkout-api", "namespace": "commerce"},
			RunbookSteps: []string{
				"Open checkout-api Resources tab and inspect checkout-api-canary-6d9a2e1f8-z8q1 Warning events",
				"Abort rollout or scale canary replicas to 0",
			},
		},
	}
}

func searchAndCartAlertRules() []insights.AlertRule {
	return []insights.AlertRule{
		{
			ID:               "search-shard-latency",
			Name:             "Search Indexer Shard Latency Elevated",
			Description:      "Fires when search-indexer p99 query latency exceeds 120ms during canary or shard rebalance.",
			ProviderID:       "prometheus-local",
			Query:            `1000 * histogram_quantile(0.99, sum by (le) (rate(http_request_duration_seconds_bucket{service="search-indexer",namespace="search"}[5m])))`,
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
			DashboardID:      "search-indexer-overview",
			DashboardPanelID: "latency",
			Service:          "search-indexer",
			Owner:            "search-team",
			Visual:           &insights.AlertVisualConfig{Emoji: "🔎"},
			Tags:             []string{"search", "latency", "shard"},
			Labels:           map[string]string{"service": "search-indexer", "namespace": "search"},
			RunbookSteps: []string{
				"Inspect StatefulSet search-indexer-2 pod readiness and shard compaction progress",
				"Check Search Indexer Overview latency quantiles before advancing canary past 50%",
			},
		},
		{
			ID:               "cart-config-drift-errors",
			Name:             "Cart Service Config Drift Error Guard",
			Description:      "Monitors cart-service 5xx ratio during adaptive cache v2 rollout (temporarily silenced during maintenance).",
			ProviderID:       "prometheus-local",
			Query:            `100 * sum(rate(http_requests_total{service="cart-service",namespace="commerce",code=~"5.."}[5m])) / sum(rate(http_requests_total{service="cart-service",namespace="commerce"}[5m]))`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        1.0,
			Unit:             "%",
			ForMinutes:       0,
			Severity:         "warning",
			Channels:         []string{"slack"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "commerce", Name: "cart-service"},
			DashboardID:      "cart-service-overview",
			DashboardPanelID: "error-ratio",
			Service:          "cart-service",
			Owner:            "commerce-sre",
			Tags:             []string{"cart", "drift", "maintenance"},
			Labels:           map[string]string{"service": "cart-service", "namespace": "commerce"},
			RunbookSteps:     []string{"Review OutOfSync diff on commerce/cart-service and apply Sync to converge ROUTING_MODE"},
		},
	}
}

func fleetAlertRules() []insights.AlertRule {
	return []insights.AlertRule{
		{
			ID:               "payments-pod-restarts",
			Name:             "Payments Ledger Pod Restart Storm",
			Description:      "Fires when payments-ledger pod restarts exceed 2 within the evaluation window.",
			ProviderID:       "prometheus-local",
			Query:            `sum(kube_pod_container_status_restarts_total{service="payments-ledger",namespace="payments"})`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        2,
			Unit:             "restarts",
			ForMinutes:       0,
			Severity:         "critical",
			Channels:         []string{"webhook", "pagerduty"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "payments", Name: "payments-ledger"},
			DashboardID:      "payments-ledger-overview",
			DashboardPanelID: "error-ratio",
			Service:          "payments-ledger",
			Owner:            "payments-core",
			Tags:             []string{"oom", "payments"},
			Labels:           map[string]string{"service": "payments-ledger", "namespace": "payments"},
			RunbookSteps:     []string{"Trigger Blue-Green Switchback on payments-ledger-rollout if OOMKills occur on preview"},
		},
		{
			ID:               "payments-p99-latency",
			Name:             "Payments Ledger Settlement p99 Latency",
			Description:      "Fires when payments-ledger p99 settlement latency exceeds 150ms.",
			ProviderID:       "prometheus-local",
			Query:            `1000 * histogram_quantile(0.99, sum by (le) (rate(http_request_duration_seconds_bucket{service="payments-ledger",namespace="payments"}[5m])))`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        150,
			Unit:             "ms",
			ForMinutes:       0,
			Severity:         "warning",
			Channels:         []string{"webhook"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "payments", Name: "payments-ledger"},
			DashboardID:      "payments-ledger-overview",
			DashboardPanelID: "latency",
			Service:          "payments-ledger",
			Owner:            "payments-core",
			Tags:             []string{"latency", "payments"},
			Labels:           map[string]string{"service": "payments-ledger", "namespace": "payments"},
		},
		{
			ID:               "edge-gateway-errors",
			Name:             "Edge Gateway Elevated 5xx Rate",
			Description:      "Fires when edge-gateway 5xx ratio exceeds 1.5%.",
			ProviderID:       "prometheus-local",
			Query:            `100 * sum(rate(http_requests_total{service="edge-gateway",namespace="platform",code=~"5.."}[5m])) / sum(rate(http_requests_total{service="edge-gateway",namespace="platform"}[5m]))`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        1.5,
			Unit:             "%",
			ForMinutes:       0,
			Severity:         "warning",
			Channels:         []string{"webhook"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "platform", Name: "edge-gateway"},
			DashboardID:      "platform-edge-gateway",
			DashboardPanelID: "error-ratio",
			Service:          "edge-gateway",
			Owner:            "platform-infra",
			Tags:             []string{"edge", "ingress"},
			Labels:           map[string]string{"service": "edge-gateway", "namespace": "platform"},
		},
	}
}

func workerAndControlPlaneAlertRules() []insights.AlertRule {
	return []insights.AlertRule{
		{
			ID:               "inventory-worker-latency",
			Name:             "Inventory Worker Reservation p99 Latency",
			Description:      "Fires when inventory-worker p99 reservation latency exceeds 200ms.",
			ProviderID:       "prometheus-local",
			Query:            `1000 * histogram_quantile(0.99, sum by (le) (rate(http_request_duration_seconds_bucket{service="inventory-worker",namespace="commerce"}[5m])))`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        200,
			Unit:             "ms",
			ForMinutes:       0,
			Severity:         "warning",
			Channels:         []string{"webhook"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "commerce", Name: "inventory-worker"},
			DashboardID:      "inventory-worker-overview",
			DashboardPanelID: "latency",
			Service:          "inventory-worker",
			Owner:            "commerce-sre",
			Tags:             []string{"latency", "inventory"},
			Labels:           map[string]string{"service": "inventory-worker", "namespace": "commerce"},
		},
		{
			ID:               "control-plane-p99-latency",
			Name:             "Paprika Control Plane API p99 Latency",
			Description:      "Fires when paprika-control-plane API p99 latency exceeds 150ms.",
			ProviderID:       "prometheus-local",
			Query:            `1000 * histogram_quantile(0.99, sum by (le) (rate(http_request_duration_seconds_bucket{service="paprika-control-plane",namespace="platform"}[5m])))`,
			Kind:             "metrics",
			Operator:         ">",
			Threshold:        150,
			Unit:             "ms",
			ForMinutes:       0,
			Severity:         "warning",
			Channels:         []string{"webhook"},
			EmitChartEvents:  true,
			Enabled:          true,
			State:            "normal",
			Application:      &insights.AlertApplicationRef{Namespace: "platform", Name: "paprika-control-plane"},
			DashboardID:      "fleet-golden-signals",
			DashboardPanelID: "fleet-errors",
			Service:          "paprika-control-plane",
			Owner:            "platform-infra",
			Tags:             []string{"control-plane", "slo"},
			Labels:           map[string]string{"service": "paprika-control-plane", "namespace": "platform"},
		},
	}
}

func buildSeededChartEvents(now time.Time) []map[string]any {
	out := tracingCorrelationChartEvents(now)
	out = append(out, checkoutAndSearchChartEvents(now)...)
	out = append(out, fleetChartEvents(now)...)
	return out
}

func checkoutAndSearchChartEvents(now time.Time) []map[string]any {
	return []map[string]any{
		{
			"id":          "evt-checkout-canary-start",
			"title":       "Canary rollout v2.15.0-rc2 shifted to 25%",
			"description": "Rollout commerce/checkout-api-rollout advanced to step 2 (25% weight) on checkout-api-canary-6d9a2e1f8.",
			"category":    "deployment",
			"severity":    "info",
			"timestamp":   now.Add(-15 * time.Minute).Format(time.RFC3339),
			"tags":        []string{"rollout", "canary", "checkout", "checkout-api"},
			"dashboardId": "checkout-api-overview",
			"service":     "checkout-api",
			"author":      "paprika-rollout-controller",
			"source":      "deploy",
		},
		{
			"id":           "evt-checkout-db-incident",
			"title":        "Checkout API Postgres connection pool exhaustion",
			"description":  "Active incident window: canary v2.15.0-rc2 exhausted 20-conn pgxpool causing 12.4% HTTP 503s and 640ms p99 latency.",
			"category":     "incident",
			"severity":     "critical",
			"timestamp":    now.Add(-12 * time.Minute).Format(time.RFC3339),
			"endTimestamp": now.Add(-1 * time.Minute).Format(time.RFC3339),
			"tags":         []string{"incident", "canary", "checkout", "pgxpool", "slo"},
			"dashboardId":  "checkout-api-overview",
			"service":      "checkout-api",
			"author":       "paprika-health-controller",
			"source":       "system",
		},
		{
			"id":          "evt-checkout-probe-degraded",
			"title":       "checkout-api deepcheck probe failed (HTTP 503)",
			"description": "Pod checkout-api-canary-6d9a2e1f8-z8q1 reported pgxpool acquire timeout; AnalysisRun checkout-api-canary-check blocked promotion.",
			"category":    "incident",
			"severity":    "critical",
			"timestamp":   now.Add(-8 * time.Minute).Format(time.RFC3339),
			"tags":        []string{"healthcheck", "crashloop", "checkout", "pgxpool"},
			"dashboardId": "checkout-api-overview",
			"service":     "checkout-api",
			"author":      "paprika-health-controller",
			"source":      "system",
		},
		{
			"id":          "evt-search-canary-50",
			"title":       "Search Indexer canary v1.12.0 shifted to 50%",
			"description": "Rollout search/search-indexer-rollout entered step 3 (50% traffic) while shard-2 completes index compaction.",
			"category":    "deployment",
			"severity":    "info",
			"timestamp":   now.Add(-20 * time.Minute).Format(time.RFC3339),
			"tags":        []string{"rollout", "search", "shard"},
			"dashboardId": "search-indexer-overview",
			"service":     "search-indexer",
			"author":      "paprika-rollout-controller",
			"source":      "deploy",
		},
		{
			"id":           "evt-search-shard-rebalance",
			"title":        "Search Indexer shard-2 compaction latency elevation",
			"description":  "StatefulSet pod search-indexer-2 compaction lock increased p99 query latency to 142ms (>120ms warning threshold).",
			"category":     "incident",
			"severity":     "warning",
			"timestamp":    now.Add(-16 * time.Minute).Format(time.RFC3339),
			"endTimestamp": now.Add(-3 * time.Minute).Format(time.RFC3339),
			"tags":         []string{"search", "latency", "shard"},
			"dashboardId":  "search-indexer-overview",
			"service":      "search-indexer",
			"author":       "paprika-health-controller",
			"source":       "system",
		},
	}
}

func fleetChartEvents(now time.Time) []map[string]any {
	return []map[string]any{
		{
			"id":          "evt-payments-bg-preview",
			"title":       "Blue-Green preview v4.9.0 verified healthy",
			"description": "payments-ledger-preview passed automated latency & error checks; ready for operator Promote.",
			"category":    "deployment",
			"severity":    "info",
			"timestamp":   now.Add(-9 * time.Minute).Format(time.RFC3339),
			"tags":        []string{"rollout", "blue-green", "payments"},
			"dashboardId": "payments-ledger-overview",
			"service":     "payments-ledger",
			"author":      "paprika-rollout-controller",
			"source":      "deploy",
		},
		{
			"id":          "evt-cart-drift-detected",
			"title":       "Cart Service manifest drift flagged (ROUTING_MODE)",
			"description": "Live replicas=2 & ROUTING_MODE=strict drifted from desired snapshot replicas=3 & adaptive-cache-v2; alert silenced during rollout.",
			"category":    "maintenance",
			"severity":    "info",
			"timestamp":   now.Add(-25 * time.Minute).Format(time.RFC3339),
			"tags":        []string{"cart", "drift", "maintenance"},
			"dashboardId": "checkout-api-overview",
			"service":     "cart-service",
			"author":      "commerce-sre",
			"source":      "manual",
		},
		{
			"id":          "evt-edge-rollout-complete",
			"title":       "Edge Gateway v3.4.0 canary promoted to 100%",
			"description": "All 4 canary stages passed SLO gates (0.22% error rate, 28ms p99 latency).",
			"category":    "release",
			"severity":    "info",
			"timestamp":   now.Add(-42 * time.Minute).Format(time.RFC3339),
			"tags":        []string{"edge", "ingress", "release"},
			"dashboardId": "platform-edge-gateway",
			"service":     "edge-gateway",
			"author":      "paprika-rollout-controller",
			"source":      "deploy",
		},
	}
}
