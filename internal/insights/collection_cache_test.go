package insights

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCollectionBodyCacheInvalidatesOnWriteAndIsolatesVariants(t *testing.T) {
	t.Parallel()
	s, _ := testService(t, ProviderConfig{ID: "prometheus", Name: "Metrics", Type: "prometheus", URL: "https://metrics.example.test"})
	h := s.Handler()

	put := request(t, h, http.MethodPut, "/api/dashboards/demo", dashboard("demo", "First Title"), map[string]string{"If-None-Match": "*"})
	require.Equal(t, http.StatusOK, put.Code)

	full1 := request(t, h, http.MethodGet, "/api/dashboards", nil, nil)
	require.Equal(t, http.StatusOK, full1.Code)
	full2 := request(t, h, http.MethodGet, "/api/dashboards", nil, nil)
	require.Equal(t, http.StatusOK, full2.Code)
	require.Equal(t, full1.Header().Get("ETag"), full2.Header().Get("ETag"))
	require.Equal(t, full1.Body.Bytes(), full2.Body.Bytes())

	summary := request(t, h, http.MethodGet, "/api/dashboards?summary=true", nil, nil)
	require.Equal(t, http.StatusOK, summary.Code)
	require.NotEqual(t, full1.Header().Get("ETag"), summary.Header().Get("ETag"))
	require.NotContains(t, summary.Body.String(), `"widgets"`)

	// Updating the dashboard advances generation and serves fresh content immediately.
	upd := request(t, h, http.MethodPut, "/api/dashboards/demo", dashboard("demo", "Updated Title"), map[string]string{"If-Match": put.Header().Get("ETag")})
	require.Equal(t, http.StatusOK, upd.Code)
	full3 := request(t, h, http.MethodGet, "/api/dashboards", nil, nil)
	require.Equal(t, http.StatusOK, full3.Code)
	require.NotEqual(t, full1.Header().Get("ETag"), full3.Header().Get("ETag"))
	require.Contains(t, full3.Body.String(), "Updated Title")

	// Saved queries cache and invalidate identically.
	sq1 := []byte(`{"schemaVersion":1,"id":"sq-1","name":"Latency","providerId":"prometheus","kind":"metrics","query":"up"}`)
	putSQ := request(t, h, http.MethodPut, "/api/saved-queries/sq-1", sq1, map[string]string{"If-None-Match": "*"})
	require.Equal(t, http.StatusOK, putSQ.Code)

	listSQ1 := request(t, h, http.MethodGet, "/api/saved-queries?summary=true", nil, nil)
	require.Equal(t, http.StatusOK, listSQ1.Code)
	listSQ2 := request(t, h, http.MethodGet, "/api/saved-queries?summary=true", nil, nil)
	require.Equal(t, http.StatusOK, listSQ2.Code)
	require.Equal(t, listSQ1.Body.Bytes(), listSQ2.Body.Bytes())

	sq2 := []byte(`{"schemaVersion":1,"id":"sq-2","name":"Errors","providerId":"prometheus","kind":"metrics","query":"rate(http_errors_total[5m])"}`)
	putSQ2 := request(t, h, http.MethodPut, "/api/saved-queries/sq-2", sq2, map[string]string{"If-None-Match": "*"})
	require.Equal(t, http.StatusOK, putSQ2.Code)

	listSQ3 := request(t, h, http.MethodGet, "/api/saved-queries?summary=true", nil, nil)
	require.Equal(t, http.StatusOK, listSQ3.Code)
	require.Contains(t, listSQ3.Body.String(), "Errors")
}

func BenchmarkListDashboardsAndSavedQueries(b *testing.B) {
	store, err := OpenStore(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	s, err := NewServer(Config{
		Token: testToken,
		Providers: []ProviderConfig{
			{ID: "prometheus", Name: "Metrics", Type: "prometheus", URL: "https://metrics.example.test"},
		},
	}, store)
	if err != nil {
		b.Fatal(err)
	}
	for i := range 25 {
		id := fmt.Sprintf("dash-%02d", i)
		if _, err := store.Put(id, dashboard(id, fmt.Sprintf("Dashboard %d", i)), "", "*"); err != nil {
			b.Fatal(err)
		}
	}
	for i := range 50 {
		id := fmt.Sprintf("query-%02d", i)
		doc := fmt.Appendf(nil, `{"schemaVersion":1,"id":%q,"name":"Query %d","providerId":"prometheus","kind":"metrics","query":"sum(rate(http_requests_total[5m]))"}`, id, i)
		if _, err := s.savedQueries.put(id, doc, "", "*"); err != nil {
			b.Fatal(err)
		}
	}
	h := s.Handler()

	for _, tc := range []struct {
		name string
		path string
	}{
		{"dashboards_summary", "/api/dashboards?summary=true"},
		{"saved_queries_summary", "/api/saved-queries?summary=true"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			// Warm collection cache.
			warm := httptest.NewRequestWithContext(context.Background(), http.MethodGet, tc.path, http.NoBody)
			warm.Header.Set("Authorization", "Bearer "+testToken)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, warm)
			if rec.Code != http.StatusOK {
				b.Fatalf("warm %s failed: %d", tc.path, rec.Code)
			}

			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, tc.path, http.NoBody)
				req.Header.Set("Authorization", "Bearer "+testToken)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if w.Code != http.StatusOK {
					b.Fatalf("unexpected status %d", w.Code)
				}
			}
		})
	}
}
