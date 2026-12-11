package insights

import (
	"errors"
	"fmt"
	"regexp"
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
	if req.EndMs <= req.StartMs {
		return 0, errors.New("endMs must be greater than startMs")
	}
	if time.Duration(req.EndMs-req.StartMs)*time.Millisecond > MaxRelatedLogWindow {
		return 0, fmt.Errorf("related log search window must not exceed %s", MaxRelatedLogWindow)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = DefaultRelatedLogLimit
	}
	if limit > MaxRelatedLogRows {
		limit = MaxRelatedLogRows
	}

	switch req.Mode {
	case CorrelationExactID:
		if !validTempoTraceID.MatchString(req.TraceID) {
			return 0, fmt.Errorf("%w: verified 32-hex traceId is required for exact correlation", ErrAbsentCorrelation)
		}
		if req.SpanID != "" && !validSpanHexID.MatchString(req.SpanID) {
			return 0, fmt.Errorf("%w: spanId must be a 16-hex identifier when provided", ErrAbsentCorrelation)
		}
	case CorrelationApproximateServiceTime:
		if !safeLogLabelVal.MatchString(req.Service) {
			return 0, errors.New("service must be a valid safe identifier for approximate service/time search")
		}
	default:
		return 0, errors.New("mode must be exact_id or approximate_service_time")
	}
	if req.Service != "" && !safeLogLabelVal.MatchString(req.Service) {
		return 0, errors.New("service contains invalid characters")
	}
	if req.Environment != "" && !safeLogLabelVal.MatchString(req.Environment) {
		return 0, errors.New("environment contains invalid characters")
	}
	return limit, nil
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

	modeVal := string(CorrelationApproximateServiceTime)
	if req != nil && req.Mode == CorrelationExactID {
		modeVal = string(CorrelationExactID)
	}

	rows := make([][]any, 0, len(entries))
	for _, entry := range entries {
		rowMode := modeVal
		if req != nil && req.Mode == CorrelationExactID && entry.TraceID != "" && strings.EqualFold(entry.TraceID, req.TraceID) {
			rowMode = string(CorrelationExactID)
		}
		level := strings.ToLower(strings.TrimSpace(entry.Level))
		if level == "" {
			level = "info"
		}
		rows = append(rows, []any{
			time.UnixMilli(entry.TimestampMs).UTC().Format(time.RFC3339Nano),
			level,
			entry.Service,
			truncateLogMessage(entry.Message),
			strings.ToLower(entry.TraceID),
			strings.ToLower(entry.SpanID),
			rowMode,
		})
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
