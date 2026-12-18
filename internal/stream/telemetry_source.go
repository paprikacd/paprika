package stream

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TelemetryProbe defines one PromQL metric query monitored by the adaptive
// telemetry poller.
type TelemetryProbe struct {
	Name        string
	MetricName  string
	Query       string
	Unit        string
	Cluster     string
	Namespace   string
	Application string
}

// TelemetryPollerConfig configures adaptive polling of Prometheus metrics,
// Tempo traces, and Insights alert instances driven by the AttentionController.
type TelemetryPollerConfig struct {
	PrometheusURL     string
	TempoURL          string
	InsightsURL       string
	InsightsToken     string
	HTTPClient        *http.Client
	MetricProbes      []TelemetryProbe
	ServiceNamespaces map[string]string
	BaseTick          time.Duration
	ClusterName       string
	DefaultNS         string
	MaxResponseSize   int64
}

// TelemetryPoller polls metrics, traces, and alerts at an adaptive per-entity
// cadence determined by AttentionController.TelemetryCadence (5s Hot, 20s Warm,
// 60s Cool) and feeds normalized records into Engine.Ingest.
type TelemetryPoller struct {
	engine *Engine
	cfg    TelemetryPollerConfig
	client *http.Client

	mu            sync.Mutex
	lastProbeAt   map[string]time.Time
	lastTracePoll time.Time
	lastAlertPoll time.Time
	seenTraces    *ShardedLRU[string, struct{}]
	seenAlerts    *ShardedLRU[string, string]
}

type promSample struct {
	Metric map[string]string `json:"metric"`
	Value  []any             `json:"value"`
}

type tempoTraceSummary struct {
	TraceID         string  `json:"traceID"` //nolint:tagliatelle // Tempo wire format uses traceID.
	RootServiceName string  `json:"rootServiceName"`
	RootTraceName   string  `json:"rootTraceName"`
	DurationMs      float64 `json:"durationMs"`
}

type insightsAlertAppRef struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type insightsAlertInstance struct {
	ID               string               `json:"id"`
	RuleID           string               `json:"ruleId"`
	RuleName         string               `json:"ruleName"`
	State            string               `json:"state"`
	Severity         string               `json:"severity"`
	Message          string               `json:"message"`
	Summary          string               `json:"summary"`
	Instance         string               `json:"instance"`
	Value            float64              `json:"value"`
	Count            int                  `json:"count"`
	Labels           map[string]string    `json:"labels"`
	Application      *insightsAlertAppRef `json:"application"`
	AppName          string               `json:"appName"`
	Namespace        string               `json:"namespace"`
	Dashboard        string               `json:"dashboardId"`
	DashboardPanelID string               `json:"dashboardPanelId"`
}

// NewTelemetryPoller creates an adaptive multi-signal telemetry poller.
func NewTelemetryPoller(engine *Engine, cfg *TelemetryPollerConfig) *TelemetryPoller {
	c := TelemetryPollerConfig{}
	if cfg != nil {
		c = *cfg
	}
	if c.BaseTick <= 0 {
		c.BaseTick = 5 * time.Second
	}
	if c.ClusterName == "" {
		c.ClusterName = "in-cluster"
	}
	if c.MaxResponseSize <= 0 {
		c.MaxResponseSize = 2 << 20
	}
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 6 * time.Second}
	}
	nowFn := func() time.Time { return time.Now().UTC() }
	if engine != nil && engine.cfg.Now != nil {
		nowFn = engine.cfg.Now
	}
	return &TelemetryPoller{
		engine:      engine,
		cfg:         c,
		client:      client,
		lastProbeAt: make(map[string]time.Time),
		seenTraces: NewShardedLRU[string, struct{}](LRUOptions[string, struct{}]{
			Shards:     8,
			MaxEntries: 2048,
			MaxBytes:   256 << 10,
			TTL:        10 * time.Minute,
			Now:        nowFn,
		}),
		seenAlerts: NewShardedLRU[string, string](LRUOptions[string, string]{
			Shards:     8,
			MaxEntries: 4096,
			MaxBytes:   512 << 10,
			TTL:        time.Hour,
			Now:        nowFn,
		}),
	}
}

// Run polls configured telemetry sources adaptively until ctx is cancelled.
func (p *TelemetryPoller) Run(ctx context.Context) {
	updates, unsub := p.engine.Attention().SubscribeUpdates()
	defer unsub()

	ticker := time.NewTicker(p.cfg.BaseTick)
	defer ticker.Stop()

	p.PollOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-updates:
			p.PollOnce(ctx)
		case <-ticker.C:
			p.PollOnce(ctx)
		}
	}
}

// PollOnce executes due metric probes, trace searches, and alert checks.
func (p *TelemetryPoller) PollOnce(ctx context.Context) {
	now := p.engine.cfg.Now()
	if p.cfg.PrometheusURL != "" {
		p.pollMetrics(ctx, now)
	}
	if p.cfg.TempoURL != "" {
		p.pollTraces(ctx, now)
	}
	if p.cfg.InsightsURL != "" {
		p.pollAlerts(ctx, now)
	}
}

func (p *TelemetryPoller) pollMetrics(ctx context.Context, now time.Time) {
	for i := range p.cfg.MetricProbes {
		probe := &p.cfg.MetricProbes[i]
		entity := EntityKey{
			Cluster:     firstNonEmpty(probe.Cluster, p.cfg.ClusterName),
			Namespace:   firstNonEmpty(probe.Namespace, p.cfg.DefaultNS),
			Application: probe.Application,
		}
		cadence := p.engine.Attention().TelemetryCadence(&entity)
		if !p.probeDue(probe.Name, cadence, now) {
			continue
		}
		p.runPromProbe(ctx, probe, &entity, now)
	}
}

func (p *TelemetryPoller) probeDue(name string, cadence time.Duration, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	last := p.lastProbeAt[name]
	if !last.IsZero() && now.Sub(last) < cadence {
		return false
	}
	p.lastProbeAt[name] = now
	return true
}

func (p *TelemetryPoller) runPromProbe(ctx context.Context, probe *TelemetryProbe, defaultEntity *EntityKey, now time.Time) {
	endpoint := strings.TrimRight(p.cfg.PrometheusURL, "/") + "/api/v1/query?query=" + url.QueryEscape(probe.Query)
	body, err := p.httpGet(ctx, endpoint, "")
	if err != nil {
		return
	}
	var resp struct {
		Status string `json:"status"`
		Data   struct {
			Result []promSample `json:"result"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &resp) != nil || resp.Status != "success" {
		return
	}

	metricName := firstNonEmpty(probe.MetricName, probe.Name)
	for i := range resp.Data.Result {
		p.ingestPromSample(&resp.Data.Result[i], defaultEntity, metricName, probe.Unit, now)
	}
}

func (p *TelemetryPoller) ingestPromSample(item *promSample, defaultEntity *EntityKey, metricName, unit string, now time.Time) {
	val, ok := parsePromSampleValue(item.Value)
	if !ok {
		return
	}
	entity := enrichEntityFromLabels(defaultEntity, item.Metric)
	rec := Record{
		Timestamp:    now,
		Signal:       SignalMetric,
		Severity:     SeverityInfo,
		Entity:       entity,
		Source:       "prometheus",
		WireEncoding: WireTelemetry,
		Summary:      fmt.Sprintf("%s %s = %s%s", entityDisplayName(&entity), metricName, formatFloat(val), unit),
		Labels:       item.Metric,
		Metric:       &MetricReading{MetricName: metricName, Value: val, Unit: unit},
		Fingerprint:  fmt.Sprintf("metric:%s:%s", entity.FocusKey(), metricName),
	}
	p.engine.Ingest(&rec)
}

func parsePromSampleValue(pair []any) (float64, bool) {
	if len(pair) < 2 {
		return 0, false
	}
	valStr, ok := pair[1].(string)
	if !ok {
		return 0, false
	}
	val, err := strconv.ParseFloat(valStr, 64)
	if err != nil {
		return 0, false
	}
	return val, true
}

func enrichEntityFromLabels(base *EntityKey, labels map[string]string) EntityKey {
	entity := *base
	if ns := firstNonEmpty(labels["namespace"], labels["exported_namespace"]); ns != "" {
		entity.Namespace = ns
	}
	if app := firstNonEmpty(labels["service"], labels["app"], labels["application"], labels["deployment"]); app != "" {
		entity.Application = app
	}
	if pod := labels["pod"]; pod != "" {
		entity.Pod = pod
	}
	return entity
}

func (p *TelemetryPoller) pollTraces(ctx context.Context, now time.Time) {
	cadence := 20 * time.Second
	if p.engine.Attention().Plan(now).HotCount > 0 {
		cadence = 6 * time.Second
	}
	if !p.markPollDue(&p.lastTracePoll, cadence, now) {
		return
	}

	endpoint := fmt.Sprintf("%s/api/search?limit=15&start=%d&end=%d", strings.TrimRight(p.cfg.TempoURL, "/"), now.Add(-5*time.Minute).Unix(), now.Unix())
	body, err := p.httpGet(ctx, endpoint, "")
	if err != nil {
		return
	}
	var resp struct {
		Traces []tempoTraceSummary `json:"traces"`
	}
	if json.Unmarshal(body, &resp) != nil {
		return
	}
	for i := range resp.Traces {
		p.ingestTraceSummary(&resp.Traces[i], now)
	}
}

func (p *TelemetryPoller) ingestTraceSummary(tr *tempoTraceSummary, now time.Time) {
	if tr.TraceID == "" || p.isTraceSeen(tr.TraceID, now) {
		return
	}
	ns := p.resolveServiceNamespace(tr.RootServiceName)
	rec := Record{
		Timestamp: now,
		Signal:    SignalTrace,
		Severity:  classifyTraceSeverity(tr),
		Entity: EntityKey{
			Cluster:     p.cfg.ClusterName,
			Namespace:   ns,
			Application: tr.RootServiceName,
			Kind:        "Service",
			Name:        tr.RootServiceName,
		},
		Source:         "tempo",
		WireEncoding:   WireTelemetry,
		Summary:        fmt.Sprintf("Trace %s %s (%.0fms)", tr.RootServiceName, tr.RootTraceName, tr.DurationMs),
		Body:           fmt.Sprintf("traceID=%s service=%s operation=%s durationMs=%.1f", tr.TraceID, tr.RootServiceName, tr.RootTraceName, tr.DurationMs),
		Labels:         map[string]string{"service": tr.RootServiceName, "namespace": ns, "operation": tr.RootTraceName},
		TraceID:        tr.TraceID,
		SpanDurationMs: tr.DurationMs,
		Fingerprint:    "trace:" + tr.RootServiceName + ":" + tr.RootTraceName,
	}
	p.engine.Ingest(&rec)
}

func (p *TelemetryPoller) resolveServiceNamespace(service string) string {
	if len(p.cfg.ServiceNamespaces) > 0 {
		if ns, ok := p.cfg.ServiceNamespaces[strings.ToLower(strings.TrimSpace(service))]; ok && ns != "" {
			return ns
		}
	}
	return p.cfg.DefaultNS
}

func classifyTraceSeverity(tr *tempoTraceSummary) Severity {
	lowerOp := strings.ToLower(tr.RootTraceName)
	if containsAny(lowerOp, []string{"error", "500", "503"}) || tr.DurationMs >= 1000 {
		return SeverityError
	}
	if tr.DurationMs >= 450 {
		return SeverityWarning
	}
	return SeverityInfo
}

func (p *TelemetryPoller) pollAlerts(ctx context.Context, now time.Time) {
	if !p.markPollDue(&p.lastAlertPoll, 10*time.Second, now) {
		return
	}
	base := strings.TrimRight(p.cfg.InsightsURL, "/")
	body, err := p.httpGet(ctx, base+"/api/alert-rules/instances", p.cfg.InsightsToken)
	if err != nil {
		body, err = p.httpGet(ctx, base+"/api/alert-instances", p.cfg.InsightsToken)
		if err != nil {
			return
		}
	}
	var resp struct {
		Instances []insightsAlertInstance `json:"instances"`
	}
	if json.Unmarshal(body, &resp) != nil {
		return
	}
	for i := range resp.Instances {
		p.ingestAlertInstance(&resp.Instances[i], now)
	}
}

func (p *TelemetryPoller) ingestAlertInstance(inst *insightsAlertInstance, now time.Time) {
	state := strings.ToLower(strings.TrimSpace(inst.State))
	key := firstNonEmpty(inst.ID, inst.RuleID+"|"+inst.Instance, inst.RuleID)
	if state != "firing" && state != "pending" {
		if key != "" {
			_ = p.alertStateChanged(key, state)
		}
		return
	}
	if !p.alertStateChanged(key, state) {
		return
	}

	app, ns := p.resolveAlertEntity(inst)
	if app != "" && inst.Dashboard != "" {
		p.engine.RegisterDashboardHint(app, inst.Dashboard)
	}
	ruleName := firstNonEmpty(inst.RuleName, inst.RuleID)
	labels := buildAlertRecordLabels(inst, ruleName, state)
	rec := Record{
		Timestamp: now,
		Signal:    SignalAlert,
		Severity:  parseAlertSeverity(inst.Severity),
		Entity: EntityKey{
			Cluster:     p.cfg.ClusterName,
			Namespace:   ns,
			Application: app,
			Kind:        "AlertRule",
			Name:        ruleName,
			Pod:         inst.Labels["pod"],
		},
		Source:       "insights/alerts",
		WireEncoding: WireTelemetry,
		Summary:      fmt.Sprintf("Alert [%s] %s", strings.ToUpper(state), ruleName),
		Body:         formatAlertInstanceBody(inst),
		Labels:       labels,
		Fingerprint:  "alert:" + key,
	}
	p.engine.Ingest(&rec)
}

func (p *TelemetryPoller) resolveAlertEntity(inst *insightsAlertInstance) (app, ns string) {
	if inst.Application != nil {
		app = inst.Application.Name
		ns = inst.Application.Namespace
	}
	app = firstNonEmpty(app, inst.AppName, inst.Labels["app"], inst.Labels["service"], inst.Labels["application"])
	ns = firstNonEmpty(ns, inst.Namespace, inst.Labels["namespace"], p.resolveServiceNamespace(app))
	return app, ns
}

func buildAlertRecordLabels(inst *insightsAlertInstance, ruleName, state string) map[string]string {
	labels := map[string]string{"alert_rule": ruleName, "state": state}
	if inst.RuleID != "" {
		labels["alert_rule_id"] = inst.RuleID
	}
	if inst.Dashboard != "" {
		labels["dashboard_id"] = inst.Dashboard
	}
	if inst.DashboardPanelID != "" {
		labels["dashboard_panel_id"] = inst.DashboardPanelID
	}
	for k, v := range inst.Labels {
		labels[k] = v
	}
	return labels
}

func formatAlertInstanceBody(inst *insightsAlertInstance) string {
	if msg := firstNonEmpty(inst.Summary, inst.Message); msg != "" {
		return msg
	}
	if inst.Count > 0 {
		return fmt.Sprintf("Alert rule %s observed value=%.2f (evaluations=%d, series=%s)",
			firstNonEmpty(inst.RuleID, inst.RuleName), inst.Value, inst.Count, firstNonEmpty(inst.Instance, "default"))
	}
	return fmt.Sprintf("Alert rule %s observed value=%.2f", firstNonEmpty(inst.RuleID, inst.RuleName), inst.Value)
}

func parseAlertSeverity(raw string) Severity {
	switch strings.ToLower(raw) {
	case "critical":
		return SeverityCritical
	case "error", "high":
		return SeverityError
	default:
		return SeverityWarning
	}
}

func (p *TelemetryPoller) alertStateChanged(key, state string) bool {
	if prev, ok := p.seenAlerts.Get(key); ok && prev == state {
		return false
	}
	p.seenAlerts.Put(key, state, int64(len(key)+len(state)+32))
	return true
}

func (p *TelemetryPoller) markPollDue(slot *time.Time, cadence time.Duration, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slot.IsZero() && now.Sub(*slot) < cadence {
		return false
	}
	*slot = now
	return true
}

func (p *TelemetryPoller) isTraceSeen(traceID string, _ time.Time) bool {
	if _, ok := p.seenTraces.Get(traceID); ok {
		return true
	}
	p.seenTraces.Put(traceID, struct{}{}, int64(len(traceID)+24))
	return false
}

func (p *TelemetryPoller) httpGet(ctx context.Context, rawURL, bearer string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("create telemetry request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := p.client.Do(req) // #nosec G704 -- operator-configured internal telemetry URL
	if err != nil {
		return nil, fmt.Errorf("telemetry http get: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			_ = closeErr
		}
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("telemetry http status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, p.cfg.MaxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("read telemetry response: %w", err)
	}
	return body, nil
}
