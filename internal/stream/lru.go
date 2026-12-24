package stream

import (
	"hash/fnv"
	"sync"
	"sync/atomic"
	"time"
	"unique"
)

const (
	defaultLRUShards = 32
	lruNodeOverhead  = 96
)

// CacheStats reports lock-free hit/miss, eviction, expiration, and memory
// accounting telemetry for a ShardedLRU instance.
type CacheStats struct {
	Entries     int64
	Bytes       int64
	MaxEntries  int
	MaxBytes    int64
	Hits        uint64
	Misses      uint64
	Evictions   uint64
	Expirations uint64
	HitRatio    float64
}

// LRUOptions configures a bounded ShardedLRU cache.
type LRUOptions[K comparable, V any] struct {
	Shards     int
	MaxEntries int
	MaxBytes   int64
	TTL        time.Duration
	HashFn     func(K) uint64
	Now        func() time.Time
	OnEvict    func(K, V)
}

type lruNode[K comparable, V any] struct {
	key       K
	val       V
	bytes     int64
	expiresAt int64 // unix nanos, 0 means no expiration
	prev      *lruNode[K, V]
	next      *lruNode[K, V]
}

type lruShard[K comparable, V any] struct {
	mu          sync.Mutex
	maxEntries  int
	maxBytes    int64
	usedBytes   int64
	items       map[K]*lruNode[K, V]
	head        *lruNode[K, V] // most recently used
	tail        *lruNode[K, V] // least recently used
	entries     atomic.Int64
	bytes       atomic.Int64
	hits        atomic.Uint64
	misses      atomic.Uint64
	evictions   atomic.Uint64
	expirations atomic.Uint64
	_           [24]byte // pad to 128-byte Apple Silicon / 2x64-byte x86 cache line to eliminate false sharing
}

// ShardedLRU is a high-throughput, concurrency-sharded, dual-bounded (entry
// count + byte budget) and optional-TTL generic LRU cache using intrusive
// doubly-linked nodes and cache-line padded per-shard telemetry counters to
// eliminate both container/list boxing and cross-core atomic contention.
type ShardedLRU[K comparable, V any] struct {
	shards     []lruShard[K, V]
	mask       uint64
	maxEntries int
	maxBytes   int64
	ttl        time.Duration
	hashFn     func(K) uint64
	nowFn      func() time.Time
	onEvict    func(K, V)
}

// NewShardedLRU creates a ShardedLRU bounded by entries, bytes, and optional TTL.
func NewShardedLRU[K comparable, V any](opts LRUOptions[K, V]) *ShardedLRU[K, V] {
	nShards := nextPow2(opts.Shards)
	if nShards <= 0 {
		nShards = defaultLRUShards
	}
	maxEntries := opts.MaxEntries
	if maxEntries <= 0 {
		maxEntries = 1024
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 4 << 20 // 4 MiB default
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	hashFn := opts.HashFn
	if hashFn == nil {
		hashFn = defaultHash[K]
	}

	perShardEntries := max((maxEntries+nShards-1)/nShards, 1)
	perShardBytes := max((maxBytes+int64(nShards)-1)/int64(nShards), 1024)

	shards := make([]lruShard[K, V], nShards)
	for i := range shards {
		shards[i] = lruShard[K, V]{
			maxEntries: perShardEntries,
			maxBytes:   perShardBytes,
			items:      make(map[K]*lruNode[K, V], min(perShardEntries, 64)),
		}
	}

	return &ShardedLRU[K, V]{
		shards:     shards,
		mask:       uint64(nShards - 1),
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ttl:        opts.TTL,
		hashFn:     hashFn,
		nowFn:      nowFn,
		onEvict:    opts.OnEvict,
	}
}

// Get fetches key from its shard, promoting it to MRU on hit and lazily
// expiring TTL-lapsed entries.
func (c *ShardedLRU[K, V]) Get(key K) (val V, ok bool) {
	sh := &c.shards[c.hashFn(key)&c.mask]
	var evictedKey K
	var evictedVal V
	var expired bool

	sh.mu.Lock()
	node, exists := sh.items[key]
	if !exists {
		sh.misses.Store(sh.misses.Load() + 1)
		sh.mu.Unlock()
		return val, false
	}
	if node.expiresAt > 0 && c.nowFn().UnixNano() > node.expiresAt {
		evictedKey, evictedVal = node.key, node.val
		c.removeNodeLocked(sh, node)
		sh.expirations.Store(sh.expirations.Load() + 1)
		sh.misses.Store(sh.misses.Load() + 1)
		expired = true
		sh.mu.Unlock()
		if c.onEvict != nil && expired {
			c.onEvict(evictedKey, evictedVal)
		}
		return val, false
	}
	sh.moveToFrontLocked(node)
	val = node.val
	sh.hits.Store(sh.hits.Load() + 1)
	sh.mu.Unlock()
	return val, true
}

// Put inserts or updates key with an estimated byte weight, enforcing per-shard
// entry and byte budgets with LRU eviction.
func (c *ShardedLRU[K, V]) Put(key K, val V, sizeBytes int64) {
	weight := max(sizeBytes, 0) + lruNodeOverhead
	var exp int64
	if c.ttl > 0 {
		exp = c.nowFn().Add(c.ttl).UnixNano()
	}

	sh := &c.shards[c.hashFn(key)&c.mask]
	sh.mu.Lock()
	c.upsertNodeLocked(sh, key, val, weight, exp)
	evicted := c.evictShardLocked(sh)
	sh.mu.Unlock()

	if c.onEvict != nil {
		for i := range evicted {
			c.onEvict(evicted[i].k, evicted[i].v)
		}
	}
}

type evictedKV[K comparable, V any] struct {
	k K
	v V
}

func (c *ShardedLRU[K, V]) upsertNodeLocked(sh *lruShard[K, V], key K, val V, weight, exp int64) {
	if node, exists := sh.items[key]; exists {
		delta := weight - node.bytes
		node.val = val
		node.bytes = weight
		node.expiresAt = exp
		sh.usedBytes += delta
		sh.bytes.Store(sh.usedBytes)
		sh.moveToFrontLocked(node)
		return
	}
	node := &lruNode[K, V]{
		key:       key,
		val:       val,
		bytes:     weight,
		expiresAt: exp,
	}
	sh.items[key] = node
	sh.pushFrontLocked(node)
	sh.usedBytes += weight
	sh.entries.Store(int64(len(sh.items)))
	sh.bytes.Store(sh.usedBytes)
}

func (c *ShardedLRU[K, V]) evictShardLocked(sh *lruShard[K, V]) []evictedKV[K, V] {
	var evicted []evictedKV[K, V]
	for (len(sh.items) > sh.maxEntries || sh.usedBytes > sh.maxBytes) && len(sh.items) > 1 {
		victim := sh.tail
		if victim == nil {
			break
		}
		if c.onEvict != nil {
			evicted = append(evicted, evictedKV[K, V]{k: victim.key, v: victim.val})
		}
		c.removeNodeLocked(sh, victim)
		sh.evictions.Store(sh.evictions.Load() + 1)
	}
	return evicted
}

// Delete removes key if present.
func (c *ShardedLRU[K, V]) Delete(key K) bool {
	sh := &c.shards[c.hashFn(key)&c.mask]
	sh.mu.Lock()
	node, exists := sh.items[key]
	if !exists {
		sh.mu.Unlock()
		return false
	}
	c.removeNodeLocked(sh, node)
	sh.mu.Unlock()
	return true
}

// Purge empties all shards and resets live entry and byte counters.
func (c *ShardedLRU[K, V]) Purge() {
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.Lock()
		sh.items = make(map[K]*lruNode[K, V], min(sh.maxEntries, 64))
		sh.head = nil
		sh.tail = nil
		sh.usedBytes = 0
		sh.entries.Store(0)
		sh.bytes.Store(0)
		sh.mu.Unlock()
	}
}

// PurgeExpired proactively removes TTL-expired entries across all shards,
// reclaiming heap values and shrinking emptied shard maps even when a cache
// sits idle without new reads or writes.
func (c *ShardedLRU[K, V]) PurgeExpired() int {
	if c == nil || c.ttl <= 0 {
		return 0
	}
	nowNano := c.nowFn().UnixNano()
	total := 0
	var evicted []evictedKV[K, V]
	for i := range c.shards {
		n, shEvicted := c.purgeShardExpired(&c.shards[i], nowNano)
		total += n
		evicted = append(evicted, shEvicted...)
	}
	if c.onEvict != nil {
		for i := range evicted {
			c.onEvict(evicted[i].k, evicted[i].v)
		}
	}
	return total
}

func (c *ShardedLRU[K, V]) purgeShardExpired(sh *lruShard[K, V], nowNano int64) (purged int, evicted []evictedKV[K, V]) {
	if sh.entries.Load() == 0 {
		return 0, nil
	}
	sh.mu.Lock()
	defer sh.mu.Unlock()
	for node := sh.tail; node != nil; {
		prev := node.prev
		if node.expiresAt > 0 && nowNano > node.expiresAt {
			if c.onEvict != nil {
				evicted = append(evicted, evictedKV[K, V]{k: node.key, v: node.val})
			}
			c.removeNodeLocked(sh, node)
			sh.expirations.Store(sh.expirations.Load() + 1)
			purged++
		}
		node = prev
	}
	if purged > 0 && len(sh.items) == 0 && sh.usedBytes == 0 {
		sh.items = make(map[K]*lruNode[K, V], min(sh.maxEntries, 16))
	}
	return purged, evicted
}

// Stats returns lock-free cache metrics aggregated across all shards.
func (c *ShardedLRU[K, V]) Stats() CacheStats {
	var entries, bytes int64
	var hits, misses, evictions, expirations uint64
	for i := range c.shards {
		sh := &c.shards[i]
		entries += sh.entries.Load()
		bytes += sh.bytes.Load()
		hits += sh.hits.Load()
		misses += sh.misses.Load()
		evictions += sh.evictions.Load()
		expirations += sh.expirations.Load()
	}
	var ratio float64
	if total := hits + misses; total > 0 {
		ratio = float64(hits) / float64(total)
	}
	return CacheStats{
		Entries:     max(entries, 0),
		Bytes:       max(bytes, 0),
		MaxEntries:  c.maxEntries,
		MaxBytes:    c.maxBytes,
		Hits:        hits,
		Misses:      misses,
		Evictions:   evictions,
		Expirations: expirations,
		HitRatio:    ratio,
	}
}

func (c *ShardedLRU[K, V]) removeNodeLocked(sh *lruShard[K, V], node *lruNode[K, V]) {
	delete(sh.items, node.key)
	if node.prev != nil {
		node.prev.next = node.next
	} else {
		sh.head = node.next
	}
	if node.next != nil {
		node.next.prev = node.prev
	} else {
		sh.tail = node.prev
	}
	var zeroK K
	var zeroV V
	node.key = zeroK
	node.val = zeroV
	node.prev = nil
	node.next = nil
	sh.usedBytes = max(sh.usedBytes-node.bytes, 0)
	sh.entries.Store(int64(len(sh.items)))
	sh.bytes.Store(sh.usedBytes)
}

func (sh *lruShard[K, V]) pushFrontLocked(node *lruNode[K, V]) {
	node.prev = nil
	node.next = sh.head
	if sh.head != nil {
		sh.head.prev = node
	} else {
		sh.tail = node
	}
	sh.head = node
}

func (sh *lruShard[K, V]) moveToFrontLocked(node *lruNode[K, V]) {
	if sh.head == node {
		return
	}
	if node.prev != nil {
		node.prev.next = node.next
	}
	if node.next != nil {
		node.next.prev = node.prev
	} else {
		sh.tail = node.prev
	}
	sh.pushFrontLocked(node)
}

func nextPow2(n int) int {
	if n <= 0 {
		return 0
	}
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

// HashString computes a fast non-cryptographic FNV-1a 64-bit shard hash without
// heap allocations.
func HashString(s string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	for i := range len(s) {
		h ^= uint64(s[i])
		h *= prime64
	}
	return h
}

func defaultHash[K comparable](key K) uint64 {
	if s, ok := any(key).(string); ok {
		return HashString(s)
	}
	h := fnv.New64a()
	// Fallback for non-string keys via compact canonical switch.
	switch v := any(key).(type) {
	case uint64:
		return v * 11400714819323198485
	case int64:
		return uint64(v) * 11400714819323198485 //nolint:gosec // bit-mixing hash only
	case int:
		return uint64(v) * 11400714819323198485 //nolint:gosec // bit-mixing hash only
	default:
		_, _ = h.Write([]byte("k"))
		return h.Sum64()
	}
}

// internString canonicalizes repeated high-cardinality metadata strings
// (cluster, namespace, application, kind, source, label keys) using Go's
// standard library `unique` package so thousands of buffered records share one
// backing string allocation.
func internString(s string) string {
	if s == "" || len(s) > 128 {
		return s
	}
	return unique.Make(s).Value()
}

// internEntity canonicalizes repeated string fields on an EntityKey in place.
func internEntity(e *EntityKey) {
	if e == nil {
		return
	}
	e.Cluster = internString(e.Cluster)
	e.Namespace = internString(e.Namespace)
	e.Application = internString(e.Application)
	e.Kind = internString(e.Kind)
	e.Container = internString(e.Container)
	e.APIVersion = internString(e.APIVersion)
}

// cloneRecordInterned returns a deep copy of rec with repeated metadata strings
// canonicalized via `unique.Make` in a single pass (one Labels map allocation
// instead of separate Clone + internRecord passes).
func cloneRecordInterned(rec *Record) Record {
	out := *rec
	internEntity(&out.Entity)
	out.Source = internString(out.Source)
	if len(rec.Labels) > 0 {
		labels := make(map[string]string, len(rec.Labels))
		for k, v := range rec.Labels {
			labels[internString(k)] = internString(v)
		}
		out.Labels = labels
	} else {
		out.Labels = nil
	}
	if rec.Metric != nil {
		m := *rec.Metric
		m.MetricName = internString(m.MetricName)
		m.Unit = internString(m.Unit)
		out.Metric = &m
	}
	if len(rec.Object) > 0 {
		out.Object = sanitizeRecordObject(rec.Object)
		out.objectSanitized = true
	} else {
		out.Object = nil
	}
	return out
}

// internRecordInPlace canonicalizes strings and ensures Object sanitization
// directly on a freshly constructed, caller-owned Record without allocating a
// second Labels map or re-walking an already-sanitized Object tree.
func internRecordInPlace(rec *Record) Record {
	out := *rec
	internEntity(&out.Entity)
	out.Source = internString(out.Source)
	if len(out.Labels) == 0 {
		out.Labels = nil
	} else {
		for k, v := range out.Labels {
			ik := internString(k)
			iv := internString(v)
			if ik != k {
				delete(out.Labels, k)
				out.Labels[ik] = iv
			} else if iv != v {
				out.Labels[k] = iv
			}
		}
	}
	if out.Metric != nil {
		out.Metric.MetricName = internString(out.Metric.MetricName)
		out.Metric.Unit = internString(out.Metric.Unit)
	}
	if len(out.Object) == 0 {
		out.Object = nil
	} else if !out.objectSanitized {
		out.Object = sanitizeRecordObject(out.Object)
		out.objectSanitized = true
	}
	return out
}
