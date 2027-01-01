package mcp

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/benebsworth/paprika/internal/api/auth"
)

// Default token lifetimes, used whenever ServerConfig.AccessTTL /
// ServerConfig.RefreshTTL is left zero. These match the design spec's
// defaults for --mcp-access-token-ttl and --mcp-refresh-token-ttl.
const (
	defaultAccessTTL  = 24 * time.Hour
	defaultRefreshTTL = 30 * 24 * time.Hour

	// authCodeTTL is deliberately short: an authorization code is meant to
	// be exchanged within the same browser round trip, not held onto.
	authCodeTTL = 5 * time.Minute

	// pendingAuthzTTL bounds how long a stashed pre-consent authorize
	// request (see pendingAuthzRecord) survives before the consent page must
	// have fetched it. Unlike authCodeTTL it cannot be a single-round-trip
	// lifetime: the round trip it covers includes the console login when the
	// user has no session yet — on deployments where the only interactive
	// login is OIDC (basic auth off), a first-time user picks an account,
	// maybe does 2FA, and only then reaches the consent page. Five minutes
	// turned that routine path into "invalid or expired". Ten matches a
	// realistic OIDC round trip. The record is pre-consent input
	// (client_id, redirect_uri, challenge, state) — nothing minted yet, so
	// the longer window exposes a stashed parameter set, not a grant.
	pendingAuthzTTL = 10 * time.Minute

	// minCodeVerifierLength and maxCodeVerifierLength are RFC 7636 section
	// 4.1's fixed bounds on a PKCE code_verifier's length.
	minCodeVerifierLength = 43
	maxCodeVerifierLength = 128

	// maxAuthorizeStateLen, maxAuthorizeScopeLen, maxAuthorizeChallengeLen,
	// and maxAuthorizeChallengeMethodLen bound the query params
	// redirectToConsent will ever copy into a pendingAuthzRecord and write
	// to the shared cache.
	//
	// Fix round 3, Finding 1: before this, state and scope were stashed
	// verbatim, from an UNAUTHENTICATED caller, with no length cap at all —
	// a single GET with a 500,000-byte state produced a 500KB+ cache entry.
	// That cache also holds live authorization codes and refresh tokens, so
	// under maxmemory + LRU this is an eviction primitive against real
	// grants, and on the in-memory backend it is worse: MemoryCache.Get
	// never deletes an expired-but-unread entry, so nothing ever reaps it —
	// a permanent leak. code_challenge and code_challenge_method are
	// unauthenticated caller input too and were equally unbounded, so they
	// are capped here for the same reason, using RFC 7636 section 4.1's own
	// bound for the former (a legitimate code_challenge is 43-128 chars)
	// and a generous allowance for the latter (the only value the flow ever
	// accepts past this point is "S256").
	maxAuthorizeStateLen           = 512
	maxAuthorizeScopeLen           = 512
	maxAuthorizeChallengeLen       = maxCodeVerifierLength
	maxAuthorizeChallengeMethodLen = 32
)

// defaultDuration returns d if it is non-zero, else fallback. It centralises
// the "config left this TTL unset" rule so NewServer's defaulting for
// AccessTTL/RefreshTTL has one implementation.
func defaultDuration(d, fallback time.Duration) time.Duration {
	if d == 0 {
		return fallback
	}
	return d
}

// MCPTokenAudience is the audience every token this file mints carries. It
// is what stops an MCP access token being replayed against the console API
// (which requires a distinct audience) and vice versa — see
// TestIssuedAccessTokenCarriesMCPAudience. Exported so Task 15's
// buildMCPHandlers (cmd/main.go) can build the MCP server's Authenticator
// against the exact same audience this package mints tokens for, without
// duplicating the literal string across packages.
const MCPTokenAudience = "paprika-mcp"

// ObservabilityTokenAudience is the audience the observability gateway's
// MCP surface mints and verifies. It is a third audience alongside
// paprika-api (console) and paprika-mcp (fleet MCP): the gateway's backends
// and tools are a separate trust domain from the delivery fleet, so a token
// minted for either existing surface must not be replayable against the
// gateway even though all three share the deployment's HMAC secret.
//
//nolint:gosec // G101 false positive: an OAuth audience identifier, not a credential.
const ObservabilityTokenAudience = "paprika-observability"

// defaultRoutePrefix is where the console MCP surface mounts: the protocol
// handler at /mcp, the OAuth endpoints at /mcp/…, and (for backward
// compatibility with clients that resolve discovery from the host root) the
// well-known metadata at /.well-known/….
const defaultRoutePrefix = "/mcp"

// RegisterOAuthRoutes wires the MCP OAuth 2.1 authorization surface —
// protected-resource metadata (RFC 9728), authorization-server metadata
// (RFC 8414), the authorization endpoint, and the token endpoint — onto mux.
//
// Identity for the authorization endpoint is derived by reusing this same
// Server's own Authenticator (the SelfSignedAuthenticator validating
// Paprika's HS256 bearer tokens). Those tokens only exist once a human has
// already completed Paprika's existing Google OIDC login (GET /auth/login,
// POST /auth/token — internal/api/auth), so authenticating here is exactly
// "reusing the existing Google OIDC login for identity" without this
// package reaching into the OIDC package directly or duplicating its
// client-secret handling.
func (s *Server) RegisterOAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc(s.routePrefix+"/authorize", s.handleAuthorize)
	mux.HandleFunc(s.routePrefix+"/authorize/pending", s.handleAuthorizePending)
	mux.HandleFunc(s.routePrefix+"/authorize/consent", s.handleAuthorizeConsent)
	mux.HandleFunc(s.routePrefix+"/token", s.handleToken)
	mux.HandleFunc(s.routePrefix+"/register", s.handleRegister)
	mux.HandleFunc("GET "+s.routePrefix+"/agents", s.consoleOnly(s.handleListAgents))
	mux.HandleFunc("DELETE "+s.routePrefix+"/agents/{id}", s.consoleOnly(s.handleEndAgent))
	// Well-known metadata lives under this server's route prefix
	// (<prefix>/.well-known/…): RFC 9728 metadata is whatever absolute URL the
	// 401 challenge's resource_metadata parameter names, and writeUnauthenticated
	// points at this prefix-derived location. That lets several MCP surfaces
	// share one hostname (the console at /mcp, the observability gateway at
	// /observe) without their discovery documents colliding.
	mux.HandleFunc(s.routePrefix+"/.well-known/oauth-protected-resource", s.handleProtectedResourceMetadata)
	mux.HandleFunc(s.routePrefix+"/.well-known/oauth-authorization-server", s.handleAuthorizationServerMetadata)
	// RFC 9728 inserts the well-known segment before the resource path;
	// RFC 8414 does the same for a path-qualified authorization issuer.
	// Keep the prefixed aliases above for existing clients and ingress rules.
	mux.HandleFunc("/.well-known/oauth-protected-resource"+s.protocolPath, s.handleProtectedResourceMetadata)
	if s.routePrefix != defaultRoutePrefix {
		mux.HandleFunc("/.well-known/oauth-authorization-server"+s.routePrefix, s.handleAuthorizationServerMetadata)
	}
	// The default surface additionally serves the host-root well-knowns its
	// challenges always have: clients that predate the prefix-derived
	// resource_metadata URL resolve metadata from the resource origin's root.
	if s.routePrefix == defaultRoutePrefix {
		mux.HandleFunc("/.well-known/oauth-protected-resource", s.handleProtectedResourceMetadata)
		mux.HandleFunc("/.well-known/oauth-authorization-server", s.handleAuthorizationServerMetadata)
	}
}

// handleRegister implements RFC 7591 dynamic client registration for public
// (PKCE-only, no secret) clients. Real MCP connectors — Claude, Codex —
// register at connect time instead of being statically configured; the
// issued client_id only ever unlocks the redirect URIs it was registered
// with, and each URI must be a loopback (localhost/127.0.0.1/[::1], any
// port) or an https:// URL, so a registered client can never mint a code
// that lands on plain-HTTP off-box infrastructure.
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeOAuthError(w, http.StatusMethodNotAllowed, "invalid_request", "POST only")
		return
	}
	if !s.registrationLimit.Allow() {
		w.Header().Set("Retry-After", "1")
		writeOAuthError(w, http.StatusTooManyRequests, "temporarily_unavailable", "client registration is temporarily rate limited")
		return
	}
	var req registrationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "malformed registration request")
		return
	}
	req.RedirectURIs = withoutPrivateSchemes(req.RedirectURIs)
	if errText := req.validate(); errText != "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", errText)
		return
	}

	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "client id generation failed")
		return
	}
	clientID := "paprika-" + base64.RawURLEncoding.EncodeToString(raw)

	clientName := cleanClientName(req.ClientName)
	if err := s.registerDynamicClient(r.Context(), clientID, req.RedirectURIs, clientName); err != nil {
		w.Header().Set("Retry-After", "60")
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "client registration storage is temporarily unavailable")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"client_id":                  clientID,
		"client_id_issued_at":        time.Now().Unix(),
		"redirect_uris":              req.RedirectURIs,
		"client_name":                clientName,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

// registrationRequest is the RFC 7591 client metadata document posted to
// /mcp/register.
//
//nolint:tagliatelle // RFC 7591 mandates snake_case field names.
type registrationRequest struct {
	RedirectURIs            []string `json:"redirect_uris"`
	ClientName              string   `json:"client_name,omitempty"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method,omitempty"`
}

// validate returns a human-readable rejection or empty when the request is
// acceptable: at least one redirect URI, all loopback/http(s)-safe, and a
// public (secret-less) client.
func (r registrationRequest) validate() string {
	if len(r.RedirectURIs) == 0 {
		return "redirect_uris is required"
	}
	if r.TokenEndpointAuthMethod != "" && r.TokenEndpointAuthMethod != "none" {
		return "only public clients (token_endpoint_auth_method=none) are supported"
	}
	for _, uri := range r.RedirectURIs {
		if !redirectURIAllowedForRegistration(uri) {
			return "redirect_uris must be loopback http(s) or https"
		}
	}
	return ""
}

// dynClientCap bounds registered dynamic clients — registration is
// unauthenticated, so the map cannot grow without limit.
const dynClientCap = 4096

// Public DCR requests share a bounded bucket; interactive clients register
// infrequently, and no untrusted peer/header-derived map keys are retained.
const (
	registrationRatePerSecond = 5
	registrationRateBurst     = 10
)

// withoutPrivateSchemes leaves out the redirect URIs that belong to an app's
// own scheme, such as cursor://, when the client also gives a web address.
// Cursor registers all of its callbacks in one request and signs in through
// whichever is registered, so refusing the whole request kept it out. RFC 7591
// section 2 lets the server register less than it was asked, and the response
// says what was kept. A left-out URI is not registered: no authorization code
// is ever sent to it. A client with nothing else keeps its list, so validate
// refuses it, and any plain-HTTP address off this computer is still refused.
func withoutPrivateSchemes(uris []string) []string {
	kept := make([]string, 0, len(uris))
	for _, raw := range uris {
		if u, err := url.Parse(raw); err != nil || u.Scheme == "http" || u.Scheme == "https" {
			kept = append(kept, raw)
		}
	}
	if len(kept) == 0 {
		return uris
	}
	return kept
}

// redirectURIAllowedForRegistration restricts dynamically-registered
// redirect URIs to loopback http(s) (any port — local clients bind
// ephemeral listeners) or https:// on any host. Plain-HTTP off-box
// redirects are refused: they would exfiltrate authorization codes.
func redirectURIAllowedForRegistration(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	host := u.Hostname()
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// consentPath is documented on Server.consentPath: where a browser lacking a
// console credential is redirected from GET <prefix>/authorize. The console
// SPA's consent page serves every surface (the observability gateway hands over
// to it) and collects explicit user consent before POSTing to
// <prefix>/authorize/consent.

// protectedResourceMetadata is the RFC 9728 document a client fetches after
// receiving this server's 401 WWW-Authenticate challenge (writeUnauthenticated).
//
//nolint:tagliatelle // RFC 9728 mandates these exact snake_case field names.
type protectedResourceMetadata struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
}

func (s *Server) handleProtectedResourceMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, protectedResourceMetadata{
		Resource:             s.publicURL + s.protocolPath,
		AuthorizationServers: []string{s.authorizationIssuer()},
		ScopesSupported:      s.scopesSupported(),
	})
}

// authorizationIssuer keeps independent OAuth surfaces independently
// discoverable. Advertising the host origin for /observe would send clients
// to the fleet's root metadata, registration endpoint and token audience.
// The existing fleet issuer remains unchanged for compatibility. The JWT
// issuer remains the deployment origin; audience validation separates tokens.
func (s *Server) authorizationIssuer() string {
	if s.routePrefix == defaultRoutePrefix {
		return s.publicURL
	}
	return s.publicURL + s.routePrefix
}

// scopesSupported is this authorization server's advertised scope set as
// strings — ServerConfig.SupportedScopes (read+write by default,
// [paprika:observe] with optional Insights authoring on the observability gateway). Every place discovery
// metadata names the granted scopes reads through this one method so the
// advertised set can never drift from the set consent and token minting
// actually enforce.
func (s *Server) scopesSupported() []string {
	out := make([]string, len(s.supportedScopes))
	for i, sc := range s.supportedScopes {
		out[i] = string(sc)
	}
	return out
}

// authorizationServerMetadata is the RFC 8414 document naming Paprika as its
// own authorization server — see the design spec's "Paprika is already an
// authorization server" note.
//
//nolint:tagliatelle // RFC 8414 mandates these exact snake_case field names.
type authorizationServerMetadata struct {
	Issuer                        string   `json:"issuer"`
	AuthorizationEndpoint         string   `json:"authorization_endpoint"`
	TokenEndpoint                 string   `json:"token_endpoint"`
	RegistrationEndpoint          string   `json:"registration_endpoint,omitempty"`
	ResponseTypesSupported        []string `json:"response_types_supported"`
	GrantTypesSupported           []string `json:"grant_types_supported"`
	CodeChallengeMethodsSupported []string `json:"code_challenge_methods_supported"`
	TokenEndpointAuthMethods      []string `json:"token_endpoint_auth_methods_supported"`
	ScopesSupported               []string `json:"scopes_supported"`
}

func (s *Server) handleAuthorizationServerMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, authorizationServerMetadata{
		Issuer:                        s.authorizationIssuer(),
		AuthorizationEndpoint:         s.publicURL + s.routePrefix + "/authorize",
		TokenEndpoint:                 s.publicURL + s.routePrefix + "/token",
		RegistrationEndpoint:          s.publicURL + s.routePrefix + "/register",
		ResponseTypesSupported:        []string{"code"},
		GrantTypesSupported:           []string{"authorization_code", "refresh_token"},
		CodeChallengeMethodsSupported: []string{"S256"},
		TokenEndpointAuthMethods:      []string{"none"},
		ScopesSupported:               s.scopesSupported(),
	})
}

// authCodeRecord is what an authorization code resolves to in the cache,
// under authCodeKey. It carries everything the token endpoint needs to
// finish an authorization_code exchange without re-deriving it: the
// principal identity, the granted scope, and the exact redirect_uri and PKCE
// challenge the code was issued against, both of which RFC 6749/7636 require
// the token endpoint to re-verify rather than trust the client's second
// request blindly.
//
//nolint:tagliatelle // internal cache-only serialization; snake_case matches the OAuth field names it mirrors.
type authCodeRecord struct {
	Audience string `json:"aud"`
	Subject  string `json:"sub"`
	Email    string `json:"email"`
	Name     string `json:"name"`
	// Fresh grants always store a non-nil slice, including an empty group set.
	// Nil is reserved for pre-upgrade cache entries with legacy token behavior.
	Groups        []string `json:"groups"`
	Scope         string   `json:"scope"`
	RedirectURI   string   `json:"redirect_uri"`
	CodeChallenge string   `json:"code_challenge"`
	ClientID      string   `json:"client_id"`
	// GroupsAsOf is when Groups were current, and ApprovedAt when the person
	// approved the client, both in Unix seconds.
	GroupsAsOf int64 `json:"groups_as_of,omitempty"`
	ApprovedAt int64 `json:"approved_at,omitempty"`
	// EmailVerified is what the sign-in provider said about Email.
	EmailVerified bool `json:"email_verified,omitempty"`
}

// handleAuthorize implements the authorization_code + PKCE authorization
// endpoint. Authentication runs FIRST, before any request validation
// (response_type, client_id, redirect_uri, PKCE).
//
// A caller that does NOT look like a browser (no "text/html" in Accept) and
// fails authentication gets an identical 401 regardless of what else is
// wrong or right about the request, so an unauthenticated JSON/API probe can
// never distinguish a registered redirect_uri from an unregistered one, or a
// valid client_id from an invalid one, by status code, body, or headers (see
// TestAuthorizeUnauthenticatedRequestsAreIndistinguishable). No Location
// header pointing at redirect_uri is ever set before authentication
// succeeds on this path.
//
// A caller that DOES look like a browser — authenticated or not — is always
// sent to redirectToConsent instead: an already-authenticated browser
// caller is routed there too (Fix round 1, Finding 2), so no caller can mint
// a code directly without an explicit consent screen. Fix round 2, Finding 1
// corrected a mistaken assumption in an earlier revision of this comment:
// redirectToConsent's response shape (302 status, fixed consentPath, single
// "rid" query parameter) is now IDENTICAL for a valid request and an invalid
// one, because an attacker does not need a victim's browser to observe a
// differently-shaped response — they can curl this endpoint themselves,
// unauthenticated, with Accept: text/html, and compare responses directly.
// See redirectToConsent's doc comment for the fix, and
// TestAuthorizeUnauthenticatedBrowserRequestsAreIndistinguishable for what is
// now asserted. Whether the stashed request was actually valid is only
// discoverable via a SEPARATE, authenticated call to
// handleAuthorizePending.
//
// Authentication here uses s.authorizeAuthenticator — the CONSOLE user
// authenticator stack (Google OIDC + Paprika self-signed tokens), not
// s.authenticator (the MCP-audience-only authenticator /mcp itself uses).
// Requiring an MCP access token here would be circular: the only thing that
// mints one is /mcp/token, which itself needs a code from this endpoint.
//
// Only once a caller is authenticated AND does not look like a browser does
// validateAuthorizeRequest run, and only then can a 400 distinguish an
// unregistered redirect_uri, a bad response_type, or missing PKCE
// parameters from one another — see its doc comment for why client_id and
// redirect_uri are still collapsed into one response at that stage.
func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ctx := auth.WithRequest(r.Context(), r)
	principal, err := s.authorizeAuthenticator.Authenticate(ctx)
	if err != nil {
		if looksLikeBrowser(r) {
			s.redirectToConsent(w, r)
			return
		}
		s.writeUnauthenticated(w)
		return
	}

	if looksLikeBrowser(r) {
		s.redirectToConsent(w, r)
		return
	}

	q := r.URL.Query()
	redirectURI, codeChallenge, ok := s.validateAuthorizeRequest(r.Context(), w, q)
	if !ok {
		return
	}

	// negotiateScope derives from principal.Scopes, which is always empty
	// for every console credential accepted here (a Google ID token or an
	// aud=paprika-api Paprika self-signed token — neither ever carries a
	// paprika:* scope claim). So on this non-browser path, this call always
	// either rejects outright (any scope requested) or grants a zero-scope
	// code (scope omitted): it can never widen access. That is fail-closed
	// and deliberate, not a bug — but it does mean this branch is
	// effectively dead in practice, since a real MCP client is always a
	// browser and takes the redirectToConsent path above, where
	// consentedScope (not principal.Scopes) is the source of truth for what
	// is granted. Kept rather than removed: a non-browser caller hitting
	// this endpoint directly still gets a well-defined, safe response
	// instead of a special-cased error.
	scope, ok := negotiateScope(principal, q.Get("scope"))
	if !ok {
		writeOAuthError(w, http.StatusBadRequest, "invalid_scope",
			"requested scope exceeds the scope granted to this principal")
		return
	}
	code, err := s.approveClient(ctx, &authCodeRecord{
		Scope:         scope,
		RedirectURI:   redirectURI,
		CodeChallenge: codeChallenge,
		ClientID:      q.Get("client_id"),
	}, principal)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	dest, err := buildRedirectWithCode(redirectURI, code, q.Get("state"))
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	//nolint:gosec // dest was built from redirectURI, which validateAuthorizeRequest already
	// checked for exact byte-equality against the registered allowlist above; it is never
	// attacker-controlled at this point.
	http.Redirect(w, r, dest, http.StatusFound)
}

// buildRedirectWithCode appends code and, if non-empty, state to
// redirectURI's query string, returning the resulting URL as a string.
// Shared by handleAuthorize and handleAuthorizeConsent — both mint a code
// against an already-validated, exact-match-registered redirectURI and need
// to build the identical final redirect target from it.
func buildRedirectWithCode(redirectURI, code, state string) (string, error) {
	return buildRedirectWithParam(redirectURI, "code", code, state)
}

// buildRedirectWithError appends an OAuth error code (e.g. "access_denied")
// and, if non-empty, state to redirectURI's query string. Used by
// handleAuthorizeConsent's deny path (Fix round 1, Finding 1a) so a denial
// is always sent to a URL this server itself validated and built — never
// one constructed in client-side script from unvalidated input.
func buildRedirectWithError(redirectURI, errorCode, state string) (string, error) {
	return buildRedirectWithParam(redirectURI, "error", errorCode, state)
}

// buildRedirectWithParam is the shared implementation behind
// buildRedirectWithCode and buildRedirectWithError: it parses redirectURI,
// sets a single named query parameter plus, if non-empty, state, and
// returns the resulting URL as a string.
func buildRedirectWithParam(redirectURI, key, value, state string) (string, error) {
	dest, err := url.Parse(redirectURI)
	if err != nil {
		return "", fmt.Errorf("mcp: parse redirect_uri: %w", err)
	}
	values := dest.Query()
	values.Set(key, value)
	if state != "" {
		values.Set("state", state)
	}
	dest.RawQuery = values.Encode()
	return dest.String(), nil
}

// looksLikeBrowser reports whether r's Accept header indicates an
// interactive browser navigation rather than a JSON/API caller — the same
// signal a normal top-level GET navigation sends by default. It is
// deliberately a narrow, explicit check (Accept containing "text/html")
// rather than "absence of a bearer token" or similar: a JSON caller with no
// credential must keep getting exactly the pre-existing 401 (see
// TestAuthorizeUnauthenticatedRequestsAreIndistinguishable and
// TestAuthorizeJSONGETUnauthenticatedStillReturns401), and only a caller
// that positively looks like a browser is redirected instead.
func looksLikeBrowser(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// pendingAuthzRecord is what redirectToConsent stashes in the cache under an
// opaque rid, for handleAuthorizePending to resolve once the consent page
// fetches it. Valid is false whenever client_id/redirect_uri failed
// registration (or were missing) at redirect time — in which case every
// other field is left zero, so an invalid record never carries so much as
// the caller-supplied redirect_uri into the cache, let alone back out of it.
//
//nolint:tagliatelle // mirrors the snake_case OAuth field names GET /mcp/authorize's query parameters use.
type pendingAuthzRecord struct {
	Valid               bool   `json:"valid"`
	ClientID            string `json:"client_id,omitempty"`
	RedirectURI         string `json:"redirect_uri,omitempty"`
	CodeChallenge       string `json:"code_challenge,omitempty"`
	CodeChallengeMethod string `json:"code_challenge_method,omitempty"`
	State               string `json:"state,omitempty"`
	Scope               string `json:"scope,omitempty"`
}

func pendingAuthzKey(rid string) string {
	return "mcp:pending:" + rid
}

// redirectToConsent sends a browser-like GET /mcp/authorize to
// consentPath?rid=<opaque> — whether or not the caller is authenticated (Fix
// round 1, Finding 2 also routes an authenticated browser here), and whether
// or not client_id/redirect_uri are registered.
//
// Fix round 2, Finding 1: an earlier revision validated client_id and
// redirect_uri here and forwarded either the raw query string (valid pair)
// or only "?error=invalid_request" (invalid pair). That produced two
// distinguishable 302 response shapes, which is an oracle: an attacker does
// not need a victim's browser to exploit it — they can curl this endpoint
// themselves, unauthenticated, with Accept: text/html, and compare the two
// shapes directly. The prior reasoning that "a third-party page can't read a
// cross-origin Location header" was answering the wrong threat model — it
// assumed a victim, when the attacker can simply be the caller.
//
// The fix: validity is still computed here, but it no longer changes the
// response shape at all. Every call — valid or invalid, authenticated or
// not — builds a pendingAuthzRecord, stashes it under a fresh random rid
// (stashPendingAuthz), and redirects to exactly consentPath + "?rid=" + rid.
// The 302 status, the path, and the single query key are identical in every
// case; only the random rid value differs, and that value carries no
// information about validity by construction. The consent page must fetch
// GET /mcp/authorize/pending?rid=... (handleAuthorizePending) — which
// authenticates FIRST, before ever resolving the rid — to learn whether the
// request was valid and, if so, what it contained. See
// TestAuthorizeUnauthenticatedBrowserRequestsAreIndistinguishable.
//
// rid safety, handed out before authentication: the stashed record is
// PRINCIPAL-AGNOSTIC by construction — it is built before
// authorizeAuthenticator ever runs and carries no subject/user identity, only
// the caller-supplied request parameters (already visible to whoever crafted
// the request). That is what makes it safe to hand a rid to an
// unauthenticated caller at all: no identity or session is exposed by it.
//
// Fix round 3, Finding 2: an earlier revision of this comment wrongly implied
// that binding the eventual code to whoever authenticates at approval time
// (finishConsentApprove's principal argument) prevents session fixation.
// It does not, and PKCE does not either — a reviewer confirmed this by
// walking the attack end to end: an attacker crafts their own authorize
// request (their own PKCE code_verifier/code_challenge, their own state,
// possibly a real registered client_id/redirect_uri) and gets a victim to
// complete consent for it, e.g. by sending the victim the resulting
// /mcp/consent?rid=... link. The code minted on approve IS bound to the
// victim's principal, but that changes nothing about who can redeem it:
// redemption only requires the matching code_verifier, and the attacker
// already holds it, because they generated it. Redeeming the code this way
// hands the attacker an access token stamped sub=victim.
//
// What actually stops this in practice is allowlist discipline on
// redirect_uri, not PKCE and not the rid: the code is delivered by
// redirecting the victim's browser to the single, exact,
// operator-registered redirect_uri — never anywhere the attacker chose — so
// the attacker only receives it if they also control whatever is listening
// at that fixed destination. For a normal registered client (e.g. claude.ai's
// callback) they don't. This is exactly why a LOOPBACK redirect_uri needs
// extra scrutiny before it is ever added to the allowlist: once one is
// registered, any other process on the victim's own machine that can bind or
// observe that loopback port receives the code too — turning the bar from
// "control claude.ai's infrastructure" into "run a process on the victim's
// laptop".
//
// rid is still generated with randomToken's full 32-byte entropy to prevent
// an unrelated risk: brute-forcing a live rid to view another pending
// request's (low-sensitivity) client_id/redirect_uri before its owner acts
// on it.
func (s *Server) redirectToConsent(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rec := pendingAuthzRecord{}
	// Fix round 3, Finding 1: an over-length state/scope/code_challenge/
	// code_challenge_method folds into the SAME "invalid" branch as a bad
	// client_id or redirect_uri, rather than being rejected some other,
	// distinguishable way — this is deliberate. Finding 1 of the previous
	// round spent an entire fix collapsing valid/invalid into one 302 shape
	// specifically so that no property of the request, observable from
	// outside, reveals anything about it; adding a differently-shaped
	// rejection for "too long" here would reopen exactly that oracle for a
	// new bit of information. Folding it into "invalid" also means an
	// over-length value never gets copied into rec at all (rec stays the
	// zero value below), so nothing oversized ever reaches the cache.
	if s.isRegisteredRedirect(r.Context(), q.Get("client_id"), q.Get("redirect_uri")) &&
		s.validResource(q["resource"]) &&
		len(q.Get("state")) <= maxAuthorizeStateLen &&
		len(q.Get("scope")) <= maxAuthorizeScopeLen &&
		len(q.Get("code_challenge")) <= maxAuthorizeChallengeLen &&
		len(q.Get("code_challenge_method")) <= maxAuthorizeChallengeMethodLen {
		rec = pendingAuthzRecord{
			Valid:               true,
			ClientID:            q.Get("client_id"),
			RedirectURI:         q.Get("redirect_uri"),
			CodeChallenge:       q.Get("code_challenge"),
			CodeChallengeMethod: q.Get("code_challenge_method"),
			State:               q.Get("state"),
			Scope:               q.Get("scope"),
		}
	}

	rid, err := s.stashPendingAuthz(r.Context(), &rec)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// dest always starts with this server's consentPath, followed only by a
	// server-generated random rid — never anything caller-controlled — so this can never redirect
	// off-site regardless of what the caller supplies.
	dest := s.consentPath + "?rid=" + url.QueryEscape(rid)
	http.Redirect(w, r, dest, http.StatusFound)
}

// stashPendingAuthz mints a fresh random rid and stores rec under it for
// pendingAuthzTTL, single-use lookup semantics not required (see
// handleAuthorizePending's doc comment for why a repeatable Get, not GetDel,
// is used instead).
func (s *Server) stashPendingAuthz(ctx context.Context, rec *pendingAuthzRecord) (string, error) {
	rid, err := randomToken()
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(rec)
	if err != nil {
		return "", fmt.Errorf("mcp: marshal pending authz record: %w", err)
	}
	if err := s.cache.Set(ctx, pendingAuthzKey(rid), payload, pendingAuthzTTL); err != nil {
		return "", fmt.Errorf("mcp: store pending authz record: %w", err)
	}
	return rid, nil
}

// pendingAuthzResponse is what a successful GET /mcp/authorize/pending
// returns: the actual request parameters redirectToConsent stashed, for the
// consent page to render and to later echo back to POST
// /mcp/authorize/consent.
//
//nolint:tagliatelle // mirrors the snake_case OAuth field names GET /mcp/authorize's query parameters use.
type pendingAuthzResponse struct {
	ClientID string `json:"client_id"`
	// ClientName is what the client calls itself. Nothing verifies it, so the
	// consent page must present it as a claim.
	ClientName          string `json:"client_name,omitempty"`
	RedirectURI         string `json:"redirect_uri"`
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
	State               string `json:"state"`
	Scope               string `json:"scope,omitempty"`
	// ScopesSupported is what this surface can grant, so the page never offers
	// a permission that approving would then refuse.
	ScopesSupported []string `json:"scopes_supported"`
}

// handleAuthorizePending implements GET /mcp/authorize/pending?rid=...: the
// ONLY way the consent page (or anyone else) can learn what redirectToConsent
// stashed under an rid, or whether it was valid at all.
//
// Authentication runs FIRST — using the exact same s.authorizeAuthenticator
// GET /mcp/authorize and POST /mcp/authorize/consent use — before the rid is
// looked up at all. An unauthenticated caller gets exactly
// s.writeUnauthenticated's 401, regardless of whether the rid it supplies
// corresponds to a valid record, an invalid one, or nothing at all. This is
// what stops this endpoint from reopening the oracle redirectToConsent just
// closed: since auth is checked before rid validity, an anonymous caller
// gains nothing by probing here with any rid value — every response is
// identical.
//
// Only once authenticated does a missing/expired/invalid rid collapse into
// the same generic "invalid_request" 400 validateClientAndRedirect already
// uses — mirroring the accepted precedent in that function's doc comment
// (CF5) that an AUTHENTICATED caller may already learn "client_id or
// redirect_uri is not registered" as a single collapsed bit. This endpoint
// does not introduce a new class of leak beyond what that precedent already
// accepts.
//
// The lookup uses cache.Get, not GetDel: the rid is deliberately NOT
// single-use, so a page reload or a duplicate React effect invocation can
// safely re-fetch the same pending request without losing it. This is safe
// specifically because (see redirectToConsent's doc comment) the record is
// principal-agnostic — repeatable read access to it grants no one anything
// beyond viewing already-caller-supplied request parameters before their
// owner decides to approve or deny.
func (s *Server) handleAuthorizePending(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ctx := auth.WithRequest(r.Context(), r)
	if _, err := s.authorizeAuthenticator.Authenticate(ctx); err != nil {
		s.writeUnauthenticated(w)
		return
	}

	rec, ok := s.lookupPendingAuthz(r.Context(), r.URL.Query().Get("rid"))
	if !ok || !rec.Valid {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request",
			"unknown, expired, or invalid authorization request")
		return
	}

	writeJSON(w, http.StatusOK, pendingAuthzResponse{
		ClientID:            rec.ClientID,
		ClientName:          s.clientName(r.Context(), rec.ClientID),
		RedirectURI:         rec.RedirectURI,
		CodeChallenge:       rec.CodeChallenge,
		CodeChallengeMethod: rec.CodeChallengeMethod,
		State:               rec.State,
		Scope:               rec.Scope,
		ScopesSupported:     s.scopesSupported(),
	})
}

// lookupPendingAuthz resolves rid to the record redirectToConsent stashed.
// ok is false for an empty rid, an unknown/expired one, or a cache/decode
// error — every one of those collapses to the same caller-visible outcome in
// handleAuthorizePending, so callers of this function must not need to tell
// them apart.
func (s *Server) lookupPendingAuthz(ctx context.Context, rid string) (pendingAuthzRecord, bool) {
	var rec pendingAuthzRecord
	if rid == "" {
		return rec, false
	}
	payload, err := s.cache.Get(ctx, pendingAuthzKey(rid))
	if err != nil || len(payload) == 0 {
		return rec, false
	}
	if err := json.Unmarshal(payload, &rec); err != nil {
		return rec, false
	}
	return rec, true
}

// validateAuthorizeRequest checks the request's remaining preconditions —
// response_type, client_id, redirect_uri, and PKCE parameters — once
// handleAuthorize has already confirmed the caller is authenticated. It
// writes the appropriate OAuth error itself and returns ok=false on the
// first failure. Splitting this out of handleAuthorize keeps each
// function's branching independently readable and testable.
//
// CF5 (task-15-report.md): client_id and redirect_uri are deliberately
// collapsed into ONE generic "invalid_request" response, rather than
// client_id getting its own "unauthorized_client" error as earlier
// revisions did. Reporting them separately would let a caller distinguish
// "this client_id is wrong" from "this client_id is right but the
// redirect_uri is wrong" — an enumeration oracle over registered client
// IDs, on top of the redirect_uri oracle. This distinction is only ever
// reachable by an authenticated caller now that handleAuthorize
// authenticates first, but the collapsed response is kept regardless: it
// costs nothing and removes any temptation to split it again later.
// Neither error ever echoes the caller-supplied client_id or redirect_uri
// back into the response body or a header, and a Location header is never
// set on this path at all.
func (s *Server) validateAuthorizeRequest(ctx context.Context, w http.ResponseWriter, q url.Values) (redirectURI, codeChallenge string, ok bool) {
	if !s.validResource(q["resource"]) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "resource does not identify this MCP surface")
		return "", "", false
	}
	if q.Get("response_type") != "code" {
		writeOAuthError(w, http.StatusBadRequest, "unsupported_response_type", "only response_type=code is supported")
		return "", "", false
	}

	redirectURI = q.Get("redirect_uri")
	if !s.validateClientAndRedirect(ctx, w, q.Get("client_id"), redirectURI) {
		return "", "", false
	}

	codeChallenge = q.Get("code_challenge")
	if !validatePKCE(w, codeChallenge, q.Get("code_challenge_method")) {
		return "", "", false
	}

	return redirectURI, codeChallenge, true
}

// validateClientAndRedirect is the shared client_id/redirect_uri check both
// validateAuthorizeRequest (GET /mcp/authorize) and handleAuthorizeConsent
// (POST /mcp/authorize/consent) use. See validateAuthorizeRequest's doc
// comment (CF5) for why client_id and redirect_uri are deliberately
// collapsed into one generic "invalid_request" response rather than two
// distinguishable ones.
func (s *Server) validateClientAndRedirect(ctx context.Context, w http.ResponseWriter, clientID, redirectURI string) bool {
	if !s.isRegisteredRedirect(ctx, clientID, redirectURI) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "client_id or redirect_uri is not registered")
		return false
	}
	return true
}

// validatePKCE is the shared PKCE precondition check both
// validateAuthorizeRequest and handleAuthorizeConsent use: a non-empty
// challenge, using S256 specifically — RFC 7636 section 4.3's "plain"
// method is never accepted, since it offers no protection against a
// network observer who captures the authorization code.
func validatePKCE(w http.ResponseWriter, codeChallenge, codeChallengeMethod string) bool {
	if codeChallenge == "" || codeChallengeMethod != "S256" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "code_challenge with method S256 is required")
		return false
	}
	return true
}

// decisionApprove and decisionDeny are the two values consentRequest.Decision
// accepts. An empty Decision is treated as decisionApprove, matching the
// field's pre-existing behaviour from before Decision was added — every
// caller that never sends it (including every pre-existing test) keeps
// getting the approve path.
const (
	decisionApprove = "approve"
	decisionDeny    = "deny"
)

// consentRequest is the JSON body POST /mcp/authorize/consent accepts. It
// mirrors the query parameters GET /mcp/authorize takes, plus Scopes: the
// explicit list of scopes the user ticked in the consent UI. This is
// deliberately NOT derived from any token claim — the console credentials
// this endpoint accepts (a raw Google ID token from /auth/token, or an
// aud=paprika-api Paprika self-signed token) carry no paprika:* scope claim
// at all, so consent is the only source of truth for what is granted on
// this path.
//
// Decision (Fix round 1, Finding 1a) is "approve" or "deny" — an empty
// value defaults to "approve". Routing Deny through this endpoint, rather
// than having the UI build a rejection redirect from the raw redirect_uri
// itself, is the fix for the CRITICAL finding that a crafted
// "javascript:"-scheme redirect_uri could execute attacker script on the
// console origin when the UI assigned an unvalidated navigation target to
// location.href: the server validates client_id/redirect_uri exactly as on
// approve (see handleAuthorizeConsent) and is the only party that ever
// builds the resulting navigation target.
//
//nolint:tagliatelle // matches the snake_case field names GET /mcp/authorize's query parameters use.
type consentRequest struct {
	ClientID            string   `json:"client_id"`
	RedirectURI         string   `json:"redirect_uri"`
	CodeChallenge       string   `json:"code_challenge"`
	CodeChallengeMethod string   `json:"code_challenge_method"`
	State               string   `json:"state"`
	Scopes              []string `json:"scopes"`
	Decision            string   `json:"decision"`
}

// consentResponse is what a successful POST /mcp/authorize/consent returns:
// the exact URL — the client's own redirect_uri with code and state
// appended — the consent UI should navigate the browser to next, finishing
// the authorization_code hand-off back to the MCP client.
type consentResponse struct {
	RedirectTo string `json:"redirectTo"`
}

// handleAuthorizeConsent implements POST /mcp/authorize/consent: the
// endpoint the consent UI (consentPath) calls once an authenticated console
// user has either ticked which scopes to grant, or clicked Deny. It
// authenticates with the SAME console authenticator stack GET
// /mcp/authorize uses (never the MCP-audience one), and re-validates
// client_id/redirect_uri exactly as the GET path does (the request could
// reach here directly, not only via the browser redirect) BEFORE branching
// on Decision.
//
// Decision == "deny" (Fix round 1, Finding 1a) skips PKCE and scope
// validation entirely — no code is minted — and returns a redirectTo built
// by buildRedirectWithError carrying error=access_denied and the original
// state, appended to the now-validated redirect_uri. This is the only
// server-approved rejection target; the UI must never construct one itself
// from the raw, unvalidated redirect_uri a client supplied.
//
// Decision == "approve" (the default when omitted, preserving this
// endpoint's pre-existing behaviour) re-validates PKCE, validates the
// ticked scopes via consentedScope, and mints an authorization code bound
// to both the authenticated principal and exactly the consented scope.
//
// CSRF: this endpoint is state-changing (POST) but is not vulnerable to a
// classic cross-site CSRF, because it authenticates via an Authorization
// bearer header, never a cookie. A cross-site HTML form cannot set a custom
// request header, and a cross-site script attempting to via fetch/XHR would
// trigger a CORS preflight this server never answers permissively for this
// path (no Access-Control-Allow-Origin is set anywhere for /mcp/authorize/
// consent) — so a third-party page can neither submit a same-shape request
// carrying the victim's credential nor read the response. No separate CSRF
// token is added for this reason.
func (s *Server) handleAuthorizeConsent(w http.ResponseWriter, r *http.Request) {
	// The JSON response can carry a one-time authorization code, so neither an
	// intermediary nor the browser should keep a cached copy of this handoff.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ctx := auth.WithRequest(r.Context(), r)
	principal, err := s.authorizeAuthenticator.Authenticate(ctx)
	if err != nil {
		s.writeUnauthenticated(w)
		return
	}

	var req consentRequest
	if decodeErr := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); decodeErr != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "malformed JSON body")
		return
	}

	if !s.validateClientAndRedirect(ctx, w, req.ClientID, req.RedirectURI) {
		return
	}

	switch req.Decision {
	case "", decisionApprove:
		s.finishConsentApprove(r.Context(), w, principal, &req)
	case decisionDeny:
		finishConsentDeny(w, &req)
	default:
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "decision must be \"approve\" or \"deny\"")
	}
}

// finishConsentDeny builds the server-validated deny redirect (carrying
// error=access_denied and the original state) and returns it as the
// response's redirectTo. Called only after validateClientAndRedirect has
// already confirmed client_id and redirect_uri are registered — see Fix
// round 1, Finding 1(a): the browser must never construct this URL itself.
func finishConsentDeny(w http.ResponseWriter, req *consentRequest) {
	dest, err := buildRedirectWithError(req.RedirectURI, "access_denied", req.State)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, consentResponse{RedirectTo: dest})
}

// finishConsentApprove validates PKCE and the consented scope, mints the
// authorization code, and returns the redirect the browser should follow to
// complete the flow.
func (s *Server) finishConsentApprove(ctx context.Context, w http.ResponseWriter, principal *auth.Principal, req *consentRequest) {
	if !validatePKCE(w, req.CodeChallenge, req.CodeChallengeMethod) {
		return
	}

	scope, ok := s.consentedScope(req.Scopes)
	if !ok {
		writeOAuthError(w, http.StatusBadRequest, "invalid_scope", "no valid scope was consented to")
		return
	}

	code, err := s.approveClient(ctx, &authCodeRecord{
		Scope:         scope,
		RedirectURI:   req.RedirectURI,
		CodeChallenge: req.CodeChallenge,
		ClientID:      req.ClientID,
	}, principal)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	dest, err := buildRedirectWithCode(req.RedirectURI, code, req.State)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, consentResponse{RedirectTo: dest})
}

// consentedScope validates and normalises the scopes a user ticked in the
// consent UI, returning them joined into a single scope string exactly as
// negotiateScope's grants are represented. Unlike negotiateScope, this
// deliberately does NOT consult principal.Scopes — a console credential
// (Google ID token, or a plain self-signed console token) carries no
// paprika:* scope claim at all, so explicit consent is the only source of
// truth for what is granted here.
//
// requested must be non-empty and every entry must be one of THIS server's
// supported scopes — an empty list or any unrecognised token is rejected
// outright (ok=false), the same fail-closed rule negotiateScope applies to an
// unrecognised or unheld scope: silently dropping an unrecognised value
// here could otherwise hand back a token granting less than the user
// thought they consented to, with no error to explain why. A scope the
// server supports but does not itself grant (e.g. paprika:write ticked on
// the observability gateway, which grants only paprika:observe) is rejected
// the same way. Duplicate entries are deduplicated.
func (s *Server) consentedScope(requested []string) (string, bool) {
	if len(requested) == 0 {
		return "", false
	}
	seen := make(map[Scope]struct{}, len(requested))
	granted := make([]Scope, 0, len(requested))
	for _, r := range requested {
		sc := Scope(r)
		if !s.supportsScope(sc) {
			return "", false
		}
		if _, dup := seen[sc]; dup {
			continue
		}
		seen[sc] = struct{}{}
		granted = append(granted, sc)
	}
	return scopesToString(granted), true
}

// supportsScope reports whether sc is one of this authorization server's
// supported scopes — the set advertised in discovery metadata and enforced
// again here at consent time.
func (s *Server) supportsScope(sc Scope) bool {
	for _, supported := range s.supportedScopes {
		if sc == supported {
			return true
		}
	}
	return false
}

func (s *Server) registerDynamicClient(ctx context.Context, id string, redirects []string, name string) error {
	if s.clientRegistry != nil {
		if err := s.clientRegistry.Register(ctx, id, redirects, name); err != nil {
			return fmt.Errorf("register dynamic MCP client: %w", err)
		}
		return nil
	}
	s.dynMu.Lock()
	defer s.dynMu.Unlock()
	if len(s.dynClients) >= dynClientCap {
		return errClientRegistryFull
	}
	s.dynClients[id] = append([]string(nil), redirects...)
	if name != "" {
		s.dynClientNames[id] = name
	}
	return nil
}

// clientName is what a registered client calls itself, or "" when it gave no
// name or the registry can't say. It is only ever shown, never relied on.
func (s *Server) clientName(ctx context.Context, id string) string {
	if s.clientRegistry != nil {
		name, err := s.clientRegistry.ClientName(ctx, id)
		if err != nil {
			log.FromContext(ctx).Error(err, "Failed to read MCP client name", "client", id)
			return ""
		}
		return name
	}
	s.dynMu.Lock()
	defer s.dynMu.Unlock()
	return s.dynClientNames[id]
}

func (s *Server) dynamicClientRedirects(ctx context.Context, id string) ([]string, error) {
	if s.clientRegistry != nil {
		redirects, err := s.clientRegistry.RedirectURIs(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("resolve dynamic MCP client: %w", err)
		}
		return redirects, nil
	}
	s.dynMu.Lock()
	defer s.dynMu.Unlock()
	return append([]string(nil), s.dynClients[id]...), nil
}

// checkClientID reports whether clientID may use this authorization server.
// Registration alone grants no access, and an empty ID is always rejected.
func (s *Server) checkClientID(ctx context.Context, clientID string) (bool, error) {
	if clientID == "" {
		return false, nil
	}
	if clientID == s.clientID {
		return true, nil
	}
	redirects, err := s.dynamicClientRedirects(ctx, clientID)
	if err != nil {
		return false, err
	}
	return len(redirects) > 0, nil
}

// isRegisteredRedirect reports whether candidate is EXACTLY one of the
// URIs registered for clientID — the static allowlist for the first-party
// client, or the set the client supplied at dynamic registration.
func (s *Server) isRegisteredRedirect(ctx context.Context, clientID, candidate string) bool {
	if candidate == "" {
		return false
	}
	if clientID == s.clientID {
		for _, registered := range s.redirectURIs {
			if candidate == registered {
				return true
			}
		}
		return false
	}
	redirects, err := s.dynamicClientRedirects(ctx, clientID)
	if err != nil {
		return false
	}
	for _, registered := range redirects {
		if candidate == registered {
			return true
		}
	}
	return false
}

// A missing resource is accepted for existing first-party clients. When a
// standards client supplies one or more, every indicator must identify this
// surface. Native clients can repeat the same resource while combining their
// protected-resource discovery and configured OAuth resource. Repetition must
// not reject that one target or permit a second target before a grant is used.
func (s *Server) validResource(resources []string) bool {
	if len(resources) == 0 {
		return true
	}
	want, err := url.Parse(s.publicURL + s.protocolPath)
	if err != nil {
		return false
	}
	for _, resource := range resources {
		if !resourceMatchesTarget(resource, want) {
			return false
		}
	}
	return true
}

func resourceMatchesTarget(resource string, want *url.URL) bool {
	got, err := url.Parse(resource)
	return err == nil && got.User == nil && !strings.Contains(resource, "#") && got.RawQuery == "" && !got.ForceQuery &&
		strings.EqualFold(got.Scheme, want.Scheme) && strings.EqualFold(got.Host, want.Host) && got.EscapedPath() == want.EscapedPath()
}

// negotiateScope computes the scope an authorization code — and the access
// token it is eventually exchanged for — is granted, from what the client
// requested and what principal is actually entitled to. The granted scope
// is NEVER a superset of principal.Scopes:
//
//   - requested is empty: RFC 6749 section 3.3 leaves the default up to the
//     authorization server when scope is omitted; this server defaults to
//     exactly principal's own scopes, never to every scope it supports. A
//     principal carrying no scopes at all is granted none.
//   - requested names a scope principal does not hold: the WHOLE request is
//     rejected (ok=false), not silently downgraded to the scopes principal
//     does hold — see RFC 6749 section 5.2's invalid_scope condition
//     ("requested scope ... exceeds the scope granted by the resource
//     owner") and task-14-report.md's "Fix round 1" section for why this
//     policy was chosen over a silent intersection.
//   - requested names only scopes principal holds: exactly those are
//     granted, narrowed from whatever principal could have asked for.
//   - requested contains any token that is not a recognised scope value at
//     all (e.g. "admin", or "PAPRIKA:WRITE" with the wrong case): the WHOLE
//     request is rejected (ok=false), same as an unheld-but-recognised
//     scope. ParseScopes silently drops unrecognised tokens by design (so
//     they can never widen access), which means it alone cannot be used
//     here to detect them — a raw field count comparison below is used
//     instead. Without this, a typo'd or garbage scope value used to
//     silently fall through to a zero-scope token: the whole authorize
//     request would succeed, but the client would receive a token that
//     could call nothing, with no error to explain why. See Fix round 2,
//     Fold-in 3.
func negotiateScope(principal *auth.Principal, requested string) (string, bool) {
	// A nil principal can never be granted any scope. handleAuthorize never
	// calls negotiateScope without first authenticating successfully, so
	// this should be unreachable in production — but negotiateScope is
	// unexported, callable directly, and one of only two places
	// (issueTokenPair being the other) where a scope claim originates, so it
	// must not blindly dereference a caller-supplied nil and panic. Fail
	// closed instead, exactly like every other rejection path here.
	if principal == nil {
		return "", false
	}
	granted := ParseScopes(strings.Join(principal.Scopes, " "))

	if strings.TrimSpace(requested) == "" {
		return scopesToString(granted), true
	}

	requestedScopes := ParseScopes(requested)
	if len(requestedScopes) != len(strings.Fields(requested)) {
		// At least one requested token was dropped by ParseScopes because it
		// is not a recognised scope value.
		return "", false
	}
	for _, rs := range requestedScopes {
		if !HasScope(granted, rs) {
			return "", false
		}
	}
	return scopesToString(requestedScopes), true
}

func scopesToString(scopes []Scope) string {
	out := make([]string, len(scopes))
	for i, sc := range scopes {
		out[i] = string(sc)
	}
	return strings.Join(out, " ")
}

// approveClient records principal's approval of the client in rec and mints the
// authorization code for it.
func (s *Server) approveClient(ctx context.Context, rec *authCodeRecord, principal *auth.Principal) (string, error) {
	identity := s.identities.identityOf(principal)
	rec.Subject, rec.Email, rec.Name = principal.Subject, principal.Email, principal.Name
	rec.Groups, rec.GroupsAsOf, rec.EmailVerified = identity.Groups, identity.AsOf, identity.verifies(rec.Email)
	rec.ApprovedAt = time.Now().Unix()
	// Other grants of this person renew by what this sign-in says, too. The new
	// grant carries it either way, so a failure here does not stop the approval.
	if err := s.identities.Record(ctx, principal); err != nil {
		log.FromContext(ctx).Error(err, "Failed to record a signed-in identity")
	}
	return s.issueAuthCode(ctx, rec)
}

// issueAuthCode mints a random authorization code and stores rec against it
// for authCodeTTL, single-use (handleAuthorizationCodeGrant deletes it on
// first exchange).
func (s *Server) issueAuthCode(ctx context.Context, rec *authCodeRecord) (string, error) {
	rec.Audience = s.audience
	code, err := randomToken()
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(rec)
	if err != nil {
		return "", fmt.Errorf("mcp: marshal auth code record: %w", err)
	}
	if err := s.cache.Set(ctx, authCodeKey(code), payload, authCodeTTL); err != nil {
		return "", fmt.Errorf("mcp: store auth code: %w", err)
	}
	return code, nil
}

func authCodeKey(code string) string {
	return "mcp:code:" + code
}

// refreshRecord is what a refresh token resolves to in the cache, under
// refreshKey. Display identity comes only from the original authenticated
// grant and survives rotation. Display fields are optional; the client and
// audience bindings are mandatory, so pre-upgrade unbound records fail closed.
//
//nolint:tagliatelle // Retain the established OAuth grant cache format and RFC 6749 client_id binding.
type refreshRecord struct {
	Audience string   `json:"aud"`
	ClientID string   `json:"client_id"`
	Subject  string   `json:"sub"`
	Email    string   `json:"email,omitempty"`
	Name     string   `json:"name,omitempty"`
	Groups   []string `json:"groups"`
	Scope    string   `json:"scope"`

	// The fields below are absent from grants made before they existed. Times
	// are Unix seconds.

	// GrantID stays the same across renewals; see grantID for older grants.
	GrantID    string `json:"grant_id,omitempty"`
	ClientName string `json:"client_name,omitempty"`
	ReturnsTo  string `json:"returns_to,omitempty"`
	ApprovedAt int64  `json:"approved_at,omitempty"`
	RenewedAt  int64  `json:"renewed_at,omitempty"`
	// AccessUntil is when the access token issued with this record expires.
	AccessUntil int64 `json:"access_until,omitempty"`
	// GroupsAsOf is when Groups were current.
	GroupsAsOf int64 `json:"groups_as_of,omitempty"`
	// EmailVerified is what the sign-in provider said about Email.
	EmailVerified bool `json:"email_verified,omitempty"`
}

func refreshKey(token string) string {
	return "mcp:refresh:" + token
}

// tokenResponse is the RFC 6749 section 5.1 access token response this
// package returns from every successful /mcp/token grant.
//
//nolint:tagliatelle // RFC 6749 mandates these exact snake_case field names.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope,omitempty"`
}

var errOAuthGrantNotFound = errors.New("OAuth grant not found or expired")

// A storage outage must not tell a client that a valid grant is invalid: hosts
// commonly discard their saved credentials on invalid_grant.
func writeGrantError(w http.ResponseWriter, err error, missingDescription string) {
	if errors.Is(err, errSignInRequired) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "sign in to Paprika again, then reconnect this client")
		return
	}
	if errors.Is(err, errOAuthGrantNotFound) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", missingDescription)
		return
	}
	w.Header().Set("Retry-After", "5")
	writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "authorization storage is temporarily unavailable")
}

// handleToken implements the token endpoint, dispatching on grant_type.
// Only authorization_code and refresh_token are supported — notably NOT
// password, which RFC 6749 section 4.3 deprecates and which this server
// must never accept: see TestTokenEndpointRejectsUnsupportedGrant.
func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "malformed form body")
		return
	}

	// RFC 6749 section 5.1 MUST: every token endpoint response — success or
	// error — must tell caches never to store it, since it carries or
	// relates to credentials.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if !s.validResource(r.PostForm["resource"]) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "resource does not identify this MCP surface")
		return
	}

	allowed, err := s.checkClientID(r.Context(), r.PostFormValue("client_id"))
	if err != nil {
		writeGrantError(w, err, "unknown client_id")
		return
	}
	if !allowed {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client", "unknown client_id")
		return
	}

	switch r.PostFormValue("grant_type") {
	case "authorization_code":
		s.handleAuthorizationCodeGrant(w, r)
	case "refresh_token":
		s.handleRefreshTokenGrant(w, r)
	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type",
			"only authorization_code and refresh_token are supported")
	}
}

// handleAuthorizationCodeGrant exchanges a code minted by handleAuthorize
// for an access token + refresh token. The code is deleted on first lookup
// — single-use regardless of what happens afterward — and both the
// redirect_uri (RFC 6749 section 4.1.3) and the PKCE code_verifier (RFC 7636
// section 4.6) are re-verified against what handleAuthorize recorded, not
// merely accepted from this second request.
func (s *Server) handleAuthorizationCodeGrant(w http.ResponseWriter, r *http.Request) {
	code := r.PostFormValue("code")
	verifier := r.PostFormValue("code_verifier")
	if code == "" || verifier == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "code and code_verifier are required")
		return
	}
	// RFC 7636 section 4.1: code_verifier is a 43-128 character string.
	// Rejecting anything outside that range here, before it is ever hashed
	// and compared, keeps pkceMatches operating only on well-formed input.
	if len(verifier) < minCodeVerifierLength || len(verifier) > maxCodeVerifierLength {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "code_verifier must be 43-128 characters")
		return
	}

	rec, err := s.consumeAuthCode(r.Context(), code)
	if err != nil {
		writeGrantError(w, err, "unknown or expired code")
		return
	}
	if rec.Audience != s.audience {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "code was not issued for this MCP surface")
		return
	}

	if problem := codeBindingProblem(r, &rec, verifier); problem != "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", problem)
		return
	}

	grantID, err := newGrantID()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.issueTokenPair(r.Context(), w, &refreshRecord{
		ClientID: rec.ClientID, Subject: rec.Subject, Email: rec.Email, Name: rec.Name,
		Groups: rec.Groups, GroupsAsOf: rec.GroupsAsOf, EmailVerified: rec.EmailVerified, Scope: rec.Scope,
		GrantID: grantID, ApprovedAt: rec.ApprovedAt,
		ClientName: s.clientName(r.Context(), rec.ClientID), ReturnsTo: redirectOrigin(rec.RedirectURI),
	})
}

// codeBindingProblem says why this request may not redeem rec, or "". RFC 6749
// section 4.1.3 requires the token endpoint to verify the code was issued to
// the client presenting it here — PKCE and exact redirect_uri matching mitigate
// but do not replace this binding (a code issued to one client_id must not
// redeem as a different one).
func codeBindingProblem(r *http.Request, rec *authCodeRecord, verifier string) string {
	switch {
	case r.PostFormValue("client_id") != rec.ClientID:
		return "code was not issued to this client"
	case r.PostFormValue("redirect_uri") != rec.RedirectURI:
		return "redirect_uri does not match the authorization request"
	case !pkceMatches(verifier, rec.CodeChallenge):
		return "code_verifier does not match"
	default:
		return ""
	}
}

// consumeAuthCode atomically looks up and deletes code in a single cache
// operation (GetDel), so of any two callers racing the same code — a
// genuine concurrent replay attempt, not merely "delete happens after
// lookup" — exactly one observes it present; every other caller, concurrent
// or later, sees it already gone. See TestConcurrentAuthCodeRedemptionOnlyOneSucceeds.
func (s *Server) consumeAuthCode(ctx context.Context, code string) (authCodeRecord, error) {
	var rec authCodeRecord
	payload, err := s.cache.GetDel(ctx, authCodeKey(code))
	if err != nil {
		return rec, fmt.Errorf("mcp: consume auth code: %w", err)
	}
	if len(payload) == 0 {
		return rec, errOAuthGrantNotFound
	}
	if err := json.Unmarshal(payload, &rec); err != nil {
		return rec, fmt.Errorf("mcp: unmarshal auth code record: %w", err)
	}
	return rec, nil
}

// pkceMatches reports whether verifier hashes (S256, RFC 7636 section 4.2)
// to challenge, compared in constant time.
func pkceMatches(verifier, challenge string) bool {
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

// handleRefreshTokenGrant implements refresh-token rotation. The presented
// token's record is replaced by its successor's in one atomic step, so of any
// callers racing the same token exactly one gets a live successor, a replay
// never succeeds, and a storage failure leaves the presented token usable. A
// grant that was ended has no record to replace, so it can't renew. See
// TestRefreshTokenRotatesAndRevokesPredecessor and
// TestConcurrentRefreshTokenRedemptionOnlyOneSucceeds.
//
// The successor carries its owner's current groups, not the predecessor's: see
// IdentityStore.
func (s *Server) handleRefreshTokenGrant(w http.ResponseWriter, r *http.Request) {
	presented := r.PostFormValue("refresh_token")
	if presented == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "refresh_token is required")
		return
	}
	const missing = "unknown or expired refresh_token"
	ctx := r.Context()
	rec, payload, err := s.loadRefreshRecord(ctx, presented)
	if err != nil {
		writeGrantError(w, err, missing)
		return
	}
	if rec.Audience != s.audience || rec.ClientID == "" || rec.ClientID != r.PostFormValue("client_id") {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "refresh token was not issued to this client")
		return
	}
	if err = s.updateOwner(ctx, rec); err != nil {
		writeGrantError(w, err, missing)
		return
	}
	rec.GrantID = rec.grantID(presented)

	pair, successor, err := s.prepareTokenPair(rec)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	replaced, err := s.cache.Replace(ctx, refreshKey(presented), payload, refreshKey(pair.RefreshToken), successor, s.refreshTTL)
	if err != nil {
		writeGrantError(w, err, missing)
		return
	}
	if !replaced {
		writeGrantError(w, errOAuthGrantNotFound, missing)
		return
	}
	writeJSON(w, http.StatusOK, pair)
}

// updateOwner gives rec what its owner's last sign-in said about them, and
// refuses an owner who may no longer use this install.
func (s *Server) updateOwner(ctx context.Context, rec *refreshRecord) error {
	identity, err := s.identities.current(ctx, rec.Subject, identityRecord{Groups: rec.Groups, AsOf: rec.GroupsAsOf, VerifiedEmail: verifiedEmail(rec.Email, rec.EmailVerified)})
	if err != nil {
		return err
	}
	rec.Groups, rec.GroupsAsOf, rec.EmailVerified = identity.Groups, identity.AsOf, identity.verifies(rec.Email)
	if s.signIns.Check(&auth.Principal{Subject: rec.Subject, Email: rec.Email, EmailVerified: rec.EmailVerified, Groups: rec.Groups}) != nil {
		return errSignInRequired
	}
	return nil
}

// loadRefreshRecord reads what token resolves to, along with the exact stored
// bytes that replacing it must match.
func (s *Server) loadRefreshRecord(ctx context.Context, token string) (*refreshRecord, []byte, error) {
	payload, err := s.cache.Get(ctx, refreshKey(token))
	if err != nil {
		return nil, nil, fmt.Errorf("mcp: read refresh token: %w", err)
	}
	if len(payload) == 0 {
		return nil, nil, errOAuthGrantNotFound
	}
	var rec refreshRecord
	if err := json.Unmarshal(payload, &rec); err != nil {
		return nil, nil, fmt.Errorf("mcp: unmarshal refresh record: %w", err)
	}
	return &rec, payload, nil
}

// issueTokenPair mints an access token bound to this server's audience (its
// ServerConfig.Audience — MCPTokenAudience for the console surface,
// ObservabilityTokenAudience for the observability gateway) plus a
// fresh rotating refresh token, stores the refresh record, and writes the
// RFC 6749 section 5.1 JSON response.
func (s *Server) issueTokenPair(ctx context.Context, w http.ResponseWriter, grant *refreshRecord) {
	pair, payload, err := s.prepareTokenPair(grant)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := s.cache.Set(ctx, refreshKey(pair.RefreshToken), payload, s.refreshTTL); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, pair)
}

// prepareTokenPair mints the tokens for grant and the record to store under the
// refresh token. It is where both grant types converge, so every successful
// <prefix>/token response is built the same way.
func (s *Server) prepareTokenPair(grant *refreshRecord) (tokenResponse, []byte, error) {
	now := time.Now()
	access, err := auth.IssueTokenWithOptions(auth.TokenOptions{
		Subject:       grant.Subject,
		Email:         grant.Email,
		EmailVerified: grant.EmailVerified,
		Name:          grant.Name,
		Groups:        grant.Groups,
		Agent:         cmp.Or(grant.ClientName, grant.ClientID, unnamedAgent),
		Audience:      s.audience,
		Issuer:        s.publicURL,
		Scope:         grant.Scope,
		TTL:           s.accessTTL,
		Secret:        s.secret,
	})
	if err != nil {
		return tokenResponse{}, nil, fmt.Errorf("mcp: mint access token: %w", err)
	}

	refresh, err := randomToken()
	if err != nil {
		return tokenResponse{}, nil, err
	}
	next := *grant
	next.Audience = s.audience
	next.RenewedAt = now.Unix()
	next.AccessUntil = now.Add(s.accessTTL).Unix()
	payload, err := json.Marshal(next)
	if err != nil {
		return tokenResponse{}, nil, fmt.Errorf("mcp: encode refresh grant: %w", err)
	}
	return tokenResponse{
		AccessToken:  access,
		RefreshToken: refresh,
		TokenType:    "Bearer",
		ExpiresIn:    int(s.accessTTL.Seconds()),
		Scope:        grant.Scope,
	}, payload, nil
}

// randomToken returns a cryptographically random, URL-safe opaque token —
// used for both authorization codes and refresh tokens. Matches the
// pattern already established by Confirmer.Issue (confirm.go): 32 bytes
// from crypto/rand, base64.RawURLEncoding.
func randomToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("mcp: generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// oauthError is the RFC 6749 section 5.2 error response shape.
//
//nolint:tagliatelle // RFC 6749 mandates these exact snake_case field names.
type oauthError struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description,omitempty"`
}

func writeOAuthError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, oauthError{Error: code, ErrorDescription: description})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) //nolint:errcheck // best-effort: the status/headers are already written
}
