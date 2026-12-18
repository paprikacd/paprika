package insights

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/benebsworth/paprika/internal/dataframe"
)

const (
	defaultAlertEvalInterval = 60 * time.Second
	defaultAlertRepeatMins   = 60
	maxAlertHistoryEntries   = 30
	alertWebhookTimeout      = 5 * time.Second
)

// AlertingConfig configures background alert rule evaluation and notification delivery.
type AlertingConfig struct {
	EvalInterval    time.Duration    `json:"evalInterval,omitempty"`
	WebhookURL      string           `json:"-"`
	SlackWebhookURL string           `json:"-"`
	WebhookSecret   string           `json:"-"`
	HTTPClient      *http.Client     `json:"-"`
	Now             func() time.Time `json:"-"`
}

// AlertingConfigFromEnv loads optional alert evaluator and webhook configuration from env vars.
func AlertingConfigFromEnv() *AlertingConfig {
	cfg := &AlertingConfig{
		WebhookURL:      strings.TrimSpace(os.Getenv("PAPRIKA_ALERTS_WEBHOOK_URL")),
		SlackWebhookURL: strings.TrimSpace(os.Getenv("PAPRIKA_ALERTS_SLACK_WEBHOOK_URL")),
		WebhookSecret:   strings.TrimSpace(os.Getenv("PAPRIKA_ALERTS_WEBHOOK_SECRET")),
	}
	if raw := strings.TrimSpace(os.Getenv("PAPRIKA_ALERTS_EVAL_INTERVAL")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d >= 5*time.Second {
			cfg.EvalInterval = d
		}
	}
	if cfg.EvalInterval == 0 {
		cfg.EvalInterval = defaultAlertEvalInterval
	}
	return cfg
}

type alertNotifyReceipt struct {
	state  string
	sentAt time.Time
}

type alertEvaluator struct {
	cfg      AlertingConfig
	client   *http.Client
	nowFn    func() time.Time
	mu       sync.Mutex
	notified map[string]alertNotifyReceipt
}

func newAlertEvaluator(cfg *AlertingConfig) *alertEvaluator {
	var resolved AlertingConfig
	if cfg != nil {
		resolved = *cfg
	}
	httpClient := resolved.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: alertWebhookTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	nowFn := resolved.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &alertEvaluator{
		cfg:      resolved,
		client:   httpClient,
		nowFn:    nowFn,
		notified: make(map[string]alertNotifyReceipt),
	}
}

// AlertEvaluationOutcome mirrors TypeScript AlertEvaluationOutcome in alerting.ts.
type AlertEvaluationOutcome struct {
	State       string   `json:"state"`
	Value       *float64 `json:"value,omitempty"`
	SeriesName  string   `json:"seriesName,omitempty"`
	Breached    bool     `json:"breached"`
	EvaluatedAt string   `json:"evaluatedAt"`
	FiringSince string   `json:"firingSince,omitempty"`
	Summary     string   `json:"summary"`
}

// EvaluatedSeriesEntry mirrors TypeScript EvaluatedSeriesEntry in alert-testing.ts.
type EvaluatedSeriesEntry struct {
	Name               string   `json:"name"`
	Value              float64  `json:"value"`
	Breached           bool     `json:"breached"`
	DeltaFromThreshold float64  `json:"deltaFromThreshold"`
	HeadroomPct        *float64 `json:"headroomPct"`
	PointCount         int      `json:"pointCount"`
}

// AlertRuleTestReport mirrors TypeScript AlertRuleTestReport in alert-testing.ts.
type AlertRuleTestReport struct {
	Outcome               AlertEvaluationOutcome `json:"outcome"`
	DurationMs            float64                `json:"durationMs"`
	SeriesBreakdown       []EvaluatedSeriesEntry `json:"seriesBreakdown"`
	SparklineValues       []float64              `json:"sparklineValues"`
	SparklineTimestampsMs []float64              `json:"sparklineTimestampsMs"`
	Error                 string                 `json:"error,omitempty"`
}

// AlertInstanceView is one flattened active or rolled-up alert instance across rules.
type AlertInstanceView struct {
	RuleID           string               `json:"ruleId"`
	RuleName         string               `json:"ruleName"`
	Severity         string               `json:"severity"`
	State            string               `json:"state"`
	Instance         string               `json:"instance"`
	Labels           map[string]string    `json:"labels,omitempty"`
	Value            float64              `json:"value"`
	Count            int                  `json:"count"`
	FirstSeenAt      string               `json:"firstSeenAt"`
	LastSeenAt       string               `json:"lastSeenAt"`
	SilencedUntil    string               `json:"silencedUntil,omitempty"`
	Application      *AlertApplicationRef `json:"application,omitempty"`
	DashboardID      string               `json:"dashboardId,omitempty"`
	DashboardPanelID string               `json:"dashboardPanelId,omitempty"`
}

// StartAlertEvaluator runs periodic live evaluation of enabled alert rules against
// locally configured providers until ctx is cancelled.
func (s *Server) StartAlertEvaluator(ctx context.Context) {
	if s.alertEval == nil || s.alertEval.cfg.EvalInterval <= 0 {
		return
	}
	interval := s.alertEval.cfg.EvalInterval
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.evaluateScheduledAlertRules(ctx)
			}
		}
	}()
}

func (s *Server) evaluateScheduledAlertRules(ctx context.Context) {
	rules := s.alertRules.list()
	for i := range rules {
		if ctx.Err() != nil {
			return
		}
		rule := &rules[i]
		if !rule.Enabled || rule.ProviderID == "" {
			continue
		}
		provider, ok := s.providers.get(rule.ProviderID)
		if !ok {
			continue
		}
		if _, err := s.runAlertRuleEvaluation(ctx, rule, provider, "paprika-scheduler"); err != nil {
			slog.Warn("scheduled alert rule evaluation failed", "ruleId", rule.ID, "error", err)
		}
	}
}

func (s *Server) runAlertRuleEvaluation(
	ctx context.Context,
	rule *AlertRule,
	provider *providerClient,
	actor string,
) (AlertRule, error) {
	now := s.alertEval.nowFn().UTC()
	evalCtx, cancel := context.WithTimeout(ctx, s.queryBudget)
	defer cancel()

	res, durMs, queryErr := queryAlertRuleProvider(evalCtx, provider, rule, now)
	if queryErr != nil {
		updated := *rule
		updated.LastEvaluatedAt = now.Format(time.RFC3339)
		updated.LastError = queryErr.Error()
		if saveErr := s.alertRules.upsert(&updated); saveErr != nil {
			return updated, saveErr
		}
		return updated, queryErr
	}

	report, occs := evaluateRuleAgainstResult(rule, res, durMs, now)
	updated, transition := applyEvaluationToRule(rule, &report, occs, now, actor)
	if saveErr := s.alertRules.upsert(&updated); saveErr != nil {
		return updated, saveErr
	}
	if transition == "firing" || transition == "resolved" {
		s.recordAlertChartEvent(&updated, transition, now)
	}
	if updated.State == "firing" || transition == "resolved" {
		s.alertEval.dispatchNotifications(evalCtx, &updated, transition, now)
	}
	return updated, nil
}

func queryAlertRuleProvider(
	ctx context.Context,
	provider *providerClient,
	rule *AlertRule,
	now time.Time,
) (*QueryResult, float64, error) {
	endSec := float64(now.Unix())
	startSec := endSec - 3600
	kind := rule.Kind
	if kind == "" {
		kind = "metrics"
	}
	started := time.Now()
	result, err := provider.query(ctx, &Query{
		ProviderID: rule.ProviderID,
		Query:      rule.Query,
		Kind:       kind,
		Start:      startSec,
		End:        endSec,
		Step:       60,
	})
	durMs := float64(time.Since(started).Microseconds()) / 1000.0
	if err != nil {
		return nil, durMs, err
	}
	return &result, durMs, nil
}

func compareAlertThreshold(value float64, op string, threshold float64) bool {
	if math.IsNaN(value) || math.IsInf(value, 0) || math.IsNaN(threshold) || math.IsInf(threshold, 0) {
		return false
	}
	switch op {
	case ">":
		return value > threshold
	case ">=":
		return value >= threshold
	case "<":
		return value < threshold
	case "<=":
		return value <= threshold
	default:
		return value > threshold
	}
}

type seriesSample struct {
	name     string
	labels   map[string]string
	latest   float64
	values   []float64
	tsMs     []float64
	pointCnt int
	breached bool
	delta    float64
	headroom *float64
}

func extractAlertSeriesSamples(rule *AlertRule, result *QueryResult) []seriesSample {
	if result == nil {
		return nil
	}
	out := make([]seriesSample, 0, len(result.Series))
	for _, s := range result.Series {
		vals, ts := collectSeriesPoints(s.Points)
		if len(vals) == 0 {
			continue
		}
		latest := vals[len(vals)-1]
		out = append(out, buildSeriesSample(s.Name, s.Labels, latest, vals, ts, rule))
	}
	if len(out) == 0 && result.Records != nil {
		out = append(out, extractRecordSamples(rule, result)...)
	}
	return out
}

func collectSeriesPoints(points []Point) (vals, ts []float64) {
	for _, pt := range points {
		if pt.Value == nil || math.IsNaN(*pt.Value) || math.IsInf(*pt.Value, 0) {
			continue
		}
		vals = append(vals, *pt.Value)
		ts = append(ts, pt.Timestamp)
	}
	return vals, ts
}

func buildSeriesSample(name string, labels map[string]string, latest float64, vals, ts []float64, rule *AlertRule) seriesSample {
	if strings.TrimSpace(name) == "" {
		name = "series"
	}
	delta := latest - rule.Threshold
	var headroom *float64
	if rule.Threshold != 0 {
		h := math.Round(((latest-rule.Threshold)/math.Abs(rule.Threshold))*10000) / 100
		headroom = &h
	}
	return seriesSample{
		name:     name,
		labels:   labels,
		latest:   latest,
		values:   vals,
		tsMs:     ts,
		pointCnt: len(vals),
		breached: compareAlertThreshold(latest, rule.Operator, rule.Threshold),
		delta:    delta,
		headroom: headroom,
	}
}

func extractRecordSamples(rule *AlertRule, result *QueryResult) []seriesSample {
	if result.Records == nil || len(result.Records.Rows) == 0 {
		return nil
	}
	numCol, labelCol := findRecordSampleColumns(result.Records)
	if numCol == -1 {
		return nil
	}
	out := make([]seriesSample, 0, len(result.Records.Rows))
	for i, row := range result.Records.Rows {
		if numCol >= len(row) {
			continue
		}
		val, ok := anyToFloat64(row[numCol])
		if !ok {
			continue
		}
		name := recordRowSampleName(row, labelCol, i)
		out = append(out, buildSeriesSample(name, nil, val, []float64{val}, nil, rule))
	}
	return out
}

func findRecordSampleColumns(frame *dataframe.Frame) (numCol, labelCol int) {
	numCol, labelCol = -1, -1
	for i, c := range frame.Columns {
		if numCol == -1 && c.Type == "number" {
			numCol = i
		}
		if labelCol == -1 && c.Type == "string" {
			labelCol = i
		}
	}
	return numCol, labelCol
}

func recordRowSampleName(row []any, labelCol, idx int) string {
	if labelCol >= 0 && labelCol < len(row) {
		if s, isStr := row[labelCol].(string); isStr && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return "row-" + strconv.Itoa(idx+1)
}

func anyToFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return 0, false
	}
}

func evaluateRuleAgainstResult(
	rule *AlertRule,
	result *QueryResult,
	durationMs float64,
	now time.Time,
) (AlertRuleTestReport, []AlertOccurrence) {
	samples := extractAlertSeriesSamples(rule, result)
	nowISO := now.Format(time.RFC3339)

	report := AlertRuleTestReport{
		DurationMs:            math.Round(durationMs*100) / 100,
		SeriesBreakdown:       make([]EvaluatedSeriesEntry, 0, len(samples)),
		SparklineValues:       []float64{},
		SparklineTimestampsMs: []float64{},
	}
	for _, s := range samples {
		report.SeriesBreakdown = append(report.SeriesBreakdown, EvaluatedSeriesEntry{
			Name:               s.name,
			Value:              s.latest,
			Breached:           s.breached,
			DeltaFromThreshold: s.delta,
			HeadroomPct:        s.headroom,
			PointCount:         s.pointCnt,
		})
	}
	if len(samples) == 0 {
		report.Outcome = AlertEvaluationOutcome{
			State:       resolveNonBreachingState(rule, now),
			Breached:    false,
			EvaluatedAt: nowISO,
			Summary:     "No numeric samples returned in the evaluation window.",
		}
		return report, nil
	}

	primary := pickPrimarySample(samples, rule.Operator)
	report.SparklineValues = primary.values
	report.SparklineTimestampsMs = primary.tsMs
	val := primary.latest

	state, firingSince := computeAlertRuleState(rule, primary.breached, now)
	summary := formatEvaluationSummary(primary.name, val, rule, primary.breached, state)
	report.Outcome = AlertEvaluationOutcome{
		State:       state,
		Value:       &val,
		SeriesName:  primary.name,
		Breached:    primary.breached,
		EvaluatedAt: nowISO,
		FiringSince: firingSince,
		Summary:     summary,
	}

	occs := buildAlertOccurrences(samples, state, nowISO)
	return report, occs
}

func pickPrimarySample(samples []seriesSample, op string) seriesSample {
	best := samples[0]
	wantLow := op == "<" || op == "<="
	for _, s := range samples[1:] {
		if s.breached && !best.breached {
			best = s
			continue
		}
		if s.breached == best.breached {
			if (wantLow && s.latest < best.latest) || (!wantLow && s.latest > best.latest) {
				best = s
			}
		}
	}
	return best
}

func isRuleSilenced(rule *AlertRule, now time.Time) bool {
	if strings.TrimSpace(rule.SilencedUntil) == "" {
		return false
	}
	until, err := time.Parse(time.RFC3339, rule.SilencedUntil)
	return err == nil && until.After(now)
}

func resolveNonBreachingState(rule *AlertRule, now time.Time) string {
	if isRuleSilenced(rule, now) {
		return "silenced"
	}
	return "normal"
}

func computeAlertRuleState(rule *AlertRule, breached bool, now time.Time) (state, firingSince string) {
	if isRuleSilenced(rule, now) {
		return "silenced", rule.FiringSince
	}
	if !breached {
		return "normal", ""
	}
	since := now
	if rule.FiringSince != "" {
		if parsed, err := time.Parse(time.RFC3339, rule.FiringSince); err == nil {
			since = parsed
		}
	}
	sinceISO := since.Format(time.RFC3339)
	if rule.ForMinutes <= 0 || now.Sub(since) >= time.Duration(rule.ForMinutes)*time.Minute {
		return "firing", sinceISO
	}
	return "pending", sinceISO
}

func formatEvaluationSummary(series string, val float64, rule *AlertRule, breached bool, state string) string {
	unitSuffix := ""
	if rule.Unit != "" {
		unitSuffix = " " + rule.Unit
	}
	if breached {
		return fmt.Sprintf("%s observed %.4g%s (%s %.4g%s) -> %s", series, val, unitSuffix, rule.Operator, rule.Threshold, unitSuffix, state)
	}
	return fmt.Sprintf("%s within threshold at %.4g%s (threshold %s %.4g%s)", series, val, unitSuffix, rule.Operator, rule.Threshold, unitSuffix)
}

func buildAlertOccurrences(samples []seriesSample, state, nowISO string) []AlertOccurrence {
	var out []AlertOccurrence
	for _, s := range samples {
		if !s.breached {
			continue
		}
		labels := make(map[string]string, len(s.labels))
		for k, v := range s.labels {
			labels[k] = v
		}
		out = append(out, AlertOccurrence{
			ID:          "occ-" + shortAlertHash(s.name),
			Instance:    s.name,
			Labels:      labels,
			State:       state,
			Value:       s.latest,
			Count:       1,
			FirstSeenAt: nowISO,
			LastSeenAt:  nowISO,
		})
	}
	return out
}

func applyEvaluationToRule(
	rule *AlertRule,
	report *AlertRuleTestReport,
	observed []AlertOccurrence,
	now time.Time,
	actor string,
) (updated AlertRule, transition string) {
	updated = *rule
	prevState := rule.State
	nextState := report.Outcome.State
	updated.State = nextState
	updated.LastValue = report.Outcome.Value
	updated.LastSeries = report.Outcome.SeriesName
	updated.LastEvaluatedAt = report.Outcome.EvaluatedAt
	updated.FiringSince = report.Outcome.FiringSince
	updated.LastError = ""
	if !isRuleSilenced(&updated, now) {
		updated.SilencedUntil = ""
	}
	updated.Occurrences = mergeAlertOccurrences(rule.Occurrences, observed, nextState)

	if prevState != "firing" && nextState == "firing" {
		transition = "firing"
	} else if prevState == "firing" && nextState == "normal" {
		transition = "resolved"
	}

	if prevState != nextState || actor != "paprika-scheduler" {
		entry := AlertHistoryEntry{
			ID:        "hist-" + strconv.FormatInt(now.UnixMilli(), 10),
			Timestamp: report.Outcome.EvaluatedAt,
			FromState: prevState,
			ToState:   nextState,
			Value:     report.Outcome.Value,
			Summary:   report.Outcome.Summary,
			Actor:     actor,
		}
		history := append([]AlertHistoryEntry{entry}, rule.History...)
		if len(history) > maxAlertHistoryEntries {
			history = history[:maxAlertHistoryEntries]
		}
		updated.History = history
	}
	return updated, transition
}

func mergeAlertOccurrences(existing, observed []AlertOccurrence, state string) []AlertOccurrence {
	if state == "normal" {
		return nil
	}
	byID := make(map[string]AlertOccurrence, len(existing))
	for _, e := range existing {
		byID[e.ID] = e
	}
	out := make([]AlertOccurrence, 0, len(observed))
	for _, obs := range observed {
		if prev, ok := byID[obs.ID]; ok {
			obs.FirstSeenAt = prev.FirstSeenAt
			obs.Count = prev.Count + 1
			obs.SuppressedCount = prev.SuppressedCount + 1
		}
		out = append(out, obs)
	}
	return out
}

func (s *Server) recordAlertChartEvent(rule *AlertRule, transition string, now time.Time) {
	if !rule.EmitChartEvents || s.events == nil {
		return
	}
	sev := rule.Severity
	title := "Alert firing: " + rule.Name
	if transition == "resolved" {
		sev = "info"
		title = "Alert resolved: " + rule.Name
	}
	desc := fmt.Sprintf("Rule %s transitioned to %s", rule.Name, transition)
	if rule.LastValue != nil {
		desc = fmt.Sprintf("%s (observed %.4g %s vs %s %.4g)", desc, *rule.LastValue, rule.Unit, rule.Operator, rule.Threshold)
	}
	ev := StoredEvent{
		ID:          "alert-" + shortAlertHash(rule.ID+"-"+transition+"-"+strconv.FormatInt(now.UnixNano(), 10)),
		Title:       title,
		Description: desc,
		Category:    "alert",
		Severity:    sev,
		Timestamp:   now.Format(time.RFC3339),
		Tags:        append([]string{"alert", transition}, rule.Tags...),
		DashboardID: rule.DashboardID,
		Service:     rule.Service,
		Author:      "paprika-alert-evaluator",
		Source:      "alert-evaluator",
		CreatedAt:   now.Format(time.RFC3339),
	}
	if err := s.events.upsert([]StoredEvent{ev}); err != nil {
		slog.Warn("failed to record alert chart event", "ruleId", rule.ID, "error", err)
	}
}

func (e *alertEvaluator) shouldDispatch(rule *AlertRule, state string, now time.Time) bool {
	if state == "silenced" {
		return false
	}
	repeatMins := defaultAlertRepeatMins
	if rule.Grouping != nil && rule.Grouping.RepeatIntervalMinutes > 0 {
		repeatMins = rule.Grouping.RepeatIntervalMinutes
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	prev, ok := e.notified[rule.ID]
	if ok && prev.state == state && now.Sub(prev.sentAt) < time.Duration(repeatMins)*time.Minute {
		return false
	}
	e.notified[rule.ID] = alertNotifyReceipt{state: state, sentAt: now}
	return true
}

func (e *alertEvaluator) dispatchNotifications(ctx context.Context, rule *AlertRule, transition string, now time.Time) {
	status := rule.State
	if transition == "resolved" {
		status = "resolved"
	}
	if !e.shouldDispatch(rule, status, now) {
		return
	}
	if e.cfg.WebhookURL != "" && (len(rule.Channels) == 0 || slices.Contains(rule.Channels, "webhook")) {
		payload := map[string]any{
			"event":       "insights.alert." + status,
			"ruleId":      rule.ID,
			"ruleName":    rule.Name,
			"severity":    rule.Severity,
			"state":       status,
			"service":     rule.Service,
			"value":       rule.LastValue,
			"threshold":   rule.Threshold,
			"operator":    rule.Operator,
			"evaluatedAt": rule.LastEvaluatedAt,
			"firingSince": rule.FiringSince,
			"runbookUrl":  rule.RunbookURL,
			"labels":      rule.Labels,
		}
		e.postJSONWebhook(ctx, e.cfg.WebhookURL, payload, true)
	}
	if e.cfg.SlackWebhookURL != "" && slices.Contains(rule.Channels, "slack") {
		text := fmt.Sprintf("[%s] *%s* is *%s* (threshold `%s %.4g`)", strings.ToUpper(rule.Severity), rule.Name, strings.ToUpper(status), rule.Operator, rule.Threshold)
		if rule.LastValue != nil {
			text = fmt.Sprintf("%s — observed `%.4g %s`", text, *rule.LastValue, rule.Unit)
		}
		e.postJSONWebhook(ctx, e.cfg.SlackWebhookURL, map[string]any{"text": text}, false)
	}
}

func (e *alertEvaluator) postJSONWebhook(ctx context.Context, targetURL string, payload any, sign bool) {
	parsed, err := url.Parse(targetURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	reqCtx, cancel := context.WithTimeout(ctx, alertWebhookTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, parsed.String(), bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if sign && e.cfg.WebhookSecret != "" {
		mac := hmac.New(sha256.New, []byte(e.cfg.WebhookSecret))
		_, _ = mac.Write(body)
		req.Header.Set(eventSignatureHeader, "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := e.client.Do(req)
	if err != nil {
		slog.Warn("alert notification delivery failed", "error", err)
		return
	}
	defer closeReadBody(resp.Body)
}

func shortAlertHash(input string) string {
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:6])
}

// listAlertInstances serves GET /api/alert-rules/instances.
func (s *Server) listAlertInstances(w http.ResponseWriter, _ *http.Request) {
	rules := s.alertRules.list()
	instances := make([]AlertInstanceView, 0)
	for i := range rules {
		r := &rules[i]
		for _, occ := range r.Occurrences {
			instances = append(instances, AlertInstanceView{
				RuleID:           r.ID,
				RuleName:         r.Name,
				Severity:         r.Severity,
				State:            r.State,
				Instance:         occ.Instance,
				Labels:           occ.Labels,
				Value:            occ.Value,
				Count:            occ.Count,
				FirstSeenAt:      occ.FirstSeenAt,
				LastSeenAt:       occ.LastSeenAt,
				SilencedUntil:    r.SilencedUntil,
				Application:      r.Application,
				DashboardID:      r.DashboardID,
				DashboardPanelID: r.DashboardPanelID,
			})
		}
	}
	sort.Slice(instances, func(i, j int) bool {
		return instances[i].LastSeenAt > instances[j].LastSeenAt
	})
	writeJSON(w, http.StatusOK, map[string]any{"instances": instances})
}

// evaluateAlertRule serves POST /api/alert-rules/{id}/evaluate.
func (s *Server) evaluateAlertRule(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	rule, ok := s.alertRules.get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "alert rule not found")
		return
	}
	provider, err := s.resolveProvider(r, rule.ProviderID)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	updated, evalErr := s.runAlertRuleEvaluation(r.Context(), &rule, provider, "manual")
	if evalErr != nil {
		writeJSON(w, http.StatusOK, updated)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

type silenceAlertRuleRequest struct {
	Minutes *int   `json:"minutes"`
	Actor   string `json:"actor,omitempty"`
}

// silenceAlertRule serves POST /api/alert-rules/{id}/silence.
func (s *Server) silenceAlertRule(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	rule, ok := s.alertRules.get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "alert rule not found")
		return
	}
	var req silenceAlertRuleRequest
	if err := decodeBody(w, r, &req, 4096); err != nil {
		writeError(w, http.StatusBadRequest, "invalid silence request")
		return
	}
	now := s.alertEval.nowFn().UTC()
	nowISO := now.Format(time.RFC3339)
	prevState := rule.State

	var summary string
	if req.Minutes != nil && *req.Minutes > 0 {
		mins := min(*req.Minutes, 60*24*30) // max 30 days
		rule.SilencedUntil = now.Add(time.Duration(mins) * time.Minute).Format(time.RFC3339)
		rule.State = "silenced"
		summary = fmt.Sprintf("Silenced for %dm by operator.", mins)
	} else {
		rule.SilencedUntil = ""
		if rule.FiringSince != "" {
			rule.State = "firing"
		} else {
			rule.State = "normal"
		}
		summary = "Silence cleared; alert notifications resumed."
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "operator"
	}
	entry := AlertHistoryEntry{
		ID:        "hist-" + strconv.FormatInt(now.UnixMilli(), 10),
		Timestamp: nowISO,
		FromState: prevState,
		ToState:   rule.State,
		Value:     rule.LastValue,
		Summary:   summary,
		Actor:     actor,
	}
	history := append([]AlertHistoryEntry{entry}, rule.History...)
	if len(history) > maxAlertHistoryEntries {
		history = history[:maxAlertHistoryEntries]
	}
	rule.History = history
	if err := s.alertRules.upsert(&rule); err != nil {
		writeError(w, http.StatusInternalServerError, "could not persist alert silence")
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

// testAlertRule serves POST /api/alert-rules/test (strictly read-only evaluation dry-run).
func (s *Server) testAlertRule(w http.ResponseWriter, r *http.Request) {
	var in AlertRule
	if err := decodeBody(w, r, &in, maxAlertRuleBytes); err != nil {
		writeError(w, http.StatusBadRequest, "invalid alert rule test payload")
		return
	}
	if strings.TrimSpace(in.ID) == "" {
		in.ID = "draft-rule"
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = "Draft rule"
	}
	rule, err := normalizeAlertRule(&in, in.ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	provider, err := s.resolveProvider(r, rule.ProviderID)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	now := s.alertEval.nowFn().UTC()
	ctx, cancel := context.WithTimeout(r.Context(), s.queryBudget)
	defer cancel()
	res, durMs, queryErr := queryAlertRuleProvider(ctx, provider, &rule, now)
	if queryErr != nil {
		report, _ := evaluateRuleAgainstResult(&rule, nil, durMs, now)
		report.Error = queryErr.Error()
		writeJSON(w, http.StatusOK, report)
		return
	}
	report, _ := evaluateRuleAgainstResult(&rule, res, durMs, now)
	writeJSON(w, http.StatusOK, report)
}
