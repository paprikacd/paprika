package observabilitygateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
)

func TestCatalogHandlersConditionalETag(t *testing.T) {
	t.Parallel()
	mux, secret := newCatalogTestMux(t)
	token := catalogTestToken(t, secret, string(mcp.ScopeObserve))

	for _, path := range []string{"/observe/api/catalog", "/observe/api/catalog/prometheus"} {
		t.Run(path, func(t *testing.T) {
			first := doCatalogRequest(t, mux, http.MethodGet, path, token, "")
			require.Equal(t, http.StatusOK, first.Code)
			tag := first.Header().Get("ETag")
			require.NotEmpty(t, tag)
			require.NotEmpty(t, first.Body.Bytes())

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("If-None-Match", tag)
			notMod := httptest.NewRecorder()
			mux.ServeHTTP(notMod, req)
			require.Equal(t, http.StatusNotModified, notMod.Code)
			require.Equal(t, tag, notMod.Header().Get("ETag"))
			require.Empty(t, notMod.Body.Bytes())

			reqStale := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
			reqStale.Header.Set("Authorization", "Bearer "+token)
			reqStale.Header.Set("If-None-Match", `"stale"`)
			second := httptest.NewRecorder()
			mux.ServeHTTP(second, reqStale)
			require.Equal(t, http.StatusOK, second.Code)
			require.Equal(t, first.Body.Bytes(), second.Body.Bytes())
		})
	}
}

type stubListBackend struct {
	providers []ProviderInfo
}

func (s *stubListBackend) ListProviders(context.Context) ([]ProviderInfo, error) {
	return s.providers, nil
}

func (s *stubListBackend) Query(context.Context, string, connector.QueryRequest) (*connector.QueryResult, error) {
	return nil, nil
}

func (s *stubListBackend) Explore(context.Context, string, connector.ExploreRequest) (*connector.ExploreResult, error) {
	return nil, nil
}

type countingNamespaceAuthorizer struct {
	allowed map[string]bool
	calls   atomic.Int64
}

func (c *countingNamespaceAuthorizer) Authorize(_ context.Context, _ *auth.Principal, _ auth.Action, _ auth.Resource, namespace, _ string) error {
	c.calls.Add(1)
	if c.allowed[namespace] {
		return nil
	}
	return errors.New("forbidden")
}

func (c *countingNamespaceAuthorizer) AuthorizedProjects(context.Context, *auth.Principal, auth.Action, auth.Resource, []auth.ProjectRef) ([]auth.ProjectRef, error) {
	return nil, nil
}

func TestAuthorizedBackendListProvidersDeduplicatesNamespaceAuthz(t *testing.T) {
	t.Parallel()
	authorizer := &countingNamespaceAuthorizer{
		allowed: map[string]bool{"prod": true, "restricted": false},
	}
	backend := &authorizedBackend{
		backend: &stubListBackend{
			providers: []ProviderInfo{
				{Name: "prod/prom-1"},
				{Name: "prod/prom-2"},
				{Name: "prod/loki-1"},
				{Name: "prod/tempo-1"},
				{Name: "prod/app-only-1"},
				{Name: "restricted/prom-1"},
				{Name: "restricted/loki-1"},
				{Name: "restricted/tempo-1"},
				{Name: "invalid-name"},
			},
		},
		authorizer: authorizer,
		appOnly:    []string{"prod/app-only-1"},
	}
	ctx := auth.WithPrincipal(t.Context(), &auth.Principal{Subject: "alice"})
	visible, err := backend.ListProviders(ctx)
	require.NoError(t, err)
	require.Len(t, visible, 4)
	require.Equal(t, int64(2), authorizer.calls.Load(), "Authorize should be called once per distinct namespace, not once per provider")
}

func BenchmarkCatalogHandlers(b *testing.B) {
	mux := http.NewServeMux()
	mux.Handle("GET /observe/api/catalog", CatalogHandler())
	mux.Handle("GET /observe/api/catalog/{type}", CatalogTypeHandler())

	for _, tc := range []struct {
		name string
		path string
	}{
		{"catalog_list", "/observe/api/catalog"},
		{"catalog_type_prometheus", "/observe/api/catalog/prometheus"},
	} {
		warm := httptest.NewRequestWithContext(context.Background(), http.MethodGet, tc.path, http.NoBody)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, warm)
		if rec.Code != http.StatusOK {
			b.Fatalf("warm %s failed: %d", tc.path, rec.Code)
		}
		tag := rec.Header().Get("ETag")

		b.Run(tc.name+"_200", func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, tc.path, http.NoBody)
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, req)
				if w.Code != http.StatusOK {
					b.Fatalf("unexpected status %d", w.Code)
				}
			}
		})

		b.Run(tc.name+"_304", func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, tc.path, http.NoBody)
				req.Header.Set("If-None-Match", tag)
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, req)
				if w.Code != http.StatusNotModified {
					b.Fatalf("unexpected status %d", w.Code)
				}
			}
		})
	}
}
