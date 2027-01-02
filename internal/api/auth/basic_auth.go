package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/sync/singleflight"
)

// BasicAuthConfig configures HTTP Basic authentication.
type BasicAuthConfig struct {
	// Username is the allowed username.
	Username string
	// PasswordHash is the bcrypt hash of the allowed password.
	PasswordHash string
}

// bcrypt verification costs ~100ms on a full core (~1s at the e2e apiServer's
// 100m limit) and runs per request — a DoS amplifier where unauthenticated
// floods burn CPU proportional to request rate. Basic-auth clients resend the
// same credential on every request, so verified results are cached briefly:
// repeat requests hit the cache and floods of an identical credential share
// one verification via singleflight. The TTL bounds how long a rotated
// password stays accepted.
const (
	basicAuthCacheTTL = time.Minute
	basicAuthCacheCap = 1024
)

// authResult is a cached verification outcome for one credential.
type authResult struct {
	ok      bool
	expires time.Time
}

// BasicAuthenticator implements HTTP Basic authentication.
type BasicAuthenticator struct {
	username      string
	usernameBytes []byte
	hash          string

	mu    sync.RWMutex
	cache map[[32]byte]authResult
	group singleflight.Group
}

// NewBasicAuthenticator creates a new BasicAuthenticator.
func NewBasicAuthenticator(cfg BasicAuthConfig) (*BasicAuthenticator, error) {
	if cfg.Username == "" {
		return nil, errors.New("basic auth username is required")
	}
	if cfg.PasswordHash == "" {
		return nil, errors.New("basic auth passwordHash is required")
	}

	return &BasicAuthenticator{
		username:      cfg.Username,
		usernameBytes: []byte(cfg.Username),
		hash:          cfg.PasswordHash,
		cache:         make(map[[32]byte]authResult),
	}, nil
}

// Authenticate validates the Basic auth header.
func (b *BasicAuthenticator) Authenticate(ctx context.Context) (*Principal, error) {
	req, err := requestFromContext(ctx)
	if err != nil {
		return nil, errors.Join(err, ErrUnauthenticated)
	}

	auth := req.Header().Get("Authorization")
	if auth == "" {
		return nil, ErrUnauthenticated
	}

	scheme, encoded, ok := strings.Cut(auth, " ")
	if !ok || !strings.EqualFold(scheme, "Basic") {
		return nil, fmt.Errorf("invalid authorization header: %w", ErrUnauthenticated)
	}

	var stackBuf [256]byte
	decoded, err := decodeBasicCredentials(encoded, &stackBuf)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("invalid base64: %w", err), ErrUnauthenticated)
	}

	usernameBytes, passwordBytes, ok := bytes.Cut(decoded, []byte(":"))
	if !ok {
		return nil, fmt.Errorf("invalid credentials format: %w", ErrUnauthenticated)
	}

	if subtle.ConstantTimeCompare(usernameBytes, b.usernameBytes) != 1 {
		return nil, ErrUnauthenticated
	}

	key := sha256.Sum256(decoded)
	if !b.verifyCredential(key, passwordBytes) {
		return nil, ErrUnauthenticated
	}

	return b.principal(), nil
}

// verifyCredential checks the password against the bcrypt hash. A cached
// result serves repeat requests; on a miss, singleflight shares one bcrypt
// verification across concurrent requests carrying the same credential, and
// the outcome is stored for basicAuthCacheTTL.
func (b *BasicAuthenticator) verifyCredential(key [32]byte, password []byte) bool {
	if ok, hit := b.lookup(key); hit {
		return ok
	}
	v, err, _ := b.group.Do(string(key[:]), func() (interface{}, error) {
		ok := bcrypt.CompareHashAndPassword([]byte(b.hash), password) == nil
		b.store(key, ok)
		return ok, nil
	})
	if err != nil {
		return false
	}
	verified, ok := v.(bool)
	if !ok {
		return false
	}
	return verified
}

func (b *BasicAuthenticator) principal() *Principal {
	return &Principal{
		Subject:  b.username,
		Name:     b.username,
		Claims:   map[string]interface{}{"method": "basic"},
		IssuedAt: time.Now(),
	}
}

// lookup returns a cached verification result if one exists and has not
// expired.
func (b *BasicAuthenticator) lookup(key [32]byte) (ok, hit bool) {
	b.mu.RLock()
	e, hit := b.cache[key]
	b.mu.RUnlock()
	if !hit {
		return false, false
	}
	if time.Now().After(e.expires) {
		b.mu.Lock()
		if cur, exists := b.cache[key]; exists && time.Now().After(cur.expires) {
			delete(b.cache, key)
		}
		b.mu.Unlock()
		return false, false
	}
	return e.ok, true
}

// store records a verification result, evicting expired entries (or an
// arbitrary entry if still at capacity) so a flood of unique credentials
// cannot grow the cache without bound.
func (b *BasicAuthenticator) store(key [32]byte, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.cache) >= basicAuthCacheCap {
		now := time.Now()
		for k, e := range b.cache {
			if now.After(e.expires) {
				delete(b.cache, k)
			}
		}
		if len(b.cache) >= basicAuthCacheCap {
			for k := range b.cache {
				delete(b.cache, k)
				break
			}
		}
	}
	b.cache[key] = authResult{ok: ok, expires: time.Now().Add(basicAuthCacheTTL)}
}

// decodeBasicCredentials decodes a Basic auth base64 payload into the caller's
// stack buffer when it fits, avoiding a per-request heap allocation on the hot path.
func decodeBasicCredentials(encoded string, dst *[256]byte) ([]byte, error) {
	if base64.StdEncoding.DecodedLen(len(encoded)) <= len(dst) {
		n, err := base64.StdEncoding.Decode(dst[:], []byte(encoded))
		if err != nil {
			return nil, fmt.Errorf("decode basic credentials: %w", err)
		}
		return dst[:n], nil
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode basic credentials: %w", err)
	}
	return decoded, nil
}
