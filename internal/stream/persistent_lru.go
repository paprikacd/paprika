package stream

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	capsuleFileSuffix     = ".cap.gz"
	capsuleIndexFileName  = "index.json"
	capsulesSubdirName    = "capsules"
	defaultMaxDiskBytes   = int64(128 << 20) // 128 MiB persistent disk cap
	defaultMaxCapsules    = 256
	defaultMaxCapsuleAge  = 24 * time.Hour
	defaultHotRAMBytes    = int64(8 << 20) // 8 MiB decoded in-memory hot LRU
	defaultHotRAMCapsules = 16
	maxCapsuleReadBytes   = int64(32 << 20) // guard against decompression bombs
	maxPooledCapBufBytes  = 256 << 10       // cap pooled buffer size so giant capsules never bloat sync.Pool
)

var (
	capsuleGzipWriterPool = sync.Pool{
		New: func() any {
			gw, err := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
			if err != nil {
				return gzip.NewWriter(io.Discard)
			}
			return gw
		},
	}
	capsuleBufPool = sync.Pool{
		New: func() any {
			return bytes.NewBuffer(make([]byte, 0, 16<<10))
		},
	}
	capsuleGzipReaderPool sync.Pool
)

// CapsuleStatus describes the lifecycle state of a Flight Recorder capsule.
type CapsuleStatus string

const (
	CapsuleCapturing CapsuleStatus = "capturing"
	CapsuleSealed    CapsuleStatus = "sealed"
)

// CaptureTriggerKind explains why a Flight Recorder capture was opened.
type CaptureTriggerKind string

const (
	TriggerAnomaly    CaptureTriggerKind = "anomaly"
	TriggerAppFailure CaptureTriggerKind = "app_failure"
	TriggerManual     CaptureTriggerKind = "manual"
	TriggerContagion  CaptureTriggerKind = "contagion"
	TriggerCEL        CaptureTriggerKind = "cel_rule"
)

// SuspectChange is a ranked fleet change from the Change Ledger correlated with
// a captured incident.
type SuspectChange struct {
	Timestamp   time.Time         `json:"timestamp"`
	Kind        string            `json:"kind"` // Rollout, Release, Deployment, CRD, Node, Application
	Summary     string            `json:"summary"`
	Entity      EntityKey         `json:"entity"`
	Revision    string            `json:"revision,omitempty"`
	Confidence  float64           `json:"confidence"`
	LeadSeconds float64           `json:"leadSeconds"`
	Labels      map[string]string `json:"labels,omitempty"`
}

// CausalEdge connects two observed stages in an incident's causal chain.
type CausalEdge struct {
	FromStage   string    `json:"fromStage"` // change, symptom, propagation, failure, alert
	ToStage     string    `json:"toStage"`
	Timestamp   time.Time `json:"timestamp"`
	Relation    string    `json:"relation"` // preceded_by, shared_trace, escalated_to, same_entity, cross_cluster
	Description string    `json:"description"`
	Confidence  float64   `json:"confidence"`
}

// NovelLogSignature summarizes a normalized error log template observed inside
// a captured capsule.
type NovelLogSignature struct {
	Hash      string    `json:"hash"`
	Template  string    `json:"template"`
	Sample    string    `json:"sample"`
	Count     uint32    `json:"count"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`
}

// ResourceSnapshot preserves live Kubernetes / Paprika object state pulled at
// trigger time (e.g. Pod container exit codes, Application/Rollout status) so
// ephemeral crash state remains inspectable after pod eviction or restart.
type ResourceSnapshot struct {
	CapturedAt time.Time         `json:"capturedAt"`
	Cluster    string            `json:"cluster"`
	Namespace  string            `json:"namespace,omitempty"`
	Kind       string            `json:"kind"`
	Name       string            `json:"name"`
	Phase      string            `json:"phase,omitempty"`
	Health     string            `json:"health,omitempty"`
	Summary    string            `json:"summary"`
	Details    map[string]string `json:"details,omitempty"`
}

// IncidentCapsuleSummary holds lightweight index metadata kept in RAM and in
// `index.json` so listing capsules never decompresses payloads from disk.
type IncidentCapsuleSummary struct {
	ID                string             `json:"id"`
	Status            CapsuleStatus      `json:"status"`
	TriggerKind       CaptureTriggerKind `json:"triggerKind"`
	TriggerReason     string             `json:"triggerReason"`
	TriggerRuleID     string             `json:"triggerRuleId,omitempty"`
	AnomalyID         string             `json:"anomalyId,omitempty"`
	ContagionID       string             `json:"contagionId,omitempty"`
	Title             string             `json:"title"`
	Severity          Severity           `json:"severity"`
	Entity            EntityKey          `json:"entity"`
	TriggeredAt       time.Time          `json:"triggeredAt"`
	WindowStart       time.Time          `json:"windowStart"`
	WindowEnd         time.Time          `json:"windowEnd"`
	SealedAt          time.Time          `json:"sealedAt,omitempty"`
	LastAccessedAt    time.Time          `json:"lastAccessedAt"`
	Pinned            bool               `json:"pinned"`
	RecordCount       int                `json:"recordCount"`
	PreTriggerCount   int                `json:"preTriggerCount"`
	PostTriggerCount  int                `json:"postTriggerCount"`
	AffectedSignals   []SignalKind       `json:"affectedSignals,omitempty"`
	TraceIDs          []string           `json:"traceIds,omitempty"`
	SuspectChanges    []SuspectChange    `json:"suspectChanges,omitempty"`
	CompressedBytes   int64              `json:"compressedBytes"`
	UncompressedBytes int64              `json:"uncompressedBytes"`
	Brief             string             `json:"brief"`
}

// IncidentCapsule is a complete, immutable-once-sealed black-box recording of
// pre-trigger and post-trigger multi-signal telemetry, causal edges, suspect
// changes, novel log templates, and resource snapshots.
type IncidentCapsule struct {
	Summary           IncidentCapsuleSummary `json:"summary"`
	Anomaly           *AnomalyEvent          `json:"anomaly,omitempty"`
	Records           []Record               `json:"records"`
	CausalEdges       []CausalEdge           `json:"causalEdges,omitempty"`
	NovelLogTemplates []NovelLogSignature    `json:"novelLogTemplates,omitempty"`
	ResourceSnapshots []ResourceSnapshot     `json:"resourceSnapshots,omitempty"`
	Drilldowns        []DrilldownLink        `json:"drilldowns,omitempty"`
}

// Clone returns a deep copy of IncidentCapsule safe for concurrent callers.
func (c *IncidentCapsule) Clone() *IncidentCapsule {
	if c == nil {
		return nil
	}
	out := *c
	out.Summary = c.Summary.Clone()
	if c.Anomaly != nil {
		cp := c.Anomaly.Clone()
		out.Anomaly = &cp
	}
	out.Records = cloneCapsuleRecords(c.Records)
	out.CausalEdges = append([]CausalEdge(nil), c.CausalEdges...)
	out.NovelLogTemplates = append([]NovelLogSignature(nil), c.NovelLogTemplates...)
	out.ResourceSnapshots = cloneResourceSnapshots(c.ResourceSnapshots)
	out.Drilldowns = append([]DrilldownLink(nil), c.Drilldowns...)
	return &out
}

func cloneCapsuleRecords(in []Record) []Record {
	if len(in) == 0 {
		return nil
	}
	out := make([]Record, len(in))
	for i := range in {
		out[i] = in[i].cloneSharedObject()
	}
	return out
}

func cloneResourceSnapshots(in []ResourceSnapshot) []ResourceSnapshot {
	if len(in) == 0 {
		return nil
	}
	out := make([]ResourceSnapshot, len(in))
	for i := range in {
		rs := in[i]
		rs.Details = cloneSmallMap(rs.Details)
		out[i] = rs
	}
	return out
}

// Clone returns a deep copy of IncidentCapsuleSummary.
func (s *IncidentCapsuleSummary) Clone() IncidentCapsuleSummary {
	out := *s
	if len(s.AffectedSignals) > 0 {
		out.AffectedSignals = append([]SignalKind(nil), s.AffectedSignals...)
	}
	if len(s.TraceIDs) > 0 {
		out.TraceIDs = append([]string(nil), s.TraceIDs...)
	}
	if len(s.SuspectChanges) > 0 {
		out.SuspectChanges = make([]SuspectChange, len(s.SuspectChanges))
		copy(out.SuspectChanges, s.SuspectChanges)
	}
	return out
}

// PersistentStoreConfig configures the disk-backed (or in-memory) LRU store
// for Flight Recorder IncidentCapsules.
type PersistentStoreConfig struct {
	Dir            string        // empty = pure in-memory dual-bounded LRU
	MaxDiskBytes   int64         // hard compressed byte cap on disk (or in-memory payload bytes when Dir == "")
	MaxCapsules    int           // hard entry count cap
	MaxAge         time.Duration // optional TTL for expired capsule eviction
	HotRAMBytes    int64         // decoded in-memory hot read cache cap
	HotRAMCapsules int           // decoded in-memory hot read cache count cap
	SyncWrites     bool          // when true, fsync every capsule and index write (default: atomic temp+rename without per-write fsync stall)
	Now            func() time.Time
	OnEvict        func(summary IncidentCapsuleSummary, reason string)
}

// PersistentStoreStats reports real-time storage utilization and LRU eviction
// telemetry.
type PersistentStoreStats struct {
	Dir               string
	Persistent        bool
	StoredCapsules    int
	PinnedCapsules    int
	MaxCapsules       int
	UsedDiskBytes     int64
	MaxDiskBytes      int64
	UncompressedBytes int64
	CompressionRatio  float64
	EvictedCount      uint64
	EvictedBytes      uint64
	ExpiredCount      uint64
	HotCacheHits      uint64
	HotCacheMisses    uint64
	DiskReads         uint64
	DiskWrites        uint64
}

type storeEntry struct {
	summary IncidentCapsuleSummary
	memBlob []byte // used only when Dir == "" (still gzip-compressed so RAM footprint stays tiny!)
	prev    *storeEntry
	next    *storeEntry
}

type diskIndexDocument struct {
	Version int                      `json:"version"`
	Updated time.Time                `json:"updated"`
	Order   []string                 `json:"order"` // MRU -> LRU capsule IDs
	Entries []IncidentCapsuleSummary `json:"entries"`
}

// PersistentCapsuleStore is a crash-safe, gzip-compressed, persistent
// disk-backed LRU store with a hot decoded RAM ShardedLRU read-through cache.
//
// Every write enforces MaxDiskBytes, MaxCapsules, and MaxAge deterministically,
// evicting the least-recently-used unpinned capsules from both disk and memory
// while maintaining an atomic index.json manifest for instant restart reload.
type PersistentCapsuleStore struct {
	writeMu     sync.Mutex // serializes disk write + index commit so concurrent Put/Seal/Delete never regress status or leave orphans
	mu          sync.RWMutex
	cfg         PersistentStoreConfig
	capsulesDir string
	indexPath   string

	entries   map[string]*storeEntry
	head      *storeEntry // MRU
	tail      *storeEntry // LRU
	usedBytes int64
	rawBytes  int64

	hotCache *ShardedLRU[string, *IncidentCapsule]

	usedDiskAtomic atomic.Int64
	storedAtomic   atomic.Int64
	evictedCount   atomic.Uint64
	evictedBytes   atomic.Uint64
	expiredCount   atomic.Uint64
	diskReads      atomic.Uint64
	diskWrites     atomic.Uint64
	ioErrors       atomic.Uint64
}

// NewPersistentCapsuleStore initializes a disk-backed (or compressed in-memory)
// LRU capsule store and reloads any persisted capsules from cfg.Dir.
func NewPersistentCapsuleStore(cfg *PersistentStoreConfig) (*PersistentCapsuleStore, error) {
	c := normalizePersistentStoreConfig(cfg)
	s := &PersistentCapsuleStore{
		cfg:     c,
		entries: make(map[string]*storeEntry, min(c.MaxCapsules, 64)),
		hotCache: NewShardedLRU[string, *IncidentCapsule](LRUOptions[string, *IncidentCapsule]{
			Shards:     8,
			MaxEntries: c.HotRAMCapsules,
			MaxBytes:   c.HotRAMBytes,
			TTL:        10 * time.Minute,
			Now:        c.Now,
		}),
	}
	if c.Dir != "" {
		s.capsulesDir = filepath.Join(c.Dir, capsulesSubdirName)
		s.indexPath = filepath.Join(c.Dir, capsuleIndexFileName)
		if err := os.MkdirAll(s.capsulesDir, 0o750); err != nil {
			return nil, fmt.Errorf("create capsule store directory %q: %w", s.capsulesDir, err)
		}
		if err := s.loadFromDiskLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func normalizePersistentStoreConfig(in *PersistentStoreConfig) PersistentStoreConfig {
	c := PersistentStoreConfig{
		MaxDiskBytes:   defaultMaxDiskBytes,
		MaxCapsules:    defaultMaxCapsules,
		MaxAge:         defaultMaxCapsuleAge,
		HotRAMBytes:    defaultHotRAMBytes,
		HotRAMCapsules: defaultHotRAMCapsules,
		Now:            func() time.Time { return time.Now().UTC() },
	}
	if in == nil {
		return c
	}
	if in.Dir != "" {
		c.Dir = filepath.Clean(in.Dir)
	}
	if in.MaxDiskBytes > 0 {
		c.MaxDiskBytes = in.MaxDiskBytes
	}
	if in.MaxCapsules > 0 {
		c.MaxCapsules = in.MaxCapsules
	}
	if in.MaxAge > 0 {
		c.MaxAge = in.MaxAge
	}
	if in.HotRAMBytes > 0 {
		c.HotRAMBytes = in.HotRAMBytes
	}
	if in.HotRAMCapsules > 0 {
		c.HotRAMCapsules = in.HotRAMCapsules
	}
	if in.Now != nil {
		c.Now = in.Now
	}
	c.SyncWrites = in.SyncWrites
	c.OnEvict = in.OnEvict
	return c
}

// Put compresses and stores capsule atomically, promotes it to MRU, and
// continuously evicts expired or LRU entries to stay strictly within
// MaxDiskBytes and MaxCapsules.
func (s *PersistentCapsuleStore) Put(capsule *IncidentCapsule) (IncidentCapsuleSummary, error) {
	if capsule == nil || strings.TrimSpace(capsule.Summary.ID) == "" {
		return IncidentCapsuleSummary{}, errors.New("capsule id is required")
	}
	id := sanitizeCapsuleID(capsule.Summary.ID)
	now := s.cfg.Now()

	cp := capsule.Clone()
	cp.Summary.ID = id
	if cp.Summary.LastAccessedAt.IsZero() {
		cp.Summary.LastAccessedAt = now
	}

	compressed, rawSize, err := encodeCapsuleGzip(cp)
	if err != nil {
		return IncidentCapsuleSummary{}, fmt.Errorf("encode capsule %q: %w", id, err)
	}
	cp.Summary.CompressedBytes = int64(len(compressed))
	cp.Summary.UncompressedBytes = rawSize

	// Serialize write+commit across concurrent Put/Seal/Delete operations on the
	// store while keeping read-only Get/List/Stats unblocked during disk I/O.
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	if existing, blocked := s.sealedStatusGuard(id, cp.Summary.Status); blocked {
		return existing, nil
	}

	// Write atomic gzip file before acquiring s.mu so readers never block on I/O.
	// POSIX temp+rename guarantees process-crash atomicity without fsync stalls;
	// strict hardware-power-loss fsync is opt-in via SyncWrites.
	if s.capsulesDir != "" {
		syncDisk := s.cfg.SyncWrites && cp.Summary.Status == CapsuleSealed
		if err := atomicWriteFile(s.capsuleFilePath(id), compressed, syncDisk); err != nil {
			return IncidentCapsuleSummary{}, fmt.Errorf("write capsule %q: %w", id, err)
		}
		s.diskWrites.Add(1)
	}

	var evicted []evictedCapsule
	s.mu.Lock()
	s.upsertEntryLocked(&cp.Summary, compressed)
	evicted = s.enforceThresholdsLocked(now, id)
	s.publishCountersLocked()
	indexErr := s.persistIndexLocked(s.cfg.SyncWrites && cp.Summary.Status == CapsuleSealed)
	s.mu.Unlock()

	s.hotCache.Put(id, cp, max(rawSize, 1024))
	s.notifyEvictions(evicted)
	return cp.Summary.Clone(), indexErr
}

func (s *PersistentCapsuleStore) sealedStatusGuard(id string, incoming CapsuleStatus) (IncidentCapsuleSummary, bool) {
	if incoming != CapsuleCapturing {
		return IncidentCapsuleSummary{}, false
	}
	s.mu.RLock()
	ent, ok := s.entries[id]
	var existing IncidentCapsuleSummary
	isSealed := ok && ent.summary.Status == CapsuleSealed
	if isSealed {
		existing = ent.summary.Clone()
	}
	s.mu.RUnlock()
	return existing, isSealed
}

type evictedCapsule struct {
	summary IncidentCapsuleSummary
	reason  string
}

// Get fetches a full capsule by ID (hot RAM cache first, then gzip disk read),
// promoting the capsule to MRU in the persistent LRU order.
func (s *PersistentCapsuleStore) Get(id string) (*IncidentCapsule, bool, error) {
	id = sanitizeCapsuleID(id)
	now := s.cfg.Now()

	s.mu.Lock()
	ent, ok := s.entries[id]
	if !ok {
		s.mu.Unlock()
		return nil, false, nil
	}
	if s.isExpired(ent, now) {
		ev := s.removeEntryLocked(ent, "expired")
		s.publishCountersLocked()
		s.persistIndexBestEffortLocked()
		s.mu.Unlock()
		s.hotCache.Delete(id)
		s.notifyEvictions([]evictedCapsule{ev})
		return nil, false, nil
	}
	ent.summary.LastAccessedAt = now
	s.moveToFrontLocked(ent)
	pinned := ent.summary.Pinned
	status := ent.summary.Status
	blob := ent.memBlob
	s.mu.Unlock()

	if cached, hit := s.hotCache.Get(id); hit && cached != nil {
		out := cached.Clone()
		out.Summary.LastAccessedAt = now
		out.Summary.Pinned = pinned
		out.Summary.Status = status
		return out, true, nil
	}

	var err error
	if s.capsulesDir != "" {
		blob, err = os.ReadFile(s.capsuleFilePath(id))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, false, nil
			}
			return nil, false, fmt.Errorf("read capsule %q: %w", id, err)
		}
		s.diskReads.Add(1)
	}

	capObj, err := decodeCapsuleGzip(blob)
	if err != nil {
		return nil, false, fmt.Errorf("decode capsule %q: %w", id, err)
	}
	sanitizeCapsuleUTF8(capObj)
	capObj.Summary.LastAccessedAt = now
	capObj.Summary.Pinned = pinned
	capObj.Summary.Status = status
	s.hotCache.Put(id, capObj.Clone(), max(capObj.Summary.UncompressedBytes, 1024))
	return capObj, true, nil
}

// SetPinned marks or unmarks a capsule as protected from LRU eviction.
func (s *PersistentCapsuleStore) SetPinned(id string, pinned bool) (IncidentCapsuleSummary, bool, error) {
	id = sanitizeCapsuleID(id)
	s.mu.Lock()
	ent, ok := s.entries[id]
	if !ok {
		s.mu.Unlock()
		return IncidentCapsuleSummary{}, false, nil
	}
	ent.summary.Pinned = pinned
	ent.summary.LastAccessedAt = s.cfg.Now()
	s.moveToFrontLocked(ent)
	summary := ent.summary.Clone()
	err := s.persistIndexLocked(s.cfg.SyncWrites)
	s.mu.Unlock()

	if cached, hit := s.hotCache.Get(id); hit && cached != nil {
		updated := cached.Clone()
		updated.Summary.Pinned = pinned
		s.hotCache.Put(id, updated, max(updated.Summary.UncompressedBytes, 1024))
	}
	return summary, true, err
}

// Delete removes a capsule from both memory and disk immediately.
func (s *PersistentCapsuleStore) Delete(id string) bool {
	id = sanitizeCapsuleID(id)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.Lock()
	ent, ok := s.entries[id]
	if !ok {
		s.mu.Unlock()
		return false
	}
	s.unlinkAndDeleteLocked(ent)
	s.publishCountersLocked()
	s.persistIndexBestEffortLocked()
	s.mu.Unlock()
	s.hotCache.Delete(id)
	return true
}

// List returns capsule summaries ordered newest-triggered first (with pinned or
// capturing capsules highlighted) without touching disk payload files.
func (s *PersistentCapsuleStore) List(filter *Filter, limit int) []IncidentCapsuleSummary {
	if limit <= 0 {
		limit = 50
	}
	q := CompileFilter(filter)
	now := s.cfg.Now()

	s.mu.RLock()
	out := make([]IncidentCapsuleSummary, 0, min(limit, len(s.entries)))
	for _, ent := range s.entries {
		if s.isExpired(ent, now) {
			continue
		}
		if q != nil && !matchesCapsuleSummary(q, &ent.summary) {
			continue
		}
		out = append(out, ent.summary.Clone())
	}
	s.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].Status != out[j].Status {
			return out[i].Status == CapsuleCapturing
		}
		if !out[i].TriggeredAt.Equal(out[j].TriggeredAt) {
			return out[i].TriggeredAt.After(out[j].TriggeredAt)
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// SweepExpired proactively evicts any TTL-expired capsules from disk, index,
// and the hot decoded RAM cache.
func (s *PersistentCapsuleStore) SweepExpired() int {
	s.hotCache.PurgeExpired()
	now := s.cfg.Now()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.Lock()
	var evicted []evictedCapsule
	for cur := s.tail; cur != nil; {
		prev := cur.prev
		if s.isExpired(cur, now) {
			evicted = append(evicted, s.removeEntryLocked(cur, "expired"))
		}
		cur = prev
	}
	if len(evicted) > 0 {
		s.publishCountersLocked()
		s.persistIndexBestEffortLocked()
	}
	s.mu.Unlock()

	for i := range evicted {
		s.hotCache.Delete(evicted[i].summary.ID)
	}
	s.notifyEvictions(evicted)
	return len(evicted)
}

// UsedDiskBytes returns the exact compressed bytes stored lock-free.
func (s *PersistentCapsuleStore) UsedDiskBytes() int64 {
	if s == nil {
		return 0
	}
	return s.usedDiskAtomic.Load()
}

// Stats returns live storage capacity, compression ratio, and LRU eviction stats.
func (s *PersistentCapsuleStore) Stats() PersistentStoreStats {
	s.mu.RLock()
	stored := len(s.entries)
	used := s.usedBytes
	raw := s.rawBytes
	pinned := 0
	for _, ent := range s.entries {
		if ent.summary.Pinned {
			pinned++
		}
	}
	s.mu.RUnlock()

	hot := s.hotCache.Stats()
	var ratio float64
	if used > 0 && raw > 0 {
		ratio = float64(raw) / float64(used)
	}
	return PersistentStoreStats{
		Dir:               s.cfg.Dir,
		Persistent:        s.capsulesDir != "",
		StoredCapsules:    stored,
		PinnedCapsules:    pinned,
		MaxCapsules:       s.cfg.MaxCapsules,
		UsedDiskBytes:     used,
		MaxDiskBytes:      s.cfg.MaxDiskBytes,
		UncompressedBytes: raw,
		CompressionRatio:  ratio,
		EvictedCount:      s.evictedCount.Load(),
		EvictedBytes:      s.evictedBytes.Load(),
		ExpiredCount:      s.expiredCount.Load(),
		HotCacheHits:      hot.Hits,
		HotCacheMisses:    hot.Misses,
		DiskReads:         s.diskReads.Load(),
		DiskWrites:        s.diskWrites.Load(),
	}
}

func (s *PersistentCapsuleStore) upsertEntryLocked(summary *IncidentCapsuleSummary, compressed []byte) {
	if existing, ok := s.entries[summary.ID]; ok {
		s.usedBytes -= existing.summary.CompressedBytes
		s.rawBytes -= existing.summary.UncompressedBytes
		existing.summary = *summary
		if s.capsulesDir == "" {
			existing.memBlob = compressed
		}
		s.usedBytes += summary.CompressedBytes
		s.rawBytes += summary.UncompressedBytes
		s.moveToFrontLocked(existing)
		return
	}
	ent := &storeEntry{summary: *summary}
	if s.capsulesDir == "" {
		ent.memBlob = compressed
	}
	s.entries[summary.ID] = ent
	s.pushFrontLocked(ent)
	s.usedBytes += summary.CompressedBytes
	s.rawBytes += summary.UncompressedBytes
}

func (s *PersistentCapsuleStore) enforceThresholdsLocked(now time.Time, protectID string) []evictedCapsule {
	var evicted []evictedCapsule
	// Pass 1: Evict TTL-expired entries first (never deleting the just-written capsule).
	for cur := s.tail; cur != nil; {
		prev := cur.prev
		if cur.summary.ID != protectID && s.isExpired(cur, now) {
			evicted = append(evicted, s.removeEntryLocked(cur, "expired"))
		}
		cur = prev
	}
	// Pass 2: Evict LRU unpinned entries while over MaxCapsules or MaxDiskBytes.
	evicted = append(evicted, s.evictTailLocked(protectID, false)...)
	// Pass 3: If hard thresholds are still exceeded (only pinned capsules left),
	// reclaim oldest pinned entries rather than breaching configured disk cap.
	evicted = append(evicted, s.evictTailLocked(protectID, true)...)
	return evicted
}

func (s *PersistentCapsuleStore) evictTailLocked(protectID string, allowPinned bool) []evictedCapsule {
	var evicted []evictedCapsule
	for s.overThresholdLocked() && len(s.entries) > 1 {
		victim := s.findLRUVictimLocked(protectID, allowPinned)
		if victim == nil {
			break
		}
		reason := "lru_count"
		if s.usedBytes > s.cfg.MaxDiskBytes {
			reason = "lru_disk_bytes"
		}
		evicted = append(evicted, s.removeEntryLocked(victim, reason))
	}
	return evicted
}

func (s *PersistentCapsuleStore) findLRUVictimLocked(protectID string, allowPinned bool) *storeEntry {
	for cur := s.tail; cur != nil; cur = cur.prev {
		if cur.summary.ID == protectID {
			continue
		}
		if cur.summary.Pinned && !allowPinned {
			continue
		}
		return cur
	}
	return nil
}

func (s *PersistentCapsuleStore) overThresholdLocked() bool {
	return len(s.entries) > s.cfg.MaxCapsules || s.usedBytes > s.cfg.MaxDiskBytes
}

func (s *PersistentCapsuleStore) isExpired(ent *storeEntry, now time.Time) bool {
	if s.cfg.MaxAge <= 0 || ent.summary.Pinned || ent.summary.Status == CapsuleCapturing {
		return false
	}
	ref := ent.summary.SealedAt
	if ref.IsZero() {
		ref = ent.summary.TriggeredAt
	}
	return !ref.IsZero() && now.Sub(ref) > s.cfg.MaxAge
}

func (s *PersistentCapsuleStore) removeEntryLocked(ent *storeEntry, reason string) evictedCapsule {
	summary := ent.summary.Clone()
	bytesFreed := max(summary.CompressedBytes, 0)
	s.unlinkAndDeleteLocked(ent)
	s.evictedCount.Add(1)
	s.evictedBytes.Add(uint64(bytesFreed))
	if reason == "expired" {
		s.expiredCount.Add(1)
	}
	return evictedCapsule{summary: summary, reason: reason}
}

func (s *PersistentCapsuleStore) unlinkAndDeleteLocked(ent *storeEntry) {
	id := ent.summary.ID
	delete(s.entries, id)
	if ent.prev != nil {
		ent.prev.next = ent.next
	} else {
		s.head = ent.next
	}
	if ent.next != nil {
		ent.next.prev = ent.prev
	} else {
		s.tail = ent.prev
	}
	s.usedBytes = max(s.usedBytes-ent.summary.CompressedBytes, 0)
	s.rawBytes = max(s.rawBytes-ent.summary.UncompressedBytes, 0)
	ent.prev = nil
	ent.next = nil
	ent.memBlob = nil
	ent.summary = IncidentCapsuleSummary{}
	if len(s.entries) == 0 {
		s.entries = make(map[string]*storeEntry, min(s.cfg.MaxCapsules, 16))
	}
	if s.capsulesDir != "" {
		s.removeFileBestEffort(s.capsuleFilePath(id))
	}
}

func (s *PersistentCapsuleStore) persistIndexBestEffortLocked() {
	if err := s.persistIndexLocked(false); err != nil {
		s.ioErrors.Add(1)
	}
}

func (s *PersistentCapsuleStore) removeFileBestEffort(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.ioErrors.Add(1)
	}
}

func (s *PersistentCapsuleStore) pushFrontLocked(ent *storeEntry) {
	ent.prev = nil
	ent.next = s.head
	if s.head != nil {
		s.head.prev = ent
	} else {
		s.tail = ent
	}
	s.head = ent
}

func (s *PersistentCapsuleStore) moveToFrontLocked(ent *storeEntry) {
	if s.head == ent {
		return
	}
	if ent.prev != nil {
		ent.prev.next = ent.next
	}
	if ent.next != nil {
		ent.next.prev = ent.prev
	} else {
		s.tail = ent.prev
	}
	s.pushFrontLocked(ent)
}

func (s *PersistentCapsuleStore) publishCountersLocked() {
	s.usedDiskAtomic.Store(s.usedBytes)
	s.storedAtomic.Store(int64(len(s.entries)))
}

func (s *PersistentCapsuleStore) notifyEvictions(evicted []evictedCapsule) {
	for i := range evicted {
		s.hotCache.Delete(evicted[i].summary.ID)
		if s.cfg.OnEvict != nil {
			s.cfg.OnEvict(evicted[i].summary, evicted[i].reason)
		}
	}
}

func (s *PersistentCapsuleStore) capsuleFilePath(id string) string {
	return filepath.Join(s.capsulesDir, sanitizeCapsuleID(id)+capsuleFileSuffix)
}

func (s *PersistentCapsuleStore) persistIndexLocked(syncDisk bool) error {
	if s.indexPath == "" {
		return nil
	}
	doc := diskIndexDocument{
		Version: 1,
		Updated: s.cfg.Now(),
		Order:   make([]string, 0, len(s.entries)),
		Entries: make([]IncidentCapsuleSummary, 0, len(s.entries)),
	}
	for cur := s.head; cur != nil; cur = cur.next {
		doc.Order = append(doc.Order, cur.summary.ID)
		doc.Entries = append(doc.Entries, cur.summary)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("marshal capsule index: %w", err)
	}
	return atomicWriteFile(s.indexPath, data, syncDisk)
}

func (s *PersistentCapsuleStore) loadFromDiskLocked() error {
	raw, err := os.ReadFile(s.indexPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.pruneOrphanFilesLocked()
			return nil
		}
		return fmt.Errorf("read capsule index %q: %w", s.indexPath, err)
	}
	var doc diskIndexDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		// Corrupted manifest: fail open cleanly by removing orphan files.
		s.pruneOrphanFilesLocked()
		return nil
	}
	byID := make(map[string]IncidentCapsuleSummary, len(doc.Entries))
	for i := range doc.Entries {
		byID[doc.Entries[i].ID] = doc.Entries[i]
	}
	// Rebuild MRU -> LRU order by inserting from LRU back to MRU.
	for i := len(doc.Order) - 1; i >= 0; i-- {
		id := sanitizeCapsuleID(doc.Order[i])
		sum, ok := byID[id]
		if !ok {
			continue
		}
		info, statErr := os.Stat(s.capsuleFilePath(id))
		if statErr != nil || info.IsDir() {
			continue
		}
		sum.CompressedBytes = info.Size()
		sanitizeCapsuleSummaryUTF8(&sum)
		s.upsertEntryLocked(&sum, nil)
	}
	s.pruneOrphanFilesLocked()
	_ = s.enforceThresholdsLocked(s.cfg.Now(), "")
	s.publishCountersLocked()
	return s.persistIndexLocked(s.cfg.SyncWrites)
}

func (s *PersistentCapsuleStore) pruneOrphanFilesLocked() {
	if s.capsulesDir == "" {
		return
	}
	dirEntries, err := os.ReadDir(s.capsulesDir)
	if err != nil {
		return
	}
	for _, de := range dirEntries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if !strings.HasSuffix(name, capsuleFileSuffix) {
			s.removeFileBestEffort(filepath.Join(s.capsulesDir, name))
			continue
		}
		id := strings.TrimSuffix(name, capsuleFileSuffix)
		if _, exists := s.entries[id]; !exists {
			s.removeFileBestEffort(filepath.Join(s.capsulesDir, name))
		}
	}
}

func matchesCapsuleSummary(q *CompiledQuery, sum *IncidentCapsuleSummary) bool {
	if !q.matchesSeverity(sum.Severity) || !q.matchesEntity(&sum.Entity) {
		return false
	}
	return q.matchesTerms(&sum.Entity, nil, sum.Title, sum.TriggerReason, sum.Brief, sum.ID)
}

func isSafeCapsuleChar(c byte) bool {
	if c >= 'a' && c <= 'z' {
		return true
	}
	if c >= 'A' && c <= 'Z' {
		return true
	}
	if c >= '0' && c <= '9' {
		return true
	}
	return c == '-' || c == '_'
}

func sanitizeCapsuleID(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := range len(raw) {
		if isSafeCapsuleChar(raw[i]) {
			b.WriteByte(raw[i])
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "cap-unknown"
	}
	return b.String()
}

func encodeCapsuleGzip(c *IncidentCapsule) (compressed []byte, rawSize int64, err error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, 0, fmt.Errorf("marshal capsule json: %w", err)
	}
	buf, ok := capsuleBufPool.Get().(*bytes.Buffer)
	if !ok || buf == nil {
		buf = bytes.NewBuffer(make([]byte, 0, 16<<10))
	}
	buf.Reset()
	defer func() {
		if buf.Cap() <= maxPooledCapBufBytes {
			buf.Reset()
			capsuleBufPool.Put(buf)
		}
	}()

	gw, ok := capsuleGzipWriterPool.Get().(*gzip.Writer)
	if !ok || gw == nil {
		gw = gzip.NewWriter(buf)
	} else {
		gw.Reset(buf)
	}
	defer func() {
		gw.Reset(io.Discard)
		capsuleGzipWriterPool.Put(gw)
	}()

	if _, err := gw.Write(raw); err != nil {
		return nil, 0, errors.Join(fmt.Errorf("compress capsule: %w", err), gw.Close())
	}
	if err := gw.Close(); err != nil {
		return nil, 0, fmt.Errorf("finalize gzip capsule: %w", err)
	}
	out := make([]byte, buf.Len())
	copy(out, buf.Bytes())
	return out, int64(len(raw)), nil
}

func acquireGzipReader(data []byte) (*gzip.Reader, error) {
	if raw := capsuleGzipReaderPool.Get(); raw != nil {
		if gr, ok := raw.(*gzip.Reader); ok && gr != nil {
			if err := gr.Reset(bytes.NewReader(data)); err != nil {
				return nil, fmt.Errorf("reset gzip reader: %w", err)
			}
			return gr, nil
		}
	}
	gr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("open gzip reader: %w", err)
	}
	return gr, nil
}

func decodeCapsuleGzip(data []byte) (*IncidentCapsule, error) {
	gr, err := acquireGzipReader(data)
	if err != nil {
		return nil, err
	}

	limited := io.LimitReader(gr, maxCapsuleReadBytes+1)
	raw, readErr := io.ReadAll(limited)
	closeErr := gr.Close()
	if closeErr == nil {
		capsuleGzipReaderPool.Put(gr)
	}
	if readErr != nil {
		return nil, errors.Join(fmt.Errorf("decompress capsule: %w", readErr), closeErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close gzip reader: %w", closeErr)
	}
	if int64(len(raw)) > maxCapsuleReadBytes {
		return nil, fmt.Errorf("capsule exceeds maximum decoded size (%d bytes)", maxCapsuleReadBytes)
	}
	var out IncidentCapsule
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("unmarshal capsule json: %w", err)
	}
	return &out, nil
}

func atomicWriteFile(path string, data []byte, syncDisk bool) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".paprika-cap-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %q: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			if rmErr := os.Remove(tmpName); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				_ = rmErr
			}
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return errors.Join(fmt.Errorf("write temp file: %w", err), tmp.Close())
	}
	if syncDisk {
		if err := tmp.Sync(); err != nil {
			return errors.Join(fmt.Errorf("sync temp file: %w", err), tmp.Close())
		}
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp file to %q: %w", path, err)
	}
	cleanup = false
	return nil
}

func sanitizeCapsuleSummaryUTF8(sum *IncidentCapsuleSummary) {
	if sum == nil {
		return
	}
	sum.Title = sanitizeUTF8(sum.Title)
	sum.TriggerReason = sanitizeUTF8(sum.TriggerReason)
	sum.Brief = sanitizeUTF8(sum.Brief)
	for i := range sum.SuspectChanges {
		sum.SuspectChanges[i].Summary = sanitizeUTF8(sum.SuspectChanges[i].Summary)
	}
}

func sanitizeCapsuleUTF8(c *IncidentCapsule) {
	if c == nil {
		return
	}
	sanitizeCapsuleSummaryUTF8(&c.Summary)
	for i := range c.Records {
		c.Records[i].Summary = sanitizeUTF8(c.Records[i].Summary)
		c.Records[i].Body = sanitizeUTF8(c.Records[i].Body)
	}
	for i := range c.NovelLogTemplates {
		c.NovelLogTemplates[i].Template = sanitizeUTF8(c.NovelLogTemplates[i].Template)
		c.NovelLogTemplates[i].Sample = sanitizeUTF8(c.NovelLogTemplates[i].Sample)
	}
	for i := range c.CausalEdges {
		c.CausalEdges[i].Description = sanitizeUTF8(c.CausalEdges[i].Description)
	}
}
