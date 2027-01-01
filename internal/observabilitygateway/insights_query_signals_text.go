package observabilitygateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

func dashboardSignalIdentity(signalID string, widgets []dashboardTextWidget, dashboardAnnotationSignalID string) (title, unit, view string, decimals *int, matched int) {
	title = signalID
	for index := range widgets {
		widget := &widgets[index]
		if widget.SignalID == signalID {
			matched++
			if matched == 1 {
				title, unit, view, decimals = widget.Title, widget.Unit, widget.Type, widget.Decimals
				if widget.Type == "plugin" && widget.PluginID != "" {
					view = widget.PluginID
				}
			}
		}
	}
	if title == signalID {
		title = dashboardAnnotationTitle(signalID, title, widgets, dashboardAnnotationSignalID)
	}
	return title, unit, view, decimals, matched
}

func dashboardAnnotationTitle(signalID, fallback string, widgets []dashboardTextWidget, dashboardAnnotationSignalID string) string {
	for index := range widgets {
		if widgets[index].AnnotationSignalID == signalID {
			return widgets[index].Title + " events"
		}
	}
	if dashboardAnnotationSignalID != "" && signalID == dashboardAnnotationSignalID {
		return "dashboard events"
	}
	return fallback
}

func dashboardSignalText(signal *dashboardTextSignal, widgets []dashboardTextWidget, annotationSignalIDs ...string) string {
	dashboardAnnotationSignalID := ""
	if len(annotationSignalIDs) > 0 {
		dashboardAnnotationSignalID = annotationSignalIDs[0]
	}
	title, unit, view, decimals, matched := dashboardSignalIdentity(signal.ID, widgets, dashboardAnnotationSignalID)
	var line strings.Builder
	fmt.Fprintf(&line, "%s %s: %s", signal.ID, strconv.Quote(shortDashboardText(title, 160)), signal.State)
	if view != "" {
		fmt.Fprintf(&line, "; first view=%s", strconv.Quote(shortDashboardText(view, 80)))
		if matched > 1 {
			fmt.Fprintf(&line, "; shared widgets=%d", matched)
		}
	}
	appendDashboardSignalMetadata(&line, signal)
	appendDashboardPrimaryText(&line, signal, unit, decimals)
	appendDashboardSignalSeries(&line, signal, unit, decimals)
	if signal.Traces != nil {
		fmt.Fprintf(&line, "; returned traces=%d (bounded sample)", signal.Traces.Returned)
		if signal.Traces.ExamplesTruncated || signal.Traces.MetadataTruncated {
			line.WriteString("; trace preview truncated")
		}
		appendDashboardTraceText(&line, signal.Traces)
	}
	// A row cap is a bounded page, not a partial source, so it names only the
	// row limit. Partial and warned responses keep the partial wording.
	sourcePartial := signal.ProviderTruncated && signal.ProviderTruncation != "row_limit"
	appendDashboardRecordText(&line, signal.Records, sourcePartial, signal.ProviderTruncation, decimals)
	appendDashboardTruncationText(&line, signal, sourcePartial)
	return line.String()
}

// appendDashboardProviderReasonText names the source's truncation reason. A
// truncated source that reports no reason says only that, so it does not claim
// a partial response it never reported.
func appendDashboardProviderReasonText(line *strings.Builder, signal *dashboardTextSignal, sourcePartial bool) {
	switch signal.ProviderTruncation {
	case "row_limit":
		line.WriteString("; source row limit")
	case "partial", "provider_warning":
		line.WriteString("; provider partial")
	default:
		if signal.Records == nil && sourcePartial {
			line.WriteString(dashboardUnreportedReasonText)
		}
	}
}

func appendDashboardTruncationText(line *strings.Builder, signal *dashboardTextSignal, sourcePartial bool) {
	appendDashboardProviderReasonText(line, signal, sourcePartial)
	recordsExplainTruncation := dashboardRecordsTruncated(signal.Records)
	tracesExplainTruncation := dashboardTracesTruncated(signal.Traces)
	if signal.Truncated && !signal.ProviderTruncated && !signal.SeriesTruncated && !recordsExplainTruncation && !tracesExplainTruncation {
		line.WriteString("; bounded signal truncated")
	}
}

func dashboardRecordsTruncated(records *dashboardTextRecords) bool {
	return records != nil && (records.RowsTruncated || records.MetadataTruncated || records.ColumnsOmitted > 0)
}

func dashboardTracesTruncated(traces *dashboardTextTraces) bool {
	return traces != nil && (traces.ExamplesTruncated || traces.MetadataTruncated)
}

func appendDashboardPrimaryText(line *strings.Builder, signal *dashboardTextSignal, unit string, decimals *int) {
	if signal.PrimarySeries == nil {
		return
	}
	for index := range signal.Series {
		series := &signal.Series[index]
		if series.Index != *signal.PrimarySeries || series.Last == nil {
			continue
		}
		number, displayUnit := dashboardReading(series.Last.Value, unit, decimals)
		fmt.Fprintf(line, "; latest valid=%s %s at %s ms", number, strconv.Quote(shortDashboardText(displayUnit, 48)), strconv.FormatFloat(series.Last.Timestamp, 'f', -1, 64))
		if series.Mean != nil {
			mean, meanUnit := dashboardReading(*series.Mean, unit, decimals)
			fmt.Fprintf(line, "; sample mean=%s %s", mean, strconv.Quote(shortDashboardText(meanUnit, 48)))
		}
		if series.TailMissing {
			line.WriteString("; latest observation missing")
		}
		break
	}
}

func appendDashboardSignalMetadata(line *strings.Builder, signal *dashboardTextSignal) {
	if signal.Kind != "" {
		fmt.Fprintf(line, "; kind=%s", strconv.Quote(shortDashboardText(signal.Kind, 24)))
	}
	if signal.ProviderID != "" {
		fmt.Fprintf(line, "; provider=%s", strconv.Quote(shortDashboardText(signal.ProviderID, 128)))
	}
	if signal.StepSeconds != nil {
		fmt.Fprintf(line, "; step=%ss", strconv.FormatFloat(*signal.StepSeconds, 'g', -1, 64))
	}
	if signal.SeriesReturned != nil && signal.SeriesOmitted != nil {
		fmt.Fprintf(line, "; returned series=%d (bounded response), omitted summaries=%d", *signal.SeriesReturned, *signal.SeriesOmitted)
	}
	if signal.Error != nil {
		fmt.Fprintf(line, "; error %s: %s", strconv.Quote(shortDashboardText(signal.Error.Code, 80)), strconv.Quote(shortDashboardText(signal.Error.Message, 240)))
	}
}

func appendDashboardSignalSeries(line *strings.Builder, signal *dashboardTextSignal, unit string, decimals *int) {
	if len(signal.Series) != 0 {
		fmt.Fprintf(line, "; series=%d", len(signal.Series))
		duplicates := 0
		for _, series := range signal.Series {
			duplicates += series.DuplicateObservations
		}
		if duplicates > 0 {
			fmt.Fprintf(line, "; duplicate timestamp observations=%d in summarized series (additional samples; some charts require aggregation)", duplicates)
		}
	}
	// A multi-series chart is often the actual operational signal (e.g. one
	// rate per service). The primary value alone is not a representation of the
	// other series. Keep text-only clients useful while bounding this synopsis;
	// complete identities and samples remain in structuredContent.
	if len(signal.Series) > 1 {
		appendDashboardSeriesText(line, signal.Series, unit, decimals)
	}
	if signal.SeriesTruncated {
		line.WriteString("; series preview truncated")
	}
}

// Describe only returned trace samples, never total traffic. Keep this text
// independently bounded so a verbose backend cannot hide later signals.
func appendDashboardTraceText(line *strings.Builder, traces *dashboardTextTraces) {
	appendDashboardTraceCounts(line, traces.StatusCounts)
	var details strings.Builder
	shown := 0
	for _, example := range traces.Examples {
		var item strings.Builder
		fmt.Fprintf(&item, " [trace=%s", strconv.Quote(shortDashboardText(example.TraceID, 64)))
		if example.Service != "" {
			fmt.Fprintf(&item, " service=%s", strconv.Quote(shortDashboardText(example.Service, 64)))
		}
		if example.Operation != "" {
			fmt.Fprintf(&item, " operation=%s", strconv.Quote(shortDashboardText(example.Operation, 80)))
		}
		fmt.Fprintf(&item, " status=%s", strconv.Quote(shortDashboardText(example.Status, 32)))
		if example.DurationMs != nil {
			fmt.Fprintf(&item, " duration=%s ms", dashboardNumberText(*example.DurationMs))
		}
		if example.StartTime != nil {
			fmt.Fprintf(&item, " start=%s ms", dashboardNumberText(*example.StartTime))
		}
		if example.InvalidFields {
			item.WriteString("; invalid fields")
		}
		item.WriteByte(']')
		if details.Len()+item.Len() > 1000 {
			break
		}
		details.WriteString(item.String())
		shown++
	}
	if len(traces.Examples) > 0 {
		line.WriteString("; trace examples:")
		line.WriteString(details.String())
		if shown < len(traces.Examples) {
			fmt.Fprintf(line, " (%d trace examples omitted; see structuredContent)", len(traces.Examples)-shown)
		}
	}
}

func appendDashboardTraceCounts(line *strings.Builder, counts map[string]int) {
	if len(counts) > 0 {
		keys := make([]string, 0, len(counts))
		for key := range counts {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		line.WriteString("; sample status counts:")
		for _, key := range keys[:min(len(keys), 4)] {
			fmt.Fprintf(line, " %s=%d", strconv.Quote(shortDashboardText(key, 32)), counts[key])
		}
		if len(keys) > 4 {
			fmt.Fprintf(line, " (%d statuses omitted; see structuredContent)", len(keys)-4)
		}
	}
}

const dashboardSeriesTextBytes = 1000

func appendDashboardSeriesText(line *strings.Builder, entries []dashboardTextSeries, unit string, decimals *int) {
	var synopsis strings.Builder
	shown := 0
	for index := range entries {
		item := dashboardSeriesItemText(&entries[index], unit, decimals)
		if synopsis.Len()+len(item) > dashboardSeriesTextBytes {
			break
		}
		synopsis.WriteString(item)
		shown++
	}
	line.WriteString("; series details:")
	line.WriteString(synopsis.String())
	if shown < len(entries) {
		fmt.Fprintf(line, " (%d series details omitted; see structuredContent)", len(entries)-shown)
	}
}

func dashboardSeriesItemText(entry *dashboardTextSeries, unit string, decimals *int) string {
	var item strings.Builder
	fmt.Fprintf(&item, " [#%d", entry.Index)
	if entry.Name != "" && entry.Name != canonicalDashboardSeriesName(entry.Labels) {
		fmt.Fprintf(&item, " name=%s", strconv.Quote(shortDashboardText(entry.Name, 64)))
	}
	keys := make([]string, 0, len(entry.Labels))
	for key := range entry.Labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys[:min(len(keys), 3)] {
		fmt.Fprintf(&item, " %s=%s", strconv.Quote(shortDashboardText(key, 40)), strconv.Quote(shortDashboardText(entry.Labels[key], 48)))
	}
	if len(keys) > 3 {
		fmt.Fprintf(&item, " +%d labels", len(keys)-3)
	}
	if entry.Last == nil {
		item.WriteString("; no valid observation")
	} else {
		number, displayUnit := dashboardReading(entry.Last.Value, unit, decimals)
		fmt.Fprintf(&item, "; last valid=%s %s at %s ms", number, strconv.Quote(shortDashboardText(displayUnit, 48)), strconv.FormatFloat(entry.Last.Timestamp, 'f', -1, 64))
	}
	if entry.Mean != nil {
		mean, meanUnit := dashboardReading(*entry.Mean, unit, decimals)
		fmt.Fprintf(&item, "; sample mean=%s %s", mean, strconv.Quote(shortDashboardText(meanUnit, 48)))
	}
	if entry.TailMissing {
		item.WriteString("; latest observation missing")
	}
	item.WriteByte(']')
	return item.String()
}

// Prometheus-generated names repeat their labels. Omit only an exact match;
// an authored alias or partially bounded identity remains visible.
func canonicalDashboardSeriesName(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for key := range labels {
		if key != "__name__" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var name strings.Builder
	name.WriteString(labels["__name__"])
	if len(keys) > 0 {
		name.WriteByte('{')
		for index, key := range keys {
			if index > 0 {
				name.WriteString(", ")
			}
			name.WriteString(key)
			name.WriteByte('=')
			name.WriteString(strconv.Quote(labels[key]))
		}
		name.WriteByte('}')
	}
	return name.String()
}

// dashboardUnreportedReasonText is the text for a truncated source that reports
// no reason. The reason is unknown, so the text does not name a partial source.
const dashboardUnreportedReasonText = "; source truncated (reason not reported)"

func appendDashboardRecordText(line *strings.Builder, records *dashboardTextRecords, providerTruncated bool, providerReason string, decimals *int) {
	if records == nil {
		return
	}
	fmt.Fprintf(line, "; returned records=%d (bounded page)", records.Returned)
	if records.RowsTruncated || records.MetadataTruncated || records.ColumnsOmitted > 0 {
		line.WriteString("; record preview truncated")
	}
	if records.ColumnsOmitted > 0 {
		fmt.Fprintf(line, "; omitted columns=%d", records.ColumnsOmitted)
	}
	if providerTruncated {
		if providerReason == "partial" || providerReason == "provider_warning" {
			line.WriteString("; partial source response")
		} else {
			line.WriteString(dashboardUnreportedReasonText)
		}
	}
	appendDashboardRecordPreview(line, records, decimals)
}

func appendDashboardRecordPreview(line *strings.Builder, records *dashboardTextRecords, decimals *int) {
	if len(records.Rows) == 0 {
		return
	}
	row := records.Rows[0]
	count := min(3, len(row), len(records.Columns))
	if count == 0 {
		return
	}
	fmt.Fprintf(line, "; first record (%d/%d columns): ", count, len(records.Columns)+records.ColumnsOmitted)
	for index := range count {
		if index > 0 {
			line.WriteString(", ")
		}
		column := records.Columns[index]
		unit := column.Unit
		if unit == "percent" {
			unit = "%"
		}
		fmt.Fprintf(line, "%s=%s", strconv.Quote(shortDashboardText(column.Key, 48)), dashboardRecordScalarText(row[index], unit, decimals))
	}
}

// dashboardRecordScalarText prints one record cell. A number with a unit takes the column's unit family and the widget's
// decimal places, as a table cell does, so no cell prints an unscaled 15-digit value. A unit-less number keeps its
// stored digits: it may be an identifier or a year, and float noise is never printed.
func dashboardRecordScalarText(raw json.RawMessage, unit string, decimals *int) string {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return "[unavailable]"
	}
	switch value := value.(type) {
	case nil:
		return "null"
	case string:
		return strconv.Quote(shortDashboardText(value, 80))
	case bool:
		return strconv.FormatBool(value)
	case json.Number:
		text := value.String()
		if unit == "" && !strings.ContainsAny(text, ".eE") {
			return shortDashboardText(text, 80)
		}
		if reading, err := strconv.ParseFloat(text, 64); err == nil {
			return shortDashboardText(dashboardReadingWithUnit(reading, unit, decimals), 80)
		}
		return shortDashboardText(text, 80)
	default:
		return "[unavailable]"
	}
}

func shortDashboardText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit] + "…"
}

// rankingCellText reads a ranked row's first cell for the synopsis. A number follows the widget's decimals, so
// no float noise is printed; a string is printed as stored. Other cells are not named.
func rankingCellText(cell any, decimals *int) (string, bool) {
	switch typed := cell.(type) {
	case string:
		return typed, true
	case float64:
		return dashboardReadingWithUnit(typed, "", decimals), true
	}
	return "", false
}
