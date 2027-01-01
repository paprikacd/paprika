package opencost

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector/httphelp"
)

type redirectStubTransport struct {
	calls int
}

func (t *redirectStubTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.calls++
	return &http.Response{
		StatusCode: http.StatusFound,
		Header:     http.Header{"Location": []string{"https://attacker.invalid/steal"}},
		Body:       http.NoBody,
		Request:    r,
	}, nil
}

func TestOpenCostFetchBounded_RejectsRedirects(t *testing.T) {
	t.Parallel()

	tr := &redirectStubTransport{}
	o := OpenCost{Transport: tr}
	_, state, _ := o.fetchBounded(t.Context(), httphelp.Config{Endpoint: "https://opencost.internal:9003"}, url.Values{"window": []string{"24h"}}, []byte("token-fixture"))
	if state == connector.StateOK {
		t.Fatal("expected OpenCost connector to refuse HTTP 302 redirect")
	}
	if tr.calls != 1 {
		t.Fatalf("expected exactly 1 HTTP request (no redirect follow), got %d", tr.calls)
	}
}
