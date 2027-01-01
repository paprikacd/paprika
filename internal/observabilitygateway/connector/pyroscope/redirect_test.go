package pyroscope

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

func TestPyroscopeFetchBounded_RejectsRedirects(t *testing.T) {
	t.Parallel()

	tr := &redirectStubTransport{}
	p := Pyroscope{Transport: tr}
	_, state, _ := p.fetchBounded(t.Context(), httphelp.Config{Endpoint: "https://pyroscope.internal:4040"}, url.Values{"query": []string{"cpu{}"}}, []byte("token-fixture"))
	if state == connector.StateOK {
		t.Fatal("expected Pyroscope connector to refuse HTTP 302 redirect")
	}
	if tr.calls != 1 {
		t.Fatalf("expected exactly 1 HTTP request (no redirect follow), got %d", tr.calls)
	}
}
