package stream

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultContagionWindow = 15 * time.Minute
	maxTrackedContagions   = 1024
)

// ContagionClusterHit records when a normalized failure signature first and
// last appeared in one cluster (enabling patient-zero ordering).
type ContagionClusterHit struct {
	Cluster     string    `json:"cluster"`
	FirstSeen   time.Time `json:"firstSeen"`
	LastSeen    time.Time `json:"lastSeen"`
	Occurrences uint32    `json:"occurrences"`
	Namespaces  []string  `json:"namespaces,omitempty"`
	Apps        []string  `json:"apps,omitempty"`
}

// ContagionAlert surfaces a cross-cluster spreading failure pattern detected
// across 2 or more distinct clusters within a sliding window.
type ContagionAlert struct {
	ID                   string                `json:"id"`
	Signature            string                `json:"signature"`
	Detector             string                `json:"detector"`
	Severity             Severity              `json:"severity"`
	Title                string                `json:"title"`
	SampleSummary        string                `json:"sampleSummary"`
	AffectedClusters     []ContagionClusterHit `json:"affectedClusters"`
	SpreadVelocityPerMin float64               `json:"spreadVelocityPerMin"`
	TotalOccurrences     uint32                `json:"totalOccurrences"`
	CapsuleIDs           []string              `json:"capsuleIds,omitempty"`
	FirstSeen            time.Time             `json:"firstSeen"`
	LastSeen             time.Time             `json:"lastSeen"`
}

// Clone returns a deep copy of ContagionAlert.
func (a *ContagionAlert) Clone() ContagionAlert {
	out := *a
	if len(a.AffectedClusters) > 0 {
		out.AffectedClusters = make([]ContagionClusterHit, len(a.AffectedClusters))
		for i := range a.AffectedClusters {
			h := a.AffectedClusters[i]
			h.Namespaces = append([]string(nil), h.Namespaces...)
			h.Apps = append([]string(nil), h.Apps...)
			out.AffectedClusters[i] = h
		}
	}
	if len(a.CapsuleIDs) > 0 {
		out.CapsuleIDs = append([]string(nil), a.CapsuleIDs...)
	}
	return out
}

type clusterHitState struct {
	firstSeen   time.Time
	lastSeen    time.Time
	occurrences uint32
	namespaces  map[string]struct{}
	apps        map[string]struct{}
}

type contagionBucket struct {
	mu               sync.Mutex
	id               string
	signature        string
	detector         string
	severity         Severity
	sampleSummary    string
	firstSeen        time.Time
	lastSeen         time.Time
	totalOccurrences uint32
	clusters         map[string]*clusterHitState
	capsuleIDs       []string
}

// ContagionTracker detects identical normalized failure signatures spreading
// across multiple clusters in real time inside a strictly bounded ShardedLRU.
type ContagionTracker struct {
	window  time.Duration
	nowFn   func() time.Time
	buckets *ShardedLRU[string, *contagionBucket]
	active  sync.Map // contagionID -> *contagionBucket
}

// NewContagionTracker creates a bounded cross-cluster contagion detector.
func NewContagionTracker(window time.Duration, nowFn func() time.Time) *ContagionTracker {
	if window <= 0 {
		window = defaultContagionWindow
	}
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	t := &ContagionTracker{
		window: window,
		nowFn:  nowFn,
	}
	t.buckets = NewShardedLRU[string, *contagionBucket](LRUOptions[string, *contagionBucket]{
		Shards:     16,
		MaxEntries: maxTrackedContagions,
		MaxBytes:   2 << 20,
		TTL:        window,
		Now:        nowFn,
		OnEvict: func(_ string, b *contagionBucket) {
			if b != nil {
				t.active.Delete(b.id)
			}
		},
	})
	return t
}

// ObserveAnomaly feeds an AnomalyEvent into the cross-cluster tracker. When the
// normalized signature has appeared across >= 2 distinct clusters within the
// sliding window, it returns the live ContagionAlert and whether this cluster
// was newly infected.
func (t *ContagionTracker) ObserveAnomaly(ev *AnomalyEvent) (alert *ContagionAlert, newlyInfectedCluster bool) {
	bucket, _, newly, _ := t.observeAnomalyBucket(ev)
	if bucket == nil {
		return nil, false
	}
	bucket.mu.Lock()
	built := buildContagionAlertLocked(bucket)
	bucket.mu.Unlock()
	return &built, newly
}

// ObserveAnomalyFast updates cross-cluster contagion state on the hot ingest
// path without allocating or sorting full ContagionAlert snapshots, returning
// only the contagionID, affected cluster count, whether a new cluster joined,
// and whether severity crossed up to Error/Critical.
func (t *ContagionTracker) ObserveAnomalyFast(ev *AnomalyEvent) (contagionID string, clusterCount int, newlyInfectedCluster, severityEscalated bool) {
	bucket, count, newly, escalated := t.observeAnomalyBucket(ev)
	if bucket == nil {
		return "", 0, false, false
	}
	return bucket.id, count, newly, escalated
}

// AlertByID returns a snapshot of one active ContagionAlert by ID in O(1)
// without cloning or sorting all active fleet contagions.
func (t *ContagionTracker) AlertByID(id string) (ContagionAlert, bool) {
	if t == nil || id == "" {
		return ContagionAlert{}, false
	}
	raw, ok := t.active.Load(id)
	if !ok {
		return ContagionAlert{}, false
	}
	bucket, ok := raw.(*contagionBucket)
	if !ok || bucket == nil {
		return ContagionAlert{}, false
	}
	bucket.mu.Lock()
	defer bucket.mu.Unlock()
	if len(bucket.clusters) < 2 {
		return ContagionAlert{}, false
	}
	return buildContagionAlertLocked(bucket), true
}

func (t *ContagionTracker) observeAnomalyBucket(ev *AnomalyEvent) (bucket *contagionBucket, clusterCount int, newlyInfectedCluster, severityEscalated bool) {
	if t == nil || ev == nil || ev.Severity < SeverityWarning {
		return nil, 0, false, false
	}
	sig := normalizeContagionSignature(ev)
	if sig == "" {
		return nil, 0, false, false
	}
	now := t.resolveEventTime(ev)
	b := t.getOrCreateBucket(sig, ev, now)

	b.mu.Lock()
	t.pruneExpiredClustersLocked(b, now)
	prevSev := b.severity
	updateContagionBucketLocked(b, ev, now)
	newlyInfectedCluster = recordClusterHitLocked(b, canonicalCluster(ev.Entity.Cluster), ev, now)
	severityEscalated = prevSev < SeverityError && b.severity >= SeverityError
	clusterCount = len(b.clusters)
	b.mu.Unlock()

	if clusterCount < 2 {
		return nil, clusterCount, false, false
	}
	t.active.Store(b.id, b)
	return b, clusterCount, newlyInfectedCluster, severityEscalated
}

func (t *ContagionTracker) resolveEventTime(ev *AnomalyEvent) time.Time {
	if !ev.LastSeen.IsZero() {
		return ev.LastSeen
	}
	return t.nowFn()
}

func updateContagionBucketLocked(bucket *contagionBucket, ev *AnomalyEvent, now time.Time) {
	if ev.Severity > bucket.severity {
		bucket.severity = ev.Severity
	}
	if ev.Summary != "" && bucket.sampleSummary == "" {
		bucket.sampleSummary = ev.Summary
	}
	if bucket.firstSeen.IsZero() || now.Before(bucket.firstSeen) {
		bucket.firstSeen = now
	}
	if now.After(bucket.lastSeen) {
		bucket.lastSeen = now
	}
	bucket.totalOccurrences++
}

func recordClusterHitLocked(bucket *contagionBucket, cluster string, ev *AnomalyEvent, now time.Time) bool {
	hit, existed := bucket.clusters[cluster]
	if !existed {
		if len(bucket.clusters) >= 128 {
			return false
		}
		hit = &clusterHitState{
			firstSeen:  now,
			lastSeen:   now,
			namespaces: make(map[string]struct{}, 4),
			apps:       make(map[string]struct{}, 4),
		}
		bucket.clusters[cluster] = hit
	} else if now.After(hit.lastSeen) {
		hit.lastSeen = now
	}
	hit.occurrences++
	if ev.Entity.Namespace != "" && len(hit.namespaces) < 16 {
		hit.namespaces[ev.Entity.Namespace] = struct{}{}
	}
	if app := resolvedAppName(&ev.Entity); app != "" && len(hit.apps) < 16 {
		hit.apps[app] = struct{}{}
	}
	return !existed
}

// AttachCapsule links a Flight Recorder capsule ID to an active contagion alert.
func (t *ContagionTracker) AttachCapsule(contagionID, capsuleID string) {
	if t == nil || contagionID == "" || capsuleID == "" {
		return
	}
	raw, ok := t.active.Load(contagionID)
	if !ok {
		return
	}
	bucket, ok := raw.(*contagionBucket)
	if !ok || bucket == nil {
		return
	}
	bucket.mu.Lock()
	defer bucket.mu.Unlock()
	for _, existing := range bucket.capsuleIDs {
		if existing == capsuleID {
			return
		}
	}
	if len(bucket.capsuleIDs) < 32 {
		bucket.capsuleIDs = append(bucket.capsuleIDs, capsuleID)
	}
}

// Sweep proactively evicts expired contagion buckets and prunes stale active
// alert references even when Active() is not being polled.
func (t *ContagionTracker) Sweep() int {
	if t == nil {
		return 0
	}
	purged := t.buckets.PurgeExpired()
	now := t.nowFn()
	t.active.Range(func(k, v any) bool {
		bucket, ok := v.(*contagionBucket)
		if !ok || bucket == nil {
			t.active.Delete(k)
			return true
		}
		bucket.mu.Lock()
		t.pruneExpiredClustersLocked(bucket, now)
		expired := len(bucket.clusters) < 2
		bucket.mu.Unlock()
		if expired {
			t.active.Delete(k)
			purged++
		}
		return true
	})
	return purged
}

// Active returns all live cross-cluster contagion alerts sorted by affected
// cluster count, severity, and recency.
func (t *ContagionTracker) Active() []ContagionAlert {
	if t == nil {
		return nil
	}
	now := t.nowFn()
	var out []ContagionAlert
	t.active.Range(func(k, v any) bool {
		bucket, ok := v.(*contagionBucket)
		if !ok || bucket == nil {
			return true
		}
		bucket.mu.Lock()
		t.pruneExpiredClustersLocked(bucket, now)
		if len(bucket.clusters) < 2 {
			bucket.mu.Unlock()
			t.active.Delete(k)
			return true
		}
		out = append(out, buildContagionAlertLocked(bucket))
		bucket.mu.Unlock()
		return true
	})
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].AffectedClusters) != len(out[j].AffectedClusters) {
			return len(out[i].AffectedClusters) > len(out[j].AffectedClusters)
		}
		if out[i].Severity != out[j].Severity {
			return out[i].Severity > out[j].Severity
		}
		if !out[i].LastSeen.Equal(out[j].LastSeen) {
			return out[i].LastSeen.After(out[j].LastSeen)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (t *ContagionTracker) getOrCreateBucket(sig string, ev *AnomalyEvent, now time.Time) *contagionBucket {
	if existing, ok := t.buckets.Get(sig); ok && existing != nil {
		return existing
	}
	b := &contagionBucket{
		id:            "contagion-" + shortHash(sig)[:10],
		signature:     sig,
		detector:      ev.Detector,
		severity:      ev.Severity,
		sampleSummary: firstNonEmpty(ev.Summary, ev.Title),
		firstSeen:     now,
		lastSeen:      now,
		clusters:      make(map[string]*clusterHitState, 4),
	}
	t.buckets.Put(sig, b, int64(len(sig)+256))
	return b
}

func (t *ContagionTracker) pruneExpiredClustersLocked(b *contagionBucket, now time.Time) {
	cutoff := now.Add(-t.window)
	for cluster, hit := range b.clusters {
		if hit.lastSeen.Before(cutoff) {
			delete(b.clusters, cluster)
		}
	}
}

func buildContagionAlertLocked(b *contagionBucket) ContagionAlert {
	hits := make([]ContagionClusterHit, 0, len(b.clusters))
	var earliest, latest time.Time
	for cluster, h := range b.clusters {
		if earliest.IsZero() || h.firstSeen.Before(earliest) {
			earliest = h.firstSeen
		}
		if h.lastSeen.After(latest) {
			latest = h.lastSeen
		}
		hits = append(hits, ContagionClusterHit{
			Cluster:     cluster,
			FirstSeen:   h.firstSeen,
			LastSeen:    h.lastSeen,
			Occurrences: h.occurrences,
			Namespaces:  sortedSetKeys(h.namespaces),
			Apps:        sortedSetKeys(h.apps),
		})
	}
	sort.Slice(hits, func(i, j int) bool {
		if !hits[i].FirstSeen.Equal(hits[j].FirstSeen) {
			return hits[i].FirstSeen.Before(hits[j].FirstSeen)
		}
		return hits[i].Cluster < hits[j].Cluster
	})

	spanMin := max(latest.Sub(earliest).Minutes(), 1.0/6.0) // minimum 10s denominator
	velocity := math.Round((float64(len(hits))/spanMin)*10) / 10
	chain := make([]string, 0, min(len(hits), 4))
	for i := 0; i < len(hits) && i < 4; i++ {
		chain = append(chain, hits[i].Cluster)
	}
	chainStr := strings.Join(chain, " → ")
	if len(hits) > 4 {
		chainStr += fmt.Sprintf(" (+%d more)", len(hits)-4)
	}

	return ContagionAlert{
		ID:                   b.id,
		Signature:            b.signature,
		Detector:             b.detector,
		Severity:             b.severity,
		Title:                fmt.Sprintf("Spreading %s across %d clusters (%s)", b.detector, len(hits), chainStr),
		SampleSummary:        b.sampleSummary,
		AffectedClusters:     hits,
		SpreadVelocityPerMin: velocity,
		TotalOccurrences:     b.totalOccurrences,
		CapsuleIDs:           append([]string(nil), b.capsuleIDs...),
		FirstSeen:            earliest,
		LastSeen:             latest,
	}
}

func normalizeContagionSignature(ev *AnomalyEvent) string {
	reason := ""
	if ev.Metadata != nil {
		reason = firstNonEmpty(ev.Metadata["reason"], ev.Metadata["metric"], ev.Metadata["signature"])
	}
	if reason != "" {
		return strings.ToLower(ev.Detector + "|" + reason)
	}
	norm := normalizeLogSignature(firstNonEmpty(ev.Summary, ev.Title))
	if norm == "" {
		return ""
	}
	return strings.ToLower(ev.Detector) + "|" + norm
}

func sortedSetKeys(m map[string]struct{}) []string {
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
