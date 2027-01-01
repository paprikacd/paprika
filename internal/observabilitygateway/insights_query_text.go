package observabilitygateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/benebsworth/paprika/internal/insights/variablevalue"
)

func dashboardQueryText(raw json.RawMessage) (string, error) {
	var summary dashboardTextSummary
	if err := json.Unmarshal(raw, &summary); err != nil {
		return "", fmt.Errorf("decode dashboard summary: %w", err)
	}
	if summary.SchemaVersion != 1 || summary.Dashboard.ID == "" || summary.Signals == nil || summary.Widgets == nil {
		return "", errors.New("missing dashboard summary fields")
	}
	var out strings.Builder
	// The attention summary leads, so a text-only client reads the counts before any detail.
	appendDashboardAttentionText(&out, summary.Attention, summary.Widgets)
	appendDashboardHeaderText(&out, &summary)
	appendDashboardOmittedText(&out, summary.Omitted)
	if summary.Variables != nil {
		appendDashboardVariablesText(&out, summary.Variables)
	}
	appendDashboardDeclaredVariablesText(&out, summary.VariableDefinitions)
	appendDashboardWarningsText(&out, summary.Warnings)
	// A widget can fail before it has a signal (for example, a missing saved
	// query). Report these within a dedicated diagnostic budget so errors never
	// starve thresholds, SLOs, breaches, or signal summaries.
	appendDashboardWidgetDiagnostics(&out, summary.Widgets, summary.Annotations)
	appendDashboardThresholdsText(&out, summary.Widgets)
	appendDashboardRankingText(&out, summary.Widgets)
	appendDashboardComparisonText(&out, summary.Widgets)
	appendDashboardBaselineText(&out, summary.Widgets)
	appendDashboardBreachesText(&out, summary.Widgets)
	appendDashboardSLOText(&out, summary.Widgets)
	dashboardAnnotationSignalID := ""
	if summary.Annotations != nil {
		dashboardAnnotationSignalID = summary.Annotations.SignalID
	}
	for index := range summary.Signals {
		line := dashboardSignalText(&summary.Signals[index], summary.Widgets, dashboardAnnotationSignalID)
		if out.Len()+len(line)+80 > dashboardQueryTextBytes {
			out.WriteString("More signals are available in structuredContent.\n")
			break
		}
		out.WriteString(line + "\n")
	}
	if summary.Dashboard.UIURL != "" && out.Len()+len(summary.Dashboard.UIURL)+20 <= dashboardQueryTextBytes {
		fmt.Fprintf(&out, "Open in Paprika: %s\n", summary.Dashboard.UIURL)
	}
	return out.String(), nil
}

// appendDashboardAttentionText writes the counts of widgets needing attention, then the
// widgets themselves, bounded. It states what is counted, so the counts are not read as a
// health verdict. Nothing is written when the structured output carries no summary.
func appendDashboardAttentionText(out *strings.Builder, attention *dashboardTextAttention, widgets []dashboardTextWidget) {
	if attention == nil {
		return
	}
	summary := "none"
	if counts := dashboardAttentionCountsText(attention); len(counts) > 0 {
		summary = strings.Join(counts, ", ")
	}
	fmt.Fprintf(out, "Attention: %s; %d of %d widgets checked. Declared statuses, failures and staleness only; not a health verdict.\n", summary, attention.Checked, attention.Widgets)
	items, shown, total := dashboardAttentionWidgetsText(widgets)
	if total > 0 {
		fmt.Fprintf(out, "Attention widgets: %s", items)
		if shown < total {
			fmt.Fprintf(out, " (%d more in structuredContent)", total-shown)
		}
		out.WriteByte('\n')
	}
}

// dashboardAttentionCountsText lists the non-zero buckets in reading order.
func dashboardAttentionCountsText(attention *dashboardTextAttention) []string {
	var counts []string
	for _, entry := range []struct {
		name  string
		count int
	}{{"critical", attention.Critical}, {"warning", attention.Warning}, {"failed", attention.Failed}, {"stale", attention.Stale}} {
		if entry.count > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", entry.count, entry.name))
		}
	}
	return counts
}

// dashboardAttentionWidgetsText names the widgets that need attention within a fixed budget.
// It returns the text, how many were named and how many need attention in all.
func dashboardAttentionWidgetsText(widgets []dashboardTextWidget) (text string, shown, total int) {
	var items strings.Builder
	for index := range widgets {
		widget := &widgets[index]
		if widget.Attention == "" {
			continue
		}
		total++
		reason := widget.Attention
		if widget.Type == "timeseries" && (reason == "critical" || reason == "warning") && (widget.Breaches == nil || widget.Breaches.LatestLevel != reason) {
			reason += " in window"
		}
		item := fmt.Sprintf("%s %s", strconv.Quote(shortDashboardText(widget.ID, 80)), reason)
		if items.Len()+len(item)+2 > 600 {
			continue
		}
		if shown > 0 {
			items.WriteString("; ")
		}
		items.WriteString(item)
		shown++
	}
	return items.String(), shown, total
}

// appendDashboardBreachesText describes each time series' breaches in the window: the
// level totals, then the most recent intervals. Bounded, and the structured output
// remains complete.
func appendDashboardBreachesText(out *strings.Builder, widgets []dashboardTextWidget) {
	var lines strings.Builder
	truncated := false
	for index := range widgets {
		widget := &widgets[index]
		if widget.Breaches == nil {
			continue
		}
		line := dashboardBreachLineText(widget)
		if lines.Len()+len(line) > 1000 || out.Len()+lines.Len()+len(line)+128 > dashboardQueryTextBytes {
			truncated = true
			break
		}
		lines.WriteString(line)
	}
	out.WriteString(lines.String())
	if truncated {
		out.WriteString("More breach details are available in structuredContent.\n")
	}
}

// dashboardBreachLineText describes one time series' breaches: the window totals per level, the
// band of the newest sample, and the most recent intervals.
func dashboardBreachLineText(widget *dashboardTextWidget) string {
	var line strings.Builder
	fmt.Fprintf(&line, "widget %s breaches:", strconv.Quote(shortDashboardText(widget.ID, 80)))
	if len(widget.Breaches.Summary) == 0 {
		line.WriteString(" none in the returned window;")
	}
	for _, level := range widget.Breaches.Summary {
		fmt.Fprintf(&line, " %s in window: intervals=%d, merged=%s ms, samples=%d;", strconv.Quote(shortDashboardText(level.Level, 16)), level.Intervals, dashboardNumberText(level.DurationMs), level.Samples)
	}
	if widget.Breaches.LatestLevel != "" {
		fmt.Fprintf(&line, " latest sample: %s now;", strconv.Quote(shortDashboardText(widget.Breaches.LatestLevel, 16)))
	} else {
		line.WriteString(" latest sample: not in a breach band;")
	}
	shown := widget.Breaches.Intervals[max(0, len(widget.Breaches.Intervals)-3):]
	for _, interval := range shown {
		fmt.Fprintf(&line, " [series %d %s %s %s-%s ms]", interval.Series, strconv.Quote(shortDashboardText(interval.Name, 96)), strconv.Quote(shortDashboardText(interval.Level, 16)), dashboardNumberText(interval.Start), dashboardNumberText(interval.End))
	}
	// Intervals listed in structuredContent but not shown here are named apart from intervalsOmitted,
	// which counts intervals that structuredContent does not list at all.
	if listed := len(widget.Breaches.Intervals) - len(shown); listed > 0 {
		fmt.Fprintf(&line, " (%d more listed in structuredContent)", listed)
	}
	if widget.Breaches.IntervalsOmitted > 0 {
		fmt.Fprintf(&line, " (%d not listed)", widget.Breaches.IntervalsOmitted)
	}
	line.WriteByte('\n')
	return line.String()
}

// appendDashboardSLOText describes each slo-summary widget's objective: its state, its reasons, the
// counts and the listed groups. Bounded, and the structured output remains complete.
func appendDashboardSLOText(out *strings.Builder, widgets []dashboardTextWidget) {
	var lines strings.Builder
	truncated := false
	for index := range widgets {
		widget := &widgets[index]
		if widget.SLO == nil {
			continue
		}
		line := dashboardSLOLineText(widget)
		if lines.Len()+len(line) > 1000 || out.Len()+lines.Len()+len(line)+128 > dashboardQueryTextBytes {
			truncated = true
			break
		}
		lines.WriteString(line)
	}
	out.WriteString(lines.String())
	if truncated {
		out.WriteString("More SLO details are available in structuredContent.\n")
	}
}

// dashboardSLOLineText is one slo-summary widget's line. Each percentage uses the widget's decimals, as the card
// does: the objective stays in Auto so it keeps its own value, and a value under 100 never reads as 100.
func dashboardSLOLineText(widget *dashboardTextWidget) string {
	slo := widget.SLO
	var line strings.Builder
	fmt.Fprintf(&line, "widget %s objective %s over %s: state %s", strconv.Quote(shortDashboardText(widget.ID, 80)), dashboardReadingWithUnit(slo.Objective, "%", nil), shortDashboardText(slo.Period, 8), shortDashboardText(slo.State, 16))
	if len(slo.Reasons) > 0 {
		fmt.Fprintf(&line, " (%s)", shortDashboardText(strings.Join(slo.Reasons, ", "), 96))
	}
	fmt.Fprintf(&line, "; meeting=%d at_risk=%d breaching=%d unknown=%d;", slo.Counts.Meeting, slo.Counts.AtRisk, slo.Counts.Breaching, slo.Counts.Unknown)
	for _, group := range slo.Groups {
		availability, budget := sloUnknownWord(group.Reasons), "n/a"
		if group.Availability != nil {
			availability = sloPercentText(*group.Availability, widget.Decimals)
		}
		if group.BudgetRemaining != nil {
			budget = sloPercentText(*group.BudgetRemaining, widget.Decimals)
		}
		fmt.Fprintf(&line, " [%s %s availability %s budget %s]", shortDashboardText(sloLabelsText(group.Labels), 96), shortDashboardText(group.State, 16), availability, budget)
	}
	if slo.GroupsOmitted > 0 {
		noun := "groups"
		if slo.GroupsOmitted == 1 {
			noun = "group"
		}
		fmt.Fprintf(&line, " (%d more %s in structuredContent)", slo.GroupsOmitted, noun)
	}
	line.WriteByte('\n')
	return line.String()
}

// sloUnknownWord says why a group has no availability. A truncated result is not traffic, so it never reads as
// "no traffic": an agent must not take a dropped series for zero requests.
func sloUnknownWord(reasons []string) string {
	for _, reason := range reasons {
		switch reason {
		case "incomplete":
			return "not proven (truncated)"
		case "no_traffic":
			return "no traffic"
		}
	}
	return "no data"
}

// sloPercentText is a percentage at the widget's decimals. Fixed decimals can round a value under 100 up to 100,
// so that case falls back to Auto, as the card does. A negative value keeps its sign too: an overspend of 0.04% at
// zero decimals would read as "0%", so that case also falls back to Auto.
func sloPercentText(value float64, decimals *int) string {
	text := dashboardReadingWithUnit(value, "%", decimals)
	if value < 100 && strings.HasPrefix(text, "100") {
		return dashboardReadingWithUnit(value, "%", nil)
	}
	if value < 0 && isZeroPercentText(text) {
		return dashboardReadingWithUnit(value, "%", nil)
	}
	return text
}

// isZeroPercentText reports whether a percentage text is zero with or without its sign, such as "0%" or "-0.0%".
func isZeroPercentText(text string) bool {
	return strings.Trim(strings.TrimPrefix(text, "-"), "0.%") == ""
}

// sloLabelsText is the group's labels as name=value pairs in name order, or "all" for an ungrouped objective.
func sloLabelsText(labels map[string]string) string {
	if len(labels) == 0 {
		return "all"
	}
	names := make([]string, 0, len(labels))
	for name := range labels {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, name+"="+labels[name])
	}
	return strings.Join(parts, ",")
}

// dashboardOmissionPhrases says what each name in the structured omitted list dropped, for text
// readers. The names match the server's ladder; an unknown name is shown as it is.
var dashboardOmissionPhrases = map[string]string{
	"variableOptions": "variable source values (state, counts and currentValue kept)",
	"baselineSeries":  "per-series baseline bands and their runs (band totals and the series count kept)",
	"breachIntervals": "listed breach intervals and their series names (window summaries kept)",
	"rankingRows":     "ranked row previews and their columns and statuses (counts and hidden rows kept)",
	"breaches":        "per-widget breach objects",
	"bandSeries":      "band series objects (their drawn and omitted counts too)",
	"sample":          "time-series freshness, the limit, lastTimestamp and age of stale samples, samples whose state is not stale, and stale samples on widgets already marked stale",
	"sloBurn":         "burn windows of slo-summary groups (state, reasons and budget kept)",
}

// appendDashboardOmittedText states what was dropped to fit the result cap, in the order it was
// dropped, so a text-only reader knows the structured output has less detail than the widgets had.
func appendDashboardOmittedText(out *strings.Builder, omitted []string) {
	if len(omitted) == 0 {
		return
	}
	phrases := make([]string, 0, len(omitted))
	for _, name := range omitted {
		phrase, known := dashboardOmissionPhrases[name]
		if !known {
			phrase = shortDashboardText(name, 40)
		}
		phrases = append(phrases, phrase)
	}
	fmt.Fprintf(out, "Omitted from structuredContent to fit the result cap, in this order: %s. Attention counts are unchanged. Narrow the query with widget_ids to get the omitted detail back.\n", strings.Join(phrases, "; "))
}

func appendDashboardHeaderText(out *strings.Builder, summary *dashboardTextSummary) {
	fmt.Fprintf(out, "Dashboard %s: %s. Structured content is authoritative; state is data availability, not health.\n", strconv.Quote(shortDashboardText(summary.Dashboard.ID, 80)), shortDashboardText(summary.State, 24))
	if summary.Range.Start != "" && summary.Range.End != "" {
		fmt.Fprintf(out, "Range %s to %s; step=%ss", strconv.Quote(shortDashboardText(summary.Range.Start, 80)), strconv.Quote(shortDashboardText(summary.Range.End, 80)), strconv.FormatFloat(summary.Range.StepSeconds, 'g', -1, 64))
		if summary.ObservedAt != "" {
			fmt.Fprintf(out, "; observed at %s", strconv.Quote(shortDashboardText(summary.ObservedAt, 80)))
		}
		if summary.Dashboard.ETag != "" {
			fmt.Fprintf(out, "; dashboard ETag=%s", strconv.Quote(shortDashboardText(summary.Dashboard.ETag, 120)))
		}
		out.WriteByte('\n')
	}
}

func appendDashboardWidgetDiagnostics(out *strings.Builder, widgets []dashboardTextWidget, annotations *struct {
	SavedQueryID string              `json:"savedQueryId"`
	SignalID     string              `json:"signalId"`
	Error        *dashboardTextError `json:"error"`
	WidgetIDs    []string            `json:"widgetIds"`
}) {
	const diagnosticBudget = 2400
	var lines strings.Builder
	truncated := false
	truncatedErrors := false
	if annotations != nil && annotations.Error != nil {
		line := fmt.Sprintf("dashboard events: error %s: %s\n", strconv.Quote(shortDashboardText(annotations.Error.Code, 80)), strconv.Quote(shortDashboardText(annotations.Error.Message, 240)))
		if out.Len()+len(line)+128 <= dashboardQueryTextBytes {
			lines.WriteString(line)
		}
	}
	for index := range widgets {
		widget := &widgets[index]
		// Freshness is described only where a limit judges it; an unjudged age stays in the
		// structured output.
		if line, judged := dashboardFreshnessText(widget); judged {
			if lines.Len()+len(line) > diagnosticBudget || out.Len()+lines.Len()+len(line)+128 > dashboardQueryTextBytes {
				truncated = true
				break
			}
			lines.WriteString(line)
		}
		for _, detail := range []struct {
			suffix string
			err    *dashboardTextError
		}{{"", widget.Error}, {" events", widget.AnnotationError}} {
			if detail.err == nil {
				continue
			}
			line := fmt.Sprintf("widget %s %s%s: error %s: %s\n", strconv.Quote(shortDashboardText(widget.ID, 80)), strconv.Quote(shortDashboardText(widget.Title, 160)), detail.suffix, strconv.Quote(shortDashboardText(detail.err.Code, 80)), strconv.Quote(shortDashboardText(detail.err.Message, 240)))
			if lines.Len()+len(line) > diagnosticBudget || out.Len()+lines.Len()+len(line)+128 > dashboardQueryTextBytes {
				truncated = true
				truncatedErrors = true
				break
			}
			lines.WriteString(line)
		}
		if truncated {
			break
		}
	}
	out.WriteString(lines.String())
	if truncated {
		if truncatedErrors {
			out.WriteString("More widget errors and signals are available in structuredContent.\n")
		} else {
			out.WriteString("More widget details and signals are available in structuredContent.\n")
		}
	}
}

// dashboardNumberText formats a reading for text: six significant digits, so floating-point noise such as
// 5.878749999999975 reads as 5.87875. Integers below 1e15 keep every digit (1234567 stays whole), because a count or an
// identifier read as an exponent loses its exactness. Non-integers below 1e15 keep six significant digits in fixed
// notation (1234567.5 reads as 1234568, 0.0123456789 as 0.0123457), never an exponent. Structured content keeps the
// exact number.
func dashboardNumberText(value float64) string {
	if value == 0 {
		return "0"
	}
	magnitude := math.Abs(value)
	if value == math.Trunc(value) && magnitude < 1e15 {
		return strconv.FormatFloat(value, 'f', -1, 64)
	}
	if magnitude >= 1e15 || magnitude < 1e-4 || math.IsNaN(value) || math.IsInf(value, 0) {
		return dashboardTrimExponent(strconv.FormatFloat(value, 'g', 6, 64))
	}
	places := max(0, 5-int(math.Floor(math.Log10(magnitude))))
	text := strconv.FormatFloat(value, 'f', places, 64)
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return text
}

// appendDashboardBandText writes a matched band's boundary, then its status, colour and label, printing only the
// fields the band names.
func appendDashboardBandText(line *strings.Builder, threshold *dashboardTextThreshold, unit string, decimals *int) {
	if threshold.Boundary != nil {
		fmt.Fprintf(line, "; boundary=%s", dashboardReadingWithUnit(*threshold.Boundary, unit, decimals))
	}
	if threshold.Status != "" {
		fmt.Fprintf(line, "; status=%s", strconv.Quote(shortDashboardText(threshold.Status, 16)))
	}
	if threshold.Color != "" {
		fmt.Fprintf(line, "; color=%s", strconv.Quote(shortDashboardText(threshold.Color, 16)))
	}
	if threshold.Label != "" {
		fmt.Fprintf(line, "; label=%s", strconv.Quote(shortDashboardText(threshold.Label, 80)))
	}
}

// dashboardFreshnessText describes a widget whose sample is judged. The sample names the limit
// and its basis; a document from the first contract carries only the freshness object.
func dashboardFreshnessText(widget *dashboardTextWidget) (string, bool) {
	id := strconv.Quote(shortDashboardText(widget.ID, 80))
	if sample := widget.Sample; sample != nil && sample.Basis != "" && sample.StaleAfterSeconds != nil {
		limit := dashboardNumberText(*sample.StaleAfterSeconds) + "s"
		if sample.Basis == "cadence" {
			limit += ", twice the longest cadence"
		}
		line := fmt.Sprintf("widget %s: returned sample freshness=%s (threshold %s", id, sample.State, limit)
		if sample.AgeSeconds != nil {
			line += fmt.Sprintf(", age %.0fs", *sample.AgeSeconds)
		}
		return line + "); relative to range end, not scrape health\n", true
	}
	if widget.Freshness == nil || widget.Freshness.ThresholdSeconds == nil {
		return "", false
	}
	line := fmt.Sprintf("widget %s: returned sample freshness=%s (threshold %ds", id, widget.Freshness.State, *widget.Freshness.ThresholdSeconds)
	if widget.Freshness.AgeSeconds != nil {
		line += fmt.Sprintf(", age %.0fs", *widget.Freshness.AgeSeconds)
	}
	return line + "); relative to range end, not scrape health\n", true
}

// appendDashboardBandSeriesText says which series set a multi-series band and how many the
// visualization drew, so a reader can tell a band from a series it never shows.
func appendDashboardBandSeriesText(line *strings.Builder, bands *dashboardTextBandSeries) {
	if bands == nil {
		return
	}
	if bands.Series != nil {
		fmt.Fprintf(line, "; series=%d name=%s", *bands.Series, strconv.Quote(shortDashboardText(bands.Name, 96)))
	}
	fmt.Fprintf(line, "; evaluated=%d omitted=%d", bands.Evaluated, bands.Omitted)
}

// appendDashboardComparisonText names each stat's change against its earlier window. A state other than ok or partial
// says why there is no change, and not_run is never read as no change.
func appendDashboardComparisonText(out *strings.Builder, widgets []dashboardTextWidget) {
	for index := range widgets {
		widget := &widgets[index]
		if widget.Comparison == nil {
			continue
		}
		compare := widget.Comparison
		var line strings.Builder
		fmt.Fprintf(&line, "widget %s: change vs %s earlier: state=%s", strconv.Quote(shortDashboardText(widget.ID, 80)), comparisonWindowText(compare), strconv.Quote(shortDashboardText(compare.State, 24)))
		// The change follows the widget's decimals, as the displayed reading does. A percentage keeps its own unit.
		// A change that rounds to nothing reads as "≈0", with no sign.
		if compare.Delta != nil {
			fmt.Fprintf(&line, " delta=%s", shortDashboardText(comparisonChangeText(*compare.Delta, compare.ChangeUnit, widget.Decimals, compare.Direction == "flat"), 80))
		}
		if compare.Percent != nil {
			fmt.Fprintf(&line, " percent=%s", shortDashboardText(comparisonChangeText(*compare.Percent, "%", widget.Decimals, compare.Direction == "flat"), 40))
		}
		if compare.Direction != "" {
			fmt.Fprintf(&line, " direction=%s", compare.Direction)
		}
		if compare.Assessment != "" {
			fmt.Fprintf(&line, " assessment=%s", compare.Assessment)
		}
		if compare.Reason != "" {
			fmt.Fprintf(&line, " reason=%s", strconv.Quote(shortDashboardText(compare.Reason, 48)))
		}
		line.WriteByte('\n')
		if out.Len()+line.Len()+128 > dashboardQueryTextBytes {
			return
		}
		out.WriteString(line.String())
	}
}

// appendDashboardRankingText says how a ranked record table's loaded rows rank: the declared critical and
// warning counts, the top row and any truncation. Counts are whole numbers, and the ranking covers only
// the rows that were loaded.
func appendDashboardRankingText(out *strings.Builder, widgets []dashboardTextWidget) {
	for index := range widgets {
		widget := &widgets[index]
		if widget.Ranking == nil || widget.Ranking.Counts == nil {
			continue
		}
		line := rankingTextLine(widget.Title, widget.Ranking, widget.Decimals)
		if out.Len()+len(line)+128 > dashboardQueryTextBytes {
			return
		}
		out.WriteString(line)
	}
}

// rankingTextLine is one ranked table's synopsis line, ending in a newline.
func rankingTextLine(title string, ranking *dashboardTextRanking, decimals *int) string {
	var line strings.Builder
	fmt.Fprintf(&line, "ranked %s: critical=%d warning=%d of %d loaded", strconv.Quote(shortDashboardText(title, 80)), ranking.Counts["critical"], ranking.Counts["warning"], ranking.Evaluated)
	if len(ranking.Rows) > 0 && len(ranking.Rows[0]) > 0 {
		if top, ok := rankingCellText(ranking.Rows[0][0], decimals); ok {
			fmt.Fprintf(&line, "; top: %s", shortDashboardText(top, 80))
		}
	}
	if ranking.Hidden != nil && ranking.Hidden.Rows > 0 {
		fmt.Fprintf(&line, "; %d rows not shown (critical %d, warning %d)", ranking.Hidden.Rows, ranking.Hidden.Critical, ranking.Hidden.Warning)
	}
	if ranking.Partial && ranking.Reason != "" {
		fmt.Fprintf(&line, "; %s", shortDashboardText(ranking.Reason, 120))
	}
	line.WriteByte('\n')
	return line.String()
}

// Keep visual-band context bounded independently of data signals. These are
// authored thresholds, not inferred health or alert states.
func appendDashboardThresholdsText(out *strings.Builder, widgets []dashboardTextWidget) {
	var lines strings.Builder
	total, shown := 0, 0
	for index := range widgets {
		widget := &widgets[index]
		if widget.Threshold == nil {
			continue
		}
		total++
		var line strings.Builder
		fmt.Fprintf(&line, "widget %s: configured visual band=%s", strconv.Quote(shortDashboardText(widget.ID, 80)), strconv.Quote(shortDashboardText(widget.Threshold.State, 24)))
		if widget.Threshold.State == "matched" {
			appendDashboardBandText(&line, widget.Threshold, widget.Unit, widget.Decimals)
		}
		appendDashboardBandSeriesText(&line, widget.BandSeries)
		line.WriteByte('\n')
		if lines.Len()+line.Len() <= 1000 && out.Len()+lines.Len()+line.Len()+128 <= dashboardQueryTextBytes {
			lines.WriteString(line.String())
			shown++
		}
	}
	out.WriteString(lines.String())
	if shown < total && out.Len()+100 < dashboardQueryTextBytes {
		fmt.Fprintf(out, "%d visual bands omitted; see structuredContent.\n", total-shown)
	}
}

// Variables are the effective values for this snapshot (saved defaults plus
// overrides), not necessarily user overrides. Bound the synopsis separately so
// long untrusted labels cannot crowd out errors and other signals.
func appendDashboardVariablesText(out *strings.Builder, variables map[string]variablevalue.Value) {
	keys := make([]string, 0, len(variables))
	for key := range variables {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out.WriteString("Selected variables:")
	if len(keys) == 0 {
		out.WriteString(" none\n")
		return
	}
	var entries strings.Builder
	shown := 0
	for _, key := range keys {
		item := fmt.Sprintf(" %s=%s", strconv.Quote(shortDashboardText(key, 48)), variableValueText(variables[key], 96))
		if entries.Len()+len(item) > 1000 {
			break
		}
		entries.WriteString(item)
		shown++
	}
	out.WriteString(entries.String())
	if shown < len(keys) {
		fmt.Fprintf(out, " (%d variables omitted; see structuredContent)", len(keys)-shown)
	}
	out.WriteByte('\n')
}

const (
	dashboardTextVariableOptions = 8    // Options named per variable; the rest are counted.
	dashboardTextVariableBytes   = 1000 // The synopsis line's bound; later variables are counted, not named.
)

// appendDashboardDeclaredVariablesText names each declared variable with its label, default and options, so a
// text-only client can choose values without a get_dashboard read. Structured content holds the full definitions.
func appendDashboardDeclaredVariablesText(out *strings.Builder, definitions []dashboardTextVariable) {
	if len(definitions) == 0 {
		return
	}
	var entries strings.Builder
	shown := 0
	for index := range definitions {
		entry := declaredVariableText(&definitions[index])
		if shown > 0 && entries.Len()+len(entry) > dashboardTextVariableBytes {
			break
		}
		if shown > 0 {
			entries.WriteString("; ")
		}
		entries.WriteString(entry)
		shown++
	}
	out.WriteString("Declared variables: ")
	out.WriteString(entries.String())
	if shown < len(definitions) {
		fmt.Fprintf(out, " (%d more; see structuredContent)", len(definitions)-shown)
	}
	out.WriteString(".\n")
}

// sourcedVariableStateText says what a sourced variable resolved to for this call. Each state names its own
// outcome in plain words, so an agent knows whether the values are usable without reading structuredContent.
func sourcedVariableStateText(definition *dashboardTextVariable) string {
	options := definition.SourceOptions
	switch options.State {
	case "ready":
		return readySourceValuesText(definition)
	case "empty":
		return "; its source returned no values"
	case "failed":
		if options.Error == nil || options.Error.Code == "" {
			return "; its source failed"
		}
		return "; its source failed (" + options.Error.Code + ")"
	case "needs_variable":
		return "; set " + options.NeedsVariable + " to load its values"
	case "not_run":
		return "; its source was not queried in time"
	}
	return ""
}

// readySourceValuesText names the first values a ready source returned, and says how many more there are.
func readySourceValuesText(definition *dashboardTextVariable) string {
	options := definition.SourceOptions
	named := make([]string, 0, dashboardTextVariableOptions)
	for index, value := range options.Values {
		if index == dashboardTextVariableOptions {
			break
		}
		named = append(named, strconv.Quote(shortDashboardText(value, 48)))
	}
	// Values past the byte budget or dropped by the omission ladder are not in structuredContent either, so they
	// are counted apart from the listed values the text does not name.
	var text string
	if len(named) > 0 {
		text = " values from its " + definition.Source + " source " + strings.Join(named, ", ")
		if more := len(options.Values) - len(named); more > 0 {
			text += fmt.Sprintf(" (+%d more; see structuredContent)", more)
		}
		if options.ValuesOmitted > 0 {
			text += fmt.Sprintf(" (+%d more not listed in this result)", options.ValuesOmitted)
		}
	} else {
		text = fmt.Sprintf("; its %s source returned %d values, not listed in this result", definition.Source, options.ValuesOmitted)
	}
	if options.CurrentValue == "not_in_values" {
		text += " (current value not in source values; kept)"
	}
	return text
}

// sourcedFallbackText names a sourced variable's fallback options when its source gave no list to choose from,
// because the console then offers those options.
func sourcedFallbackText(definition *dashboardTextVariable) string {
	if definition.SourceOptions.State == "ready" {
		return ""
	}
	named := make([]string, 0, dashboardTextVariableOptions)
	for index, option := range definition.FallbackOptions {
		if index == dashboardTextVariableOptions {
			break
		}
		named = append(named, strconv.Quote(shortDashboardText(option, 48)))
	}
	text := ""
	if len(named) > 0 {
		text = "; fallback options " + strings.Join(named, ", ")
	}
	if more := len(definition.FallbackOptions) - len(named) + definition.OptionsOmitted; more > 0 {
		if len(named) == 0 {
			text = "; fallback options"
		}
		text += fmt.Sprintf(" (+%d more; see structuredContent)", more)
	}
	return text
}

// declaredVariableText is one variable's entry in the declared-variables line: its quoted name, then its label,
// default and the first options it names, with the count of the rest.
func declaredVariableText(definition *dashboardTextVariable) string {
	entry := variableIdentityText(definition)
	if definition.Source != "" && definition.SourceOptions != nil {
		return entry + sourcedVariableStateText(definition) + sourcedFallbackText(definition) + detailOmittedText(definition)
	}
	return entry + declaredOptionsText(definition) + detailOmittedText(definition)
}

// variableIdentityText names a variable with its label and saved default.
func variableIdentityText(definition *dashboardTextVariable) string {
	entry := strconv.Quote(shortDashboardText(definition.Name, 48))
	if definition.Label != "" {
		entry += " (" + strconv.Quote(shortDashboardText(definition.Label, 48)) + ")"
	}
	if definition.DefaultValue != nil {
		entry += " default " + variableValueText(*definition.DefaultValue, 96)
	}
	return entry
}

// variableValueText renders a variable value for the synopsis: a quoted string, All for an empty list, or a
// bracketed list of quoted items. The whole text is bounded to limit, cut on the text's own characters.
func variableValueText(value variablevalue.Value, limit int) string {
	if !value.List {
		text, _ := value.Text()
		return strconv.Quote(shortDashboardText(text, limit))
	}
	if len(value.Items) == 0 {
		return "All"
	}
	items := make([]string, 0, len(value.Items))
	for _, item := range value.Items {
		items = append(items, strconv.Quote(shortDashboardText(item, 48)))
	}
	return "[" + shortDashboardText(strings.Join(items, ","), limit) + "]"
}

// declaredOptionsText names a variable's static options. A sourced variable whose resolution the result omits
// takes its values from its source; its static options are only a fallback, so they are labelled as such and the
// agent is told to pass an explicit value.
func declaredOptionsText(definition *dashboardTextVariable) string {
	var entry string
	options, label := definition.Options, " options "
	if definition.Source != "" {
		entry += " takes its values from a " + definition.Source + " source; pass an explicit value"
		options, label = definition.FallbackOptions, "; fallback options "
	}
	named := make([]string, 0, dashboardTextVariableOptions)
	for index, option := range options {
		if index == dashboardTextVariableOptions {
			break
		}
		named = append(named, strconv.Quote(shortDashboardText(option, 48)))
	}
	if len(named) > 0 {
		entry += label + strings.Join(named, ", ")
	}
	if more := len(options) - len(named) + definition.OptionsOmitted; more > 0 {
		if len(named) == 0 {
			entry += strings.TrimRight(label, " ")
		}
		entry += fmt.Sprintf(" (+%d more; see structuredContent)", more)
	}
	return entry
}

// detailOmittedText says the label and default were left out of the result's detail budget.
func detailOmittedText(definition *dashboardTextVariable) string {
	if definition.DetailOmitted {
		return " (label and default omitted; see structuredContent)"
	}
	return ""
}

// appendDashboardWarningsText names each warning the call returned, quoted and bounded. An override outside
// a variable's declared options is still applied, so the warning says what was accepted, not what failed.
func appendDashboardWarningsText(out *strings.Builder, warnings []string) {
	const shown = 5
	for index, warning := range warnings {
		if index == shown {
			fmt.Fprintf(out, "Warnings: %d more; see structuredContent.\n", len(warnings)-shown)
			return
		}
		fmt.Fprintf(out, "Warning: %s.\n", strconv.Quote(shortDashboardText(warning, 200)))
	}
}
