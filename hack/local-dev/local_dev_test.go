package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParsePodLogPath(t *testing.T) {
	t.Parallel()

	ns, pod, ok := parsePodLogPath("/api/v1/namespaces/commerce/pods/checkout-api-canary-6d9a2e1f8-z8q1/log")
	require.True(t, ok)
	require.Equal(t, "commerce", ns)
	require.Equal(t, "checkout-api-canary-6d9a2e1f8-z8q1", pod)

	_, _, ok = parsePodLogPath("/api/v1/namespaces/commerce/pods")
	require.False(t, ok)
}

func TestInjectLocalLabScript(t *testing.T) {
	t.Parallel()

	in := []byte("<html><body><main>ok</main></body></html>")
	out := string(injectLocalLabScript(in, `<script src="/_local-lab/widget.js" defer></script>`))
	require.Equal(t, `<html><body><main>ok</main><script src="/_local-lab/widget.js" defer></script></body></html>`, out)
}

func TestTelemetryMockCorrelatesWithSimState(t *testing.T) {
	t.Parallel()

	sim := newInitialSimState("http://127.0.0.1:3100", "/tmp/paprika-local/kubeconfig")
	srv, err := startLocalTelemetryServer(context.Background(), sim)
	require.NoError(t, err)
	defer func() { _ = srv.Close() }()

	// Degraded checkout-api returns elevated error rate (> 5%).
	q := `100 * sum(rate(http_requests_total{service="checkout-api",namespace="commerce",code=~"5.."}[5m])) / sum(rate(http_requests_total{service="checkout-api",namespace="commerce"}[5m]))`
	series := srv.evaluatePromMatrix(q, 1700000000, 1700000600, 60)
	require.Len(t, series, 1)
	vals, ok := series[0]["values"].([][]any)
	require.True(t, ok)
	require.NotEmpty(t, vals)

	// Pod log handler emits error lines when degraded and switches to healthy info lines when recovered.
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/namespaces/commerce/pods/checkout-api-canary-6d9a2e1f8-z8q1/log?tailLines=10", http.NoBody)
	srv.ServePodLogs(rec, req, "commerce", "checkout-api-canary-6d9a2e1f8-z8q1")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "pgxpool acquire timeout")

	sim.UpdateApp("commerce", "checkout-api", func(p *AppTelemetryProfile) {
		p.Healthy = true
		p.ErrorRatePct = 0.12
		p.DegradedReason = ""
	})
	rec2 := httptest.NewRecorder()
	srv.ServePodLogs(rec2, req, "commerce", "checkout-api-canary-6d9a2e1f8-z8q1")
	require.Equal(t, http.StatusOK, rec2.Code)
	require.NotContains(t, rec2.Body.String(), "pgxpool acquire timeout")

	// Observe Gateway providers and Loki logs decode cleanly.
	provReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.url+"/observe/api/providers", http.NoBody)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(provReq)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var provBody map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&provBody))
	require.NotEmpty(t, provBody["providers"])

	logReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.url+"/observe/api/query", strings.NewReader(`{"provider":"observability/loki-prod","signal":"logs","query":"{service=\"checkout-api\"}","limit":10}`))
	require.NoError(t, err)
	logResp, err := http.DefaultClient.Do(logReq)
	require.NoError(t, err)
	defer func() { _ = logResp.Body.Close() }()
	require.Equal(t, http.StatusOK, logResp.StatusCode)

	// Direct Loki and Pyroscope connector endpoints decode cleanly.
	lokiReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.url+"/loki/api/v1/query_range?query=%7Bservice%3D%22checkout-api%22%7D&limit=10", http.NoBody)
	require.NoError(t, err)
	lokiResp, err := http.DefaultClient.Do(lokiReq)
	require.NoError(t, err)
	defer func() { _ = lokiResp.Body.Close() }()
	require.Equal(t, http.StatusOK, lokiResp.StatusCode)

	pyroReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.url+"/pyroscope/render?query=checkout-api-canary", http.NoBody)
	require.NoError(t, err)
	pyroResp, err := http.DefaultClient.Do(pyroReq)
	require.NoError(t, err)
	defer func() { _ = pyroResp.Body.Close() }()
	require.Equal(t, http.StatusOK, pyroResp.StatusCode)
}
