package observabilitygateway

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/insights/variablevalue"
)

const dashboardBoardMarkdownBytes = 8 << 10

var sparklineBlocks = []rune("▁▂▃▄▅▆▇█")

// attachDashboardQueryUIURL injects dashboard.uiUrl into the query_dashboard JSON
// payload, deep-linking to the exact dashboard, variable values, and time window
// in the format ui/packages/insights/src/drilldown.ts parses. It never causes the
// payload to exceed dashboardQueryResponseBytes.
func attachDashboardQueryUIURL(raw json.RawMessage, publicURL, presetRange string, explicitBounds bool) json.RawMessage {
	if publicURL == "" {
		return raw
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(raw, &root) != nil {
		return raw
	}
	var dash map[string]any
	if json.Unmarshal(root["dashboard"], &dash) != nil {
		return raw
	}
	id, ok := dash["id"].(string)
	if !ok || !insightsDocumentID.MatchString(id) {
		return raw
	}
	var vars map[string]variablevalue.Value
	if len(root["variables"]) > 0 && json.Unmarshal(root["variables"], &vars) != nil {
		vars = nil
	}
	var window struct {
		Start string `json:"start"`
		End   string `json:"end"`
	}
	if len(root["range"]) > 0 && json.Unmarshal(root["range"], &window) != nil {
		window.Start, window.End = "", ""
	}

	link := buildDashboardDeepLink(publicURL, id, vars, presetRange, explicitBounds, window.Start, window.End)
	if link == "" {
		return raw
	}
	dash["uiUrl"] = link
	encodedDash, err := json.Marshal(dash)
	if err != nil {
		return raw
	}
	root["dashboard"] = encodedDash
	updated, err := json.Marshal(root)
	if err != nil || len(updated) > dashboardQueryResponseBytes {
		return raw
	}
	return updated
}

func buildDashboardDeepLink(publicURL, id string, vars map[string]variablevalue.Value, presetRange string, explicitBounds bool, start, end string) string {
	params := url.Values{}
	params.Set("dashboard", id)
	if len(vars) > 0 {
		keys := make([]string, 0, len(vars))
		for k := range vars {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var buf strings.Builder
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, kErr := json.Marshal(k)
			vb, vErr := json.Marshal(vars[k])
			if kErr != nil || vErr != nil {
				continue
			}
			buf.Write(kb)
			buf.WriteByte(':')
			buf.Write(vb)
		}
		buf.WriteByte('}')
		params.Set("vars", buf.String())
	}
	if presetRange != "" {
		params.Set("range", presetRange)
	} else if explicitBounds && start != "" && end != "" {
		params.Set("from", start)
		params.Set("to", end)
	}
	full := strings.TrimSuffix(publicURL, "/") + "/dashboard/insights/?" + params.Encode()
	if len(full) > 8192 {
		return strings.TrimSuffix(publicURL, "/") + "/dashboard/insights/?dashboard=" + url.QueryEscape(id)
	}
	return full
}

type boardSeries struct {
	Index       int                  `json:"index"`
	Name        string               `json:"name"`
	Labels      map[string]string    `json:"labels"`
	Samples     int                  `json:"samples"`
	Valid       int                  `json:"valid"`
	Missing     int                  `json:"missing"`
	First       *dashboardTextSample `json:"first"`
	Last        *dashboardTextSample `json:"last"`
	Min         *float64             `json:"min"`
	Max         *float64             `json:"max"`
	Mean        *float64             `json:"mean"`
	TailMissing bool                 `json:"tailMissing"`
	History     [][]json.RawMessage  `json:"history"`
}

type boardSignal struct {
	ID                string                `json:"id"`
	Kind              string                `json:"kind"`
	ProviderID        string                `json:"providerId"`
	State             string                `json:"state"`
	Error             *dashboardTextError   `json:"error"`
	PrimarySeries     *int                  `json:"primarySeries"`
	SeriesReturned    *int                  `json:"seriesReturned"`
	SeriesOmitted     *int                  `json:"seriesOmitted"`
	Series            []boardSeries         `json:"series"`
	Records           *dashboardTextRecords `json:"records"`
	Traces            *dashboardTextTraces  `json:"traces"`
	Truncated         bool                  `json:"truncated"`
	ProviderTruncated bool                  `json:"providerTruncated"`
}

type boardDocument struct {
	SchemaVersion int `json:"schemaVersion"`
	Dashboard     struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		ETag  string `json:"etag"`
		UIURL string `json:"uiUrl"`
	} `json:"dashboard"`
	ObservedAt string `json:"observedAt"`
	Range      struct {
		Start       string  `json:"start"`
		End         string  `json:"end"`
		StepSeconds float64 `json:"stepSeconds"`
	} `json:"range"`
	Variables   map[string]variablevalue.Value `json:"variables"`
	Attention   *dashboardTextAttention        `json:"attention"`
	State       string                         `json:"state"`
	Omitted     []string                       `json:"omitted"`
	Annotations *struct {
		SavedQueryID string              `json:"savedQueryId"`
		SignalID     string              `json:"signalId"`
		Error        *dashboardTextError `json:"error"`
		WidgetIDs    []string            `json:"widgetIds"`
	} `json:"annotations"`
	Widgets []dashboardTextWidget `json:"widgets"`
	Signals []boardSignal         `json:"signals"`
}

// dashboardSignalBoardMarkdown formats a query_dashboard response as a concise,
// panel-grouped Markdown overview sorted by attention severity so humans and
// text-only MCP clients can inspect all signals in one place.
func dashboardSignalBoardMarkdown(raw json.RawMessage) string {
	var doc boardDocument
	if json.Unmarshal(raw, &doc) != nil || doc.SchemaVersion != 1 || doc.Dashboard.ID == "" {
		return ""
	}
	signalsByID := make(map[string]*boardSignal, len(doc.Signals))
	for i := range doc.Signals {
		signalsByID[doc.Signals[i].ID] = &doc.Signals[i]
	}

	var out strings.Builder
	title := strings.TrimSpace(doc.Dashboard.Title)
	if title == "" {
		title = doc.Dashboard.ID
	}
	fmt.Fprintf(&out, "## %s (`%s`)\n", mdCell(shortDashboardText(title, 120)), shortDashboardText(doc.Dashboard.ID, 80))

	// Compact metadata strip
	meta := make([]string, 0, 5)
	if doc.Range.Start != "" && doc.Range.End != "" {
		meta = append(meta, fmt.Sprintf("**Window:** %s → %s (step %ss)", shortUTCTimestamp(doc.Range.Start), shortUTCTimestamp(doc.Range.End), dashboardNumberText(doc.Range.StepSeconds)))
	}
	if len(doc.Variables) > 0 {
		keys := make([]string, 0, len(doc.Variables))
		for k := range doc.Variables {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("`%s=%s`", shortDashboardText(k, 40), shortDashboardText(strings.Trim(variableValueText(doc.Variables[k], 48), `"`), 48)))
		}
		meta = append(meta, "**Vars:** "+strings.Join(parts, ", "))
	}
	if doc.Attention != nil {
		meta = append(meta, fmt.Sprintf("**Attention:** %d critical · %d warning · %d failed · %d stale (%d/%d checked)",
			doc.Attention.Critical, doc.Attention.Warning, doc.Attention.Failed, doc.Attention.Stale, doc.Attention.Checked, doc.Attention.Widgets))
	} else if doc.State != "" {
		meta = append(meta, "**Data state:** "+doc.State)
	}
	if doc.Dashboard.UIURL != "" {
		meta = append(meta, fmt.Sprintf("[Open in Paprika](%s)", doc.Dashboard.UIURL))
	}
	if len(meta) > 0 {
		out.WriteString(strings.Join(meta, " | ") + "\n")
	}
	if len(doc.Omitted) > 0 {
		fmt.Fprintf(&out, "_Detail omitted for 130 KiB budget: %s. Narrow with `widget_ids` to inspect full detail._\n", strings.Join(doc.Omitted, ", "))
	}
	out.WriteString("\n")

	// Sort panels attention-first while preserving original layout order within each tier.
	ordered := make([]int, len(doc.Widgets))
	for i := range doc.Widgets {
		ordered[i] = i
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		return attentionRank(doc.Widgets[ordered[i]].Attention) < attentionRank(doc.Widgets[ordered[j]].Attention)
	})

	out.WriteString("| Panel | Status | Latest | Range / Trend | Notes |\n")
	out.WriteString("| --- | --- | --- | --- | --- |\n")

	var recordPanels []int
	var tracePanels []int
	truncatedTable := false

	for _, idx := range ordered {
		w := &doc.Widgets[idx]
		sig := signalsByID[w.SignalID]
		status, latest, trend, notes := formatBoardPanelRow(w, sig)
		name := mdCell(shortDashboardText(w.Title, 64))
		if name == "" {
			name = "`" + shortDashboardText(w.ID, 64) + "`"
		}
		row := fmt.Sprintf("| %s | %s | %s | %s | %s |\n", name, mdCell(status), mdCell(latest), mdCell(trend), mdCell(notes))
		if out.Len()+len(row)+300 > dashboardBoardMarkdownBytes {
			truncatedTable = true
			break
		}
		out.WriteString(row)
		if sig != nil && sig.Records != nil && len(sig.Records.Rows) > 0 && len(recordPanels) < 2 {
			recordPanels = append(recordPanels, idx)
		}
		if sig != nil && sig.Traces != nil && len(sig.Traces.Examples) > 0 && len(tracePanels) < 2 {
			tracePanels = append(tracePanels, idx)
		}
	}
	if truncatedTable {
		out.WriteString("\n_Additional panels omitted from Markdown board; see `structuredContent` for all widgets._\n")
	}

	// Compact previews for record tables (up to 3 rows x 5 cols) and traces
	for _, idx := range recordPanels {
		w := &doc.Widgets[idx]
		sig := signalsByID[w.SignalID]
		block := formatBoardRecordPreview(w, sig.Records)
		if block != "" && out.Len()+len(block)+120 <= dashboardBoardMarkdownBytes {
			out.WriteString("\n" + block)
		}
	}
	for _, idx := range tracePanels {
		w := &doc.Widgets[idx]
		sig := signalsByID[w.SignalID]
		block := formatBoardTracePreview(w, sig.Traces)
		if block != "" && out.Len()+len(block)+120 <= dashboardBoardMarkdownBytes {
			out.WriteString("\n" + block)
		}
	}
	if doc.Annotations != nil {
		if doc.Annotations.Error != nil {
			line := fmt.Sprintf("\n**Dashboard events error:** `%s` — %s\n", shortDashboardText(doc.Annotations.Error.Code, 40), shortDashboardText(doc.Annotations.Error.Message, 160))
			if out.Len()+len(line) <= dashboardBoardMarkdownBytes {
				out.WriteString(line)
			}
		} else if sig := signalsByID[doc.Annotations.SignalID]; sig != nil && sig.Records != nil {
			line := fmt.Sprintf("\n**Dashboard events:** %d event(s) in window\n", sig.Records.Returned)
			if out.Len()+len(line) <= dashboardBoardMarkdownBytes {
				out.WriteString(line)
			}
		}
	}
	return out.String()
}

func attentionRank(level string) int {
	switch level {
	case "critical":
		return 0
	case "warning":
		return 1
	case "failed":
		return 2
	case "stale":
		return 3
	default:
		return 4
	}
}

func formatBoardPanelRow(w *dashboardTextWidget, sig *boardSignal) (status, latest, trend, notes string) {
	status = panelStatusLabel(w, sig)
	if w.Error != nil {
		return status, "—", "—", fmt.Sprintf("error `%s`: %s", shortDashboardText(w.Error.Code, 40), shortDashboardText(w.Error.Message, 100))
	}
	if sig != nil && sig.Error != nil {
		return status, "—", "—", fmt.Sprintf("provider `%s`: %s", shortDashboardText(sig.Error.Code, 40), shortDashboardText(sig.Error.Message, 100))
	}
	if w.SLO != nil {
		return formatBoardSLORow(w, status)
	}
	if sig == nil {
		return status, "—", "—", "no signal"
	}
	if sig.Records != nil {
		return formatBoardRecordsRow(w, sig, status)
	}
	if sig.Traces != nil {
		return formatBoardTracesRow(w, sig, status)
	}
	return formatBoardMetricsRow(w, sig, status)
}

func panelStatusLabel(w *dashboardTextWidget, sig *boardSignal) string {
	switch w.Attention {
	case "critical":
		return "CRITICAL"
	case "warning":
		return "WARNING"
	case "failed":
		return "FAILED"
	case "stale":
		return "STALE"
	}
	if w.Error != nil || (sig != nil && sig.Error != nil) {
		return "ERROR"
	}
	if w.SLO != nil {
		return strings.ToUpper(w.SLO.State)
	}
	if w.Threshold != nil && w.Threshold.State == "matched" && w.Threshold.Status != "" {
		return strings.ToUpper(w.Threshold.Status)
	}
	if sig != nil {
		return strings.ToUpper(sig.State)
	}
	return "—"
}

func formatBoardSLORow(w *dashboardTextWidget, status string) (string, string, string, string) {
	slo := w.SLO
	latest := fmt.Sprintf("target %s (%s)", dashboardReadingWithUnit(slo.Objective, "%", nil), slo.Period)
	trend := fmt.Sprintf("ok:%d risk:%d breach:%d", slo.Counts.Meeting, slo.Counts.AtRisk, slo.Counts.Breaching)
	noteParts := make([]string, 0, 3)
	if len(slo.Groups) > 0 {
		g := slo.Groups[0]
		if g.Availability != nil {
			latest = sloPercentText(*g.Availability, w.Decimals) + " avail"
		}
		if g.BudgetRemaining != nil {
			trend = sloPercentText(*g.BudgetRemaining, w.Decimals) + " budget"
		}
	}
	if len(slo.Reasons) > 0 {
		noteParts = append(noteParts, strings.Join(slo.Reasons, ", "))
	}
	if slo.GroupsOmitted > 0 {
		noteParts = append(noteParts, fmt.Sprintf("+%d groups", slo.GroupsOmitted))
	}
	return status, latest, trend, strings.Join(noteParts, "; ")
}

func formatBoardRecordsRow(w *dashboardTextWidget, sig *boardSignal, status string) (string, string, string, string) {
	latest := fmt.Sprintf("%d rows", sig.Records.Returned)
	trend := fmt.Sprintf("%d cols", len(sig.Records.Columns)+sig.Records.ColumnsOmitted)
	noteParts := make([]string, 0, 3)
	if w.Ranking != nil {
		counts := make([]string, 0, 3)
		for _, level := range []string{"critical", "warning", "ok"} {
			if n := w.Ranking.Counts[level]; n > 0 {
				counts = append(counts, fmt.Sprintf("%s:%d", level, n))
			}
		}
		if len(counts) > 0 {
			trend = strings.Join(counts, " ")
		}
		if w.Ranking.Hidden != nil && w.Ranking.Hidden.Rows > 0 {
			noteParts = append(noteParts, fmt.Sprintf("%d hidden by limit", w.Ranking.Hidden.Rows))
		}
	}
	if sig.ProviderTruncated {
		noteParts = append(noteParts, "source truncated")
	}
	return status, latest, trend, strings.Join(noteParts, "; ")
}

func formatBoardTracesRow(_ *dashboardTextWidget, sig *boardSignal, status string) (string, string, string, string) {
	latest := fmt.Sprintf("%d traces", sig.Traces.Returned)
	keys := make([]string, 0, len(sig.Traces.StatusCounts))
	for k := range sig.Traces.StatusCounts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s:%d", k, sig.Traces.StatusCounts[k]))
	}
	trend := strings.Join(parts, " ")
	note := ""
	if len(sig.Traces.Examples) > 0 && sig.Traces.Examples[0].DurationMs != nil {
		ex := sig.Traces.Examples[0]
		note = fmt.Sprintf("sample %s (%s ms)", shortDashboardText(ex.Service, 24), dashboardNumberText(*ex.DurationMs))
	}
	return status, latest, trend, note
}

func formatBoardMetricsRow(w *dashboardTextWidget, sig *boardSignal, status string) (string, string, string, string) {
	if len(sig.Series) == 0 {
		return status, "no data", "—", sig.State
	}
	primary := &sig.Series[0]
	if sig.PrimarySeries != nil && *sig.PrimarySeries >= 0 && *sig.PrimarySeries < len(sig.Series) {
		primary = &sig.Series[*sig.PrimarySeries]
	}
	var latest string
	if primary.Last != nil {
		latest = dashboardReadingWithUnit(primary.Last.Value, w.Unit, w.Decimals)
		if primary.TailMissing {
			latest += " (tail missing)"
		}
	} else {
		latest = "missing"
	}

	trendParts := make([]string, 0, 3)
	if spark := historySparkline(primary.History); spark != "" {
		trendParts = append(trendParts, spark)
	}
	if primary.Min != nil && primary.Max != nil {
		trendParts = append(trendParts, fmt.Sprintf("%s..%s", dashboardReadingWithUnit(*primary.Min, "", w.Decimals), dashboardReadingWithUnit(*primary.Max, w.Unit, w.Decimals)))
	} else if primary.Mean != nil {
		trendParts = append(trendParts, "mean "+dashboardReadingWithUnit(*primary.Mean, w.Unit, w.Decimals))
	}
	if w.Comparison != nil && w.Comparison.State == "ok" && w.Comparison.Delta != nil {
		sign := ""
		if *w.Comparison.Delta > 0 {
			sign = "+"
		}
		cmpText := fmt.Sprintf("%s%s", sign, dashboardReadingWithUnit(*w.Comparison.Delta, w.Comparison.ChangeUnit, w.Decimals))
		if w.Comparison.Assessment != "" {
			cmpText += " " + w.Comparison.Assessment
		}
		trendParts = append(trendParts, "vs "+w.Comparison.Window+": "+cmpText)
	}
	trend := strings.Join(trendParts, " · ")
	if trend == "" {
		trend = "—"
	}

	noteParts := make([]string, 0, 5)
	if w.Threshold != nil && w.Threshold.State == "matched" && w.Threshold.Label != "" {
		noteParts = append(noteParts, "band: "+shortDashboardText(w.Threshold.Label, 32))
	}
	if w.Breaches != nil && len(w.Breaches.Summary) > 0 {
		for _, s := range w.Breaches.Summary {
			noteParts = append(noteParts, fmt.Sprintf("%s breach (%d spans)", s.Level, s.Intervals+s.Samples))
		}
	}
	if w.Baseline != nil && w.Baseline.Outside > 0 {
		noteParts = append(noteParts, fmt.Sprintf("%d/%d outside %s baseline", w.Baseline.Outside, w.Baseline.Evaluated, w.Baseline.Window))
	}
	if w.Sample != nil && w.Sample.State == "stale" && w.Sample.AgeSeconds != nil {
		noteParts = append(noteParts, fmt.Sprintf("stale (%s old)", shortAgeSeconds(*w.Sample.AgeSeconds)))
	} else if w.Freshness != nil && w.Freshness.State == "stale" && w.Freshness.AgeSeconds != nil {
		noteParts = append(noteParts, fmt.Sprintf("stale (%s old)", shortAgeSeconds(*w.Freshness.AgeSeconds)))
	}
	if sig.SeriesReturned != nil && *sig.SeriesReturned > 1 {
		noteParts = append(noteParts, fmt.Sprintf("%d series", *sig.SeriesReturned))
	}
	if sig.ProviderTruncated {
		noteParts = append(noteParts, "source truncated")
	}
	return status, latest, trend, strings.Join(noteParts, "; ")
}

func formatBoardRecordPreview(w *dashboardTextWidget, rec *dashboardTextRecords) string {
	cols := len(rec.Columns)
	if cols == 0 || len(rec.Rows) == 0 {
		return ""
	}
	if cols > 5 {
		cols = 5
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### %s (%d rows returned)\n| ", mdCell(shortDashboardText(w.Title, 64)), rec.Returned)
	for i := 0; i < cols; i++ {
		if i > 0 {
			b.WriteString(" | ")
		}
		b.WriteString(mdCell(shortDashboardText(rec.Columns[i].Key, 24)))
	}
	b.WriteString(" |\n| ")
	for i := 0; i < cols; i++ {
		if i > 0 {
			b.WriteString(" | ")
		}
		b.WriteString("---")
	}
	b.WriteString(" |\n")
	rows := len(rec.Rows)
	if rows > 3 {
		rows = 3
	}
	for r := 0; r < rows; r++ {
		b.WriteString("| ")
		for c := 0; c < cols && c < len(rec.Rows[r]); c++ {
			if c > 0 {
				b.WriteString(" | ")
			}
			b.WriteString(mdCell(shortDashboardText(boardRecordCellText(rec.Rows[r][c], rec.Columns[c].Unit, w.Decimals), 32)))
		}
		b.WriteString(" |\n")
	}
	return b.String()
}

func boardRecordCellText(raw json.RawMessage, unit string, decimals *int) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "—"
	}
	var num float64
	if json.Unmarshal(raw, &num) == nil && !math.IsNaN(num) && !math.IsInf(num, 0) {
		return dashboardReadingWithUnit(num, unit, decimals)
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var flag bool
	if json.Unmarshal(raw, &flag) == nil {
		if flag {
			return "true"
		}
		return "false"
	}
	return trimmed
}

func formatBoardTracePreview(w *dashboardTextWidget, traces *dashboardTextTraces) string {
	if len(traces.Examples) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### %s (sample traces)\n| Trace | Service | Operation | Status | Duration | Start (UTC) |\n| --- | --- | --- | --- | --- | --- |\n", mdCell(shortDashboardText(w.Title, 64)))
	limit := len(traces.Examples)
	if limit > 3 {
		limit = 3
	}
	for i := 0; i < limit; i++ {
		ex := traces.Examples[i]
		dur := "—"
		if ex.DurationMs != nil {
			dur = dashboardNumberText(*ex.DurationMs) + " ms"
		}
		start := "—"
		if ex.StartTime != nil {
			start = time.UnixMilli(int64(*ex.StartTime)).UTC().Format("15:04:05Z")
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %s | %s |\n",
			shortDashboardText(ex.TraceID, 16),
			mdCell(shortDashboardText(ex.Service, 24)),
			mdCell(shortDashboardText(ex.Operation, 32)),
			mdCell(shortDashboardText(ex.Status, 12)),
			dur, start)
	}
	return b.String()
}

func historySparkline(history [][]json.RawMessage) string {
	if len(history) < 2 {
		return ""
	}
	vals := make([]*float64, 0, len(history))
	lo, hi := math.Inf(1), math.Inf(-1)
	finiteCount := 0
	for _, pt := range history {
		if len(pt) < 2 {
			continue
		}
		var v float64
		if json.Unmarshal(pt[1], &v) == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
			cp := v
			vals = append(vals, &cp)
			if v < lo {
				lo = v
			}
			if v > hi {
				hi = v
			}
			finiteCount++
		} else {
			vals = append(vals, nil)
		}
	}
	if finiteCount < 2 {
		return ""
	}
	span := hi - lo
	var b strings.Builder
	for _, v := range vals {
		if v == nil {
			b.WriteRune('·')
			continue
		}
		idx := 3
		if span > 0 {
			idx = int(math.Round(((*v - lo) / span) * float64(len(sparklineBlocks)-1)))
			if idx < 0 {
				idx = 0
			} else if idx >= len(sparklineBlocks) {
				idx = len(sparklineBlocks) - 1
			}
		}
		b.WriteRune(sparklineBlocks[idx])
	}
	return b.String()
}

func shortUTCTimestamp(raw string) string {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC().Format("2006-01-02 15:04 UTC")
	}
	return shortDashboardText(raw, 24)
}

func shortAgeSeconds(sec float64) string {
	if sec < 60 {
		return fmt.Sprintf("%.0fs", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%.0fm", sec/60)
	}
	return fmt.Sprintf("%.1fh", sec/3600)
}

func mdCell(text string) string {
	text = strings.ReplaceAll(text, "\r", " ")
	text = strings.ReplaceAll(text, "\n", " ")
	return strings.ReplaceAll(text, "|", `\|`)
}
