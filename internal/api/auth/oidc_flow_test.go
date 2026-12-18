package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestSanitizeAuthReturnTo(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   string
		want string
	}{
		{in: "/mcp/consent?rid=abc", want: "/mcp/consent/?rid=abc"},
		{in: "/mcp/consent/?rid=abc", want: "/mcp/consent/?rid=abc"},
		{in: "/observe/consent?rid=opaque%2Bvalue", want: "/observe/consent?rid=opaque%2Bvalue"},
		{in: "/observe/consent/?rid=opaque", want: "/observe/consent?rid=opaque"},
		{in: "/dashboard/apps?env=prod#logs", want: "/dashboard/apps/?env=prod#logs"},
		{in: "/", want: ""},
		{in: "/login", want: ""},
		{in: "/login/?next=x", want: ""},
		{in: "/auth/callback?code=x", want: ""},
		{in: "//evil.example/x", want: ""},
		{in: "https://evil.example/x", want: ""},
		{in: "/%2fevil", want: ""},
		{in: "/a/../login", want: ""},
		{in: "/mcp/consent?rid=a\nb", want: ""},
	} {
		assert.Equal(t, tc.want, sanitizeAuthReturnTo(tc.in), "input=%q", tc.in)
	}
}

func TestOIDCFlowCookieRecoversMissingSessionStorageAndIsolatesTabs(t *testing.T) {
	fixture := newOIDCProviderFixture(t)
	var seenVerifiers []string
	fixture.tokenHandler = func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		seenVerifiers = append(seenVerifiers, r.Form.Get("code_verifier"))
		writeJSON(t, w, map[string]interface{}{
			"id_token":      fixture.signIDToken(t),
			"refresh_token": "provider-refresh",
			"expires_in":    3600,
			"token_type":    "Bearer",
		})
	}
	authenticator := browserTestAuthenticator(t, fixture)
	authenticator.issuer = "https://accounts.google.com"
	now := time.Now().Truncate(time.Second)
	authenticator.sessions.now = func() time.Time { return now }

	// Tab 1 starts MCP consent OIDC flow.
	req1 := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/auth/login?redirect_uri="+url.QueryEscape("https://paprika.example.com/auth/callback")+
			"&return_to="+url.QueryEscape("/mcp/consent/?rid=fleet-1"), http.NoBody)
	rec1 := httptest.NewRecorder()
	authenticator.LoginHandler()(rec1, req1)
	require.Equal(t, http.StatusOK, rec1.Code)
	var login1 LoginResponse
	require.NoError(t, json.Unmarshal(rec1.Body.Bytes(), &login1))
	flowCookie1 := findCookie(rec1.Result().Cookies(), oidcFlowCookieName)
	require.NotNil(t, flowCookie1)
	assert.True(t, flowCookie1.HttpOnly)
	assert.True(t, flowCookie1.Secure)
	assert.Equal(t, "/auth", flowCookie1.Path)
	assert.Equal(t, http.SameSiteLaxMode, flowCookie1.SameSite)
	assert.NotContains(t, flowCookie1.Value, login1.CodeVerifier)
	assert.NotContains(t, flowCookie1.Value, "fleet-1")

	// Tab 2 concurrently starts a dashboard OIDC flow, sending Tab 1's flow cookie.
	req2 := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/auth/login?redirect_uri="+url.QueryEscape("https://paprika.example.com/auth/callback")+
			"&return_to="+url.QueryEscape("/dashboard/?view=other"), http.NoBody)
	req2.AddCookie(flowCookie1)
	rec2 := httptest.NewRecorder()
	authenticator.LoginHandler()(rec2, req2)
	require.Equal(t, http.StatusOK, rec2.Code)
	var login2 LoginResponse
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &login2))
	flowCookieBoth := findCookie(rec2.Result().Cookies(), oidcFlowCookieName)
	require.NotNil(t, flowCookieBoth)

	// Tab 1 returns to /auth/callback having LOST sessionStorage (empty codeVerifier),
	// presenting only code + state + redirectUri + HttpOnly cookie.
	body1, err := json.Marshal(TokenRequest{
		Code:        "auth-code-1",
		RedirectURI: "https://paprika.example.com/auth/callback",
		State:       login1.State,
	})
	require.NoError(t, err)
	tokRec1 := browserRequest(t, authenticator.TokenHandler(), "/auth/token", string(body1), flowCookieBoth)
	require.Equal(t, http.StatusOK, tokRec1.Code, tokRec1.Body.String())
	var tok1 TokenResponse
	require.NoError(t, json.Unmarshal(tokRec1.Body.Bytes(), &tok1))
	assert.Equal(t, "/mcp/consent/?rid=fleet-1", tok1.ReturnTo)
	assert.Equal(t, "google", tok1.Provider)
	assert.True(t, tok1.SessionRefreshAvailable)
	require.Len(t, seenVerifiers, 1)
	assert.Equal(t, login1.CodeVerifier, seenVerifiers[0])

	// Replaying Tab 1's state with the updated cookie fails closed (single-use).
	flowCookieAfter1 := findCookie(tokRec1.Result().Cookies(), oidcFlowCookieName)
	require.NotNil(t, flowCookieAfter1)
	replayRec := browserRequest(t, authenticator.TokenHandler(), "/auth/token", string(body1), flowCookieAfter1)
	assert.Equal(t, http.StatusUnauthorized, replayRec.Code)

	// Tab 2 still completes cleanly with its own state + codeVerifier and gets its own returnTo.
	body2, err := json.Marshal(TokenRequest{
		Code:         "auth-code-2",
		CodeVerifier: login2.CodeVerifier,
		RedirectURI:  "https://paprika.example.com/auth/callback",
		State:        login2.State,
	})
	require.NoError(t, err)
	tokRec2 := browserRequest(t, authenticator.TokenHandler(), "/auth/token", string(body2), flowCookieAfter1)
	require.Equal(t, http.StatusOK, tokRec2.Code, tokRec2.Body.String())
	var tok2 TokenResponse
	require.NoError(t, json.Unmarshal(tokRec2.Body.Bytes(), &tok2))
	assert.Equal(t, "/dashboard/?view=other", tok2.ReturnTo)
	flowCookieCleared := findCookie(tokRec2.Result().Cookies(), oidcFlowCookieName)
	require.NotNil(t, flowCookieCleared)
	assert.Equal(t, -1, flowCookieCleared.MaxAge)
}

func TestOIDCFlowCookieRejectsMismatchedVerifierAndCLIWithoutVerifier(t *testing.T) {
	fixture := newOIDCProviderFixture(t)
	authenticator := browserTestAuthenticator(t, fixture)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/auth/login?redirect_uri="+url.QueryEscape("https://paprika.example.com/auth/callback")+
			"&return_to="+url.QueryEscape("/observe/consent?rid=obs-1"), http.NoBody)
	rec := httptest.NewRecorder()
	authenticator.LoginHandler()(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var login LoginResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &login))
	flowCookie := findCookie(rec.Result().Cookies(), oidcFlowCookieName)
	require.NotNil(t, flowCookie)

	// Wrong verifier paired with a real state must fail closed.
	wrongBody, err := json.Marshal(TokenRequest{
		Code:         "auth-code",
		CodeVerifier: "wrong-verifier",
		RedirectURI:  "https://paprika.example.com/auth/callback",
		State:        login.State,
	})
	require.NoError(t, err)
	wrongRec := browserRequest(t, authenticator.TokenHandler(), "/auth/token", string(wrongBody), flowCookie)
	assert.Equal(t, http.StatusUnauthorized, wrongRec.Code)

	// Missing cookie with no codeVerifier fails closed.
	noCookieBody, err := json.Marshal(TokenRequest{
		Code:        "auth-code",
		RedirectURI: "https://paprika.example.com/auth/callback",
		State:       login.State,
	})
	require.NoError(t, err)
	noCookieRec := browserRequest(t, authenticator.TokenHandler(), "/auth/token", string(noCookieBody), nil)
	assert.Equal(t, http.StatusUnauthorized, noCookieRec.Code)

	// Non-browser (CLI) requests without codeVerifier still fail with 400.
	cliRec := performTokenRequest(t, authenticator, TokenRequest{
		Code:        "auth-code",
		RedirectURI: CLIRedirectURL,
		State:       login.State,
	})
	assert.Equal(t, http.StatusBadRequest, cliRec.Code)
}

func TestBrowserLoginRenewsConsentWhenCookieNearExpiry(t *testing.T) {
	fixture := newOIDCProviderFixture(t)
	authenticator := browserTestAuthenticator(t, fixture)
	authenticator.issuer = "https://accounts.google.com"
	now := time.Now().Truncate(time.Second)
	authenticator.sessions.now = func() time.Time { return now }
	fixture.tokenHandler = func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]interface{}{"id_token": fixture.signIDToken(t), "refresh_token": "refresh"})
	}
	cookie := responseCookie(t, browserLogin(t, authenticator, nil))

	// Advance to within 12 hours of the 7-day cookie expiry: interactive login should ask for a fresh refresh grant.
	now = now.Add(browserSessionTTL - 12*time.Hour)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/login", http.NoBody)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	authenticator.LoginHandler()(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var login LoginResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &login))
	authorize, err := url.Parse(login.URL)
	require.NoError(t, err)
	assert.Equal(t, "consent", authorize.Query().Get("prompt"))
}
