package stream

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultPreTriggerWindow     = 90 * time.Second
	defaultPostTriggerWindow    = 120 * time.Second
	defaultMaxCaptureDuration   = 5 * time.Minute
	defaultMaxRecordsPerCapsule = 2000
	defaultMaxBytesPerCapsule   = int64(4 << 20) // 4 MiB uncompressed per capsule
	defaultMaxActiveCaptures    = 16
	defaultTriggerCooldown      = 60 * time.Second
	defaultExtendMinInterval    = 2 * time.Second
	defaultChangeLedgerSize     = 512
	defaultChangeLookback       = 15 * time.Minute
	defaultSweepInterval        = 5 * time.Second
)

// FlightRecorderConfig configures automatic and manual Black-Box Incident
// Capsule capture and persistent disk-backed LRU retention.
type FlightRecorderConfig struct {
	Disabled             bool
	Dir                  string        // persistent directory (empty = compressed in-memory LRU)
	MaxDiskBytes         int64         // hard compressed byte threshold for continuous LRU eviction
	MaxCapsules          int           // hard stored capsule count threshold
	MaxAge               time.Duration // TTL expiration for unpinned capsules
	PreTriggerWindow     time.Duration // pre-incident lookback frozen from Horizon
	PostTriggerWindow    time.Duration // post-incident lossless recording window
	MaxCaptureDuration   time.Duration // cap on capture extension during sustained incidents
	MaxRecordsPerCapsule int           // per-capsule record cap
	MaxBytesPerCapsule   int64         // per-capsule uncompressed byte cap
	MaxActiveCaptures    int           // concurrent active capture cap across fleet
	TriggerCooldown      time.Duration // per-entity automatic trigger cooldown (manual bypasses)
	MinTriggerSeverity   Severity      // minimum anomaly severity for automatic capture (default Error)
}

// DefaultFlightRecorderConfig returns production-safe black-box capture and
// persistent LRU retention budgets.
func DefaultFlightRecorderConfig() FlightRecorderConfig {
	return FlightRecorderConfig{
		MaxDiskBytes:         defaultMaxDiskBytes,
		MaxCapsules:          defaultMaxCapsules,
		MaxAge:               defaultMaxCapsuleAge,
		PreTriggerWindow:     defaultPreTriggerWindow,
		PostTriggerWindow:    defaultPostTriggerWindow,
		MaxCaptureDuration:   defaultMaxCaptureDuration,
		MaxRecordsPerCapsule: defaultMaxRecordsPerCapsule,
		MaxBytesPerCapsule:   defaultMaxBytesPerCapsule,
		MaxActiveCaptures:    defaultMaxActiveCaptures,
		TriggerCooldown:      defaultTriggerCooldown,
		MinTriggerSeverity:   SeverityError,
	}
}

func normalizeFlightRecorderConfig(in *FlightRecorderConfig, fallbackSpillDir string) FlightRecorderConfig {
	def := DefaultFlightRecorderConfig()
	if in == nil {
		if fallbackSpillDir != "" {
			def.Dir = fallbackSpillDir
		}
		return def
	}
	c := *in
	if c.Dir == "" && fallbackSpillDir != "" {
		c.Dir = fallbackSpillDir
	}
	applyFlightRecorderBudgetDefaults(&c, &def)
	applyFlightRecorderWindowDefaults(&c, &def)
	return c
}

func applyFlightRecorderBudgetDefaults(c, def *FlightRecorderConfig) {
	if c.MaxDiskBytes <= 0 {
		c.MaxDiskBytes = def.MaxDiskBytes
	}
	if c.MaxCapsules <= 0 {
		c.MaxCapsules = def.MaxCapsules
	}
	if c.MaxAge <= 0 {
		c.MaxAge = def.MaxAge
	}
	if c.MaxRecordsPerCapsule <= 0 {
		c.MaxRecordsPerCapsule = def.MaxRecordsPerCapsule
	}
	if c.MaxBytesPerCapsule <= 0 {
		c.MaxBytesPerCapsule = def.MaxBytesPerCapsule
	}
	if c.MaxActiveCaptures <= 0 {
		c.MaxActiveCaptures = def.MaxActiveCaptures
	}
	if c.MinTriggerSeverity == 0 {
		c.MinTriggerSeverity = def.MinTriggerSeverity
	}
}

func applyFlightRecorderWindowDefaults(c, def *FlightRecorderConfig) {
	if c.PreTriggerWindow <= 0 {
		c.PreTriggerWindow = def.PreTriggerWindow
	}
	if c.PostTriggerWindow <= 0 {
		c.PostTriggerWindow = def.PostTriggerWindow
	}
	if c.MaxCaptureDuration < c.PostTriggerWindow {
		c.MaxCaptureDuration = max(def.MaxCaptureDuration, c.PostTriggerWindow*2)
	}
	if c.TriggerCooldown <= 0 {
		c.TriggerCooldown = def.TriggerCooldown
	}
}

// CaptureTriggerRequest starts an on-demand or controller-triggered capture.
type CaptureTriggerRequest struct {
	TriggerKind   CaptureTriggerKind
	TriggerReason string
	TriggerRuleID string
	Entity        EntityKey
	Severity      Severity
	Title         string
	Anomaly       *AnomalyEvent
	ContagionID   string
	PreWindow     time.Duration
	PostWindow    time.Duration
	SealImmediate bool // when true, freezes pre-trigger + enrichment and seals immediately
}

// CaptureEnricher is an optional hook (wired by K8sStreamer) invoked when a
// capsule triggers so live Pod/Node/CRD states are snapshotted into the capsule.
type CaptureEnricher func(entity *EntityKey) []ResourceSnapshot

// FlightRecorderStats summarizes active captures, persistent LRU capacity, and
// eviction/contagion telemetry.
type FlightRecorderStats struct {
	Enabled             bool
	ActiveCaptures      int
	TotalTriggered      uint64
	TotalSealed         uint64
	ActiveContagion     int
	TrippedWaveBreakers int
	Store               PersistentStoreStats
}

type activeCapture struct {
	mu           sync.Mutex
	scope        entityScopeKey
	focusKey     string
	capsule      *IncidentCapsule
	deadline     time.Time
	maxDeadline  time.Time
	lastExtended time.Time
	recordBytes  int64
	traceIDSet   map[string]struct{}
	novelSigs    map[string]*NovelLogSignature
	seenSeqs     map[uint64]struct{}
	sealed       bool
	pinCluster   string
	pinNamespace string
	pinApp       string
}

type captureCooldownEntry struct {
	severity Severity
	summary  IncidentCapsuleSummary
}

const changeLedgerShardCount = 16

type changeLedgerShard struct {
	mu      sync.RWMutex
	maxSize int
	changes []SuspectChange
	next    int
	full    bool
}

type changeLedger struct {
	shards [changeLedgerShardCount]changeLedgerShard
}

func newChangeLedger(maxSize int) *changeLedger {
	if maxSize <= 0 {
		maxSize = defaultChangeLedgerSize
	}
	perShard := max((maxSize+changeLedgerShardCount-1)/changeLedgerShardCount, 32)
	l := &changeLedger{}
	for i := range l.shards {
		l.shards[i] = changeLedgerShard{
			maxSize: perShard,
			changes: make([]SuspectChange, 0, min(perShard, 64)),
		}
	}
	return l
}

func (l *changeLedger) shardForCluster(cluster string) *changeLedgerShard {
	h := HashString(strings.ToLower(canonicalCluster(cluster)))
	return &l.shards[h&(changeLedgerShardCount-1)]
}

func (l *changeLedger) Observe(rec *Record) {
	if l == nil || rec == nil || !isChangeRecord(rec) {
		return
	}
	ch := SuspectChange{
		Timestamp: rec.Timestamp,
		Kind:      changeKindForRecord(rec),
		Summary:   rec.Summary,
		Entity:    rec.Entity,
		Revision:  firstNonEmpty(rec.Labels["revision"], rec.Labels["generation"]),
		Labels:    cloneSmallMap(rec.Labels),
	}
	s := l.shardForCluster(rec.Entity.Cluster)
	s.mu.Lock()
	if len(s.changes) < s.maxSize {
		s.changes = append(s.changes, ch)
	} else {
		s.changes[s.next] = ch
		s.next = (s.next + 1) % s.maxSize
		s.full = true
	}
	s.mu.Unlock()
}

func (l *changeLedger) RankSuspects(entity *EntityKey, at time.Time, limit int) []SuspectChange {
	if l == nil || entity == nil || limit <= 0 {
		return nil
	}
	cutoff := at.Add(-defaultChangeLookback)
	futureSlack := at.Add(5 * time.Second)
	targetCluster, targetNS, targetApp := entityScope(entity)

	s := l.shardForCluster(targetCluster)
	s.mu.RLock()
	scored := make([]SuspectChange, 0, 8)
	for i := range s.changes {
		ch := s.changes[i]
		if ch.Timestamp.Before(cutoff) || ch.Timestamp.After(futureSlack) {
			continue
		}
		conf := scoreChangeRelevance(&ch, targetCluster, targetNS, targetApp, at)
		if conf <= 0 {
			continue
		}
		ch.Confidence = math.Round(conf*100) / 100
		ch.LeadSeconds = math.Round(max(at.Sub(ch.Timestamp).Seconds(), 0)*10) / 10
		scored = append(scored, ch)
	}
	s.mu.RUnlock()

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].Confidence != scored[j].Confidence {
			return scored[i].Confidence > scored[j].Confidence
		}
		return scored[i].Timestamp.After(scored[j].Timestamp)
	})
	if len(scored) > limit {
		scored = scored[:limit]
	}
	return scored
}

func isChangeRecord(rec *Record) bool {
	if rec.Signal == SignalRollout {
		return true
	}
	if rec.Signal == SignalK8sResource {
		switch {
		case strings.EqualFold(rec.Entity.Kind, "Deployment"),
			strings.EqualFold(rec.Entity.Kind, "Application"),
			strings.EqualFold(rec.Entity.Kind, "Release"),
			strings.EqualFold(rec.Entity.Kind, "Rollout"),
			strings.EqualFold(rec.Entity.Kind, "Node"):
			return true
		case rec.WireEncoding == WireCRDFullJSON || rec.WireEncoding == WireCRDMetadataProto:
			return true
		}
	}
	return false
}

func changeKindForRecord(rec *Record) string {
	if rec.Entity.Kind != "" {
		return rec.Entity.Kind
	}
	if rec.Signal == SignalRollout {
		return "Rollout"
	}
	return "Resource"
}

func isWorkloadChangeKind(kind string) bool {
	return strings.EqualFold(kind, "Rollout") ||
		strings.EqualFold(kind, "Release") ||
		strings.EqualFold(kind, "Application")
}

func baseChangeScopeScore(ch *SuspectChange, ns, app, cNS, cApp string) float64 {
	if ns != "" && app != "" && strings.EqualFold(cNS, ns) && strings.EqualFold(cApp, app) {
		if isWorkloadChangeKind(ch.Kind) {
			return 0.79
		}
		return 0.65
	}
	if strings.EqualFold(ch.Kind, "Node") {
		return 0.52
	}
	if ns != "" && strings.EqualFold(cNS, ns) {
		return 0.38
	}
	return 0
}

func scoreChangeRelevance(ch *SuspectChange, cluster, ns, app string, at time.Time) float64 {
	cCluster, cNS, cApp := entityScope(&ch.Entity)
	if !strings.EqualFold(cCluster, cluster) {
		return 0
	}
	base := baseChangeScopeScore(ch, ns, app, cNS, cApp)
	if base == 0 {
		return 0
	}
	leadSec := max(at.Sub(ch.Timestamp).Seconds(), 0)
	temporalBonus := 0.20 * math.Exp(-leadSec/240.0)
	return min(0.99, base+temporalBonus)
}

func cloneSmallMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	limit := min(len(in), 12)
	out := make(map[string]string, limit)
	for k, v := range in {
		if len(out) >= limit {
			break
		}
		out[truncateText(k, 64)] = truncateText(v, 128)
	}
	return out
}

type traceCaptureSet struct {
	mu       sync.RWMutex
	captures map[*activeCapture]struct{}
}

// FlightRecorder coordinates automatic and on-demand Black-Box Incident Capsule
// capture, auto-pinning in AttentionController, lossless post-trigger recording,
// causal attribution, and persistent disk-backed LRU retention.
type FlightRecorder struct {
	cfg       FlightRecorderConfig
	nowFn     func() time.Time
	horizon   *Horizon
	attention *AttentionController
	contagion *ContagionTracker
	store     *PersistentCapsuleStore
	ledger    *changeLedger
	cooldown  *ShardedLRU[string, captureCooldownEntry]

	activeMu          sync.Mutex // serializes copy-on-write updates to activeSnap (<= 16 active captures)
	activeSnap        atomic.Pointer[map[entityScopeKey]*activeCapture]
	activeByID        sync.Map // capsuleID -> *activeCapture
	activeTrace       sync.Map // traceID -> *traceCaptureSet
	activeCount       atomic.Int64
	activeTraceCount  atomic.Int64
	nextSeq           atomic.Uint64
	triggered         atomic.Uint64
	sealed            atomic.Uint64
	enricher          atomic.Pointer[CaptureEnricher]
	onSweep           atomic.Pointer[func()]
	dashboardResolver atomic.Pointer[func(string) string]

	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// NewFlightRecorder constructs a FlightRecorder backed by a persistent (or
// compressed in-memory) dual-bounded LRU store.
func NewFlightRecorder(
	cfg *FlightRecorderConfig,
	horizon *Horizon,
	attention *AttentionController,
	contagion *ContagionTracker,
	nowFn func() time.Time,
	onEvict func(summary IncidentCapsuleSummary, reason string),
) (*FlightRecorder, error) {
	c := normalizeFlightRecorderConfig(cfg, "")
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	store, err := NewPersistentCapsuleStore(&PersistentStoreConfig{
		Dir:          c.Dir,
		MaxDiskBytes: c.MaxDiskBytes,
		MaxCapsules:  c.MaxCapsules,
		MaxAge:       c.MaxAge,
		Now:          nowFn,
		OnEvict:      onEvict,
	})
	if err != nil {
		return nil, err
	}
	fr := &FlightRecorder{
		cfg:       c,
		nowFn:     nowFn,
		horizon:   horizon,
		attention: attention,
		contagion: contagion,
		store:     store,
		ledger:    newChangeLedger(defaultChangeLedgerSize),
		cooldown: NewShardedLRU[string, captureCooldownEntry](LRUOptions[string, captureCooldownEntry]{
			Shards:     32,
			MaxEntries: 4096,
			MaxBytes:   4 << 20,
			TTL:        c.TriggerCooldown,
			Now:        nowFn,
		}),
		stopCh: make(chan struct{}),
	}
	emptyActive := make(map[entityScopeKey]*activeCapture)
	fr.activeSnap.Store(&emptyActive)
	if !c.Disabled {
		fr.wg.Add(1)
		go fr.runMaintenanceLoop()
	}
	return fr, nil
}

// SetEnricher installs an optional callback (typically wired by K8sStreamer)
// to snapshot live Kubernetes Pod/Node/CRD state when a capture triggers.
func (fr *FlightRecorder) SetEnricher(fn CaptureEnricher) {
	if fr == nil {
		return
	}
	if fn == nil {
		fr.enricher.Store(nil)
		return
	}
	fr.enricher.Store(&fn)
}

// SetSweepHook registers an optional maintenance hook called during periodic
// Flight Recorder sweeps to proactively purge expired TTL caches across Engine.
func (fr *FlightRecorder) SetSweepHook(fn func()) {
	if fr == nil {
		return
	}
	if fn == nil {
		fr.onSweep.Store(nil)
		return
	}
	fr.onSweep.Store(&fn)
}

// SetDashboardResolver configures an optional app -> dashboardID lookup so
// fallback capsule drilldowns include direct covering dashboard links.
func (fr *FlightRecorder) SetDashboardResolver(fn func(string) string) {
	if fr == nil {
		return
	}
	if fn == nil {
		fr.dashboardResolver.Store(nil)
		return
	}
	fr.dashboardResolver.Store(&fn)
}

// Store returns the underlying persistent disk-backed LRU capsule store.
func (fr *FlightRecorder) Store() *PersistentCapsuleStore {
	if fr == nil {
		return nil
	}
	return fr.store
}

// Close seals any in-flight captures cleanly and stops the background sweep loop.
func (fr *FlightRecorder) Close() {
	if fr == nil {
		return
	}
	fr.stopOnce.Do(func() {
		close(fr.stopCh)
	})
	fr.wg.Wait()
	fr.SealAll()
}

func (fr *FlightRecorder) loadActiveMap() map[entityScopeKey]*activeCapture {
	if ptr := fr.activeSnap.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

func (fr *FlightRecorder) storeActiveIfAbsent(scope entityScopeKey, ac *activeCapture) (*activeCapture, bool) {
	fr.activeMu.Lock()
	defer fr.activeMu.Unlock()
	cur := fr.loadActiveMap()
	if existing, ok := cur[scope]; ok && existing != nil {
		return existing, true
	}
	next := make(map[entityScopeKey]*activeCapture, len(cur)+1)
	maps.Copy(next, cur)
	next[scope] = ac
	fr.activeSnap.Store(&next)
	return ac, false
}

func (fr *FlightRecorder) deleteActiveIfSame(scope entityScopeKey, ac *activeCapture) bool {
	fr.activeMu.Lock()
	defer fr.activeMu.Unlock()
	cur := fr.loadActiveMap()
	if existing, ok := cur[scope]; !ok || existing != ac {
		return false
	}
	next := make(map[entityScopeKey]*activeCapture, max(len(cur)-1, 0))
	for k, v := range cur {
		if k != scope {
			next[k] = v
		}
	}
	fr.activeSnap.Store(&next)
	return true
}

// IsCapturing reports lock-free whether entity currently has an active lossless
// capture open with zero heap allocations.
func (fr *FlightRecorder) IsCapturing(entity *EntityKey) bool {
	if fr == nil || fr.cfg.Disabled || entity == nil || fr.activeCount.Load() <= 0 {
		return false
	}
	_, ok := fr.loadActiveMap()[makeEntityScopeKey(entity)]
	return ok
}

// ObserveRecord feeds every ingested record into the Change Ledger and any
// active Flight Recorder capture matching the entity, trace ID, or node in O(1).
func (fr *FlightRecorder) ObserveRecord(rec *Record) {
	if fr == nil || fr.cfg.Disabled || rec == nil {
		return
	}
	if rec.Signal == SignalRollout || rec.Signal == SignalK8sResource {
		fr.ledger.Observe(rec)
	}
	if fr.activeCount.Load() <= 0 {
		return
	}
	fr.deliverRecordToActive(rec)
}

func (fr *FlightRecorder) deliverRecordToActive(rec *Record) {
	now := fr.resolveRecordTime(rec)
	scope := makeEntityScopeKey(&rec.Entity)

	// Fast O(1) lock-free, allocation-free lookup by entityScopeKey.
	var matched *activeCapture
	if ac := fr.loadActiveMap()[scope]; ac != nil {
		if fr.appendIfRelevant(ac, rec, now) {
			fr.sealCapture(ac, now)
		}
		matched = ac
	}
	// Secondary O(1) lookup by shared TraceID (propagated downstream/upstream services).
	if rec.TraceID != "" && fr.activeTraceCount.Load() > 0 {
		fr.deliverByTraceID(rec.TraceID, matched, rec, now)
	}
	// Cluster-wide Node warning/error events fan out to active captures on that cluster.
	if strings.EqualFold(rec.Entity.Kind, "Node") && rec.Severity >= SeverityWarning {
		fr.fanOutNodeRecord(rec, matched, now)
	}
}

func (fr *FlightRecorder) registerTraceCapture(traceID string, ac *activeCapture) {
	if traceID == "" || ac == nil {
		return
	}
	raw, ok := fr.activeTrace.Load(traceID)
	if !ok {
		fresh := &traceCaptureSet{captures: make(map[*activeCapture]struct{}, 2)}
		raw, _ = fr.activeTrace.LoadOrStore(traceID, fresh)
	}
	set, ok := raw.(*traceCaptureSet)
	if !ok || set == nil {
		return
	}
	set.mu.Lock()
	if _, existed := set.captures[ac]; !existed {
		set.captures[ac] = struct{}{}
		fr.activeTraceCount.Add(1)
	}
	set.mu.Unlock()
}

func (fr *FlightRecorder) unregisterTraceCapture(traceID string, ac *activeCapture) {
	if traceID == "" || ac == nil {
		return
	}
	raw, ok := fr.activeTrace.Load(traceID)
	if !ok {
		return
	}
	set, ok := raw.(*traceCaptureSet)
	if !ok || set == nil {
		return
	}
	set.mu.Lock()
	if _, existed := set.captures[ac]; existed {
		delete(set.captures, ac)
		fr.activeTraceCount.Add(-1)
	}
	empty := len(set.captures) == 0
	set.mu.Unlock()
	if empty {
		fr.activeTrace.CompareAndDelete(traceID, set)
	}
}

func (fr *FlightRecorder) deliverByTraceID(traceID string, skip *activeCapture, rec *Record, now time.Time) {
	raw, ok := fr.activeTrace.Load(traceID)
	if !ok {
		return
	}
	set, ok := raw.(*traceCaptureSet)
	if !ok || set == nil {
		return
	}
	set.mu.RLock()
	targets := make([]*activeCapture, 0, len(set.captures))
	for ac := range set.captures {
		if ac != nil && ac != skip {
			targets = append(targets, ac)
		}
	}
	set.mu.RUnlock()
	for _, ac := range targets {
		if fr.appendIfRelevant(ac, rec, now) {
			fr.sealCapture(ac, now)
		}
	}
}

func (fr *FlightRecorder) resolveRecordTime(rec *Record) time.Time {
	if !rec.Timestamp.IsZero() {
		return rec.Timestamp
	}
	return fr.nowFn()
}

func (fr *FlightRecorder) fanOutNodeRecord(rec *Record, skip *activeCapture, now time.Time) {
	for _, ac := range fr.loadActiveMap() {
		if ac == nil || ac == skip {
			continue
		}
		if fr.appendIfRelevant(ac, rec, now) {
			fr.sealCapture(ac, now)
		}
	}
}

func (fr *FlightRecorder) classifyAnomalyTrigger(ev *AnomalyEvent, contagionID string, clusterCount int, newlyInfected bool) (CaptureTriggerKind, string, bool) {
	if contagionID == "" {
		return TriggerAnomaly, "", ev.Severity >= fr.cfg.MinTriggerSeverity
	}
	if ev.Severity >= fr.cfg.MinTriggerSeverity {
		return TriggerAnomaly, contagionID, true
	}
	// Only auto-capture Warning-level contagions on early newly infected
	// clusters (<= 3) so a 30-cluster warning wave doesn't open 300 captures.
	if newlyInfected && clusterCount <= 3 {
		return TriggerContagion, contagionID, true
	}
	return "", "", false
}

// OnAnomaly automatically triggers or extends a capture when an anomaly meets
// MinTriggerSeverity or represents an early spreading contagion cluster.
func (fr *FlightRecorder) OnAnomaly(ev *AnomalyEvent, contagion *ContagionAlert, newlyInfected bool) (IncidentCapsuleSummary, bool) {
	var cid string
	var clusters int
	if contagion != nil {
		cid = contagion.ID
		clusters = len(contagion.AffectedClusters)
	}
	return fr.OnAnomalyFast(ev, cid, clusters, newlyInfected)
}

// OnAnomalyFast is the allocation-free hot-path entrypoint used by Engine.Ingest
// together with ContagionTracker.ObserveAnomalyFast.
func (fr *FlightRecorder) OnAnomalyFast(ev *AnomalyEvent, contagionID string, clusterCount int, newlyInfected bool) (IncidentCapsuleSummary, bool) {
	if fr == nil || fr.cfg.Disabled || ev == nil {
		return IncidentCapsuleSummary{}, false
	}
	triggerKind, cid, ok := fr.classifyAnomalyTrigger(ev, contagionID, clusterCount, newlyInfected)
	if !ok {
		return IncidentCapsuleSummary{}, false
	}
	reason := fmt.Sprintf("Anomaly %s (%s): %s", ev.Detector, ev.Severity.String(), ev.Title)
	sum, err := fr.Trigger(&CaptureTriggerRequest{
		TriggerKind:   triggerKind,
		TriggerReason: reason,
		Entity:        ev.Entity,
		Severity:      ev.Severity,
		Title:         ev.Title,
		Anomaly:       ev,
		ContagionID:   cid,
	})
	if err != nil {
		return IncidentCapsuleSummary{}, false
	}
	if cid != "" && fr.contagion != nil {
		fr.contagion.AttachCapsule(cid, sum.ID)
	}
	return sum, true
}

// OnApplicationFailure triggers an automatic capture when a top-level
// Application, Release, or Rollout degrades or fails.
func (fr *FlightRecorder) OnApplicationFailure(entity *EntityKey, phase, health, reason, detail string) (IncidentCapsuleSummary, bool) {
	if fr == nil || fr.cfg.Disabled || entity == nil {
		return IncidentCapsuleSummary{}, false
	}
	sev := SeverityError
	low := strings.ToLower(phase + " " + health + " " + reason)
	if strings.Contains(low, "failed") || strings.Contains(low, "critical") || strings.Contains(low, "aborted") {
		sev = SeverityCritical
	}
	title := fmt.Sprintf("Application failure on %s (%s/%s)", entityDisplayName(entity), firstNonEmpty(phase, "Degraded"), firstNonEmpty(health, "Unhealthy"))
	triggerReason := firstNonEmpty(detail, reason, title)
	sum, err := fr.Trigger(&CaptureTriggerRequest{
		TriggerKind:   TriggerAppFailure,
		TriggerReason: triggerReason,
		Entity:        *entity,
		Severity:      sev,
		Title:         title,
	})
	if err != nil {
		return IncidentCapsuleSummary{}, false
	}
	return sum, true
}

// Trigger opens (or extends an active) Flight Recorder capture for req,
// immediately freezing the pre-trigger Horizon ring window, auto-pinning the
// entity in AttentionController, enriching live K8s state, and persisting a
// referenceable capsule checkpoint to the persistent LRU store.
func (fr *FlightRecorder) Trigger(req *CaptureTriggerRequest) (IncidentCapsuleSummary, error) {
	if fr == nil || fr.cfg.Disabled {
		return IncidentCapsuleSummary{}, errors.New("flight recorder is disabled")
	}
	if req == nil {
		return IncidentCapsuleSummary{}, errors.New("capture trigger request is required")
	}
	now := fr.nowFn()
	entity := normalizeCaptureEntity(&req.Entity)
	scope := makeEntityScopeKey(&entity)
	focusKey := scope.String()

	if sum, extended := fr.tryExtendActive(scope, req, now); extended {
		return sum, nil
	}
	if sum, suppressed := fr.checkAutoTriggerCooldown(focusKey, req); suppressed {
		return sum, nil
	}

	ac := fr.buildNewCapture(req, &entity, scope, focusKey, now)
	var sum IncidentCapsuleSummary
	var err error
	if fr.shouldSealImmediately(req) {
		sum, err = fr.sealImmediateCapture(ac, now)
	} else {
		sum, err = fr.activateCapture(ac, req, scope, now)
	}
	if err == nil && req.TriggerKind != TriggerManual && req.TriggerKind != TriggerCEL {
		fr.recordAutoTriggerCooldown(focusKey, req, &sum)
	}
	return sum, err
}

func (fr *FlightRecorder) checkAutoTriggerCooldown(focusKey string, req *CaptureTriggerRequest) (IncidentCapsuleSummary, bool) {
	if req.TriggerKind == TriggerManual || req.TriggerKind == TriggerCEL || fr.cooldown == nil {
		return IncidentCapsuleSummary{}, false
	}
	if entry, ok := fr.cooldown.Get(focusKey); ok && req.Severity <= entry.severity {
		return entry.summary.Clone(), true
	}
	if req.Anomaly != nil && req.Anomaly.ID != "" {
		if entry, ok := fr.cooldown.Get("anom:" + req.Anomaly.ID); ok && req.Severity <= entry.severity {
			return entry.summary.Clone(), true
		}
	}
	return IncidentCapsuleSummary{}, false
}

func (fr *FlightRecorder) recordAutoTriggerCooldown(focusKey string, req *CaptureTriggerRequest, sum *IncidentCapsuleSummary) {
	if fr.cooldown == nil || sum == nil {
		return
	}
	entry := captureCooldownEntry{severity: sum.Severity, summary: sum.Clone()}
	fr.cooldown.Put(focusKey, entry, int64(len(focusKey)+512))
	if req.Anomaly != nil && req.Anomaly.ID != "" {
		key := "anom:" + req.Anomaly.ID
		fr.cooldown.Put(key, entry, int64(len(key)+512))
	}
}

func normalizeCaptureEntity(in *EntityKey) EntityKey {
	entity := *in
	if entity.Cluster == "" {
		entity.Cluster = "in-cluster"
	}
	return entity
}

func (fr *FlightRecorder) tryExtendActive(scope entityScopeKey, req *CaptureTriggerRequest, now time.Time) (IncidentCapsuleSummary, bool) {
	existing := fr.loadActiveMap()[scope]
	if existing == nil {
		return IncidentCapsuleSummary{}, false
	}
	return fr.extendActiveCapture(existing, req, now)
}

func (fr *FlightRecorder) shouldSealImmediately(req *CaptureTriggerRequest) bool {
	if req.SealImmediate {
		return true
	}
	return req.TriggerKind != TriggerManual && int(fr.activeCount.Load()) >= fr.cfg.MaxActiveCaptures
}

func (fr *FlightRecorder) sealImmediateCapture(ac *activeCapture, now time.Time) (IncidentCapsuleSummary, error) {
	fr.finalizeCapsuleLocked(ac, now)
	sum, err := fr.store.Put(ac.capsule)
	if err != nil {
		return IncidentCapsuleSummary{}, err
	}
	fr.triggered.Add(1)
	fr.sealed.Add(1)
	return sum, nil
}

func (fr *FlightRecorder) activateCapture(ac *activeCapture, req *CaptureTriggerRequest, scope entityScopeKey, now time.Time) (IncidentCapsuleSummary, error) {
	// Snapshot the initial checkpoint BEFORE publishing ac into activeSnap so
	// concurrent extendActiveCapture/ObserveRecord callers never race with Put().
	initialSnap := ac.capsule.Clone()

	// Atomically claim the scope slot so concurrent Trigger calls on the same
	// entity never overwrite and orphan an active capture or leak capturePins.
	existing, loaded := fr.storeActiveIfAbsent(scope, ac)
	if loaded {
		if existing != nil {
			if sum, extended := fr.extendActiveCapture(existing, req, now); extended {
				return sum, nil
			}
		}
		// Existing capture just sealed concurrently; fall back to immediate sealed snapshot.
		return fr.sealImmediateCapture(ac, now)
	}

	fr.activeByID.Store(initialSnap.Summary.ID, ac)
	ac.mu.Lock()
	for tid := range ac.traceIDSet {
		fr.registerTraceCapture(tid, ac)
	}
	ac.mu.Unlock()
	fr.activeCount.Add(1)
	fr.triggered.Add(1)
	if fr.attention != nil {
		fr.attention.AcquireCapturePin(ac.pinCluster, ac.pinNamespace, ac.pinApp)
	}

	// Persist initial live checkpoint so callers can immediately reference ID.
	sum, err := fr.store.Put(initialSnap)
	if err != nil {
		return initialSnap.Summary.Clone(), err
	}
	return sum, nil
}

// Seal finalizes an active capture by ID immediately and persists its sealed
// gzip capsule into the persistent LRU store.
func (fr *FlightRecorder) Seal(id string) (IncidentCapsuleSummary, bool) {
	if fr == nil || id == "" {
		return IncidentCapsuleSummary{}, false
	}
	raw, ok := fr.activeByID.Load(sanitizeCapsuleID(id))
	if !ok {
		return IncidentCapsuleSummary{}, false
	}
	ac, ok := raw.(*activeCapture)
	if !ok || ac == nil {
		return IncidentCapsuleSummary{}, false
	}
	sum := fr.sealCapture(ac, fr.nowFn())
	return sum, true
}

// SealAll finalizes every active capture cleanly.
func (fr *FlightRecorder) SealAll() {
	if fr == nil {
		return
	}
	now := fr.nowFn()
	fr.activeByID.Range(func(_, v any) bool {
		if ac, ok := v.(*activeCapture); ok && ac != nil {
			fr.sealCapture(ac, now)
		}
		return true
	})
}

// List returns both live capturing and sealed persisted capsule summaries.
func (fr *FlightRecorder) List(filter *Filter, limit int) []IncidentCapsuleSummary {
	if fr == nil {
		return nil
	}
	// Refresh live summaries for active captures before merging with persisted index.
	for _, ac := range fr.loadActiveMap() {
		if ac != nil {
			ac.mu.Lock()
			if !ac.sealed {
				ac.capsule.Summary.RecordCount = len(ac.capsule.Records)
				ac.capsule.Summary.PostTriggerCount = max(len(ac.capsule.Records)-ac.capsule.Summary.PreTriggerCount, 0)
			}
			ac.mu.Unlock()
		}
	}
	return fr.store.List(filter, limit)
}

// Get retrieves a full IncidentCapsule by ID (returning live up-to-the-second
// records if still capturing, or loading from hot RAM / gzip persistent LRU
// and promoting it to MRU if sealed).
func (fr *FlightRecorder) Get(id string) (*IncidentCapsule, bool, error) {
	if fr == nil {
		return nil, false, nil
	}
	cleanID := sanitizeCapsuleID(id)
	if raw, ok := fr.activeByID.Load(cleanID); ok {
		if ac, valid := raw.(*activeCapture); valid && ac != nil {
			ac.mu.Lock()
			if !ac.sealed {
				fr.populateComputedFieldsLocked(ac, fr.nowFn())
				cp := ac.capsule.Clone()
				ac.mu.Unlock()
				return cp, true, nil
			}
			ac.mu.Unlock()
		}
	}
	return fr.store.Get(cleanID)
}

// SetPinned pins or unpins a capsule in the persistent LRU store.
func (fr *FlightRecorder) SetPinned(id string, pinned bool) (IncidentCapsuleSummary, bool, error) {
	if fr == nil {
		return IncidentCapsuleSummary{}, false, nil
	}
	if raw, ok := fr.activeByID.Load(sanitizeCapsuleID(id)); ok {
		if ac, valid := raw.(*activeCapture); valid && ac != nil {
			ac.mu.Lock()
			ac.capsule.Summary.Pinned = pinned
			ac.mu.Unlock()
		}
	}
	return fr.store.SetPinned(id, pinned)
}

// Stats returns live capture, contagion, and persistent LRU storage metrics.
func (fr *FlightRecorder) Stats() FlightRecorderStats {
	if fr == nil {
		return FlightRecorderStats{}
	}
	contagions := 0
	if fr.contagion != nil {
		contagions = len(fr.contagion.Active())
	}
	return FlightRecorderStats{
		Enabled:         !fr.cfg.Disabled,
		ActiveCaptures:  int(max(fr.activeCount.Load(), 0)),
		TotalTriggered:  fr.triggered.Load(),
		TotalSealed:     fr.sealed.Load(),
		ActiveContagion: contagions,
		Store:           fr.store.Stats(),
	}
}

func (fr *FlightRecorder) resolveCaptureDefaults(req *CaptureTriggerRequest, entity *EntityKey) (preWin, postWin time.Duration, sev Severity, kind CaptureTriggerKind, title string) {
	preWin = req.PreWindow
	if preWin <= 0 {
		preWin = fr.cfg.PreTriggerWindow
	}
	postWin = req.PostWindow
	if postWin <= 0 {
		postWin = fr.cfg.PostTriggerWindow
	}
	sev = req.Severity
	if sev == 0 {
		sev = SeverityWarning
	}
	kind = req.TriggerKind
	if kind == "" {
		kind = TriggerManual
	}
	title = req.Title
	if title == "" {
		title = "Black-box capture for " + entityDisplayName(entity)
	}
	return preWin, postWin, sev, kind, title
}

func applyTriggerAnomaly(ac *activeCapture, anom *AnomalyEvent) {
	if anom == nil {
		return
	}
	anomCopy := anom.Clone()
	ac.capsule.Anomaly = &anomCopy
	ac.capsule.Summary.AnomalyID = anomCopy.ID
	ac.capsule.Drilldowns = append([]DrilldownLink(nil), anomCopy.Drilldowns...)
	for i := range anomCopy.Evidence {
		if tid := anomCopy.Evidence[i].TraceID; tid != "" {
			ac.traceIDSet[tid] = struct{}{}
		}
	}
}

func (fr *FlightRecorder) buildNewCapture(req *CaptureTriggerRequest, entity *EntityKey, scope entityScopeKey, focusKey string, now time.Time) *activeCapture {
	preWin, postWin, sev, kind, title := fr.resolveCaptureDefaults(req, entity)
	seq := fr.nextSeq.Add(1)
	id := "cap-" + strconv.FormatInt(now.Unix(), 36) + "-" + strconv.FormatUint(seq, 10)

	ac := &activeCapture{
		scope:        scope,
		focusKey:     focusKey,
		deadline:     now.Add(postWin),
		maxDeadline:  now.Add(fr.cfg.MaxCaptureDuration),
		traceIDSet:   make(map[string]struct{}, 8),
		novelSigs:    make(map[string]*NovelLogSignature, 8),
		seenSeqs:     make(map[uint64]struct{}, 64),
		pinCluster:   scope.cluster,
		pinNamespace: scope.namespace,
		pinApp:       scope.app,
		capsule: &IncidentCapsule{
			Summary: IncidentCapsuleSummary{
				ID:             id,
				Status:         CapsuleCapturing,
				TriggerKind:    kind,
				TriggerReason:  req.TriggerReason,
				TriggerRuleID:  req.TriggerRuleID,
				ContagionID:    req.ContagionID,
				Title:          title,
				Severity:       sev,
				Entity:         *entity,
				TriggeredAt:    now,
				WindowStart:    now.Add(-preWin),
				WindowEnd:      now.Add(postWin),
				LastAccessedAt: now,
			},
			Records: make([]Record, 0, 64),
		},
	}

	applyTriggerAnomaly(ac, req.Anomaly)

	// Freeze pre-trigger ring records directly from Horizon before eviction can drop them.
	fr.freezePreTriggerRecordsLocked(ac, scope, now.Add(-preWin))

	// Pull live deep K8s/CRD/Pod snapshots if enricher is wired.
	if enrichPtr := fr.enricher.Load(); enrichPtr != nil && *enrichPtr != nil {
		ac.capsule.ResourceSnapshots = (*enrichPtr)(entity)
	}
	fr.populateComputedFieldsLocked(ac, now)
	return ac
}

func (fr *FlightRecorder) freezePreTriggerRecordsLocked(ac *activeCapture, scope entityScopeKey, since time.Time) {
	if fr.horizon == nil {
		return
	}
	matched := fr.horizon.CollectSince(since, func(rec *Record) bool {
		return recordRelevantToScope(rec, scope, ac.traceIDSet)
	}, fr.cfg.MaxRecordsPerCapsule)
	for i := range matched {
		if !fr.appendOwnedRecordToCaptureLocked(ac, &matched[i], false) {
			break
		}
	}
	ac.capsule.Summary.PreTriggerCount = len(ac.capsule.Records)
}

func (fr *FlightRecorder) extendActiveCapture(ac *activeCapture, req *CaptureTriggerRequest, now time.Time) (IncidentCapsuleSummary, bool) {
	ac.mu.Lock()
	if ac.sealed {
		ac.mu.Unlock()
		return IncidentCapsuleSummary{}, false
	}
	escalated := req.Severity > ac.capsule.Summary.Severity
	newContagion := req.ContagionID != "" && req.ContagionID != ac.capsule.Summary.ContagionID
	// Throttle non-escalating automated re-extensions to avoid recomputing
	// causal edges & suspect rankings on every event during high-rate bursts.
	if req.TriggerKind != TriggerManual && !escalated && !newContagion && !ac.lastExtended.IsZero() && now.Sub(ac.lastExtended) < defaultExtendMinInterval {
		sum := ac.capsule.Summary.Clone()
		ac.mu.Unlock()
		return sum, true
	}
	ac.lastExtended = now
	applyActiveExtensionLocked(ac, req, now, fr.cfg.PostTriggerWindow)
	fr.populateComputedFieldsLocked(ac, now)
	sum := ac.capsule.Summary.Clone()
	ac.mu.Unlock()
	return sum, true
}

func applyActiveExtensionLocked(ac *activeCapture, req *CaptureTriggerRequest, now time.Time, postWin time.Duration) {
	if req.Severity > ac.capsule.Summary.Severity {
		ac.capsule.Summary.Severity = req.Severity
		if req.Title != "" {
			ac.capsule.Summary.Title = req.Title
		}
	}
	if req.ContagionID != "" {
		ac.capsule.Summary.ContagionID = req.ContagionID
	}
	if req.Anomaly != nil {
		cp := req.Anomaly.Clone()
		ac.capsule.Anomaly = &cp
		ac.capsule.Summary.AnomalyID = cp.ID
		ac.capsule.Drilldowns = append([]DrilldownLink(nil), cp.Drilldowns...)
	}
	nextDeadline := now.Add(postWin / 2)
	if nextDeadline.After(ac.maxDeadline) {
		nextDeadline = ac.maxDeadline
	}
	if nextDeadline.After(ac.deadline) {
		ac.deadline = nextDeadline
		ac.capsule.Summary.WindowEnd = nextDeadline
	}
}

func (fr *FlightRecorder) appendIfRelevant(ac *activeCapture, rec *Record, now time.Time) (shouldSeal bool) {
	ac.mu.Lock()
	defer ac.mu.Unlock()
	if ac.sealed {
		return false
	}
	if !now.Before(ac.deadline) {
		return true
	}
	if !recordRelevantToScope(rec, ac.scope, ac.traceIDSet) {
		return false
	}
	if !fr.appendRecordToCaptureLocked(ac, rec) {
		return true
	}
	return false
}

func (fr *FlightRecorder) appendRecordToCaptureLocked(ac *activeCapture, rec *Record) bool {
	cp := rec.cloneSharedObject()
	return fr.appendOwnedRecordToCaptureLocked(ac, &cp, true)
}

func (fr *FlightRecorder) appendOwnedRecordToCaptureLocked(ac *activeCapture, cp *Record, registerTrace bool) bool {
	if len(ac.capsule.Records) >= fr.cfg.MaxRecordsPerCapsule || ac.recordBytes >= fr.cfg.MaxBytesPerCapsule {
		return false
	}
	if cp.Sequence > 0 {
		if _, dup := ac.seenSeqs[cp.Sequence]; dup {
			return true
		}
		ac.seenSeqs[cp.Sequence] = struct{}{}
	}
	ac.capsule.Records = append(ac.capsule.Records, *cp)
	est := int64(cp.EstimatedBytes)
	if est <= 0 {
		est = int64(cp.EstimateBytes())
	}
	ac.recordBytes += est
	fr.trackCaptureSignalsLocked(ac, cp, registerTrace)
	return true
}

func (fr *FlightRecorder) trackCaptureSignalsLocked(ac *activeCapture, cp *Record, registerTrace bool) {
	if cp.TraceID != "" && len(ac.traceIDSet) < 64 {
		ac.traceIDSet[cp.TraceID] = struct{}{}
		if registerTrace {
			fr.registerTraceCapture(cp.TraceID, ac)
		}
	}
	if cp.Signal == SignalLog && cp.Severity >= SeverityError {
		recordNovelLogTemplateLocked(ac, cp)
	}
}

func recordNovelLogTemplateLocked(ac *activeCapture, rec *Record) {
	tmpl := normalizeLogSignature(firstNonEmpty(rec.Summary, rec.Body))
	if tmpl == "" {
		return
	}
	hash := shortHash(tmpl)[:10]
	if existing, ok := ac.novelSigs[hash]; ok {
		existing.Count++
		if rec.Timestamp.After(existing.LastSeen) {
			existing.LastSeen = rec.Timestamp
		}
		return
	}
	if len(ac.novelSigs) >= 32 {
		return
	}
	ac.novelSigs[hash] = &NovelLogSignature{
		Hash:      hash,
		Template:  tmpl,
		Sample:    truncateText(firstNonEmpty(rec.Summary, rec.Body), 180),
		Count:     1,
		FirstSeen: rec.Timestamp,
		LastSeen:  rec.Timestamp,
	}
}

func (fr *FlightRecorder) sealCapture(ac *activeCapture, now time.Time) IncidentCapsuleSummary {
	ac.mu.Lock()
	if ac.sealed {
		var sum IncidentCapsuleSummary
		if ac.capsule != nil {
			sum = ac.capsule.Summary.Clone()
		}
		ac.mu.Unlock()
		return sum
	}
	ac.sealed = true
	fr.finalizeCapsuleLocked(ac, now)
	// Take direct ownership of the finalized capsule under ac.mu: ac.sealed is
	// now true and ac.capsule is immediately replaced with a lightweight summary
	// stub, avoiding a full deep copy of every captured Record and Object map.
	capToStore := ac.capsule
	pinCluster, pinNS, pinApp := ac.pinCluster, ac.pinNamespace, ac.pinApp
	scope, capID := ac.scope, capToStore.Summary.ID
	traceIDs := make([]string, 0, len(ac.traceIDSet))
	for tid := range ac.traceIDSet {
		traceIDs = append(traceIDs, tid)
	}
	// Release heavy internal buffers immediately so GC can collect even if any
	// transient pointer lingers briefly on a concurrent reader's stack.
	ac.seenSeqs = nil
	ac.novelSigs = nil
	ac.traceIDSet = nil
	ac.capsule = &IncidentCapsule{Summary: capToStore.Summary.Clone()}
	ac.mu.Unlock()

	if fr.deleteActiveIfSame(scope, ac) {
		fr.activeCount.Add(-1)
	}
	fr.activeByID.CompareAndDelete(capID, ac)
	for _, tid := range traceIDs {
		fr.unregisterTraceCapture(tid, ac)
	}
	if fr.attention != nil {
		fr.attention.ReleaseCapturePin(pinCluster, pinNS, pinApp)
	}
	fr.sealed.Add(1)

	sum, err := fr.store.Put(capToStore)
	if err != nil {
		return capToStore.Summary.Clone()
	}
	return sum
}

func (fr *FlightRecorder) finalizeCapsuleLocked(ac *activeCapture, now time.Time) {
	ac.capsule.Summary.Status = CapsuleSealed
	ac.capsule.Summary.SealedAt = now
	ac.capsule.Summary.WindowEnd = now
	fr.populateComputedFieldsLocked(ac, now)
}

func (fr *FlightRecorder) populateComputedFieldsLocked(ac *activeCapture, now time.Time) {
	sum := &ac.capsule.Summary
	sum.RecordCount = len(ac.capsule.Records)
	sum.PostTriggerCount = max(len(ac.capsule.Records)-sum.PreTriggerCount, 0)
	sum.AffectedSignals = collectDistinctSignals(ac.capsule.Records)
	sum.TraceIDs = sortedSetKeys(ac.traceIDSet)
	sum.SuspectChanges = fr.ledger.RankSuspects(&sum.Entity, sum.TriggeredAt, 5)
	ac.capsule.NovelLogTemplates = sortedNovelLogs(ac.novelSigs)
	ac.capsule.CausalEdges = buildCausalEdges(sum, ac.capsule.Records, sum.SuspectChanges)
	if len(ac.capsule.Drilldowns) == 0 {
		ac.capsule.Drilldowns = fr.buildFallbackCapsuleDrilldowns(&sum.Entity)
	}
	sum.Brief = formatCapsuleBrief(sum, ac.capsule.NovelLogTemplates, ac.capsule.ResourceSnapshots, now)
}

func (fr *FlightRecorder) runMaintenanceLoop() {
	defer fr.wg.Done()
	ticker := time.NewTicker(defaultSweepInterval)
	defer ticker.Stop()

	for {
		select {
		case <-fr.stopCh:
			return
		case <-ticker.C:
			fr.runMaintenanceTick()
		}
	}
}

func (fr *FlightRecorder) runMaintenanceTick() {
	now := fr.nowFn()
	fr.sealExpiredCaptures(now)
	fr.store.SweepExpired()
	if fr.cooldown != nil {
		fr.cooldown.PurgeExpired()
	}
	if fr.contagion != nil {
		fr.contagion.Sweep()
	}
	if hookPtr := fr.onSweep.Load(); hookPtr != nil && *hookPtr != nil {
		(*hookPtr)()
	}
}

func (fr *FlightRecorder) sealExpiredCaptures(now time.Time) {
	fr.activeByID.Range(func(_, v any) bool {
		ac, ok := v.(*activeCapture)
		if !ok || ac == nil {
			return true
		}
		ac.mu.Lock()
		expired := !ac.sealed && !now.Before(ac.deadline)
		ac.mu.Unlock()
		if expired {
			fr.sealCapture(ac, now)
		}
		return true
	})
}

func recordRelevantToScope(rec *Record, target entityScopeKey, traceIDs map[string]struct{}) bool {
	if hasMatchingTrace(rec.TraceID, traceIDs) {
		return true
	}
	recScope := makeEntityScopeKey(&rec.Entity)
	if recScope == target {
		return true
	}
	if !strings.EqualFold(recScope.cluster, target.cluster) {
		return false
	}
	if strings.EqualFold(rec.Entity.Kind, "Node") && rec.Severity >= SeverityWarning {
		return true
	}
	if target.app != "" {
		return false
	}
	return target.namespace == "" || strings.EqualFold(recScope.namespace, target.namespace)
}

func hasMatchingTrace(traceID string, traceIDs map[string]struct{}) bool {
	if traceID == "" {
		return false
	}
	_, ok := traceIDs[traceID]
	return ok
}

func collectDistinctSignals(records []Record) []SignalKind {
	if len(records) == 0 {
		return nil
	}
	seen := make(map[SignalKind]struct{}, 6)
	out := make([]SignalKind, 0, 6)
	for i := range records {
		s := records[i].Signal
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

func sortedNovelLogs(m map[string]*NovelLogSignature) []NovelLogSignature {
	if len(m) == 0 {
		return nil
	}
	out := make([]NovelLogSignature, 0, len(m))
	for _, v := range m {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].FirstSeen.Before(out[j].FirstSeen)
	})
	return out
}

func isSymptomRecord(r *Record) bool {
	return (r.Signal == SignalMetric || r.Signal == SignalTrace) && r.Severity >= SeverityWarning
}

func isFailureRecord(r *Record) bool {
	return (r.Signal == SignalK8sEvent || r.Signal == SignalK8sResource || r.Signal == SignalLog) && r.Severity >= SeverityError
}

func findKeyIncidentRecords(records []Record) (firstSymptom, firstFailure, firstAlert *Record) {
	for i := range records {
		r := &records[i]
		if firstSymptom == nil && isSymptomRecord(r) {
			firstSymptom = r
		}
		if firstFailure == nil && isFailureRecord(r) {
			firstFailure = r
		}
		if firstAlert == nil && r.Signal == SignalAlert {
			firstAlert = r
		}
	}
	return firstSymptom, firstFailure, firstAlert
}

func buildCausalEdges(sum *IncidentCapsuleSummary, records []Record, suspects []SuspectChange) []CausalEdge {
	edges := make([]CausalEdge, 0, 6)
	if len(suspects) > 0 {
		top := suspects[0]
		edges = append(edges, CausalEdge{
			FromStage:   "change",
			ToStage:     "symptom",
			Timestamp:   top.Timestamp,
			Relation:    "preceded_by",
			Description: fmt.Sprintf("%s change %.0fs prior: %s", top.Kind, top.LeadSeconds, truncateText(top.Summary, 110)),
			Confidence:  top.Confidence,
		})
	}
	firstSymptom, firstFailure, firstAlert := findKeyIncidentRecords(records)
	if firstSymptom != nil && firstFailure != nil {
		edges = append(edges, CausalEdge{
			FromStage:   "symptom",
			ToStage:     "failure",
			Timestamp:   firstFailure.Timestamp,
			Relation:    "escalated_to",
			Description: fmt.Sprintf("%s followed by %s", truncateText(firstSymptom.Summary, 60), truncateText(firstFailure.Summary, 60)),
			Confidence:  0.86,
		})
	}
	if len(sum.TraceIDs) > 0 {
		edges = append(edges, CausalEdge{
			FromStage:   "symptom",
			ToStage:     "propagation",
			Timestamp:   sum.TriggeredAt,
			Relation:    "shared_trace",
			Description: fmt.Sprintf("Correlated across %d trace ID(s), primary=%s", len(sum.TraceIDs), sum.TraceIDs[0]),
			Confidence:  0.92,
		})
	}
	if firstAlert != nil {
		edges = append(edges, CausalEdge{
			FromStage:   "failure",
			ToStage:     "alert",
			Timestamp:   firstAlert.Timestamp,
			Relation:    "same_entity",
			Description: truncateText(firstAlert.Summary, 110),
			Confidence:  0.90,
		})
	}
	return edges
}

func (fr *FlightRecorder) buildFallbackCapsuleDrilldowns(e *EntityKey) []DrilldownLink {
	ns := e.Namespace
	app := resolvedAppName(e)
	var links []DrilldownLink
	if ns != "" && app != "" {
		links = append(links, buildAppDrilldowns(ns, app, e.Pod)...)
	}
	if resolverPtr := fr.dashboardResolver.Load(); resolverPtr != nil && *resolverPtr != nil && app != "" {
		if dashLink, ok := buildDashboardLink((*resolverPtr)(app), ns, app); ok {
			links = append(links, dashLink)
		}
	}
	links = append(links, buildInsightsPanelDrilldowns(ns, app, "")...)
	return links
}

func formatCapsuleBrief(sum *IncidentCapsuleSummary, novelLogs []NovelLogSignature, snaps []ResourceSnapshot, _ time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] %s (%s) — %d records (%d pre / %d post)",
		strings.ToUpper(sum.Severity.String()), sum.Title, sum.Entity.FocusKey(),
		sum.RecordCount, sum.PreTriggerCount, sum.PostTriggerCount)
	if len(sum.SuspectChanges) > 0 {
		top := sum.SuspectChanges[0]
		fmt.Fprintf(&b, " | Top change (%.0f%%): %s %.0fs prior (%s)",
			top.Confidence*100, top.Kind, top.LeadSeconds, truncateText(top.Summary, 72))
	}
	if len(novelLogs) > 0 {
		fmt.Fprintf(&b, " | Novel error: %s (×%d)", truncateText(novelLogs[0].Sample, 72), novelLogs[0].Count)
	}
	if len(snaps) > 0 {
		fmt.Fprintf(&b, " | %d live K8s snapshots", len(snaps))
	}
	if sum.ContagionID != "" {
		fmt.Fprintf(&b, " | Contagion: %s", sum.ContagionID)
	}
	return b.String()
}
