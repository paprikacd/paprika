package insights

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/dataframe"
)

const (
	// MaxRelatedLogRows bounds normalized log rows returned for a selected trace span.
	MaxRelatedLogRows = 200
	// DefaultRelatedLogLimit is the default bounded limit when a caller omits one.
	DefaultRelatedLogLimit = 50
	// MaxRelatedLogWindow bounds approximate time-and-service log searches around a span.
	MaxRelatedLogWindow = 15 * time.Minute
	// maxLogMessageRunes caps individual normalized log lines to prevent payload bloat.
	maxLogMessageRunes = 512
)

var (
	validSpanHexID       = regexp.MustCompile(`^[a-fA-F0-9]{16}$`)
	safeLogLabelVal      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,127}$`)
	ErrAbsentCorrelation = errors.New("absent_correlation_ids")
)

// RelatedLogCorrelationMode explicitly separates verified trace/span ID lookups
// from approximate service-and-time searches.
type RelatedLogCorrelationMode string

const (
	CorrelationExactID                RelatedLogCorrelationMode = "exact_id"
	CorrelationApproximateServiceTime RelatedLogCorrelationMode = "approximate_service_time"
)

// RelatedLogQuery describes a bounded, explicitly initiated related-log query
// anchored to a selected trace span and investigation scope.
type RelatedLogQuery struct {
	ProviderID  string                    `json:"providerId"`
	TraceID     string                    `json:"traceId,omitempty"`
	SpanID      string                    `json:"spanId,omitempty"`
	Service     string                    `json:"service,omitempty"`
	Environment string                    `json:"environment,omitempty"`
	Mode        RelatedLogCorrelationMode `json:"mode"`
	StartMs     int64                     `json:"startMs"`
	EndMs       int64                     `json:"endMs"`
	Limit       int                       `json:"limit,omitempty"`
}

// RawLogEntry is one normalized upstream log record (Loki, OTLP, or gateway log entry)
// ready to be projected into the canonical Insights typed-record dataframe.
type RawLogEntry struct {
	TimestampMs int64
	Level       string
	Service     string
	Message     string
	TraceID     string
	SpanID      string
}

// ValidateRelatedLogQuery enforces verified correlation identifiers, safe label values,
// and strict time/row limits before dispatching a related-log query.
func ValidateRelatedLogQuery(req *RelatedLogQuery) (int, error) {
	if req == nil {
		return 0, errors.New("related log query is required")
	}
	if !validID.MatchString(req.ProviderID) {
		return 0, errors.New("providerId must be a valid provider id")
	}
	if err := validateRelatedLogWindow(req.StartMs, req.EndMs); err != nil {
		return 0, err
	}
	if err := validateRelatedLogCorrelation(req); err != nil {
		return 0, err
	}
	if err := validateRelatedLogScopeLabels(req); err != nil {
		return 0, err
	}
	return clampRelatedLogLimit(req.Limit), nil
}

func validateRelatedLogWindow(startMs, endMs int64) error {
	if endMs <= startMs {
		return errors.New("endMs must be greater than startMs")
	}
	if time.Duration(endMs-startMs)*time.Millisecond > MaxRelatedLogWindow {
		return fmt.Errorf("related log search window must not exceed %s", MaxRelatedLogWindow)
	}
	return nil
}

func validateRelatedLogCorrelation(req *RelatedLogQuery) error {
	switch req.Mode {
	case CorrelationExactID:
		if !validTempoTraceID.MatchString(req.TraceID) {
			return fmt.Errorf("%w: verified 32-hex traceId is required for exact correlation", ErrAbsentCorrelation)
		}
		if req.SpanID != "" && !validSpanHexID.MatchString(req.SpanID) {
			return fmt.Errorf("%w: spanId must be a 16-hex identifier when provided", ErrAbsentCorrelation)
		}
		return nil
	case CorrelationApproximateServiceTime:
		if !safeLogLabelVal.MatchString(req.Service) {
			return errors.New("service must be a valid safe identifier for approximate service/time search")
		}
		return nil
	default:
		return errors.New("mode must be exact_id or approximate_service_time")
	}
}

func validateRelatedLogScopeLabels(req *RelatedLogQuery) error {
	if req.Service != "" && !safeLogLabelVal.MatchString(req.Service) {
		return errors.New("service contains invalid characters")
	}
	if req.Environment != "" && !safeLogLabelVal.MatchString(req.Environment) {
		return errors.New("environment contains invalid characters")
	}
	return nil
}

func clampRelatedLogLimit(limit int) int {
	if limit <= 0 {
		return DefaultRelatedLogLimit
	}
	if limit > MaxRelatedLogRows {
		return MaxRelatedLogRows
	}
	return limit
}

// BuildRelatedLogQueryString constructs an injection-safe bounded LogQL query
// preserving exact scope and visually separating exact ID lookups from approximate search.
func BuildRelatedLogQueryString(req *RelatedLogQuery) (string, error) {
	if _, err := ValidateRelatedLogQuery(req); err != nil {
		return "", err
	}
	selectors := make([]string, 0, 2)
	if req.Service != "" {
		selectors = append(selectors, fmt.Sprintf(`service="%s"`, req.Service))
	}
	if req.Environment != "" {
		selectors = append(selectors, fmt.Sprintf(`env="%s"`, req.Environment))
	}
	stream := `{service=~".+"}`
	if len(selectors) > 0 {
		stream = "{" + strings.Join(selectors, ",") + "}"
	}
	if req.Mode == CorrelationExactID {
		traceLower := strings.ToLower(req.TraceID)
		if req.SpanID != "" {
			return fmt.Sprintf(`%s |= "%s" |= "%s"`, stream, traceLower, strings.ToLower(req.SpanID)), nil
		}
		return fmt.Sprintf(`%s |= "%s"`, stream, traceLower), nil
	}
	return stream, nil
}

func truncateLogMessage(msg string) string {
	clean := strings.TrimSpace(msg)
	runes := []rune(clean)
	if len(runes) > maxLogMessageRunes {
		return string(runes[:maxLogMessageRunes]) + "…"
	}
	return clean
}

// NormalizeLogEntriesToQueryResult converts bounded upstream log entries into the canonical
// Insights typed-record QueryResult (dataframe.Frame) with truncation and coverage provenance.
func NormalizeLogEntriesToQueryResult(
	entries []RawLogEntry,
	req *RelatedLogQuery,
	limit int,
	upstreamTruncated bool,
	coverage *EvidenceCoverage,
) QueryResult {
	if limit <= 0 || limit > MaxRelatedLogRows {
		limit = MaxRelatedLogRows
	}
	truncated := upstreamTruncated || len(entries) > limit
	if len(entries) > limit {
		entries = entries[:limit]
	}

	columns := []dataframe.Column{
		{Key: "timestamp", Label: "Timestamp", Type: "timestamp"},
		{Key: "level", Label: "Level", Type: "string"},
		{Key: "service", Label: "Service", Type: "string"},
		{Key: "message", Label: "Message", Type: "string"},
		{Key: "trace_id", Label: "Trace ID", Type: "string"},
		{Key: "span_id", Label: "Span ID", Type: "string"},
		{Key: "correlation_mode", Label: "Correlation mode", Type: "string"},
	}

	modeVal := relatedLogModeString(req)
	rows := make([][]any, 0, len(entries))
	for i := range entries {
		rows = append(rows, formatLogRecordRow(&entries[i], req, modeVal))
	}

	res := QueryResult{
		Records: &dataframe.Frame{
			Columns:   columns,
			Rows:      rows,
			Truncated: truncated,
		},
		Truncated: truncated,
		Coverage:  coverage,
	}
	if truncated {
		res.Truncation = &QueryTruncation{
			Reason: "row_limit",
			Limit:  limit,
			Unit:   "rows",
		}
	}
	return res
}

func relatedLogModeString(req *RelatedLogQuery) string {
	if req != nil && req.Mode == CorrelationExactID {
		return string(CorrelationExactID)
	}
	return string(CorrelationApproximateServiceTime)
}

func formatLogRecordRow(entry *RawLogEntry, req *RelatedLogQuery, defaultMode string) []any {
	rowMode := defaultMode
	if req != nil && req.Mode == CorrelationExactID && entry.TraceID != "" && strings.EqualFold(entry.TraceID, req.TraceID) {
		rowMode = string(CorrelationExactID)
	}
	level := strings.ToLower(strings.TrimSpace(entry.Level))
	if level == "" {
		level = "info"
	}
	return []any{
		time.UnixMilli(entry.TimestampMs).UTC().Format(time.RFC3339Nano),
		level,
		entry.Service,
		truncateLogMessage(entry.Message),
		strings.ToLower(entry.TraceID),
		strings.ToLower(entry.SpanID),
		rowMode,
	}
}

type lokiStreamsEnvelope struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Stream map[string]string `json:"stream"`
			Values [][2]string       `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

// DecodeLokiLogEntries decodes a Grafana Loki /loki/api/v1/query_range streams
// response returned via the observability gateway into normalized RawLogEntry
// items sorted by timestamp descending, extracting trace/span IDs from either
// stream labels or structured JSON log lines.
func DecodeLokiLogEntries(raw []byte) ([]RawLogEntry, error) {
	var env lokiStreamsEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("malformed Loki log payload: %w", err)
	}
	if env.Status != "" && env.Status != "success" {
		return nil, errUpstream
	}
	entries := make([]RawLogEntry, 0)
	for _, stream := range env.Data.Result {
		defaults := lokiStreamDefaults(stream.Stream)
		for _, pair := range stream.Values {
			if entry, ok := decodeLokiValuePair(pair, &defaults); ok {
				entries = append(entries, entry)
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].TimestampMs > entries[j].TimestampMs
	})
	return entries, nil
}

func lokiStreamDefaults(labels map[string]string) RawLogEntry {
	return RawLogEntry{
		Service: firstNonEmpty(labels["service"], labels["service_name"], labels["app"], labels["container"]),
		Level:   firstNonEmpty(labels["level"], labels["severity"], labels["detected_level"]),
		TraceID: firstNonEmpty(labels["trace_id"], labels["traceId"], labels["traceID"]),
		SpanID:  firstNonEmpty(labels["span_id"], labels["spanId"], labels["spanID"]),
	}
}

func decodeLokiValuePair(pair [2]string, defaults *RawLogEntry) (RawLogEntry, bool) {
	ns, err := strconv.ParseInt(pair[0], 10, 64)
	if err != nil {
		return RawLogEntry{}, false
	}
	entry := *defaults
	entry.TimestampMs = ns / int64(time.Millisecond)
	entry.Message = pair[1]
	enrichLogEntryFromJSON(&entry, pair[1])
	return entry, true
}

func enrichLogEntryFromJSON(entry *RawLogEntry, line string) {
	if !strings.HasPrefix(strings.TrimSpace(line), "{") {
		return
	}
	var parsed map[string]any
	if json.Unmarshal([]byte(line), &parsed) != nil {
		return
	}
	if m := logJSONStringField(parsed, "msg", "message", "error"); m != "" {
		entry.Message = m
	}
	if s := logJSONStringField(parsed, "service", "service_name"); s != "" {
		entry.Service = s
	}
	if l := logJSONStringField(parsed, "level", "severity"); l != "" {
		entry.Level = l
	}
	if t := logJSONStringField(parsed, "trace_id", "traceId", "traceID"); t != "" {
		entry.TraceID = t
	}
	if sp := logJSONStringField(parsed, "span_id", "spanId", "spanID"); sp != "" {
		entry.SpanID = sp
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func logJSONStringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if raw, ok := m[k]; ok {
			if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}
