package apiserver

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/insights"
)

func TestInsightsProxyGzipPassthroughAndIdentityPinning(t *testing.T) {
	t.Parallel()
	const serviceToken = "service-token-with-at-least-32-characters"
	store, err := insights.OpenStore(t.TempDir())
	require.NoError(t, err)
	service, err := insights.NewServer(insights.Config{Token: serviceToken}, store)
	require.NoError(t, err)

	var mu sync.Mutex
	var upstreamEncodings []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		upstreamEncodings = append(upstreamEncodings, r.Header.Get("Accept-Encoding"))
		mu.Unlock()
		service.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)

	cfg := insightsAuthConfig("read")
	h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, serviceToken)
	require.NoError(t, err)
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{
		Subject: "reader", Email: "reader@example.test", Name: "Reader",
		Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience,
	})
	require.NoError(t, err)

	// Client advertising gzip receives compressed payload straight through from Insights.
	gzReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/insights/schemas/dashboard", http.NoBody)
	gzReq.Header.Set("Authorization", "Bearer "+token)
	gzReq.Header.Set("Accept-Encoding", "br, gzip, deflate")
	gzRec := httptest.NewRecorder()
	h.ServeHTTP(gzRec, gzReq)
	require.Equal(t, http.StatusOK, gzRec.Code)
	require.Equal(t, "gzip", gzRec.Header().Get("Content-Encoding"))
	gr, err := gzip.NewReader(gzRec.Body)
	require.NoError(t, err)
	decoded, err := io.ReadAll(gr)
	require.NoError(t, err)
	require.NoError(t, gr.Close())
	var schema map[string]any
	require.NoError(t, json.Unmarshal(decoded, &schema))
	require.Equal(t, "dashboard", schema["kind"])

	// Client omitting Accept-Encoding (or rejecting gzip with q=0) pins identity upstream and gets plain JSON.
	for _, ae := range []string{"", "gzip;q=0"} {
		plainReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/insights/schemas/dashboard", http.NoBody)
		plainReq.Header.Set("Authorization", "Bearer "+token)
		if ae != "" {
			plainReq.Header.Set("Accept-Encoding", ae)
		}
		plainRec := httptest.NewRecorder()
		h.ServeHTTP(plainRec, plainReq)
		require.Equal(t, http.StatusOK, plainRec.Code)
		require.Empty(t, plainRec.Header().Get("Content-Encoding"))
		require.NoError(t, json.Unmarshal(plainRec.Body.Bytes(), &schema))
		require.Equal(t, "dashboard", schema["kind"])
	}

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{"gzip", "identity", "identity"}, upstreamEncodings)
}

func TestInsightsProxyDelegatedObserveTokenCache(t *testing.T) {
	t.Parallel()
	const serviceToken = "service-token-with-at-least-32-characters"
	const issuer = "https://paprika.example.test"

	var mu sync.Mutex
	var seen []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("X-Paprika-Observe-Token"))
		mu.Unlock()
		_, _ = io.WriteString(w, `{"providers":[]}`)
	}))
	t.Cleanup(upstream.Close)

	cfg := insightsAuthConfig("read")
	h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, serviceToken, InsightsProxyOptions{ObservabilityIssuer: issuer})
	require.NoError(t, err)

	tokA, err := auth.IssueTokenWithOptions(auth.TokenOptions{
		Subject: "reader", Email: "reader@example.test", Groups: []string{"ops"},
		Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience,
	})
	require.NoError(t, err)
	tokB, err := auth.IssueTokenWithOptions(auth.TokenOptions{
		Subject: "reader", Email: "reader@example.test", Groups: []string{"finance"},
		Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience,
	})
	require.NoError(t, err)

	for _, bearer := range []string{tokA, tokA, tokB} {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/insights/providers", http.NoBody)
		req.Header.Set("Authorization", "Bearer "+bearer)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
	}

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, seen, 3)
	require.NotEmpty(t, seen[0])
	require.Equal(t, seen[0], seen[1], "repeat requests for the same identity should reuse the delegated token")
	require.NotEqual(t, seen[0], seen[2], "distinct groups must never share a delegated token")
}

func BenchmarkObserveTokenCacheParallel(b *testing.B) {
	var cache observeTokenCache
	secret := []byte("bench-token-signing-secret-32bytes")
	issuer := "https://paprika.example.test"
	p := &auth.Principal{
		Subject:       "bench-user",
		Email:         "bench@example.test",
		EmailVerified: true,
		Name:          "Bench User",
		Groups:        []string{"ops", "platform"},
		Agent:         "ui",
	}
	mint := func() (string, error) {
		return auth.IssueTokenWithOptions(auth.TokenOptions{
			Subject: p.Subject, Email: p.Email, Name: p.Name, EmailVerified: p.EmailVerified,
			Groups: append([]string{}, p.Groups...), Agent: p.Agent,
			Audience: "paprika-observability", Issuer: issuer, Scope: "paprika:observe",
			TTL: insightsObserveTokenTTL, Secret: secret,
		})
	}
	if _, err := cache.getOrMint(secret, issuer, p, mint); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			tok, err := cache.getOrMint(secret, issuer, p, mint)
			if err != nil || tok == "" {
				b.Fatalf("getOrMint failed: %v", err)
			}
		}
	})
}
