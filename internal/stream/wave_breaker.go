package stream

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultWaveBreakerTTL = 2 * time.Hour
	maxTrackedWaveBreaker = 256
)

// WaveBreakerState describes whether a multi-cluster promotion wave circuit
// breaker is currently halting promotions or has been explicitly cleared.
type WaveBreakerState string

const (
	WaveBreakerTripped    WaveBreakerState = "tripped"
	WaveBreakerOverridden WaveBreakerState = "overridden"
)

// WaveBreaker halts multi-cluster promotion waves targeting healthy fleet
// clusters whenever a spreading cross-cluster contagion or a Rollout Guardian
// rollback verdict matches that application or fleet signature.
type WaveBreaker struct {
	ID                   string           `json:"id"`
	ScopeKey             string           `json:"scopeKey"`
	Namespace            string           `json:"namespace,omitempty"`
	Application          string           `json:"application,omitempty"`
	Pipeline             string           `json:"pipeline,omitempty"`
	State                WaveBreakerState `json:"state"`
	TriggerSource        string           `json:"triggerSource"` // contagion, rollout_guardian, manual
	Reason               string           `json:"reason"`
	ContagionID          string           `json:"contagionId,omitempty"`
	RolloutID            string           `json:"rolloutId,omitempty"`
	CapsuleID            string           `json:"capsuleId,omitempty"`
	AffectedClusters     []string         `json:"affectedClusters,omitempty"`
	ProtectedClusters    []string         `json:"protectedClusters,omitempty"`
	SpreadVelocityPerMin float64          `json:"spreadVelocityPerMin"`
	TrippedAt            time.Time        `json:"trippedAt"`
	UpdatedAt            time.Time        `json:"updatedAt"`
	ResetAt              time.Time        `json:"resetAt,omitempty"`
	ResetBy              string           `json:"resetBy,omitempty"`
	ResetReason          string           `json:"resetReason,omitempty"`
}

// Clone returns a deep copy of WaveBreaker.
func (b *WaveBreaker) Clone() WaveBreaker {
	out := *b
	if len(b.AffectedClusters) > 0 {
		out.AffectedClusters = append([]string(nil), b.AffectedClusters...)
	}
	if len(b.ProtectedClusters) > 0 {
		out.ProtectedClusters = append([]string(nil), b.ProtectedClusters...)
	}
	return out
}

// WaveBreakerManager tracks bounded fleet-wide multi-cluster promotion wave
// circuit breakers in a TTL ShardedLRU + index map with lock-free O(1)
// fast-path checking when no breakers are tripped.
type WaveBreakerManager struct {
	writeMu      sync.Mutex
	mu           sync.RWMutex
	nowFn        func() time.Time
	store        *ShardedLRU[string, *WaveBreaker]
	byID         map[string]string // breakerID -> scopeKey
	trippedCount atomic.Int64
}

// NewWaveBreakerManager creates a strictly bounded fleet wave circuit-breaker manager.
func NewWaveBreakerManager(ttl time.Duration, nowFn func() time.Time) *WaveBreakerManager {
	if ttl <= 0 {
		ttl = defaultWaveBreakerTTL
	}
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	m := &WaveBreakerManager{
		nowFn: nowFn,
		byID:  make(map[string]string, 16),
	}
	m.store = NewShardedLRU[string, *WaveBreaker](LRUOptions[string, *WaveBreaker]{
		Shards:     8,
		MaxEntries: maxTrackedWaveBreaker,
		MaxBytes:   1 << 20,
		TTL:        ttl,
		Now:        nowFn,
		OnEvict: func(_ string, wb *WaveBreaker) {
			if wb == nil {
				return
			}
			m.mu.Lock()
			delete(m.byID, wb.ID)
			if wb.State == WaveBreakerTripped {
				m.trippedCount.Add(-1)
			}
			m.mu.Unlock()
		},
	})
	return m
}

// TrippedCount returns the lock-free count of currently tripped wave breakers.
func (m *WaveBreakerManager) TrippedCount() int {
	if m == nil {
		return 0
	}
	return int(max(m.trippedCount.Load(), 0))
}

// TripFromContagion trips a fleet wave circuit-breaker when a cross-cluster
// contagion spreads to >= 2 clusters at Error/Critical (or >= 3 at Warning).
func (m *WaveBreakerManager) TripFromContagion(alert *ContagionAlert, attachedClusters []string) (WaveBreaker, bool) {
	if m == nil || !contagionWarrantsBreaker(alert) {
		return WaveBreaker{}, false
	}
	affected, ns, app := extractContagionScope(alert)
	scopeKey := waveScopeKey(ns, app, alert.Signature)
	protected := computeProtectedClusters(attachedClusters, affected)
	var capID string
	if len(alert.CapsuleIDs) > 0 {
		capID = alert.CapsuleIDs[0]
	}
	reason := fmt.Sprintf("Fleet contagion %q across %d cluster(s) (%.1f clusters/min) — halting promotion to %d healthy cluster(s)",
		alert.Signature, len(affected), alert.SpreadVelocityPerMin, len(protected))

	return m.upsertTripped(&WaveBreaker{
		ID:                   "wb-" + shortHash("contagion|" + scopeKey)[:10],
		ScopeKey:             scopeKey,
		Namespace:            ns,
		Application:          app,
		State:                WaveBreakerTripped,
		TriggerSource:        "contagion",
		Reason:               reason,
		ContagionID:          alert.ID,
		CapsuleID:            capID,
		AffectedClusters:     affected,
		ProtectedClusters:    protected,
		SpreadVelocityPerMin: alert.SpreadVelocityPerMin,
	}), true
}

func contagionWarrantsBreaker(alert *ContagionAlert) bool {
	if alert == nil || len(alert.AffectedClusters) < 2 {
		return false
	}
	return alert.Severity >= SeverityError || len(alert.AffectedClusters) >= 3
}

func extractContagionScope(alert *ContagionAlert) (affected []string, namespace, application string) {
	affected = make([]string, 0, len(alert.AffectedClusters))
	for i := range alert.AffectedClusters {
		hit := &alert.AffectedClusters[i]
		affected = append(affected, hit.Cluster)
		if namespace == "" && len(hit.Namespaces) > 0 {
			namespace = hit.Namespaces[0]
		}
		if application == "" && len(hit.Apps) > 0 {
			application = hit.Apps[0]
		}
	}
	return affected, namespace, application
}

// TripFromRollout trips a wave circuit-breaker when RolloutGuardian issues a
// Rollback verdict, shielding remaining healthy clusters from receiving the bad revision.
func (m *WaveBreakerManager) TripFromRollout(status *RolloutGuardStatus, attachedClusters []string) WaveBreaker {
	if m == nil || status == nil {
		return WaveBreaker{}
	}
	scopeKey := waveScopeKey(status.Namespace, status.Application, status.RolloutName)
	affected := []string{canonicalCluster(status.Cluster)}
	protected := computeProtectedClusters(attachedClusters, affected)
	reason := fmt.Sprintf("Rollout Guardian ROLLBACK on %s/%s (%s): %s",
		status.Namespace, status.Application, firstNonEmpty(status.CanaryRevision, "canary"), strings.Join(status.Reasons, "; "))

	return m.upsertTripped(&WaveBreaker{
		ID:                "wb-" + shortHash("rollout|" + scopeKey)[:10],
		ScopeKey:          scopeKey,
		Namespace:         status.Namespace,
		Application:       status.Application,
		State:             WaveBreakerTripped,
		TriggerSource:     "rollout_guardian",
		Reason:            reason,
		RolloutID:         status.ID,
		CapsuleID:         status.CapsuleID,
		AffectedClusters:  affected,
		ProtectedClusters: protected,
	})
}

// ManualTrip explicitly trips a fleet wave circuit-breaker on operator/MCP request.
func (m *WaveBreakerManager) ManualTrip(namespace, application, pipeline, reason string, attachedClusters []string) WaveBreaker {
	if m == nil {
		return WaveBreaker{}
	}
	scopeKey := waveScopeKey(namespace, application, firstNonEmpty(pipeline, "fleet"))
	return m.upsertTripped(&WaveBreaker{
		ID:                "wb-" + shortHash("manual|" + scopeKey)[:10],
		ScopeKey:          scopeKey,
		Namespace:         namespace,
		Application:       application,
		Pipeline:          pipeline,
		State:             WaveBreakerTripped,
		TriggerSource:     "manual",
		Reason:            firstNonEmpty(reason, "Operator paused promotion wave"),
		ProtectedClusters: append([]string(nil), attachedClusters...),
	})
}

// Reset clears a tripped wave breaker with an auditable operator reason so
// multi-cluster promotions may resume.
func (m *WaveBreakerManager) Reset(id, actor, reason string) (WaveBreaker, bool) {
	if m == nil || strings.TrimSpace(id) == "" {
		return WaveBreaker{}, false
	}
	m.writeMu.Lock()
	defer m.writeMu.Unlock()

	now := m.nowFn()
	m.mu.RLock()
	scopeKey, ok := m.byID[id]
	m.mu.RUnlock()
	if !ok {
		return WaveBreaker{}, false
	}
	wb, found := m.store.Get(scopeKey)
	if !found || wb == nil {
		return WaveBreaker{}, false
	}
	m.mu.Lock()
	if wb.State == WaveBreakerTripped {
		wb.State = WaveBreakerOverridden
		m.trippedCount.Add(-1)
	}
	wb.ResetAt = now
	wb.UpdatedAt = now
	wb.ResetBy = firstNonEmpty(actor, "operator")
	wb.ResetReason = firstNonEmpty(reason, "Cleared by operator")
	out := wb.Clone()
	m.mu.Unlock()
	return out, true
}

// ShouldBlockPromotion is the lock-free-fast-path gate called by Paprika's
// Application/Stage promotion controller before advancing a multi-cluster wave.
func (m *WaveBreakerManager) ShouldBlockPromotion(cluster, namespace, application, pipeline string) (blocked bool, reason, breakerID string) {
	if m == nil || m.trippedCount.Load() <= 0 {
		return false, "", ""
	}
	active := m.List()
	for i := range active {
		b := &active[i]
		if b.State != WaveBreakerTripped {
			continue
		}
		if waveBreakerMatchesTarget(b, cluster, namespace, application, pipeline) {
			return true, b.Reason, b.ID
		}
	}
	return false, "", ""
}

// List returns all tracked wave circuit-breakers sorted with Tripped first and
// newest updates first.
func (m *WaveBreakerManager) List() []WaveBreaker {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	keys := make([]string, 0, len(m.byID))
	for _, sk := range m.byID {
		keys = append(keys, sk)
	}
	m.mu.RUnlock()

	out := make([]WaveBreaker, 0, len(keys))
	for _, sk := range keys {
		if wb, ok := m.store.Get(sk); ok && wb != nil {
			m.mu.RLock()
			out = append(out, wb.Clone())
			m.mu.RUnlock()
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].State != out[j].State {
			return out[i].State == WaveBreakerTripped
		}
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Sweep proactively purges expired wave breakers from the bounded LRU.
func (m *WaveBreakerManager) Sweep() int {
	if m == nil {
		return 0
	}
	return m.store.PurgeExpired()
}

func (m *WaveBreakerManager) upsertTripped(in *WaveBreaker) WaveBreaker {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()

	now := m.nowFn()
	if existing, ok := m.store.Get(in.ScopeKey); ok && existing != nil {
		return m.mergeExistingTripped(existing, in, now)
	}

	in.TrippedAt = now
	in.UpdatedAt = now
	stored := in.Clone()
	out := stored.Clone()
	m.store.Put(stored.ScopeKey, &stored, int64(len(stored.ScopeKey)+len(stored.Reason)+256))
	m.mu.Lock()
	m.byID[stored.ID] = stored.ScopeKey
	m.trippedCount.Add(1)
	m.mu.Unlock()
	return out
}

func (m *WaveBreakerManager) mergeExistingTripped(existing, in *WaveBreaker, now time.Time) WaveBreaker {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Respect an explicit operator override unless a brand-new trigger ID arrives.
	if existing.State == WaveBreakerOverridden && existing.ContagionID == in.ContagionID && existing.RolloutID == in.RolloutID && in.TriggerSource != "manual" {
		return existing.Clone()
	}
	if existing.State != WaveBreakerTripped {
		existing.State = WaveBreakerTripped
		m.trippedCount.Add(1)
	}
	existing.Reason = in.Reason
	existing.UpdatedAt = now
	existing.AffectedClusters = unionSortedStrings(existing.AffectedClusters, in.AffectedClusters)
	existing.ProtectedClusters = in.ProtectedClusters
	if in.SpreadVelocityPerMin > existing.SpreadVelocityPerMin {
		existing.SpreadVelocityPerMin = in.SpreadVelocityPerMin
	}
	if in.CapsuleID != "" {
		existing.CapsuleID = in.CapsuleID
	}
	return existing.Clone()
}

func waveScopeKey(namespace, application, fallback string) string {
	ns := strings.ToLower(strings.TrimSpace(namespace))
	app := strings.ToLower(strings.TrimSpace(application))
	if ns != "" && app != "" {
		return ns + "/" + app
	}
	if app != "" {
		return app
	}
	return strings.ToLower(strings.TrimSpace(firstNonEmpty(fallback, "fleet")))
}

func waveBreakerMatchesTarget(b *WaveBreaker, cluster, namespace, application, pipeline string) bool {
	_ = cluster
	if b.Pipeline != "" && pipeline != "" && strings.EqualFold(b.Pipeline, pipeline) {
		return true
	}
	if !fieldMatchesIfSet(b.Application, application, true) || !fieldMatchesIfSet(b.Namespace, namespace, false) {
		return false
	}
	// If the breaker specifies neither app nor pipeline, treat as fleet-wide contagion halt.
	return b.Application != "" || b.Pipeline != "" || b.TriggerSource == "contagion"
}

func fieldMatchesIfSet(expected, actual string, requireActual bool) bool {
	if expected == "" {
		return true
	}
	if actual == "" {
		return !requireActual
	}
	return strings.EqualFold(expected, actual)
}

func computeProtectedClusters(attached, affected []string) []string {
	if len(attached) == 0 {
		return nil
	}
	aff := make(map[string]struct{}, len(affected))
	for _, c := range affected {
		aff[strings.ToLower(c)] = struct{}{}
	}
	out := make([]string, 0, len(attached))
	for _, c := range attached {
		if _, isAff := aff[strings.ToLower(c)]; !isAff {
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

func unionSortedStrings(a, b []string) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, s := range a {
		if _, ok := seen[s]; !ok && s != "" {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range b {
		if _, ok := seen[s]; !ok && s != "" {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
