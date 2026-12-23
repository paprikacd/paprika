// Package cache provides caching abstractions for Paprika.
//
// GetDeleter.GetDel requires Redis >= 6.2 when backed by RedisCache: it is
// implemented via the native GETDEL command, which does not exist on older
// Redis servers.
package cache

import (
	"context"
	"errors"
	"time"
)

// Getter retrieves cached values.
type Getter interface {
	Get(ctx context.Context, key string) ([]byte, error)
}

// Setter stores values in the cache.
type Setter interface {
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
}

// Deleter removes values from the cache.
type Deleter interface {
	Delete(ctx context.Context, key string) error
}

// GetDeleter atomically retrieves and removes a value in one operation, so
// two concurrent callers racing the same single-use key (an OAuth
// authorization code or refresh token) can never both observe it present:
// exactly one GetDel call gets the value and deletes it, every other
// concurrent or subsequent call sees it already gone. Like Getter.Get, a
// miss (key absent or expired) is reported as (nil, nil), not an error.
type GetDeleter interface {
	GetDel(ctx context.Context, key string) ([]byte, error)
}

// ConditionalReplacer atomically replaces an unchanged, unexpired entry
// with a new entry. It prevents a refresh grant being consumed without its
// successor being stored, while preserving single-use semantics. It reports
// false, and stores nothing, when oldKey is gone or no longer holds expected.
type ConditionalReplacer interface {
	Replace(ctx context.Context, oldKey string, expected []byte, newKey string, value []byte, ttl time.Duration) (bool, error)
}

var (
	errReplaceSameKey         = errors.New("cache replacement needs a different key")
	errReplaceSuccessorExists = errors.New("cache replacement key already exists")
)

// PrefixScanner visits every live entry whose key starts with prefix. It is
// for rare administrative reads, not a request path: a backend may read its
// whole keyspace. Each key is visited at most once. A backend without
// snapshots can miss an entry that is replaced under another key mid-scan.
type PrefixScanner interface {
	ScanPrefix(ctx context.Context, prefix string, visit func(key string, value []byte) error) error
}

// Pinger checks connectivity to the cache backend.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Closer closes the cache connection.
type Closer interface {
	Close() error
}

// PrefixDeleter removes all cache entries matching a key prefix.
type PrefixDeleter interface {
	DeleteByPrefix(ctx context.Context, prefix string) error
}

// cacheImpl is the union of the fine-grained cache roles. It is kept unexported
// so that callers depend on the smallest role interface practical instead of a
// single producer-side composed interface.
type cacheImpl interface {
	Getter
	Setter
	Deleter
	GetDeleter
	ConditionalReplacer
	PrefixScanner
	Pinger
	Closer
	PrefixDeleter
}

// Cache is a concrete key-value cache with TTL support. The exported methods
// are promoted from the embedded role interfaces, so consumers can define their
// own composed interfaces or depend on individual roles such as Getter,
// Setter, or PrefixDeleter.
type Cache struct {
	cacheImpl
}

//go:generate mockgen -destination=mocks/cache.go -package=mocks -typed . Getter,Setter,Deleter,GetDeleter,Pinger,Closer,PrefixDeleter

// Key helpers for Paprika cache namespaces.
const (
	// ManifestCachePrefix is used for rendered manifest YAML.
	ManifestCachePrefix = "manifest"
	// SourceCachePrefix is used for source resolution results.
	SourceCachePrefix = "source"
)

// ManifestKey returns a cache key for a rendered manifest.
func ManifestKey(sourceType, sourceURL, revision string, params map[string]string) string {
	return manifestSourcePrefix(sourceType, sourceURL) + ":" + hashKey(revision) + ":" + hashKey(mapHash(params))
}

// SourceKey returns a cache key for a source resolution result.
func SourceKey(sourceType, sourceURL, revision string) string {
	return sourceSourcePrefix(sourceType, sourceURL) + ":" + hashKey(revision)
}

func manifestSourcePrefix(sourceType, sourceURL string) string {
	return ManifestCachePrefix + ":" + hashKey(sourceType+"|"+sourceURL)
}

func sourceSourcePrefix(sourceType, sourceURL string) string {
	return SourceCachePrefix + ":" + hashKey(sourceType+"|"+sourceURL)
}
