package stream

import (
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const (
	hotPromoteThreshold  = 25.0
	hotDemoteThreshold   = 12.0
	warmPromoteThreshold = 6.0
	warmDemoteThreshold  = 3.0
	attentionShardCount  = 32
	attentionShardMask   = attentionShardCount - 1
)

type entityState struct {
	score           float64
	tier            FocusTier
	pinned          bool
	capturePins     int
	evicted         bool
	activeLogTails  int
	crdFullPromoted bool
	anomalyCount    int
	lastActivity    time.Time
	lastDecayAt     time.Time
	topReason       string
}

func (s *entityState) hasCapturePin() bool {
	return s.capturePins > 0
}

type trackedEntity struct {
	scope       entityScopeKey
	key         string
	cluster     string
	namespace   string
	application string

	// mu guards rare per-entity mutations; hot readers load state atomically.
	mu    sync.Mutex
	state atomic.Pointer[entityState]
}

type attentionShard struct {
	mu    sync.RWMutex
	items map[entityScopeKey]*trackedEntity
	_     [40]byte // pad to avoid cross-core false sharing
}

func (e *trackedEntity) loadState() entityState {
	if ptr := e.state.Load(); ptr != nil {
		return *ptr
	}
	return entityState{tier: FocusCool}
}

// AttentionPlan is the bounded streaming budget plan emitted by the Attention
// Controller to dynamically steer Kubernetes watchers, CRD full-object
// promotions, pod log tailers, and telemetry poll cadences toward hotspots.
type AttentionPlan struct {
	Targets           []FocusTarget
	LogTailTargets    []FocusTarget
	CRDFullPromotions []FocusTarget
	HotCount          int
	WarmCount         int
}

// AttentionController dynamically scores clusters, namespaces, and applications
// by live signal velocity with exponential half-life decay and hysteresis.
//
// It stores entities in a 32-shard typed map keyed by allocation-free
// `entityScopeKey` structs with per-entity `atomic.Pointer` state snapshots so
// hot reads (`EntityTier`, `IsHotOrPinned`, `TelemetryCadence`) execute with
// zero heap allocations and minimal lock contention.
type AttentionController struct {
	cfg         Config
	shards      [attentionShardCount]attentionShard
	probation   *ShardedLRU[entityScopeKey, float64]
	entityCount atomic.Int64
	hotCount    atomic.Int64 // upper-bound live count of Hot or Pinned entities for O(1) cold-cluster fast path
	evictMu     sync.Mutex

	updates   chan struct{}
	listeners sync.Map // chan struct{} -> struct{}
}

// NewAttentionController creates a bounded activity-scoring attention controller
// with a probation LRU that absorbs high-cardinality cold noise across large
// multi-cluster fleets without thrashing Warm/Hot entity tracking.
func NewAttentionController(cfg *Config) *AttentionController {
	c := normalizeConfig(cfg)
	probMax := max(c.MaxTrackedEntities*4, 2048)
	ac := &AttentionController{
		cfg: c,
		probation: NewShardedLRU[entityScopeKey, float64](LRUOptions[entityScopeKey, float64]{
			Shards:     32,
			MaxEntries: probMax,
			MaxBytes:   int64(probMax) * 128,
			TTL:        2 * time.Minute,
			HashFn:     hashEntityScopeKey,
			Now:        c.Now,
		}),
		updates: make(chan struct{}, 1),
	}
	perShardCap := max(c.MaxTrackedEntities/attentionShardCount, 8)
	for i := range ac.shards {
		ac.shards[i].items = make(map[entityScopeKey]*trackedEntity, perShardCap)
	}
	return ac
}

func (a *AttentionController) loadEntity(scope entityScopeKey) (*trackedEntity, bool) {
	sh := &a.shards[hashEntityScopeKey(scope)&attentionShardMask]
	sh.mu.RLock()
	e, ok := sh.items[scope]
	sh.mu.RUnlock()
	return e, ok
}

func (a *AttentionController) forEachEntity(fn func(*trackedEntity) bool) {
	for i := range a.shards {
		sh := &a.shards[i]
		sh.mu.RLock()
		n := len(sh.items)
		if n == 0 {
			sh.mu.RUnlock()
			continue
		}
		batch := make([]*trackedEntity, 0, n)
		for _, e := range sh.items {
			batch = append(batch, e)
		}
		sh.mu.RUnlock()
		for _, e := range batch {
			if !fn(e) {
				return
			}
		}
	}
}

// PurgeExpired proactively reclaims expired probation LRU entries.
func (a *AttentionController) PurgeExpired() int {
	if a == nil || a.probation == nil {
		return 0
	}
	return a.probation.PurgeExpired()
}

// Updates returns a coalesced notification channel triggered whenever focus
// tiers, pins, or top activity allocations change. Multi-consumer callers
// should prefer SubscribeUpdates so each listener gets its own wakeup signal.
func (a *AttentionController) Updates() <-chan struct{} {
	return a.updates
}

// SubscribeUpdates registers an independent coalesced wakeup channel that
// receives every attention tier or pin change without competing with other
// consumers (e.g. multiple K8sStreamer clusters and PodLogTailer).
func (a *AttentionController) SubscribeUpdates() (updates <-chan struct{}, unsubscribe func()) {
	ch := make(chan struct{}, 1)
	a.listeners.Store(ch, struct{}{})
	return ch, func() {
		a.listeners.Delete(ch)
	}
}

// Observe applies a weighted activity impulse for rec and updates tier state.
func (a *AttentionController) Observe(rec *Record) {
	now := rec.Timestamp
	if now.IsZero() {
		now = a.cfg.Now()
	}
	weight := signalWeight(rec)
	reason := truncateText(rec.Summary, 96)
	a.addImpulse(&rec.Entity, weight, reason, now, false)
}

// ObserveAnomaly boosts an entity strongly when a surfaced anomaly fires or escalates.
func (a *AttentionController) ObserveAnomaly(ev *AnomalyEvent) {
	now := ev.LastSeen
	if now.IsZero() {
		now = a.cfg.Now()
	}
	weight := 14.0
	switch ev.Severity {
	case SeverityCritical:
		weight = 48.0
	case SeverityError:
		weight = 36.0
	case SeverityWarning:
		weight = 14.0
	case SeverityInfo:
		weight = 8.0
	}
	a.addImpulse(&ev.Entity, weight, ev.Title, now, true)
}

// SetPin pins or unpins a cluster/namespace/application so operators can steer
// live pod log tailing and full CRD inspection to a target immediately.
func (a *AttentionController) SetPin(cluster, namespace, application string, pinned bool) FocusTarget {
	now := a.cfg.Now()
	entity := EntityKey{Cluster: cluster, Namespace: namespace, Application: application}
	e := a.getOrCreate(makeEntityScopeKey(&entity), now)

	e.mu.Lock()
	st := e.loadState()
	st.pinned = pinned
	if pinned {
		st.tier = FocusPinned
		if st.score < hotPromoteThreshold {
			st.score = hotPromoteThreshold
		}
		if st.topReason == "" {
			st.topReason = "Pinned by operator"
		}
	} else if st.hasCapturePin() {
		st.tier = FocusHot
	} else {
		st.tier = evaluateTier(st.score, FocusCool)
	}
	st.lastActivity = now
	a.storeStateLocked(e, &st)
	target := toFocusTarget(e, &st)
	e.mu.Unlock()

	a.signalUpdate()
	return target
}

// AcquireCapturePin elevates an entity to FocusHot (without overriding explicit
// operator FocusPinned rank) on behalf of an active Flight Recorder capture so
// PodLogTailer, Tier-2 CRD reads, and 5s telemetry engage immediately.
func (a *AttentionController) AcquireCapturePin(cluster, namespace, application string) {
	now := a.cfg.Now()
	entity := EntityKey{Cluster: cluster, Namespace: namespace, Application: application}
	e := a.getOrCreate(makeEntityScopeKey(&entity), now)

	e.mu.Lock()
	st := e.loadState()
	st.capturePins++
	if !st.pinned {
		st.tier = FocusHot
	}
	if st.score < hotPromoteThreshold {
		st.score = hotPromoteThreshold
	}
	if st.topReason == "" {
		st.topReason = "Active Flight Recorder capture"
	}
	st.lastActivity = now
	changed := a.storeStateLocked(e, &st)
	e.mu.Unlock()

	if changed {
		a.signalUpdate()
	}
}

// ReleaseCapturePin decrements the temporary Flight Recorder capture pin count
// and restores score-based tier evaluation once no capture or operator pin remains.
func (a *AttentionController) ReleaseCapturePin(cluster, namespace, application string) {
	entity := EntityKey{Cluster: cluster, Namespace: namespace, Application: application}
	e, ok := a.loadEntity(makeEntityScopeKey(&entity))
	if !ok || e == nil {
		return
	}
	now := a.cfg.Now()
	e.mu.Lock()
	st := e.loadState()
	if st.capturePins > 0 {
		st.capturePins--
	}
	decayState(&st, now, a.cfg.HalfLife)
	switch {
	case st.pinned:
		st.tier = FocusPinned
	case st.hasCapturePin():
		st.tier = FocusHot
	default:
		st.tier = evaluateTier(st.score, FocusCool)
	}
	changed := a.storeStateLocked(e, &st)
	e.mu.Unlock()

	if changed {
		a.signalUpdate()
	}
}

// SetRuntimeAllocations records how many active pod log tails and CRD full
// promotions are currently bound to each focus key. Passing a nil map preserves
// the existing allocation for that dimension.
func (a *AttentionController) SetRuntimeAllocations(logTails map[string]int, crdPromoted map[string]bool) {
	a.forEachEntity(func(e *trackedEntity) bool {
		key := e.key
		e.mu.Lock()
		st := e.loadState()
		changed := false
		if logTails != nil && st.activeLogTails != logTails[key] {
			st.activeLogTails = logTails[key]
			changed = true
		}
		if crdPromoted != nil && st.crdFullPromoted != crdPromoted[key] {
			st.crdFullPromoted = crdPromoted[key]
			changed = true
		}
		if changed {
			e.state.Store(&st)
		}
		e.mu.Unlock()
		return true
	})
}

// SetEntityAnomalyCount updates the active anomaly count for a single focusKey
// in O(1) without scanning all tracked entities.
func (a *AttentionController) SetEntityAnomalyCount(focusKey string, count int) {
	e, ok := a.loadEntity(parseFocusKeyScope(focusKey))
	if !ok || e == nil || e.loadState().anomalyCount == count {
		return
	}
	e.mu.Lock()
	st := e.loadState()
	if st.anomalyCount != count {
		st.anomalyCount = count
		e.state.Store(&st)
	}
	e.mu.Unlock()
}

// SetAnomalyCounts updates active anomaly counts per focus key.
func (a *AttentionController) SetAnomalyCounts(counts map[string]int) {
	a.forEachEntity(func(e *trackedEntity) bool {
		want := counts[e.key]
		if e.loadState().anomalyCount == want {
			return true
		}
		e.mu.Lock()
		st := e.loadState()
		if st.anomalyCount != want {
			st.anomalyCount = want
			e.state.Store(&st)
		}
		e.mu.Unlock()
		return true
	})
}

// IsHotOrPinned reports whether entity currently sits in the Hot or Pinned
// attention tier (zero-allocation fast path when no entities are Hot or Pinned).
func (a *AttentionController) IsHotOrPinned(entity *EntityKey) bool {
	tier, pinned := a.EntityTier(entity)
	return pinned || tier >= FocusHot
}

// EntityTier returns the entity's live decayed FocusTier and pinned flag
// with zero heap allocations.
func (a *AttentionController) EntityTier(entity *EntityKey) (tier FocusTier, pinned bool) {
	if entity == nil || a.hotCount.Load() <= 0 {
		return FocusCool, false
	}
	e, ok := a.loadEntity(makeEntityScopeKey(entity))
	if !ok || e == nil {
		return FocusCool, false
	}
	st := e.loadState()
	if st.pinned {
		return FocusPinned, true
	}
	if st.hasCapturePin() {
		return FocusHot, false
	}
	decayed := decayScore(st.score, a.cfg.Now().Sub(st.lastDecayAt), a.cfg.HalfLife)
	return evaluateTier(decayed, st.tier), false
}

// ObserveSubscriptionDemand gives a mild attention boost to entities explicitly
// targeted by active scoped operator subscriptions so pod log tailers and
// Tier-2 CRD promotions engage when an operator narrows into a target.
func (a *AttentionController) ObserveSubscriptionDemand(demand *SubscriptionDemand) {
	if demand == nil || (len(demand.ScopedApps) == 0 && len(demand.ScopedNamespace) == 0) {
		return
	}
	now := a.cfg.Now()
	changed := false

	a.forEachEntity(func(e *trackedEntity) bool {
		if !entityMatchesDemand(e, demand) {
			return true
		}
		e.mu.Lock()
		st := e.loadState()
		decayState(&st, now, a.cfg.HalfLife)
		if st.score < warmPromoteThreshold {
			st.score = warmPromoteThreshold
		}
		if !st.pinned && !st.hasCapturePin() {
			st.tier = evaluateTier(st.score, st.tier)
		}
		if a.storeStateLocked(e, &st) {
			changed = true
		}
		e.mu.Unlock()
		return true
	})

	if changed {
		a.signalUpdate()
	}
}

func entityMatchesDemand(e *trackedEntity, demand *SubscriptionDemand) bool {
	if len(demand.ScopedClusters) > 0 && !inLowerSet(demand.ScopedClusters, e.cluster) {
		return false
	}
	if len(demand.ScopedNamespace) > 0 && !inLowerSet(demand.ScopedNamespace, e.namespace) {
		return false
	}
	if len(demand.ScopedApps) > 0 && !inLowerSet(demand.ScopedApps, e.application) {
		return false
	}
	return true
}

// TelemetryCadence returns the adaptive polling interval for an entity based on
// its live attention tier without heap allocations.
func (a *AttentionController) TelemetryCadence(entity *EntityKey) time.Duration {
	if entity == nil {
		return 60 * time.Second
	}
	e, ok := a.loadEntity(makeEntityScopeKey(entity))
	if !ok || e == nil {
		return 60 * time.Second
	}
	st := e.loadState()
	tier := st.tier
	if !st.pinned && !st.hasCapturePin() {
		decayed := decayScore(st.score, a.cfg.Now().Sub(st.lastDecayAt), a.cfg.HalfLife)
		tier = evaluateTier(decayed, st.tier)
	}
	switch tier {
	case FocusPinned, FocusHot:
		return 5 * time.Second
	case FocusWarm:
		return 20 * time.Second
	case FocusCool:
		return 60 * time.Second
	default:
		return 60 * time.Second
	}
}

// Plan decays all tracked entities to now, ranks them by priority, and computes
// the bounded log-tail and CRD-promotion sets.
func (a *AttentionController) Plan(now time.Time) AttentionPlan {
	if now.IsZero() {
		now = a.cfg.Now()
	}
	targets, hotCount, warmCount := a.decayAndCollect(now)
	sortFocusTargets(targets)
	logTails, crdPromos := a.allocateBudgets(targets)

	return AttentionPlan{
		Targets:           targets,
		LogTailTargets:    logTails,
		CRDFullPromotions: crdPromos,
		HotCount:          hotCount,
		WarmCount:         warmCount,
	}
}

func (a *AttentionController) decayAndCollect(now time.Time) (targets []FocusTarget, hotCount, warmCount int) {
	targets = make([]FocusTarget, 0, max(int(a.entityCount.Load()), 8))
	a.forEachEntity(func(e *trackedEntity) bool {
		e.mu.Lock()
		st := e.loadState()
		decayState(&st, now, a.cfg.HalfLife)
		if st.pinned {
			st.tier = FocusPinned
		} else if st.hasCapturePin() {
			st.tier = FocusHot
		} else {
			st.tier = evaluateTier(st.score, st.tier)
		}
		a.storeStateLocked(e, &st)
		target := toFocusTarget(e, &st)
		e.mu.Unlock()

		switch target.Tier {
		case FocusHot, FocusPinned:
			hotCount++
		case FocusWarm:
			warmCount++
		case FocusCool:
		}
		targets = append(targets, target)
		return true
	})
	return targets, hotCount, warmCount
}

func (a *AttentionController) allocateBudgets(targets []FocusTarget) (logTails, crdPromos []FocusTarget) {
	logTails = make([]FocusTarget, 0, min(a.cfg.MaxLogTails, len(targets)))
	crdPromos = make([]FocusTarget, 0, min(a.cfg.MaxCRDFullPromotions, len(targets)))
	for i := range targets {
		if targets[i].Tier < FocusHot {
			continue
		}
		if len(logTails) < a.cfg.MaxLogTails {
			logTails = append(logTails, targets[i])
		}
		if len(crdPromos) < a.cfg.MaxCRDFullPromotions {
			crdPromos = append(crdPromos, targets[i])
		}
	}
	return logTails, crdPromos
}

func sortFocusTargets(targets []FocusTarget) {
	sort.Slice(targets, func(i, j int) bool {
		if targets[i].Pinned != targets[j].Pinned {
			return targets[i].Pinned
		}
		if targets[i].Tier != targets[j].Tier {
			return targets[i].Tier > targets[j].Tier
		}
		if math.Abs(targets[i].Score-targets[j].Score) > 0.05 {
			return targets[i].Score > targets[j].Score
		}
		return targets[i].Key < targets[j].Key
	})
}

func (a *AttentionController) addImpulse(entity *EntityKey, weight float64, reason string, now time.Time, forceReason bool) {
	scope := makeEntityScopeKey(entity)
	weight, admit := a.admitOrProbate(scope, weight, forceReason)
	if !admit {
		return
	}

	e := a.getOrCreate(scope, now)

	e.mu.Lock()
	st := e.loadState()
	decayState(&st, now, a.cfg.HalfLife)
	st.score = math.Min(100.0, st.score+weight)
	st.lastActivity = now
	if reason != "" && (forceReason || weight >= 12.0 || st.topReason == "") {
		st.topReason = reason
	}
	if st.pinned {
		st.tier = FocusPinned
	} else if st.hasCapturePin() {
		st.tier = FocusHot
	} else {
		st.tier = evaluateTier(st.score, st.tier)
	}
	tierChanged := a.storeStateLocked(e, &st)
	e.mu.Unlock()

	if int(a.entityCount.Load()) > a.cfg.MaxTrackedEntities {
		a.evictOverflow()
	}
	if tierChanged {
		a.signalUpdate()
	}
}

// admitOrProbate absorbs low-weight cold noise in the bounded probation LRU
// when tracking is at capacity across large multi-cluster fleets.
func (a *AttentionController) admitOrProbate(scope entityScopeKey, weight float64, forceReason bool) (float64, bool) {
	if forceReason || weight >= warmPromoteThreshold || int(a.entityCount.Load()) < a.cfg.MaxTrackedEntities {
		return weight, true
	}
	if _, exists := a.loadEntity(scope); exists {
		return weight, true
	}
	return a.accumulateProbation(scope, weight)
}

func (a *AttentionController) accumulateProbation(scope entityScopeKey, weight float64) (float64, bool) {
	prev, _ := a.probation.Get(scope)
	next := prev + weight
	if next >= warmPromoteThreshold {
		a.probation.Delete(scope)
		return next, true
	}
	a.probation.Put(scope, next, int64(len(scope.cluster)+len(scope.namespace)+len(scope.app)+48))
	return next, false
}

func (a *AttentionController) getOrCreate(scope entityScopeKey, now time.Time) *trackedEntity {
	sh := &a.shards[hashEntityScopeKey(scope)&attentionShardMask]
	sh.mu.RLock()
	if e, ok := sh.items[scope]; ok {
		sh.mu.RUnlock()
		return e
	}
	sh.mu.RUnlock()

	internedScope := entityScopeKey{
		cluster:   internString(scope.cluster),
		namespace: internString(scope.namespace),
		app:       internString(scope.app),
	}
	fresh := &trackedEntity{
		scope:       internedScope,
		key:         internString(internedScope.String()),
		cluster:     internedScope.cluster,
		namespace:   internedScope.namespace,
		application: internedScope.app,
	}
	initSt := entityState{
		tier:         FocusCool,
		lastActivity: now,
		lastDecayAt:  now,
	}
	fresh.state.Store(&initSt)

	sh.mu.Lock()
	if existing, ok := sh.items[internedScope]; ok {
		sh.mu.Unlock()
		return existing
	}
	sh.items[internedScope] = fresh
	sh.mu.Unlock()
	a.entityCount.Add(1)
	return fresh
}

func decayState(st *entityState, now time.Time, halfLife time.Duration) {
	if now.After(st.lastDecayAt) {
		st.score = decayScore(st.score, now.Sub(st.lastDecayAt), halfLife)
		st.lastDecayAt = now
	}
}

func (a *AttentionController) storeStateLocked(e *trackedEntity, next *entityState) bool {
	prev := e.loadState()
	wasHot := !prev.evicted && (prev.pinned || prev.hasCapturePin() || prev.tier >= FocusHot)
	nowHot := !next.evicted && (next.pinned || next.hasCapturePin() || next.tier >= FocusHot)
	if wasHot != nowHot {
		if nowHot {
			a.hotCount.Add(1)
		} else {
			a.hotCount.Add(-1)
		}
	}
	e.state.Store(next)
	return prev.tier != next.tier
}

type evictCandidate struct {
	scope entityScopeKey
	score float64
	ts    time.Time
}

func (a *AttentionController) evictOverflow() {
	a.evictMu.Lock()
	defer a.evictMu.Unlock()
	cur := int(a.entityCount.Load())
	if cur <= a.cfg.MaxTrackedEntities {
		return
	}
	// Batch hysteresis eviction: reclaim ~15% headroom in one scan instead of
	// running O(N) eviction on every subsequent entity admission.
	target := max(int(float64(a.cfg.MaxTrackedEntities)*0.85), 1)
	toEvict := max(cur-target, 1)
	candidates := a.collectColdestCandidates()
	for i := 0; i < len(candidates) && i < toEvict; i++ {
		scope := candidates[i].scope
		sh := &a.shards[hashEntityScopeKey(scope)&attentionShardMask]
		sh.mu.Lock()
		e, loaded := sh.items[scope]
		if loaded {
			delete(sh.items, scope)
		}
		sh.mu.Unlock()
		if loaded {
			a.entityCount.Add(-1)
			if e != nil {
				e.mu.Lock()
				st := e.loadState()
				st.evicted = true
				a.storeStateLocked(e, &st)
				e.mu.Unlock()
			}
		}
	}
}

func (a *AttentionController) collectColdestCandidates() []evictCandidate {
	now := a.cfg.Now()
	candidates := make([]evictCandidate, 0, max(int(a.entityCount.Load()), 16))
	a.forEachEntity(func(e *trackedEntity) bool {
		st := e.loadState()
		if st.pinned || st.hasCapturePin() {
			return true
		}
		score := decayScore(st.score, now.Sub(st.lastDecayAt), a.cfg.HalfLife)
		candidates = append(candidates, evictCandidate{scope: e.scope, score: score, ts: st.lastActivity})
		return true
	})
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score < candidates[j].score
		}
		return candidates[i].ts.Before(candidates[j].ts)
	})
	return candidates
}

func (a *AttentionController) signalUpdate() {
	select {
	case a.updates <- struct{}{}:
	default:
	}
	a.listeners.Range(func(k, _ any) bool {
		if ch, ok := k.(chan struct{}); ok {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
		return true
	})
}

func toFocusTarget(e *trackedEntity, st *entityState) FocusTarget {
	return FocusTarget{
		Key:             e.key,
		Cluster:         e.cluster,
		Namespace:       e.namespace,
		Application:     e.application,
		Score:           math.Round(st.score*10) / 10,
		Tier:            st.tier,
		Pinned:          st.pinned,
		ActiveLogTails:  st.activeLogTails,
		CRDFullPromoted: st.crdFullPromoted,
		AnomalyCount:    st.anomalyCount,
		LastActivity:    st.lastActivity,
		TopReason:       st.topReason,
	}
}

func decayScore(score float64, elapsed, halfLife time.Duration) float64 {
	if score <= 0 || elapsed <= 0 || halfLife <= 0 {
		return score
	}
	factor := math.Pow(0.5, elapsed.Seconds()/halfLife.Seconds())
	decayed := score * factor
	if decayed < 0.05 {
		return 0
	}
	return decayed
}

func evaluateTier(score float64, current FocusTier) FocusTier {
	if current == FocusPinned {
		return FocusPinned
	}
	if score >= hotPromoteThreshold || (current == FocusHot && score >= hotDemoteThreshold) {
		return FocusHot
	}
	if score >= warmPromoteThreshold || (current >= FocusWarm && score >= warmDemoteThreshold) {
		return FocusWarm
	}
	return FocusCool
}

func signalWeight(rec *Record) float64 {
	if rec.Signal == SignalAnomaly {
		return 28.0
	}
	switch rec.Severity {
	case SeverityCritical:
		return 34.0
	case SeverityError:
		return 18.0
	case SeverityWarning:
		return 9.0
	case SeverityInfo:
		if rec.Signal == SignalRollout {
			return 6.0
		}
		return 1.0
	default:
		return 1.0
	}
}
