package apiserver

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"sync"
	"time"

	"github.com/benebsworth/paprika/internal/api/auth"
)

const (
	// Reuse short-lived delegated paprika-observability tokens for half their
	// 30s TTL so every proxied dashboard query still carries >=15s of validity,
	// while parallel widget queries for the same user share one signed token
	// and hit the observability gateway's SelfSignedAuthenticator cache.
	insightsObserveTokenTTL        = 30 * time.Second
	insightsObserveTokenRefreshTTL = insightsObserveTokenTTL / 2
	insightsObserveTokenCacheCap   = 1024
)

type cachedObserveToken struct {
	token        string
	refreshAfter time.Time
}

type observeTokenCache struct {
	mu      sync.RWMutex
	entries map[[32]byte]cachedObserveToken
}

func (c *observeTokenCache) getOrMint(
	secret []byte,
	issuer string,
	principal *auth.Principal,
	mint func() (string, error),
) (string, error) {
	key := hashObserveTokenKey(secret, issuer, principal)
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

func (c *observeTokenCache) store(key [32]byte, token string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[[32]byte]cachedObserveToken, 16)
	}
	if len(c.entries) >= insightsObserveTokenCacheCap {
		for k, v := range c.entries {
			if !now.Before(v.refreshAfter) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= insightsObserveTokenCacheCap {
			clear(c.entries)
		}
	}
	c.entries[key] = cachedObserveToken{
		token:        token,
		refreshAfter: now.Add(insightsObserveTokenRefreshTTL),
	}
}

func hashObserveTokenKey(secret []byte, issuer string, p *auth.Principal) [32]byte {
	var stackBuf [512]byte
	buf := stackBuf[:0]
	buf = appendProxyLenBytes(buf, secret)
	buf = appendProxyLenString(buf, issuer)
	buf = appendProxyLenString(buf, p.Subject)
	buf = appendProxyLenString(buf, p.Email)
	buf = appendProxyLenString(buf, p.Name)
	buf = appendProxyLenString(buf, p.Agent)
	var flags byte
	if p.EmailVerified {
		flags |= 1
	}
	if p.Groups != nil {
		flags |= 2
	}
	buf = append(buf, flags)
	for _, g := range p.Groups {
		buf = appendProxyLenString(buf, g)
	}
	return sha256.Sum256(buf)
}

func appendProxyLenBytes(buf, b []byte) []byte {
	buf = binary.LittleEndian.AppendUint64(buf, uint64(len(b)))
	return append(buf, b...)
}

func appendProxyLenString(buf []byte, s string) []byte {
	buf = binary.LittleEndian.AppendUint64(buf, uint64(len(s)))
	return append(buf, s...)
}

// acceptsGzipEncoding reports whether an HTTP Accept-Encoding header accepts
// gzip responses (excluding explicit q=0 rejections).
func acceptsGzipEncoding(header string) bool {
	if header == "" {
		return false
	}
	for part := range strings.SplitSeq(header, ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		if !isZeroQuality(params) {
			return true
		}
	}
	return false
}

func isZeroQuality(params string) bool {
	for param := range strings.SplitSeq(params, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(param), "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
			continue
		}
		q := strings.TrimSpace(v)
		return q == "0" || q == "0.0" || q == "0.00" || q == "0.000"
	}
	return false
}
