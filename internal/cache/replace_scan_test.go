package cache

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// grantStores are the backends an OAuth grant can live in. Ending agent access
// relies on each behaving the same.
func grantStores(t *testing.T) map[string]*Cache {
	t.Helper()
	redisCache, _ := newTestRedisCache(t)
	return map[string]*Cache{
		"memory": {cacheImpl: NewMemoryCache()},
		"redis":  {cacheImpl: redisCache},
		"secret": sessionTestCache(t, sessionTestClient(t)),
	}
}

func TestReplaceNeedsTheUnchangedPredecessor(t *testing.T) {
	for name, store := range grantStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Set(ctx, "mcp:refresh:a", []byte("one"), time.Hour))

			replaced, err := store.Replace(ctx, "mcp:refresh:a", []byte("other"), "mcp:refresh:b", []byte("two"), time.Hour)
			require.NoError(t, err)
			assert.False(t, replaced, "a changed predecessor must not be replaced")

			replaced, err = store.Replace(ctx, "mcp:refresh:a", []byte("one"), "mcp:refresh:b", []byte("two"), time.Hour)
			require.NoError(t, err)
			assert.True(t, replaced)
			old, err := store.Get(ctx, "mcp:refresh:a")
			require.NoError(t, err)
			assert.Empty(t, old)

			removed, err := store.GetDel(ctx, "mcp:refresh:b")
			require.NoError(t, err)
			assert.Equal(t, []byte("two"), removed)
			replaced, err = store.Replace(ctx, "mcp:refresh:b", []byte("two"), "mcp:refresh:c", []byte("three"), time.Hour)
			require.NoError(t, err)
			assert.False(t, replaced, "a removed predecessor must not come back")
			next, err := store.Get(ctx, "mcp:refresh:c")
			require.NoError(t, err)
			assert.Empty(t, next)

			require.NoError(t, store.Set(ctx, "mcp:refresh:d", []byte("four"), time.Hour))
			require.NoError(t, store.Set(ctx, "mcp:refresh:e", []byte("five"), time.Hour))
			_, err = store.Replace(ctx, "mcp:refresh:d", []byte("four"), "mcp:refresh:e", []byte("six"), time.Hour)
			require.Error(t, err, "a taken successor key must not be overwritten")
			_, err = store.Replace(ctx, "mcp:refresh:d", []byte("four"), "mcp:refresh:d", []byte("six"), time.Hour)
			require.Error(t, err)
		})
	}
}

func TestReplaceHasOneWinner(t *testing.T) {
	for name, store := range grantStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Set(ctx, "mcp:refresh:old", []byte("grant"), time.Hour))
			var winners atomic.Int32
			var wg sync.WaitGroup
			for i := range 6 {
				wg.Go(func() {
					won, err := store.Replace(ctx, "mcp:refresh:old", []byte("grant"), "mcp:refresh:"+strconv.Itoa(i), []byte("grant"), time.Hour)
					assert.NoError(t, err)
					if won {
						winners.Add(1)
					}
				})
			}
			wg.Wait()
			assert.Equal(t, int32(1), winners.Load())
		})
	}
}

func TestScanPrefixVisitsLiveMatchesOnly(t *testing.T) {
	for name, store := range grantStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Set(ctx, "mcp:refresh:a", []byte("one"), time.Hour))
			require.NoError(t, store.Set(ctx, "mcp:refresh:b", []byte("two"), time.Hour))
			require.NoError(t, store.Set(ctx, "mcp:identity:a", []byte("person"), time.Hour))
			require.NoError(t, store.Set(ctx, "mcp:code:a", []byte("code"), time.Hour))

			found := map[string]string{}
			require.NoError(t, store.ScanPrefix(ctx, "mcp:refresh:", func(key string, value []byte) error {
				found[key] = string(value)
				return nil
			}))
			assert.Equal(t, map[string]string{"mcp:refresh:a": "one", "mcp:refresh:b": "two"}, found)

			stop := errors.New("stop")
			assert.ErrorIs(t, store.ScanPrefix(ctx, "mcp:refresh:", func(string, []byte) error { return stop }), stop)
		})
	}
}

// An entry that keeps moving to a new key is in every scan exactly once.
func TestScanPrefixNeverMissesAMovingEntry(t *testing.T) {
	for name, store := range grantStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, store.Set(ctx, "mcp:refresh:0", []byte("grant"), time.Hour))
			var done atomic.Bool
			var mover sync.WaitGroup
			mover.Go(func() {
				for i := 0; !done.Load(); i++ {
					from, to := fmt.Sprintf("mcp:refresh:%d", i), fmt.Sprintf("mcp:refresh:%d", i+1)
					moved, err := store.Replace(ctx, from, []byte("grant"), to, []byte("grant"), time.Hour)
					if !assert.NoError(t, err) || !assert.True(t, moved) {
						return
					}
				}
			})
			for range 200 {
				visits := 0
				assert.NoError(t, store.ScanPrefix(ctx, "mcp:refresh:", func(string, []byte) error {
					visits++
					return nil
				}))
				assert.Equal(t, 1, visits)
			}
			done.Store(true)
			mover.Wait()
		})
	}
}

func TestScanPrefixSkipsExpiredEntries(t *testing.T) {
	visitNothing := func(string, []byte) error { return errors.New("visited an expired entry") }

	memory := NewMemoryCache()
	require.NoError(t, memory.Set(context.Background(), "mcp:refresh:a", []byte("one"), time.Nanosecond))
	time.Sleep(time.Millisecond)
	require.NoError(t, memory.ScanPrefix(context.Background(), "mcp:refresh:", visitNothing))
	replaced, err := memory.Replace(context.Background(), "mcp:refresh:a", []byte("one"), "mcp:refresh:b", []byte("two"), time.Hour)
	require.NoError(t, err)
	assert.False(t, replaced)

	secret := sessionTestCache(t, sessionTestClient(t))
	require.NoError(t, secret.Set(t.Context(), "mcp:refresh:a", []byte("one"), time.Nanosecond))
	time.Sleep(time.Millisecond)
	require.NoError(t, secret.ScanPrefix(t.Context(), "mcp:refresh:", visitNothing))
}

// Identities outlive the short login records, and many people sign in, so they
// must not count against the cap that keeps login traffic from filling storage.
func TestSecretCacheKeepsIdentitiesApartFromTemporaryRecords(t *testing.T) {
	assert.Contains(t, secretEntryKey("mcp:identity:person"), secretEntryPrefix+"identity.")
	assert.Contains(t, secretEntryKey("mcp:refresh:token"), secretEntryPrefix+"refresh.")
	assert.Contains(t, secretEntryKey("mcp:code:token"), secretEntryPrefix+"temporary.")
}
