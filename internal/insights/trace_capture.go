package insights

import (
	"bytes"
	"encoding/json"
	"errors"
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
		if err := validateSingleTraceCapture(item); err != nil {
			return in(strconv.Itoa(i), err)
		}
		var identity struct {
			TraceID    string
			OpenOnLoad bool
		}
		if err := json.Unmarshal(item, &identity); err != nil {
			return err
		}
		if seen[identity.TraceID] {
			return in(strconv.Itoa(i), errors.New("duplicate trace ID"))
		}
		seen[identity.TraceID] = true
		if identity.OpenOnLoad {
			if hasOpeningTrace {
				return in(strconv.Itoa(i), errors.New("only one recording can open on load"))
			}
			hasOpeningTrace = true
		}
	}
	return nil
}

func validateSingleTraceCapture(raw json.RawMessage) error {
	fields, err := requireObjectShape(raw, []string{"traceId", "source", "title", "description", "spans"}, []string{"openOnLoad"})
	if err != nil {
		return err
	}
	if flag, ok := fields["openOnLoad"]; ok && string(flag) != "true" && string(flag) != "false" {
		return fieldErr("openOnLoad", "expected a boolean")
	}
	var capture struct {
		TraceID     string
		Source      string
		Title       string
		Description string
		Spans       []json.RawMessage
	}
	if json.Unmarshal(raw, &capture) != nil || !captureTraceID.MatchString(capture.TraceID) {
		return errors.New("capture requires a 32-character lowercase hexadecimal trace ID")
	}
	for _, field := range []struct {
		name  string
		value string
		max   int
	}{{"source", capture.Source, 120}, {"title", capture.Title, 120}, {"description", capture.Description, 500}} {
		if field.value == "" || textLength(field.value) > field.max {
			return fieldErr(field.name, "capture text is missing or too long")
		}
	}
	if len(capture.Spans) == 0 || len(capture.Spans) > 500 {
		return fieldErr("spans", "a capture requires 1 to 500 spans")
	}
	seen := make(map[string]bool, len(capture.Spans))
	for i, span := range capture.Spans {
		if err := validateCapturedSpan(span, seen); err != nil {
			return in("spans", in(strconv.Itoa(i), err))
		}
	}
	return nil
}

func validateCapturedSpan(raw json.RawMessage, seen map[string]bool) error {
	_, err := requireObjectShape(raw, []string{"spanId", "service", "operation", "startTime", "durationMs", "status"}, []string{"parentSpanId", "httpStatus", "processId"})
	if err != nil {
		return err
	}
	var span struct {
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
	if json.Unmarshal(raw, &span) != nil {
		return errors.New("invalid span fields")
	}
	if !captureSpanID.MatchString(span.SpanID) || seen[span.SpanID] {
		return fieldErr("spanId", "span ID must be unique lowercase hexadecimal")
	}
	seen[span.SpanID] = true
	if span.ParentSpanID != nil && !captureSpanID.MatchString(*span.ParentSpanID) {
		return fieldErr("parentSpanId", "invalid parent span ID")
	}
	if span.Service == "" || textLength(span.Service) > 128 || span.Operation == "" || textLength(span.Operation) > 256 {
		return errors.New("span service or operation is missing or too long")
	}
	const maxJSTime = 8640000000000000
	if span.StartTime < 0 || span.DurationMs < 0 || span.StartTime > maxJSTime || span.DurationMs > maxJSTime {
		return errors.New("invalid span timing")
	}
	if !slices.Contains([]string{"unknown", "ok", "error"}, span.Status) {
		return fieldErr("status", "invalid span status")
	}
	if span.HTTPStatus != nil && (*span.HTTPStatus < 100 || *span.HTTPStatus > 599 || *span.HTTPStatus != float64(int(*span.HTTPStatus))) {
		return fieldErr("httpStatus", "invalid HTTP status")
	}
	if span.ProcessID != nil && (*span.ProcessID < 1 || *span.ProcessID > 2147483647 || *span.ProcessID != float64(int(*span.ProcessID))) {
		return fieldErr("processId", "invalid process ID")
	}
	return nil
}
