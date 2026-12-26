// Package auth provides authentication and authorization middleware for the Paprika API.
package auth

import (
	"context"
	"fmt"
	"time"
)

// Principal represents an authenticated user.
type Principal struct {
	Subject string
	Email   string
	// EmailVerified means the sign-in provider says Email belongs to this
	// person. Only then can a role given to user:<email> match.
	EmailVerified bool
	Name          string
	Groups        []string
	Scopes        []string
	// Agent names the agent acting for this person, or is empty when they act
	// themselves. It is what the agent calls itself, so only its presence counts
	// for access.
	Agent  string
	Claims map[string]interface{}
	// IssuedAt is when the credential behind this principal was issued, so when
	// its groups were current. Zero means the authenticator did not say.
	IssuedAt time.Time
}

// SignInObserver is told who signed in, with the identity the login credential
// carries. It must not block for long: the person waits for it.
type SignInObserver func(ctx context.Context, p *Principal)

// IsInGroup returns true if the principal belongs to the given group.
func (p *Principal) IsInGroup(group string) bool {
	for _, g := range p.Groups {
		if g == group {
			return true
		}
	}
	return false
}

// HasScope returns true if the principal has the given claim value.
func (p *Principal) HasScope(key, value string) bool {
	if p.Claims == nil {
		return false
	}
	v, ok := p.Claims[key]
	if !ok {
		return false
	}
	switch val := v.(type) {
	case string:
		return val == value
	case []string:
		for _, s := range val {
			if s == value {
				return true
			}
		}
	case []interface{}:
		for _, s := range val {
			if fmt.Sprintf("%v", s) == value {
				return true
			}
		}
	}
	return false
}

// principalKey is the context key for the authenticated principal.
type principalKey struct{}

// WithPrincipal injects a principal into the context.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFromContext extracts the principal from context.
func PrincipalFromContext(ctx context.Context) *Principal {
	if p, ok := ctx.Value(principalKey{}).(*Principal); ok {
		return p
	}
	return nil
}
