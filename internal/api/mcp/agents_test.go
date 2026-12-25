package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/cache"
)

const agentTestRedirect = "http://localhost:53682/callback?from=agent"

// agentSurface is one of the two surfaces people connect agents to, over a real
// HTTP mux, with a console that knows the test's people.
type agentSurface struct {
	*Server
	mux      *http.ServeMux
	auditor  *recordingAuditor
	clientID string
}

func newAgentSurface(t *testing.T, prefix string, store *cache.Cache, identities *IdentityStore) *agentSurface {
	t.Helper()
	console, err := auth.BuildAuthenticator(t.Context(), auth.Config{Enabled: true, TokenSecret: testSecret})
	require.NoError(t, err)
	auditor := &recordingAuditor{}
	cfg := ServerConfig{
		Registry:                     NewRegistry(),
		ConsoleAuthenticator:         console,
		Confirmer:                    NewConfirmer(store, time.Minute),
		Auditor:                      auditor,
		Cache:                        store,
		Identities:                   identities,
		Secret:                       testSecret,
		PublicURL:                    "https://paprika.example",
		AllowDynamicRegistrationOnly: true,
		AgentAuthorizer: auth.NewRBACAuthorizer([]auth.RBACRule{
			{Subjects: []string{"group:admins"}, Actions: []string{"admin"}, Resources: []string{"*"}, Namespaces: []string{"*"}},
			{Subjects: []string{"team-lead"}, Actions: []string{"admin"}, Resources: []string{"*"}, Namespaces: []string{"*"}, Projects: []string{"team"}},
			{Subjects: []string{"writer"}, Actions: []string{"write"}, Resources: []string{"*"}, Namespaces: []string{"*"}},
		}),
		RoutePrefix: prefix,
	}
	if prefix == "/observe" {
		cfg.ProtocolPath, cfg.Audience = "/observe/mcp", ObservabilityTokenAudience
		cfg.SupportedScopes, cfg.DisableConsoleResources = []Scope{ScopeObserve}, true
	}
	cfg.Authenticator = mustAudienceAuthenticator(t, testSecret, defaultString(cfg.Audience, MCPTokenAudience), testIssuer)
	srv, err := NewServer(cfg)
	require.NoError(t, err)
	surface := &agentSurface{Server: srv, mux: http.NewServeMux(), auditor: auditor}
	srv.RegisterOAuthRoutes(surface.mux)

	rec := postJSON(t, surface.mux, prefix+"/register", "", map[string]any{
		"redirect_uris": []string{agentTestRedirect}, "client_name": " Claude\u202e  Code\n",
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var registered map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &registered))
	assert.Equal(t, "Claude Code", registered["client_name"])
	surface.clientID, _ = registered["client_id"].(string)
	return surface
}

func defaultString(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func signedIn(t *testing.T, subject string, groups ...string) string {
	t.Helper()
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{
		Subject: subject, Email: subject + "@example.com", Name: subject, Groups: append([]string{}, groups...),
		Audience: auth.ConsoleAPIAudience, TTL: time.Hour, Secret: testSecret,
	})
	require.NoError(t, err)
	return token
}

// connect approves the agent as the holder of bearer and returns its tokens.
func (s *agentSurface) connect(t *testing.T, bearer string) tokenResponse {
	t.Helper()
	rec := postJSON(t, s.mux, s.routePrefix+"/authorize/consent", bearer, map[string]any{
		"client_id": s.clientID, "redirect_uri": agentTestRedirect, "code_challenge": pkceChallengeForFix1,
		"code_challenge_method": "S256", "scopes": s.scopesSupported()[:1],
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var approved consentResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &approved))
	destination, err := url.Parse(approved.RedirectTo)
	require.NoError(t, err)
	response := postForm(t, s.mux, s.routePrefix+"/token", url.Values{
		"grant_type": {"authorization_code"}, "client_id": {s.clientID}, "redirect_uri": {agentTestRedirect},
		"code": {destination.Query().Get("code")}, "code_verifier": {pkceVerifierForFix1},
	})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	return decodePair(t, response)
}

func decodePair(t *testing.T, response *httptest.ResponseRecorder) tokenResponse {
	t.Helper()
	var pair tokenResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &pair))
	return pair
}

func (s *agentSurface) renew(t *testing.T, clientID, refreshToken string) *httptest.ResponseRecorder {
	t.Helper()
	return postForm(t, s.mux, s.routePrefix+"/token", url.Values{
		"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {refreshToken},
	})
}

func (s *agentSurface) do(t *testing.T, method, path, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, s.routePrefix+path, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

func (s *agentSurface) list(t *testing.T, query, bearer string) agentListResponse {
	t.Helper()
	rec := s.do(t, http.MethodGet, "/agents"+query, bearer)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	var list agentListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	return list
}

func (s *agentSurface) groupsOf(t *testing.T, accessToken string) []string {
	t.Helper()
	principal, err := s.authenticator.Authenticate(ctxWithBearer(accessToken))
	require.NoError(t, err)
	return principal.Groups
}

func memoryStore(t *testing.T) *cache.Cache {
	t.Helper()
	store, err := cache.New(t.Context(), cache.Config{Backend: cache.BackendMemory})
	require.NoError(t, err)
	return store
}

// eachAgentSurface runs test for both surfaces on every storage backend.
func eachAgentSurface(t *testing.T, test func(t *testing.T, surface *agentSurface)) {
	t.Helper()
	stores := map[string]func(t *testing.T) *cache.Cache{
		"memory": memoryStore,
		"redis": func(t *testing.T) *cache.Cache {
			t.Helper()
			store, err := cache.New(t.Context(), cache.Config{Backend: cache.BackendRedis, RedisAddr: miniredis.RunT(t).Addr()})
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, store.Close()) })
			return store
		},
		"secret": func(t *testing.T) *cache.Cache {
			t.Helper()
			store, _ := persistentOAuthTestStore(t)
			return store
		},
	}
	for _, prefix := range []string{"/mcp", "/observe"} {
		for name, store := range stores {
			t.Run(strings.TrimPrefix(prefix, "/")+"/"+name, func(t *testing.T) {
				test(t, newAgentSurface(t, prefix, store(t), nil))
			})
		}
	}
}

func TestPeopleListAndEndTheirOwnAgents(t *testing.T) {
	eachAgentSurface(t, func(t *testing.T, s *agentSurface) {
		alice, bob := signedIn(t, "alice"), signedIn(t, "bob")
		before := time.Now().Add(-2 * time.Second)
		pair := s.connect(t, alice)
		s.connect(t, bob)

		list := s.list(t, "", alice)
		require.Len(t, list.Agents, 1, "one person's list must not show another's agents")
		agent := list.Agents[0]
		assert.Equal(t, "Claude Code", agent.ClientName)
		assert.Equal(t, s.clientID, agent.ClientID)
		assert.Equal(t, "http://localhost:53682", agent.ReturnsTo)
		assert.Equal(t, s.scopesSupported()[:1], agent.Scopes)
		assert.Equal(t, agentOwner{Subject: "alice", Email: "alice@example.com", Name: "alice"}, agent.Owner)
		assert.True(t, agent.Yours)
		assert.False(t, list.CanManageEveryone)
		assert.Equal(t, int64(86400), list.AccessTokenSeconds)
		for field, value := range map[string]string{
			"approvedAt": agent.ApprovedAt, "lastRenewedAt": agent.LastRenewedAt, "accessUntil": agent.AccessUntil, "expiresAt": agent.ExpiresAt,
		} {
			at, err := time.Parse(time.RFC3339, value)
			require.NoError(t, err, field)
			assert.True(t, at.After(before), field)
		}

		renewed := s.renew(t, s.clientID, pair.RefreshToken)
		require.Equal(t, http.StatusOK, renewed.Code, renewed.Body.String())
		pair = decodePair(t, renewed)
		again := s.list(t, "", alice)
		require.Len(t, again.Agents, 1)
		assert.Equal(t, agent.ID, again.Agents[0].ID, "an agent keeps its ID when it renews")
		assert.Equal(t, agent.ApprovedAt, again.Agents[0].ApprovedAt)

		// Someone else can't end it, and can't tell it exists.
		denied := s.do(t, http.MethodDelete, "/agents/"+agent.ID, bob)
		unknown := s.do(t, http.MethodDelete, "/agents/no-such-agent", bob)
		assert.Equal(t, http.StatusNotFound, denied.Code)
		assert.Equal(t, unknown.Body.String(), denied.Body.String())
		require.Len(t, s.list(t, "", alice).Agents, 1)

		ended := s.do(t, http.MethodDelete, "/agents/"+agent.ID, alice)
		require.Equal(t, http.StatusOK, ended.Code, ended.Body.String())
		var outcome agentEndedResponse
		require.NoError(t, json.Unmarshal(ended.Body.Bytes(), &outcome))
		assert.Equal(t, again.Agents[0].AccessUntil, outcome.AccessUntil)

		assert.Empty(t, s.list(t, "", alice).Agents)
		require.Len(t, s.list(t, "", bob).Agents, 1)
		refused := s.renew(t, s.clientID, pair.RefreshToken)
		assert.Equal(t, http.StatusBadRequest, refused.Code)
		assert.Contains(t, refused.Body.String(), "invalid_grant")
		_, err := s.authenticator.Authenticate(ctxWithBearer(pair.AccessToken))
		require.NoError(t, err, "what an ended agent already holds works until it expires, and the screen says so")
		assert.Equal(t, http.StatusNotFound, s.do(t, http.MethodDelete, "/agents/"+agent.ID, alice).Code)

		require.Len(t, s.auditor.events, 4)
		success := s.auditor.events[2]
		assert.True(t, success.Success)
		assert.Equal(t, "alice", success.Principal)
		assert.Equal(t, "delete", success.Action)
		assert.Equal(t, "agent_access", success.Resource)
		assert.Equal(t, agent.ID, success.Name)
		assert.Equal(t, map[string]string{
			"surface": s.routePrefix, "owner": "alice", "clientId": s.clientID, "clientName": "Claude Code", "accessUntil": outcome.AccessUntil,
		}, success.Extra)
		assert.False(t, s.auditor.events[0].Success)
		assert.Equal(t, "bob", s.auditor.events[0].Principal)
	})
}

func TestAgentsCannotManageAgentAccess(t *testing.T) {
	s := newAgentSurface(t, "/mcp", memoryStore(t), nil)
	pair := s.connect(t, signedIn(t, "alice", "admins"))
	id := s.list(t, "", signedIn(t, "alice")).Agents[0].ID
	for name, bearer := range map[string]string{"agent token": pair.AccessToken, "no token": "", "garbage": "nonsense"} {
		assert.Equal(t, http.StatusUnauthorized, s.do(t, http.MethodGet, "/agents", bearer).Code, name)
		assert.Equal(t, http.StatusUnauthorized, s.do(t, http.MethodDelete, "/agents/"+id, bearer).Code, name)
	}
	assert.Equal(t, http.StatusOK, s.renew(t, s.clientID, pair.RefreshToken).Code)
}

func TestOnlyAdminsManageEveryonesAgents(t *testing.T) {
	eachAgentSurface(t, func(t *testing.T, s *agentSurface) {
		pair := s.connect(t, signedIn(t, "alice"))
		s.connect(t, signedIn(t, "bob"))
		id := s.list(t, "", signedIn(t, "alice")).Agents[0].ID

		for _, bearer := range []string{signedIn(t, "bob"), signedIn(t, "writer"), signedIn(t, "team-lead")} {
			assert.Equal(t, http.StatusForbidden, s.do(t, http.MethodGet, "/agents?everyone=true", bearer).Code)
			assert.Equal(t, http.StatusNotFound, s.do(t, http.MethodDelete, "/agents/"+id, bearer).Code)
		}

		admin := signedIn(t, "root", "admins")
		assert.Empty(t, s.list(t, "", admin).Agents)
		everyone := s.list(t, "?everyone=true", admin)
		assert.True(t, everyone.CanManageEveryone)
		require.Len(t, everyone.Agents, 2)
		for _, agent := range everyone.Agents {
			assert.False(t, agent.Yours)
		}
		require.Equal(t, http.StatusOK, s.do(t, http.MethodDelete, "/agents/"+id, admin).Code)
		assert.Equal(t, http.StatusBadRequest, s.renew(t, s.clientID, pair.RefreshToken).Code)
		last := s.auditor.events[len(s.auditor.events)-1]
		assert.Equal(t, "root", last.Principal)
		assert.Equal(t, "alice", last.Extra["owner"])
	})
}

func TestRenewalUsesTheOwnersCurrentGroups(t *testing.T) {
	eachAgentSurface(t, func(t *testing.T, s *agentSurface) {
		now := time.Now()
		s.identities.now = func() time.Time { return now }
		pair := s.connect(t, signedIn(t, "alice", "deployers", "readers"))
		assert.Equal(t, []string{"deployers", "readers"}, s.groupsOf(t, pair.AccessToken))

		signIn := func(at time.Time, groups ...string) {
			require.NoError(t, s.identities.Record(t.Context(), &auth.Principal{Subject: "alice", Groups: groups, IssuedAt: at}))
		}
		renew := func() []string {
			response := s.renew(t, s.clientID, pair.RefreshToken)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			pair = decodePair(t, response)
			return s.groupsOf(t, pair.AccessToken)
		}

		assert.Equal(t, []string{"deployers", "readers"}, renew())

		// Removed from a group: the next sign-in says so, and the agent follows.
		now = now.Add(time.Hour)
		signIn(now, "readers")
		assert.Equal(t, []string{"readers"}, renew())

		// A credential from before the removal can't bring the group back.
		signIn(now.Add(-30*time.Minute), "deployers", "readers")
		assert.Equal(t, []string{"readers"}, renew())

		// Losing every group is not the same as having none recorded.
		now = now.Add(time.Hour)
		signIn(now)
		assert.Empty(t, renew())

		now = now.Add(time.Hour)
		signIn(now, "deployers")
		assert.Equal(t, []string{"deployers"}, renew(), "a new group counts too")

		s.connect(t, signedIn(t, "bob", "readers"))
		assert.Equal(t, []string{"deployers"}, renew(), "one person's sign-in must not change another's groups")
	})
}

// An agent's email counts as verified only while the last sign-in vouched for
// that same email.
func TestAgentsCarryAVerifiedEmail(t *testing.T) {
	eachAgentSurface(t, func(t *testing.T, s *agentSurface) {
		now := time.Now()
		s.identities.now = func() time.Time { return now }
		verified := func(accessToken string) bool {
			principal, err := s.authenticator.Authenticate(ctxWithBearer(accessToken))
			require.NoError(t, err)
			require.Equal(t, "alice@example.com", principal.Email)
			return principal.EmailVerified
		}
		pair := s.connect(t, signedIn(t, "alice"))
		assert.False(t, verified(pair.AccessToken), "nobody verified it")

		for _, step := range []struct {
			email    string
			verified bool
			want     bool
		}{
			{"alice@example.com", true, true},
			{"alice@example.com", false, false},
			{"other@example.com", true, false},
			{"Alice@example.com", true, true},
		} {
			now = now.Add(time.Hour)
			require.NoError(t, s.identities.Record(t.Context(), &auth.Principal{Subject: "alice", Email: step.email, EmailVerified: step.verified, IssuedAt: now}))
			response := s.renew(t, s.clientID, pair.RefreshToken)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			pair = decodePair(t, response)
			assert.Equal(t, step.want, verified(pair.AccessToken), "%+v", step)
		}
	})
}

func TestRenewalNeedsARecentSignIn(t *testing.T) {
	eachAgentSurface(t, func(t *testing.T, s *agentSurface) {
		now := time.Now()
		s.identities.now = func() time.Time { return now }
		pair := s.connect(t, signedIn(t, "alice", "readers"))

		now = now.Add(DefaultSignInMaxAge - time.Hour)
		response := s.renew(t, s.clientID, pair.RefreshToken)
		require.Equal(t, http.StatusOK, response.Code, "renewing does not itself count as a sign-in")
		pair = decodePair(t, response)

		now = now.Add(2 * time.Hour)
		response = s.renew(t, s.clientID, pair.RefreshToken)
		require.Equal(t, http.StatusBadRequest, response.Code)
		assert.JSONEq(t, `{"error":"invalid_grant","error_description":"sign in to Paprika again, then reconnect this client"}`, response.Body.String())

		// The grant is still the person's to see, and works again once they sign in.
		require.NoError(t, s.identities.Record(t.Context(), &auth.Principal{Subject: "alice", Groups: []string{"writers"}, IssuedAt: now}))
		response = s.renew(t, s.clientID, pair.RefreshToken)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Equal(t, []string{"writers"}, s.groupsOf(t, decodePair(t, response).AccessToken))
	})
}

// seedGrantFromBefore stores a grant exactly as the previous release wrote it.
func seedGrantFromBefore(t *testing.T, s *agentSurface, token string) {
	t.Helper()
	payload := fmt.Sprintf(`{"aud":%q,"client_id":%q,"sub":"alice","email":"alice@example.com","name":"alice","groups":["readers"],"scope":%q}`,
		s.audience, s.clientID, s.scopesSupported()[0])
	require.NoError(t, s.cache.Set(t.Context(), refreshKey(token), []byte(payload), time.Hour))
}

func TestGrantsFromBeforeKeepWorking(t *testing.T) {
	eachAgentSurface(t, func(t *testing.T, s *agentSurface) {
		now := time.Now()
		s.identities.now = func() time.Time { return now }
		const token = "a-token-from-the-previous-release"
		seedGrantFromBefore(t, s, token)

		listed := s.list(t, "", consoleOnlyBearer(t, "root", "admins"))
		assert.Empty(t, listed.Agents)
		everyone := s.list(t, "?everyone=true", consoleOnlyBearer(t, "root", "admins"))
		require.Len(t, everyone.Agents, 1, "it shows up before it renews")
		id := everyone.Agents[0].ID
		assert.NotContains(t, id, token)
		assert.Empty(t, everyone.Agents[0].ApprovedAt)
		assert.Empty(t, everyone.Agents[0].LastRenewedAt)

		// Nobody has signed in since the upgrade: it renews as before, for now.
		response := s.renew(t, s.clientID, token)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		pair := decodePair(t, response)
		assert.Equal(t, []string{"readers"}, s.groupsOf(t, pair.AccessToken))
		everyone = s.list(t, "?everyone=true", consoleOnlyBearer(t, "root", "admins"))
		require.Len(t, everyone.Agents, 1)
		assert.Equal(t, id, everyone.Agents[0].ID, "it keeps the ID it was first shown with")
		assert.NotEmpty(t, everyone.Agents[0].LastRenewedAt)

		// Its week starts at that first renewal and does not start again.
		now = now.Add(DefaultSignInMaxAge - time.Hour)
		response = s.renew(t, s.clientID, pair.RefreshToken)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		pair = decodePair(t, response)
		now = now.Add(2 * time.Hour)
		assert.Equal(t, http.StatusBadRequest, s.renew(t, s.clientID, pair.RefreshToken).Code)
	})
}

func TestGrantFromBeforeFollowsAKnownSignInAndCanBeEnded(t *testing.T) {
	eachAgentSurface(t, func(t *testing.T, s *agentSurface) {
		seedGrantFromBefore(t, s, "first")
		alice := signedIn(t, "alice", "deployers")
		id := s.list(t, "", alice).Agents[0].ID // opening the page counts as a sign-in
		response := s.renew(t, s.clientID, "first")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Equal(t, []string{"deployers"}, s.groupsOf(t, decodePair(t, response).AccessToken))
		require.Equal(t, http.StatusOK, s.do(t, http.MethodDelete, "/agents/"+id, alice).Code)

		seedGrantFromBefore(t, s, "second")
		id = s.list(t, "", alice).Agents[0].ID
		ended := s.do(t, http.MethodDelete, "/agents/"+id, alice)
		require.Equal(t, http.StatusOK, ended.Code)
		var outcome agentEndedResponse
		require.NoError(t, json.Unmarshal(ended.Body.Bytes(), &outcome))
		until, err := time.Parse(time.RFC3339, outcome.AccessUntil)
		require.NoError(t, err)
		assert.WithinDuration(t, time.Now().Add(s.accessTTL), until, 5*time.Second, "an undated token can last a full lifetime")
		assert.Equal(t, http.StatusBadRequest, s.renew(t, s.clientID, "second").Code)
	})
}

// consoleOnlyBearer signs in as an administrator without touching alice.
func consoleOnlyBearer(t *testing.T, subject string, groups ...string) string {
	t.Helper()
	return signedIn(t, subject, groups...)
}

// However ending and renewing interleave, an agent that was told it ended must
// have no token left that renews.
func TestEndingWinsAgainstRenewing(t *testing.T) {
	eachAgentSurface(t, func(t *testing.T, s *agentSurface) {
		alice := signedIn(t, "alice")
		for round := range 12 {
			pair := s.connect(t, alice)
			id := s.list(t, "", alice).Agents[0].ID
			held := pair.RefreshToken
			start := make(chan struct{})
			var ending atomic.Bool
			var wg sync.WaitGroup
			wg.Go(func() {
				<-start
				// Bounded once the grant has ended, so a renewal that outlives it
				// fails the assertions below instead of hanging.
				for after := 0; after < 3; {
					if ending.Load() {
						after++
					}
					response := s.renew(t, s.clientID, held)
					if response.Code == http.StatusServiceUnavailable {
						continue // storage contention, and the token is still good
					}
					if response.Code != http.StatusOK {
						return
					}
					held = decodePair(t, response).RefreshToken
				}
			})
			var ended *httptest.ResponseRecorder
			wg.Go(func() {
				<-start
				defer ending.Store(true)
				for {
					if ended = s.do(t, http.MethodDelete, "/agents/"+id, alice); ended.Code != http.StatusServiceUnavailable {
						return
					}
				}
			})
			close(start)
			wg.Wait()
			require.Equal(t, http.StatusOK, ended.Code, "round %d: %s", round, ended.Body.String())
			assert.Equal(t, http.StatusBadRequest, s.renew(t, s.clientID, held).Code, "round %d", round)
			require.Empty(t, s.list(t, "", alice).Agents, "round %d", round)
		}
	})
}

func TestAgentAccessStorageOutageIsReported(t *testing.T) {
	store, objects := persistentOAuthTestStore(t)
	s := newAgentSurface(t, "/mcp", store, nil)
	alice := signedIn(t, "alice")
	pair := s.connect(t, alice)
	id := s.list(t, "", alice).Agents[0].ID

	objects.failUpdate.Store(true)
	assert.Equal(t, http.StatusServiceUnavailable, s.do(t, http.MethodDelete, "/agents/"+id, alice).Code)
	last := s.auditor.events[len(s.auditor.events)-1]
	assert.False(t, last.Success)
	assert.Equal(t, "storage unavailable", last.Error)
	objects.fail.Store(true)
	assert.Equal(t, http.StatusServiceUnavailable, s.do(t, http.MethodGet, "/agents", alice).Code)
	objects.fail.Store(false)
	objects.failUpdate.Store(false)
	assert.Equal(t, http.StatusOK, s.renew(t, s.clientID, pair.RefreshToken).Code)
}

// An identity store that can't answer must not fall back to the saved groups.
func TestRenewalWaitsForUnavailableIdentities(t *testing.T) {
	identityCache, objects := persistentOAuthTestStore(t)
	s := newAgentSurface(t, "/mcp", memoryStore(t), NewIdentityStore(identityCache, 0))
	pair := s.connect(t, signedIn(t, "alice", "readers"))
	objects.fail.Store(true)
	response := s.renew(t, s.clientID, pair.RefreshToken)
	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.Equal(t, "5", response.Header().Get("Retry-After"))
	objects.fail.Store(false)
	assert.Equal(t, http.StatusOK, s.renew(t, s.clientID, pair.RefreshToken).Code)
}

func TestSurfacesSharingIdentitiesAgreeOnGroups(t *testing.T) {
	shared := NewIdentityStore(memoryStore(t), 0)
	fleet := newAgentSurface(t, "/mcp", memoryStore(t), shared)
	observe := newAgentSurface(t, "/observe", memoryStore(t), shared)
	alice := signedIn(t, "alice", "deployers")
	fleetPair, observePair := fleet.connect(t, alice), observe.connect(t, alice)
	require.Len(t, fleet.list(t, "", alice).Agents, 1)
	require.Len(t, observe.list(t, "", alice).Agents, 1)

	require.NoError(t, shared.Record(t.Context(), &auth.Principal{Subject: "alice", Groups: []string{"readers"}, IssuedAt: time.Now()}))
	assert.Equal(t, []string{"readers"}, fleet.groupsOf(t, decodePair(t, fleet.renew(t, fleet.clientID, fleetPair.RefreshToken)).AccessToken))
	assert.Equal(t, []string{"readers"}, observe.groupsOf(t, decodePair(t, observe.renew(t, observe.clientID, observePair.RefreshToken)).AccessToken))
}

func TestPendingRequestCarriesTheClientsOwnName(t *testing.T) {
	s := newAgentSurface(t, "/mcp", memoryStore(t), nil)
	query := url.Values{
		"client_id": {s.clientID}, "redirect_uri": {agentTestRedirect}, "response_type": {"code"},
		"code_challenge": {pkceChallengeForFix1}, "code_challenge_method": {"S256"},
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/authorize?"+query.Encode(), nil)
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	destination, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	pending := s.do(t, http.MethodGet, "/authorize/pending?rid="+url.QueryEscape(destination.Query().Get("rid")), signedIn(t, "alice"))
	require.Equal(t, http.StatusOK, pending.Code, pending.Body.String())
	var body pendingAuthzResponse
	require.NoError(t, json.Unmarshal(pending.Body.Bytes(), &body))
	assert.Equal(t, "Claude Code", body.ClientName)
	assert.Equal(t, s.clientID, body.ClientID)
}

func TestCleanClientName(t *testing.T) {
	for raw, want := range map[string]string{
		"":                             "",
		"Claude Code":                  "Claude Code",
		"  two\t\nlines  ":             "two lines",
		"evil\u202egnp.exe\u200b":      "evilgnp.exe",
		"\x1b[31mred\x00":              "[31mred",
		"bad\xffutf8":                  "badutf8",
		"Zoë 日本語 🌶":                    "Zoë 日本語 🌶",
		strings.Repeat("é", 200):       strings.Repeat("é", maxClientNameRunes),
		strings.Repeat("a", 63) + " b": strings.Repeat("a", 63),
	} {
		assert.Equal(t, want, cleanClientName(raw), "%q", raw)
	}
}

func TestRedirectOriginLeavesOutThePath(t *testing.T) {
	assert.Equal(t, "https://claude.ai", redirectOrigin("https://claude.ai/api/mcp/auth_callback?x=1"))
	assert.Equal(t, "http://[::1]:9000", redirectOrigin("http://[::1]:9000/callback"))
	assert.Empty(t, redirectOrigin("https://"+strings.Repeat("a", 300)+"/callback"))
	assert.Empty(t, redirectOrigin("::"))
}
