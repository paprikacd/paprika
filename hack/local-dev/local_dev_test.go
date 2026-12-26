package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestStaticUIHandlerDoesNotCacheNextRSCPayloadsAsImmutable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "dashboard", "application"), 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "_next", "static", "chunks"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html><body>root</body></html>"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dashboard", "application", "__next._tree.txt"), []byte("rsc-tree"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "_next", "static", "chunks", "abc123.js"), []byte("console.log(1)"), 0o600))

	h, err := newInjectedStaticUIHandler(dir)
	require.NoError(t, err)

	rscRec := httptest.NewRecorder()
	h.ServeHTTP(rscRec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dashboard/application/__next._tree.txt", http.NoBody))
	require.Equal(t, http.StatusOK, rscRec.Code)
	require.Contains(t, rscRec.Header().Get("Cache-Control"), "no-cache")
	require.NotContains(t, rscRec.Header().Get("Cache-Control"), "immutable")

	chunkRec := httptest.NewRecorder()
	h.ServeHTTP(chunkRec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_next/static/chunks/abc123.js", http.NoBody))
	require.Equal(t, http.StatusOK, chunkRec.Code)
	require.Contains(t, chunkRec.Header().Get("Cache-Control"), "immutable")
}

func TestStaticUIHandlerRedirectsRootAndLoginToDashboard(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "dashboard"), 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "login"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html><body>login</body></html>"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "login", "index.html"), []byte("<html><body>login</body></html>"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "404.html"), []byte("<html><body>not-found</body></html>"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dashboard", "index.html"), []byte("<html><body>dash</body></html>"), 0o600))

	h, err := newInjectedStaticUIHandler(dir)
	require.NoError(t, err)

	cases := []struct {
		target   string
		location string
	}{
		{target: "/", location: "/dashboard/"},
		{target: "/index.html", location: "/dashboard/"},
		{target: "/login", location: "/dashboard/"},
		{target: "/login/", location: "/dashboard/"},
		{target: "/login/?return_to=%2Fdashboard%2Fstream%2F", location: "/dashboard/stream/"},
		{target: "/login/?return_to=https%3A%2F%2Fevil.example%2Fx", location: "/dashboard/"},
		{target: "/login/?return_to=%2F%2Fevil.example%2Fx", location: "/dashboard/"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, tc.target, http.NoBody))
		require.Equal(t, http.StatusFound, rec.Code, "target=%s", tc.target)
		require.Equal(t, tc.location, rec.Header().Get("Location"), "target=%s", tc.target)
		require.Contains(t, rec.Header().Get("Cache-Control"), "no-store")
	}

	// Unknown paths return 404 instead of falling back to LoginPage.
	nfRec := httptest.NewRecorder()
	h.ServeHTTP(nfRec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dashboard/does-not-exist", http.NoBody))
	require.Equal(t, http.StatusNotFound, nfRec.Code)
	require.Contains(t, nfRec.Body.String(), "not-found")

	// Missing Next.js static chunks return 404 + Clear-Site-Data: "cache".
	chunk404 := httptest.NewRecorder()
	h.ServeHTTP(chunk404, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_next/static/chunks/stale.js", http.NoBody))
	require.Equal(t, http.StatusNotFound, chunk404.Code)
	require.Equal(t, `"cache"`, chunk404.Header().Get("Clear-Site-Data"))

	// Served HTML injects the early <head> RSC cache-bypass guard before Next.js scripts.
	dashRec := httptest.NewRecorder()
	h.ServeHTTP(dashRec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dashboard/", http.NoBody))
	require.Equal(t, http.StatusOK, dashRec.Code)
	require.Contains(t, dashRec.Body.String(), "widget.js")
}

func TestLocalCacheEpochClearsStaleBrowserCacheOncePerBoot(t *testing.T) {
	t.Parallel()

	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := withLocalCacheEpoch("boot-42", inner)

	// Fresh browser with no cookie gets the boot-epoch cookie without a 2s Clear-Site-Data cache lock.
	fresh := httptest.NewRecorder()
	h.ServeHTTP(fresh, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dashboard/", http.NoBody))
	require.Empty(t, fresh.Header().Get("Clear-Site-Data"))
	cookies := fresh.Result().Cookies()
	require.Len(t, cookies, 1)
	require.Equal(t, localCacheEpochCookie, cookies[0].Name)
	require.Equal(t, "boot-42", cookies[0].Value)

	// Returning browser carrying a prior boot's cookie triggers Clear-Site-Data: "cache" once.
	staleReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dashboard/", http.NoBody)
	staleReq.Header.Set("Cookie", localCacheEpochCookie+"=boot-41")
	stale := httptest.NewRecorder()
	h.ServeHTTP(stale, staleReq)
	require.Equal(t, `"cache"`, stale.Header().Get("Clear-Site-Data"))
	rotated := stale.Result().Cookies()
	require.Len(t, rotated, 1)
	require.Equal(t, "boot-42", rotated[0].Value)

	// Subsequent request with the rotated cookie does not clear cache again.
	secondReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dashboard/applications/", http.NoBody)
	secondReq.AddCookie(rotated[0])
	second := httptest.NewRecorder()
	h.ServeHTTP(second, secondReq)
	require.Empty(t, second.Header().Get("Clear-Site-Data"))
}

func TestInjectLocalHeadScriptPlacesGuardInsideHead(t *testing.T) {
	t.Parallel()

	in := []byte("<html><head><title>App</title></head><body>ok</body></html>")
	out := string(injectLocalHTMLShims(in, "<script>guard</script>", "<script>lab</script>"))
	require.Equal(t, "<html><head><script>guard</script><title>App</title></head><body>ok<script>lab</script></body></html>", out)
}

func TestLocalHTTP1StreamBudgetCapsAndEvicts(t *testing.T) {
	t.Parallel()

	budget := newLocalHTTP1StreamBudget()

	// StreamFleetEvents caps at 1 and rejects extras (no eviction).
	_, cancel1 := context.WithCancel(t.Context())
	id1, ok := budget.acquire("/paprika.v1.PaprikaService/StreamFleetEvents", streamPoolPolicy{maxSlots: 1, evictOldOn: false}, cancel1)
	require.True(t, ok)
	_, cancel2 := context.WithCancel(t.Context())
	_, ok2 := budget.acquire("/paprika.v1.PaprikaService/StreamFleetEvents", streamPoolPolicy{maxSlots: 1, evictOldOn: false}, cancel2)
	require.False(t, ok2)
	budget.release("/paprika.v1.PaprikaService/StreamFleetEvents", id1)
	id3, ok3 := budget.acquire("/paprika.v1.PaprikaService/StreamFleetEvents", streamPoolPolicy{maxSlots: 1, evictOldOn: false}, cancel2)
	require.True(t, ok3)
	budget.release("/paprika.v1.PaprikaService/StreamFleetEvents", id3)

	// WatchStream caps at 2 with latest-wins eviction of oldest stream.
	evicted := false
	w1, ok := budget.acquire("/paprika.stream.v1.StreamService/WatchStream", streamPoolPolicy{maxSlots: 2, evictOldOn: true}, func() { evicted = true })
	require.True(t, ok)
	w2, ok := budget.acquire("/paprika.stream.v1.StreamService/WatchStream", streamPoolPolicy{maxSlots: 2, evictOldOn: true}, func() {})
	require.True(t, ok)
	require.False(t, evicted)
	w3, ok := budget.acquire("/paprika.stream.v1.StreamService/WatchStream", streamPoolPolicy{maxSlots: 2, evictOldOn: true}, func() {})
	require.True(t, ok)
	require.True(t, evicted, "3rd WatchStream must evict oldest slot to stay within HTTP/1.1 budget")
	budget.release("/paprika.stream.v1.StreamService/WatchStream", w1)
	budget.release("/paprika.stream.v1.StreamService/WatchStream", w2)
	budget.release("/paprika.stream.v1.StreamService/WatchStream", w3)
}

func TestTelemetryMockCorrelatesWithSimState(t *testing.T) {
	t.Parallel()

	sim := newInitialSimState("http://127.0.0.1:3100", "/tmp/paprika-local/kubeconfig")
	srv, err := startLocalTelemetryServer(context.Background(), sim, http.NotFoundHandler())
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
