package stream

import (
	"testing"
	"time"
)

func TestScanJSONLogObject_ValidNestedEscapedAndTypedFields(t *testing.T) {
	t.Parallel()

	raw := `{"level":"warn","msg":"upstream \"checkout\" failed\nretry","method":"POST","path":"/v1/orders","status":503,"latency_ms":1420.5,"canary":true,"extra_tag":"blue","otel":{"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","span_id":"00f067aa0ba902b7"},"ignored_arr":[1,{"deep":{"x":true}}],"empty_null":null}`
	rec := Record{
		Signal: SignalLog,
		Labels: map[string]string{"pod": "checkout-0"},
	}

	if ok := scanJSONLogObject(raw, &rec, true); !ok {
		t.Fatalf("expected valid JSON object to parse")
	}
	if rec.Severity != SeverityError {
		t.Fatalf("severity = %v, want SeverityError (HTTP 503 upgrades warn)", rec.Severity)
	}
	wantSummary := "upstream \"checkout\" failed\nretry"
	if rec.Summary != wantSummary {
		t.Fatalf("summary = %q, want %q", rec.Summary, wantSummary)
	}
	if rec.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("trace_id = %q, want otel.trace_id", rec.TraceID)
	}
	if rec.SpanDurationMs != 1420.5 {
		t.Fatalf("span_duration_ms = %v, want 1420.5", rec.SpanDurationMs)
	}
	checks := map[string]string{
		"http.method": "POST",
		"http.path":   "/v1/orders",
		"http.status": "503",
		"latency_ms":  "1.42s",
		"role":        "canary",
		"span_id":     "00f067aa0ba902b7",
		"extra_tag":   "blue",
	}
	for k, want := range checks {
		if got := rec.Labels[k]; got != want {
			t.Fatalf("label[%q] = %q, want %q", k, got, want)
		}
	}
}

func TestScanJSONLogObject_MalformedLeavesRecordUntouched(t *testing.T) {
	t.Parallel()

	cases := []string{
		`{}`,
		`{"level":"error","msg":"unterminated`,
		`{"level":"error","status":500} trailing`,
		`{"level":"error","bad_num":12.}`,
		`{"level":"error","bad_bool":tru}`,
		`{"level":"error","bad_esc":"abc\q"}`,
		`{"level":"error" "missing_comma":1}`,
		`not-json`,
	}
	for _, raw := range cases {
		rec := Record{
			Summary:  "original",
			Severity: SeverityInfo,
			Labels:   map[string]string{"pod": "p1"},
		}
		if ok := scanJSONLogObject(raw, &rec, true); ok {
			t.Fatalf("expected malformed/empty JSON %q to return false", raw)
		}
		if rec.Summary != "original" || rec.Severity != SeverityInfo || len(rec.Labels) != 1 {
			t.Fatalf("malformed JSON %q mutated record: %+v", raw, rec)
		}
	}
}

func TestClassifyLogSeverity_FastPathAndUnicodeFallback(t *testing.T) {
	t.Parallel()

	cases := []struct {
		in   string
		want Severity
	}{
		{"info", SeverityInfo},
		{"DEBUG", SeverityInfo},
		{"warn", SeverityWarning},
		{"WARNING", SeverityWarning},
		{"error", SeverityError},
		{"FATAL", SeverityCritical},
		{"panic", SeverityCritical},
		{"request timed out: connection refused by upstream", SeverityError},
		{"container exited after OOM event", SeverityCritical},
		{"retrying request after 429", SeverityWarning},
		{"🔥 FATAL crash in worker", SeverityCritical},
		{"normal steady state reconciliation completed", SeverityInfo},
	}
	for _, tc := range cases {
		if got := classifyLogSeverity(tc.in); got != tc.want {
			t.Fatalf("classifyLogSeverity(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestParseLogLine_JSONAndPlainPreserveContract(t *testing.T) {
	t.Parallel()

	entity := EntityKey{Cluster: "omega", Namespace: "prod", Application: "api", Kind: "Pod", Name: "api-0", Pod: "api-0", Container: "app"}
	now := time.Unix(1700000000, 0).UTC()

	rec := parseLogLine(`2026-12-23T10:34:14.123456Z {"level":"error","error":"dial tcp timeout","method":"GET","path":"/healthz","status":502,"duration_ms":"250ms"}`, &entity, now)
	if rec.Severity != SeverityError {
		t.Fatalf("severity = %v, want SeverityError", rec.Severity)
	}
	if rec.Summary != "dial tcp timeout" {
		t.Fatalf("summary = %q, want %q", rec.Summary, "dial tcp timeout")
	}
	if rec.Labels["http.status"] != "502" || rec.Labels["latency_ms"] != "250ms" {
		t.Fatalf("unexpected labels: %+v", rec.Labels)
	}
}
