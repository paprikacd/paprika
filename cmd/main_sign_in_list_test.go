package main

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/cache"
	"github.com/benebsworth/paprika/internal/observabilitygateway"
)

// Every way a sign-in turns into access must ask the sign-in list, for tokens
// and agents from before the list too. This builds the servers the way the
// binary does, from its settings.
func TestSignInListHoldsOnEverySurface(t *testing.T) {
	const issuer = "https://paprika.example"
	hash, err := bcrypt.GenerateFromPassword([]byte("password"), bcrypt.MinCost)
	require.NoError(t, err)
	cfg := &cliConfig{ //nolint:gosec // Made up for this test.
		AuthEnabled: true, AuthTokenSecret: "sign-in-list-test-secret", AuthBasicUsername: "admin", AuthBasicPasswordHash: string(hash),
		AuthAllowedSubjects: `["user:sam@example.com"]`, AuthAuthorizationOwners: `["user:owner@example.com"]`,
		AuthRBACRules: `[{"subjects":["*"],"actions":["*"],"resources":["*"],"namespaces":["*"]}]`,
		MCPEnabled:    true, MCPPublicURL: issuer, MCPOAuthClientID: "client", MCPOAuthRedirectURIs: []string{"http://localhost:1/callback"},
		MCPAccessTokenTTL: time.Hour, MCPRefreshTokenTTL: time.Hour,
	}
	authCfg, err := authConfigFrom(cfg)
	require.NoError(t, err)
	stores := map[string]*cache.Cache{}
	for _, surface := range []string{"", "/observe"} {
		stores[surface], err = cache.New(t.Context(), cache.Config{Backend: cache.BackendMemory})
		require.NoError(t, err)
	}
	kube := fake.NewClientBuilder().WithScheme(newScheme()).Build()

	mux := http.NewServeMux()
	console, err := auth.HTTPMiddleware(t.Context(), authCfg, kube, func(*http.Request) (auth.Action, auth.Resource) {
		return auth.ActionRead, auth.ResourceApplications
	})
	require.NoError(t, err)
	mux.Handle("/console", console(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })))
	handlers, err := buildMCPHandlers(t.Context(), cfg, http.NewServeMux(), authCfg, stores[""], nil, nil)
	require.NoError(t, err)
	for _, register := range handlers {
		register(mux)
	}
	srv, authenticator, usage, backend, err := buildObservabilityServer(t.Context(), cfg, authCfg, kube, stores["/observe"], observabilitygateway.DefaultBudgetConfig())
	require.NoError(t, err)
	mux.Handle("/observe/", buildObservabilityMux(srv, authenticator, issuer, usage, backend))

	send := func(method, path, contentType, body, bearer string) *httptest.ResponseRecorder {
		request := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", contentType)
		request.Header.Set("Accept", "application/json, text/event-stream")
		if bearer != "" {
			request.Header.Set("Authorization", "Bearer "+bearer)
		}
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, request)
		return recorder
	}
	const listTools = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	type person struct{ subject, email string }
	surfaces := map[string]struct {
		audience string
		try      func(bearer string) int
	}{
		"console":         {auth.ConsoleAPIAudience, func(b string) int { return send(http.MethodGet, "/console", "", "", b).Code }},
		"agent consent":   {auth.ConsoleAPIAudience, func(b string) int { return send(http.MethodGet, "/mcp/agents", "", "", b).Code }},
		"observe consent": {auth.ConsoleAPIAudience, func(b string) int { return send(http.MethodGet, "/observe/agents", "", "", b).Code }},
		"agent":           {mcp.MCPTokenAudience, func(b string) int { return send(http.MethodPost, "/mcp", "application/json", listTools, b).Code }},
		"observe agent": {mcp.ObservabilityTokenAudience, func(b string) int {
			return send(http.MethodPost, "/observe/mcp", "application/json", listTools, b).Code
		}},
		"observe data":      {mcp.ObservabilityTokenAudience, func(b string) int { return send(http.MethodGet, "/observe/api/usage", "", "", b).Code }},
		"observe providers": {mcp.ObservabilityTokenAudience, func(b string) int { return send(http.MethodGet, "/observe/api/providers", "", "", b).Code }},
	}
	token := func(who person, audience string) string {
		issued, err := auth.IssueTokenWithOptions(auth.TokenOptions{
			Subject: who.subject, Email: who.email, EmailVerified: true, Audience: audience, Issuer: issuer,
			Scope: string(mcp.ScopeRead) + " " + string(mcp.ScopeObserve), TTL: time.Hour, Secret: authCfg.TokenSecret,
		})
		require.NoError(t, err)
		return issued
	}
	renew := func(surface, audience string, who person) int {
		grant, err := json.Marshal(map[string]any{
			"aud": audience, "client_id": "client", "sub": who.subject, "email": who.email, "email_verified": true,
			"groups": []string{}, "groups_as_of": time.Now().Unix(), "scope": string(mcp.ScopeObserve),
		})
		require.NoError(t, err)
		require.NoError(t, stores[surface].Set(t.Context(), "mcp:refresh:"+who.subject, grant, time.Hour))
		form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {who.subject}, "client_id": {"client"}}
		path := "/mcp/token"
		if surface != "" {
			path = surface + "/token"
		}
		return send(http.MethodPost, path, "application/x-www-form-urlencoded", form.Encode(), "").Code
	}

	for name, tt := range map[string]struct {
		who     person
		allowed bool
	}{
		"stranger":      {person{"9", "stranger@example.com"}, false},
		"listed":        {person{"1", "sam@example.com"}, true},
		"owner":         {person{"2", "owner@example.com"}, true},
		"password user": {person{"admin", "admin@paprika.cd"}, true},
	} {
		for surface, s := range surfaces {
			code := s.try(token(tt.who, s.audience))
			if tt.allowed {
				assert.Equal(t, http.StatusOK, code, "%s on %s", name, surface)
			} else {
				assert.Equal(t, http.StatusUnauthorized, code, "%s on %s", name, surface)
			}
		}
		for surface, audience := range map[string]string{"": mcp.MCPTokenAudience, "/observe": mcp.ObservabilityTokenAudience} {
			want := http.StatusBadRequest
			if tt.allowed {
				want = http.StatusOK
			}
			assert.Equal(t, want, renew(surface, audience, tt.who), "%s renewing on %q", name, surface)
		}
	}
	// The API server reads the gateway as itself, for whoever asked it, but that
	// name opens nothing else.
	server := person{subject: auth.APIServerSubject}
	assert.Equal(t, http.StatusOK, surfaces["observe data"].try(token(server, mcp.ObservabilityTokenAudience)))
	assert.Equal(t, http.StatusUnauthorized, surfaces["agent"].try(token(server, mcp.MCPTokenAudience)))
	assert.Equal(t, http.StatusUnauthorized, surfaces["console"].try(token(server, auth.ConsoleAPIAudience)))
}

func TestAuthConfigReadsTheSignInList(t *testing.T) {
	t.Parallel()
	read := func(allowed string) (auth.Config, error) {
		return authConfigFrom(&cliConfig{AuthEnabled: true, AuthAllowedSubjects: allowed, AuthAuthorizationOwners: `["group:platform"]`})
	}
	for _, none := range []string{"", "[]"} {
		cfg, err := read(none)
		require.NoError(t, err)
		require.NoError(t, cfg.SignIns().Check(&auth.Principal{Subject: "anyone"}), "without a list everyone gets in, as before")
	}
	cfg, err := read(`["user:sam@example.com"]`)
	require.NoError(t, err)
	require.ErrorIs(t, cfg.SignIns().Check(&auth.Principal{Subject: "anyone"}), auth.ErrNotOnSignInList)
	require.NoError(t, cfg.SignIns().Check(&auth.Principal{Subject: "9", Groups: []string{"platform"}}))
	for _, broken := range []string{"user:sam@example.com", `["sam@example.com"]`, `["*"]`, `{}`} {
		_, err := read(broken)
		require.Error(t, err, broken)
	}
}

// The provider vouches for everyone it knows, so both places that take its
// word have to ask the list.
func TestSignInListHoldsForTheProvider(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	provider := &oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: key.Public(), KeyID: "key", Algorithm: oidc.RS256}}}
	server := httptest.NewServer(provider)
	t.Cleanup(server.Close)
	provider.SetIssuer(server.URL)
	cfg, err := authConfigFrom(&cliConfig{
		AuthEnabled: true, AuthOIDCIssuerURL: server.URL, AuthOIDCClientID: "paprika", AuthAllowedSubjects: `["user:sam@example.com"]`,
	})
	require.NoError(t, err)
	login, err := buildConsoleOIDCAuthenticator(t.Context(), cfg)
	require.NoError(t, err)
	api, err := auth.BuildAuthenticator(t.Context(), cfg)
	require.NoError(t, err)

	for email, allowed := range map[string]bool{"sam@example.com": true, "stranger@example.com": false} {
		claims, err := json.Marshal(map[string]any{
			"iss": server.URL, "aud": "paprika", "sub": email, "email": email, "email_verified": true, "exp": time.Now().Add(time.Hour).Unix(),
		})
		require.NoError(t, err)
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
		request.Header.Set("Authorization", "Bearer "+oidctest.SignIDToken(key, "key", oidc.RS256, string(claims)))
		for name, authenticator := range map[string]auth.Authenticator{"sign-in": login, "API": api} {
			_, err := authenticator.Authenticate(auth.WithRequest(t.Context(), request))
			if allowed {
				require.NoError(t, err, "%s for %s", name, email)
			} else {
				require.ErrorIs(t, err, auth.ErrNotOnSignInList, "%s for %s", name, email)
			}
		}
	}
}
