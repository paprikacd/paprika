package stream

import (
	"sync"
	"sync/atomic"
	"time"
)

// ShedReason classifies why the Adaptive Admission Governor dropped or
// coalesced a record before it consumed Horizon memory or Detector CPU.
type ShedReason string

const (
	ShedNone               ShedReason = ""
	ShedPressureInfo       ShedReason = "pressure_info"
	ShedPressureWarning    ShedReason = "pressure_warning"
	ShedNamespaceQuota     ShedReason = "namespace_quota"
	ShedDuplicateCoalesced ShedReason = "duplicate_coalesced"
)

// GovernorConfig tunes adaptive load-shedding, per-namespace fair-share
// throttling, and ingress duplicate coalescing for large multi-cluster fleets
// (e.g. 30+ clusters × 100+ namespaces).
type GovernorConfig struct {
	Disabled               bool
	NamespaceBurst         float64
	NamespaceRatePerSec    float64
	PressureInfoThreshold  float64
	PressureWarnThreshold  float64
	DuplicateBurst         uint32
	DuplicateRollupEvery   uint32
	DuplicateWindow        time.Duration
	MaxTrackedBuckets      int
	MaxTrackedFingerprints int
}

// DefaultGovernorConfig returns fleet-safe adaptive admission defaults that
// pass normal workloads at 100% fidelity while protecting against 30+ cluster
// event storms and noisy-neighbor namespaces.
func DefaultGovernorConfig() GovernorConfig {
	return GovernorConfig{
		NamespaceBurst:         96,
		NamespaceRatePerSec:    25,
		PressureInfoThreshold:  0.70,
		PressureWarnThreshold:  0.88,
		DuplicateBurst:         4,
		DuplicateRollupEvery:   16,
		DuplicateWindow:        2 * time.Second,
		MaxTrackedBuckets:      4096,
		MaxTrackedFingerprints: 8192,
	}
}

func normalizeGovernorConfig(in *GovernorConfig) GovernorConfig {
	def := DefaultGovernorConfig()
	if in == nil {
		return def
	}
	c := *in
	applyGovernorRateDefaults(&c, &def)
	applyGovernorDedupDefaults(&c, &def)
	return c
}

func applyGovernorRateDefaults(c, def *GovernorConfig) {
	if c.NamespaceBurst <= 0 {
		c.NamespaceBurst = def.NamespaceBurst
	}
	if c.NamespaceRatePerSec <= 0 {
		c.NamespaceRatePerSec = def.NamespaceRatePerSec
	}
	if c.PressureInfoThreshold <= 0 || c.PressureInfoThreshold >= 1.0 {
		c.PressureInfoThreshold = def.PressureInfoThreshold
	}
	if c.PressureWarnThreshold <= c.PressureInfoThreshold || c.PressureWarnThreshold >= 1.0 {
		c.PressureWarnThreshold = max(def.PressureWarnThreshold, c.PressureInfoThreshold+0.10)
	}
}

func applyGovernorDedupDefaults(c, def *GovernorConfig) {
	if c.DuplicateBurst == 0 {
		c.DuplicateBurst = def.DuplicateBurst
	}
	if c.DuplicateRollupEvery == 0 {
		c.DuplicateRollupEvery = def.DuplicateRollupEvery
	}
	if c.DuplicateWindow <= 0 {
		c.DuplicateWindow = def.DuplicateWindow
	}
	if c.MaxTrackedBuckets <= 0 {
		c.MaxTrackedBuckets = def.MaxTrackedBuckets
	}
	if c.MaxTrackedFingerprints <= 0 {
		c.MaxTrackedFingerprints = def.MaxTrackedFingerprints
	}
}

// GovernorStats reports live adaptive load-shedding, fair-share throttling,
// and ingress duplicate coalescing telemetry.
type GovernorStats struct {
	Admitted            uint64
	ShedTotal           uint64
	ShedPressureInfo    uint64
	ShedPressureWarning uint64
	ShedNamespaceQuota  uint64
	CoalescedDuplicates uint64
	TrackedNamespaces   int64
	TrackedFingerprints int64
}

type nsBucketKey struct {
	cluster   string
	namespace string
}

func hashNSBucketKey(k nsBucketKey) uint64 {
	return HashString(k.cluster) ^ (HashString(k.namespace) * 11400714819323198485)
}

type nsTokenBucket struct {
	mu         sync.Mutex
	tokens     float64
	lastRefill time.Time
	shedCount  atomic.Uint64
}

func (b *nsTokenBucket) allow(now time.Time, ratePerSec, burst, cost float64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lastRefill.IsZero() {
		b.tokens = burst
		b.lastRefill = now
	} else if elapsed := now.Sub(b.lastRefill).Seconds(); elapsed > 0 {
		b.tokens = min(burst, b.tokens+elapsed*ratePerSec)
		b.lastRefill = now
	}
	if b.tokens < cost {
		b.shedCount.Add(1)
		return false
	}
	b.tokens -= cost
	return true
}

func (b *nsTokenBucket) hasHeadroom(now time.Time, ratePerSec, burst, cost float64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lastRefill.IsZero() {
		return true
	}
	tokens := b.tokens
	if elapsed := now.Sub(b.lastRefill).Seconds(); elapsed > 0 {
		tokens = min(burst, tokens+elapsed*ratePerSec)
	}
	return tokens >= cost
}

type dedupKey struct {
	cluster     string
	namespace   string
	signal      SignalKind
	fingerprint string
}

func hashDedupKey(k dedupKey) uint64 {
	h := HashString(k.cluster)
	h ^= HashString(k.namespace) * 11400714819323198485
	h ^= HashString(string(k.signal)) * 14029467366897019727
	h ^= HashString(k.fingerprint) * 1609587929392839161
	return h
}

type dedupState struct {
	mu          sync.Mutex
	windowStart time.Time
	seen        uint32
	suppressed  uint32
}

// AdmissionContext carries caller-resolved priority hints into AdmissionGovernor
// without re-acquiring attention or subscription locks.
type AdmissionContext struct {
	Now          time.Time
	Pressure     float64
	IsHot        bool
	IsPinned     bool
	IsSubscribed bool
	IsCapturing  bool
}

// AdmissionGovernor enforces intelligent, pressure-aware load shedding,
// per-(cluster, namespace) fair-share token buckets, and ingress duplicate
// coalescing so a 30+ cluster, 3,000+ namespace fleet never lets noisy
// neighbors starve critical incidents or exhaust memory.
type AdmissionGovernor struct {
	cfg   GovernorConfig
	nowFn func() time.Time

	buckets *ShardedLRU[nsBucketKey, *nsTokenBucket]
	dedups  *ShardedLRU[dedupKey, *dedupState]

	admitted            atomic.Uint64
	shedPressureInfo    atomic.Uint64
	shedPressureWarning atomic.Uint64
	shedNamespaceQuota  atomic.Uint64
	coalescedDuplicates atomic.Uint64
}

// NewAdmissionGovernor builds a strictly bounded, 32-shard adaptive admission
// governor.
func NewAdmissionGovernor(cfg *GovernorConfig, nowFn func() time.Time) *AdmissionGovernor {
	c := normalizeGovernorConfig(cfg)
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &AdmissionGovernor{
		cfg:   c,
		nowFn: nowFn,
		buckets: NewShardedLRU[nsBucketKey, *nsTokenBucket](LRUOptions[nsBucketKey, *nsTokenBucket]{
			Shards:     64,
			MaxEntries: c.MaxTrackedBuckets,
			MaxBytes:   int64(c.MaxTrackedBuckets) * 256,
			TTL:        5 * time.Minute,
			HashFn:     hashNSBucketKey,
			Now:        nowFn,
		}),
		dedups: NewShardedLRU[dedupKey, *dedupState](LRUOptions[dedupKey, *dedupState]{
			Shards:     64,
			MaxEntries: c.MaxTrackedFingerprints,
			MaxBytes:   int64(c.MaxTrackedFingerprints) * 256,
			TTL:        2 * time.Minute,
			HashFn:     hashDedupKey,
			Now:        nowFn,
		}),
	}
}

func (g *AdmissionGovernor) isBypassed(signal SignalKind, actx AdmissionContext) bool {
	return g == nil || g.cfg.Disabled || signal == SignalAnomaly || actx.IsCapturing
}

func (g *AdmissionGovernor) needsQuotaCheck(sev Severity, actx AdmissionContext) bool {
	return sev < SeverityCritical && !actx.IsPinned
}

// PeekFast performs a read-only, zero-debit admission check suitable for K8s
// informer callbacks before allocating formatted strings or labels.
func (g *AdmissionGovernor) PeekFast(cluster, ns string, signal SignalKind, sev Severity, actx AdmissionContext) ShedReason {
	if g.isBypassed(signal, actx) {
		return ShedNone
	}
	if reason := g.checkPressureGate(sev, actx); reason != ShedNone {
		return reason
	}
	if !g.needsQuotaCheck(sev, actx) {
		return ShedNone
	}
	key := nsBucketKey{cluster: canonicalCluster(cluster), namespace: ns}
	if bucket, ok := g.buckets.Get(key); ok && bucket != nil {
		rate, burst, cost := g.effectiveBucketParams(sev, actx)
		if !bucket.hasHeadroom(g.resolveNow(actx.Now), rate, burst, cost) {
			return ShedNamespaceQuota
		}
	}
	return ShedNone
}

// Evaluate decides whether rec should be admitted, coalesced into an in-flight
// duplicate window, or shed under pressure/fair-share quota. When a periodic
// rollup frame is emitted after coalescing duplicates, coalescedCount reports
// the combined occurrence count to stamp onto the record.
func (g *AdmissionGovernor) Evaluate(rec *Record, actx AdmissionContext) (admit bool, reason ShedReason, coalescedCount uint32) {
	if g == nil || g.cfg.Disabled || rec == nil {
		return true, ShedNone, 1
	}
	if g.isBypassed(rec.Signal, actx) {
		g.admitted.Add(1)
		return true, ShedNone, max(rec.CoalescedCount, 1)
	}
	now := g.resolveNow(actx.Now)

	// 1. Pressure-aware severity shedding on cold, unwatched scopes.
	if pReason := g.checkPressureGate(rec.Severity, actx); pReason != ShedNone {
		g.recordShed(pReason)
		return false, pReason, 0
	}

	// 2. Ingress duplicate coalescing for noisy identical bursts (never skips
	//    numeric metrics or rollouts so Welford baselines & revisions stay intact).
	admitDup, rollup := g.checkDuplicate(rec, now, actx)
	if !admitDup {
		g.recordShed(ShedDuplicateCoalesced)
		return false, ShedDuplicateCoalesced, 0
	}

	// 3. Per-(cluster, namespace) fair-share token bucket protecting the fleet
	//    from runaway noisy-neighbor namespaces. Critical & Pinned bypass.
	if g.needsQuotaCheck(rec.Severity, actx) && !g.allowNamespaceQuota(rec.Entity.Cluster, rec.Entity.Namespace, rec.Severity, now, actx) {
		g.recordShed(ShedNamespaceQuota)
		return false, ShedNamespaceQuota, 0
	}

	g.admitted.Add(1)
	return true, ShedNone, max(rec.CoalescedCount, rollup)
}

// PurgeExpired proactively reclaims TTL-expired namespace buckets and
// duplicate coalescing fingerprints during quiet periods.
func (g *AdmissionGovernor) PurgeExpired() int {
	if g == nil {
		return 0
	}
	return g.buckets.PurgeExpired() + g.dedups.PurgeExpired()
}

// Stats returns lock-free adaptive governor telemetry.
func (g *AdmissionGovernor) Stats() GovernorStats {
	if g == nil {
		return GovernorStats{}
	}
	pInfo := g.shedPressureInfo.Load()
	pWarn := g.shedPressureWarning.Load()
	quota := g.shedNamespaceQuota.Load()
	dup := g.coalescedDuplicates.Load()
	return GovernorStats{
		Admitted:            g.admitted.Load(),
		ShedTotal:           pInfo + pWarn + quota + dup,
		ShedPressureInfo:    pInfo,
		ShedPressureWarning: pWarn,
		ShedNamespaceQuota:  quota,
		CoalescedDuplicates: dup,
		TrackedNamespaces:   g.buckets.Stats().Entries,
		TrackedFingerprints: g.dedups.Stats().Entries,
	}
}

func (g *AdmissionGovernor) checkPressureGate(sev Severity, actx AdmissionContext) ShedReason {
	if actx.IsPinned || actx.IsSubscribed || sev >= SeverityError {
		return ShedNone
	}
	if sev <= SeverityInfo && !actx.IsHot && actx.Pressure >= g.cfg.PressureInfoThreshold {
		return ShedPressureInfo
	}
	if sev == SeverityWarning && !actx.IsHot && actx.Pressure >= g.cfg.PressureWarnThreshold {
		return ShedPressureWarning
	}
	return ShedNone
}

func (g *AdmissionGovernor) effectiveBucketParams(sev Severity, actx AdmissionContext) (rate, burst, cost float64) {
	rate = g.cfg.NamespaceRatePerSec
	burst = g.cfg.NamespaceBurst
	switch {
	case actx.Pressure >= g.cfg.PressureWarnThreshold:
		rate *= 0.25
		burst *= 0.35
	case actx.Pressure >= g.cfg.PressureInfoThreshold:
		rate *= 0.50
		burst *= 0.60
	}
	if actx.IsSubscribed {
		rate *= 4.0
		burst *= 4.0
	} else if actx.IsHot {
		rate *= 2.0
		burst *= 2.0
	}
	switch sev {
	case SeverityCritical, SeverityError:
		cost = 0.25 // 4x priority headroom for Errors over Info inside a busy namespace
	case SeverityWarning:
		cost = 0.50
	case SeverityInfo:
		cost = 1.0
	default:
		cost = 1.0
	}
	return rate, max(burst, 4.0), cost
}

func (g *AdmissionGovernor) allowNamespaceQuota(cluster, ns string, sev Severity, now time.Time, actx AdmissionContext) bool {
	key := nsBucketKey{cluster: canonicalCluster(cluster), namespace: ns}
	bucket, ok := g.buckets.Get(key)
	if !ok || bucket == nil {
		bucket = &nsTokenBucket{}
		g.buckets.Put(key, bucket, 128)
	}
	rate, burst, cost := g.effectiveBucketParams(sev, actx)
	return bucket.allow(now, rate, burst, cost)
}

func (g *AdmissionGovernor) checkDuplicate(rec *Record, now time.Time, actx AdmissionContext) (admit bool, rollup uint32) {
	fp, eligible := duplicateFingerprint(rec, actx.IsPinned)
	if !eligible {
		return true, 1
	}
	window, burst := g.effectiveDedupParams(rec.Severity, actx)
	key := dedupKey{
		cluster:     canonicalCluster(rec.Entity.Cluster),
		namespace:   rec.Entity.Namespace,
		signal:      rec.Signal,
		fingerprint: fp,
	}
	st, ok := g.dedups.Get(key)
	if !ok || st == nil {
		st = &dedupState{windowStart: now, seen: 1}
		g.dedups.Put(key, st, int64(len(fp)+96))
		return true, 1
	}
	return g.advanceDedupState(st, now, window, burst)
}

func duplicateFingerprint(rec *Record, isPinned bool) (string, bool) {
	if rec.Signal == SignalMetric || rec.Signal == SignalRollout || isPinned {
		return "", false
	}
	if rec.Fingerprint != "" {
		return rec.Fingerprint, true
	}
	if rec.Summary == "" {
		return "", false
	}
	return rec.Summary, true
}

func (g *AdmissionGovernor) effectiveDedupParams(sev Severity, actx AdmissionContext) (window time.Duration, burst uint32) {
	window = g.cfg.DuplicateWindow
	if actx.Pressure >= g.cfg.PressureInfoThreshold {
		window *= 3
	}
	burst = g.cfg.DuplicateBurst
	if sev >= SeverityCritical {
		burst *= 4
	} else if actx.IsSubscribed {
		burst *= 2
	}
	return window, burst
}

func (g *AdmissionGovernor) advanceDedupState(st *dedupState, now time.Time, window time.Duration, burst uint32) (admit bool, rollup uint32) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if now.Sub(st.windowStart) >= window {
		st.windowStart = now
		st.seen = 1
		st.suppressed = 0
		return true, 1
	}
	st.seen++
	if st.seen <= burst {
		return true, 1
	}
	st.suppressed++
	if st.suppressed >= g.cfg.DuplicateRollupEvery {
		count := st.suppressed + 1
		st.suppressed = 0
		return true, count
	}
	return false, 0
}

func (g *AdmissionGovernor) recordShed(reason ShedReason) {
	switch reason {
	case ShedPressureInfo:
		g.shedPressureInfo.Add(1)
	case ShedPressureWarning:
		g.shedPressureWarning.Add(1)
	case ShedNamespaceQuota:
		g.shedNamespaceQuota.Add(1)
	case ShedDuplicateCoalesced:
		g.coalescedDuplicates.Add(1)
	case ShedNone:
	}
}

func (g *AdmissionGovernor) resolveNow(ts time.Time) time.Time {
	if !ts.IsZero() {
		return ts
	}
	return g.nowFn()
}

func canonicalCluster(c string) string {
	if c == "" {
		return "in-cluster"
	}
	return c
}
