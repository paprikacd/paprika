package insights

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAuthoringSchemaAndStartersConditionalETag(t *testing.T) {
	t.Parallel()
	s, _ := testService(t)
	h := s.Handler()

	for _, path := range []string{
		"/api/schemas/dashboard",
		"/api/schemas/widget",
		"/api/schemas/saved_query",
		"/api/schemas/plugin",
		"/api/starters",
	} {
		t.Run(path, func(t *testing.T) {
			first := request(t, h, http.MethodGet, path, nil, nil)
			require.Equal(t, http.StatusOK, first.Code, first.Body.String())
			tag := first.Header().Get("ETag")
			require.NotEmpty(t, tag)
			require.NotEmpty(t, first.Body.Bytes())

			// Matching If-None-Match returns 304 with no body.
			notMod := request(t, h, http.MethodGet, path, nil, map[string]string{
				"If-None-Match": tag,
			})
			require.Equal(t, http.StatusNotModified, notMod.Code)
			require.Equal(t, tag, notMod.Header().Get("ETag"))
			require.Empty(t, notMod.Body.Bytes())

			// Mismatched If-None-Match returns full 200 payload with identical ETag.
			second := request(t, h, http.MethodGet, path, nil, map[string]string{
				"If-None-Match": `"stale-etag"`,
			})
			require.Equal(t, http.StatusOK, second.Code)
			require.Equal(t, tag, second.Header().Get("ETag"))
			require.Equal(t, first.Body.Bytes(), second.Body.Bytes())
		})
	}
}

func benchInsightsHandler(b *testing.B) http.Handler {
	b.Helper()
	store, err := OpenStore(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	s, err := NewServer(Config{Token: testToken}, store)
	if err != nil {
		b.Fatal(err)
	}
	return s.Handler()
}

func benchmarkCachedGET(b *testing.B, path string) {
	b.Helper()
	h := benchInsightsHandler(b)

	warmReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, http.NoBody)
	warmReq.Header.Set("Authorization", "Bearer "+testToken)
	warmRec := httptest.NewRecorder()
	h.ServeHTTP(warmRec, warmReq)
	if warmRec.Code != http.StatusOK {
		b.Fatalf("warm %s failed: %d", path, warmRec.Code)
	}
	tag := warmRec.Header().Get("ETag")

	b.Run("200_cached", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, http.NoBody)
			req.Header.Set("Authorization", "Bearer "+testToken)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("unexpected status %d", rec.Code)
			}
		}
	})

	b.Run("304_not_modified", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, http.NoBody)
			req.Header.Set("Authorization", "Bearer "+testToken)
			req.Header.Set("If-None-Match", tag)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotModified {
				b.Fatalf("unexpected status %d", rec.Code)
			}
		}
	})
}

func BenchmarkGetAuthoringSchema(b *testing.B) {
	benchmarkCachedGET(b, "/api/schemas/dashboard")
}

func BenchmarkListStarters(b *testing.B) {
	benchmarkCachedGET(b, "/api/starters")
}
