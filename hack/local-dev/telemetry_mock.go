package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	promServiceSelectorRe   = regexp.MustCompile(`service\s*=~?\s*"([^"]+)"`)
	promNamespaceSelectorRe = regexp.MustCompile(`namespace\s*=~?\s*"([^"]+)"`)
)

type localTelemetryServer struct {
	sim    *SimState
	url    string
	server *http.Server
}

func startLocalTelemetryServer(ctx context.Context, sim *SimState, observeMCP http.Handler) (*localTelemetryServer, error) {
	t := &localTelemetryServer{sim: sim}
	mux := http.NewServeMux()

	// Direct Prometheus HTTP API (used by Insights direct provider + alert evaluator)
	mux.HandleFunc("/api/v1/query_range", t.handlePromQueryRange)
	mux.HandleFunc("/api/v1/query", t.handlePromInstantQuery)
	mux.HandleFunc("/api/v1/labels", t.handlePromLabels)
	mux.HandleFunc("/api/v1/label/", t.handlePromLabelValues)
	mux.HandleFunc("/api/v1/series", t.handlePromSeries)
	mux.HandleFunc("/api/v1/metadata", t.handlePromMetadata)

	// Direct Tempo HTTP API (used by Insights trace widgets & trace waterfall)
	mux.HandleFunc("/api/search/tags", t.handleTempoTags)
	mux.HandleFunc("/api/search/tag/", t.handleTempoTagValues)
	mux.HandleFunc("/api/search", t.handleTempoSearch)
	mux.HandleFunc("/api/traces/", t.handleTempoTraceDetail)

	// Direct Loki HTTP API (used by real Observe Gateway Loki connector & query_logs MCP tool)
	mux.HandleFunc("/loki/api/v1/query_range", t.handleLokiQueryRange)
	mux.HandleFunc("/loki/api/v1/labels", t.handleLokiLabels)
	mux.HandleFunc("/loki/api/v1/label/", t.handleLokiLabelValues)

	// Direct Pyroscope HTTP API (used by real Observe Gateway Pyroscope connector)
	mux.HandleFunc("/pyroscope/render", t.handlePyroscopeRender)

	// Local Observe Gateway REST API (used by Insights Log Explorer, Related Logs,
	// Pyroscope Profile Compare, and Universal Gateway Metadata Bridge)
	mux.HandleFunc("/observe/api/providers", t.handleObserveProviders)
	mux.HandleFunc("/observe/api/query", t.handleObserveQuery)
	mux.HandleFunc("/observe/api/explore", t.handleObserveExplore)
	// Insights reads its shared connection over MCP. That answer comes from the real Observe server of this stack.
	mux.Handle("/observe/mcp", observeMCP)

	// Local Alert Webhook Receiver (captures HMAC-SHA256 deliveries from Insights Alert Evaluator)
	mux.HandleFunc("/local-webhook/alerts", t.handleAlertWebhook)

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen telemetry mock: %w", err)
	}
	t.url = "http://" + ln.Addr().String()
	t.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if srvErr := t.server.Serve(ln); srvErr != nil && !errors.Is(srvErr, http.ErrServerClosed) {
			slog.Warn("telemetry mock server stopped", "error", srvErr)
		}
	}()
	return t, nil
}

func (t *localTelemetryServer) Close() error {
	if t.server == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := t.server.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("shutdown telemetry server: %w", err)
	}
	return nil
}

// ServePodLogs handles /api/v1/namespaces/{ns}/pods/{pod}/log through the K8s
// pod-log proxy, emitting live structured JSON logs correlated with each pod's
// application, container, and active incident state, including follow=true streaming.
func (t *localTelemetryServer) ServePodLogs(w http.ResponseWriter, r *http.Request, namespace, podName string) {
	opts := parsePodLogOptions(r)
	app := t.resolvePodApp(namespace, podName)
	isCanary := strings.Contains(podName, "-canary-") || strings.Contains(podName, "-preview-")

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)

	if strings.Contains(podName, stepPodMarker) {
		if err := writeStepLog(w, podName); err != nil {
			slog.Debug("step log write failed", "pod", podName, "error", err)
		}
		return
	}

	flusher, canFlush := w.(http.Flusher)
	if !writeHistoricalPodLogs(w, &app, podName, opts, isCanary) {
		return
	}
	if canFlush {
		flusher.Flush()
	}
	if !opts.follow {
		return
	}
	t.streamFollowingPodLogs(w, r, flusher, canFlush, namespace, podName, opts, isCanary)
}

type podLogOptions struct {
	container  string
	follow     bool
	timestamps bool
	tailLines  int
}

func parsePodLogOptions(r *http.Request) podLogOptions {
	q := r.URL.Query()
	tailLines := 40
	if raw := strings.TrimSpace(q.Get("tailLines")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			tailLines = n
		}
	}
	return podLogOptions{
		container:  strings.TrimSpace(q.Get("container")),
		follow:     strings.EqualFold(q.Get("follow"), "true"),
		timestamps: strings.EqualFold(q.Get("timestamps"), "true"),
		tailLines:  tailLines,
	}
}

func writeHistoricalPodLogs(w io.Writer, app *AppTelemetryProfile, podName string, opts podLogOptions, isCanary bool) bool {
	now := time.Now().UTC()
	for i := opts.tailLines; i >= 1; i-- {
		ts := now.Add(-time.Duration(i*3) * time.Second)
		line := formatPodLogLine(ts, app, podName, opts.container, isCanary, i, opts.timestamps)
		if _, err := io.WriteString(w, line+"\n"); err != nil {
			return false
		}
	}
	return true
}

func (t *localTelemetryServer) streamFollowingPodLogs(
	w io.Writer,
	r *http.Request,
	flusher http.Flusher,
	canFlush bool,
	namespace, podName string,
	opts podLogOptions,
	isCanary bool,
) {
	ticker := time.NewTicker(1200 * time.Millisecond)
	defer ticker.Stop()
	seq := 0
	for {
		select {
		case <-r.Context().Done():
			return
		case tickTime := <-ticker.C:
			seq++
			liveApp := t.resolvePodApp(namespace, podName)
			line := formatPodLogLine(tickTime.UTC(), &liveApp, podName, opts.container, isCanary, seq, opts.timestamps)
			if _, err := io.WriteString(w, line+"\n"); err != nil {
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
	}
}

func (t *localTelemetryServer) resolvePodApp(namespace, podName string) AppTelemetryProfile {
	all := t.sim.AllApps()
	for i := range all {
		if all[i].Namespace == namespace && strings.HasPrefix(podName, all[i].Name) {
			return all[i]
		}
	}
	return AppTelemetryProfile{
		Namespace: namespace, Name: podName, BaseRPS: 25, ErrorRatePct: 0.1, P99LatencyMs: 32, Healthy: true,
	}
}

func formatPodLogLine(
	ts time.Time,
	app *AppTelemetryProfile,
	podName, container string,
	isCanary bool,
	seq int,
	prependKubeTS bool,
) string {
	traceID := fmt.Sprintf("4bf92f3577b34da6a3ce929d%08x", (ts.Unix()+int64(seq))&0xffffffff)
	spanID := fmt.Sprintf("00f067aa%08x", (ts.UnixNano()+int64(seq))&0xffffffff)
	body := formatContainerLogBody(ts, app, podName, container, isCanary, seq, traceID, spanID)
	if prependKubeTS {
		return ts.Format(time.RFC3339Nano) + " " + body
	}
	return body
}

func formatContainerLogBody(
	ts time.Time,
	app *AppTelemetryProfile,
	podName, container string,
	isCanary bool,
	seq int,
	traceID, spanID string,
) string {
	if container == "envoy-proxy" {
		return formatEnvoyLogBody(ts, app, podName, isCanary, seq, traceID)
	}
	if container == "pgbouncer" {
		return fmt.Sprintf(`{"ts":"%s","level":"info","component":"pgbouncer","pod":"%s","pool":"ledger_primary","active_conns":14,"waiting_clients":0,"avg_query_ms":4.2}`,
			ts.Format(time.RFC3339Nano), podName)
	}
	ver := app.StableImage
	if isCanary && app.CanaryImage != "" {
		ver = app.CanaryImage
	}
	if !app.Healthy {
		if app.IncidentCode == "OOM_CRASHLOOP" {
			return fmt.Sprintf(`{"ts":"%s","level":"error","service":"%s","pod":"%s","image":"%s","msg":"fatal error: runtime: out of memory allocating 134217728-byte heap arena (RSS 1018Mi/1024Mi limit)","restarts":%d,"trace_id":"%s","span_id":"%s"}`,
				ts.Format(time.RFC3339Nano), app.Name, podName, ver, app.PodRestarts, traceID, spanID)
		}
		if isCanary || seq%2 == 0 {
			return fmt.Sprintf(`{"ts":"%s","level":"error","service":"%s","pod":"%s","image":"%s","status":503,"latency_ms":%.0f,"msg":"pgxpool acquire timeout after 500ms (max_conns=20 active=20 waiting=48): %s","trace_id":"%s","span_id":"%s"}`,
				ts.Format(time.RFC3339Nano), app.Name, podName, ver, app.P99LatencyMs, app.DegradedReason, traceID, spanID)
		}
	}
	if seq%5 == 0 {
		return fmt.Sprintf(`{"ts":"%s","level":"info","service":"%s","pod":"%s","image":"%s","path":"/deepcheck","status":200,"latency_ms":14,"db_pool":"ok","msg":"health probe ok"}`,
			ts.Format(time.RFC3339Nano), app.Name, podName, ver)
	}
	return fmt.Sprintf(`{"ts":"%s","level":"info","service":"%s","pod":"%s","image":"%s","method":"POST","path":"/api/v2/execute","status":200,"latency_ms":%.1f,"trace_id":"%s","span_id":"%s","msg":"request completed"}`,
		ts.Format(time.RFC3339Nano), app.Name, podName, ver, max(6.0, app.P99LatencyMs*0.32), traceID, spanID)
}

func formatEnvoyLogBody(ts time.Time, app *AppTelemetryProfile, podName string, isCanary bool, seq int, traceID string) string {
	status := 200
	durMs := int(app.P99LatencyMs * 0.45)
	if !app.Healthy && (isCanary || seq%3 == 0) {
		status = 503
		durMs = int(app.P99LatencyMs)
	}
	return fmt.Sprintf(`{"ts":"%s","level":"%s","component":"envoy-proxy","pod":"%s","method":"POST","path":"/api/v2/%s","status":%d,"duration_ms":%d,"upstream":"127.0.0.1:8080","trace_id":"%s"}`,
		ts.Format(time.RFC3339Nano), logLevelForStatus(status), podName, app.Name, status, durMs, traceID)
}

func logLevelForStatus(status int) string {
	if status >= 500 {
		return "error"
	}
	if status >= 400 {
		return "warn"
	}
	return "info"
}

// --- Prometheus HTTP API ---

func (t *localTelemetryServer) handlePromQueryRange(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("query"))
	start := parsePromTime(r.URL.Query().Get("start"), float64(time.Now().Add(-1*time.Hour).Unix()))
	end := parsePromTime(r.URL.Query().Get("end"), float64(time.Now().Unix()))
	step := parsePromStep(r.URL.Query().Get("step"), 60)
	if end <= start {
		end = start + 300
	}
	if step < 5 {
		step = 5
	}
	if (end-start)/step > 240 {
		step = math.Ceil((end - start) / 240)
	}

	series := t.evaluatePromMatrix(query, start, end, step)
	writeJSONResp(w, http.StatusOK, map[string]any{
		"status": "success",
		"data": map[string]any{
			"resultType": "matrix",
			"result":     series,
		},
	})
}

func (t *localTelemetryServer) handlePromInstantQuery(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("query"))
	at := parsePromTime(r.URL.Query().Get("time"), float64(time.Now().Unix()))
	matrix := t.evaluatePromMatrix(query, at, at, 60)
	vec := make([]map[string]any, 0, len(matrix))
	for _, s := range matrix {
		vals, ok := s["values"].([][]any)
		if !ok || len(vals) == 0 {
			continue
		}
		vec = append(vec, map[string]any{
			"metric": s["metric"],
			"value":  vals[len(vals)-1],
		})
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"status": "success",
		"data": map[string]any{
			"resultType": "vector",
			"result":     vec,
		},
	})
}

func (t *localTelemetryServer) evaluatePromMatrix(query string, start, end, step float64) []map[string]any {
	apps := t.matchingAppsForPromQL(query)
	if len(apps) == 0 {
		apps = t.sim.AllApps()
	}
	qLower := strings.ToLower(query)
	matchers := []struct {
		match func(string) bool
		build func() []map[string]any
	}{
		{isSLOSummaryPromQL, func() []map[string]any { return buildSLOSummarySeries(apps, start, end, step) }},
		{isStatusClassPromQL, func() []map[string]any { return buildStatusClassSeries(apps, start, end, step) }},
		{isHistogramBucketsPromQL, func() []map[string]any { return buildHistogramBucketSeries(apps, start, end, step) }},
		{isQuantileBreakdownPromQL, func() []map[string]any { return buildLatencyQuantileSeries(apps, start, end, step) }},
		{isLatencyPromQL, func() []map[string]any { return buildLatencySeries(qLower, apps, start, end, step) }},
		{isErrorRatioPromQL, func() []map[string]any {
			return buildPerAppSeries(apps, start, end, step, func(app *AppTelemetryProfile, ts float64) float64 {
				return wave(ts, app.ErrorRatePct, 0.09)
			})
		}},
		{isErrorRateWithoutRatioPromQL, func() []map[string]any { return buildErrorCountRateSeries(qLower, apps, start, end, step) }},
		{isServiceHealthPromQL, func() []map[string]any { return buildServiceHealthSeries(apps, start, end, step) }},
		{isDirectionalPromQL, func() []map[string]any { return buildDirectionalTrafficSeries(apps, start, end, step) }},
	}
	for _, m := range matchers {
		if m.match(qLower) {
			return m.build()
		}
	}
	return evaluatePromResourceOrTrafficMatrix(qLower, apps, start, end, step)
}

func isSLOSummaryPromQL(qLower string) bool {
	return strings.Contains(qLower, "slo_part") && strings.Contains(qLower, "slo_window")
}

func buildSLOSummarySeries(apps []AppTelemetryProfile, start, end, step float64) []map[string]any {
	agg := aggregateAppProfiles(apps)
	windows := []struct {
		name    string
		seconds float64
	}{
		{"5m", 300}, {"30m", 1800}, {"1h", 3600}, {"2h", 7200},
		{"6h", 21600}, {"1d", 86400}, {"3d", 259200}, {"30d", 2592000},
	}
	out := make([]map[string]any, 0, len(windows)*2)
	for _, w := range windows {
		totalVal := agg.BaseRPS * w.seconds
		errShare := agg.ErrorRatePct / 100.0
		// Longer historical windows blend steady healthy baseline (0.04%) with the recent incident window.
		if w.seconds > 7200 && !agg.Healthy {
			incidentRatio := min(1.0, 2400.0/w.seconds)
			errShare = incidentRatio*(agg.ErrorRatePct/100.0) + (1.0-incidentRatio)*0.0004
		}
		badVal := totalVal * errShare
		out = append(out,
			buildSeriesMap(map[string]string{"slo_part": "total", "slo_window": w.name}, start, end, step, func(_ float64) float64 { return totalVal }),
			buildSeriesMap(map[string]string{"slo_part": "bad", "slo_window": w.name}, start, end, step, func(_ float64) float64 { return badVal }),
		)
	}
	return out
}

func isStatusClassPromQL(qLower string) bool {
	return strings.Contains(qLower, "by (status)") || (strings.Contains(qLower, "label_replace") && strings.Contains(qLower, `"status"`))
}

func isQuantileBreakdownPromQL(qLower string) bool {
	return strings.Contains(qLower, "histogram_quantile") && strings.Contains(qLower, "0.50") && strings.Contains(qLower, "0.99")
}

func isLatencyPromQL(qLower string) bool {
	return strings.Contains(qLower, "http_request_duration") || strings.Contains(qLower, "spanmetrics_duration") || strings.Contains(qLower, "latency")
}

func isHistogramBucketsPromQL(qLower string) bool {
	return (strings.Contains(qLower, "_bucket") || strings.Contains(qLower, "by (le")) && !strings.Contains(qLower, "histogram_quantile")
}

func isErrorRatioPromQL(qLower string) bool {
	return (strings.Contains(qLower, "5..") || strings.Contains(qLower, "error")) && strings.Contains(qLower, "/")
}

func isErrorRateWithoutRatioPromQL(qLower string) bool {
	return (strings.Contains(qLower, "5..") || strings.Contains(qLower, "status_code_error")) && !strings.Contains(qLower, "/")
}

func isServiceHealthPromQL(qLower string) bool {
	return strings.Contains(qLower, "paprika_service_health") || strings.TrimSpace(qLower) == "up" || strings.HasPrefix(qLower, "up{")
}

func isDirectionalPromQL(qLower string) bool {
	return strings.Contains(qLower, "direction") || strings.Contains(qLower, "network_bytes")
}

func buildHistogramBucketSeries(apps []AppTelemetryProfile, start, end, step float64) []map[string]any {
	agg := aggregateAppProfiles(apps)
	type bucketDef struct {
		le           string
		healthyShare float64
		degradedSh   float64
	}
	buckets := []bucketDef{
		{"0.025", 0.22, 0.08},
		{"0.05", 0.54, 0.19},
		{"0.1", 0.82, 0.34},
		{"0.25", 0.96, 0.56},
		{"0.5", 0.992, 0.78},
		{"1", 0.999, 0.94},
		{"2.5", 1.0, 0.995},
		{"+Inf", 1.0, 1.0},
	}
	degraded := agg.P99LatencyMs > 180
	out := make([]map[string]any, 0, len(buckets))
	for _, b := range buckets {
		share := b.healthyShare
		if degraded {
			share = b.degradedSh
		}
		out = append(out, buildSeriesMap(map[string]string{"le": b.le, "service": apps[0].Name}, start, end, step, func(ts float64) float64 {
			return wave(ts, agg.BaseRPS*share, 0.04)
		}))
	}
	return out
}

func buildErrorCountRateSeries(qLower string, apps []AppTelemetryProfile, start, end, step float64) []map[string]any {
	mult := 1.0
	if strings.Contains(qLower, "increase(") {
		mult = 300.0
	}
	agg := aggregateAppProfiles(apps)
	return []map[string]any{
		buildSeriesMap(map[string]string{"service": apps[0].Name, "namespace": apps[0].Namespace, "status": "error"}, start, end, step, func(ts float64) float64 {
			return wave(ts, agg.BaseRPS*(agg.ErrorRatePct/100.0)*mult, 0.09)
		}),
	}
}

func buildServiceHealthSeries(apps []AppTelemetryProfile, start, end, step float64) []map[string]any {
	cutoff := end - 38*60
	out := make([]map[string]any, 0, len(apps))
	for i := range apps {
		app := apps[i]
		out = append(out, buildSeriesMap(map[string]string{"service": app.Name, "namespace": app.Namespace}, start, end, step, func(ts float64) float64 {
			if !app.Healthy && ts >= cutoff {
				return 0.0
			}
			if app.P99LatencyMs > 120 && ts >= end-18*60 {
				return 0.5
			}
			return 1.0
		}))
	}
	return out
}

func buildDirectionalTrafficSeries(apps []AppTelemetryProfile, start, end, step float64) []map[string]any {
	agg := aggregateAppProfiles(apps)
	return []map[string]any{
		buildSeriesMap(map[string]string{"direction": "inbound", "service": apps[0].Name}, start, end, step, func(ts float64) float64 {
			return wave(ts, agg.BaseRPS*1.15, 0.08)
		}),
		buildSeriesMap(map[string]string{"direction": "outbound", "service": apps[0].Name}, start, end, step, func(ts float64) float64 {
			return wave(ts, agg.BaseRPS*0.82, 0.1)
		}),
	}
}

func buildLatencySeries(qLower string, apps []AppTelemetryProfile, start, end, step float64) []map[string]any {
	scale := 1.0
	if !strings.Contains(qLower, "1000") {
		scale = 0.001
	}
	return buildPerAppSeries(apps, start, end, step, func(app *AppTelemetryProfile, ts float64) float64 {
		return wave(ts, app.P99LatencyMs*scale, 0.1)
	})
}

func evaluatePromResourceOrTrafficMatrix(qLower string, apps []AppTelemetryProfile, start, end, step float64) []map[string]any {
	switch {
	case strings.Contains(qLower, "restart"):
		out := make([]map[string]any, 0, len(apps))
		for i := range apps {
			app := apps[i]
			out = append(out, buildSeriesMap(map[string]string{"service": app.Name, "namespace": app.Namespace, "pod": app.Name + "-canary-6d9a2e1f8-z8q1"}, start, end, step, func(_ float64) float64 {
				return float64(app.PodRestarts)
			}))
		}
		return out
	case strings.Contains(qLower, "canary_weight"):
		return buildPerAppSeries(apps, start, end, step, func(app *AppTelemetryProfile, _ float64) float64 {
			return float64(app.CanaryWeight)
		})
	case strings.Contains(qLower, "cpu"):
		return buildPerAppSeries(apps, start, end, step, func(app *AppTelemetryProfile, ts float64) float64 {
			return wave(ts, app.CPUCores, 0.1)
		})
	case strings.Contains(qLower, "memory"):
		return buildPerAppSeries(apps, start, end, step, func(app *AppTelemetryProfile, ts float64) float64 {
			return wave(ts, app.MemoryMiB*1024*1024, 0.04)
		})
	case strings.Contains(qLower, "sum(") && !strings.Contains(qLower, "by (service)"):
		agg := aggregateAppProfiles(apps)
		return []map[string]any{
			buildSeriesMap(map[string]string{"service": apps[0].Name, "namespace": apps[0].Namespace}, start, end, step, func(ts float64) float64 {
				return wave(ts, agg.BaseRPS, 0.08)
			}),
		}
	default:
		return buildPerAppSeries(apps, start, end, step, func(app *AppTelemetryProfile, ts float64) float64 {
			return wave(ts, app.BaseRPS, 0.08)
		})
	}
}

func buildStatusClassSeries(apps []AppTelemetryProfile, start, end, step float64) []map[string]any {
	agg := aggregateAppProfiles(apps)
	return []map[string]any{
		buildSeriesMap(map[string]string{"status": "2xx"}, start, end, step, func(ts float64) float64 {
			return wave(ts, agg.BaseRPS*(1-(agg.ErrorRatePct+0.6)/100), 0.08)
		}),
		buildSeriesMap(map[string]string{"status": "4xx"}, start, end, step, func(ts float64) float64 {
			return wave(ts, agg.BaseRPS*0.006, 0.15)
		}),
		buildSeriesMap(map[string]string{"status": "5xx"}, start, end, step, func(ts float64) float64 {
			return wave(ts, agg.BaseRPS*(agg.ErrorRatePct/100), 0.12)
		}),
	}
}

func buildLatencyQuantileSeries(apps []AppTelemetryProfile, start, end, step float64) []map[string]any {
	agg := aggregateAppProfiles(apps)
	return []map[string]any{
		buildSeriesMap(map[string]string{"quantile": "p50"}, start, end, step, func(ts float64) float64 {
			return wave(ts, (agg.P99LatencyMs*0.28)/1000.0, 0.07)
		}),
		buildSeriesMap(map[string]string{"quantile": "p95"}, start, end, step, func(ts float64) float64 {
			return wave(ts, (agg.P99LatencyMs*0.72)/1000.0, 0.09)
		}),
		buildSeriesMap(map[string]string{"quantile": "p99"}, start, end, step, func(ts float64) float64 {
			return wave(ts, agg.P99LatencyMs/1000.0, 0.11)
		}),
	}
}

func buildPerAppSeries(
	apps []AppTelemetryProfile,
	start, end, step float64,
	valFn func(app *AppTelemetryProfile, ts float64) float64,
) []map[string]any {
	out := make([]map[string]any, 0, len(apps))
	for i := range apps {
		app := apps[i]
		out = append(out, buildSeriesMap(map[string]string{"service": app.Name, "namespace": app.Namespace}, start, end, step, func(ts float64) float64 {
			return valFn(&app, ts)
		}))
	}
	return out
}

func (t *localTelemetryServer) matchingAppsForPromQL(query string) []AppTelemetryProfile {
	all := t.sim.AllApps()
	svcFilter := extractRegexGroup(promServiceSelectorRe, query)
	nsFilter := extractRegexGroup(promNamespaceSelectorRe, query)
	var out []AppTelemetryProfile
	for i := range all {
		if matchesPromFilter(all[i].Name, svcFilter, true) && matchesPromFilter(all[i].Namespace, nsFilter, false) {
			out = append(out, all[i])
		}
	}
	return out
}

func matchesPromFilter(value, filter string, substringFallback bool) bool {
	if filter == "" || filter == ".*" {
		return true
	}
	if re, err := regexp.Compile("^(?:" + filter + ")$"); err == nil {
		return re.MatchString(value)
	}
	if substringFallback {
		return strings.Contains(value, filter)
	}
	return value == filter
}

func extractRegexGroup(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if len(m) >= 2 {
		return m[1]
	}
	return ""
}

func aggregateAppProfiles(apps []AppTelemetryProfile) AppTelemetryProfile {
	if len(apps) == 1 {
		return apps[0]
	}
	var agg AppTelemetryProfile
	var weightedErr, maxLat float64
	for i := range apps {
		a := &apps[i]
		agg.BaseRPS += a.BaseRPS
		weightedErr += a.BaseRPS * a.ErrorRatePct
		if a.P99LatencyMs > maxLat {
			maxLat = a.P99LatencyMs
		}
		agg.CPUCores += a.CPUCores
		agg.MemoryMiB += a.MemoryMiB
		agg.PodRestarts += a.PodRestarts
	}
	if agg.BaseRPS > 0 {
		agg.ErrorRatePct = weightedErr / agg.BaseRPS
	}
	agg.P99LatencyMs = maxLat
	return agg
}

func buildSeriesMap(labels map[string]string, start, end, step float64, valFn func(float64) float64) map[string]any {
	vals := make([][]any, 0, int((end-start)/step)+2)
	for ts := start; ts <= end+0.001; ts += step {
		v := math.Max(0, valFn(ts))
		vals = append(vals, []any{ts, strconv.FormatFloat(v, 'f', 4, 64)})
	}
	return map[string]any{
		"metric": labels,
		"values": vals,
	}
}

func wave(ts, base, amp float64) float64 {
	if base <= 0 {
		return 0
	}
	osc := math.Sin(ts/240.0)*0.6 + math.Cos(ts/73.0)*0.4
	return base * (1 + amp*osc)
}

func (t *localTelemetryServer) handlePromLabels(w http.ResponseWriter, _ *http.Request) {
	writeJSONResp(w, http.StatusOK, map[string]any{
		"status": "success",
		"data":   []string{"__name__", "service", "namespace", "code", "status", "pod", "quantile"},
	})
}

func (t *localTelemetryServer) handlePromLabelValues(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/v1/label/")
	label := strings.TrimSuffix(trimmed, "/values")
	vals := t.promLabelValues(label)
	writeJSONResp(w, http.StatusOK, map[string]any{"status": "success", "data": vals})
}

func (t *localTelemetryServer) promLabelValues(label string) []string {
	switch label {
	case "__name__":
		return []string{
			"http_requests_total",
			"http_request_duration_seconds_bucket",
			"traces_spanmetrics_calls_total",
			"traces_spanmetrics_duration_milliseconds_bucket",
			"paprika_service_health_status",
			"container_cpu_usage_seconds_total",
			"container_memory_working_set_bytes",
			"kube_pod_container_status_restarts_total",
			"paprika_rollout_canary_weight",
			"network_bytes_total",
			"up",
		}
	case "service":
		apps := t.sim.AllApps()
		out := make([]string, 0, len(apps))
		for i := range apps {
			out = append(out, apps[i].Name)
		}
		return out
	case "namespace":
		return []string{"commerce", "payments", "platform", "search"}
	case "code":
		return []string{"200", "201", "400", "404", "500", "503"}
	default:
		return []string{}
	}
}

func (t *localTelemetryServer) handlePromSeries(w http.ResponseWriter, _ *http.Request) {
	apps := t.sim.AllApps()
	out := make([]map[string]string, 0, len(apps))
	for i := range apps {
		out = append(out, map[string]string{"__name__": "http_requests_total", "service": apps[i].Name, "namespace": apps[i].Namespace})
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"status": "success", "data": out})
}

func (t *localTelemetryServer) handlePromMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSONResp(w, http.StatusOK, map[string]any{
		"status": "success",
		"data": map[string]any{
			"http_requests_total":                             []map[string]string{{"type": "counter", "help": "Total HTTP requests processed by service and status code", "unit": "requests"}},
			"http_request_duration_seconds_bucket":            []map[string]string{{"type": "histogram", "help": "HTTP request duration distribution in seconds", "unit": "seconds"}},
			"traces_spanmetrics_calls_total":                  []map[string]string{{"type": "counter", "help": "OTel trace span call count by service, operation, and status_code", "unit": "spans"}},
			"traces_spanmetrics_duration_milliseconds_bucket": []map[string]string{{"type": "histogram", "help": "OTel trace span duration histogram buckets in milliseconds", "unit": "ms"}},
			"paprika_service_health_status":                   []map[string]string{{"type": "gauge", "help": "Service health status (1=ok, 0.5=degraded, 0=critical)", "unit": ""}},
			"container_cpu_usage_seconds_total":               []map[string]string{{"type": "counter", "help": "Cumulative CPU time consumed by container", "unit": "seconds"}},
			"container_memory_working_set_bytes":              []map[string]string{{"type": "gauge", "help": "Current working set memory in bytes", "unit": "bytes"}},
			"paprika_rollout_canary_weight":                   []map[string]string{{"type": "gauge", "help": "Active canary traffic weight percentage (0-100)", "unit": "%"}},
		},
	})
}

// --- Local Observe Gateway REST API (/observe/api/*) ---

func (t *localTelemetryServer) handleObserveProviders(w http.ResponseWriter, _ *http.Request) {
	scopeHash := sha256.Sum256([]byte("paprika-local-dev-scope"))
	writeJSONResp(w, http.StatusOK, map[string]any{
		"authorizationScope": hex.EncodeToString(scopeHash[:]),
		"providers": []map[string]any{
			{"name": "observability/loki-prod", "namespace": "observability", "type": "loki", "state": "OK"},
			{"name": "observability/pyroscope-prod", "namespace": "observability", "type": "pyroscope", "state": "OK"},
			{"name": "observability/analytics-pg", "namespace": "observability", "type": "postgresql", "state": "OK"},
		},
	})
}

func (t *localTelemetryServer) handleObserveQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
		Signal   string `json:"signal"`
		Query    string `json:"query"`
		Limit    int    `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	switch {
	case req.Signal == "logs" || strings.Contains(req.Provider, "loki"):
		t.serveObserveLokiLogs(w, req.Query, req.Limit)
	case strings.Contains(req.Provider, "analytics") || strings.Contains(req.Provider, "postgres"):
		t.serveObserveAnalyticsRecords(w, req.Query)
	case strings.Contains(req.Provider, "pyroscope") || req.Signal == "records":
		t.serveObservePyroscopeFrame(w, req.Query)
	default:
		writeJSONResp(w, http.StatusOK, map[string]any{"state": "OK", "data": map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": []any{}}}})
	}
}

func (t *localTelemetryServer) handleLokiQueryRange(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 100
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 1000 {
			limit = parsed
		}
	}
	streams := t.buildLokiStreams(q.Get("query"), limit)
	writeJSONResp(w, http.StatusOK, map[string]any{
		"status": "success",
		"data": map[string]any{
			"resultType": "streams",
			"result":     streams,
		},
	})
}

func (t *localTelemetryServer) handleLokiLabels(w http.ResponseWriter, _ *http.Request) {
	writeJSONResp(w, http.StatusOK, map[string]any{
		"status": "success",
		"data":   []string{"service", "namespace", "level", "pod", "env"},
	})
}

func (t *localTelemetryServer) handleLokiLabelValues(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/loki/api/v1/label/")
	label := strings.TrimSuffix(rest, "/values")
	vals := t.promLabelValues(label)
	switch label {
	case "level":
		vals = []string{"info", "warn", "error"}
	case "env":
		vals = []string{"local-sim"}
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"status": "success",
		"data":   vals,
	})
}

func (t *localTelemetryServer) handlePyroscopeRender(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("query")
	checkout, _ := t.sim.GetApp("commerce", "checkout-api")
	isCanary := strings.Contains(strings.ToLower(query), "canary")
	buildID := "v2.14.3"
	pgxAcquire := int64(420)
	if isCanary || !checkout.Healthy {
		buildID = "v2.15.0-rc2"
		if !checkout.Healthy {
			pgxAcquire = 2840
		}
	}
	jsonMarshal := int64(610)
	validateCart := int64(510)
	otelSpan := int64(240)
	total := pgxAcquire + jsonMarshal + validateCart + otelSpan
	writeJSONResp(w, http.StatusOK, map[string]any{
		"version": 1,
		"flamebearer": map[string]any{
			"names":    []string{"total", "http.ServeHTTP", "pgxpool.Acquire", "json.Marshal", "checkout.ValidateCart", "otel.StartSpan"},
			"numTicks": total,
			"levels": [][]int64{
				{0, total, 0, 0},
				{0, total, 0, 1},
				{0, pgxAcquire, pgxAcquire, 2, 0, jsonMarshal, jsonMarshal, 3, 0, validateCart, validateCart, 4, 0, otelSpan, otelSpan, 5},
			},
		},
		"metadata": map[string]any{
			"format":     "single",
			"appName":    "checkout-api",
			"spyName":    "gospy",
			"units":      "samples",
			"sampleRate": 100,
			"buildId":    buildID,
		},
	})
}

func (t *localTelemetryServer) buildLokiStreams(query string, limit int) []map[string]any {
	perApp := 6
	if limit > 0 && limit < perApp {
		perApp = limit
	}
	now := time.Now().UTC()
	apps := t.sim.AllApps()
	streams := make([]map[string]any, 0, len(apps))
	qLower := strings.ToLower(query)

	for i := range apps {
		app := &apps[i]
		if !lokiQueryMatchesApp(qLower, app.Name) {
			continue
		}
		streams = append(streams, map[string]any{
			"stream": map[string]string{"service": app.Name, "namespace": app.Namespace, "env": "local-sim"},
			"values": buildAppLokiValues(app, now, perApp),
		})
	}
	return streams
}

func (t *localTelemetryServer) serveObserveLokiLogs(w http.ResponseWriter, query string, limit int) {
	streams := t.buildLokiStreams(query, limit)
	writeJSONResp(w, http.StatusOK, map[string]any{
		"state": "OK",
		"data": map[string]any{
			"status": "success",
			"data": map[string]any{
				"resultType": "streams",
				"result":     streams,
			},
		},
	})
}

func lokiQueryMatchesApp(qLower, appName string) bool {
	return !strings.Contains(qLower, "service=") || strings.Contains(qLower, appName) || strings.Contains(qLower, ".*")
}

func buildAppLokiValues(app *AppTelemetryProfile, now time.Time, count int) [][]string {
	values := make([][]string, 0, count)
	for j := 0; j < count; j++ {
		ts := now.Add(-time.Duration(j*45+10) * time.Second)
		lvl := "info"
		msg := fmt.Sprintf("POST /api/v2/%s 200 OK latency=%.1fms revision=%s", app.Name, app.P99LatencyMs*0.35, app.StableImage)
		if !app.Healthy && j < 4 {
			lvl = "error"
			msg = fmt.Sprintf("HTTP 503 %s: %s (p99=%.0fms error_rate=%.1f%%)", app.Name, app.DegradedReason, app.P99LatencyMs, app.ErrorRatePct)
		}
		entryJSON, err := json.Marshal(map[string]any{
			"level":    lvl,
			"service":  app.Name,
			"msg":      msg,
			"trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
			"span_id":  fmt.Sprintf("11a178bb1cb013c%d", j),
		})
		if err != nil {
			continue
		}
		values = append(values, []string{strconv.FormatInt(ts.UnixNano(), 10), string(entryJSON)})
	}
	return values
}

func (t *localTelemetryServer) serveObservePyroscopeFrame(w http.ResponseWriter, query string) {
	checkout, _ := t.sim.GetApp("commerce", "checkout-api")
	isCanary := strings.Contains(strings.ToLower(query), "canary")
	buildID := "v2.14.3"
	poolSamples := int64(420)
	if isCanary {
		buildID = "v2.15.0-rc2"
		if !checkout.Healthy {
			poolSamples = 2840
		} else {
			poolSamples = 460
		}
	}
	frame := map[string]any{
		"columns": []map[string]any{
			{"key": "call_path", "type": "string"},
			{"key": "exclusive_samples", "type": "number"},
			{"key": "profile_type", "type": "string"},
			{"key": "unit", "type": "string"},
			{"key": "sample_rate_hz", "type": "number"},
			{"key": "build_id", "type": "string"},
		},
		"rows": [][]any{
			{"main;http.ServeHTTP;checkout.HandleOrder;pgxpool.Acquire", poolSamples, "cpu", "samples", 100, buildID},
			{"main;http.ServeHTTP;checkout.HandleOrder;json.Marshal", 610, "cpu", "samples", 100, buildID},
			{"main;http.ServeHTTP;checkout.ValidateCart;pricing.Evaluate", 510, "cpu", "samples", 100, buildID},
			{"main;http.ServeHTTP;otelhttp.ServeHTTP;trace.StartSpan", 240, "cpu", "samples", 100, buildID},
		},
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"state": "OK", "data": frame})
}

func (t *localTelemetryServer) handleObserveExplore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
		Kind     string `json:"kind"`
		Label    string `json:"label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	var data any
	switch req.Kind {
	case "label_names":
		data = map[string]any{"status": "success", "data": []string{"service", "namespace", "level", "pod", "env"}}
	case "label_values":
		data = map[string]any{"status": "success", "data": t.promLabelValues(req.Label)}
	case "metric_names":
		data = map[string]any{"status": "success", "data": t.promLabelValues("__name__")}
	default:
		data = map[string]any{"status": "success", "data": []string{}}
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"state": "OK", "data": data})
}

func (t *localTelemetryServer) handleAlertWebhook(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Event    string `json:"event"`
		RuleID   string `json:"ruleId"`
		RuleName string `json:"ruleName"`
		State    string `json:"state"`
		Severity string `json:"severity"`
		Value    any    `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		slog.Debug("decode local alert webhook failed", "error", err)
	}
	sigPresent := "no"
	if r.Header.Get("X-Paprika-Signature-256") != "" {
		sigPresent = "verified-hmac-sha256"
	}
	valStr := ""
	if body.Value != nil {
		valStr = fmt.Sprintf("%v", body.Value)
	}
	t.sim.RecordWebhook(&WebhookDelivery{
		ReceivedAt: time.Now().UTC().Format(time.RFC3339),
		DeliveryID: r.Header.Get("X-Paprika-Delivery"),
		Event:      body.Event,
		RuleName:   body.RuleName,
		State:      body.State,
		Severity:   body.Severity,
		Value:      valStr,
		Signature:  sigPresent,
	})
	writeJSONResp(w, http.StatusOK, map[string]string{"status": "accepted"})
}

func parsePromTime(raw string, fallback float64) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	if f, err := strconv.ParseFloat(raw, 64); err == nil {
		return f
	}
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return float64(ts.UnixNano()) / 1e9
	}
	return fallback
}

func parsePromStep(raw string, fallback float64) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	if f, err := strconv.ParseFloat(raw, 64); err == nil && f > 0 {
		return f
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return d.Seconds()
	}
	return fallback
}

func writeJSONResp(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("encode json response failed", "error", err)
	}
}
