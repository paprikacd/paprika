package observabilitygateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"connectrpc.com/connect"

	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/insights"
)

type insightsListAlertRulesArgs struct {
	Application string `json:"application,omitempty"`
	State       string `json:"state,omitempty"`
	Severity    string `json:"severity,omitempty"`
	DashboardID string `json:"dashboard_id,omitempty"` //nolint:tagliatelle // MCP arguments use snake_case.
	Q           string `json:"q,omitempty"`
}

type insightsListAlertInstancesArgs struct {
	RuleID      string `json:"rule_id,omitempty"` //nolint:tagliatelle // MCP arguments use snake_case.
	Application string `json:"application,omitempty"`
	State       string `json:"state,omitempty"`
	Severity    string `json:"severity,omitempty"`
	DashboardID string `json:"dashboard_id,omitempty"` //nolint:tagliatelle // MCP arguments use snake_case.
}

type insightsListEventsArgs struct {
	Application string `json:"application,omitempty"`
	DashboardID string `json:"dashboard_id,omitempty"` //nolint:tagliatelle // MCP arguments use snake_case.
	Category    string `json:"category,omitempty"`
	Severity    string `json:"severity,omitempty"`
	From        string `json:"from,omitempty"`
	To          string `json:"to,omitempty"`
	Limit       int    `json:"limit,omitempty"`
}

type insightsAlertRuleView struct {
	insights.AlertRule
	UIURL        string `json:"uiUrl"`
	DashboardURL string `json:"dashboardUrl,omitempty"`
}

type insightsAlertRulesResponse struct {
	Rules         []insightsAlertRuleView `json:"rules"`
	Total         int                     `json:"total"`
	FiringCount   int                     `json:"firingCount"`
	PendingCount  int                     `json:"pendingCount"`
	SilencedCount int                     `json:"silencedCount"`
	NormalCount   int                     `json:"normalCount"`
}

type insightsAlertInstanceEntry struct {
	insights.AlertInstanceView
	UIURL        string `json:"uiUrl"`
	DashboardURL string `json:"dashboardUrl,omitempty"`
}

type insightsAlertInstancesResponse struct {
	Instances []insightsAlertInstanceEntry `json:"instances"`
	Total     int                          `json:"total"`
}

type insightsEventsResponse struct {
	Events []insights.StoredEvent `json:"events"`
	Total  int                    `json:"total"`
}

// insightsOperationsTools expose read-only alert rules, live alert instances, and
// correlated operational timeline events so agents can traverse alerts -> applications ->
// dashboards through the same authorized Observe MCP surface as dashboards and telemetry.
func insightsOperationsTools(c *InsightsAuthoringClient) []mcp.Tool {
	return []mcp.Tool{
		{
			Name:        "list_alert_rules",
			Title:       "List Insights alert rules",
			Description: "List configured Insights alert rules and their live evaluation state (firing, pending, silenced, normal), thresholds, observed values, linked Paprika applications, linked dashboard/panel IDs, runbook steps, and UI URLs. Filter optionally by application (<namespace>/<name>), state, severity, dashboard_id, or search query q. Read-only.",
			Scope:       mcp.ScopeObserve,
			InputSchema: json.RawMessage(`{"type":"object","properties":{"application":{"type":"string","maxLength":320,"description":"Filter to rules targeting a Paprika application as <namespace>/<name> (or bare application name)."},"state":{"type":"string","enum":["firing","pending","silenced","normal"]},"severity":{"type":"string","enum":["critical","warning","info"]},"dashboard_id":` + insightsIDSchema + `,"q":{"type":"string","maxLength":256,"description":"Case-insensitive substring match against rule id, name, description, query, service, owner, or tags."}},"additionalProperties":false}`),
			Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
				args, err := decodeInsightsToolArgs[insightsListAlertRulesArgs](raw)
				if err != nil {
					return nil, err
				}
				return c.listAlertRules(ctx, &args)
			},
		},
		{
			Name:        "list_alert_instances",
			Title:       "List live alert instances",
			Description: "List rolled-up evaluated alert occurrences across Insights alert rules with labels, observed values, occurrence counts, first/last seen timestamps, linked application, and linked dashboard ID. Filter optionally by rule_id, application (<namespace>/<name>), state, severity, or dashboard_id. Read-only.",
			Scope:       mcp.ScopeObserve,
			InputSchema: json.RawMessage(`{"type":"object","properties":{"rule_id":` + insightsIDSchema + `,"application":{"type":"string","maxLength":320,"description":"Filter to instances for a Paprika application as <namespace>/<name>."},"state":{"type":"string","enum":["firing","pending","silenced","normal"]},"severity":{"type":"string","enum":["critical","warning","info"]},"dashboard_id":` + insightsIDSchema + `},"additionalProperties":false}`),
			Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
				args, err := decodeInsightsToolArgs[insightsListAlertInstancesArgs](raw)
				if err != nil {
					return nil, err
				}
				return c.listAlertInstances(ctx, &args)
			},
		},
		{
			Name:        "list_events",
			Title:       "List correlated timeline events",
			Description: "List operational timeline events and chart annotations (deployments, releases, incidents, alert transitions, maintenance) stored in Paprika Insights, ordered newest first. Filter optionally by application (<namespace>/<name>), dashboard_id, category, severity, from/to RFC3339 timestamps, and limit. Read-only.",
			Scope:       mcp.ScopeObserve,
			InputSchema: json.RawMessage(`{"type":"object","properties":{"application":{"type":"string","maxLength":320,"description":"Filter to events matching a Paprika application as <namespace>/<name> (matches service, tags, or title)."},"dashboard_id":` + insightsIDSchema + `,"category":{"type":"string","enum":["deployment","release","incident","alert","maintenance","annotation"]},"severity":{"type":"string","enum":["info","warning","critical"]},"from":{"type":"string","description":"Inclusive start timestamp in RFC3339 format."},"to":{"type":"string","description":"Inclusive end timestamp in RFC3339 format."},"limit":{"type":"integer","minimum":1,"maximum":500,"default":100}},"additionalProperties":false}`),
			Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
				args, err := decodeInsightsToolArgs[insightsListEventsArgs](raw)
				if err != nil {
					return nil, err
				}
				return c.listEvents(ctx, &args)
			},
		},
	}
}

func (c *InsightsAuthoringClient) listAlertRules(ctx context.Context, args *insightsListAlertRulesArgs) (insightsAlertRulesResponse, error) {
	body, _, err := c.requestAuthorized(ctx, http.MethodGet, "alert-rules", nil, nil, false, 2<<20)
	if err != nil {
		return insightsAlertRulesResponse{}, err
	}
	var payload struct {
		Rules []insights.AlertRule `json:"rules"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return insightsAlertRulesResponse{}, connect.NewError(connect.CodeInternal, err)
	}
	out := insightsAlertRulesResponse{Rules: make([]insightsAlertRuleView, 0, len(payload.Rules))}
	qLower := strings.ToLower(strings.TrimSpace(args.Q))
	for i := range payload.Rules {
		rule := payload.Rules[i]
		if !matchesAlertRuleFilter(&rule, args, qLower) {
			continue
		}
		switch rule.State {
		case "firing":
			out.FiringCount++
		case "pending":
			out.PendingCount++
		case "silenced":
			out.SilencedCount++
		default:
			out.NormalCount++
		}
		out.Rules = append(out.Rules, insightsAlertRuleView{
			AlertRule:    rule,
			UIURL:        c.alertRuleUIURL(rule.ID, rule.Application),
			DashboardURL: c.optionalDashboardUIURL(rule.DashboardID),
		})
	}
	out.Total = len(out.Rules)
	return out, nil
}

func (c *InsightsAuthoringClient) listAlertInstances(ctx context.Context, args *insightsListAlertInstancesArgs) (insightsAlertInstancesResponse, error) {
	body, _, err := c.requestAuthorized(ctx, http.MethodGet, "alert-rules/instances", nil, nil, false, 2<<20)
	if err != nil {
		return insightsAlertInstancesResponse{}, err
	}
	var payload struct {
		Instances []insights.AlertInstanceView `json:"instances"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return insightsAlertInstancesResponse{}, connect.NewError(connect.CodeInternal, err)
	}
	out := insightsAlertInstancesResponse{Instances: make([]insightsAlertInstanceEntry, 0, len(payload.Instances))}
	for i := range payload.Instances {
		inst := payload.Instances[i]
		if !matchesAlertInstanceFilter(&inst, args) {
			continue
		}
		out.Instances = append(out.Instances, insightsAlertInstanceEntry{
			AlertInstanceView: inst,
			UIURL:             c.alertRuleUIURL(inst.RuleID, inst.Application),
			DashboardURL:      c.optionalDashboardUIURL(inst.DashboardID),
		})
	}
	out.Total = len(out.Instances)
	return out, nil
}

func matchesAlertInstanceFilter(inst *insights.AlertInstanceView, args *insightsListAlertInstancesArgs) bool {
	if args.RuleID != "" && inst.RuleID != args.RuleID {
		return false
	}
	if args.State != "" && !strings.EqualFold(inst.State, args.State) {
		return false
	}
	if args.Severity != "" && !strings.EqualFold(inst.Severity, args.Severity) {
		return false
	}
	if args.DashboardID != "" && inst.DashboardID != args.DashboardID {
		return false
	}
	return args.Application == "" || matchesAppRef(inst.Application, "", args.Application)
}

func (c *InsightsAuthoringClient) listEvents(ctx context.Context, args *insightsListEventsArgs) (insightsEventsResponse, error) {
	limit := clampEventLimit(args.Limit)
	path := buildEventsPath(args, limit)
	body, _, err := c.requestAuthorized(ctx, http.MethodGet, path, nil, nil, false, 2<<20)
	if err != nil {
		return insightsEventsResponse{}, err
	}
	var payload struct {
		Events []insights.StoredEvent `json:"events"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return insightsEventsResponse{}, connect.NewError(connect.CodeInternal, err)
	}
	filtered := filterEventsByApplication(payload.Events, strings.TrimSpace(args.Application), limit)
	return insightsEventsResponse{
		Events: filtered,
		Total:  len(filtered),
	}, nil
}

func clampEventLimit(requested int) int {
	if requested <= 0 {
		return 100
	}
	if requested > 500 {
		return 500
	}
	return requested
}

func buildEventsPath(args *insightsListEventsArgs, limit int) string {
	query := url.Values{}
	for _, pair := range [][2]string{
		{"dashboardId", args.DashboardID},
		{"category", args.Category},
		{"severity", args.Severity},
		{"from", args.From},
		{"to", args.To},
	} {
		if v := strings.TrimSpace(pair[1]); v != "" {
			query.Set(pair[0], v)
		}
	}
	// When post-filtering by application, pull a broader server window first so
	// matching events are not prematurely clipped by unrelated global events.
	serverLimit := limit
	if strings.TrimSpace(args.Application) != "" && serverLimit < 500 {
		serverLimit = 500
	}
	query.Set("limit", strconv.Itoa(serverLimit))
	return "events?" + query.Encode()
}

func filterEventsByApplication(events []insights.StoredEvent, appFilter string, limit int) []insights.StoredEvent {
	filtered := make([]insights.StoredEvent, 0, min(len(events), limit))
	for i := range events {
		ev := events[i]
		if appFilter != "" && !eventMatchesApplication(&ev, appFilter) {
			continue
		}
		filtered = append(filtered, ev)
		if len(filtered) >= limit {
			break
		}
	}
	return filtered
}

func (c *InsightsAuthoringClient) alertRuleUIURL(ruleID string, app *insights.AlertApplicationRef) string {
	q := url.Values{}
	q.Set("panel", "alerts")
	if ruleID != "" {
		q.Set("alert", ruleID)
	}
	if app != nil && app.Namespace != "" && app.Name != "" {
		q.Set("app", app.Namespace+"/"+app.Name)
	}
	return c.publicURL + "/dashboard/insights/?" + q.Encode()
}

func (c *InsightsAuthoringClient) optionalDashboardUIURL(dashboardID string) string {
	if strings.TrimSpace(dashboardID) == "" {
		return ""
	}
	return c.publicURL + "/dashboard/insights/?dashboard=" + url.QueryEscape(dashboardID)
}

func matchesAlertRuleFilter(rule *insights.AlertRule, args *insightsListAlertRulesArgs, qLower string) bool {
	if args.State != "" && !strings.EqualFold(rule.State, args.State) {
		return false
	}
	if args.Severity != "" && !strings.EqualFold(rule.Severity, args.Severity) {
		return false
	}
	if args.DashboardID != "" && rule.DashboardID != args.DashboardID {
		return false
	}
	if args.Application != "" && !matchesAppRef(rule.Application, rule.Service, args.Application) {
		return false
	}
	if qLower == "" {
		return true
	}
	haystack := strings.ToLower(strings.Join([]string{
		rule.ID, rule.Name, rule.Description, rule.Query, rule.Service, rule.Owner, strings.Join(rule.Tags, " "),
	}, " "))
	return strings.Contains(haystack, qLower)
}

func matchesAppRef(ref *insights.AlertApplicationRef, service, filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return true
	}
	ns, name, hasSlash := strings.Cut(filter, "/")
	if !hasSlash {
		return (ref != nil && strings.EqualFold(ref.Name, filter)) || strings.EqualFold(service, filter)
	}
	ns, name = strings.TrimSpace(ns), strings.TrimSpace(name)
	if ref != nil {
		return strings.EqualFold(ref.Namespace, ns) && strings.EqualFold(ref.Name, name)
	}
	return service != "" && strings.EqualFold(service, name)
}

func eventMatchesApplication(ev *insights.StoredEvent, filter string) bool {
	ns, name, hasSlash := strings.Cut(strings.TrimSpace(filter), "/")
	if !hasSlash {
		name = strings.TrimSpace(filter)
		ns = ""
	}
	nameLower := strings.ToLower(strings.TrimSpace(name))
	fullLower := strings.ToLower(strings.TrimSpace(filter))
	if nameLower == "" {
		return true
	}
	if strings.EqualFold(ev.Service, nameLower) {
		return true
	}
	for _, tag := range ev.Tags {
		t := strings.ToLower(strings.TrimSpace(tag))
		if t == fullLower || t == "app:"+fullLower || t == nameLower || (ns != "" && t == strings.ToLower(ns)+"/"+nameLower) {
			return true
		}
	}
	return strings.Contains(strings.ToLower(ev.Title), nameLower)
}
