package insights

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
)

var captureTraceID = regexp.MustCompile("^[0-9a-f]{32}$")
var captureSpanID = regexp.MustCompile("^[0-9a-f]{16}$")

func validateTraceCapture(raw json.RawMessage) error {
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		return validateSingleTraceCapture(raw)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || len(items) < 1 || len(items) > 12 {
		return errors.New("expected 1 to 12 captured traces")
	}
	seen := map[string]bool{}
	hasOpeningTrace := false
	for i, item := range items {
		if err := validateListedTraceCapture(item, seen, &hasOpeningTrace); err != nil {
			return in(strconv.Itoa(i), err)
		}
	}
	return nil
}

// validateListedTraceCapture checks one capture of a list: the capture itself, a trace ID no earlier capture used, and
// at most one capture across the list that opens on load.
func validateListedTraceCapture(item json.RawMessage, seen map[string]bool, hasOpeningTrace *bool) error {
	if err := validateSingleTraceCapture(item); err != nil {
		return err
	}
	var identity struct {
		TraceID    string
		OpenOnLoad bool
	}
	if err := json.Unmarshal(item, &identity); err != nil {
		return fmt.Errorf("read capture identity: %w", err)
	}
	if seen[identity.TraceID] {
		return errors.New("duplicate trace ID")
	}
	seen[identity.TraceID] = true
	if identity.OpenOnLoad {
		if *hasOpeningTrace {
			return errors.New("only one recording can open on load")
		}
		*hasOpeningTrace = true
	}
	return nil
}

type traceCaptureFields struct {
	TraceID     string
	Source      string
	Title       string
	Description string
	Spans       []json.RawMessage
}

func validateSingleTraceCapture(raw json.RawMessage) error {
	fields, err := requireObjectShape(raw, []string{"traceId", "source", "title", "description", "spans"}, []string{"openOnLoad"})
	if err != nil {
		return err
	}
	if flag, ok := fields["openOnLoad"]; ok && string(flag) != "true" && string(flag) != "false" {
		return fieldErr("openOnLoad", "expected a boolean")
	}
	var capture traceCaptureFields
	if json.Unmarshal(raw, &capture) != nil || !captureTraceID.MatchString(capture.TraceID) {
		return errors.New("capture requires a 32-character lowercase hexadecimal trace ID")
	}
	if err := validateTraceCaptureText(&capture); err != nil {
		return err
	}
	return validateCapturedSpans(capture.Spans)
}

// validateCapturedSpans requires 1 to 500 valid spans with unique span IDs.
func validateCapturedSpans(spans []json.RawMessage) error {
	if len(spans) == 0 || len(spans) > 500 {
		return fieldErr("spans", "a capture requires 1 to 500 spans")
	}
	seen := make(map[string]bool, len(spans))
	for i, span := range spans {
		if err := validateCapturedSpan(span, seen); err != nil {
			return in("spans", in(strconv.Itoa(i), err))
		}
	}
	return nil
}

// validateTraceCaptureText requires the capture's source, title and description, each within its length limit.
func validateTraceCaptureText(capture *traceCaptureFields) error {
	for _, field := range []struct {
		name  string
		value string
		max   int
	}{{"source", capture.Source, 120}, {"title", capture.Title, 120}, {"description", capture.Description, 500}} {
		if field.value == "" || textLength(field.value) > field.max {
			return fieldErr(field.name, "capture text is missing or too long")
		}
	}
	return nil
}

type capturedSpanFields struct {
	SpanID       string
	ParentSpanID *string
	Service      string
	Operation    string
	StartTime    float64
	DurationMs   float64
	Status       string
	HTTPStatus   *float64
	ProcessID    *float64
}

func validateCapturedSpan(raw json.RawMessage, seen map[string]bool) error {
	_, err := requireObjectShape(raw, []string{"spanId", "service", "operation", "startTime", "durationMs", "status"}, []string{"parentSpanId", "httpStatus", "processId"})
	if err != nil {
		return err
	}
	var span capturedSpanFields
	if json.Unmarshal(raw, &span) != nil {
		return errors.New("invalid span fields")
	}
	if err := validateCapturedSpanIdentity(&span, seen); err != nil {
		return err
	}
	return validateCapturedSpanValues(&span)
}

// validateCapturedSpanValues checks a span's service, operation and timing, then its codes.
func validateCapturedSpanValues(span *capturedSpanFields) error {
	if span.Service == "" || textLength(span.Service) > 128 || span.Operation == "" || textLength(span.Operation) > 256 {
		return errors.New("span service or operation is missing or too long")
	}
	const maxJSTime = 8640000000000000
	if span.StartTime < 0 || span.DurationMs < 0 || span.StartTime > maxJSTime || span.DurationMs > maxJSTime {
		return errors.New("invalid span timing")
	}
	return validateCapturedSpanCodes(span)
}

// validateCapturedSpanCodes checks a span's status, and its HTTP status and process ID when it has them.
func validateCapturedSpanCodes(span *capturedSpanFields) error {
	if !slices.Contains([]string{"unknown", "ok", "error"}, span.Status) {
		return fieldErr("status", "invalid span status")
	}
	if span.HTTPStatus != nil && !wholeNumberWithin(*span.HTTPStatus, 100, 599) {
		return fieldErr("httpStatus", "invalid HTTP status")
	}
	if span.ProcessID != nil && !wholeNumberWithin(*span.ProcessID, 1, 2147483647) {
		return fieldErr("processId", "invalid process ID")
	}
	return nil
}

// validateCapturedSpanIdentity requires a span ID no earlier span used, and a well-formed parent span ID when there is
// one. It records the span ID as seen.
func validateCapturedSpanIdentity(span *capturedSpanFields, seen map[string]bool) error {
	if !captureSpanID.MatchString(span.SpanID) || seen[span.SpanID] {
		return fieldErr("spanId", "span ID must be unique lowercase hexadecimal")
	}
	seen[span.SpanID] = true
	if span.ParentSpanID != nil && !captureSpanID.MatchString(*span.ParentSpanID) {
		return fieldErr("parentSpanId", "invalid parent span ID")
	}
	return nil
}

// wholeNumberWithin reports whether value is a whole number from low through high.
func wholeNumberWithin(value, low, high float64) bool {
	return value >= low && value <= high && value == float64(int(value))
}
