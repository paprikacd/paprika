package stream

import (
	"iter"
	"math"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type horizonFacets struct {
	clusters   []string
	namespaces []string
	kinds      []string
}

type compactKey struct {
	cluster     string
	namespace   string
	app         string
	signal      SignalKind
	fingerprint string
}

const (
	compactedBodyLimit = 240
	hardEvictRatio     = 0.95
	rateSmoothingAlpha = 0.25
)

// Horizon manages a strictly bounded, tiered in-memory stream query horizon.
//
// Records enter the Hot tier at full fidelity. When memory pressure rises above
// HighWatermarkRatio or records age past the adaptive HotWindow, lower-severity
// records sharing (entity, signal, fingerprint) are compacted into coalesced
// rollups before any Warning/Error/Critical or Anomaly record is evicted.
// Deterministic cold eviction guarantees UsedBytes <= MaxBytes and
// len(records) <= MaxRecords while preserving exact cursor watermarks.
type Horizon struct {
	mu                 sync.RWMutex
	cfg                Config
	records            []Record
	usedBytes          int64
	latestSeq          uint64
	oldestSeq          uint64
	evictedCount       uint64
	coalescedCount     uint64
	droppedCount       uint64
	effectiveHotWindow time.Duration

	rateBucketStart  time.Time
	rateBucketCount  int
	ingestRateEWMA   float64
	lastCompactSeq   uint64
	lastWarmEvictSeq uint64
	lastWarmEvictAt  time.Time
	compactScratch   []Record
	compactSeen      map[compactKey]int

	retentionProtector atomic.Pointer[func(rec *Record, now time.Time) bool]
	facetsCache        atomic.Pointer[horizonFacets]
	facetsDirty        atomic.Bool
	facetsNeedRescan   atomic.Bool
	seenClusters       map[string]struct{}
	seenNamespaces     map[string]struct{}
	seenKinds          map[string]struct{}
	usedBytesAtomic    atomic.Int64
	pressureBits       atomic.Uint64
	revisionAtomic     atomic.Uint64
}

// NewHorizon creates a bounded Query Horizon with the given configuration.
func NewHorizon(cfg *Config) *Horizon {
	c := normalizeConfig(cfg)
	h := &Horizon{
		cfg:                c,
		records:            make([]Record, 0, min(c.MaxRecords, 256)),
		effectiveHotWindow: c.HotWindow,
		rateBucketStart:    c.Now(),
		seenClusters:       make(map[string]struct{}, 16),
		seenNamespaces:     make(map[string]struct{}, 32),
		seenKinds:          make(map[string]struct{}, 16),
	}
	h.facetsCache.Store(&horizonFacets{})
	return h
}

// SetRetentionProtector registers a predicate (typically backed by active scoped
// subscriptions) that protects matching records from premature eviction and warm
// compaction until hard limits require reclaiming them.
func (h *Horizon) SetRetentionProtector(fn func(rec *Record, now time.Time) bool) {
	if fn == nil {
		h.retentionProtector.Store(nil)
		return
	}
	h.retentionProtector.Store(&fn)
}

// Append inserts rec into the horizon, stamping a monotonic sequence number,
// estimating its byte footprint, and enforcing tiered compaction and hard
// memory/record limits.
func (h *Horizon) Append(rec *Record) Record {
	owned := cloneRecordInterned(rec)
	stored := h.appendOwned(&owned)
	if stored.Labels != nil || stored.Metric != nil {
		return stored.Clone()
	}
	return stored
}

func (h *Horizon) normalizeAppendRecord(cp *Record, now time.Time) {
	if cp.Timestamp.IsZero() {
		cp.Timestamp = now
	}
	if cp.Severity == 0 {
		cp.Severity = SeverityInfo
	}
	if cp.CoalescedCount == 0 {
		cp.CoalescedCount = 1
	}
	if cp.Fingerprint == "" {
		cp.Fingerprint = defaultRecordFingerprint(cp)
	}
	cp.EstimatedBytes = cp.EstimateBytes()
	maxSingle := max(h.cfg.MaxBytes/8, 4096)
	if int64(cp.EstimatedBytes) > maxSingle && len(cp.Body) > compactedBodyLimit {
		cp.Body = truncateUTF8Prefix(cp.Body, compactedBodyLimit) + "… [truncated by horizon budget]"
		cp.EstimatedBytes = cp.EstimateBytes()
	}
}

// appendOwned takes ownership of an already-cloned, string-interned Record and
// inserts it into the bounded horizon without redundant map cloning.
func (h *Horizon) appendOwned(cp *Record) Record {
	h.appendOwnedInPlace(cp)
	return *cp
}

// appendOwnedInPlace normalizes cp, assigns its sequence and ID in place, and
// appends a value copy into the bounded horizon without copying Record back out.
func (h *Horizon) appendOwnedInPlace(cp *Record) {
	// Perform pure record normalization & byte estimation OUTSIDE h.mu.Lock()
	// to minimize critical section time under 100-cluster concurrent informer fan-in.
	now := h.cfg.Now()
	h.normalizeAppendRecord(cp, now)

	h.mu.Lock()
	h.latestSeq++
	cp.Sequence = h.latestSeq
	if cp.ID == "" {
		cp.ID = "rec-" + strconv.FormatUint(cp.Sequence, 10)
	}

	h.records = append(h.records, *cp)
	h.usedBytes += int64(cp.EstimatedBytes)
	if h.oldestSeq == 0 {
		h.oldestSeq = cp.Sequence
	}

	facetAdded := h.trackEntityFacetsLocked(&cp.Entity)
	evictedBefore := h.evictedCount
	h.observeIngestRateLocked(now)
	h.enforceBudgetLocked(now)
	h.publishAtomicBudgetLocked()
	h.markFacetStateAfterAppend(h.evictedCount != evictedBefore, facetAdded)
	h.revisionAtomic.Add(1)
	h.mu.Unlock()
}

func (h *Horizon) markFacetStateAfterAppend(evicted, facetAdded bool) {
	if evicted {
		h.facetsNeedRescan.Store(true)
		h.facetsDirty.Store(true)
	} else if facetAdded {
		h.facetsDirty.Store(true)
	}
}

func (h *Horizon) trackEntityFacetsLocked(e *EntityKey) bool {
	changed := false
	if e.Cluster != "" {
		if _, ok := h.seenClusters[e.Cluster]; !ok {
			h.seenClusters[e.Cluster] = struct{}{}
			changed = true
		}
	}
	if e.Namespace != "" {
		if _, ok := h.seenNamespaces[e.Namespace]; !ok {
			h.seenNamespaces[e.Namespace] = struct{}{}
			changed = true
		}
	}
	if e.Kind != "" {
		if _, ok := h.seenKinds[e.Kind]; !ok {
			h.seenKinds[e.Kind] = struct{}{}
			changed = true
		}
	}
	return changed
}

// UsedBytes returns the current horizon byte footprint lock-free without
// acquiring h.mu or scanning facets.
func (h *Horizon) UsedBytes() int64 {
	return h.usedBytesAtomic.Load()
}

// Revision returns a monotonically increasing mutation counter lock-free so
// downstream caches (such as SchemaCatalog's runtime snapshot) can skip
// re-scanning the horizon when no new records have been ingested.
func (h *Horizon) Revision() uint64 {
	if h == nil {
		return 0
	}
	return h.revisionAtomic.Load()
}

// PressureRatio returns the current horizon memory/record pressure ratio in
// [0, 1] lock-free for the Adaptive Admission Governor.
func (h *Horizon) PressureRatio() float64 {
	return math.Float64frombits(h.pressureBits.Load())
}

func (h *Horizon) publishAtomicBudgetLocked() {
	h.usedBytesAtomic.Store(h.usedBytes)
	h.pressureBits.Store(math.Float64bits(min(h.pressureRatioLocked(), 1.0)))
}

// RecordDropped increments the explicit backpressure drop counter when a slow
// subscriber or overloaded collector drops frames.
func (h *Horizon) RecordDropped(n uint64) {
	if n == 0 {
		return
	}
	h.mu.Lock()
	h.droppedCount += n
	h.mu.Unlock()
}

// SetHotWindow tunes the operator-preferred hot window within [MinHotWindow, MaxHotWindow].
func (h *Horizon) SetHotWindow(d time.Duration) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	d = min(max(d, h.cfg.MinHotWindow), h.cfg.MaxHotWindow)
	h.cfg.HotWindow = d
	if h.cfg.WarmWindow < d {
		h.cfg.WarmWindow = d * 2
	}
	h.effectiveHotWindow = d
	h.enforceBudgetLocked(h.cfg.Now())
	h.publishAtomicBudgetLocked()
	return h.effectiveHotWindow
}

// Snapshot returns up to limit most recent records matching filter, ordered
// chronologically (oldest to newest), along with the current and oldest cursors.
func (h *Horizon) Snapshot(filter *Filter, limit int) (records []Record, currentSeq, oldestSeq uint64) {
	return h.Query(CompileFilter(filter), limit)
}

// Query executes a pre-compiled Query Horizon predicate against the bounded
// horizon, returning up to limit most recent matching records chronologically.
func (h *Horizon) Query(q *CompiledQuery, limit int) (records []Record, currentSeq, oldestSeq uint64) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	now := h.cfg.Now()
	if limit <= 0 || limit > h.cfg.MaxRecords {
		limit = 250
	}
	matched := make([]Record, 0, min(limit, len(h.records)))
	for i := len(h.records) - 1; i >= 0 && len(matched) < limit; i-- {
		if q == nil || q.MatchesRecord(&h.records[i], now) {
			matched = append(matched, h.records[i].Clone())
		}
	}
	for i, j := 0, len(matched)-1; i < j; i, j = i+1, j-1 {
		matched[i], matched[j] = matched[j], matched[i]
	}
	return matched, h.latestSeq, h.oldestSeq
}

// ScanRecent visits up to limit most recent records matching q zero-copy under
// a read lock (without cloning non-matching records). Callers must not retain
// the *Record pointer past fn's return; clone only records that match.
// Returns the total number of records visited.
func (h *Horizon) ScanRecent(q *CompiledQuery, limit int, fn func(*Record) bool) int {
	h.mu.RLock()
	defer h.mu.RUnlock()

	if len(h.records) == 0 || fn == nil {
		return 0
	}
	now := h.cfg.Now()
	if limit <= 0 || limit > h.cfg.MaxRecords {
		limit = h.cfg.MaxRecords
	}
	scanned := 0
	for i := len(h.records) - 1; i >= 0 && scanned < limit; i-- {
		rec := &h.records[i]
		if q != nil && !q.MatchesRecord(rec, now) {
			continue
		}
		scanned++
		if !fn(rec) {
			break
		}
	}
	return scanned
}

// ReplaySince returns records strictly after afterSeq matching filter, plus an
// explicit ResyncRequired flag when the caller's cursor fell behind the evicted
// watermark or ahead of a restarted engine.
func (h *Horizon) ReplaySince(afterSeq uint64, filter *Filter, limit int) ReplayResult {
	return h.ReplaySinceQuery(afterSeq, CompileFilter(filter), limit)
}

// ReplaySinceQuery replays records strictly after afterSeq using a compiled query.
func (h *Horizon) ReplaySinceQuery(afterSeq uint64, q *CompiledQuery, limit int) ReplayResult {
	h.mu.RLock()
	defer h.mu.RUnlock()

	res := ReplayResult{CurrentSeq: h.latestSeq, OldestSeq: h.oldestSeq}
	if afterSeq == 0 {
		return res
	}
	if h.cursorNeedsResyncLocked(afterSeq) {
		res.ResyncRequired = true
		return res
	}
	if limit <= 0 {
		limit = 500
	}
	res.Records = h.collectAfterLocked(afterSeq, q, limit)
	return res
}

func (h *Horizon) cursorNeedsResyncLocked(afterSeq uint64) bool {
	if afterSeq > h.latestSeq || (h.oldestSeq > 0 && afterSeq+1 < h.oldestSeq) {
		return true
	}
	return len(h.records) == 0 && afterSeq < h.latestSeq
}

func (h *Horizon) collectAfterLocked(afterSeq uint64, q *CompiledQuery, limit int) []Record {
	if len(h.records) == 0 {
		return nil
	}
	now := h.cfg.Now()
	idx := sort.Search(len(h.records), func(i int) bool {
		return h.records[i].Sequence > afterSeq
	})
	out := make([]Record, 0, min(limit, len(h.records)-idx))
	for i := idx; i < len(h.records) && len(out) < limit; i++ {
		if q == nil || q.MatchesRecord(&h.records[i], now) {
			out = append(out, h.records[i].Clone())
		}
	}
	return out
}

// Iter returns a Go range-over-func iterator yielding chronological copies of
// records matching q without allocating an intermediate result slice.
func (h *Horizon) Iter(q *CompiledQuery) iter.Seq[Record] {
	return func(yield func(Record) bool) {
		h.mu.RLock()
		defer h.mu.RUnlock()
		now := h.cfg.Now()
		for i := range h.records {
			if q == nil || q.MatchesRecord(&h.records[i], now) {
				if !yield(h.records[i].Clone()) {
					return
				}
			}
		}
	}
}

// CollectSince scans the bounded horizon zero-copy under a read lock and clones
// only records at or after since that satisfy match, up to limit records.
// This eliminates cloning non-matching records when Flight Recorder freezes a
// pre-trigger window from an 8,192-record horizon.
func (h *Horizon) CollectSince(since time.Time, match func(*Record) bool, limit int) []Record {
	h.mu.RLock()
	defer h.mu.RUnlock()

	if len(h.records) == 0 {
		return nil
	}
	out := make([]Record, 0, collectCapHint(limit))
	for i := range h.records {
		rec := &h.records[i]
		if !recordMatchesSince(rec, since, match) {
			continue
		}
		out = append(out, rec.Clone())
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func collectCapHint(limit int) int {
	if limit > 0 && limit < 32 {
		return limit
	}
	return 32
}

func recordMatchesSince(rec *Record, since time.Time, match func(*Record) bool) bool {
	if !since.IsZero() && !rec.Timestamp.IsZero() && rec.Timestamp.Before(since) {
		return false
	}
	return match == nil || match(rec)
}

// Facets returns the sorted distinct clusters, namespaces, and Kubernetes kinds
// currently present in the Query Horizon, using an atomic cache updated
// incrementally in O(1) on append and rescanned only after evictions.
func (h *Horizon) Facets() (clusters, namespaces, kinds []string) {
	if !h.facetsDirty.Load() {
		if f := h.facetsCache.Load(); f != nil {
			return append([]string(nil), f.clusters...), append([]string(nil), f.namespaces...), append([]string(nil), f.kinds...)
		}
	}
	if h.facetsNeedRescan.Swap(false) {
		h.mu.Lock()
		clusters, namespaces, kinds = h.rebuildFacetSetsLocked()
		h.mu.Unlock()
	} else {
		h.mu.RLock()
		clusters = sortedMapKeys(h.seenClusters)
		namespaces = sortedMapKeys(h.seenNamespaces)
		kinds = sortedMapKeys(h.seenKinds)
		h.mu.RUnlock()
	}
	h.facetsCache.Store(&horizonFacets{
		clusters:   clusters,
		namespaces: namespaces,
		kinds:      kinds,
	})
	h.facetsDirty.Store(false)
	return append([]string(nil), clusters...), append([]string(nil), namespaces...), append([]string(nil), kinds...)
}

// CachedClusters returns the last cached observed cluster list completely
// lock-free (used by contagion/wave-breaker hot paths to avoid scanning h.records).
func (h *Horizon) CachedClusters() []string {
	if f := h.facetsCache.Load(); f != nil && len(f.clusters) > 0 {
		return f.clusters
	}
	return nil
}

func (h *Horizon) rebuildFacetSetsLocked() (clusters, namespaces, kinds []string) {
	clear(h.seenClusters)
	clear(h.seenNamespaces)
	clear(h.seenKinds)
	for i := range h.records {
		h.trackEntityFacetsLocked(&h.records[i].Entity)
	}
	return sortedMapKeys(h.seenClusters), sortedMapKeys(h.seenNamespaces), sortedMapKeys(h.seenKinds)
}

func sortedMapKeys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Stats returns the current memory, watermark, compaction, and rate telemetry.
func (h *Horizon) Stats() HorizonStats {
	clusters, namespaces, kinds := h.Facets()

	h.mu.RLock()
	defer h.mu.RUnlock()

	var oldestTS time.Time
	if len(h.records) > 0 {
		oldestTS = h.records[0].Timestamp
	}
	pressure := h.pressureRatioLocked()
	return HorizonStats{
		MaxBytes:            h.cfg.MaxBytes,
		UsedBytes:           h.usedBytes,
		MaxRecords:          h.cfg.MaxRecords,
		BufferedRecords:     len(h.records),
		HotWindow:           h.effectiveHotWindow,
		WarmWindow:          h.cfg.WarmWindow,
		OldestSequence:      h.oldestSeq,
		LatestSequence:      h.latestSeq,
		OldestTimestamp:     oldestTS,
		EvictedCount:        h.evictedCount,
		CoalescedCount:      h.coalescedCount,
		DroppedCount:        h.droppedCount,
		IngestRatePerSec:    math.Round(h.currentRateLocked(h.cfg.Now())*10) / 10,
		MemoryPressureRatio: math.Min(1.0, math.Round(pressure*1000)/1000),
		ObservedClusters:    clusters,
		ObservedNamespaces:  namespaces,
		ObservedKinds:       kinds,
	}
}

func (h *Horizon) observeIngestRateLocked(now time.Time) {
	elapsed := now.Sub(h.rateBucketStart)
	if elapsed < time.Second {
		h.rateBucketCount++
		return
	}
	inst := float64(h.rateBucketCount) / elapsed.Seconds()
	if h.ingestRateEWMA == 0 {
		h.ingestRateEWMA = inst
	} else {
		h.ingestRateEWMA = rateSmoothingAlpha*inst + (1-rateSmoothingAlpha)*h.ingestRateEWMA
	}
	h.rateBucketStart = now
	h.rateBucketCount = 1
}

func (h *Horizon) currentRateLocked(now time.Time) float64 {
	elapsed := now.Sub(h.rateBucketStart)
	if elapsed <= 0 {
		return h.ingestRateEWMA
	}
	if elapsed < 2*time.Second {
		inst := float64(h.rateBucketCount) / max(elapsed.Seconds(), 1.0)
		if h.ingestRateEWMA == 0 {
			return inst
		}
		return rateSmoothingAlpha*inst + (1-rateSmoothingAlpha)*h.ingestRateEWMA
	}
	return h.ingestRateEWMA * math.Exp(-elapsed.Seconds()/10.0)
}

func (h *Horizon) enforceBudgetLocked(now time.Time) {
	warmCutoff := now.Add(-h.cfg.WarmWindow)
	if h.shouldSweepWarmLocked(now, warmCutoff) {
		h.evictBeforeLocked(warmCutoff)
		h.lastWarmEvictSeq = h.latestSeq
		h.lastWarmEvictAt = now
	}

	pressure := h.pressureRatioLocked()
	h.adaptHotWindowLocked(pressure)

	compactStride := uint64(max(h.cfg.MaxRecords/16, 32))
	if pressure >= h.cfg.HighWatermarkRatio && (h.lastCompactSeq == 0 || h.latestSeq-h.lastCompactSeq >= compactStride || pressure >= hardEvictRatio) {
		h.compactWarmInfoLocked(now)
		h.lastCompactSeq = h.latestSeq
		pressure = h.pressureRatioLocked()
	}

	if pressure >= hardEvictRatio || h.usedBytes > h.cfg.MaxBytes || len(h.records) > h.cfg.MaxRecords {
		h.evictToTargetLocked(now)
	}

	h.refreshOldestSequenceLocked()
}

func (h *Horizon) shouldSweepWarmLocked(now, warmCutoff time.Time) bool {
	if len(h.records) <= 64 || !h.records[0].Timestamp.Before(warmCutoff) {
		return false
	}
	if h.records[0].Severity < SeverityError && h.records[0].Signal != SignalAnomaly {
		return true
	}
	warmStride := uint64(max(h.cfg.MaxRecords/16, 64))
	return h.lastWarmEvictSeq == 0 || h.latestSeq-h.lastWarmEvictSeq >= warmStride || now.Sub(h.lastWarmEvictAt) >= 2*time.Second
}

func (h *Horizon) pressureRatioLocked() float64 {
	ratio := 0.0
	if h.cfg.MaxBytes > 0 {
		ratio = float64(h.usedBytes) / float64(h.cfg.MaxBytes)
	}
	if h.cfg.MaxRecords > 0 {
		recRatio := float64(len(h.records)) / float64(h.cfg.MaxRecords)
		if recRatio > ratio {
			ratio = recRatio
		}
	}
	return ratio
}

func (h *Horizon) adaptHotWindowLocked(pressure float64) {
	switch {
	case pressure >= h.cfg.HighWatermarkRatio:
		shrunk := max(time.Duration(float64(h.effectiveHotWindow)*0.75), h.cfg.MinHotWindow)
		h.effectiveHotWindow = shrunk
	case pressure < h.cfg.HighWatermarkRatio*0.5 && h.effectiveHotWindow < h.cfg.HotWindow:
		grown := min(time.Duration(float64(h.effectiveHotWindow)*1.15), h.cfg.HotWindow)
		h.effectiveHotWindow = grown
	}
}

func (h *Horizon) evictBeforeLocked(cutoff time.Time) {
	writeIdx := 0
	for i := range h.records {
		rec := &h.records[i]
		if rec.Timestamp.Before(cutoff) && rec.Severity < SeverityError && rec.Signal != SignalAnomaly {
			h.usedBytes -= int64(rec.EstimatedBytes)
			h.evictedCount++
			continue
		}
		if writeIdx != i {
			h.records[writeIdx] = *rec
		}
		writeIdx++
	}
	if writeIdx < len(h.records) {
		clear(h.records[writeIdx:])
		h.records = h.records[:writeIdx]
	}
}

func (h *Horizon) prepareCompactBuffersLocked() []Record {
	if h.compactSeen == nil {
		h.compactSeen = make(map[compactKey]int, min(len(h.records), 256))
	} else {
		clear(h.compactSeen)
	}
	compacted := h.compactScratch[:0]
	if cap(compacted) < len(h.records) {
		compacted = make([]Record, 0, len(h.records))
	}
	return compacted
}

func (h *Horizon) compactWarmInfoLocked(now time.Time) {
	hotCutoff := now.Add(-h.effectiveHotWindow)
	aggressive := h.pressureRatioLocked() >= 0.88
	compacted := h.prepareCompactBuffersLocked()
	var bytesUsed int64
	var folded uint64

	for i := range h.records {
		rec := &h.records[i]
		protected := h.isProtected(rec, now)
		eligible := !protected && rec.Severity == SeverityInfo && rec.Signal != SignalAnomaly && (aggressive || rec.Timestamp.Before(hotCutoff))
		if !eligible {
			compacted = append(compacted, *rec)
			bytesUsed += int64(rec.EstimatedBytes)
			continue
		}
		cluster, ns, app := entityScope(&rec.Entity)
		key := compactKey{cluster: cluster, namespace: ns, app: app, signal: rec.Signal, fingerprint: rec.Fingerprint}
		if idx, ok := h.compactSeen[key]; ok {
			bytesUsed += h.foldCompactedRecord(&compacted[idx], rec)
			folded++
			continue
		}
		h.compactSeen[key] = len(compacted)
		compacted = append(compacted, *rec)
		dst := &compacted[len(compacted)-1]
		trimCompactedBody(dst)
		bytesUsed += int64(dst.EstimatedBytes)
	}

	if folded > 0 {
		sort.Slice(compacted, func(i, j int) bool {
			return compacted[i].Sequence < compacted[j].Sequence
		})
	}
	if len(h.compactSeen) > max(h.cfg.MaxRecords/2, 512) {
		// Release oversized transient fingerprint map buckets back to GC.
		h.compactSeen = nil
	} else {
		clear(h.compactSeen)
	}
	clear(h.records)
	h.compactScratch = h.records[:0]
	h.records = compacted
	h.usedBytes = bytesUsed
}

func (h *Horizon) foldCompactedRecord(target, incoming *Record) int64 {
	before := int64(target.EstimatedBytes)
	target.CoalescedCount += max(incoming.CoalescedCount, 1)
	target.Timestamp = incoming.Timestamp
	target.Sequence = incoming.Sequence
	target.Summary = incoming.Summary
	trimCompactedBody(target)
	h.coalescedCount++
	return int64(target.EstimatedBytes) - before
}

func trimCompactedBody(rec *Record) {
	if len(rec.Body) > compactedBodyLimit {
		rec.Body = truncateUTF8Prefix(rec.Body, compactedBodyLimit) + "…"
		rec.EstimatedBytes = rec.EstimateBytes()
	}
}

func (h *Horizon) evictToTargetLocked(now time.Time) {
	targetBytes := int64(float64(h.cfg.MaxBytes) * 0.80)
	targetRecords := max(int(float64(h.cfg.MaxRecords)*0.80), 1)

	// Pass 1: evict cold/unwatched scopes first so actively subscribed queries
	// keep their full horizon under pressure.
	for _, maxSev := range []Severity{SeverityInfo, SeverityWarning, SeverityCritical} {
		if h.usedBytes <= targetBytes && len(h.records) <= targetRecords {
			return
		}
		h.evictPassLocked(maxSev, targetBytes, targetRecords, now, true)
	}
	// Pass 2: if still above hard budget, reclaim subscribed records cleanly.
	for _, maxSev := range []Severity{SeverityInfo, SeverityWarning, SeverityCritical} {
		if h.usedBytes <= targetBytes && len(h.records) <= targetRecords {
			return
		}
		h.evictPassLocked(maxSev, targetBytes, targetRecords, now, false)
	}
	if len(h.records) > targetRecords {
		excess := len(h.records) - targetRecords
		for i := range excess {
			h.usedBytes -= int64(h.records[i].EstimatedBytes)
			h.evictedCount++
		}
		remaining := copy(h.records, h.records[excess:])
		clear(h.records[remaining:])
		h.records = h.records[:remaining]
	}
	if h.usedBytes < 0 {
		h.usedBytes = 0
	}
}

func (h *Horizon) evictPassLocked(maxSev Severity, targetBytes int64, targetRecords int, now time.Time, protectSubscribed bool) {
	kept := h.records[:0]
	total := len(h.records)
	for i := range h.records {
		rec := &h.records[i]
		remaining := total - i + len(kept)
		overBudget := h.usedBytes > targetBytes || remaining > targetRecords
		if overBudget && h.canEvictRecordLocked(rec, maxSev, now, protectSubscribed) {
			h.usedBytes -= int64(rec.EstimatedBytes)
			h.evictedCount++
			continue
		}
		kept = append(kept, *rec)
	}
	clear(h.records[len(kept):])
	h.records = kept
}

func (h *Horizon) canEvictRecordLocked(rec *Record, maxSev Severity, now time.Time, protectSubscribed bool) bool {
	if maxSev < SeverityCritical && rec.Signal == SignalAnomaly {
		return false
	}
	if protectSubscribed && h.isProtected(rec, now) {
		return false
	}
	return rec.Severity <= maxSev || maxSev == SeverityCritical
}

func (h *Horizon) isProtected(rec *Record, now time.Time) bool {
	if fn := h.retentionProtector.Load(); fn != nil && *fn != nil {
		return (*fn)(rec, now)
	}
	return false
}

func (h *Horizon) refreshOldestSequenceLocked() {
	if len(h.records) == 0 {
		if h.latestSeq > 0 {
			h.oldestSeq = h.latestSeq + 1
		}
		return
	}
	if h.records[0].Sequence > h.oldestSeq {
		h.oldestSeq = h.records[0].Sequence
	}
}

func defaultRecordFingerprint(rec *Record) string {
	return string(rec.Signal) + ":" + rec.Entity.Kind + ":" + rec.Entity.Name + ":" + rec.Source
}
