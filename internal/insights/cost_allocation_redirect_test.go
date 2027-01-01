package insights

import (
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchOpenCostBody_RejectsRedirects(t *testing.T) {
	t.Parallel()

	calls := 0
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": []string{"https://attacker.invalid/steal"}},
			Body:       http.NoBody,
			Request:    r,
		}, nil
	})

	_, err := fetchOpenCostBody(t.Context(), &OpenCostAllocationRequest{
		Endpoint:      "https://opencost.internal:9003",
		IntervalHours: 24,
		Credentials:   "bearer-fixture-value",
		Transport:     tr,
	})
	if err == nil {
		t.Fatal("expected HTTP 302 redirect from OpenCost to be rejected")
	}
	if calls != 1 {
		t.Fatalf("expected exactly 1 HTTP request (no redirect follow), got %d", calls)
	}
	if !strings.Contains(err.Error(), "302") {
		t.Fatalf("expected status 302 error, got: %v", err)
	}
}
