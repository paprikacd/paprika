package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/cache"
)

const (
	// DefaultSignInMaxAge is how long an agent can go on renewing after its
	// owner last signed in to Paprika. It matches how long a console browser
	// session lasts before it needs a fresh login.
	DefaultSignInMaxAge = 7 * 24 * time.Hour

	// identityRewriteInterval spaces out writes for an unchanged identity, so an
	// open console tab renewing its session does not rewrite storage each time.
	identityRewriteInterval = 10 * time.Minute
)

// errSignInRequired means nobody has seen the grant's owner sign in recently
// enough to say which groups they are in now.
var errSignInRequired = errors.New("the owner of this grant must sign in to Paprika again")

// identityRecord is the groups a person had when a credential was issued.
//
//nolint:tagliatelle // internal cache-only serialization, in the style of the grant records beside it.
type identityRecord struct {
	Groups []string `json:"groups"`
	AsOf   int64    `json:"as_of"` // Unix seconds; 0 means it was never recorded
	// VerifiedEmail is the person's email if the sign-in provider verified it.
	VerifiedEmail string `json:"verified_email,omitempty"`
}

// IdentityStore remembers the groups each person had when they last signed in.
// Paprika has no directory to ask, so a sign-in is the only time it learns
// them. Agent access renews by this record rather than by the groups saved when
// the person approved the agent.
type IdentityStore struct {
	cache  *cache.Cache
	maxAge time.Duration
	now    func() time.Time
}

// NewIdentityStore keeps identities in store. A zero maxAge selects
// DefaultSignInMaxAge. Surfaces that share people should share the store.
func NewIdentityStore(store *cache.Cache, maxAge time.Duration) *IdentityStore {
	return &IdentityStore{cache: store, maxAge: defaultDuration(maxAge, DefaultSignInMaxAge), now: time.Now}
}

func identityKey(subject string) string {
	return "mcp:identity:" + subject
}

// identityOf reads the groups p carries and when they were current. An
// authenticator that gives no issue time vouches for the credential now.
func (s *IdentityStore) identityOf(p *auth.Principal) identityRecord {
	now := s.now()
	asOf := now
	if !p.IssuedAt.IsZero() && p.IssuedAt.Before(now) {
		asOf = p.IssuedAt
	}
	return identityRecord{
		Groups: append([]string{}, p.Groups...), AsOf: asOf.Unix(),
		VerifiedEmail: verifiedEmail(p.Email, p.EmailVerified),
	}
}

func verifiedEmail(email string, verified bool) string {
	if !verified {
		return ""
	}
	return email
}

// verifies reports whether email is the one the last sign-in vouched for. A
// grant keeps the email it was approved with, so a later one doesn't count.
func (r *identityRecord) verifies(email string) bool {
	return email != "" && strings.EqualFold(r.VerifiedEmail, email)
}

// Record saves the groups p signed in with. An older credential never replaces
// what a newer one said.
func (s *IdentityStore) Record(ctx context.Context, p *auth.Principal) error {
	if p == nil || p.Subject == "" {
		return errors.New("an identity needs a subject")
	}
	next := s.identityOf(p)
	previous, found, err := s.lookup(ctx, p.Subject)
	if err != nil {
		return err
	}
	if found && !next.replaces(&previous) {
		return nil
	}
	payload, err := json.Marshal(next)
	if err != nil {
		return fmt.Errorf("encode signed-in identity: %w", err)
	}
	if err := s.cache.Set(ctx, identityKey(p.Subject), payload, s.maxAge); err != nil {
		return fmt.Errorf("store signed-in identity: %w", err)
	}
	return nil
}

// replaces reports whether r is worth storing over previous: it is no older,
// and says something new or refreshes a record that has aged.
func (r *identityRecord) replaces(previous *identityRecord) bool {
	if r.AsOf < previous.AsOf {
		return false
	}
	fresh := time.Duration(r.AsOf-previous.AsOf)*time.Second < identityRewriteInterval
	same := r.VerifiedEmail == previous.VerifiedEmail && slices.Equal(r.Groups, previous.Groups)
	return !fresh || !same
}

func (s *IdentityStore) lookup(ctx context.Context, subject string) (identityRecord, bool, error) {
	var record identityRecord
	payload, err := s.cache.Get(ctx, identityKey(subject))
	if err != nil {
		return record, false, fmt.Errorf("read signed-in identity: %w", err)
	}
	if len(payload) == 0 {
		return record, false, nil
	}
	if err := json.Unmarshal(payload, &record); err != nil {
		return record, false, fmt.Errorf("decode signed-in identity: %w", err)
	}
	return record, true, nil
}

// current returns the latest known groups for subject: those from their last
// sign-in, or the ones saved with the grant when that is newer or all there is.
//
// It refuses, with errSignInRequired, once even the latest is older than maxAge.
// A grant from before sign-ins were recorded has no date. Its count starts at
// its first renewal, so an upgrade does not disconnect every agent at once.
func (s *IdentityStore) current(ctx context.Context, subject string, saved identityRecord) (identityRecord, error) {
	latest, found, err := s.lookup(ctx, subject)
	if err != nil {
		return identityRecord{}, err
	}
	if found && latest.AsOf >= saved.AsOf {
		saved = latest
	}
	now := s.now()
	if saved.AsOf == 0 {
		saved.AsOf = now.Unix()
	}
	if now.Sub(time.Unix(saved.AsOf, 0)) > s.maxAge {
		return identityRecord{}, errSignInRequired
	}
	return saved, nil
}
