package cache

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"time"

	"github.com/benebsworth/paprika/internal/clock"
)

// MemoryCache implements Cache with an in-memory map.
// This is suitable for local development and unit tests.
type MemoryCache struct {
	mu    sync.RWMutex
	items map[string]memoryItem
	clock clock.Clock
}

type memoryItem struct {
	value  []byte
	expiry time.Time
}

// NewMemoryCache creates a new in-memory cache.
func NewMemoryCache() *MemoryCache {
	return NewMemoryCacheWithClock(clock.Real{})
}

// NewMemoryCacheWithClock creates a new in-memory cache that uses the provided
// clock for TTL checks. A nil clock falls back to the real clock.
func NewMemoryCacheWithClock(c clock.Clock) *MemoryCache {
	if c == nil {
		c = clock.Real{}
	}
	return &MemoryCache{
		items: make(map[string]memoryItem),
		clock: c,
	}
}

// Get retrieves a value from the in-memory cache.
func (c *MemoryCache) Get(ctx context.Context, key string) ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	item, ok := c.items[key]
	if !ok {
		return nil, nil
	}
	if !item.expiry.IsZero() && c.clock.Now().After(item.expiry) {
		return nil, nil
	}
	return item.value, nil
}

// Set stores a value in the in-memory cache.
func (c *MemoryCache) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var expiry time.Time
	if ttl > 0 {
		expiry = c.clock.Now().Add(ttl)
	}
	c.items[key] = memoryItem{value: value, expiry: expiry}
	return nil
}

// Delete removes a value from the in-memory cache.
func (c *MemoryCache) Delete(ctx context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, key)
	return nil
}

// GetDel atomically retrieves and removes key's value under a single write
// lock, so two goroutines racing the same key can never both observe it
// present — exactly one gets the value, and it is gone (deleted, or already
// absent) for everyone else by the time this returns. An expired-but-still
// -present entry is treated as a miss (nil, nil) and evicted while the lock
// is already held, matching Get's expiry semantics.
func (c *MemoryCache) GetDel(_ context.Context, key string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	item, ok := c.items[key]
	if !ok {
		return nil, nil
	}
	delete(c.items, key)
	if !item.expiry.IsZero() && c.clock.Now().After(item.expiry) {
		return nil, nil
	}
	return item.value, nil
}

// Replace swaps an unchanged, unexpired entry for a new one under one lock.
func (c *MemoryCache) Replace(_ context.Context, oldKey string, expected []byte, newKey string, value []byte, ttl time.Duration) (bool, error) {
	if oldKey == newKey {
		return false, errReplaceSameKey
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.clock.Now()
	item, ok := c.items[oldKey]
	if !ok || item.expired(now) || !bytes.Equal(item.value, expected) {
		return false, nil
	}
	if next, exists := c.items[newKey]; exists && !next.expired(now) {
		return false, errReplaceSuccessorExists
	}
	delete(c.items, oldKey)
	var expiry time.Time
	if ttl > 0 {
		expiry = now.Add(ttl)
	}
	c.items[newKey] = memoryItem{value: value, expiry: expiry}
	return true, nil
}

// ScanPrefix visits a snapshot of the live entries whose key starts with
// prefix. visit runs without the lock held, so it may use the cache.
func (c *MemoryCache) ScanPrefix(_ context.Context, prefix string, visit func(key string, value []byte) error) error {
	c.mu.RLock()
	now := c.clock.Now()
	found := make(map[string][]byte)
	for key, item := range c.items {
		if strings.HasPrefix(key, prefix) && !item.expired(now) {
			found[key] = item.value
		}
	}
	c.mu.RUnlock()

	for key, value := range found {
		if err := visit(key, value); err != nil {
			return err
		}
	}
	return nil
}

func (i memoryItem) expired(now time.Time) bool {
	return !i.expiry.IsZero() && now.After(i.expiry)
}

// Ping always succeeds for the in-memory cache.
func (c *MemoryCache) Ping(ctx context.Context) error {
	return nil
}

// Close is a no-op for the in-memory cache.
func (c *MemoryCache) Close() error {
	return nil
}

// DeleteByPrefix removes all in-memory entries whose key starts with prefix.
func (c *MemoryCache) DeleteByPrefix(_ context.Context, prefix string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.items {
		if strings.HasPrefix(key, prefix) {
			delete(c.items, key)
		}
	}
	return nil
}

// Ensure MemoryCache implements the fine-grained cache roles at compile time.
var (
	_ Getter              = (*MemoryCache)(nil)
	_ Setter              = (*MemoryCache)(nil)
	_ Deleter             = (*MemoryCache)(nil)
	_ GetDeleter          = (*MemoryCache)(nil)
	_ ConditionalReplacer = (*MemoryCache)(nil)
	_ PrefixScanner       = (*MemoryCache)(nil)
	_ Pinger              = (*MemoryCache)(nil)
	_ Closer              = (*MemoryCache)(nil)
	_ PrefixDeleter       = (*MemoryCache)(nil)
)
