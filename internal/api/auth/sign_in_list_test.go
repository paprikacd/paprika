package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func signInList(t *testing.T, subjects ...string) *SignInList {
	t.Helper()
	list, err := NewSignInList(subjects, []string{"user:owner@example.com"})
	require.NoError(t, err)
	return list
}

func TestSignInListCheck(t *testing.T) {
	t.Parallel()
	list := signInList(t, "user:sam@example.com", "group:platform", "1234").Letting("admin")
	person := func(email string, verified bool) *Principal {
		return &Principal{Subject: "9", Email: email, EmailVerified: verified}
	}
	for name, tt := range map[string]struct {
		list    *SignInList
		person  *Principal
		allowed bool
	}{
		"no list":                {nil, person("any@example.com", false), true},
		"a listed email":         {list, person("Sam@Example.com", true), true},
		"an unverified email":    {list, person("sam@example.com", false), false},
		"another email":          {list, person("sam@example.org", true), false},
		"a listed group":         {list, &Principal{Subject: "9", Groups: []string{"platform"}}, true},
		"another group":          {list, &Principal{Subject: "9", Groups: []string{"platforms"}}, false},
		"a listed subject":       {list, &Principal{Subject: "1234"}, true},
		"an owner":               {list, person("owner@example.com", true), true},
		"the server's own":       {list, &Principal{Subject: "admin"}, true},
		"nobody":                 {list, &Principal{}, false},
		"an email as a subject":  {list, &Principal{Subject: "user:sam@example.com"}, false},
		"an agent of a stranger": {list, &Principal{Subject: "9", Email: "x@example.com", EmailVerified: true, Agent: "sam@example.com"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := tt.list.Check(tt.person)
			if tt.allowed {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, ErrNotOnSignInList)
			require.ErrorIs(t, err, ErrUnauthenticated)
		})
	}
}

// A mistake in the list must stop the deploy, not open or shut the door.
func TestNewSignInListRefusesMistakes(t *testing.T) {
	t.Parallel()
	list, err := NewSignInList(nil, []string{"user:owner@example.com"})
	require.NoError(t, err)
	assert.Nil(t, list, "owners alone don't make a list")
	for _, subject := range []string{"", " user:sam@example.com", "*", "user:*", "user:*@example.com", "sam@example.com", "user:sam", "user:", "group:", "ci:github:a/b"} {
		_, err := NewSignInList([]string{subject}, nil)
		require.Error(t, err, subject)
		_, err = NewSignInList([]string{"user:sam@example.com"}, []string{subject})
		require.Error(t, err, "as an owner: "+subject)
	}
}

func TestSignInListGuardsOIDC(t *testing.T) {
	fixture := newOIDCProviderFixture(t)
	email := "stranger@example.com"
	fixture.tokenHandler = func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]interface{}{
			"id_token":      fixture.signIDTokenClaims(t, map[string]interface{}{"email": email, "email_verified": true}),
			"refresh_token": "provider-refresh", "expires_in": 3600, "token_type": "Bearer",
		})
	}
	authenticator := browserTestAuthenticator(t, fixture)
	signIns := 0
	authenticator.ObserveSignIns(func(context.Context, *Principal) { signIns++ })
	bearer := func() error {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
		request.Header.Set("Authorization", "Bearer "+fixture.signIDTokenClaims(t, map[string]interface{}{"email": email, "email_verified": true}))
		_, err := authenticator.Authenticate(WithRequest(t.Context(), request))
		return err
	}

	// A stranger who is signed in when the list arrives.
	before := browserLogin(t, authenticator, nil)
	require.Equal(t, http.StatusOK, before.Code)
	session := responseCookie(t, before)
	require.NoError(t, bearer())
	require.Equal(t, 1, signIns)
	// Someone this provider calls "test-user" isn't the password user of that name.
	authenticator.Only(signInList(t, "user:sam@example.com").Letting("test-user"))

	require.ErrorIs(t, bearer(), ErrNotOnSignInList)
	refresh := browserRequest(t, authenticator.RefreshHandler(), "/auth/refresh", "", session)
	assert.Equal(t, http.StatusUnauthorized, refresh.Code)
	assert.Negative(t, responseCookie(t, refresh).MaxAge, "the session is over")
	login := browserLogin(t, authenticator, nil)
	assert.Equal(t, http.StatusForbidden, login.Code)
	assert.Equal(t, "sign-in-list", login.Header().Get(refusedHeader))
	assert.Contains(t, login.Body.String(), "sign-in list")
	assert.NotContains(t, login.Body.String(), "idToken")
	assert.Empty(t, login.Result().Cookies())
	assert.Equal(t, 1, signIns, "nobody signed in")

	for _, listed := range []string{"sam@example.com", "owner@example.com"} {
		email = listed
		require.NoError(t, bearer())
		again := browserLogin(t, authenticator, nil)
		require.Equal(t, http.StatusOK, again.Code)
		require.Equal(t, http.StatusOK, browserRequest(t, authenticator.RefreshHandler(), "/auth/refresh", "", responseCookie(t, again)).Code)
	}
}

func TestSignInListGuardsTokensAlreadyIssued(t *testing.T) {
	t.Parallel()
	secret := []byte("sign-in-list-test-secret")
	authenticator, err := BuildAuthenticator(t.Context(), Config{Enabled: true, TokenSecret: secret, Roles: &RoleConfig{SignIns: signInList(t, "user:sam@example.com").Letting("admin")}})
	require.NoError(t, err)
	for name, tt := range map[string]struct {
		opts    TokenOptions
		allowed bool
	}{
		"a stranger":        {TokenOptions{Subject: "9", Email: "x@example.com", EmailVerified: true}, false},
		"a stranger's bot":  {TokenOptions{Subject: "9", Email: "x@example.com", EmailVerified: true, Agent: "bot"}, false},
		"someone listed":    {TokenOptions{Subject: "1", Email: "sam@example.com", EmailVerified: true, Agent: "bot"}, true},
		"the password user": {TokenOptions{Subject: "admin", Email: "admin@paprika.cd"}, true},
	} {
		tt.opts.Audience, tt.opts.Secret, tt.opts.TTL = ConsoleAPIAudience, secret, time.Hour
		token, err := IssueTokenWithOptions(tt.opts)
		require.NoError(t, err)
		for range 2 { // The second may come from the cache.
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
			request.Header.Set("Authorization", "Bearer "+token)
			_, err = authenticator.Authenticate(WithRequest(t.Context(), request))
			if tt.allowed {
				require.NoError(t, err, name)
			} else {
				require.ErrorIs(t, err, ErrNotOnSignInList, name)
			}
		}
	}
}
