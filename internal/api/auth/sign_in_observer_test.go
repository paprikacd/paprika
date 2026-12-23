package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// The observer is what keeps a person's groups current for the agents they let
// in, so it has to hear every sign-in and every session renewal.
func TestSignInObserverHearsLoginAndRenewal(t *testing.T) {
	fixture := newOIDCProviderFixture(t)
	issued := time.Now().Add(-time.Minute).Truncate(time.Second)
	groups := []string{"writers"}
	fixture.tokenHandler = func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]interface{}{
			"id_token":      fixture.signIDTokenClaims(t, map[string]interface{}{"groups": groups, "iat": issued.Unix()}),
			"refresh_token": "provider-refresh", "expires_in": 3600, "token_type": "Bearer",
		})
	}
	authenticator := browserTestAuthenticator(t, fixture)
	var seen []*Principal
	authenticator.ObserveSignIns(func(_ context.Context, p *Principal) { seen = append(seen, p) })

	login := browserLogin(t, authenticator, nil)
	require.Equal(t, http.StatusOK, login.Code)
	require.Len(t, seen, 1)
	assert.Equal(t, "test-user", seen[0].Subject)
	assert.Equal(t, []string{"writers"}, seen[0].Groups)
	assert.True(t, issued.Equal(seen[0].IssuedAt))

	groups = []string{"readers"}
	refresh := browserRequest(t, authenticator.RefreshHandler(), "/auth/refresh", "", responseCookie(t, login))
	require.Equal(t, http.StatusOK, refresh.Code)
	require.Len(t, seen, 2)
	assert.Equal(t, []string{"readers"}, seen[1].Groups)
}

func TestSignInObserverIgnoresRejectedLogins(t *testing.T) {
	fixture := newOIDCProviderFixture(t)
	fixture.tokenHandler = func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]interface{}{"id_token": fixture.signIDTokenClaims(t, map[string]interface{}{"aud": "someone-else"})})
	}
	authenticator := browserTestAuthenticator(t, fixture)
	authenticator.ObserveSignIns(func(context.Context, *Principal) { t.Error("a rejected login was reported") })
	assert.NotEqual(t, http.StatusOK, browserLogin(t, authenticator, nil).Code)
}

func TestSignInObserverHearsBasicLogin(t *testing.T) {
	const secret = "basic-login-test-secret"
	hash, err := bcrypt.GenerateFromPassword([]byte("correct"), bcrypt.MinCost)
	require.NoError(t, err)
	var seen []*Principal
	handler := BasicLoginHandler(BasicAuthConfig{Username: "admin", PasswordHash: string(hash)}, []byte(secret), func(_ context.Context, p *Principal) {
		seen = append(seen, p)
	})
	attempt := func(password string) *httptest.ResponseRecorder {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/auth/basic-login",
			strings.NewReader(`{"username":"admin","password":"`+password+`"}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler(response, request)
		return response
	}

	assert.NotEqual(t, http.StatusOK, attempt("wrong").Code)
	assert.Empty(t, seen)
	require.Equal(t, http.StatusOK, attempt("correct").Code)
	require.Len(t, seen, 1)
	assert.Equal(t, "admin", seen[0].Subject)
	assert.Equal(t, []string{"users"}, seen[0].Groups)
	assert.WithinDuration(t, time.Now(), seen[0].IssuedAt, time.Minute)
}
