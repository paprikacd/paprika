package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

const inventory = `{"data":[{"id":"private-id","status":"running","env":{"SECRET":"private-value"}},{"id":"private-id2","status":"sleeping"}]}`
const usage = `{"from":"2026-11-29","to":"2026-11-30","days":[
    {"date":"2026-11-29","total_micros":521,"compute_micros":0,"awake_minutes":0},
    {"date":"2026-11-30","compute_micros":9007199254740993,"awake_minutes":42}],"instances":null}`

func instant() time.Time {
	return time.Date(2026, time.December, 2, 1, 0, 0, 0, time.FixedZone("AEDT", 11*3600))
}

func response(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestReadOnlyReport(t *testing.T) {
	for _, days := range []int{0, 2} {
		var calls int
		c := client{key: "private-key", transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Method != http.MethodGet || req.URL.Scheme != "https" || req.URL.Host != "api.agent37.com" || req.Header.Get("Authorization") != "Bearer private-key" {
				t.Fatal("expected authenticated GET on the control plane")
			}
			switch req.URL.RequestURI() {
			case "/v1/instances":
				return response(inventory), nil
			case "/v1/usage?from=2026-11-29&to=2026-11-30":
				return response(usage), nil
			default:
				t.Fatal("unexpected path")
			}
			return nil, errors.New("unexpected request")
		})}
		r, err := c.inspect(t.Context(), instant(), days)
		if err != nil {
			t.Fatal(err)
		}
		if r.Listed != 2 || r.Running != 1 || r.Scope != "workspace" || r.Provider != "agent37" || len(r.Usage) != days || calls != 1+days/2 {
			t.Fatal("unexpected report or request count")
		}
		checkReport(t, r, days)
	}
}

func checkReport(t *testing.T, r report, days int) {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if strings.Contains(text, "private") || strings.Contains(text, "521") {
		t.Fatal("unexpected private or noncompute data")
	}
	if days == 0 {
		if strings.Contains(text, "usage") {
			t.Fatal("unrequested usage was fabricated")
		}
		return
	}
	if !strings.Contains(text, `"computeUsdMicros":"9007199254740993"`) || r.Usage[0].ComputeUSDMicros != 0 || r.Usage[1].AwakeMinutes != 42 {
		t.Fatal("inexact daily metering")
	}
}

func TestNoPartialOrInvalidResults(t *testing.T) {
	for _, in := range []string{`{}`, `{"data":null}`, `{"data":[{}]}`, strings.Replace(inventory, "private-id2", "private-id", 1), inventory + " private-body", strings.Repeat(" ", responseLimit) + inventory} {
		rejectReport(t, in, usage)
	}
	for _, in := range []string{`{}`, strings.Replace(usage, "2026-11-29", "2026-11-28", 1), strings.ReplaceAll(usage, "2026-11-30", "2026-11-29"), strings.Replace(usage, "compute_micros", "other", 1), strings.Replace(usage, "42", "null", 1), strings.Replace(usage, "42", "-1", 1)} {
		rejectReport(t, inventory, in)
	}
}

func rejectReport(t *testing.T, list, bill string) {
	t.Helper()
	c := client{key: "private-key", transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v1/instances" {
			return response(list), nil
		}
		return response(bill), nil
	})}
	r, err := c.inspect(t.Context(), instant(), 2)
	if err == nil || r.Provider != "" || strings.Contains(err.Error(), "private") {
		t.Fatal("expected sanitized error without report")
	}
}

func TestAuthenticationBoundary(t *testing.T) {
	calls := 0
	c := client{transport: roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		if calls > 1 {
			t.Fatal("redirect followed")
		}
		r := response("private-body")
		r.StatusCode = http.StatusFound
		r.Header.Set("Location", "https://example.invalid/")
		return r, nil
	})}
	if _, err := c.inspect(t.Context(), instant(), 0); err == nil {
		t.Fatal("accepted empty token")
	}
	c.key = "private-key"
	for _, days := range []int{-1, 91} {
		if _, err := c.inspect(t.Context(), instant(), days); err == nil {
			t.Fatal("invalid date range")
		}
	}
	if calls != 0 {
		t.Fatal("contacted provider before validation")
	}
	if _, err := c.inspect(t.Context(), instant(), 0); err == nil || !strings.Contains(err.Error(), "HTTP 302") || strings.Contains(err.Error(), "private") {
		t.Fatal("unexpected redirect result")
	}
}

func TestEmptyAndDenied(t *testing.T) {
	for _, code := range []int{200, 401, 403, 429, 503} {
		c := client{key: "private-key", transport: roundTrip(func(*http.Request) (*http.Response, error) {
			r := response(`{"data":[],"message":"private-body"}`)
			r.StatusCode = code
			return r, nil
		})}
		r, err := c.inspect(t.Context(), instant(), 0)
		if code == http.StatusOK {
			if err != nil || r.Listed != 0 || r.Provider != "agent37" {
				t.Fatal("expected empty inventory")
			}
		} else if err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("expected sanitized http error")
		}
	}
}
