package cache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisCache implements Cache using Redis.
type RedisCache struct {
	client *redis.Client
}

// NewRedisCache creates a new Redis-backed cache.
func NewRedisCache(addr, password string, db int) (*RedisCache, error) {
	client := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: password,
		DB:       db,
	})
	return &RedisCache{client: client}, nil
}

// Get retrieves a value from Redis.
func (c *RedisCache) Get(ctx context.Context, key string) ([]byte, error) {
	val, err := c.client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("redis get: %w", err)
	}
	return val, nil
}

// Set stores a value in Redis with the given TTL.
func (c *RedisCache) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := c.client.Set(ctx, key, value, ttl).Err(); err != nil {
		return fmt.Errorf("redis set: %w", err)
	}
	return nil
}

// Delete removes a value from Redis.
func (c *RedisCache) Delete(ctx context.Context, key string) error {
	if err := c.client.Del(ctx, key).Err(); err != nil {
		return fmt.Errorf("redis del: %w", err)
	}
	return nil
}

// GetDel atomically retrieves and removes a value from Redis via the native
// GETDEL command (Redis >= 6.2), so a value that concurrent callers race for
// is returned to, and deleted for, exactly one of them.
func (c *RedisCache) GetDel(ctx context.Context, key string) ([]byte, error) {
	val, err := c.client.GetDel(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("redis getdel: %w", err)
	}
	return val, nil
}

// replaceScript compares, deletes and stores in one server-side step. It
// returns 1 when it replaced the entry, 0 when the predecessor is gone or
// changed, and -1 when the successor key is already taken.
var replaceScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
if redis.call('EXISTS', KEYS[2]) == 1 then return -1 end
redis.call('DEL', KEYS[1])
if tonumber(ARGV[3]) > 0 then
  redis.call('SET', KEYS[2], ARGV[2], 'PX', ARGV[3])
else
  redis.call('SET', KEYS[2], ARGV[2])
end
return 1
`)

// Replace swaps an unchanged, unexpired entry for a new one atomically.
func (c *RedisCache) Replace(ctx context.Context, oldKey string, expected []byte, newKey string, value []byte, ttl time.Duration) (bool, error) {
	if oldKey == newKey {
		return false, errReplaceSameKey
	}
	millis := int64(0)
	if ttl > 0 {
		millis = max(ttl.Milliseconds(), 1)
	}
	outcome, err := replaceScript.Run(ctx, c.client, []string{oldKey, newKey}, expected, value, millis).Int()
	if err != nil {
		return false, fmt.Errorf("redis replace: %w", err)
	}
	if outcome < 0 {
		return false, errReplaceSuccessorExists
	}
	return outcome == 1, nil
}

// scanPrefixScript reads every key under a prefix, with its value, in one step.
// SCAN from the client can miss an entry that Replace moves to a new key while
// the scan runs, so its caller could take a live entry for a missing one.
var scanPrefixScript = redis.NewScript(`
local found, seen, cursor = {}, {}, '0'
repeat
  local page = redis.call('SCAN', cursor, 'MATCH', ARGV[1], 'COUNT', 1000)
  cursor = page[1]
  for _, key in ipairs(page[2]) do
    if not seen[key] then
      seen[key] = true
      local value = redis.call('GET', key)
      if value then
        found[#found + 1] = key
        found[#found + 1] = value
      end
    end
  end
until cursor == '0'
return found
`)

// ScanPrefix visits a snapshot of the entries whose key starts with prefix.
func (c *RedisCache) ScanPrefix(ctx context.Context, prefix string, visit func(key string, value []byte) error) error {
	found, err := scanPrefixScript.Run(ctx, c.client, nil, prefix+"*").StringSlice()
	if err != nil {
		return fmt.Errorf("redis scan: %w", err)
	}
	for i := 0; i+1 < len(found); i += 2 {
		if err := visit(found[i], []byte(found[i+1])); err != nil {
			return err
		}
	}
	return nil
}

// Ping checks connectivity to Redis.
func (c *RedisCache) Ping(ctx context.Context) error {
	if err := c.client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("redis ping: %w", err)
	}
	return nil
}

// Close closes the Redis connection.
func (c *RedisCache) Close() error {
	if err := c.client.Close(); err != nil {
		return fmt.Errorf("redis close: %w", err)
	}
	return nil
}

// DeleteByPrefix removes all Redis entries whose key starts with prefix.
func (c *RedisCache) DeleteByPrefix(ctx context.Context, prefix string) error {
	iter := c.client.Scan(ctx, 0, prefix+"*", 1000).Iterator()
	for key := range iter.Vals(ctx) {
		if err := c.client.Del(ctx, key).Err(); err != nil {
			return fmt.Errorf("redis del %s: %w", key, err)
		}
	}
	if err := iter.Err(); err != nil {
		return fmt.Errorf("redis scan: %w", err)
	}
	return nil
}

// Ensure RedisCache implements the fine-grained cache roles at compile time.
var (
	_ Getter              = (*RedisCache)(nil)
	_ Setter              = (*RedisCache)(nil)
	_ Deleter             = (*RedisCache)(nil)
	_ GetDeleter          = (*RedisCache)(nil)
	_ ConditionalReplacer = (*RedisCache)(nil)
	_ PrefixScanner       = (*RedisCache)(nil)
	_ Pinger              = (*RedisCache)(nil)
	_ Closer              = (*RedisCache)(nil)
	_ PrefixDeleter       = (*RedisCache)(nil)
)
