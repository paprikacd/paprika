package observabilitygateway

import (
	"encoding/json"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
)

func TestDashboardSignalBoardMarkdownGroupsPanelsAttentionFirst(t *testing.T) {
	fixture := `{
		"schemaVersion": 1,
		"dashboard": {
			"id": "checkout-room",
			"title": "Checkout Signal Room",
			"etag": "\"abc\"",
			"uiUrl": "https://paprika.example.test/dashboard/insights/?dashboard=checkout-room&range=6h"
		},
		"observedAt": "2026-10-26T10:00:00Z",
		"range": {"start": "2026-10-26T04:00:00Z", "end": "2026-10-26T10:00:00Z", "stepSeconds": 60},
		"variables": {"service": "checkout"},
		"state": "ok",
		"attention": {"basis": "declared only", "widgets": 4, "checked": 4, "critical": 1, "warning": 0, "failed": 0, "stale": 0},
		"annotations": {"savedQueryId": "deploys", "signalId": "q_ann", "widgetIds": ["latency"]},
		"widgets": [
			{"id": "ok-rate", "title": "Request Rate", "type": "stat", "unit": "req/s", "decimals": 1, "signalId": "q1", "comparison": {"state": "ok", "window": "1d", "offsetSeconds": 86400, "changeUnit": "req/s", "delta": 12.5, "direction": "up", "assessment": "better"}},
			{"id": "latency", "title": "p95 Latency", "type": "timeseries", "unit": "ms", "decimals": 0, "signalId": "q2", "attention": "critical", "threshold": {"state": "matched", "boundary": 500, "status": "critical", "label": "SLA Breach"}},
			{"id": "slo", "title": "Checkout SLO", "type": "plugin", "pluginId": "slo-summary", "unit": "%", "decimals": 2, "slo": {"basis": "authored", "objective": 99.9, "period": "30d", "evaluatedAt": "2026-10-26T10:00:00Z", "state": "at_risk", "reasons": ["slow_burn"], "counts": {"meeting": 0, "at_risk": 1, "breaching": 0, "unknown": 0}, "groups": [{"labels": {}, "state": "at_risk", "reasons": ["slow_burn"], "availability": 99.85, "budgetRemaining": 42.1}], "groupsOmitted": 0}},
			{"id": "traces", "title": "Slow Traces", "type": "traces", "unit": "ms", "signalId": "q3"}
		],
		"signals": [
			{"id": "q1", "kind": "metrics", "state": "ok", "primarySeries": 0, "seriesReturned": 1, "series": [{"index": 0, "samples": 4, "valid": 4, "missing": 0, "min": 100, "max": 240, "mean": 170, "last": {"timestamp": 1793008800000, "value": 215.4}, "history": [[1, 100], [2, 140], [3, 190], [4, 240]]}]},
			{"id": "q2", "kind": "metrics", "state": "ok", "primarySeries": 0, "seriesReturned": 2, "series": [{"index": 0, "samples": 4, "valid": 4, "missing": 0, "min": 120, "max": 610, "mean": 340, "last": {"timestamp": 1793008800000, "value": 580}, "history": [[1, 120], [2, 260], [3, 410], [4, 580]]}]},
			{"id": "q3", "kind": "traces", "state": "ok", "traces": {"returned": 5, "statusCounts": {"error": 1, "ok": 4}, "examples": [{"traceId": "deadbeef1234", "service": "checkout", "operation": "POST /pay", "status": "error", "durationMs": 712.4, "startTime": 1793008800000}]}},
			{"id": "q_ann", "kind": "records", "state": "ok", "records": {"returned": 2, "columns": [{"key": "time", "type": "timestamp"}, {"key": "label", "type": "string"}], "rows": [["2026-10-26T09:10:00Z", "release v42"]]}}
		]
	}`

	board := dashboardSignalBoardMarkdown(json.RawMessage(fixture))
	require.Contains(t, board, "## Checkout Signal Room (`checkout-room`)")
	require.Contains(t, board, "[Open in Paprika](https://paprika.example.test/dashboard/insights/?dashboard=checkout-room&range=6h)")
	require.Contains(t, board, "`service=checkout`")
	// Critical panel must sort ahead of the nominal panel.
	critPos := strings.Index(board, "| p95 Latency | CRITICAL |")
	okPos := strings.Index(board, "| Request Rate | OK |")
	require.Greater(t, critPos, 0)
	require.Greater(t, okPos, critPos)
	// Sparkline + min..max + comparison delta + SLO + UTC trace preview + dashboard events.
	require.Contains(t, board, "▁▃▆█")
	require.Contains(t, board, "vs 1d: +12.5 req/s better")
	require.Contains(t, board, "99.85% avail")
	require.Contains(t, board, "42.10% budget")
	require.Contains(t, board, "10:00:00Z")
	require.Contains(t, board, "**Dashboard events:** 2 event(s) in window")
	require.LessOrEqual(t, len(board), dashboardBoardMarkdownBytes)

	// Verify top-level annotation signal also resolves cleanly in compact text (not raw q_ann).
	text, err := dashboardQueryText(json.RawMessage(fixture))
	require.NoError(t, err)
	require.Contains(t, text, `q_ann "dashboard events": ok`)
	require.Contains(t, text, "Open in Paprika: https://paprika.example.test/dashboard/insights/?dashboard=checkout-room&range=6h")
}

func TestDashboardQueryDiagnosticsBudgetDoesNotDropSignals(t *testing.T) {
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(dashboardQueryFixture), &body))
	widgets := make([]any, 0, 48)
	for i := range 48 {
		widgets = append(widgets, map[string]any{"id": "w" + string(rune('a'+i%26)) + strings.Repeat("x", i/26), "title": "Broken Widget", "error": map[string]any{"code": "invalid_query", "message": strings.Repeat("bad ", 40)}})
	}
	body["widgets"] = widgets
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	text, err := dashboardQueryText(raw)
	require.NoError(t, err)
	require.Contains(t, text, "More widget errors and signals are available in structuredContent.")
	require.Contains(t, text, `s1 "s1": ok`, "signals must still appear even when widget diagnostics hit their sub-budget")
	require.LessOrEqual(t, len(text), dashboardQueryTextBytes)
}

func TestDashboardQueryRangeEnvelopeAndRenderFilterArgs(t *testing.T) {
	meta, err := validateDashboardQueryEnvelope(json.RawMessage(`{"id":"overview","range":"6h"}`))
	require.NoError(t, err)
	require.Equal(t, "6h", meta.Range)

	_, err = validateDashboardQueryEnvelope(json.RawMessage(`{"id":"overview","range":"2h"}`))
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = validateDashboardQueryEnvelope(json.RawMessage(`{"id":"overview","range":"1h","start":"2026-10-26T00:00:00Z","end":"2026-10-26T01:00:00Z"}`))
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

	rArgs, err := parseDashboardRenderArgs(json.RawMessage(`{"id":"overview","range":"24h","variables":{"service":"checkout"}}`))
	require.NoError(t, err)
	require.Equal(t, "24h", rArgs.Range)
	require.Contains(t, rArgs.Variables, "service")

	_, err = parseDashboardRenderArgs(json.RawMessage(`{"id":"overview","range":"1h","start":"2026-10-26T00:00:00Z","end":"2026-10-26T01:00:00Z"}`))
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	_, err = parseDashboardRenderArgs(json.RawMessage(`{"id":"overview","start":"2026-10-26T00:00:00Z"}`))
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}
