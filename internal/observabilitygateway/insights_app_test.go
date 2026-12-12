package observabilitygateway_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/cache"
	observe "github.com/benebsworth/paprika/internal/observabilitygateway"
)

func TestObserveDashboardAppResourceAndToolMeta(t *testing.T) {
	h := newAuthoringHarness(t)
	secret := []byte(rand.Text())
	memCache, err := cache.New(t.Context(), cache.Config{Backend: cache.BackendMemory})
	require.NoError(t, err)
	t.Cleanup(func() { _ = memCache.Close() })
	authenticator, err := auth.NewSelfSignedAuthenticatorForAudience(secret, mcp.ObservabilityTokenAudience, "https://paprika.example.test")
	require.NoError(t, err)
	srv, err := mcp.NewServer(mcp.ServerConfig{
		Registry:                h.registry,
		Authenticator:           authenticator,
		Cache:                   memCache,
		Secret:                  secret,
		PublicURL:               "https://paprika.example.test",
		ClientID:                "test-client",
		RedirectURIs:            []string{"http://localhost:8791/callback"},
		RoutePrefix:             "/observe",
		ProtocolPath:            "/observe/mcp",
		Audience:                mcp.ObservabilityTokenAudience,
		SupportedScopes:         []mcp.Scope{mcp.ScopeObserve, mcp.ScopeInsightsWrite},
		DisableConsoleResources: true,
		RegisterResources:       observe.RegisterInsightsAppResources,
	})
	require.NoError(t, err)

	mint := func(scopes ...mcp.Scope) string {
		raw := make([]string, len(scopes))
		for i, s := range scopes {
			raw[i] = string(s)
		}
		tok, tokErr := auth.IssueTokenWithOptions(auth.TokenOptions{
			Subject: "human", Groups: []string{"readers"}, Audience: mcp.ObservabilityTokenAudience,
			Issuer: "https://paprika.example.test", TTL: time.Minute, Secret: secret, Scope: strings.Join(raw, " "),
		})
		require.NoError(t, tokErr)
		return tok
	}
	post := func(body, token string) []byte {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/observe/mcp", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return rec.Body.Bytes()
	}

	observeToken := mint(mcp.ScopeObserve)

	// 1. tools/list advertises _meta.ui.resourceUri on query_dashboard
	toolsBody := post(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, observeToken)
	require.Contains(t, string(toolsBody), `"ui://paprika/dashboard"`)

	// 2. resources/list exposes ui://paprika/dashboard
	resListBody := post(`{"jsonrpc":"2.0","id":2,"method":"resources/list","params":{}}`, observeToken)
	require.Contains(t, string(resListBody), `"ui://paprika/dashboard"`)
	require.Contains(t, string(resListBody), `"text/html;profile=mcp-app"`)

	// 3. resources/read returns embedded HTML for paprika:observe
	readBody := post(`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"ui://paprika/dashboard"}}`, observeToken)
	var readResp struct {
		Result struct {
			Contents []struct {
				URI      string `json:"uri"`
				MIMEType string `json:"mimeType"`
				Text     string `json:"text"`
			} `json:"contents"`
		} `json:"result"`
		Error json.RawMessage `json:"error"`
	}
	require.NoError(t, json.Unmarshal(readBody, &readResp))
	require.Empty(t, readResp.Error)
	require.Len(t, readResp.Result.Contents, 1)
	require.Equal(t, "ui://paprika/dashboard", readResp.Result.Contents[0].URI)
	require.Contains(t, readResp.Result.Contents[0].Text, "Paprika Insights")
	require.Contains(t, readResp.Result.Contents[0].Text, "ui/notifications/tool-result")

	// 4. resources/read denies principals without paprika:observe
	writeOnlyToken := mint(mcp.ScopeInsightsWrite)
	deniedBody := post(`{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"ui://paprika/dashboard"}}`, writeOnlyToken)
	require.Contains(t, string(deniedBody), `-32001`)
}
