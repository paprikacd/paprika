package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/cache"
)

func TestProtectedResourceMetadata(t *testing.T) {
	mux := http.NewServeMux()
	newTestServer(t).RegisterOAuthRoutes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/.well-known/oauth-protected-resource", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	//nolint:tagliatelle // matches the snake_case wire format oauth.go emits.
	var meta struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ScopesSupported      []string `json:"scopes_supported"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &meta))
	assert.NotEmpty(t, meta.AuthorizationServers)
	assert.ElementsMatch(t, []string{"paprika:read", "paprika:write"}, meta.ScopesSupported)
}

func TestAuthorizationServerMetadata(t *testing.T) {
	mux := http.NewServeMux()
	newTestServer(t).RegisterOAuthRoutes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/.well-known/oauth-authorization-server", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	//nolint:tagliatelle // matches the snake_case wire format oauth.go emits.
	var meta struct {
		Issuer                 string   `json:"issuer"`
		AuthorizationEndpoint  string   `json:"authorization_endpoint"`
		TokenEndpoint          string   `json:"token_endpoint"`
		GrantTypesSupported    []string `json:"grant_types_supported"`
		ResponseTypesSupported []string `json:"response_types_supported"`
		CodeChallengeMethods   []string `json:"code_challenge_methods_supported"`
		ScopesSupported        []string `json:"scopes_supported"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &meta))
	assert.NotEmpty(t, meta.Issuer)
	assert.NotEmpty(t, meta.AuthorizationEndpoint)
	assert.NotEmpty(t, meta.TokenEndpoint)
	assert.ElementsMatch(t, []string{"authorization_code", "refresh_token"}, meta.GrantTypesSupported)
	assert.Contains(t, meta.ResponseTypesSupported, "code")
	assert.Contains(t, meta.CodeChallengeMethods, "S256")
	assert.ElementsMatch(t, []string{"paprika:read", "paprika:write"}, meta.ScopesSupported)
}

func TestAuthorizeRejectsUnregisteredRedirectURI(t *testing.T) {
	srv := newTestServerWithRedirects(t, []string{"https://claude.ai/api/mcp/auth_callback"})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerWithScopeFor(t, "test-user", ScopeRead)

	for _, redirect := range []string{
		"https://evil.example/callback",
		"https://claude.ai/api/mcp/auth_callback/../../evil",
		"https://claude.ai.evil.example/api/mcp/auth_callback",
		"https://claude.ai/api/mcp/auth_callback?x=1",
	} {
		t.Run(redirect, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
				"/mcp/authorize?client_id=test&response_type=code"+
					"&code_challenge=abc&code_challenge_method=S256"+
					"&redirect_uri="+url.QueryEscape(redirect), nil)
			req.Header.Set("Authorization", "Bearer "+bearer)
			mux.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusBadRequest, rec.Code,
				"redirect_uri matching must be exact, never prefix or suffix")
			assert.NotContains(t, rec.Header().Get("Location"), "evil",
				"must never redirect to an unregistered URI")
		})
	}
}

func TestAuthorizeAcceptsExactRegisteredRedirectURI(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/mcp/authorize?client_id=test&response_type=code"+
			"&code_challenge=abc&code_challenge_method=S256"+
			"&redirect_uri="+url.QueryEscape(redirect), nil)
	mux.ServeHTTP(rec, req)

	assert.NotEqual(t, http.StatusBadRequest, rec.Code)
}

// TestAuthorizeUnauthenticatedRequestsAreIndistinguishable is the CF5 oracle
// test (task-15-report.md): handleAuthorize now authenticates before it
// validates anything else, so an unauthenticated caller gets an identical
// 401 response regardless of whether the redirect_uri it supplied is
// registered, unregistered, or missing entirely — closing the enumeration
// oracle a differently-shaped failure would otherwise provide.
func TestAuthorizeUnauthenticatedRequestsAreIndistinguishable(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	registered := httptest.NewRecorder()
	mux.ServeHTTP(registered, httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/mcp/authorize?client_id=test&response_type=code"+
			"&code_challenge=abc&code_challenge_method=S256"+
			"&redirect_uri="+url.QueryEscape(redirect), nil))

	unregistered := httptest.NewRecorder()
	mux.ServeHTTP(unregistered, httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/mcp/authorize?client_id=test&response_type=code"+
			"&code_challenge=abc&code_challenge_method=S256"+
			"&redirect_uri="+url.QueryEscape("https://evil.example/callback"), nil))

	require.Equal(t, http.StatusUnauthorized, registered.Code)
	require.Equal(t, http.StatusUnauthorized, unregistered.Code)
	assert.Equal(t, registered.Code, unregistered.Code)
	assert.Equal(t, registered.Body.String(), unregistered.Body.String(),
		"an unauthenticated caller must not be able to tell a registered redirect_uri from an unregistered one")
	assert.Equal(t, registered.Header().Get("WWW-Authenticate"), unregistered.Header().Get("WWW-Authenticate"))
}

// TestAuthorizeUnauthenticatedBrowserRequestsAreIndistinguishable is the
// Fix round 2, Finding 1 regression test. The JSON-path guarantee above
// (TestAuthorizeUnauthenticatedRequestsAreIndistinguishable) only ever
// exercised an unauthenticated caller with no "text/html" Accept header, so
// it gave false assurance: it never actually drove the browser
// (redirectToConsent) branch at all.
//
// An attacker does not need a victim's browser to exploit a differently
// shaped browser-path response: they can curl /mcp/authorize themselves,
// unauthenticated, with Accept: text/html, and directly compare a
// registered-pair response against a bad-redirect_uri or bad-client_id one.
// Before this fix, a registered pair got the full original query string
// forwarded to /mcp/consent while an invalid one got only
// "?error=invalid_request" — two distinguishable response shapes, i.e. an
// oracle over client_id/redirect_uri registration, reachable with zero
// authentication and no victim at all.
//
// The fix collapses every outcome — valid pair, bad redirect_uri, bad
// client_id, or no credential — into the exact same response shape: a 302 to
// the fixed /mcp/consent path carrying a single "rid" query parameter and
// nothing else. This test asserts that shape survives all four cases, and
// (per this fix's required TDD discipline) FAILS against the pre-fix code,
// which forwarded either the raw query or "error=invalid_request" instead.
func TestAuthorizeUnauthenticatedBrowserRequestsAreIndistinguishable(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	get := func(query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/mcp/authorize?"+query, nil)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		mux.ServeHTTP(rec, req)
		return rec
	}

	registeredQuery := "client_id=test&response_type=code&code_challenge=abc&code_challenge_method=S256" +
		"&redirect_uri=" + url.QueryEscape(redirect)
	badRedirectQuery := "client_id=test&response_type=code&code_challenge=abc&code_challenge_method=S256" +
		"&redirect_uri=" + url.QueryEscape("https://evil.example/callback")
	badClientQuery := "client_id=not-a-client&response_type=code&code_challenge=abc&code_challenge_method=S256" +
		"&redirect_uri=" + url.QueryEscape(redirect)

	cases := map[string]*httptest.ResponseRecorder{
		"registered":   get(registeredQuery),
		"bad_redirect": get(badRedirectQuery),
		"bad_client":   get(badClientQuery),
	}

	// Fix round 3, Finding 4: the loop below used to stop at "the set of query
	// keys is {rid}", which leaves open the possibility of a difference
	// elsewhere in the response — e.g. Content-Length or body bytes — that
	// would still make the cases distinguishable to a real HTTP client. A
	// reviewer confirmed by hand that Content-Length and (rid aside) the
	// response body are in fact byte-identical across all three cases; this
	// test now asserts that directly instead of merely trusting it. rid is
	// always randomToken()'s base64.RawURLEncoding of 32 bytes, a fixed 43
	// characters, so Content-Length is expected to match exactly, and the
	// body should match once each case's own rid is substituted out.
	var wantContentLength string
	var wantBodyTemplate string
	for name, rec := range cases {
		require.Equal(t, http.StatusFound, rec.Code, "case %s", name)
		loc, err := url.Parse(rec.Header().Get("Location"))
		require.NoError(t, err, "case %s", name)
		assert.Equal(t, "/mcp/consent", loc.Path, "case %s: path must be the fixed consent path", name)

		keys := make([]string, 0, len(loc.Query()))
		for k := range loc.Query() {
			keys = append(keys, k)
		}
		assert.Equal(t, []string{"rid"}, keys,
			"case %s: the only observable difference between outcomes must be the random rid value, "+
				"never which query keys are present", name)

		rid := loc.Query().Get("rid")
		require.NotEmpty(t, rid, "case %s", name)

		contentLength := rec.Header().Get("Content-Length")
		bodyTemplate := strings.Replace(rec.Body.String(), rid, "{rid}", 1)

		if wantContentLength == "" && wantBodyTemplate == "" {
			wantContentLength = contentLength
			wantBodyTemplate = bodyTemplate
			continue
		}
		assert.Equal(t, wantContentLength, contentLength,
			"case %s: Content-Length must be identical across all outcomes", name)
		assert.Equal(t, wantBodyTemplate, bodyTemplate,
			"case %s: response body must be identical (modulo the rid value) across all outcomes", name)
	}
}

// TestAuthorizeOverlengthStateIsRejectedIndistinguishablyAndNeverStashed is
// the Fix round 3, Finding 1 regression test. Before this fix,
// redirectToConsent copied an UNAUTHENTICATED caller's state and scope query
// params into the cache verbatim with no length cap at all: a reviewer's PoC
// GET with a 500,000-byte state produced a 500,155-byte cache entry. That
// cache also holds live authorization codes and refresh tokens, so under
// maxmemory+LRU this was an eviction primitive against real grants, and on
// the in-memory backend worse still — MemoryCache.Get never reaps an
// expired-but-unread entry, so an oversized one leaked permanently.
//
// The fix folds an over-length state (also scope, code_challenge, and
// code_challenge_method) into the SAME "invalid" branch a bad client_id or
// redirect_uri already takes, rather than rejecting it some other,
// observably-different way — reopening a new oracle bit here would undo Fix
// round 2's entire indistinguishability guarantee. This test asserts both
// required halves: (1) the response for an over-length state is byte-for-
// byte identical (mod rid) to a valid request's, exactly like
// TestAuthorizeUnauthenticatedBrowserRequestsAreIndistinguishable already
// requires of a bad client_id/redirect_uri, and (2) the resulting rid
// resolves, via the authenticated /mcp/authorize/pending lookup, to nothing
// at all — proving the oversized state was never stashed in the first place.
func TestAuthorizeOverlengthStateIsRejectedIndistinguishablyAndNeverStashed(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	get := func(query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/mcp/authorize?"+query, nil)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		mux.ServeHTTP(rec, req)
		return rec
	}

	baseQuery := "client_id=test&response_type=code&code_challenge=abc&code_challenge_method=S256" +
		"&redirect_uri=" + url.QueryEscape(redirect)

	// A generous, comfortably-valid state alongside the reviewer's PoC scale
	// of over-length state (well past maxAuthorizeStateLen).
	validRec := get(baseQuery + "&state=xyz")
	overlengthState := strings.Repeat("A", 500_000)
	overlengthRec := get(baseQuery + "&state=" + overlengthState)

	require.Equal(t, http.StatusFound, validRec.Code)
	require.Equal(t, http.StatusFound, overlengthRec.Code,
		"an over-length state must still produce a 302, indistinguishable from a valid request")

	validRid := ridFromLocation(t, validRec)
	overlengthRid := ridFromLocation(t, overlengthRec)
	assert.NotEqual(t, validRid, overlengthRid, "each redirect mints its own fresh rid")

	// Half 1: the responses must be byte-identical modulo the rid itself —
	// Content-Length included, since that is exactly what Finding 4 requires
	// this indistinguishability property to cover.
	assert.Equal(t, validRec.Header().Get("Content-Length"), overlengthRec.Header().Get("Content-Length"),
		"an over-length state must not change Content-Length versus a valid request")
	validBodyTemplate := strings.Replace(validRec.Body.String(), validRid, "{rid}", 1)
	overlengthBodyTemplate := strings.Replace(overlengthRec.Body.String(), overlengthRid, "{rid}", 1)
	assert.Equal(t, validBodyTemplate, overlengthBodyTemplate,
		"an over-length state must produce a body identical (modulo the rid value) to a valid request's")

	// Half 2: the oversized state must never have been stashed. Confirm via
	// the authenticated pending lookup that the rid minted for the
	// over-length request resolves to nothing valid at all (the same
	// zero-value fallback a bad client_id/redirect_uri takes) — not merely
	// that it doesn't come back with a huge state.
	bearer := consoleBearerFor(t, "console-user")

	validPending := getPendingAuthz(t, mux, validRid, bearer)
	require.Equal(t, http.StatusOK, validPending.Code, validPending.Body.String())
	var validBody pendingAuthzResponse
	require.NoError(t, json.Unmarshal(validPending.Body.Bytes(), &validBody))
	assert.Equal(t, redirect, validBody.RedirectURI, "the valid rid resolves to the original request")

	overlengthPending := getPendingAuthz(t, mux, overlengthRid, bearer)
	assert.Equal(t, http.StatusBadRequest, overlengthPending.Code,
		"an over-length state must never resolve to a valid pending request")
	var oerr oauthError
	require.NoError(t, json.Unmarshal(overlengthPending.Body.Bytes(), &oerr))
	assert.Equal(t, "invalid_request", oerr.Error)
}

// TestAuthorizeCompletesWithAValidBearerToken drives the authorization
// endpoint all the way to a redirect, using a valid Paprika bearer token —
// obtained, in production, only after the existing Google OIDC login — to
// stand in for an authenticated browser. It then exchanges the resulting
// code at /mcp/token and checks the minted access token carries the
// identity and scope the authorize request granted.
func TestAuthorizeCompletesWithAValidBearerToken(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerWithScopeFor(t, "test-user", ScopeRead)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/mcp/authorize?client_id=test&response_type=code"+
			"&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256"+
			"&redirect_uri="+url.QueryEscape(redirect)+"&state=xyz&scope=paprika:read", nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusFound, rec.Code)
	loc, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(loc.String(), redirect))
	assert.Equal(t, "xyz", loc.Query().Get("state"))
	code := loc.Query().Get("code")
	require.NotEmpty(t, code)

	tokenResp := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"code_verifier": {"dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"},
		"client_id":     {"test"},
	})
	require.Equal(t, http.StatusOK, tokenResp.Code, tokenResp.Body.String())

	//nolint:tagliatelle // matches the snake_case wire format oauth.go emits.
	var body struct {
		AccessToken string `json:"access_token"`
	}
	require.NoError(t, json.Unmarshal(tokenResp.Body.Bytes(), &body))

	mcpAuth := mustAudienceAuthenticator(t, testSecret, "paprika-mcp", testIssuer)
	p, err := mcpAuth.Authenticate(ctxWithBearer(body.AccessToken))
	require.NoError(t, err)
	assert.Equal(t, "test-user", p.Subject)
	assert.Equal(t, []string{"paprika:read"}, p.Scopes)
}

func TestAuthorizeRejectsWrongResponseType(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/mcp/authorize?client_id=test&response_type=token"+
			"&code_challenge=abc&code_challenge_method=S256"+
			"&redirect_uri="+url.QueryEscape(redirect), nil)
	req.Header.Set("Authorization", "Bearer "+consoleBearerWithScopeFor(t, "test-user", ScopeRead))
	mux.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestAuthorizeRejectsMissingPKCE(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/mcp/authorize?client_id=test&response_type=code"+
			"&redirect_uri="+url.QueryEscape(redirect), nil)
	req.Header.Set("Authorization", "Bearer "+consoleBearerWithScopeFor(t, "test-user", ScopeRead))
	mux.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestRefreshTokenRotatesAndRevokesPredecessor(t *testing.T) {
	srv, store := newTestServerWithCache(t)
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	first := seedRefreshToken(t, store, "user-1", "paprika:read")

	firstResp := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {first},
		"client_id":     {"test"},
	})
	require.Equal(t, http.StatusOK, firstResp.Code)

	//nolint:tagliatelle // matches the snake_case wire format oauth.go emits.
	var body struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
	}
	require.NoError(t, json.Unmarshal(firstResp.Body.Bytes(), &body))
	require.NotEmpty(t, body.AccessToken)
	require.NotEmpty(t, body.RefreshToken)
	assert.Equal(t, "Bearer", body.TokenType)
	assert.NotEqual(t, first, body.RefreshToken, "refresh tokens must rotate")

	replay := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {first},
		"client_id":     {"test"},
	})
	assert.Equal(t, http.StatusBadRequest, replay.Code,
		"a rotated refresh token must not work twice")
}

func TestRefreshPreservesConsentedAccountAndScopes(t *testing.T) {
	const redirect = "http://127.0.0.1:8791/callback"
	for _, scopes := range [][]string{{"paprika:read"}, {"paprika:read", "paprika:write"}} {
		t.Run(strings.Join(scopes, "+"), func(t *testing.T) {
			srv := newTestServerWithRedirects(t, []string{redirect})
			mux := http.NewServeMux()
			srv.RegisterOAuthRoutes(mux)

			consent := postJSON(t, mux, "/mcp/authorize/consent", consoleBearerFor(t, "profile-user"), consentRequest{
				ClientID: "test", RedirectURI: redirect, State: "profile-state",
				CodeChallenge: pkceChallengeForFix1, CodeChallengeMethod: "S256",
				Scopes: scopes, Decision: decisionApprove,
			})
			require.Equal(t, http.StatusOK, consent.Code, consent.Body.String())
			var handoff consentResponse
			require.NoError(t, json.Unmarshal(consent.Body.Bytes(), &handoff))
			dest, err := url.Parse(handoff.RedirectTo)
			require.NoError(t, err)
			require.NotEmpty(t, dest.Query().Get("code"))

			resp := postForm(t, mux, "/mcp/token", url.Values{
				"grant_type": {"authorization_code"}, "client_id": {"test"},
				"code": {dest.Query().Get("code")}, "redirect_uri": {redirect},
				"code_verifier": {pkceVerifierForFix1},
			})
			mcpAuth := mustAudienceAuthenticator(t, testSecret, MCPTokenAudience, testIssuer)
			for generation := range 3 {
				require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
				var pair tokenResponse
				require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &pair))
				require.NotEmpty(t, pair.RefreshToken)
				principal, authErr := mcpAuth.Authenticate(ctxWithBearer(pair.AccessToken))
				require.NoError(t, authErr)
				assert.Equal(t, "profile-user", principal.Subject)
				assert.Equal(t, "profile-user@example.com", principal.Email, "generation %d", generation)
				assert.Equal(t, "Test User", principal.Name, "generation %d", generation)
				assert.Equal(t, scopes, principal.Scopes)
				assert.Equal(t, strings.Join(scopes, " "), pair.Scope)
				if generation < 2 {
					resp = postForm(t, mux, "/mcp/token", url.Values{
						"grant_type": {"refresh_token"}, "client_id": {"test"},
						"refresh_token": {pair.RefreshToken},
						// Refresh inputs cannot replace verified display identity
						// or turn a read-only grant into a write grant.
						"email": {"different@example.com"}, "name": {"Different user"},
						"scope": {"paprika:read paprika:write"},
					})
				}
			}
		})
	}
}

func TestBoundRefreshRecordsKeepEmptyDisplayIdentity(t *testing.T) {
	srv, store := newTestServerWithCache(t)
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)
	// Bound records may omit optional display fields without inventing them.
	refresh := seedRefreshToken(t, store, "legacy-user", "paprika:read")
	mcpAuth := mustAudienceAuthenticator(t, testSecret, MCPTokenAudience, testIssuer)
	for range 2 {
		resp := postForm(t, mux, "/mcp/token", url.Values{
			"grant_type": {"refresh_token"}, "client_id": {"test"}, "refresh_token": {refresh},
			"email": {"invented@example.com"}, "name": {"Invented account"},
			"scope": {"paprika:read paprika:write"},
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		var pair tokenResponse
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &pair))
		principal, err := mcpAuth.Authenticate(ctxWithBearer(pair.AccessToken))
		require.NoError(t, err)
		assert.Equal(t, "legacy-user", principal.Subject)
		assert.Empty(t, principal.Email)
		assert.Empty(t, principal.Name)
		assert.Equal(t, []string{"paprika:read"}, principal.Scopes)
		assert.Equal(t, []string{"users"}, principal.Groups, "only legacy cached records retain the historical group default")
		require.NotEmpty(t, pair.RefreshToken)
		assert.NotEqual(t, refresh, pair.RefreshToken)
		refresh = pair.RefreshToken
	}
}

type nilGroupOAuthAuthenticator struct{}

func (nilGroupOAuthAuthenticator) Authenticate(context.Context) (*auth.Principal, error) {
	return &auth.Principal{Subject: "group-user", Email: "group-user@example.com", Name: "Group User", Scopes: []string{"paprika:observe"}}, nil
}

func TestObserveOAuthPreservesExactGroupsThroughCodeAndRefresh(t *testing.T) {
	for _, flow := range []string{"consent", "direct authorize"} {
		for _, tc := range []struct {
			name   string
			groups []string
		}{
			{"restricted groups", []string{"team-a-readers", "production-observers"}},
			{"explicit empty groups", []string{}},
			{"principal without groups", nil},
		} {
			t.Run(flow+"/"+tc.name, func(t *testing.T) {
				srv, mux, clientID, _ := newNativeOAuthContractServer(t)
				bearer, err := auth.IssueTokenWithOptions(auth.TokenOptions{
					Subject: "group-user", Email: "group-user@example.com", Name: "Group User", Groups: tc.groups,
					Audience: auth.ConsoleAPIAudience, Issuer: nativeContractOrigin, Scope: "paprika:observe", TTL: time.Hour, Secret: testSecret,
				})
				require.NoError(t, err)
				if tc.groups == nil {
					// OIDC principals can have no groups at all. A newly consented
					// grant must preserve that emptiness, never invent "users".
					srv.authorizeAuthenticator = nilGroupOAuthAuthenticator{}
				}
				var code string
				if flow == "consent" {
					code = nativeContractConsentCode(t, mux, clientID, bearer)
				} else {
					query := url.Values{"client_id": {clientID}, "redirect_uri": {nativeContractRedirect}, "response_type": {"code"},
						"code_challenge": {pkceChallengeForFix1}, "code_challenge_method": {"S256"}, "scope": {"paprika:observe"}}
					req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/observe/authorize?"+query.Encode(), nil)
					req.Header.Set("Authorization", "Bearer "+bearer)
					response := httptest.NewRecorder()
					mux.ServeHTTP(response, req)
					require.Equal(t, http.StatusFound, response.Code, response.Body.String())
					destination, parseErr := url.Parse(response.Header().Get("Location"))
					require.NoError(t, parseErr)
					code = destination.Query().Get("code")
					require.NotEmpty(t, code)
				}
				wantGroups := append([]string{}, tc.groups...)
				encoded, err := srv.cache.Get(t.Context(), authCodeKey(code))
				require.NoError(t, err)
				var codeRecord authCodeRecord
				require.NoError(t, json.Unmarshal(encoded, &codeRecord))
				assert.Equal(t, wantGroups, codeRecord.Groups, "the code cache must distinguish an explicit empty group set")
				response := postForm(t, mux, "/observe/token", url.Values{
					"grant_type": {"authorization_code"}, "client_id": {clientID}, "redirect_uri": {nativeContractRedirect},
					"code": {code}, "code_verifier": {pkceVerifierForFix1}, "groups": {"users admin"},
				})
				for generation := range 3 {
					require.Equal(t, http.StatusOK, response.Code, response.Body.String())
					var pair tokenResponse
					require.NoError(t, json.Unmarshal(response.Body.Bytes(), &pair))
					principal, authErr := srv.authenticator.Authenticate(ctxWithBearer(pair.AccessToken))
					require.NoError(t, authErr)
					assert.Equal(t, "group-user", principal.Subject)
					assert.Equal(t, "group-user@example.com", principal.Email)
					assert.Equal(t, "Group User", principal.Name)
					assert.Equal(t, []string{"paprika:observe"}, principal.Scopes)
					assert.Equal(t, wantGroups, principal.Groups, "generation %d", generation)
					encoded, err = srv.cache.Get(t.Context(), refreshKey(pair.RefreshToken))
					require.NoError(t, err)
					var refresh refreshRecord
					require.NoError(t, json.Unmarshal(encoded, &refresh))
					assert.Equal(t, wantGroups, refresh.Groups, "refresh cache generation %d", generation)
					if generation < 2 {
						response = postForm(t, mux, "/observe/token", url.Values{
							"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {pair.RefreshToken},
							"groups": {"users admin"}, "scope": {"paprika:read paprika:write"},
						})
					}
				}
			})
		}
	}
}

func TestIssuedAccessTokenCarriesMCPAudience(t *testing.T) {
	srv, store := newTestServerWithCache(t)
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	refresh := seedRefreshToken(t, store, "user-1", "paprika:read")
	resp := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
		"client_id":     {"test"},
	})
	require.Equal(t, http.StatusOK, resp.Code)

	//nolint:tagliatelle // matches the snake_case wire format oauth.go emits.
	var body struct {
		AccessToken string `json:"access_token"`
	}
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &body))

	// The MCP authenticator must accept it, and the console one must not.
	mcpAuth := mustAudienceAuthenticator(t, testSecret, "paprika-mcp", testIssuer)
	p, err := mcpAuth.Authenticate(ctxWithBearer(body.AccessToken))
	require.NoError(t, err)
	assert.Equal(t, "user-1", p.Subject)
	assert.Equal(t, []string{"paprika:read"}, p.Scopes)

	apiAuth := mustAudienceAuthenticator(t, testSecret, "paprika-api", testIssuer)
	_, err = apiAuth.Authenticate(ctxWithBearer(body.AccessToken))
	assert.Error(t, err, "an MCP token must not be replayable against the console API")
}

func TestTokenEndpointRejectsUnsupportedGrant(t *testing.T) {
	srv, _ := newTestServerWithCache(t)
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	resp := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type": {"password"},
		"username":   {"admin"},
		"password":   {"hunter2"},
		"client_id":  {"test"},
	})
	assert.Equal(t, http.StatusBadRequest, resp.Code,
		"only authorization_code and refresh_token are supported")
}

func TestTokenEndpointRejectsUnknownRefreshToken(t *testing.T) {
	srv, _ := newTestServerWithCache(t)
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	resp := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {"never-issued"},
		"client_id":     {"test"},
	})
	assert.Equal(t, http.StatusBadRequest, resp.Code)
}

// --- Fix round 1 fold-ins: Cache-Control/Pragma, code_verifier length ---

func TestTokenEndpointResponsesCarryNoStoreHeaders(t *testing.T) {
	srv, store := newTestServerWithCache(t)
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	// A successful response.
	refresh := seedRefreshToken(t, store, "user-1", "paprika:read")
	ok := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
		"client_id":     {"test"},
	})
	require.Equal(t, http.StatusOK, ok.Code)
	assert.Equal(t, "no-store", ok.Header().Get("Cache-Control"))
	assert.Equal(t, "no-cache", ok.Header().Get("Pragma"))

	// An error response.
	bad := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {"never-issued"},
		"client_id":     {"test"},
	})
	require.Equal(t, http.StatusBadRequest, bad.Code)
	assert.Equal(t, "no-store", bad.Header().Get("Cache-Control"))
	assert.Equal(t, "no-cache", bad.Header().Get("Pragma"))
}

func TestTokenEndpointRejectsShortCodeVerifier(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	code := seedAuthCode(t, srv.cache, authCodeRecord{
		Subject:       "user-1",
		Scope:         "paprika:read",
		RedirectURI:   redirect,
		CodeChallenge: pkceChallengeForFix1,
		ClientID:      "test",
	})

	resp := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"code_verifier": {"too-short"}, // well under 43 chars
		"client_id":     {"test"},
	})
	assert.Equal(t, http.StatusBadRequest, resp.Code,
		"code_verifier shorter than RFC 7636's 43-character floor must be rejected")
}

// --- Fix round 1, Finding 4: authorization code not bound to client_id ---

// seedAuthCode writes an authCodeRecord directly to store, the same way
// seedRefreshToken bypasses the full authorize round trip for refresh
// tokens. This is what lets TestTokenEndpointRejectsAuthCodeIssuedToADifferentClient
// construct a code whose recorded client_id differs from the one at
// exchange time — a scenario the single, globally-registered client_id this
// server currently enforces would otherwise make unreachable end to end
// (both the authorize and token endpoints already require client_id to
// equal the one static configured value), but that a future multi-client
// deployment could hit, and that RFC 6749 section 4.1.3 requires closed
// regardless.
func seedAuthCode(t *testing.T, store *cache.Cache, rec authCodeRecord) string {
	t.Helper()
	if rec.Audience == "" {
		rec.Audience = MCPTokenAudience
	}
	code := "code-" + rec.Subject
	payload, err := json.Marshal(rec)
	require.NoError(t, err)
	require.NoError(t, store.Set(context.Background(), authCodeKey(code), payload, authCodeTTL))
	return code
}

func TestTokenEndpointRejectsAuthCodeIssuedToADifferentClient(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	code := seedAuthCode(t, srv.cache, authCodeRecord{
		Subject:       "user-1",
		Scope:         "paprika:read",
		RedirectURI:   redirect,
		CodeChallenge: pkceChallengeForFix1,
		ClientID:      "a-different-client", // NOT srv.clientID ("test")
	})

	resp := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"code_verifier": {pkceVerifierForFix1},
		"client_id":     {"test"}, // the server's own, and only, registered client
	})

	assert.Equal(t, http.StatusBadRequest, resp.Code,
		"a code issued to a different client_id must not redeem for this one, body: %s", resp.Body.String())
}

// --- Fix round 1, Finding 2: non-atomic consume permits double-spend ---

// TestConcurrentRefreshTokenRedemptionOnlyOneSucceeds fires N concurrent
// /mcp/token requests redeeming the SAME single-use refresh token and
// asserts exactly one succeeds. Before this fix, consumeRefreshToken did a
// plain Get followed by a separate Delete — two concurrent callers could
// both read the token before either deleted it, so both would mint a live
// successor refresh-token chain from the same predecessor (a double-spend).
// The fix makes consumption atomic via cache.GetDel.
func TestConcurrentRefreshTokenRedemptionOnlyOneSucceeds(t *testing.T) {
	srv, store := newTestServerWithCache(t)
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	const n = 200
	token := seedRefreshToken(t, store, "user-1", "paprika:read")

	// A start barrier: every goroutine signals ready, then blocks on start.
	// Only once all n goroutines have signalled ready (i.e. are actually
	// parked on the channel receive, not merely spawned-but-not-yet-
	// scheduled) does the main goroutine close(start), releasing them all
	// in the same instant. The ready rendezvous matters: without it,
	// close(start) can run before most goroutines have even been scheduled
	// for the first time, so they simply see an already-closed channel and
	// never actually contend — which is why an earlier, ready-less version
	// of this barrier barely improved on the original 1-3/30 failure rate.
	// See Fix round 2 Fold-in 1.
	start := make(chan struct{})
	ready := make(chan struct{}, n)
	var wg sync.WaitGroup
	var successes int64
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			ready <- struct{}{}
			<-start
			resp := postForm(t, mux, "/mcp/token", url.Values{
				"grant_type":    {"refresh_token"},
				"refresh_token": {token},
				"client_id":     {"test"},
			})
			if resp.Code == http.StatusOK {
				atomic.AddInt64(&successes, 1)
			}
		}()
	}
	for i := 0; i < n; i++ {
		<-ready
	}
	close(start)
	wg.Wait()

	assert.EqualValues(t, 1, successes,
		"exactly one of %d concurrent redemptions of the same refresh token must succeed", n)
}

// TestConcurrentAuthCodeRedemptionOnlyOneSucceeds is the authorization-code
// counterpart to TestConcurrentRefreshTokenRedemptionOnlyOneSucceeds: N
// concurrent /mcp/token requests redeeming the SAME single-use
// authorization code must yield exactly one success. consumeAuthCode had
// the identical Get-then-Delete non-atomicity Finding 2 describes for
// refresh tokens.
func TestConcurrentAuthCodeRedemptionOnlyOneSucceeds(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	const n = 200
	code := seedAuthCode(t, srv.cache, authCodeRecord{
		Subject:       "user-1",
		Scope:         "paprika:read",
		RedirectURI:   redirect,
		CodeChallenge: pkceChallengeForFix1,
		ClientID:      "test",
	})

	// Start barrier with a ready rendezvous — see the comment in
	// TestConcurrentRefreshTokenRedemptionOnlyOneSucceeds for why the ready
	// channel matters: it forces maximal contention instead of letting
	// goroutines mostly run one after another or trickle past an
	// already-closed channel.
	start := make(chan struct{})
	ready := make(chan struct{}, n)
	var wg sync.WaitGroup
	var successes int64
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			ready <- struct{}{}
			<-start
			resp := postForm(t, mux, "/mcp/token", url.Values{
				"grant_type":    {"authorization_code"},
				"code":          {code},
				"redirect_uri":  {redirect},
				"code_verifier": {pkceVerifierForFix1},
				"client_id":     {"test"},
			})
			if resp.Code == http.StatusOK {
				atomic.AddInt64(&successes, 1)
			}
		}()
	}
	for i := 0; i < n; i++ {
		<-ready
	}
	close(start)
	wg.Wait()

	assert.EqualValues(t, 1, successes,
		"exactly one of %d concurrent redemptions of the same authorization code must succeed", n)
}

// TestNegotiateScopeNilPrincipalDoesNotPanic guards negotiateScope's nil
// guard: handleAuthorize never calls it with a nil principal now that
// authentication runs first, but negotiateScope is called directly here
// rather than through the HTTP handler, so this pins the defensive check
// itself in case that invariant is ever violated by a future caller.
func TestNegotiateScopeNilPrincipalDoesNotPanic(t *testing.T) {
	assert.NotPanics(t, func() {
		scope, ok := negotiateScope(nil, "")
		assert.False(t, ok)
		assert.Empty(t, scope)
	})

	assert.NotPanics(t, func() {
		scope, ok := negotiateScope(nil, "paprika:read")
		assert.False(t, ok)
		assert.Empty(t, scope)
	})
}

// --- Fix round 1, Finding 1: scope self-escalation at /mcp/authorize ---
//
// These four tests drive the full authorize -> exchange flow the same way
// TestAuthorizeCompletesWithAValidBearerToken does, but with principals whose
// bearer-token scopes deliberately differ from what the authorize request's
// scope= parameter asks for. Every one of them was run against the
// pre-fix code (negotiateScopes, which never consults principal.Scopes) and
// failed — see task-14-report.md's "Fix round 1" section for the captured
// output.
const (
	pkceVerifierForFix1  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	pkceChallengeForFix1 = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
)

// authorizeForFix1 drives GET /mcp/authorize with bearer as the
// authenticated principal and scopeQuery as the raw scope= query value
// (omit entirely when scopeQuery == ""), returning the raw recorder so
// callers can inspect either a redirect or an OAuth error response.
func authorizeForFix1(t *testing.T, mux *http.ServeMux, redirect, bearer, scopeQuery string) *httptest.ResponseRecorder {
	t.Helper()
	q := "/mcp/authorize?client_id=test&response_type=code" +
		"&code_challenge=" + pkceChallengeForFix1 + "&code_challenge_method=S256" +
		"&redirect_uri=" + url.QueryEscape(redirect)
	if scopeQuery != "" {
		q += "&scope=" + url.QueryEscape(scopeQuery)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, q, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	mux.ServeHTTP(rec, req)
	return rec
}

// exchangeForFix1 redeems the code carried in authorizeRec's Location header
// and returns the granted access token's scope, as reported by the MCP
// authenticator that validates it (not merely the token response body,
// which the client cannot be trusted to check).
func exchangeForFix1(t *testing.T, mux *http.ServeMux, redirect string, authorizeRec *httptest.ResponseRecorder) []string {
	t.Helper()
	require.Equal(t, http.StatusFound, authorizeRec.Code, "body: %s", authorizeRec.Body.String())
	loc, err := url.Parse(authorizeRec.Header().Get("Location"))
	require.NoError(t, err)
	code := loc.Query().Get("code")
	require.NotEmpty(t, code)

	tokenResp := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"code_verifier": {pkceVerifierForFix1},
		"client_id":     {"test"},
	})
	require.Equal(t, http.StatusOK, tokenResp.Code, tokenResp.Body.String())

	//nolint:tagliatelle // matches the snake_case wire format oauth.go emits.
	var body struct {
		AccessToken string `json:"access_token"`
	}
	require.NoError(t, json.Unmarshal(tokenResp.Body.Bytes(), &body))

	mcpAuth := mustAudienceAuthenticator(t, testSecret, "paprika-mcp", testIssuer)
	p, err := mcpAuth.Authenticate(ctxWithBearer(body.AccessToken))
	require.NoError(t, err)
	return p.Scopes
}

// TestAuthorizeReadOnlyPrincipalCannotEscalateToWrite is Finding 1's
// central regression test: a principal whose bearer token carries only
// paprika:read must never end up with a paprika:write-carrying access
// token, no matter what the authorize request's scope= parameter asks for.
// The chosen policy rejects the whole authorize request with invalid_scope
// rather than silently downgrading — see negotiateScope's doc comment and
// task-14-report.md's "Fix round 1" section for the rationale.
func TestAuthorizeReadOnlyPrincipalCannotEscalateToWrite(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerWithScopeFor(t, "test-user", ScopeRead)
	rec := authorizeForFix1(t, mux, redirect, bearer, string(ScopeWrite))

	assert.Equal(t, http.StatusBadRequest, rec.Code,
		"a read-only principal requesting scope=paprika:write must be rejected outright, not silently downgraded")
	var oerr oauthError
	if rec.Code == http.StatusBadRequest {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &oerr))
		assert.Equal(t, "invalid_scope", oerr.Error)
	}
}

// TestAuthorizeReadOnlyPrincipalOmittingScopeGetsReadOnly is Finding 1's
// default-grant regression test: omitting scope= must default to exactly
// the principal's own scopes, never to every scope the server supports.
func TestAuthorizeReadOnlyPrincipalOmittingScopeGetsReadOnly(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerWithScopeFor(t, "test-user", ScopeRead)
	rec := authorizeForFix1(t, mux, redirect, bearer, "")
	scopes := exchangeForFix1(t, mux, redirect, rec)

	assert.Equal(t, []string{"paprika:read"}, scopes,
		"omitting scope must default to exactly the principal's own scopes, not every scope the server supports")
}

// TestAuthorizeBothScopedPrincipalRequestingOneGetsOnlyThatOne is Finding
// 1's narrowing regression test: a principal holding both scopes who asks
// for only one of them must be granted only that one.
func TestAuthorizeBothScopedPrincipalRequestingOneGetsOnlyThatOne(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerWithScopeFor(t, "test-user", ScopeRead, ScopeWrite)
	rec := authorizeForFix1(t, mux, redirect, bearer, string(ScopeRead))
	scopes := exchangeForFix1(t, mux, redirect, rec)

	assert.Equal(t, []string{"paprika:read"}, scopes,
		"requesting a single scope out of a principal's two must grant only that one")
}

// TestAuthorizeScopelessPrincipalNeverReceivesADefaultGrant is Finding 1's
// explicitly required floor: a principal carrying no scopes at all (no
// bearer token issued yet is authenticated as unauthenticated and handled
// elsewhere; this is the case of a validly authenticated principal whose
// token simply carries none) must end up with NO scopes — never the
// server's default set.
func TestAuthorizeScopelessPrincipalNeverReceivesADefaultGrant(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerWithScopeFor(t, "test-user") // no scopes at all
	rec := authorizeForFix1(t, mux, redirect, bearer, "")
	scopes := exchangeForFix1(t, mux, redirect, rec)

	assert.Empty(t, scopes,
		"a scope-less principal must never receive a default grant of every supported scope")
}

// --- Fix round 2, Fold-in 3: unrecognised scope must be rejected, not
// silently dropped into an empty grant ---
//
// Before this fix, ParseScopes silently dropped any scope token it did not
// recognise, so a request for scope=admin (or a wrong-case
// scope=PAPRIKA:WRITE) sailed through /mcp/authorize with a 302 redirect and
// a "successful" code exchange, but the resulting access token carried an
// empty scope and could call nothing — a fail-safe but confusing outcome
// with no error to explain it. These requests must now be rejected outright
// with invalid_scope, the same way an unheld-but-recognised scope is.

func TestAuthorizeRejectsUnrecognisedScopeValue(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerWithScopeFor(t, "test-user", ScopeRead, ScopeWrite)
	rec := authorizeForFix1(t, mux, redirect, bearer, "admin")

	assert.Equal(t, http.StatusBadRequest, rec.Code,
		"an unrecognised scope value must be rejected outright, not silently dropped into an empty grant")
	var oerr oauthError
	if rec.Code == http.StatusBadRequest {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &oerr))
		assert.Equal(t, "invalid_scope", oerr.Error)
	}
}

func TestAuthorizeRejectsWrongCaseScopeValue(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerWithScopeFor(t, "test-user", ScopeRead, ScopeWrite)
	rec := authorizeForFix1(t, mux, redirect, bearer, "PAPRIKA:WRITE")

	assert.Equal(t, http.StatusBadRequest, rec.Code,
		"scope matching must be exact; a wrong-case value must be rejected, not silently dropped")
	var oerr oauthError
	if rec.Code == http.StatusBadRequest {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &oerr))
		assert.Equal(t, "invalid_scope", oerr.Error)
	}
}

// --- Consent flow: /mcp/authorize now authenticates as a CONSOLE user
// rather than requiring a pre-existing MCP token, and the scope granted
// comes from explicit consent (POST /mcp/authorize/consent) rather than a
// token claim a Google ID token could never carry. ---

// TestAuthorizeJSONGETUnauthenticatedStillReturns401 pins the non-browser
// half of the new behaviour: a JSON caller with no console credential gets
// exactly the same 401 it always did, never the new browser-only redirect to
// /mcp/consent.
func TestAuthorizeJSONGETUnauthenticatedStillReturns401(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/mcp/authorize?client_id=test&response_type=code"+
			"&code_challenge=abc&code_challenge_method=S256"+
			"&redirect_uri="+url.QueryEscape(redirect), nil)
	req.Header.Set("Accept", "application/json")
	mux.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Empty(t, rec.Header().Get("Location"))
	assert.Contains(t, rec.Header().Get("WWW-Authenticate"), "resource_metadata")
}

// ridFromLocation extracts the "rid" query parameter from a 302 response's
// Location header, failing the test if the path isn't the fixed consentPath
// or no rid is present.
func ridFromLocation(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	loc, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "/mcp/consent", loc.Path)
	rid := loc.Query().Get("rid")
	require.NotEmpty(t, rid)
	return rid
}

// getPendingAuthz drives GET /mcp/authorize/pending?rid=... with bearer (may
// be "" for unauthenticated) and returns the recorded response.
func getPendingAuthz(t *testing.T, h http.Handler, rid, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/mcp/authorize/pending?rid="+url.QueryEscape(rid), nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	h.ServeHTTP(rec, req)
	return rec
}

// TestAuthorizeBrowserGETWithNoCredentialRedirectsToConsent is the required
// browser-redirect test: an Accept: text/html GET with no console credential
// gets a 302 to /mcp/consent rather than the 401 a JSON caller gets.
//
// Fix round 2, Finding 1: a registered pair and an unregistered one must now
// produce the exact same response shape here — a 302 to consentPath with
// only a "rid" query parameter — since a differently-shaped response is an
// oracle any unauthenticated caller can probe directly with curl, no victim
// required (see TestAuthorizeUnauthenticatedBrowserRequestsAreIndistinguishable
// for that property in isolation). Whether each rid actually resolves to a
// valid or invalid stashed request is only observable via a SEPARATE,
// authenticated GET /mcp/authorize/pending call — which is exactly what this
// test drives next, confirming the registered rid resolves to the original
// parameters and the unregistered one collapses to invalid_request.
func TestAuthorizeBrowserGETWithNoCredentialRedirectsToConsent(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	registeredQuery := "client_id=test&response_type=code&code_challenge=abc&code_challenge_method=S256" +
		"&redirect_uri=" + url.QueryEscape(redirect)
	unregisteredQuery := "client_id=test&response_type=code&code_challenge=abc&code_challenge_method=S256" +
		"&redirect_uri=" + url.QueryEscape("https://evil.example/callback")

	get := func(query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/mcp/authorize?"+query, nil)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		mux.ServeHTTP(rec, req)
		return rec
	}

	registeredRec := get(registeredQuery)
	unregisteredRec := get(unregisteredQuery)

	require.Equal(t, http.StatusFound, registeredRec.Code)
	require.Equal(t, http.StatusFound, unregisteredRec.Code,
		"a browser probing an unregistered redirect_uri must get the same status and fixed path as a registered one")

	registeredRid := ridFromLocation(t, registeredRec)
	unregisteredRid := ridFromLocation(t, unregisteredRec)
	assert.NotEqual(t, registeredRid, unregisteredRid, "each redirect mints its own fresh rid")

	bearer := consoleBearerFor(t, "console-user")

	pendingOK := getPendingAuthz(t, mux, registeredRid, bearer)
	require.Equal(t, http.StatusOK, pendingOK.Code, pendingOK.Body.String())
	var pendingBody pendingAuthzResponse
	require.NoError(t, json.Unmarshal(pendingOK.Body.Bytes(), &pendingBody))
	assert.Equal(t, redirect, pendingBody.RedirectURI,
		"the registered rid resolves to the original request's redirect_uri")

	pendingBad := getPendingAuthz(t, mux, unregisteredRid, bearer)
	assert.Equal(t, http.StatusBadRequest, pendingBad.Code,
		"an unregistered redirect_uri must never resolve to a valid pending request")
	var oerr oauthError
	require.NoError(t, json.Unmarshal(pendingBad.Body.Bytes(), &oerr))
	assert.Equal(t, "invalid_request", oerr.Error)
}

// TestAuthorizeUnregisteredRedirectURIReachesConsentWithNoRedirectURI proves
// the required property in isolation: when client_id/redirect_uri fails
// registration, the resulting rid never resolves to any redirect_uri at all
// (nor to a valid record of any kind) — not merely a different one.
func TestAuthorizeUnregisteredRedirectURIReachesConsentWithNoRedirectURI(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/mcp/authorize?client_id=test&response_type=code&code_challenge=abc&code_challenge_method=S256"+
			"&redirect_uri="+url.QueryEscape("https://evil.example/callback"), nil)
	req.Header.Set("Accept", "text/html")
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusFound, rec.Code)
	rid := ridFromLocation(t, rec)

	pending := getPendingAuthz(t, mux, rid, consoleBearerFor(t, "console-user"))
	assert.Equal(t, http.StatusBadRequest, pending.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(pending.Body.Bytes(), &body))
	_, hasRedirectURI := body["redirect_uri"]
	assert.False(t, hasRedirectURI,
		"the consent page must not be able to obtain any redirect_uri at all for an unregistered one")
}

// TestAuthorizeAuthenticatedBrowserGETIsRedirectedToConsent is Fix round 1,
// Finding 2's regression test: an already-authenticated browser caller must
// still go through the consent screen, never straight to a minted code —
// closing the consent-free grant path the finding identified. It
// authenticates with a genuine console-audience credential
// (consoleBearerWithScopeFor): the console-audience bypass fix (a later
// round) made authorizeAuthenticator require aud=auth.ConsoleAPIAudience
// strictly, so an MCP-audience bearer no longer authenticates here at all
// — this test previously used one only because the authenticator didn't
// check audience yet.
func TestAuthorizeAuthenticatedBrowserGETIsRedirectedToConsent(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerWithScopeFor(t, "test-user", ScopeRead, ScopeWrite)
	query := "client_id=test&response_type=code&code_challenge=" + pkceChallengeForFix1 +
		"&code_challenge_method=S256&redirect_uri=" + url.QueryEscape(redirect) + "&state=xyz"

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/mcp/authorize?"+query, nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusFound, rec.Code,
		"an authenticated browser caller must be redirected to consent, not given a code directly")
	rid := ridFromLocation(t, rec)
	assert.Empty(t, ridFromLocationQuery(t, rec).Get("code"),
		"no authorization code may ever be minted for a browser caller without going through consent")

	pending := getPendingAuthz(t, mux, rid, bearer)
	require.Equal(t, http.StatusOK, pending.Code, pending.Body.String())
	var pendingBody pendingAuthzResponse
	require.NoError(t, json.Unmarshal(pending.Body.Bytes(), &pendingBody))
	assert.Equal(t, redirect, pendingBody.RedirectURI,
		"a registered redirect_uri is still resolvable via the pending lookup for an authenticated browser caller")
}

// ridFromLocationQuery returns the full parsed query of rec's Location
// header, for asserting on parameters other than rid (e.g. that no "code" is
// ever present alongside it).
func ridFromLocationQuery(t *testing.T, rec *httptest.ResponseRecorder) url.Values {
	t.Helper()
	loc, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	return loc.Query()
}

// TestAuthorizePendingRequiresAuthentication proves GET
// /mcp/authorize/pending authenticates BEFORE it ever looks at rid — an
// unauthenticated caller gets exactly the same 401 regardless of whether the
// rid it supplies is valid, invalid, expired, or entirely made up. This is
// what stops this endpoint from reopening the oracle redirectToConsent
// closes: an anonymous prober gains nothing by trying different rid values.
func TestAuthorizePendingRequiresAuthentication(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/mcp/authorize?client_id=test&response_type=code&code_challenge=abc&code_challenge_method=S256"+
			"&redirect_uri="+url.QueryEscape(redirect), nil)
	req.Header.Set("Accept", "text/html")
	registered := httptest.NewRecorder()
	mux.ServeHTTP(registered, req)
	require.Equal(t, http.StatusFound, registered.Code)
	validRid := ridFromLocation(t, registered)

	for name, rid := range map[string]string{
		"valid_rid":   validRid,
		"unknown_rid": "not-a-real-rid",
		"empty_rid":   "",
	} {
		t.Run(name, func(t *testing.T) {
			rec := getPendingAuthz(t, mux, rid, "")
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
		})
	}
}

// TestConsentRequiresAuthentication proves POST /mcp/authorize/consent
// rejects a caller with no console credential.
func TestConsentRequiresAuthentication(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	rec := postJSON(t, mux, "/mcp/authorize/consent", "", consentRequest{
		ClientID: "test", RedirectURI: redirect,
		CodeChallenge: pkceChallengeForFix1, CodeChallengeMethod: "S256",
		Scopes: []string{"paprika:read"},
	})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestConsentHandoffResponsesAreNotCached(t *testing.T) {
	const redirect = "http://127.0.0.1:8791/callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerFor(t, "console-user")
	for _, decision := range []string{"approve", "deny"} {
		t.Run(decision, func(t *testing.T) {
			rec := postJSON(t, mux, "/mcp/authorize/consent", bearer, consentRequest{
				ClientID: "test", RedirectURI: redirect, State: "keep-this-state",
				CodeChallenge: pkceChallengeForFix1, CodeChallengeMethod: "S256",
				Scopes: []string{"paprika:read"}, Decision: decision,
			})
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			assert.Equal(t, "no-cache", rec.Header().Get("Pragma"))
		})
	}

	// Error responses follow the same policy; cache behaviour must not
	// disclose which authorization requests can be resolved.
	for _, credential := range []string{"", bearer} {
		rec := getPendingAuthz(t, mux, "missing-rid", credential)
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		assert.Equal(t, "no-cache", rec.Header().Get("Pragma"))
	}
}

// TestConsentRejectsMCPAudienceToken is the regression test for the second,
// silent self-escalation route Fix round 1's review found: pre-fix,
// s.authorizeAuthenticator (built from auth.NewSelfSignedAuthenticator, no
// audience check) accepted a caller's own aud=paprika-mcp access token —
// including a read-scoped one — straight at POST /mcp/authorize/consent.
// consentedScope (unlike negotiateScope) never consults principal.Scopes at
// all, so a caller holding only paprika:read could tick paprika:write in
// the request body and mint itself a write-scoped MCP token, without ever
// touching the console API RollbackRelease-style bypass the first fix
// closed. Requiring aud=auth.ConsoleAPIAudience on s.authorizeAuthenticator
// (the same fix that closed the console-API bypass, since cmd/main.go wires
// both from the identical auth.BuildAuthenticator) closes this route too.
//
// This must be verified to FAIL against the pre-fix middleware.go — an
// unaudienced NewSelfSignedAuthenticator authenticates any self-signed
// token regardless of aud, so this test alone proves the route is closed,
// not merely that today's code happens to reject it.
func TestConsentRejectsMCPAudienceToken(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	mcpToken := bearerFor(t, ScopeRead)
	rec := postJSON(t, mux, "/mcp/authorize/consent", mcpToken, consentRequest{
		ClientID: "test", RedirectURI: redirect,
		CodeChallenge: pkceChallengeForFix1, CodeChallengeMethod: "S256",
		Scopes: []string{"paprika:read", "paprika:write"},
	})

	assert.Equal(t, http.StatusUnauthorized, rec.Code,
		"an aud=paprika-mcp token, even read-scoped, must never authenticate the consent endpoint — "+
			"consentedScope trusts whatever is ticked here, independent of the caller's actual scopes")
}

// TestConsentRejectsUnregisteredRedirectURI proves the consent endpoint
// re-runs the exact-match redirect_uri check, and never sets a Location
// header on failure — the same fail-closed shape validateAuthorizeRequest
// already guarantees for GET.
func TestConsentRejectsUnregisteredRedirectURI(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerFor(t, "console-user")
	rec := postJSON(t, mux, "/mcp/authorize/consent", bearer, consentRequest{
		ClientID: "test", RedirectURI: "https://evil.example/callback",
		CodeChallenge: pkceChallengeForFix1, CodeChallengeMethod: "S256",
		Scopes: []string{"paprika:read"},
	})

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Empty(t, rec.Header().Get("Location"), "must never redirect to an unregistered URI")
	var oerr oauthError
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &oerr))
	assert.Equal(t, "invalid_request", oerr.Error)
}

// TestConsentGrantsOnlyTickedScopes is the central non-vacuous consent test:
// ticking only paprika:read must yield an access token carrying only
// paprika:read, never paprika:write. It is proven non-vacuous by also
// granting both scopes through the identical path and confirming THAT
// yields both — so the read-only result isn't just an authorize path that
// always returns an empty or fixed grant.
func TestConsentGrantsOnlyTickedScopes(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"

	grant := func(t *testing.T, scopes []string) string {
		t.Helper()
		srv := newTestServerWithRedirects(t, []string{redirect})
		mux := http.NewServeMux()
		srv.RegisterOAuthRoutes(mux)

		bearer := consoleBearerFor(t, "console-user")
		rec := postJSON(t, mux, "/mcp/authorize/consent", bearer, consentRequest{
			ClientID: "test", RedirectURI: redirect,
			CodeChallenge: pkceChallengeForFix1, CodeChallengeMethod: "S256",
			Scopes: scopes,
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var body consentResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		dest, err := url.Parse(body.RedirectTo)
		require.NoError(t, err)
		code := dest.Query().Get("code")
		require.NotEmpty(t, code)

		tokenResp := postForm(t, mux, "/mcp/token", url.Values{
			"grant_type":    {"authorization_code"},
			"code":          {code},
			"redirect_uri":  {redirect},
			"code_verifier": {pkceVerifierForFix1},
			"client_id":     {"test"},
		})
		require.Equal(t, http.StatusOK, tokenResp.Code, tokenResp.Body.String())

		//nolint:tagliatelle // matches the snake_case wire format oauth.go emits.
		var tokenBody struct {
			AccessToken string `json:"access_token"`
		}
		require.NoError(t, json.Unmarshal(tokenResp.Body.Bytes(), &tokenBody))
		return tokenBody.AccessToken
	}

	readOnlyToken := grant(t, []string{"paprika:read"})
	bothToken := grant(t, []string{"paprika:read", "paprika:write"})

	mcpAuth := mustAudienceAuthenticator(t, testSecret, "paprika-mcp", testIssuer)

	readOnlyPrincipal, err := mcpAuth.Authenticate(ctxWithBearer(readOnlyToken))
	require.NoError(t, err)
	assert.Equal(t, []string{"paprika:read"}, readOnlyPrincipal.Scopes,
		"ticking only read must not yield write")

	bothPrincipal, err := mcpAuth.Authenticate(ctxWithBearer(bothToken))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"paprika:read", "paprika:write"}, bothPrincipal.Scopes,
		"ticking both scopes must yield both — proves the read-only grant above wasn't just a fixed/empty result")
}

// TestConsentRejectsUnrecognisedScope proves the consent endpoint rejects a
// ticked scope it does not recognise, the same fail-closed rule
// negotiateScope already enforces for the query-string authorize path.
func TestConsentRejectsUnrecognisedScope(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerFor(t, "console-user")
	rec := postJSON(t, mux, "/mcp/authorize/consent", bearer, consentRequest{
		ClientID: "test", RedirectURI: redirect,
		CodeChallenge: pkceChallengeForFix1, CodeChallengeMethod: "S256",
		Scopes: []string{"admin"},
	})

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	var oerr oauthError
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &oerr))
	assert.Equal(t, "invalid_scope", oerr.Error)
}

// TestConsentRejectsEmptyScopes proves ticking nothing is rejected rather
// than silently minting a token that can call nothing with no explanation.
func TestConsentRejectsEmptyScopes(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerFor(t, "console-user")
	rec := postJSON(t, mux, "/mcp/authorize/consent", bearer, consentRequest{
		ClientID: "test", RedirectURI: redirect,
		CodeChallenge: pkceChallengeForFix1, CodeChallengeMethod: "S256",
		Scopes: []string{},
	})

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	var oerr oauthError
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &oerr))
	assert.Equal(t, "invalid_scope", oerr.Error)
}

// TestConsentDenyRoundTripsThroughServer is Fix round 1, Finding 1a's
// central regression test: clicking Deny must route through the server,
// which validates client_id/redirect_uri exactly as on approve and returns
// a redirectTo IT built — carrying error=access_denied and the original
// state — rather than the UI ever constructing a navigation target itself
// from the raw, unvalidated redirect_uri. No code is minted on this path.
func TestConsentDenyRoundTripsThroughServer(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerFor(t, "console-user")
	rec := postJSON(t, mux, "/mcp/authorize/consent", bearer, consentRequest{
		ClientID: "test", RedirectURI: redirect, State: "xyz123",
		Decision: "deny",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var body consentResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	dest, err := url.Parse(body.RedirectTo)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(dest.String(), redirect))
	assert.Equal(t, "access_denied", dest.Query().Get("error"))
	assert.Equal(t, "xyz123", dest.Query().Get("state"))
	assert.Empty(t, dest.Query().Get("code"), "a denial must never carry an authorization code")
}

// TestConsentDenyRejectsUnregisteredRedirectURI proves deny is validated
// exactly as strictly as approve: an attacker cannot use decision=deny as a
// side door to get the server to build a redirect to an unregistered URI.
func TestConsentDenyRejectsUnregisteredRedirectURI(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerFor(t, "console-user")
	rec := postJSON(t, mux, "/mcp/authorize/consent", bearer, consentRequest{
		ClientID: "test", RedirectURI: "https://evil.example/callback", State: "xyz",
		Decision: "deny",
	})

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	var oerr oauthError
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &oerr))
	assert.Equal(t, "invalid_request", oerr.Error)
}

// TestConsentRejectsUnrecognisedDecision proves an unrecognised decision
// value is rejected outright rather than silently falling through to
// either approve or deny.
func TestConsentRejectsUnrecognisedDecision(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerFor(t, "console-user")
	rec := postJSON(t, mux, "/mcp/authorize/consent", bearer, consentRequest{
		ClientID: "test", RedirectURI: redirect, State: "xyz",
		Decision: "maybe",
	})

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	var oerr oauthError
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &oerr))
	assert.Equal(t, "invalid_request", oerr.Error)
}

// TestAuthorizeConsentTokenRoundTrip drives the FULL flow the design
// prescribes end to end: an unauthenticated browser GET to /mcp/authorize
// redirects to /mcp/consent preserving the query, the consent SPA (carrying
// the user's console session) POSTs the ticked scopes to
// /mcp/authorize/consent, and the resulting code exchanges at /mcp/token for
// an access token carrying the MCP audience and exactly the consented
// scope — never one derived from a token claim, since a console credential
// here carries no scope claim at all (consoleBearerFor mints one exactly
// like /auth/token does).
func TestAuthorizeConsentTokenRoundTrip(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	authorizeQuery := "client_id=test&response_type=code" +
		"&code_challenge=" + pkceChallengeForFix1 + "&code_challenge_method=S256" +
		"&redirect_uri=" + url.QueryEscape(redirect) + "&state=xyz&scope=paprika:read"

	getRec := httptest.NewRecorder()
	getReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/mcp/authorize?"+authorizeQuery, nil)
	getReq.Header.Set("Accept", "text/html")
	mux.ServeHTTP(getRec, getReq)
	require.Equal(t, http.StatusFound, getRec.Code)

	rid := ridFromLocation(t, getRec)

	bearer := consoleBearerFor(t, "console-user")
	pendingRec := getPendingAuthz(t, mux, rid, bearer)
	require.Equal(t, http.StatusOK, pendingRec.Code, pendingRec.Body.String())
	var pending pendingAuthzResponse
	require.NoError(t, json.Unmarshal(pendingRec.Body.Bytes(), &pending))

	consentRec := postJSON(t, mux, "/mcp/authorize/consent", bearer, consentRequest{
		ClientID:            pending.ClientID,
		RedirectURI:         pending.RedirectURI,
		CodeChallenge:       pending.CodeChallenge,
		CodeChallengeMethod: pending.CodeChallengeMethod,
		State:               pending.State,
		Scopes:              []string{"paprika:read"},
	})
	require.Equal(t, http.StatusOK, consentRec.Code, consentRec.Body.String())

	var consentBody consentResponse
	require.NoError(t, json.Unmarshal(consentRec.Body.Bytes(), &consentBody))
	dest, err := url.Parse(consentBody.RedirectTo)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(dest.String(), redirect))
	assert.Equal(t, "xyz", dest.Query().Get("state"))
	code := dest.Query().Get("code")
	require.NotEmpty(t, code)

	tokenResp := postForm(t, mux, "/mcp/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"code_verifier": {pkceVerifierForFix1},
		"client_id":     {"test"},
	})
	require.Equal(t, http.StatusOK, tokenResp.Code, tokenResp.Body.String())

	//nolint:tagliatelle // matches the snake_case wire format oauth.go emits.
	var tokenBody struct {
		AccessToken string `json:"access_token"`
	}
	require.NoError(t, json.Unmarshal(tokenResp.Body.Bytes(), &tokenBody))

	mcpAuth := mustAudienceAuthenticator(t, testSecret, "paprika-mcp", testIssuer)
	p, err := mcpAuth.Authenticate(ctxWithBearer(tokenBody.AccessToken))
	require.NoError(t, err)
	assert.Equal(t, "console-user", p.Subject)
	assert.Equal(t, []string{"paprika:read"}, p.Scopes)
}

func TestAuthorizeRejectsPartiallyUnrecognisedScopeMix(t *testing.T) {
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	srv := newTestServerWithRedirects(t, []string{redirect})
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)

	bearer := consoleBearerWithScopeFor(t, "test-user", ScopeRead, ScopeWrite)
	// One recognised, held scope mixed with one bogus token: the whole
	// request must still be rejected rather than silently narrowed to just
	// the recognised one.
	rec := authorizeForFix1(t, mux, redirect, bearer, "paprika:read bogus")

	assert.Equal(t, http.StatusBadRequest, rec.Code,
		"a mix of a valid and an unrecognised scope token must be rejected in full")
	var oerr oauthError
	if rec.Code == http.StatusBadRequest {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &oerr))
		assert.Equal(t, "invalid_scope", oerr.Error)
	}
}

func TestRegisterMintsDynamicClientWithSafeRedirects(t *testing.T) {
	mux := http.NewServeMux()
	srv := newTestServer(t)
	srv.RegisterOAuthRoutes(mux)

	body := strings.NewReader(`{"redirect_uris":["http://localhost:1455/auth/callback","https://claude.ai/api/mcp/auth_callback"],"client_name":"codex-cli"}`)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/mcp/register", body))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	//nolint:tagliatelle // RFC 7591 wire field names.
	var resp struct {
		ClientID     string   `json:"client_id"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&resp))
	require.True(t, strings.HasPrefix(resp.ClientID, "paprika-"))
	require.True(t, testClientIDAllowed(t, srv, resp.ClientID), "registered client must pass the authorize check")
	require.True(t, srv.isRegisteredRedirect(context.Background(), resp.ClientID, "http://localhost:1455/auth/callback"))
	require.False(t, srv.isRegisteredRedirect(context.Background(), resp.ClientID, "https://attacker.example/cb"),
		"redirects are bound to the registered client, not global")
}

func TestRegisterRejectsUnsafeRedirects(t *testing.T) {
	mux := http.NewServeMux()
	srv := newTestServer(t)
	srv.RegisterOAuthRoutes(mux)

	for _, uris := range [][]string{
		{`"http://evil.example.com/cb"`},
		{`"http://169.254.169.254/cb"`},
		{`"javascript:alert(1)"`},
		{`"ftp://x/`},
		{},
	} {
		body := strings.NewReader(`{"redirect_uris":[` + strings.Join(uris, ",") + `]}`)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/mcp/register", body))
		require.Equal(t, http.StatusBadRequest, rec.Code, "uris %v should be rejected", uris)
	}
	require.False(t, testClientIDAllowed(t, srv, "paprika-never"))
}

// Cursor registers its app scheme beside its web callbacks. It gets the ones
// Paprika can send a code to, is told which those are, and can never have a
// code sent to the other.
func TestRegisterLeavesOutPrivateSchemeRedirects(t *testing.T) {
	const appScheme = "cursor://anysphere.cursor-mcp/oauth/callback"
	web := []string{"https://www.cursor.com/agents/mcp/oauth/callback", "http://localhost:8787/callback"}
	mux := http.NewServeMux()
	srv := newTestServer(t)
	srv.RegisterOAuthRoutes(mux)

	rec := postJSON(t, mux, "/mcp/register", "", registrationRequest{
		RedirectURIs: append([]string{appScheme}, web...), ClientName: "Cursor", TokenEndpointAuthMethod: "none",
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	//nolint:tagliatelle // RFC 7591 wire field names.
	var registered struct {
		ClientID     string   `json:"client_id"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &registered))
	require.Equal(t, web, registered.RedirectURIs)
	for _, uri := range web {
		require.True(t, srv.isRegisteredRedirect(t.Context(), registered.ClientID, uri))
	}
	require.False(t, srv.isRegisteredRedirect(t.Context(), registered.ClientID, appScheme))

	for _, uris := range [][]string{
		{appScheme},
		{appScheme, "http://evil.example.com/cb"},
		{appScheme, web[0], "http://evil.example.com/cb"},
	} {
		rec := postJSON(t, mux, "/mcp/register", "", registrationRequest{RedirectURIs: uris})
		require.Equal(t, http.StatusBadRequest, rec.Code, "uris %v should be rejected", uris)
	}
}

func TestRegisterCapacityPreservesEveryExistingClient(t *testing.T) {
	srv := newTestServer(t)
	const redirect = "http://127.0.0.1:8791/callback"
	for n := range dynClientCap - 1 {
		srv.dynClients[fmt.Sprintf("existing-%d", n)] = []string{redirect}
	}
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)
	request := registrationRequest{RedirectURIs: []string{redirect}, ClientName: "capacity-test"}
	last := postJSON(t, mux, "/mcp/register", "", request)
	require.Equal(t, http.StatusCreated, last.Code)
	//nolint:tagliatelle // RFC 7591 registration response uses client_id on the wire.
	var registered struct {
		ClientID string `json:"client_id"`
	}
	require.NoError(t, json.Unmarshal(last.Body.Bytes(), &registered))
	require.Len(t, srv.dynClients, dynClientCap)

	overflow := postJSON(t, mux, "/mcp/register", "", request)
	assert.Equal(t, http.StatusServiceUnavailable, overflow.Code)
	assert.Equal(t, "60", overflow.Header().Get("Retry-After"))
	var failure oauthError
	require.NoError(t, json.Unmarshal(overflow.Body.Bytes(), &failure))
	assert.Equal(t, "temporarily_unavailable", failure.Error)
	assert.NotContains(t, overflow.Body.String(), "client_id")
	require.Len(t, srv.dynClients, dynClientCap)
	for n := range dynClientCap - 1 {
		clientID := fmt.Sprintf("existing-%d", n)
		require.True(t, testClientIDAllowed(t, srv, clientID), "existing client %s must survive capacity exhaustion", clientID)
		require.True(t, srv.isRegisteredRedirect(context.Background(), clientID, redirect))
	}
	assert.True(t, testClientIDAllowed(t, srv, registered.ClientID))
	assert.True(t, srv.isRegisteredRedirect(context.Background(), registered.ClientID, redirect))
}

func TestRegisterThrottlePreservesClientsAndCannotBeBypassedByForwardedIP(t *testing.T) {
	srv := newTestServer(t)
	srv.dynClients["existing-client"] = []string{"http://127.0.0.1/callback"}
	// A zero refill rate keeps the exhausted bucket deterministic, without
	// sleeps or timing assumptions on a busy CI runner.
	srv.registrationLimit = rate.NewLimiter(0, 1)
	require.True(t, srv.registrationLimit.Allow())
	mux := http.NewServeMux()
	srv.RegisterOAuthRoutes(mux)
	for _, forwarded := range []string{"192.0.2.1", "192.0.2.2"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp/register",
			strings.NewReader(`{"redirect_uris":["http://127.0.0.1/callback"]}`))
		req.Header.Set("X-Forwarded-For", forwarded)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Equal(t, "1", rec.Header().Get("Retry-After"))
		var failure oauthError
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &failure))
		assert.Equal(t, "temporarily_unavailable", failure.Error)
	}
	assert.Len(t, srv.dynClients, 1)
	assert.True(t, testClientIDAllowed(t, srv, "existing-client"))
}

func TestToolErrorResultMapsDomainErrors(t *testing.T) {
	notFound := connect.NewError(connect.CodeNotFound, errors.New("getting application: Application \"x\" not found"))
	r := toolErrorResult(fmt.Errorf("investigate: %w", notFound))
	require.NotNil(t, r)
	require.True(t, r.IsError)
	tc, ok := r.Content[0].(*sdkmcp.TextContent)
	require.True(t, ok)
	require.Contains(t, tc.Text, "not found")

	require.Nil(t, toolErrorResult(errors.New("plain go error")),
		"non-connect errors keep the internal-error path")
	require.Nil(t, toolErrorResult(connect.NewError(connect.CodeInternal, errors.New("boom"))),
		"internal connect codes stay internal")
}
