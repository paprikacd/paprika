package insights

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/benebsworth/paprika/internal/dataframe"
)

func TestRelatedLogQueryValidationAndNormalization(t *testing.T) {
	traceID := "7f9a2e6d6b0a1234567890abcdef1234"
	spanID := "0123456789abcdef"
	start := time.Date(2026, 11, 11, 9, 46, 59, 0, time.UTC).UnixMilli()
	end := start + 1892

	// Exact correlation rejects absent trace ID instead of silently falling back to approximate search.
	_, err := ValidateRelatedLogQuery(&RelatedLogQuery{
		ProviderID: "loki-prod",
		Service:    "payment-svc",
		Mode:       CorrelationExactID,
		StartMs:    start,
		EndMs:      end,
	})
	if !errors.Is(err, ErrAbsentCorrelation) {
		t.Fatalf("expected ErrAbsentCorrelation for missing traceId, got %v", err)
	}

	// Valid exact correlation builds bounded safe LogQL string.
	req := &RelatedLogQuery{
		ProviderID:  "loki-prod",
		TraceID:     traceID,
		SpanID:      spanID,
		Service:     "payment-svc",
		Environment: "production",
		Mode:        CorrelationExactID,
		StartMs:     start,
		EndMs:       end,
		Limit:       25,
	}
	query, err := BuildRelatedLogQueryString(req)
	if err != nil {
		t.Fatalf("BuildRelatedLogQueryString failed: %v", err)
	}
	if !strings.Contains(query, traceID) || !strings.Contains(query, spanID) || !strings.Contains(query, `service="payment-svc"`) {
		t.Fatalf("unexpected exact LogQL: %s", query)
	}

	// Normalization enforces row limit and preserves exact correlation_mode and coverage provenance.
	entries := []RawLogEntry{
		{TimestampMs: start + 900, Level: "ERROR", Service: "payment-svc", Message: "upstream timeout calling bank-gateway", TraceID: traceID, SpanID: spanID},
		{TimestampMs: start + 1100, Level: "WARN", Service: "payment-svc", Message: "retrying settlement", TraceID: traceID, SpanID: spanID},
	}
	res := NormalizeLogEntriesToQueryResult(entries, req, 1, false, &EvidenceCoverage{
		State: CoveragePartial,
	})
	if !res.Truncated || res.Truncation == nil || res.Truncation.Limit != 1 {
		t.Fatalf("expected truncated row_limit=1 result, got truncated=%v truncation=%+v", res.Truncated, res.Truncation)
	}
	if res.Records == nil || len(res.Records.Rows) != 1 {
		t.Fatalf("expected 1 normalized record row, got %+v", res.Records)
	}
	if err := dataframe.Validate(res.Records); err != nil {
		t.Fatalf("normalized log frame failed dataframe.Validate: %v", err)
	}
	if got := res.Records.Rows[0][6]; got != string(CorrelationExactID) {
		t.Fatalf("correlation_mode = %v, want %s", got, CorrelationExactID)
	}
}

func TestTempoSpanKindAndPeerServiceNormalization(t *testing.T) {
	traceID := "7f9a2e6d6b0a1234567890abcdef1234"
	raw := []byte(`{
	  "batches": [{
	    "resource": {"attributes": [{"key": "service.name", "value": {"stringValue": "checkout-api"}}]},
	    "scopeSpans": [{
	      "spans": [{
	        "traceId": "` + traceID + `",
	        "spanId": "0123456789abcdef",
	        "kind": "SPAN_KIND_CLIENT",
	        "name": "POST /authorize",
	        "startTimeUnixNano": "1794390419873000000",
	        "endTimeUnixNano": "1794390420485000000",
	        "status": {"code": "STATUS_CODE_ERROR"},
	        "attributes": [
	          {"key": "peer.service", "value": {"stringValue": "bank-gateway"}},
	          {"key": "peer.service.secret", "value": {"stringValue": "do-not-leak"}}
	        ]
	      }]
	    }]
	  }]
	}`)

	res, err := decodeTempoDetail(raw, traceID)
	if err != nil {
		t.Fatalf("decodeTempoDetail failed: %v", err)
	}
	if len(res.Spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(res.Spans))
	}
	sp := res.Spans[0]
	if sp.Kind != "client" {
		t.Fatalf("span.Kind = %q, want client", sp.Kind)
	}
	if sp.DurationMs != 612 {
		t.Fatalf("span.DurationMs = %v, want 612", sp.DurationMs)
	}
	if len(sp.Attributes) != 1 || sp.Attributes[0].Key != "peer.service" || sp.Attributes[0].Value != "bank-gateway" {
		t.Fatalf("unexpected safe span attributes: %+v", sp.Attributes)
	}
	if sp.AttributesOmitted != 1 {
		t.Fatalf("expected 1 omitted attribute, got %d", sp.AttributesOmitted)
	}
}
