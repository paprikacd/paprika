package stream

import (
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// routineK8sNormalReasons lists high-volume Normal Kubernetes Event reasons that
// can flood multi-cluster horizons on healthy clusters. The SubscriptionManager
// suppresses them at informer ingress unless a live subscriber explicitly matches
// them or the target entity is Hot/Pinned.
var routineK8sNormalReasons = map[string]bool{
	"scheduled":            true,
	"pulling":              true,
	"pulled":               true,
	"created":              true,
	"started":              true,
	"successfulcreate":     true,
	"successfuldelete":     true,
	"scalingreplicaset":    true,
	"ensuringloadbalancer": true,
	"ensuredloadbalancer":  true,
	"nopods":               true,
	"completed":            true,
	"sawcompletedjob":      true,
	"sandboxchanged":       true,
	"killing":              true,
}

// SubscriberStats reports live per-subscription delivery and backpressure metrics.
type SubscriberStats struct {
	ID         string
	Delivered  uint64
	Dropped    uint64
	Overflowed bool
	CreatedAt  time.Time
}

// ScopedKindTarget describes a CRD or Kubernetes resource kind actively filtered
// by one or more live stream subscriptions, along with optional apiVersion and
// cluster narrowing so K8sStreamer attaches informers strictly where needed.
type ScopedKindTarget struct {
	Kind       string
	APIVersion string
	APIGroup   string
	Clusters   []string
}

// SubscriptionDemand summarizes the live union of all active subscriber filters
// so the Query Horizon, K8sStreamer, and AttentionController can focus resources
// on actively watched clusters, namespaces, applications, and CRDs/kinds.
type SubscriptionDemand struct {
	ActiveCount            int
	ScopedClusters         map[string]bool
	ScopedNamespace        map[string]bool
	ScopedApps             map[string]bool
	ScopedKinds            map[string]bool
	ScopedAPIVersions      map[string]bool
	ScopedKindTargets      []ScopedKindTarget
	allScopedHaveCluster   bool
	allScopedHaveNamespace bool
}

type managedSubscriber struct {
	id         string
	query      atomic.Pointer[CompiledQuery]
	sendMu     sync.RWMutex // guards close vs non-blocking send for THIS subscriber only
	records    chan Record
	anomalies  chan AnomalyEvent
	overflow   chan struct{}
	createdAt  time.Time
	delivered  atomic.Uint64
	dropped    atomic.Uint64
	overflowed atomic.Bool
	closed     atomic.Bool
}

func (s *managedSubscriber) closeChannels() {
	s.sendMu.Lock()
	if !s.closed.Swap(true) {
		close(s.records)
		close(s.anomalies)
	}
	s.sendMu.Unlock()
}

func (s *managedSubscriber) compiled() *CompiledQuery {
	return s.query.Load()
}

func (s *managedSubscriber) stats() SubscriberStats {
	return SubscriberStats{
		ID:         s.id,
		Delivered:  s.delivered.Load(),
		Dropped:    s.dropped.Load(),
		Overflowed: s.overflowed.Load(),
		CreatedAt:  s.createdAt,
	}
}

// SubscriptionManager coordinates active stream subscriptions using a lock-free
// read path (`sync.Map` + copy-on-write `atomic.Pointer` subscriber snapshot &
// demand snapshot) so FanOut, ShouldAdmitK8sEvent, and HasActiveInterest never
// contend on mutexes under heavy multi-cluster ingestion.
type SubscriptionManager struct {
	writeMu sync.Mutex // serializes only rare subscribe/unsubscribe/update mutations
	subs    sync.Map   // *managedSubscriber -> struct{}

	activeSnap      atomic.Pointer[[]*managedSubscriber]
	demandSnap      atomic.Pointer[SubscriptionDemand]
	activeCount     atomic.Int64
	hasScopedSubs   atomic.Bool
	nextID          atomic.Uint64
	filteredIngress atomic.Uint64
	bufSize         int
	nowFn           func() time.Time
	onDemandList    atomic.Pointer[[]func(*SubscriptionDemand)]
}

// NewSubscriptionManager creates a manager with the given per-subscriber buffer size.
func NewSubscriptionManager(bufSize int, nowFn func() time.Time) *SubscriptionManager {
	if bufSize <= 0 {
		bufSize = 256
	}
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	m := &SubscriptionManager{
		bufSize: bufSize,
		nowFn:   nowFn,
	}
	emptySlice := make([]*managedSubscriber, 0)
	m.activeSnap.Store(&emptySlice)
	m.demandSnap.Store(&SubscriptionDemand{
		ScopedClusters:    make(map[string]bool),
		ScopedNamespace:   make(map[string]bool),
		ScopedApps:        make(map[string]bool),
		ScopedKinds:       make(map[string]bool),
		ScopedAPIVersions: make(map[string]bool),
	})
	return m
}

// SetDemandCallback installs a single hook notified whenever active subscription
// scopes change (replacing previously installed hooks).
func (m *SubscriptionManager) SetDemandCallback(fn func(*SubscriptionDemand)) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	if fn == nil {
		m.onDemandList.Store(nil)
		return
	}
	cbs := []func(*SubscriptionDemand){fn}
	m.onDemandList.Store(&cbs)
}

// AddDemandCallback appends an additional hook notified whenever active
// subscription scopes change (used by K8sStreamer alongside AttentionController).
func (m *SubscriptionManager) AddDemandCallback(fn func(*SubscriptionDemand)) {
	if fn == nil {
		return
	}
	m.writeMu.Lock()
	var next []func(*SubscriptionDemand)
	if cur := m.onDemandList.Load(); cur != nil {
		next = append(next, (*cur)...)
	}
	next = append(next, fn)
	m.onDemandList.Store(&next)
	m.writeMu.Unlock()
}

func (m *SubscriptionManager) register(q *CompiledQuery) *managedSubscriber {
	if q == nil {
		q = CompileFilter(nil)
	}
	sub := &managedSubscriber{
		id:        "sub-" + strconv.FormatUint(m.nextID.Add(1), 10),
		records:   make(chan Record, m.bufSize),
		anomalies: make(chan AnomalyEvent, 64),
		overflow:  make(chan struct{}, 1),
		createdAt: m.nowFn(),
	}
	sub.query.Store(q)

	m.writeMu.Lock()
	m.subs.Store(sub, struct{}{})
	demand := m.rebuildSnapshotsLocked()
	m.writeMu.Unlock()

	m.notifyDemand(&demand)
	return sub
}

func (m *SubscriptionManager) unregister(sub *managedSubscriber) {
	if sub == nil {
		return
	}
	m.writeMu.Lock()
	_, loaded := m.subs.LoadAndDelete(sub)
	var demand SubscriptionDemand
	if loaded {
		demand = m.rebuildSnapshotsLocked()
	}
	m.writeMu.Unlock()

	if loaded {
		sub.closeChannels()
		m.notifyDemand(&demand)
	}
}

func (m *SubscriptionManager) updateFilter(sub *managedSubscriber, f *Filter) {
	if sub == nil {
		return
	}
	sub.query.Store(CompileFilter(f))
	m.writeMu.Lock()
	demand := m.rebuildSnapshotsLocked()
	m.writeMu.Unlock()
	m.notifyDemand(&demand)
}

// CloseAll closes all active subscriptions and empties the registry.
func (m *SubscriptionManager) CloseAll() {
	m.writeMu.Lock()
	var toClose []*managedSubscriber
	m.subs.Range(func(k, _ any) bool {
		if sub, ok := k.(*managedSubscriber); ok {
			toClose = append(toClose, sub)
			m.subs.Delete(sub)
		}
		return true
	})
	_ = m.rebuildSnapshotsLocked()
	m.writeMu.Unlock()

	for _, sub := range toClose {
		sub.closeChannels()
	}
}

// Count returns the number of active subscriptions (lock-free).
func (m *SubscriptionManager) Count() int {
	return int(m.activeCount.Load())
}

// FilteredIngressCount returns the total number of noisy routine Kubernetes
// events suppressed at ingress by the query horizon / subscription filter.
func (m *SubscriptionManager) FilteredIngressCount() uint64 {
	return m.filteredIngress.Load()
}

// Stats returns per-subscriber delivery and backpressure metrics (lock-free).
func (m *SubscriptionManager) Stats() []SubscriberStats {
	subs := m.snapshot()
	out := make([]SubscriberStats, 0, len(subs))
	for _, sub := range subs {
		out = append(out, sub.stats())
	}
	return out
}

// Demand returns a lock-free snapshot of active scoped subscription demand.
func (m *SubscriptionManager) Demand() SubscriptionDemand {
	if ptr := m.demandSnap.Load(); ptr != nil {
		return *ptr
	}
	return SubscriptionDemand{}
}

// ShouldAdmitK8sEvent decides whether an incoming Kubernetes Event should enter
// the Query Horizon or be suppressed at informer ingress (lock-free).
func (m *SubscriptionManager) ShouldAdmitK8sEvent(
	cluster, ns, app, kind, reason string,
	sev Severity,
	isHotOrPinned bool,
) bool {
	if sev >= SeverityWarning || isHotOrPinned {
		return true
	}
	if !inLowerSet(routineK8sNormalReasons, reason) {
		return true
	}
	for _, sub := range m.snapshot() {
		if sub.compiled().MatchesK8sIngress(cluster, ns, app, kind, reason, sev) {
			return true
		}
	}
	m.filteredIngress.Add(1)
	return false
}

// HasActiveInterest reports whether at least one active scoped subscription
// matches rec (lock-free, with O(1) fast-reject when no scoped subscriptions
// exist or when all scoped subscribers target other clusters or namespaces).
func (m *SubscriptionManager) HasActiveInterest(rec *Record, now time.Time) bool {
	if !m.hasScopedSubs.Load() || rec == nil {
		return false
	}
	if !m.demandMatchesScope(rec.Entity.Cluster, rec.Entity.Namespace) {
		return false
	}
	for _, sub := range m.snapshot() {
		q := sub.compiled()
		if !q.IsUnscoped() && q.MatchesRecord(rec, now) {
			return true
		}
	}
	return false
}

// HasActiveScopeMatch reports whether any active scoped subscription matches
// the entity's cluster/namespace/application/kind without allocating a Record.
func (m *SubscriptionManager) HasActiveScopeMatch(entity *EntityKey) bool {
	if !m.hasScopedSubs.Load() || entity == nil {
		return false
	}
	if !m.demandMatchesScope(entity.Cluster, entity.Namespace) {
		return false
	}
	for _, sub := range m.snapshot() {
		q := sub.compiled()
		if !q.IsUnscoped() && q.matchesEntity(entity) {
			return true
		}
	}
	return false
}

func (m *SubscriptionManager) demandMatchesScope(cluster, namespace string) bool {
	demand := m.demandSnap.Load()
	if demand == nil {
		return true
	}
	if demand.allScopedHaveCluster && !inLowerSet(demand.ScopedClusters, canonicalCluster(cluster)) {
		return false
	}
	if demand.allScopedHaveNamespace && !inLowerSet(demand.ScopedNamespace, namespace) {
		return false
	}
	return true
}

// FanOut delivers rec, optional derived anomaly record, and optional anomaly
// event to every matching subscription without acquiring any global lock.
func (m *SubscriptionManager) FanOut(rec, derived *Record, anom *AnomalyEvent, now time.Time) uint64 {
	var dropped uint64
	for _, sub := range m.snapshot() {
		dropped += deliverToManagedSub(sub, rec, derived, anom, now)
	}
	return dropped
}

// BroadcastAnomaly sends an updated anomaly (e.g., Ack/Resolve) to all matching
// subscribers without blocking or global locking.
func (m *SubscriptionManager) BroadcastAnomaly(ev *AnomalyEvent) {
	if ev == nil {
		return
	}
	for _, sub := range m.snapshot() {
		if sub.compiled().MatchesAnomaly(ev) {
			trySendAnomaly(sub, ev)
		}
	}
}

func (m *SubscriptionManager) snapshot() []*managedSubscriber {
	if ptr := m.activeSnap.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

func (m *SubscriptionManager) rebuildSnapshotsLocked() SubscriptionDemand {
	var list []*managedSubscriber
	demand := newEmptySubscriptionDemand()
	scopedCount := 0
	m.subs.Range(func(k, _ any) bool {
		sub, ok := k.(*managedSubscriber)
		if !ok || sub.closed.Load() {
			return true
		}
		list = append(list, sub)
		if mergeQueryIntoDemand(&demand, sub.compiled()) {
			scopedCount++
		}
		return true
	})
	if scopedCount == 0 {
		demand.allScopedHaveCluster = false
		demand.allScopedHaveNamespace = false
	}
	demand.ActiveCount = len(list)
	m.hasScopedSubs.Store(scopedCount > 0)
	m.activeCount.Store(int64(len(list)))
	m.activeSnap.Store(&list)
	m.demandSnap.Store(&demand)
	return demand
}

func newEmptySubscriptionDemand() SubscriptionDemand {
	return SubscriptionDemand{
		ScopedClusters:         make(map[string]bool),
		ScopedNamespace:        make(map[string]bool),
		ScopedApps:             make(map[string]bool),
		ScopedKinds:            make(map[string]bool),
		ScopedAPIVersions:      make(map[string]bool),
		allScopedHaveCluster:   true,
		allScopedHaveNamespace: true,
	}
}

func mergeQueryIntoDemand(demand *SubscriptionDemand, q *CompiledQuery) bool {
	scoped := !q.IsUnscoped()
	if scoped {
		if len(q.Clusters) == 0 {
			demand.allScopedHaveCluster = false
		}
		if len(q.Namespaces) == 0 {
			demand.allScopedHaveNamespace = false
		}
	}
	copyKeysIntoSet(demand.ScopedClusters, q.Clusters)
	copyKeysIntoSet(demand.ScopedNamespace, q.Namespaces)
	copyKeysIntoSet(demand.ScopedApps, q.Applications)
	copyKeysIntoSet(demand.ScopedKinds, q.Kinds)
	copyKeysIntoSet(demand.ScopedAPIVersions, q.APIVersions)
	demand.ScopedKindTargets = appendScopedKindTargets(demand.ScopedKindTargets, q)
	return scoped
}

func copyKeysIntoSet(dst, src map[string]bool) {
	for k := range src {
		dst[k] = true
	}
}

func appendScopedKindTargets(out []ScopedKindTarget, q *CompiledQuery) []ScopedKindTarget {
	if !queryHasKindOrAPIFilter(q) {
		return out
	}
	clusters := mapKeysSlice(q.Clusters)
	if len(q.Kinds) > 0 {
		apiVer := singleSetKey(q.APIVersions)
		apiGrp := singleSetKey(q.APIGroups)
		for k := range q.Kinds {
			out = append(out, ScopedKindTarget{Kind: k, APIVersion: apiVer, APIGroup: apiGrp, Clusters: clusters})
		}
		return out
	}
	for av := range q.APIVersions {
		out = append(out, ScopedKindTarget{APIVersion: av, Clusters: clusters})
	}
	for grp := range q.APIGroups {
		out = append(out, ScopedKindTarget{APIGroup: grp, Clusters: clusters})
	}
	return out
}

func queryHasKindOrAPIFilter(q *CompiledQuery) bool {
	return q != nil && (len(q.Kinds) > 0 || len(q.APIVersions) > 0 || len(q.APIGroups) > 0)
}

func mapKeysSlice(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func (m *SubscriptionManager) notifyDemand(demand *SubscriptionDemand) {
	if listPtr := m.onDemandList.Load(); listPtr != nil {
		for _, cb := range *listPtr {
			if cb != nil {
				cb(demand)
			}
		}
	}
}

func deliverToManagedSub(sub *managedSubscriber, rec, derived *Record, anom *AnomalyEvent, now time.Time) uint64 {
	q := sub.compiled()
	dropped := sendIfQueryMatches(sub, q, rec, now) + sendIfQueryMatches(sub, q, derived, now)
	if anom != nil && q.MatchesAnomaly(anom) {
		trySendAnomaly(sub, anom)
	}
	return dropped
}

func sendIfQueryMatches(sub *managedSubscriber, q *CompiledQuery, rec *Record, now time.Time) uint64 {
	if rec == nil || !q.MatchesRecord(rec, now) {
		return 0
	}
	if !trySendRecord(sub, rec) {
		return 1
	}
	return 0
}

func trySendRecord(sub *managedSubscriber, rec *Record) bool {
	sub.sendMu.RLock()
	defer sub.sendMu.RUnlock()
	if sub.closed.Load() {
		return true
	}
	select {
	case sub.records <- rec.Clone():
		sub.delivered.Add(1)
		return true
	default:
		sub.dropped.Add(1)
		sub.overflowed.Store(true)
		signalManagedOverflow(sub)
		return false
	}
}

func trySendAnomaly(sub *managedSubscriber, ev *AnomalyEvent) {
	sub.sendMu.RLock()
	defer sub.sendMu.RUnlock()
	if sub.closed.Load() {
		return
	}
	select {
	case sub.anomalies <- ev.Clone():
		sub.delivered.Add(1)
	default:
		sub.dropped.Add(1)
		sub.overflowed.Store(true)
		signalManagedOverflow(sub)
	}
}

func signalManagedOverflow(sub *managedSubscriber) {
	select {
	case sub.overflow <- struct{}{}:
	default:
	}
}
