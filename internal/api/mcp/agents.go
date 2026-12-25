package mcp

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/audit"
)

// An agent's access is one refresh grant: every renewal replaces its record
// with a successor carrying the same grant ID, so exactly one record per grant
// is live. Ending access removes that record. The access token already handed
// out stays valid until it expires, because no request looks grants up.

const (
	// maxClientNameRunes bounds the name a client gives itself at registration.
	maxClientNameRunes = 64
	// unnamedAgent stands for an agent whose access is older than its name in
	// the token.
	unnamedAgent = "agent"

	// maxEndGrantPasses bounds how often ending a grant follows it to the
	// successor of a renewal that won the race. Two passes settle a real race.
	maxEndGrantPasses = 8

	auditResourceAgentAccess = "agent_access"
)

var errGrantKeepsRenewing = errors.New("the grant was renewed on every attempt to end it")

// cleanClientName makes a client's own name safe to show: one line, no control
// or invisible formatting characters, bounded. It stays an unverified claim.
func cleanClientName(raw string) string {
	visible := strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == unicode.ReplacementChar, !unicode.IsPrint(r):
			return -1
		default:
			return r
		}
	}, strings.ToValidUTF8(raw, ""))
	name := []rune(strings.Join(strings.Fields(visible), " "))
	if len(name) > maxClientNameRunes {
		name = name[:maxClientNameRunes]
	}
	return strings.TrimSpace(string(name))
}

// newGrantID names a grant without revealing its refresh token.
func newGrantID() (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	return token[:22], nil
}

// grantID returns the record's ID. A record from before grants had IDs gets one
// derived from its refresh token, which its next renewal then keeps.
func (r *refreshRecord) grantID(token string) string {
	if r.GrantID != "" {
		return r.GrantID
	}
	sum := sha256.Sum256([]byte("paprika/unnamed-grant/v1\x00" + token))
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

// redirectOrigin is where a client's redirect URI leads, without the path or
// query. That is what tells someone "this computer" from another host.
func redirectOrigin(redirectURI string) string {
	u, err := url.Parse(redirectURI)
	if err != nil || u.Host == "" || len(u.Host) > 255 {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

type liveGrant struct {
	id     string
	key    string
	record refreshRecord
}

// liveGrants returns this surface's grants that match.
func (s *Server) liveGrants(ctx context.Context, match func(*liveGrant) bool) ([]liveGrant, error) {
	var grants []liveGrant
	prefix := refreshKey("")
	err := s.cache.ScanPrefix(ctx, prefix, func(key string, payload []byte) error {
		grant := liveGrant{key: key}
		if json.Unmarshal(payload, &grant.record) != nil || grant.record.Audience != s.audience || grant.record.ClientID == "" {
			return nil // not a grant this surface could renew
		}
		grant.id = grant.record.grantID(strings.TrimPrefix(key, prefix))
		if match(&grant) {
			grants = append(grants, grant)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list agent grants: %w", err)
	}
	return grants, nil
}

// endGrant removes the grant with id if allowed says so, and returns what it
// removed. A renewal in flight either loses, because its predecessor is gone,
// or wins, and then the next pass removes its successor. A caller who may not
// end the grant gets errOAuthGrantNotFound, the same as for an unknown ID.
func (s *Server) endGrant(ctx context.Context, id string, allowed func(*refreshRecord) bool) (*refreshRecord, error) {
	for range maxEndGrantPasses {
		grants, err := s.liveGrants(ctx, func(g *liveGrant) bool { return g.id == id && allowed(&g.record) })
		if err != nil {
			return nil, err
		}
		if len(grants) == 0 {
			return nil, errOAuthGrantNotFound
		}
		payload, err := s.cache.GetDel(ctx, grants[0].key)
		if err != nil {
			return nil, fmt.Errorf("end agent grant: %w", err)
		}
		if len(payload) > 0 {
			return &grants[0].record, nil
		}
	}
	return nil, errGrantKeepsRenewing
}

type agentOwner struct {
	Subject string `json:"subject"`
	Email   string `json:"email,omitempty"`
	Name    string `json:"name,omitempty"`
}

// agentAccess is one agent as the console shows it. Times are RFC 3339, and
// absent when the grant is older than the release that started recording them.
type agentAccess struct {
	ID string `json:"id"`
	// ClientName is what the client calls itself. Nothing verifies it.
	ClientName    string     `json:"clientName,omitempty"`
	ClientID      string     `json:"clientId"`
	ReturnsTo     string     `json:"returnsTo,omitempty"`
	Scopes        []string   `json:"scopes"`
	ApprovedAt    string     `json:"approvedAt,omitempty"`
	LastRenewedAt string     `json:"lastRenewedAt,omitempty"`
	AccessUntil   string     `json:"accessUntil,omitempty"`
	ExpiresAt     string     `json:"expiresAt,omitempty"`
	Owner         agentOwner `json:"owner"`
	Yours         bool       `json:"yours"`
}

type agentListResponse struct {
	Agents            []agentAccess `json:"agents"`
	CanManageEveryone bool          `json:"canManageEveryone"`
	// ScopesSupported tells the console what an agent can be let do here.
	ScopesSupported     []string `json:"scopesSupported"`
	AccessTokenSeconds  int64    `json:"accessTokenSeconds"`
	SignInMaxAgeSeconds int64    `json:"signInMaxAgeSeconds"`
}

type agentEndedResponse struct {
	ID string `json:"id"`
	// AccessUntil is the latest moment the token it already holds can work.
	AccessUntil string `json:"accessUntil"`
}

func unixTime(seconds int64) string {
	if seconds == 0 {
		return ""
	}
	return time.Unix(seconds, 0).UTC().Format(time.RFC3339)
}

func (s *Server) describeGrant(g *liveGrant, viewer *auth.Principal) agentAccess {
	expires := int64(0)
	if g.record.RenewedAt > 0 {
		expires = time.Unix(g.record.RenewedAt, 0).Add(s.refreshTTL).Unix()
	}
	return agentAccess{
		ID:            g.id,
		ClientName:    g.record.ClientName,
		ClientID:      g.record.ClientID,
		ReturnsTo:     g.record.ReturnsTo,
		Scopes:        append([]string{}, strings.Fields(g.record.Scope)...),
		ApprovedAt:    unixTime(g.record.ApprovedAt),
		LastRenewedAt: unixTime(g.record.RenewedAt),
		AccessUntil:   unixTime(g.record.AccessUntil),
		ExpiresAt:     unixTime(expires),
		Owner:         agentOwner{Subject: g.record.Subject, Email: g.record.Email, Name: g.record.Name},
		Yours:         g.record.Subject == viewer.Subject,
	}
}

// managesEveryone reports whether p may see and end other people's agents. It
// takes admin on agents across every namespace and project, so an admin of one
// project does not qualify.
func (s *Server) managesEveryone(ctx context.Context, p *auth.Principal) bool {
	return s.agentAuthorizer != nil &&
		s.agentAuthorizer.Authorize(auth.WithPermission(ctx, auth.PermissionAgentsManage), p, auth.ActionAdmin, auth.ResourceAgents, "*", "*") == nil
}

// consoleOnly serves next to a signed-in console user, within the per-person
// request rate. An agent's own token has another audience and is refused, so an
// agent can neither list nor end access.
func (s *Server) consoleOnly(next http.HandlerFunc) http.HandlerFunc {
	limited := s.LimitPrincipal(next)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		principal, err := s.authorizeAuthenticator.Authenticate(auth.WithRequest(r.Context(), r))
		if err != nil || principal.Subject == "" {
			s.writeUnauthenticated(w)
			return
		}
		// Opening the agents page counts as being seen here. Without a shared
		// store it is the only sign of the person between approvals.
		if err := s.identities.Record(r.Context(), principal); err != nil {
			log.FromContext(r.Context()).Error(err, "Failed to record a signed-in identity")
		}
		limited.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), principal)))
	}
}

// handleListAgents implements GET <prefix>/agents: the caller's own agents, or
// with ?everyone=true everyone's, for someone who may manage them.
func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	viewer := auth.PrincipalFromContext(ctx)
	manages := s.managesEveryone(ctx, viewer)
	everyone := r.URL.Query().Get("everyone") == "true"
	if everyone && !manages {
		writeOAuthError(w, http.StatusForbidden, "access_denied", "seeing everyone's agents needs admin on agents")
		return
	}
	grants, err := s.liveGrants(ctx, func(g *liveGrant) bool {
		return everyone || g.record.Subject == viewer.Subject
	})
	if err != nil {
		log.FromContext(ctx).Error(err, "Failed to list agent access", "surface", s.routePrefix)
		writeGrantError(w, err, "")
		return
	}
	slices.SortFunc(grants, func(a, b liveGrant) int {
		return cmp.Or(cmp.Compare(b.record.RenewedAt, a.record.RenewedAt), cmp.Compare(a.id, b.id))
	})
	agents := make([]agentAccess, 0, len(grants))
	for i := range grants {
		agents = append(agents, s.describeGrant(&grants[i], viewer))
	}
	writeJSON(w, http.StatusOK, agentListResponse{
		Agents:              agents,
		CanManageEveryone:   manages,
		ScopesSupported:     s.scopesSupported(),
		AccessTokenSeconds:  int64(s.accessTTL.Seconds()),
		SignInMaxAgeSeconds: int64(s.identities.maxAge.Seconds()),
	})
}

// handleEndAgent implements DELETE <prefix>/agents/{id}. The agent can't renew
// afterwards. What it already holds works until accessUntil at the latest.
func (s *Server) handleEndAgent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	viewer := auth.PrincipalFromContext(ctx)
	id := r.PathValue("id")
	manages := s.managesEveryone(ctx, viewer)
	ended, err := s.endGrant(ctx, id, func(rec *refreshRecord) bool {
		return manages || rec.Subject == viewer.Subject
	})
	if err != nil {
		s.auditEnd(ctx, viewer, id, nil, err)
		if !errors.Is(err, errOAuthGrantNotFound) {
			log.FromContext(ctx).Error(err, "Failed to end agent access", "surface", s.routePrefix, "grant", id)
			writeGrantError(w, err, "")
			return
		}
		writeOAuthError(w, http.StatusNotFound, "not_found", "no such agent access")
		return
	}
	if ended.AccessUntil == 0 {
		// Granted before this was recorded, so at most one lifetime from now.
		ended.AccessUntil = time.Now().Add(s.accessTTL).Unix()
	}
	s.auditEnd(ctx, viewer, id, ended, nil)
	writeJSON(w, http.StatusOK, agentEndedResponse{ID: id, AccessUntil: unixTime(ended.AccessUntil)})
}

func (s *Server) auditEnd(ctx context.Context, viewer *auth.Principal, id string, ended *refreshRecord, failure error) {
	event := audit.Event{
		Principal: viewer.Subject,
		Action:    "delete",
		Resource:  auditResourceAgentAccess,
		Name:      id,
		Success:   failure == nil,
		Extra:     map[string]string{"surface": s.routePrefix},
	}
	switch {
	case errors.Is(failure, errOAuthGrantNotFound):
		event.Error = "not found"
	case failure != nil:
		event.Error = "storage unavailable"
	default:
		event.Extra["owner"] = ended.Subject
		event.Extra["clientId"] = ended.ClientID
		event.Extra["clientName"] = ended.ClientName
		event.Extra["accessUntil"] = unixTime(ended.AccessUntil)
	}
	s.auditor.Record(ctx, event)
}
