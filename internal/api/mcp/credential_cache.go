package mcp

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"sync"
	"time"

	"github.com/benebsworth/paprika/internal/api/auth"
)

const (
	// Reuse each short-lived internal token for half its 30s TTL so every
	// in-process Connect or gateway hop still carries at least 15s of validity,
	// while burst tool calls from the same principal avoid re-signing a JWT and
	// hit the downstream SelfSignedAuthenticator principal cache.
	internalCredentialCacheTTL = consoleCredentialTTL / 2
	internalCredentialCacheCap = 1024
)

type cachedInternalCredential struct {
	token        string
	refreshAfter time.Time
}

// internalCredentialCache caches short-lived internal JWTs minted by an MCP
// Server for in-process console and observability-gateway hops. Zero-value ready.
type internalCredentialCache struct {
	mu      sync.RWMutex
	entries map[[32]byte]cachedInternalCredential
}

func (c *internalCredentialCache) getOrMint(key [32]byte, mint func() (string, error)) (string, error) {
	now := time.Now()
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if ok && now.Before(entry.refreshAfter) {
		return entry.token, nil
	}

	token, err := mint()
	if err != nil {
		return "", err
	}

	c.store(key, token, now)
	return token, nil
}

func (c *internalCredentialCache) store(key [32]byte, token string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[[32]byte]cachedInternalCredential, 16)
	}
	if len(c.entries) >= internalCredentialCacheCap {
		for k, v := range c.entries {
			if !now.Before(v.refreshAfter) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= internalCredentialCacheCap {
			clear(c.entries)
		}
	}
	c.entries[key] = cachedInternalCredential{
		token:        token,
		refreshAfter: now.Add(internalCredentialCacheTTL),
	}
}

func hashInternalCredentialKey(secret []byte, audience, issuer, scope string, p *auth.Principal) [32]byte {
	var stackBuf [512]byte
	buf := stackBuf[:0]
	buf = appendLenBytes(buf, secret)
	buf = appendLenString(buf, audience)
	buf = appendLenString(buf, issuer)
	buf = appendLenString(buf, scope)
	buf = appendLenString(buf, p.Subject)
	buf = appendLenString(buf, p.Email)
	buf = appendLenString(buf, p.Name)
	buf = appendLenString(buf, cmp.Or(p.Agent, unnamedAgent))

	var flags byte
	if p.EmailVerified {
		flags |= 1
	}
	if p.Groups != nil {
		flags |= 2
	}
	buf = append(buf, flags)
	for _, g := range p.Groups {
		buf = appendLenString(buf, g)
	}
	return sha256.Sum256(buf)
}

func appendLenBytes(buf, b []byte) []byte {
	buf = binary.LittleEndian.AppendUint64(buf, uint64(len(b)))
	return append(buf, b...)
}

func appendLenString(buf []byte, s string) []byte {
	buf = binary.LittleEndian.AppendUint64(buf, uint64(len(s)))
	return append(buf, s...)
}
