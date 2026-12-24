package insights

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"sort"
	"unicode/utf8"

	"github.com/benebsworth/paprika/internal/dataframe"
)

// DashboardSummaryOptions controls output volume, never provider query semantics.
type DashboardSummaryOptions struct {
	MaxSeries     int
	MaxTraces     int
	HistoryPoints int
	// SkipComparisons plans no earlier-window queries, so a dry run costs no more than its main queries.
	SkipComparisons bool
}

type DashboardQueryError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// LimitScope names the gateway limit that refused a rate_limited query: edge,
	// budget, provider or queue. It is absent when the refusal named none.
	LimitScope string `json:"limitScope,omitempty"`
	// transient marks a failure a retry can clear, under a code that does not
	// say so. It is not part of the wire form.
	transient bool
}

// DashboardSignal describes observations, not an inferred service health verdict.
// PrimarySeries is the original provider index used by a Single value widget.
type DashboardSignal struct {
	ID         string `json:"id"`
	Kind       string `json:"kind,omitempty"`
	ProviderID string `json:"providerId,omitempty"`
	State      string `json:"state"`
	// LatencyMs is the signal's time in whole milliseconds, from asking for Insights
	// admission to the gateway's answer. It includes the admission wait and gateway
	// queueing. It is absent when the query was not admitted.
	LatencyMs *int64 `json:"latencyMs,omitempty"`
	// Cached is set when the result cache answered the signal without a provider request. Such a signal is
	// not counted as executed; its latency is still the receipt's total.
	Cached bool `json:"cached,omitempty"`
	// StepSeconds is the step a metrics query ran at, after its provider minimum, when that differs from the
	// range's step. Absent otherwise, including for records and traces.
	StepSeconds       *float64                 `json:"stepSeconds,omitempty"`
	Error             *DashboardQueryError     `json:"error,omitempty"`
	Series            []DashboardSeriesSummary `json:"series,omitempty"`
	Traces            *DashboardTraceSummary   `json:"traces,omitempty"`
	Records           *DashboardRecordSummary  `json:"records,omitempty"`
	PrimarySeries     *int                     `json:"primarySeries,omitempty"`
	Truncated         bool                     `json:"truncated,omitempty"`
	ProviderTruncated bool                     `json:"providerTruncated,omitempty"`
	// ProviderTruncation is the source's reason (row_limit, partial or
	// provider_warning) when ProviderTruncated is set.
	ProviderTruncation string `json:"providerTruncation,omitempty"`
	SeriesTruncated    bool   `json:"seriesTruncated,omitempty"`
	// These counts describe the bounded provider response, never the source's
	// total cardinality. Pointers preserve zero for a successful empty query.
	SeriesReturned *int `json:"seriesReturned,omitempty"`
	SeriesOmitted  *int `json:"seriesOmitted,omitempty"`
}

// Records are bounded column/row tuples, shared with the UI. Returned describes
// only the fetched page; it is never presented as the source's total row count.
type DashboardRecordSummary struct {
	Returned          int                `json:"returned"`
	Columns           []dataframe.Column `json:"columns"`
	Rows              [][]any            `json:"rows"`
	RowsTruncated     bool               `json:"rowsTruncated,omitempty"`
	ColumnsOmitted    int                `json:"columnsOmitted,omitempty"`
	MetadataTruncated bool               `json:"metadataTruncated,omitempty"`
}

func summarizeDashboardRecords(frame *dataframe.Frame) DashboardRecordSummary {
	columns := min(len(frame.Columns), 12)
	summary := DashboardRecordSummary{Returned: len(frame.Rows), Columns: append([]dataframe.Column{}, frame.Columns[:columns]...), Rows: make([][]any, 0, min(len(frame.Rows), 3)), RowsTruncated: len(frame.Rows) > 3, ColumnsOmitted: len(frame.Columns) - columns}
	for _, row := range frame.Rows[:min(len(frame.Rows), 3)] {
		cells := append([]any{}, row[:columns]...)
		for i, cell := range cells {
			if text, ok := cell.(string); ok {
				value, truncated := dashboardText(text, 160)
				cells[i] = value
				summary.MetadataTruncated = summary.MetadataTruncated || truncated
			}
		}
		summary.Rows = append(summary.Rows, cells)
	}
	return summary
}

// All timestamps are Unix milliseconds, matching the UI's normalized results.
// First and Last contain finite values only; FirstAt/LastAt also include gaps.
type DashboardSeriesSummary struct {
	Index             int               `json:"index"`
	Name              string            `json:"name,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Samples           int               `json:"samples"`
	Valid             int               `json:"valid"`
	Missing           int               `json:"missing"`
	InvalidTimestamps int               `json:"invalidTimestamps,omitempty"`
	// DuplicateObservations counts additional samples sharing a valid timestamp,
	// including missing-valued samples. It does not change the raw-sample mean.
	DuplicateObservations int                     `json:"duplicateObservations,omitempty"`
	First                 *Point                  `json:"first,omitempty"`
	Last                  *Point                  `json:"last,omitempty"`
	Min                   *float64                `json:"min,omitempty"`
	Max                   *float64                `json:"max,omitempty"`
	Mean                  *float64                `json:"mean,omitempty"`
	FirstAt               *float64                `json:"firstAt,omitempty"`
	LastAt                *float64                `json:"lastAt,omitempty"`
	TailMissing           bool                    `json:"tailMissing,omitempty"`
	MetadataTruncated     bool                    `json:"metadataTruncated,omitempty"`
	LabelsOmitted         int                     `json:"labelsOmitted,omitempty"`
	History               []DashboardHistoryPoint `json:"history,omitempty"`
	HistoryTruncated      bool                    `json:"historyTruncated,omitempty"`
}

// DashboardHistoryPoint is [Unix milliseconds, value|null]. The compact tuple
// avoids repeating two field names for every opt-in history observation.
type DashboardHistoryPoint Point

func (p DashboardHistoryPoint) MarshalJSON() ([]byte, error) {
	encoded, err := json.Marshal([2]any{p.Timestamp, p.Value})
	if err != nil {
		return nil, fmt.Errorf("encode dashboard history point: %w", err)
	}
	return encoded, nil
}

// Returned is the number of rows in this provider response, not total traffic
// or an exhaustive trace count. StatusCounts refer to that same bounded sample.
type DashboardTraceSummary struct {
	Returned          int                     `json:"returned"`
	StatusCounts      map[string]int          `json:"statusCounts"`
	Examples          []DashboardTraceExample `json:"examples,omitempty"`
	ExamplesTruncated bool                    `json:"examplesTruncated,omitempty"`
	MetadataTruncated bool                    `json:"metadataTruncated,omitempty"`
}

type DashboardTraceExample struct {
	TraceID       string   `json:"traceId"`
	Service       string   `json:"service,omitempty"`
	Operation     string   `json:"operation,omitempty"`
	DurationMs    *float64 `json:"durationMs,omitempty"`
	StartTime     *float64 `json:"startTime,omitempty"`
	Status        string   `json:"status"`
	InvalidFields bool     `json:"invalidFields,omitempty"`
}

func summarizeDashboardResult(result *QueryResult, options DashboardSummaryOptions) DashboardSignal {
	options = boundedDashboardSummaryOptions(options)
	signal := DashboardSignal{State: "empty", ProviderTruncated: result.Truncated, Truncated: result.Truncated}
	if result.Truncation != nil {
		signal.ProviderTruncation = result.Truncation.Reason
	}
	primary := primaryDashboardSeries(result.Series)
	if primary >= 0 {
		signal.PrimarySeries, signal.State = &primary, "ok"
	}
	indexes := dashboardSeriesIndexes(len(result.Series), primary, options.MaxSeries)
	if result.Series != nil {
		returned, omitted := len(result.Series), len(result.Series)-len(indexes)
		signal.SeriesReturned, signal.SeriesOmitted = &returned, &omitted
	}
	signal.SeriesTruncated = len(indexes) < len(result.Series)
	signal.Truncated = signal.Truncated || signal.SeriesTruncated
	for _, index := range indexes {
		summary := summarizeDashboardSeries(result.Series[index], index, options.HistoryPoints)
		signal.Truncated = signal.Truncated || summary.MetadataTruncated || summary.HistoryTruncated
		signal.Series = append(signal.Series, summary)
	}
	appendDashboardTraces(&signal, result.Traces, options.MaxTraces)
	appendDashboardRecords(&signal, result.Records)
	// An incomplete source page with no usable observations cannot establish
	// that the complete source is empty. A populated source-limited response
	// remains ok, with providerTruncated disclosing its separate limitation.
	if signal.State == "empty" && signal.ProviderTruncated {
		signal.State = "partial"
	}

	return signal
}

func appendDashboardTraces(signal *DashboardSignal, entries []Trace, limit int) {
	if entries == nil {
		return
	}
	traces := summarizeDashboardTraces(entries, limit)
	signal.Traces = &traces
	signal.Truncated = signal.Truncated || traces.ExamplesTruncated || traces.MetadataTruncated
	if traces.Returned > 0 {
		signal.State = "ok"
	}
}

func appendDashboardRecords(signal *DashboardSignal, frame *dataframe.Frame) {
	if frame == nil {
		return
	}
	records := summarizeDashboardRecords(frame)
	signal.Records = &records
	signal.ProviderTruncated = signal.ProviderTruncated || frame.Truncated
	signal.Truncated = signal.Truncated || frame.Truncated || records.RowsTruncated || records.ColumnsOmitted > 0 || records.MetadataTruncated
	if records.Returned > 0 {
		signal.State = "ok"
	}
}

func boundedDashboardSummaryOptions(options DashboardSummaryOptions) DashboardSummaryOptions {
	if options.MaxSeries <= 0 {
		options.MaxSeries = 3
	}
	if options.MaxTraces <= 0 {
		options.MaxTraces = 3
	}
	options.MaxSeries = min(options.MaxSeries, 8)
	options.MaxTraces = min(options.MaxTraces, 10)
	if options.HistoryPoints < 2 {
		options.HistoryPoints = 0
	}
	options.HistoryPoints = min(options.HistoryPoints, 32)
	return options
}

func primaryDashboardSeries(series []Series) int {
	for index, entry := range series {
		for _, point := range entry.Points {
			if dashboardTimestamp(point.Timestamp) && dashboardFiniteValue(point.Value) {
				return index
			}
		}
	}
	return -1
}

func dashboardSeriesIndexes(count, primary, limit int) []int {
	indexes := make([]int, min(count, limit))
	for index := range indexes {
		indexes[index] = index
	}
	// Missing early series must not hide the value the UI actually selects.
	if primary >= len(indexes) && len(indexes) > 0 {
		indexes[len(indexes)-1] = primary
	}
	return indexes
}

func summarizeDashboardSeries(series Series, index, historyPoints int) DashboardSeriesSummary {
	summary := DashboardSeriesSummary{Index: index}
	summary.Name, summary.MetadataTruncated = dashboardText(series.Name, 160)
	summary.Labels, summary.LabelsOmitted, summary.MetadataTruncated = dashboardLabels(series.Labels, summary.MetadataTruncated)
	var acc dashboardExactSum
	var duplicates dashboardDuplicateTracker
	for index, point := range series.Points {
		if duplicates.observe(series.Points, index) {
			summary.DuplicateObservations++
		}
		if dashboardTimestamp(point.Timestamp) && dashboardFiniteValue(point.Value) {
			acc.add(*point.Value)
		}
		addDashboardObservation(&summary, point)
	}
	if summary.Valid > 0 {
		summary.Mean = dashboardNumber(acc.mean(summary.Valid))
	}
	if historyPoints > 0 {
		points := dashboardNormalizedPoints(series.Points)
		summary.History = dashboardHistory(points, historyPoints)
		summary.HistoryTruncated = len(summary.History) < len(points)
	}
	return summary
}

// dashboardDuplicateTracker delays allocation for the usual strictly ordered series.
type dashboardDuplicateTracker struct {
	seen         map[float64]struct{}
	previous     float64
	havePrevious bool
}

func (d *dashboardDuplicateTracker) observe(points []Point, index int) bool {
	timestamp := points[index].Timestamp
	if !dashboardTimestamp(timestamp) {
		return false
	}
	if d.seen == nil && d.havePrevious && timestamp <= d.previous {
		d.seen = make(map[float64]struct{}, len(points))
		for _, prior := range points[:index] {
			if dashboardTimestamp(prior.Timestamp) {
				d.seen[prior.Timestamp] = struct{}{}
			}
		}
	}
	duplicate := false
	if d.seen != nil {
		_, duplicate = d.seen[timestamp]
		d.seen[timestamp] = struct{}{}
	}
	d.previous, d.havePrevious = timestamp, true
	return duplicate
}

const (
	exactFloatFastMax = 1e140
	exactFloatFastMin = 1e-140
)

// dashboardExactSum computes an exact IEEE-754 rounded mean using a stack-only
// Shewchuk floating-point expansion for normal telemetry values, spilling to
// exact big.Int multiples of the smallest subnormal only for extreme exponents
// or deep cancellations.
type dashboardExactSum struct {
	partials [16]float64
	n        int
	useBig   bool
	sum      big.Int
	term     big.Int
}

func (a *dashboardExactSum) add(x float64) {
	if x == 0 {
		return
	}
	if a.useBig {
		addDashboardExactValue(&a.sum, &a.term, x)
		return
	}
	absX := math.Abs(x)
	if absX > exactFloatFastMax || absX < exactFloatFastMin {
		a.spill(x)
		return
	}
	a.addExpansion(x)
}

func (a *dashboardExactSum) addExpansion(x float64) {
	write := 0
	for i := range a.n {
		y := a.partials[i]
		if math.Abs(x) < math.Abs(y) {
			x, y = y, x
		}
		hi := x + y
		lo := y - (hi - x)
		if !finite(hi) {
			a.spill(x)
			return
		}
		if lo != 0 {
			a.partials[write] = lo
			write++
		}
		x = hi
	}
	if x == 0 {
		a.n = write
		return
	}
	if write >= len(a.partials) {
		a.n = write
		a.spill(x)
		return
	}
	a.partials[write] = x
	a.n = write + 1
}

func (a *dashboardExactSum) spill(x float64) {
	a.useBig = true
	for i := range a.n {
		addDashboardExactValue(&a.sum, &a.term, a.partials[i])
	}
	a.n = 0
	addDashboardExactValue(&a.sum, &a.term, x)
}

func (a *dashboardExactSum) mean(valid int) float64 {
	if !a.useBig {
		if m, ok := a.fastMean(valid); ok {
			return m
		}
		a.spill(0)
	}
	return bigIntExactMean(&a.sum, valid)
}

func (a *dashboardExactSum) fastMean(valid int) (float64, bool) {
	if a.n == 0 {
		return 0, true
	}
	c := float64(valid)
	if a.n == 1 {
		return normalizeDashboardZero(a.partials[0] / c), true
	}
	hi := a.partials[a.n-1]
	rem := 0.0
	for i := a.n - 2; i >= 0; i-- {
		rem += a.partials[i]
	}
	q := hi / c
	if !finite(q) || q == 0 {
		return 0, false
	}
	ulp := math.Abs(math.Nextafter(q, math.Inf(1)) - q)
	margin := ulp * c
	if math.Abs(rem) >= 0.005*margin {
		return 0, false
	}
	if math.Abs(math.FMA(-q, c, hi)+rem) < 0.49*margin {
		return normalizeDashboardZero(q), true
	}
	return 0, false
}

func bigIntExactMean(sum *big.Int, valid int) float64 {
	// 2304 bits cover the full float64 exponent span, any possible Go
	// slice length and the final division before rounding back to float64.
	var exact, count big.Float
	exact.SetPrec(2304).SetInt(sum)
	exact.SetMantExp(&exact, -1074)
	count.SetInt64(int64(valid))
	mean, _ := exact.Quo(&exact, &count).Float64()
	return mean
}

func addDashboardExactValue(sum, term *big.Int, value float64) {
	bits := math.Float64bits(value)
	exponent := (bits >> 52) & 0x7ff
	mantissa := bits & ((uint64(1) << 52) - 1)
	if exponent > 0 {
		mantissa |= uint64(1) << 52
	}
	term.SetUint64(mantissa)
	if exponent > 0 {
		term.Lsh(term, uint(exponent-1))
	}
	if bits>>63 != 0 {
		term.Neg(term)
	}
	sum.Add(sum, term)
}

func addDashboardObservation(summary *DashboardSeriesSummary, point Point) {
	if !dashboardTimestamp(point.Timestamp) {
		summary.InvalidTimestamps++
		return
	}
	summary.Samples++
	if summary.FirstAt == nil {
		summary.FirstAt = dashboardNumber(point.Timestamp)
	} else if point.Timestamp < *summary.FirstAt {
		*summary.FirstAt = point.Timestamp
	}
	valid := dashboardFiniteValue(point.Value)
	if summary.LastAt == nil {
		summary.LastAt, summary.TailMissing = dashboardNumber(point.Timestamp), !valid
	} else if point.Timestamp >= *summary.LastAt {
		*summary.LastAt, summary.TailMissing = point.Timestamp, !valid
	}
	if !valid {
		summary.Missing++
		return
	}
	addDashboardFiniteObservation(summary, point)
}

func addDashboardFiniteObservation(summary *DashboardSeriesSummary, point Point) {
	summary.Valid++
	val := *point.Value
	if summary.First == nil {
		summary.First = dashboardPoint(point)
	} else if point.Timestamp < summary.First.Timestamp {
		summary.First.Timestamp = point.Timestamp
		*summary.First.Value = val
	}
	// This >= tie rule matches latestPoint in chart-data.ts.
	if summary.Last == nil {
		summary.Last = dashboardPoint(point)
	} else if point.Timestamp >= summary.Last.Timestamp {
		summary.Last.Timestamp = point.Timestamp
		*summary.Last.Value = val
	}
	if summary.Min == nil {
		summary.Min = dashboardNumber(val)
	} else if val < *summary.Min {
		*summary.Min = val
	}
	if summary.Max == nil {
		summary.Max = dashboardNumber(val)
	} else if val > *summary.Max {
		*summary.Max = val
	}
}

func dashboardPoint(point Point) *Point {
	return &Point{Timestamp: point.Timestamp, Value: dashboardNumber(*point.Value)}
}

func dashboardNumber(value float64) *float64 { return &value }

func dashboardFiniteValue(value *float64) bool { return value != nil && finite(*value) }

func dashboardTimestamp(value float64) bool { return finite(value) && math.Abs(value) <= 8.64e15 }

func dashboardText(value string, limit int) (string, bool) {
	if len(value) <= limit {
		return value, false
	}
	end := limit - len("…")
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end] + "…", true
}

func dashboardLabels(labels map[string]string, truncated bool) (bounded map[string]string, omittedCount int, wasTruncated bool) {
	if len(labels) <= 8 {
		return dashboardLabelsUnordered(labels, truncated)
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make(map[string]string, 8)
	omitted := 0
	for _, key := range keys {
		// Do not shorten keys: two original names could collapse to one identity.
		if len(result) >= 8 || len(key) > 128 {
			omitted++
			continue
		}
		value, cut := dashboardText(labels[key], 128)
		result[key], truncated = value, truncated || cut
	}
	return result, omitted, truncated || omitted > 0
}

func dashboardLabelsUnordered(labels map[string]string, truncated bool) (bounded map[string]string, omittedCount int, wasTruncated bool) {
	result := make(map[string]string, len(labels))
	omitted := 0
	for key, rawVal := range labels {
		if len(key) > 128 {
			omitted++
			continue
		}
		value, cut := dashboardText(rawVal, 128)
		result[key], truncated = value, truncated || cut
	}
	return result, omitted, truncated || omitted > 0
}

func summarizeDashboardTraces(traces []Trace, limit int) DashboardTraceSummary {
	summary := DashboardTraceSummary{Returned: len(traces), StatusCounts: map[string]int{}, ExamplesTruncated: len(traces) > limit}
	for index := range traces {
		summary.StatusCounts[dashboardTraceStatus(traces[index].Status)]++
		if index >= limit {
			continue
		}
		example, truncated := summarizeDashboardTrace(&traces[index])
		summary.Examples = append(summary.Examples, example)
		summary.MetadataTruncated = summary.MetadataTruncated || truncated
	}
	return summary
}

func dashboardTraceStatus(status string) string {
	switch status {
	case "", "unknown":
		return "unknown"
	case "ok", "error":
		return status
	default:
		return "other"
	}
}

func summarizeDashboardTrace(trace *Trace) (DashboardTraceExample, bool) {
	var cutID, cutService, cutOperation, cutStatus bool
	example := DashboardTraceExample{}
	example.TraceID, cutID = dashboardText(trace.TraceID, 64)
	example.Service, cutService = dashboardText(trace.Service, 128)
	example.Operation, cutOperation = dashboardText(trace.Operation, 160)
	example.Status, cutStatus = dashboardText(trace.Status, 32)
	if example.Status == "" {
		example.Status = "unknown"
	}
	if finite(trace.DurationMs) && trace.DurationMs >= 0 {
		example.DurationMs = dashboardNumber(trace.DurationMs)
	} else {
		example.InvalidFields = true
	}
	if dashboardTimestamp(trace.StartTime) {
		example.StartTime = dashboardNumber(trace.StartTime)
	} else {
		example.InvalidFields = true
	}
	return example, cutID || cutService || cutOperation || cutStatus
}

func dashboardNormalizedPoints(input []Point) []Point {
	if isAlreadyNormalizedDashboardPoints(input) {
		return input
	}
	points := make([]Point, 0, len(input))
	vals := make([]float64, len(input))
	vi := 0
	sorted := true
	prevTs := math.Inf(-1)
	for _, point := range input {
		if !dashboardTimestamp(point.Timestamp) {
			continue
		}
		if point.Timestamp < prevTs {
			sorted = false
		}
		prevTs = point.Timestamp
		normalized := Point{Timestamp: point.Timestamp}
		if dashboardFiniteValue(point.Value) {
			vals[vi] = normalizeDashboardZero(*point.Value)
			normalized.Value = &vals[vi]
			vi++
		}
		points = append(points, normalized)
	}
	if !sorted {
		sort.SliceStable(points, func(i, j int) bool { return points[i].Timestamp < points[j].Timestamp })
	}
	return points
}

func isAlreadyNormalizedDashboardPoints(input []Point) bool {
	prevTs := math.Inf(-1)
	for i := range input {
		ts := input[i].Timestamp
		if !dashboardTimestamp(ts) || ts < prevTs {
			return false
		}
		prevTs = ts
		val := input[i].Value
		if val == nil {
			continue
		}
		v := *val
		if !finite(v) || (v == 0 && math.Signbit(v)) {
			return false
		}
	}
	return true
}

func normalizeDashboardZero(value float64) float64 {
	if value == 0 {
		return 0
	}
	return value
}

// The same min/max buckets and gap separators as the UI retain incidents instead
// of stride-sampling them away. Small budgets necessarily omit observations;
// HistoryTruncated identifies that loss and the exact extrema remain in Min/Max.
func dashboardHistory(points []Point, maximum int) []DashboardHistoryPoint {
	if len(points) == 0 {
		return nil
	}
	latest := len(points) - 1
	for latest >= 0 && points[latest].Value == nil {
		latest--
	}
	var bounded []Point
	if latest >= 0 && latest < len(points)-1 {
		if maximum == 2 {
			bounded = []Point{points[latest], points[len(points)-1]}
		} else {
			bounded = dashboardDownsample(points[:latest+1], maximum-1)
			bounded = append(bounded, points[len(points)-1])
		}
	} else {
		bounded = dashboardDownsample(points, maximum)
	}
	result := make([]DashboardHistoryPoint, len(bounded))
	vals := make([]float64, len(bounded))
	vi := 0
	for index := range bounded {
		pt := DashboardHistoryPoint{Timestamp: bounded[index].Timestamp}
		if bounded[index].Value != nil {
			vals[vi] = *bounded[index].Value
			pt.Value = &vals[vi]
			vi++
		}
		result[index] = pt
	}
	return result
}

func dashboardDownsample(points []Point, maximum int) []Point {
	if len(points) <= maximum {
		return points
	}
	budget := maximum
	for _, point := range points {
		if point.Value == nil {
			budget = max(2, (maximum+1)/2)
			break
		}
	}
	selected := dashboardHistoryIndexes(points, budget)
	return dashboardHistoryGaps(points, selected, maximum)
}

func dashboardHistoryIndexes(points []Point, budget int) []int {
	indexes := make([]int, 0, max(budget, 4))
	indexes = append(indexes, 0, len(points)-1)
	if budget == 3 {
		indexes = append(indexes, dashboardAbsoluteExtreme(points))
	} else {
		buckets := (budget - 2) / 2
		for bucket := range buckets {
			start := 1 + bucket*(len(points)-2)/buckets
			end := 1 + (bucket+1)*(len(points)-2)/buckets
			low, high := dashboardBucketExtrema(points, start, end)
			if low >= 0 {
				indexes = append(indexes, low)
				if high != low {
					indexes = append(indexes, high)
				}
			}
		}
	}
	sort.Ints(indexes)
	return dedupeSortedInts(indexes)
}

func dedupeSortedInts(in []int) []int {
	if len(in) <= 1 {
		return in
	}
	write := 1
	for i := 1; i < len(in); i++ {
		if in[i] != in[write-1] {
			in[write] = in[i]
			write++
		}
	}
	return in[:write]
}

func dashboardAbsoluteExtreme(points []Point) int {
	chosen := 1
	for index := 2; index < len(points)-1; index++ {
		if points[index].Value == nil {
			continue
		}
		if points[chosen].Value == nil || math.Abs(*points[index].Value) > math.Abs(*points[chosen].Value) {
			chosen = index
		}
	}
	return chosen
}

func dashboardBucketExtrema(points []Point, start, end int) (low, high int) {
	low, high = -1, -1
	for index := start; index < end; index++ {
		value := points[index].Value
		if value == nil {
			continue
		}
		if low < 0 || *value < *points[low].Value {
			low = index
		}
		if high < 0 || *value > *points[high].Value {
			high = index
		}
	}
	return low, high
}

func dashboardHistoryGaps(points []Point, indexes []int, maximum int) []Point {
	result := make([]Point, 0, maximum)
	result = append(result, points[indexes[0]])
	for position := 1; position < len(indexes); position++ {
		previous, current := indexes[position-1], indexes[position]
		gap := dashboardInterveningGap(points, previous, current)
		if gap >= 0 {
			if len(result)+2 > maximum {
				// A two-point budget cannot retain both endpoints and a gap.
				// Keep a visible gap before the final sample rather than join it.
				result[len(result)-1] = points[gap]
			} else {
				result = append(result, points[gap])
			}
		}
		if len(result) < maximum {
			result = append(result, points[current])
		}
	}
	return result
}

func dashboardInterveningGap(points []Point, previous, current int) int {
	if points[previous].Value == nil || points[current].Value == nil {
		return -1
	}
	for index := previous + 1; index < current; index++ {
		if points[index].Value == nil {
			return index
		}
	}
	return -1
}
