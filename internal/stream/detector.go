package stream

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	maxEvidencePerAnomaly  = 12
	maxLogWindowTimestamps = 256
	maxTrackedMetrics      = 512
	maxTrackedLogFinger    = 512
	metricWarmupSamples    = 5
	metricZScoreThreshold  = 3.0
	traceLatencyFloorMs    = 450.0
	traceSpikeMultiplier   = 2.6
	logBurstFloor          = 3
)

var severeExceptionTokenBytes = [][]byte{
	[]byte("panic:"), []byte("fatal"), []byte("outofmemory"), []byte("deadlock"), []byte("connection refused"),
	[]byte("circuit breaker"), []byte("503"), []byte("500"), []byte("timeout exceeded"),
}

type metricBaseline struct {
	count    int
	mean     float64
	m2       float64
	lastSeen time.Time
}

type logWindow struct {
	recentErrors []time.Time
	ewmaRate     float64
	lastUpdated  time.Time
}

type traceBaseline struct {
	count      int
	ewmaMs     float64
	errorCount int
	totalCount int
	lastSeen   time.Time
}

type rolloutContext struct {
	summary   string
	revision  string
	timestamp time.Time
}

type detectionCandidate struct {
	detector      string
	title         string
	summary       string
	severity      Severity
	confidence    float64
	metadata      map[string]string
	causalityHint string
}

type k8sIssueRule struct {
	tokens     []string
	detector   string
	prefix     string
	severity   Severity
	confidence float64
	reason     string
}

var k8sIssueRules = []k8sIssueRule{
	{[]string{"oomkilled", "exit code 137", "out of memory"}, "k8s_oomkill", "OOMKilled container in ", SeverityCritical, 0.94, "OOMKilled"},
	{[]string{"crashloopbackoff", "back-off restarting failed container"}, "k8s_crashloop", "CrashLoopBackOff on ", SeverityCritical, 0.92, "CrashLoopBackOff"},
	{[]string{"imagepullbackoff", "errimagepull"}, "k8s_image_pull", "Image pull failure on ", SeverityError, 0.90, "ImagePullBackOff"},
	{[]string{"failedscheduling"}, "k8s_scheduling", "Pod scheduling blocked for ", SeverityError, 0.88, "FailedScheduling"},
	{[]string{"memorypressure", "diskpressure", "pidpressure", "nodenotready"}, "k8s_node_pressure", "Node pressure detected on ", SeverityCritical, 0.93, ""},
	{[]string{"unhealthy", "liveness probe failed", "readiness probe failed"}, "k8s_probe_failure", "Health probe failing on ", SeverityWarning, 0.82, "Unhealthy"},
	{[]string{"progressdeadlineexceeded", "degraded"}, "k8s_rollout_stall", "Workload degraded on ", SeverityError, 0.86, ""},
}

// Detector performs real-time streaming anomaly detection across Kubernetes
// events/resources, pod logs, metrics, traces, rollouts, and alerts, then
// correlates multi-signal findings on the same entity into actionable
// AnomalyEvents with rich evidence and typed drilldown links.
type Detector struct {
	mu              sync.RWMutex
	cfg             Config
	seq             uint64
	anomalies       map[string]*AnomalyEvent
	anomalyFocusKey map[string]string // anomalyID -> immutable original focusKey (prevents drift if entity is enriched)
	byEntity        map[string]string
	activeByEntity  map[string]int // incrementally maintained O(1) unresolved count per focusKey
	activeTotal     atomic.Int64   // lock-free unresolved anomaly count
	metrics         *ShardedLRU[string, *metricBaseline]
	logWindows      *ShardedLRU[string, *logWindow]
	seenLogSig      *ShardedLRU[string, time.Time]
	traces          *ShardedLRU[string, *traceBaseline]
	rollouts        *ShardedLRU[string, rolloutContext]
	dashboardMap    *ShardedLRU[string, string] // bounded lower(app) -> dashboardID
	analyzers       atomic.Pointer[[]registeredAnalyzer]
	analyzerMask    atomic.Uint32 // bitmask union of registered custom SignalAnalyzers
}

// NewDetector creates a bounded real-time anomaly detector and correlator
// backed by sharded, byte-bounded LRU caches for metric baselines, trace EWMAs,
// log error windows, rollout causality contexts, and log error signatures.
func NewDetector(cfg *Config) *Detector {
	c := normalizeConfig(cfg)
	return &Detector{
		cfg:             c,
		anomalies:       make(map[string]*AnomalyEvent),
		anomalyFocusKey: make(map[string]string),
		byEntity:        make(map[string]string),
		activeByEntity:  make(map[string]int),
		metrics: NewShardedLRU[string, *metricBaseline](LRUOptions[string, *metricBaseline]{
			Shards:     8,
			MaxEntries: maxTrackedMetrics,
			MaxBytes:   256 << 10,
			TTL:        30 * time.Minute,
			Now:        c.Now,
		}),
		logWindows: NewShardedLRU[string, *logWindow](LRUOptions[string, *logWindow]{
			Shards:     8,
			MaxEntries: 1024,
			MaxBytes:   256 << 10,
			TTL:        10 * time.Minute,
			Now:        c.Now,
		}),
		seenLogSig: NewShardedLRU[string, time.Time](LRUOptions[string, time.Time]{
			Shards:     8,
			MaxEntries: maxTrackedLogFinger,
			MaxBytes:   256 << 10,
			TTL:        30 * time.Minute,
			Now:        c.Now,
		}),
		traces: NewShardedLRU[string, *traceBaseline](LRUOptions[string, *traceBaseline]{
			Shards:     8,
			MaxEntries: maxTrackedMetrics,
			MaxBytes:   256 << 10,
			TTL:        30 * time.Minute,
			Now:        c.Now,
		}),
		rollouts: NewShardedLRU[string, rolloutContext](LRUOptions[string, rolloutContext]{
			Shards:     8,
			MaxEntries: 1024,
			MaxBytes:   256 << 10,
			TTL:        20 * time.Minute,
			Now:        c.Now,
		}),
		dashboardMap: NewShardedLRU[string, string](LRUOptions[string, string]{
			Shards:     8,
			MaxEntries: 1024,
			MaxBytes:   128 << 10,
			Now:        c.Now,
		}),
	}
}

// PurgeExpired proactively reclaims TTL-expired detector baselines, log windows,
// error signatures, traces, and rollout contexts.
func (d *Detector) PurgeExpired() int {
	if d == nil {
		return 0
	}
	return d.metrics.PurgeExpired() +
		d.logWindows.PurgeExpired() +
		d.seenLogSig.PurgeExpired() +
		d.traces.PurgeExpired() +
		d.rollouts.PurgeExpired()
}

// CacheStats returns aggregated LRU telemetry across all bounded detector
// caches (metrics, log windows, log signatures, traces, and rollouts).
func (d *Detector) CacheStats() CacheStats {
	all := [5]CacheStats{
		d.metrics.Stats(),
		d.logWindows.Stats(),
		d.seenLogSig.Stats(),
		d.traces.Stats(),
		d.rollouts.Stats(),
	}
	var out CacheStats
	for i := range all {
		out.Entries += all[i].Entries
		out.Bytes += all[i].Bytes
		out.MaxEntries += all[i].MaxEntries
		out.MaxBytes += all[i].MaxBytes
		out.Hits += all[i].Hits
		out.Misses += all[i].Misses
		out.Evictions += all[i].Evictions
		out.Expirations += all[i].Expirations
	}
	if total := out.Hits + out.Misses; total > 0 {
		out.HitRatio = float64(out.Hits) / float64(total)
	}
	return out
}

// RegisterDashboardHint associates an application name with a known Insights
// dashboard ID so drilldown links jump directly to the matching dashboard.
func (d *Detector) RegisterDashboardHint(app, dashboardID string) {
	k := strings.ToLower(strings.TrimSpace(app))
	v := strings.TrimSpace(dashboardID)
	if k == "" || v == "" {
		return
	}
	d.dashboardMap.Put(k, v, int64(len(k)+len(v)+32))
}

// RegisterAnalyzer installs or replaces a pluggable SignalAnalyzer by name.
// Records whose SignalBit does not overlap any registered analyzer skip custom
// dispatch with a single atomic bitmask check (zero locks, zero allocations).
func (d *Detector) RegisterAnalyzer(a SignalAnalyzer) {
	if d == nil || a == nil {
		return
	}
	name := strings.TrimSpace(a.Name())
	mask := a.Signals()
	if name == "" || mask == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var next []registeredAnalyzer
	if cur := d.analyzers.Load(); cur != nil {
		next = make([]registeredAnalyzer, 0, len(*cur)+1)
		for _, item := range *cur {
			if item.name != name {
				next = append(next, item)
			}
		}
	}
	next = append(next, registeredAnalyzer{name: name, mask: mask, analyzer: a})
	d.storeAnalyzersLocked(next)
}

// UnregisterAnalyzer removes a previously registered SignalAnalyzer by name.
func (d *Detector) UnregisterAnalyzer(name string) bool {
	if d == nil || strings.TrimSpace(name) == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	cur := d.analyzers.Load()
	if cur == nil {
		return false
	}
	next := make([]registeredAnalyzer, 0, len(*cur))
	removed := false
	for _, item := range *cur {
		if item.name == name {
			removed = true
			continue
		}
		next = append(next, item)
	}
	if removed {
		d.storeAnalyzersLocked(next)
	}
	return removed
}

func (d *Detector) storeAnalyzersLocked(list []registeredAnalyzer) {
	var union SignalMask
	for i := range list {
		union |= list[i].mask
	}
	cp := list
	d.analyzers.Store(&cp)
	d.analyzerMask.Store(uint32(union))
}

func (d *Detector) hasCustomAnalyzerFor(kind SignalKind) bool {
	mask := SignalMask(d.analyzerMask.Load())
	return mask != 0 && (mask&SignalBit(kind)) != 0
}

// Process inspects rec inline, updates online baselines, and returns a newly
// created or updated correlated AnomalyEvent if an anomaly or issue surfaced.
// Stateless Kubernetes, Alert, and custom SignalAnalyzer checks run outside
// d.mu so concurrent multi-cluster workers never block on non-anomalous signals.
func (d *Detector) Process(rec *Record) *AnomalyEvent {
	if rec == nil || rec.Signal == SignalAnomaly {
		return nil
	}
	hasCustom := d.hasCustomAnalyzerFor(rec.Signal)
	if !hasCustom && shouldSkipDetection(rec) {
		return nil
	}
	now := rec.Timestamp
	if now.IsZero() {
		now = d.cfg.Now()
	}
	if !hasCustom {
		if handled, ev := d.processStatelessSignal(rec, now); handled {
			return ev
		}
	}

	focusKey := rec.Entity.FocusKey()
	candidate := d.evaluateCandidate(rec, focusKey, now, hasCustom)
	if candidate == nil {
		return nil
	}
	return d.commitCandidate(rec, focusKey, candidate, now)
}

func (d *Detector) evaluateCandidate(rec *Record, focusKey string, now time.Time, hasCustom bool) *detectionCandidate {
	var candidate *detectionCandidate
	if !shouldSkipDetection(rec) {
		candidate = d.evaluateBuiltin(rec, focusKey, now)
	}
	if hasCustom {
		if custom := d.evaluateCustomAnalyzers(rec, focusKey, now); custom != nil {
			candidate = preferCandidate(candidate, custom)
		}
	}
	return candidate
}

func (d *Detector) evaluateBuiltin(rec *Record, focusKey string, now time.Time) *detectionCandidate {
	switch rec.Signal {
	case SignalK8sEvent, SignalK8sResource:
		return detectK8sIssue(rec)
	case SignalAlert:
		return detectAlertIssue(rec)
	case SignalLog, SignalMetric, SignalTrace, SignalRollout, SignalAnomaly:
	}

	preNormSig := precomputeLogSignature(rec, focusKey)
	d.mu.Lock()
	defer d.mu.Unlock()
	if rec.Signal == SignalRollout {
		rc := rolloutContext{
			summary:   rec.Summary,
			revision:  rec.Labels["revision"],
			timestamp: now,
		}
		d.rollouts.Put(focusKey, rc, int64(len(focusKey)+len(rc.summary)+len(rc.revision)+48))
	}
	return d.evaluateStatefulLocked(rec, focusKey, preNormSig, now)
}

func (d *Detector) evaluateCustomAnalyzers(rec *Record, focusKey string, now time.Time) *detectionCandidate {
	listPtr := d.analyzers.Load()
	if listPtr == nil || len(*listPtr) == 0 {
		return nil
	}
	bit := SignalBit(rec.Signal)
	actx := d.buildAnalysisContext(rec, focusKey, now)
	var best *detectionCandidate
	for _, entry := range *listPtr {
		if (entry.mask & bit) == 0 {
			continue
		}
		if cand := candidateFromPublic(entry.name, entry.analyzer.Analyze(actx)); cand != nil {
			best = preferCandidate(best, cand)
		}
	}
	return best
}

func (d *Detector) buildAnalysisContext(rec *Record, focusKey string, now time.Time) *AnalysisContext {
	recCopy := *rec
	actx := &AnalysisContext{
		Record:   &recCopy,
		FocusKey: focusKey,
		Now:      now,
	}
	if rc, ok := d.rollouts.Get(focusKey); ok && now.Sub(rc.timestamp) <= d.cfg.CorrelationWindow*2 {
		actx.RecentRollout = &RolloutSummary{
			Summary:   rc.summary,
			Revision:  rc.revision,
			Timestamp: rc.timestamp,
		}
	}
	d.mu.RLock()
	if id, ok := d.byEntity[focusKey]; ok {
		if ev, exists := d.anomalies[id]; exists && ev.Status != AnomalyResolved {
			actx.ActiveAnomaly = &AnomalySummary{
				ID:              ev.ID,
				Detector:        ev.Detector,
				Severity:        ev.Severity,
				Confidence:      ev.Confidence,
				OccurrenceCount: ev.OccurrenceCount,
				SignalCount:     len(ev.AffectedSignals),
			}
		}
	}
	d.mu.RUnlock()
	return actx
}

func preferCandidate(a, b *detectionCandidate) *detectionCandidate {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	if b.severity > a.severity || (b.severity == a.severity && b.confidence > a.confidence) {
		return b
	}
	return a
}

func (d *Detector) processStatelessSignal(rec *Record, now time.Time) (handled bool, ev *AnomalyEvent) {
	var candidate *detectionCandidate
	switch rec.Signal {
	case SignalK8sEvent, SignalK8sResource:
		candidate = detectK8sIssue(rec)
	case SignalAlert:
		candidate = detectAlertIssue(rec)
	case SignalLog, SignalMetric, SignalTrace, SignalRollout, SignalAnomaly:
		return false, nil
	default:
		return false, nil
	}
	if candidate == nil {
		return true, nil
	}
	return true, d.commitCandidate(rec, rec.Entity.FocusKey(), candidate, now)
}

func precomputeLogSignature(rec *Record, focusKey string) string {
	if rec.Signal != SignalLog {
		return ""
	}
	if rec.Severity != SeverityCritical && !looksLikeSevereException(rec.Summary+" "+rec.Body) {
		return ""
	}
	return focusKey + "|" + normalizeLogSignature(firstNonEmpty(rec.Summary, rec.Body))
}

func (d *Detector) commitCandidate(rec *Record, focusKey string, candidate *detectionCandidate, now time.Time) *AnomalyEvent {
	d.mu.Lock()
	ev := d.correlateLocked(rec, focusKey, candidate, now)
	rec.AnomalyID = ev.ID
	copied := ev.Clone()
	d.mu.Unlock()
	return &copied
}

// Acknowledge updates an anomaly's status to acknowledged or resolved.
func (d *Detector) Acknowledge(id string, resolve bool) (AnomalyEvent, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	ev, ok := d.anomalies[id]
	if !ok {
		return AnomalyEvent{}, false
	}
	if resolve {
		fk := firstNonEmpty(d.anomalyFocusKey[id], ev.Entity.FocusKey())
		if ev.Status != AnomalyResolved {
			d.decrementActiveCountLocked(fk)
		}
		ev.Status = AnomalyResolved
		if d.byEntity[fk] == ev.ID {
			delete(d.byEntity, fk)
		}
	} else {
		ev.Status = AnomalyAcknowledged
	}
	d.seq++
	ev.Sequence = d.seq
	return ev.Clone(), true
}

// Anomalies returns active and recent anomalies matching filter, sorted by
// active status, severity, and most recent activity.
func (d *Detector) Anomalies(filter *Filter) []AnomalyEvent {
	return d.AnomaliesForQuery(CompileFilter(filter))
}

// AnomaliesForQuery returns active and recent anomalies matching a pre-compiled
// Query Horizon predicate, sorted by active status, severity, and recency.
func (d *Detector) AnomaliesForQuery(q *CompiledQuery) []AnomalyEvent {
	d.mu.RLock()
	defer d.mu.RUnlock()

	out := make([]AnomalyEvent, 0, len(d.anomalies))
	for _, ev := range d.anomalies {
		if q == nil || q.MatchesAnomaly(ev) {
			out = append(out, ev.Clone())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		iOpen := out[i].Status != AnomalyResolved
		jOpen := out[j].Status != AnomalyResolved
		if iOpen != jOpen {
			return iOpen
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

// ActiveTotal returns the live count of unresolved anomalies lock-free in O(1).
func (d *Detector) ActiveTotal() int {
	return int(max(d.activeTotal.Load(), 0))
}

// ActiveCountForEntity returns the O(1) unresolved anomaly count for focusKey.
func (d *Detector) ActiveCountForEntity(focusKey string) int {
	d.mu.RLock()
	n := d.activeByEntity[focusKey]
	d.mu.RUnlock()
	return n
}

// ActiveCounts returns per-focusKey counts of unresolved anomalies and the total.
func (d *Detector) ActiveCounts() (perEntity map[string]int, total int) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	perEntity = make(map[string]int, len(d.activeByEntity))
	for fk, n := range d.activeByEntity {
		if n > 0 {
			perEntity[fk] = n
			total += n
		}
	}
	return perEntity, total
}

func (d *Detector) incrementActiveCountLocked(focusKey string) {
	d.activeByEntity[focusKey]++
	d.activeTotal.Add(1)
}

func (d *Detector) decrementActiveCountLocked(focusKey string) {
	if n := d.activeByEntity[focusKey]; n > 1 {
		d.activeByEntity[focusKey] = n - 1
	} else {
		delete(d.activeByEntity, focusKey)
	}
	d.activeTotal.Add(-1)
}

func shouldSkipDetection(rec *Record) bool {
	if rec == nil || rec.Signal == SignalAnomaly {
		return true
	}
	switch rec.Signal {
	case SignalLog:
		return rec.Severity < SeverityError
	case SignalAlert:
		return rec.Severity < SeverityWarning
	case SignalMetric:
		return rec.Metric == nil
	case SignalK8sEvent, SignalK8sResource, SignalTrace, SignalRollout, SignalAnomaly:
		return false
	default:
		return false
	}
}

func (d *Detector) evaluateStatefulLocked(rec *Record, focusKey, preNormSig string, now time.Time) *detectionCandidate {
	switch rec.Signal {
	case SignalRollout:
		return detectRolloutIssue(rec)
	case SignalLog:
		return d.detectLogAnomalyLocked(rec, focusKey, preNormSig, now)
	case SignalMetric:
		return d.detectMetricAnomalyLocked(rec, focusKey, now)
	case SignalTrace:
		return d.detectTraceAnomalyLocked(rec, focusKey, now)
	case SignalK8sEvent, SignalK8sResource, SignalAlert, SignalAnomaly:
		return nil
	default:
		return nil
	}
}

func detectK8sIssue(rec *Record) *detectionCandidate {
	combined := strings.ToLower(rec.Summary + " " + rec.Body + " " + rec.Labels["reason"])
	display := entityDisplayName(&rec.Entity)
	for i := range k8sIssueRules {
		rule := &k8sIssueRules[i]
		if containsAny(combined, rule.tokens) {
			reason := firstNonEmpty(rule.reason, rec.Labels["reason"])
			return &detectionCandidate{
				detector:   rule.detector,
				title:      rule.prefix + display,
				summary:    rec.Summary,
				severity:   rule.severity,
				confidence: rule.confidence,
				metadata:   compactMetadata(rec, reason),
			}
		}
	}
	if rec.Severity >= SeverityError {
		return &detectionCandidate{
			detector:   "k8s_error_event",
			title:      "Kubernetes error on " + display,
			summary:    rec.Summary,
			severity:   rec.Severity,
			confidence: 0.80,
			metadata:   compactMetadata(rec, rec.Labels["reason"]),
		}
	}
	return nil
}

func detectRolloutIssue(rec *Record) *detectionCandidate {
	lower := strings.ToLower(rec.Summary + " " + rec.Body)
	if rec.Severity < SeverityWarning && !containsAny(lower, []string{"degraded", "aborted", "rollback", "stall", "failed"}) {
		return nil
	}
	sev := max(rec.Severity, SeverityWarning)
	if containsAny(lower, []string{"aborted", "failed", "rollback"}) {
		sev = SeverityError
	}
	return &detectionCandidate{
		detector:   "k8s_rollout_stall",
		title:      "Rollout regression on " + entityDisplayName(&rec.Entity),
		summary:    rec.Summary,
		severity:   sev,
		confidence: 0.88,
		metadata:   compactMetadata(rec, "RolloutRegression"),
	}
}

func detectAlertIssue(rec *Record) *detectionCandidate {
	if rec.Severity < SeverityWarning {
		return nil
	}
	return &detectionCandidate{
		detector:   "alert_firing",
		title:      rec.Summary,
		summary:    firstNonEmpty(rec.Body, rec.Summary),
		severity:   rec.Severity,
		confidence: 0.91,
		metadata:   compactMetadata(rec, rec.Labels["alert_rule"]),
	}
}

func (d *Detector) detectLogAnomalyLocked(rec *Record, focusKey, preNormSig string, now time.Time) *detectionCandidate {
	if rec.Severity < SeverityError {
		return nil
	}
	count, prevEWMA := d.recordLogErrorLocked(focusKey, now)
	if count >= logBurstFloor && (prevEWMA < 1.0 || float64(count) >= prevEWMA*2.0 || count%5 == 0) {
		return buildLogBurstCandidate(rec, count)
	}
	return d.detectNovelLogSignatureLocked(rec, preNormSig, now)
}

func (d *Detector) recordLogErrorLocked(focusKey string, now time.Time) (count int, prevEWMA float64) {
	win, ok := d.logWindows.Get(focusKey)
	if !ok || win == nil {
		win = &logWindow{lastUpdated: now}
		d.logWindows.Put(focusKey, win, int64(len(focusKey)+96))
	}
	cutoff := now.Add(-2 * time.Minute)
	filtered := win.recentErrors[:0]
	for _, ts := range win.recentErrors {
		if !ts.Before(cutoff) {
			filtered = append(filtered, ts)
		}
	}
	filtered = append(filtered, now)
	if len(filtered) > maxLogWindowTimestamps {
		excess := len(filtered) - maxLogWindowTimestamps
		copy(filtered, filtered[excess:])
		filtered = filtered[:maxLogWindowTimestamps]
	}
	win.recentErrors = filtered
	count = len(win.recentErrors)
	prevEWMA = win.ewmaRate
	if win.ewmaRate == 0 {
		win.ewmaRate = float64(count)
	} else {
		win.ewmaRate = 0.2*float64(count) + 0.8*win.ewmaRate
	}
	win.lastUpdated = now
	return count, prevEWMA
}

func buildLogBurstCandidate(rec *Record, count int) *detectionCandidate {
	sev := SeverityError
	if rec.Severity == SeverityCritical || count >= 8 {
		sev = SeverityCritical
	}
	meta := compactMetadata(rec, "LogErrorBurst")
	meta["errors_2m"] = strconv.Itoa(count)
	return &detectionCandidate{
		detector:   "log_error_burst",
		title:      fmt.Sprintf("Log error burst in %s (%d errors / 2m)", entityDisplayName(&rec.Entity), count),
		summary:    rec.Summary,
		severity:   sev,
		confidence: math.Min(0.95, 0.72+0.04*float64(count)),
		metadata:   meta,
	}
}

func (d *Detector) detectNovelLogSignatureLocked(rec *Record, preNormSig string, now time.Time) *detectionCandidate {
	if preNormSig == "" {
		return nil
	}
	sig := preNormSig
	if _, seen := d.seenLogSig.Get(sig); seen {
		return nil
	}
	d.seenLogSig.Put(sig, now, int64(len(sig)+24))
	meta := compactMetadata(rec, "NovelErrorSignature")
	meta["signature"] = shortHash(sig)
	return &detectionCandidate{
		detector:   "log_novel_error",
		title:      "Novel error signature in " + entityDisplayName(&rec.Entity),
		summary:    rec.Summary,
		severity:   rec.Severity,
		confidence: 0.80,
		metadata:   meta,
	}
}

func (d *Detector) detectMetricAnomalyLocked(rec *Record, focusKey string, now time.Time) *detectionCandidate {
	if rec.Metric == nil {
		return nil
	}
	base := d.metricBaselineLocked(focusKey + "|" + rec.Metric.MetricName)
	val := rec.Metric.Value
	z := computeMetricZScore(base, rec.Metric, val)
	updateWelfordBaseline(base, val, z, now)

	if math.Abs(z) < metricZScoreThreshold && rec.Severity < SeverityError {
		return nil
	}
	sev := metricSpikeSeverity(z, rec.Severity)
	meta := compactMetadata(rec, "MetricSpike")
	meta["metric"] = rec.Metric.MetricName
	meta["value"] = formatFloat(val) + rec.Metric.Unit
	meta["baseline"] = formatFloat(base.mean) + rec.Metric.Unit
	meta["z_score"] = fmt.Sprintf("%.2fσ", z)
	return &detectionCandidate{
		detector:   "metric_zscore_spike",
		title:      fmt.Sprintf("Metric anomaly on %s: %s (%.1fσ)", entityDisplayName(&rec.Entity), rec.Metric.MetricName, z),
		summary:    fmt.Sprintf("%s jumped to %s%s (baseline %s%s, z=%.2f)", rec.Metric.MetricName, formatFloat(val), rec.Metric.Unit, formatFloat(base.mean), rec.Metric.Unit, z),
		severity:   sev,
		confidence: math.Min(0.96, 0.72+0.05*math.Min(math.Abs(z), 5.0)),
		metadata:   meta,
	}
}

func (d *Detector) metricBaselineLocked(key string) *metricBaseline {
	if base, ok := d.metrics.Get(key); ok && base != nil {
		return base
	}
	base := &metricBaseline{}
	d.metrics.Put(key, base, int64(len(key)+64))
	return base
}

func computeMetricZScore(base *metricBaseline, reading *MetricReading, val float64) float64 {
	if base.count < metricWarmupSamples {
		return reading.ZScore
	}
	variance := base.m2 / float64(base.count-1)
	stddev := max(math.Sqrt(max(variance, 0)), metricStddevFloor(base.mean, reading.Unit))
	z := (val - base.mean) / stddev
	reading.BaselineMean = math.Round(base.mean*1000) / 1000
	reading.ZScore = math.Round(z*100) / 100
	return z
}

// metricStddevFloor prevents near-zero variance on steady healthy series (e.g.
// 0.202% -> 0.203% jitter) from producing huge spurious z-scores.
func metricStddevFloor(mean float64, unit string) float64 {
	rel := math.Abs(mean) * 0.08
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "%":
		return max(rel, 0.25)
	case "ms":
		return max(rel, 15.0)
	case "s":
		return max(rel, 0.05)
	default:
		return max(rel, 0.05)
	}
}

func updateWelfordBaseline(base *metricBaseline, val, z float64, now time.Time) {
	if math.Abs(z) < metricZScoreThreshold || base.count < metricWarmupSamples {
		base.count++
		delta := val - base.mean
		base.mean += delta / float64(base.count)
		base.m2 += delta * (val - base.mean)
	}
	base.lastSeen = now
}

func metricSpikeSeverity(z float64, fallback Severity) Severity {
	absZ := math.Abs(z)
	switch {
	case absZ >= 6.0 || fallback == SeverityCritical:
		return SeverityCritical
	case absZ >= 4.5 || fallback >= SeverityError:
		return SeverityError
	default:
		return SeverityWarning
	}
}

func (d *Detector) detectTraceAnomalyLocked(rec *Record, focusKey string, now time.Time) *detectionCandidate {
	prevEWMA := d.recordTraceBaselineLocked(focusKey, rec.Severity, rec.SpanDurationMs, now)
	if rec.Severity >= SeverityError {
		meta := traceMetadata(rec, "TraceError", 0)
		return &detectionCandidate{
			detector:   "trace_error_burst",
			title:      "Failing traces in " + entityDisplayName(&rec.Entity),
			summary:    rec.Summary,
			severity:   rec.Severity,
			confidence: 0.87,
			metadata:   meta,
		}
	}
	dur := rec.SpanDurationMs
	if dur >= traceLatencyFloorMs && ((prevEWMA > 0 && dur >= prevEWMA*traceSpikeMultiplier) || dur >= 1200) {
		meta := traceMetadata(rec, "TraceLatencyTail", prevEWMA)
		return &detectionCandidate{
			detector:   "trace_latency_tail",
			title:      fmt.Sprintf("Trace latency tail spike in %s (%.0fms)", entityDisplayName(&rec.Entity), dur),
			summary:    rec.Summary,
			severity:   SeverityWarning,
			confidence: 0.84,
			metadata:   meta,
		}
	}
	return nil
}

func (d *Detector) recordTraceBaselineLocked(focusKey string, sev Severity, dur float64, now time.Time) float64 {
	base, ok := d.traces.Get(focusKey)
	if !ok || base == nil {
		base = &traceBaseline{}
		d.traces.Put(focusKey, base, int64(len(focusKey)+64))
	}
	base.totalCount++
	if sev >= SeverityError {
		base.errorCount++
	}
	prevEWMA := base.ewmaMs
	if dur > 0 {
		if base.count == 0 {
			base.ewmaMs = dur
		} else {
			base.ewmaMs = 0.2*dur + 0.8*base.ewmaMs
		}
		base.count++
	}
	base.lastSeen = now
	return prevEWMA
}

func traceMetadata(rec *Record, reason string, prevEWMA float64) map[string]string {
	meta := compactMetadata(rec, reason)
	if rec.TraceID != "" {
		meta["trace_id"] = rec.TraceID
	}
	if rec.SpanDurationMs > 0 {
		meta["duration_ms"] = fmt.Sprintf("%.0fms", rec.SpanDurationMs)
	}
	if prevEWMA > 0 {
		meta["baseline_ms"] = fmt.Sprintf("%.0fms", prevEWMA)
	}
	return meta
}

func (d *Detector) correlateLocked(rec *Record, focusKey string, c *detectionCandidate, now time.Time) *AnomalyEvent {
	d.seq++
	if existingID, ok := d.byEntity[focusKey]; ok {
		if ev, exists := d.anomalies[existingID]; exists && ev.Status != AnomalyResolved && now.Sub(ev.LastSeen) <= d.cfg.CorrelationWindow {
			return d.mergeIntoAnomalyLocked(ev, rec, c, focusKey, now)
		}
	}

	fp := shortHash(focusKey + "|" + c.detector)
	id := fmt.Sprintf("anom-%s-%d", fp[:8], d.seq)
	ev := &AnomalyEvent{
		ID:              id,
		Sequence:        d.seq,
		Fingerprint:     fp,
		Title:           c.title,
		Summary:         c.summary,
		Detector:        c.detector,
		Severity:        c.severity,
		Confidence:      math.Round(c.confidence*100) / 100,
		Status:          AnomalyActive,
		FirstSeen:       now,
		LastSeen:        now,
		OccurrenceCount: 1,
		Entity:          rec.Entity,
		AffectedSignals: []SignalKind{rec.Signal},
		Evidence:        []EvidenceItem{evidenceFromRecord(rec, now)},
		Metadata:        c.metadata,
		CausalityHint:   firstNonEmpty(c.causalityHint, d.causalityHintLocked(focusKey, now)),
	}
	ev.Drilldowns = d.buildDrilldownsLocked(ev)

	d.anomalies[id] = ev
	d.anomalyFocusKey[id] = focusKey
	d.byEntity[focusKey] = id
	d.incrementActiveCountLocked(focusKey)
	d.evictOverflowAnomaliesLocked()
	return ev
}

func (d *Detector) mergeIntoAnomalyLocked(ev *AnomalyEvent, rec *Record, c *detectionCandidate, focusKey string, now time.Time) *AnomalyEvent {
	ev.Sequence = d.seq
	ev.LastSeen = now
	ev.OccurrenceCount++
	escalateAnomalyIdentity(ev, rec, c)
	mergeMetadata(ev, c.metadata)
	if ev.CausalityHint == "" {
		ev.CausalityHint = firstNonEmpty(c.causalityHint, d.causalityHintLocked(focusKey, now))
	}
	enrichEntityFromRecord(&ev.Entity, &rec.Entity)
	item := evidenceFromRecord(rec, now)
	ev.Evidence = appendEvidence(ev.Evidence, &item)
	ev.Drilldowns = d.buildDrilldownsLocked(ev)
	return ev
}

func escalateAnomalyIdentity(ev *AnomalyEvent, rec *Record, c *detectionCandidate) {
	if c.severity > ev.Severity {
		ev.Severity = c.severity
		ev.Title = c.title
	}
	if ev.Status == AnomalyActive && (ev.OccurrenceCount >= 3 || c.severity >= SeverityCritical) {
		ev.Status = AnomalyEscalating
	}
	if !containsSignal(ev.AffectedSignals, rec.Signal) {
		appendCorroboratedDetector(ev, c.detector)
		ev.AffectedSignals = append(ev.AffectedSignals, rec.Signal)
		ev.Detector = "correlated_incident"
		ev.Confidence = combineCorroboratedConfidence(ev.Confidence, c.confidence)
		ev.Metadata["signal_count"] = strconv.Itoa(len(ev.AffectedSignals))
		ev.Title = fmt.Sprintf("Correlated %s incident on %s (%d signals)", ev.Severity.String(), entityDisplayName(&ev.Entity), len(ev.AffectedSignals))
	} else if c.detector != "" && c.detector != ev.Detector {
		appendCorroboratedDetector(ev, c.detector)
		ev.Confidence = combineCorroboratedConfidence(ev.Confidence, c.confidence)
	} else if c.confidence > ev.Confidence {
		ev.Confidence = math.Round(c.confidence*100) / 100
	}
	if ev.Summary == "" {
		ev.Summary = c.summary
	}
}

func mergeMetadata(ev *AnomalyEvent, incoming map[string]string) {
	if ev.Metadata == nil {
		ev.Metadata = make(map[string]string)
	}
	for k, v := range incoming {
		if v != "" {
			ev.Metadata[k] = v
		}
	}
}

func enrichEntityFromRecord(dst, src *EntityKey) {
	if dst.Pod == "" && src.Pod != "" {
		dst.Pod = src.Pod
	}
	if dst.Application == "" && src.Application != "" {
		dst.Application = src.Application
	}
}

func evidenceFromRecord(rec *Record, now time.Time) EvidenceItem {
	return EvidenceItem{
		Timestamp: now,
		Signal:    rec.Signal,
		Severity:  rec.Severity,
		Summary:   rec.Summary,
		Detail:    truncateText(rec.Body, 280),
		Source:    rec.Source,
		TraceID:   rec.TraceID,
	}
}

func (d *Detector) causalityHintLocked(focusKey string, now time.Time) string {
	rc, ok := d.rollouts.Get(focusKey)
	if !ok || now.Sub(rc.timestamp) > 15*time.Minute {
		return ""
	}
	mins := int(math.Max(1, math.Round(now.Sub(rc.timestamp).Minutes())))
	if rc.revision != "" {
		return fmt.Sprintf("Started ~%dm after rollout revision %s", mins, rc.revision)
	}
	return fmt.Sprintf("Started ~%dm after rollout: %s", mins, truncateText(rc.summary, 80))
}

// DashboardHint returns the registered Insights dashboard ID for app, if any.
func (d *Detector) DashboardHint(app string) string {
	if d == nil || app == "" {
		return ""
	}
	hinted, _ := d.dashboardMap.Get(strings.ToLower(strings.TrimSpace(app)))
	return hinted
}

// buildDrilldownsLocked constructs typed navigation links into App Health,
// Resources & Logs, Dashboards, Alerts, Events, Rollouts, and Clusters.
func (d *Detector) buildDrilldownsLocked(ev *AnomalyEvent) []DrilldownLink {
	links := make([]DrilldownLink, 0, 6)
	ns := ev.Entity.Namespace
	app := resolvedAppName(&ev.Entity)

	if ns != "" && app != "" {
		links = append(links, buildAppDrilldowns(ns, app, ev.Entity.Pod)...)
	}
	if dashLink, ok := d.buildDashboardDrilldownLocked(ev, ns, app); ok {
		links = append(links, dashLink)
	}
	links = append(links, buildInsightsPanelDrilldowns(ns, app, ev.Metadata["alert_rule_id"])...)
	if containsSignal(ev.AffectedSignals, SignalRollout) || ev.Detector == "k8s_rollout_stall" {
		links = append(links, DrilldownLink{Kind: DrilldownRollout, Label: "Rollouts", Href: "/dashboard/rollouts/", TargetID: app})
	}
	if ev.Detector == "k8s_node_pressure" || ev.Entity.Kind == "Node" {
		links = append(links, DrilldownLink{Kind: DrilldownCluster, Label: "Clusters", Href: "/dashboard/clusters/", TargetID: firstNonEmpty(ev.Entity.Cluster, "in-cluster")})
	}
	return links
}

func resolvedAppName(e *EntityKey) string {
	if e.Application != "" {
		return e.Application
	}
	if e.Kind != "" && e.Name != "" {
		return inferAppFromName(e.Kind, e.Name)
	}
	return ""
}

func buildAppDrilldowns(ns, app, pod string) []DrilldownLink {
	appQ := url.Values{"namespace": {ns}, "name": {app}, "tab": {"health"}}
	logsQ := url.Values{"namespace": {ns}, "name": {app}, "tab": {"resources"}}
	return []DrilldownLink{
		{Kind: DrilldownApplication, Label: "App health & metrics", Href: "/dashboard/application/?" + appQ.Encode(), TargetID: ns + "/" + app},
		{Kind: DrilldownLogs, Label: "Resources & logs", Href: "/dashboard/application/?" + logsQ.Encode(), TargetID: firstNonEmpty(pod, app)},
	}
}

func buildDashboardLink(dashID, ns, app string) (DrilldownLink, bool) {
	if dashID == "" {
		return DrilldownLink{}, false
	}
	vars := map[string]string{}
	if ns != "" {
		vars["namespace"] = ns
	}
	if app != "" {
		vars["service"] = app
	}
	q := url.Values{"dashboard": {dashID}}
	if len(vars) > 0 {
		if encoded, err := json.Marshal(vars); err == nil {
			q.Set("vars", string(encoded))
		}
	}
	return DrilldownLink{Kind: DrilldownDashboard, Label: "Dashboard", Href: "/dashboard/insights/?" + q.Encode(), TargetID: dashID}, true
}

func (d *Detector) buildDashboardDrilldownLocked(ev *AnomalyEvent, ns, app string) (DrilldownLink, bool) {
	hinted, _ := d.dashboardMap.Get(strings.ToLower(app))
	var fallbackHint string
	if hinted == "" {
		if ev.Entity.Kind == "Node" || ev.Detector == "k8s_node_pressure" {
			fallbackHint, _ = d.dashboardMap.Get("__node__")
		}
		if fallbackHint == "" {
			fallbackHint, _ = d.dashboardMap.Get("*")
		}
	}
	dashID := firstNonEmpty(ev.Metadata["dashboard_id"], hinted, fallbackHint, defaultDashboardID(ev))
	return buildDashboardLink(dashID, ns, app)
}

func buildInsightsPanelDrilldowns(ns, app, alertRuleID string) []DrilldownLink {
	alertsQ := url.Values{"panel": {"alerts"}}
	eventsQ := url.Values{"panel": {"events"}}
	if ns != "" && app != "" {
		alertsQ.Set("app", ns+"/"+app)
		eventsQ.Set("app", ns+"/"+app)
	}
	if alertRuleID != "" {
		alertsQ.Set("alert", alertRuleID)
	}
	return []DrilldownLink{
		{Kind: DrilldownAlerts, Label: "Alerts", Href: "/dashboard/insights/?" + alertsQ.Encode(), TargetID: firstNonEmpty(alertRuleID, ns+"/"+app)},
		{Kind: DrilldownEvents, Label: "Events", Href: "/dashboard/insights/?" + eventsQ.Encode(), TargetID: ns + "/" + app},
	}
}

func defaultDashboardID(ev *AnomalyEvent) string {
	if containsSignal(ev.AffectedSignals, SignalTrace) {
		return "tracing-alert-correlation"
	}
	if strings.Contains(strings.ToLower(ev.Entity.Application), "checkout") {
		return "checkout-api-overview"
	}
	if ev.Entity.Kind == "Node" || ev.Detector == "k8s_node_pressure" {
		return "kubernetes-cluster-overview"
	}
	return "service-overview"
}

func (d *Detector) evictOverflowAnomaliesLocked() {
	if len(d.anomalies) <= d.cfg.MaxAnomalies {
		return
	}
	victimID := d.selectAnomalyVictimLocked()
	if victimID == "" {
		return
	}
	ev := d.anomalies[victimID]
	fk := d.anomalyFocusKey[victimID]
	delete(d.anomalies, victimID)
	delete(d.anomalyFocusKey, victimID)
	if ev != nil {
		if fk == "" {
			fk = ev.Entity.FocusKey()
		}
		if ev.Status != AnomalyResolved {
			d.decrementActiveCountLocked(fk)
		}
		if d.byEntity[fk] == victimID {
			delete(d.byEntity, fk)
		}
	}
}

func (d *Detector) selectAnomalyVictimLocked() string {
	var victimID string
	var victimTime time.Time
	var victimSev Severity
	victimResolved := false
	for id, ev := range d.anomalies {
		resolved := ev.Status == AnomalyResolved
		if victimID == "" || isBetterAnomalyVictim(resolved, ev.Severity, ev.LastSeen, victimResolved, victimSev, victimTime) {
			victimID = id
			victimTime = ev.LastSeen
			victimSev = ev.Severity
			victimResolved = resolved
		}
	}
	return victimID
}

// isBetterAnomalyVictim prioritizes reclaiming Resolved anomalies first, then
// lowest severity (Info -> Warning -> Error -> Critical), then oldest LastSeen,
// so Warning noise across 30+ clusters can never evict active Critical incidents.
func isBetterAnomalyVictim(resolved bool, sev Severity, ts time.Time, bestResolved bool, bestSev Severity, bestTS time.Time) bool {
	if resolved != bestResolved {
		return resolved
	}
	if sev != bestSev {
		return sev < bestSev
	}
	return ts.Before(bestTS)
}

func appendEvidence(existing []EvidenceItem, item *EvidenceItem) []EvidenceItem {
	if n := len(existing); n > 0 && existing[n-1].Signal == item.Signal && existing[n-1].Summary == item.Summary {
		existing[n-1].Timestamp = item.Timestamp
		return existing
	}
	if len(existing) < maxEvidencePerAnomaly {
		return append(existing, *item)
	}
	// Shift left in place and zero tail so the backing array stays strictly
	// capped at maxEvidencePerAnomaly and never retains dropped string payloads.
	copy(existing, existing[1:])
	existing[len(existing)-1] = *item
	return existing
}

func compactMetadata(rec *Record, reason string) map[string]string {
	meta := make(map[string]string, 6)
	pairs := [][2]string{
		{"reason", reason},
		{"cluster", rec.Entity.Cluster},
		{"namespace", rec.Entity.Namespace},
		{"pod", rec.Entity.Pod},
		{"container", rec.Entity.Container},
		{"wire", string(rec.WireEncoding)},
		{"trace_id", rec.TraceID},
		{"alert_rule_id", rec.Labels["alert_rule_id"]},
		{"dashboard_id", rec.Labels["dashboard_id"]},
	}
	for _, kv := range pairs {
		if kv[1] != "" {
			meta[kv[0]] = kv[1]
		}
	}
	return meta
}

func entityDisplayName(e *EntityKey) string {
	app := firstNonEmpty(e.Application, e.Name, e.Pod, e.Namespace, e.Cluster)
	if e.Namespace != "" && app != "" && app != e.Namespace {
		return e.Namespace + "/" + app
	}
	return firstNonEmpty(app, "cluster")
}

// normalizeLogSignature lowers ASCII and replaces UUIDs, IPv4 addresses, hex
// identifiers, and numeric literals with placeholders in a single O(N) pass
// without regexp backtracking or intermediate string allocations.
func normalizeLogSignature(line string) string {
	s := strings.TrimSpace(line)
	if s == "" {
		return ""
	}
	var stackBuf [192]byte
	out := stackBuf[:0]
	for i := 0; i < len(s) && len(out) < 168; {
		if repl, next := matchLogToken(s, i); next > i {
			out = append(out, repl...)
			i = next
			continue
		}
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out = append(out, c)
		i++
	}
	res := string(out)
	if len(res) > 160 {
		return truncateUTF8Prefix(res, 160)
	}
	return res
}

func matchLogToken(s string, i int) (repl string, next int) {
	if isUUIDAt(s, i) {
		return "<uuid>", i + 36
	}
	if i > 0 && isWordByte(s[i-1]) {
		return "", i
	}
	if end := matchIPv4At(s, i); end > i {
		return "<ip>", end
	}
	if end := matchHexTokenAt(s, i); end > i {
		return "<hex>", end
	}
	if end := matchNumberTokenAt(s, i); end > i {
		return "<n>", end
	}
	return "", i
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isHexByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func isDigitByte(b byte) bool {
	return b >= '0' && b <= '9'
}

func isWordBoundary(s string, p int) bool {
	return p >= len(s) || !isWordByte(s[p])
}

func scanDigits(s string, p, maxLen int) int {
	end := len(s)
	if maxLen > 0 && p+maxLen < end {
		end = p + maxLen
	}
	for p < end && isDigitByte(s[p]) {
		p++
	}
	return p
}

func scanHexBytes(s string, p int) int {
	for p < len(s) && isHexByte(s[p]) {
		p++
	}
	return p
}

func isUUIDAt(s string, i int) bool {
	if i+36 > len(s) {
		return false
	}
	return isHexSpan(s, i, 8) && s[i+8] == '-' &&
		isHexSpan(s, i+9, 4) && s[i+13] == '-' &&
		isHexSpan(s, i+14, 4) && s[i+18] == '-' &&
		isHexSpan(s, i+19, 4) && s[i+23] == '-' &&
		isHexSpan(s, i+24, 12)
}

func isHexSpan(s string, start, length int) bool {
	for k := range length {
		if !isHexByte(s[start+k]) {
			return false
		}
	}
	return true
}

func matchIPv4At(s string, i int) int {
	p := i
	for octet := range 4 {
		next := scanDigits(s, p, 3)
		if next == p {
			return i
		}
		p = next
		if octet < 3 {
			if p >= len(s) || s[p] != '.' {
				return i
			}
			p++
		}
	}
	p = matchOptionalPort(s, p)
	if !isWordBoundary(s, p) {
		return i
	}
	return p
}

func matchOptionalPort(s string, p int) int {
	if p >= len(s) || s[p] != ':' {
		return p
	}
	next := scanDigits(s, p+1, 0)
	if next > p+1 {
		return next
	}
	return p
}

func matchHexTokenAt(s string, i int) int {
	if isHexPrefixAt(s, i) {
		p := scanHexBytes(s, i+3)
		if isWordBoundary(s, p) {
			return p
		}
		return i
	}
	p := scanHexBytes(s, i)
	if p-i >= 16 && isWordBoundary(s, p) {
		return p
	}
	return i
}

func isHexPrefixAt(s string, i int) bool {
	return i+2 < len(s) && s[i] == '0' && (s[i+1] == 'x' || s[i+1] == 'X') && isHexByte(s[i+2])
}

func matchNumberTokenAt(s string, i int) int {
	p := scanDigits(s, i, 0)
	if p == i {
		return i
	}
	if p+1 < len(s) && s[p] == '.' && isDigitByte(s[p+1]) {
		p = scanDigits(s, p+2, 0)
	}
	if !isWordBoundary(s, p) {
		return i
	}
	return p
}

func looksLikeSevereException(s string) bool {
	return bytesContainsAnyFoldASCII(s, severeExceptionTokenBytes)
}

func containsAny(haystack string, tokens []string) bool {
	for _, tok := range tokens {
		if strings.Contains(haystack, tok) {
			return true
		}
	}
	return false
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func containsSignal(signals []SignalKind, target SignalKind) bool {
	for _, s := range signals {
		if s == target {
			return true
		}
	}
	return false
}

// truncateUTF8Prefix returns the longest prefix of s whose byte length is at
// most maxBytes without ever splitting a multi-byte UTF-8 rune, ensuring the
// result is always valid UTF-8 for strict protobuf marshaling.
func truncateUTF8Prefix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return sanitizeUTF8(s)
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return sanitizeUTF8(s[:cut])
}

func sanitizeUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}

func truncateText(s string, maxLen int) string {
	if len(s) <= maxLen {
		return sanitizeUTF8(s)
	}
	return truncateUTF8Prefix(s, maxLen) + "…"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func formatFloat(v float64) string {
	if math.Abs(v) >= 100 {
		return fmt.Sprintf("%.1f", v)
	}
	if math.Abs(v) >= 1 {
		return fmt.Sprintf("%.2f", v)
	}
	return fmt.Sprintf("%.3f", v)
}
