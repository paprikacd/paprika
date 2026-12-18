package stream

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxActiveRolloutWatches  = 128
	defaultRolloutWatchTTL   = 30 * time.Minute
	maxStableLogSigsPerWatch = 64
	maxCanaryNovelPerWatch   = 32
	rollbackScoreThreshold   = 50.0
	holdScoreThreshold       = 80.0
)

// RolloutVerdict is the sub-second forensic verdict produced by RolloutGuardian
// comparing live canary pods against stable baseline pods.
type RolloutVerdict string

const (
	VerdictHealthy  RolloutVerdict = "healthy"
	VerdictHold     RolloutVerdict = "hold"
	VerdictRollback RolloutVerdict = "rollback"
)

// RolloutWatchRequest registers (or updates) an active canary-vs-stable
// streaming guard for a Rollout or Release.
type RolloutWatchRequest struct {
	Cluster        string
	Namespace      string
	RolloutName    string
	Application    string
	CanaryRevision string
	CanarySelector string // pod name token or label value identifying canary pods (default "canary")
	StableSelector string // optional pod token identifying stable pods
	CanaryWeight   int32
	TTL            time.Duration
}

// RolloutSignalDelta captures the live 4-signal differential between canary and
// stable cohorts within the same rollout window.
type RolloutSignalDelta struct {
	CanaryLogErrors         uint32              `json:"canaryLogErrors"`
	StableLogErrors         uint32              `json:"stableLogErrors"`
	NovelCanaryLogTemplates []NovelLogSignature `json:"novelCanaryLogTemplates,omitempty"`
	CanaryK8sFailures       uint32              `json:"canaryK8sFailures"`
	StableK8sFailures       uint32              `json:"stableK8sFailures"`
	CanaryTraceErrors       uint32              `json:"canaryTraceErrors"`
	StableTraceErrors       uint32              `json:"stableTraceErrors"`
	CanaryTraceLatencyMs    float64             `json:"canaryTraceLatencyMs"`
	StableTraceLatencyMs    float64             `json:"stableTraceLatencyMs"`
	CanaryMetricMaxZ        float64             `json:"canaryMetricMaxZ"`
	StableMetricMaxZ        float64             `json:"stableMetricMaxZ"`
}

// RolloutGuardStatus is an immutable snapshot of one guarded rollout's live
// canary-vs-stable verdict, forensic score, evidence reasons, and linked
// Flight Recorder capsule / Wave Circuit-Breaker IDs.
type RolloutGuardStatus struct {
	ID             string             `json:"id"`
	Cluster        string             `json:"cluster"`
	Namespace      string             `json:"namespace"`
	RolloutName    string             `json:"rolloutName"`
	Application    string             `json:"application"`
	CanaryRevision string             `json:"canaryRevision,omitempty"`
	CanaryWeight   int32              `json:"canaryWeight"`
	Verdict        RolloutVerdict     `json:"verdict"`
	Score          float64            `json:"score"`
	Reasons        []string           `json:"reasons,omitempty"`
	Delta          RolloutSignalDelta `json:"delta"`
	CapsuleID      string             `json:"capsuleId,omitempty"`
	WaveBreakerID  string             `json:"waveBreakerId,omitempty"`
	StartedAt      time.Time          `json:"startedAt"`
	UpdatedAt      time.Time          `json:"updatedAt"`
	ExpiresAt      time.Time          `json:"expiresAt"`
	Active         bool               `json:"active"`
}

// Clone returns a deep copy of RolloutGuardStatus.
func (s *RolloutGuardStatus) Clone() RolloutGuardStatus {
	out := *s
	if len(s.Reasons) > 0 {
		out.Reasons = append([]string(nil), s.Reasons...)
	}
	if len(s.Delta.NovelCanaryLogTemplates) > 0 {
		out.Delta.NovelCanaryLogTemplates = append([]NovelLogSignature(nil), s.Delta.NovelCanaryLogTemplates...)
	}
	return out
}

type rolloutWatchState struct {
	mu             sync.Mutex
	id             string
	focusKey       string
	cluster        string
	namespace      string
	rolloutName    string
	application    string
	canaryRevision string
	canarySelector string
	stableSelector string
	canaryWeight   int32

	verdict       RolloutVerdict
	score         float64
	reasons       []string
	capsuleID     string
	waveBreakerID string
	startedAt     time.Time
	updatedAt     time.Time
	expiresAt     time.Time
	active        bool
	pinHeld       bool

	canaryLogErrors uint32
	stableLogErrors uint32
	stableLogSigs   map[string]struct{}
	canaryNovelLogs map[string]*NovelLogSignature
	canaryK8sFails  uint32
	stableK8sFails  uint32
	canaryTraceErrs uint32
	stableTraceErrs uint32
	canaryLatEWMA   float64
	stableLatEWMA   float64
	canaryMaxZ      float64
	stableMaxZ      float64
}

// RolloutVerdictCallback receives verdict escalations (Healthy -> Hold/Rollback).
type RolloutVerdictCallback func(status *RolloutGuardStatus)

// RolloutGuardian performs sub-second live canary-vs-baseline differential
// analysis across logs, Kubernetes events/resources, traces, and metrics.
// It auto-pins guarded rollouts in AttentionController (releasing pins cleanly
// on completion/expiration), triggers Black-Box Flight Recorder captures on
// regressions, and trips multi-cluster Wave Circuit-Breakers on rollbacks.
type RolloutGuardian struct {
	nowFn     func() time.Time
	attention *AttentionController
	recorder  *FlightRecorder
	breakers  *WaveBreakerManager
	clusters  func() []string
	onVerdict func(RolloutVerdict)

	watches     sync.Map // focusKey -> *rolloutWatchState
	byID        sync.Map // id -> *rolloutWatchState
	activeCount atomic.Int64
	verdictSink atomic.Pointer[RolloutVerdictCallback]
}

// NewRolloutGuardian creates a bounded streaming rollout canary judge.
func NewRolloutGuardian(
	attention *AttentionController,
	recorder *FlightRecorder,
	breakers *WaveBreakerManager,
	nowFn func() time.Time,
	clustersFn func() []string,
	onVerdict func(RolloutVerdict),
) *RolloutGuardian {
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &RolloutGuardian{
		nowFn:     nowFn,
		attention: attention,
		recorder:  recorder,
		breakers:  breakers,
		clusters:  clustersFn,
		onVerdict: onVerdict,
	}
}

// SetVerdictSink installs an optional callback notified when a guarded rollout
// escalates to Hold or Rollback.
func (g *RolloutGuardian) SetVerdictSink(fn RolloutVerdictCallback) {
	if g == nil {
		return
	}
	if fn == nil {
		g.verdictSink.Store(nil)
		return
	}
	g.verdictSink.Store(&fn)
}

// StartWatch starts or updates a live canary-vs-baseline guard for req and
// acquires a refcounted FocusHot capture pin in AttentionController.
func (g *RolloutGuardian) StartWatch(req *RolloutWatchRequest) RolloutGuardStatus {
	if g == nil || req == nil {
		return RolloutGuardStatus{}
	}
	now := g.nowFn()
	norm := normalizeRolloutWatchRequest(req)
	focusKey := (&EntityKey{Cluster: norm.Cluster, Namespace: norm.Namespace, Application: norm.Application}).FocusKey()

	if existing := g.loadWatch(focusKey); existing != nil {
		return g.refreshExistingWatch(existing, &norm, now)
	}
	if g.activeCount.Load() >= maxActiveRolloutWatches {
		g.Sweep()
	}

	w := newRolloutWatchState(&norm, focusKey, now)
	actual, loaded := g.watches.LoadOrStore(focusKey, w)
	if loaded {
		if existing, ok := actual.(*rolloutWatchState); ok && existing != nil {
			return g.refreshExistingWatch(existing, &norm, now)
		}
	}
	g.byID.Store(w.id, w)
	g.activeCount.Add(1)
	g.acquireWatchPin(w)
	if g.onVerdict != nil {
		g.onVerdict(VerdictHealthy)
	}
	return g.snapshotWatch(w)
}

// CompleteWatch marks a rollout guard finished and releases its FocusHot pin
// immediately (preventing pin leaks once a canary promotes or aborts).
func (g *RolloutGuardian) CompleteWatch(cluster, namespace, appOrRollout string) bool {
	if g == nil {
		return false
	}
	fk := (&EntityKey{Cluster: canonicalCluster(cluster), Namespace: namespace, Application: appOrRollout}).FocusKey()
	w := g.loadWatch(fk)
	if w == nil {
		w = g.findWatchByRolloutName(canonicalCluster(cluster), namespace, appOrRollout)
	}
	if w == nil {
		return false
	}
	g.deactivateWatch(w)
	return true
}

// Close releases all active rollout pins and clears watch maps cleanly.
func (g *RolloutGuardian) Close() {
	if g == nil {
		return
	}
	g.watches.Range(func(_, v any) bool {
		if w, ok := v.(*rolloutWatchState); ok && w != nil {
			g.deactivateWatch(w)
		}
		return true
	})
}

// ObserveRecord inspects every ingested stream record in O(1) when active
// rollouts exist (and auto-enrolls progressing SignalRollout records).
func (g *RolloutGuardian) ObserveRecord(rec *Record) {
	if g == nil || rec == nil {
		return
	}
	if rec.Signal == SignalRollout {
		g.maybeAutoStartFromRolloutRecord(rec)
	}
	if g.activeCount.Load() <= 0 {
		return
	}
	w := g.loadWatch(rec.Entity.FocusKey())
	if w == nil {
		return
	}
	now := rec.Timestamp
	if now.IsZero() {
		now = g.nowFn()
	}
	g.applyRecordToWatch(w, rec, now)
}

// EvaluateVerdict implements the controller-facing RolloutStreamGuardian query
// seam: returns ("healthy"|"hold"|"rollback", reason, capsuleID).
func (g *RolloutGuardian) EvaluateVerdict(cluster, namespace, appOrRollout string) (verdict RolloutVerdict, reason, capsuleID string) {
	if g == nil {
		return VerdictHealthy, "", ""
	}
	fk := (&EntityKey{Cluster: canonicalCluster(cluster), Namespace: namespace, Application: appOrRollout}).FocusKey()
	w := g.loadWatch(fk)
	if w == nil {
		w = g.findWatchByRolloutName(canonicalCluster(cluster), namespace, appOrRollout)
	}
	if w == nil {
		return VerdictHealthy, "", ""
	}
	snap := g.snapshotWatch(w)
	if !snap.Active {
		return VerdictHealthy, "", ""
	}
	return snap.Verdict, strings.Join(snap.Reasons, "; "), snap.CapsuleID
}

// EnsureRolloutWatch implements the controller-facing auto-pinning hook called
// by RolloutReconciler while a canary or blue-green rollout is progressing.
func (g *RolloutGuardian) EnsureRolloutWatch(cluster, namespace, rolloutName, application, stableSelector, canarySelector, revision string) {
	if g == nil {
		return
	}
	app := firstNonEmpty(application, rolloutName)
	_ = g.StartWatch(&RolloutWatchRequest{
		Cluster:        canonicalCluster(cluster),
		Namespace:      namespace,
		RolloutName:    rolloutName,
		Application:    app,
		CanaryRevision: revision,
		CanarySelector: firstNonEmpty(canarySelector, "canary"),
		StableSelector: stableSelector,
	})
}

// Active returns all active rollout guard statuses sorted by worst verdict,
// lowest health score, and recency.
func (g *RolloutGuardian) Active() []RolloutGuardStatus {
	if g == nil {
		return nil
	}
	now := g.nowFn()
	var out []RolloutGuardStatus
	g.watches.Range(func(_, v any) bool {
		w, ok := v.(*rolloutWatchState)
		if !ok || w == nil {
			return true
		}
		w.mu.Lock()
		expired := !w.active || !now.Before(w.expiresAt)
		w.mu.Unlock()
		if expired {
			g.deactivateWatch(w)
			return true
		}
		out = append(out, g.snapshotWatch(w))
		return true
	})
	sort.Slice(out, func(i, j int) bool {
		if verdictSeverityRank(out[i].Verdict) != verdictSeverityRank(out[j].Verdict) {
			return verdictSeverityRank(out[i].Verdict) > verdictSeverityRank(out[j].Verdict)
		}
		if out[i].Score != out[j].Score {
			return out[i].Score < out[j].Score
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

// Sweep expires stale rollout guards and releases their AttentionController pins.
func (g *RolloutGuardian) Sweep() int {
	if g == nil {
		return 0
	}
	now := g.nowFn()
	purged := 0
	g.watches.Range(func(_, v any) bool {
		w, ok := v.(*rolloutWatchState)
		if !ok || w == nil {
			return true
		}
		w.mu.Lock()
		expired := !w.active || !now.Before(w.expiresAt)
		w.mu.Unlock()
		if expired {
			g.deactivateWatch(w)
			purged++
		}
		return true
	})
	return purged
}

func (g *RolloutGuardian) maybeAutoStartFromRolloutRecord(rec *Record) {
	phase := strings.ToLower(rec.Labels["phase"])
	if phase == "completed" || phase == "healthy" {
		g.CompleteWatch(rec.Entity.Cluster, rec.Entity.Namespace, resolvedAppName(&rec.Entity))
		return
	}
	if g.activeCount.Load() >= maxActiveRolloutWatches {
		return
	}
	app := resolvedAppName(&rec.Entity)
	if app == "" || rec.Entity.Namespace == "" {
		return
	}
	weight := parseWeightLabel(rec.Labels["weight"])
	_ = g.StartWatch(&RolloutWatchRequest{
		Cluster:        canonicalCluster(rec.Entity.Cluster),
		Namespace:      rec.Entity.Namespace,
		RolloutName:    firstNonEmpty(rec.Entity.Name, app),
		Application:    app,
		CanaryRevision: rec.Labels["revision"],
		CanarySelector: "canary",
		CanaryWeight:   weight,
	})
}

func (g *RolloutGuardian) applyRecordToWatch(w *rolloutWatchState, rec *Record, now time.Time) {
	snap, escalated, needsCapsule, needsBreaker, ok := g.scoreWatchRecord(w, rec, now)
	if !ok {
		return
	}
	if needsCapsule || needsBreaker {
		g.handleVerdictSideEffects(w, &snap, needsCapsule, needsBreaker)
	}
	if escalated {
		g.emitVerdictEscalation(&snap)
	}
}

func (g *RolloutGuardian) scoreWatchRecord(w *rolloutWatchState, rec *Record, now time.Time) (snap RolloutGuardStatus, escalated, needsCapsule, needsBreaker, ok bool) {
	w.mu.Lock()
	if !w.active || !now.Before(w.expiresAt) {
		w.mu.Unlock()
		g.deactivateWatch(w)
		return RolloutGuardStatus{}, false, false, false, false
	}
	cohort := classifyRolloutCohort(rec, w.canarySelector, w.stableSelector, w.canaryRevision)
	if cohort == cohortUnknown {
		w.mu.Unlock()
		return RolloutGuardStatus{}, false, false, false, false
	}
	updateWatchSignalsLocked(w, rec, cohort, now)
	prevVerdict := w.verdict
	w.score, w.verdict, w.reasons = evaluateRolloutScoreLocked(w)
	w.updatedAt = now
	escalated = verdictSeverityRank(w.verdict) > verdictSeverityRank(prevVerdict)
	needsCapsule = (w.verdict == VerdictHold || w.verdict == VerdictRollback) && w.capsuleID == ""
	needsBreaker = w.verdict == VerdictRollback && w.waveBreakerID == ""
	snap = buildRolloutGuardStatusLocked(w)
	w.mu.Unlock()
	return snap, escalated, needsCapsule, needsBreaker, true
}

func (g *RolloutGuardian) emitVerdictEscalation(snap *RolloutGuardStatus) {
	if g.onVerdict != nil {
		g.onVerdict(snap.Verdict)
	}
	if sinkPtr := g.verdictSink.Load(); sinkPtr != nil && *sinkPtr != nil {
		cp := snap.Clone()
		(*sinkPtr)(&cp)
	}
}

func (g *RolloutGuardian) handleVerdictSideEffects(w *rolloutWatchState, snap *RolloutGuardStatus, needsCapsule, needsBreaker bool) {
	var capID, breakerID string
	if needsCapsule {
		capID = g.triggerGuardCapsule(snap)
		if capID != "" {
			snap.CapsuleID = capID
		}
	}
	if needsBreaker {
		breakerID = g.tripGuardWaveBreaker(snap)
	}
	attachGuardArtifacts(w, capID, breakerID)
}

func (g *RolloutGuardian) triggerGuardCapsule(snap *RolloutGuardStatus) string {
	if g.recorder == nil {
		return ""
	}
	sev := SeverityError
	if snap.Verdict == VerdictRollback {
		sev = SeverityCritical
	}
	sum, err := g.recorder.Trigger(&CaptureTriggerRequest{
		TriggerKind:   TriggerAppFailure,
		TriggerReason: fmt.Sprintf("Rollout Guardian %s (%s): %s", strings.ToUpper(string(snap.Verdict)), snap.CanaryRevision, strings.Join(snap.Reasons, "; ")),
		Entity: EntityKey{
			Cluster:     snap.Cluster,
			Namespace:   snap.Namespace,
			Application: snap.Application,
			Kind:        "Rollout",
			Name:        snap.RolloutName,
		},
		Severity: sev,
		Title:    fmt.Sprintf("Rollout Guardian %s on %s/%s (%s)", strings.ToUpper(string(snap.Verdict)), snap.Namespace, snap.Application, firstNonEmpty(snap.CanaryRevision, "canary")),
	})
	if err != nil {
		return ""
	}
	return sum.ID
}

func (g *RolloutGuardian) tripGuardWaveBreaker(snap *RolloutGuardStatus) string {
	if g.breakers == nil {
		return ""
	}
	var attached []string
	if g.clusters != nil {
		attached = g.clusters()
	}
	return g.breakers.TripFromRollout(snap, attached).ID
}

func attachGuardArtifacts(w *rolloutWatchState, capID, breakerID string) {
	if capID == "" && breakerID == "" {
		return
	}
	w.mu.Lock()
	if w.capsuleID == "" && capID != "" {
		w.capsuleID = capID
	}
	if w.waveBreakerID == "" && breakerID != "" {
		w.waveBreakerID = breakerID
	}
	w.mu.Unlock()
}

type rolloutCohort uint8

const (
	cohortUnknown rolloutCohort = iota
	cohortStable
	cohortCanary
)

func classifyRolloutCohort(rec *Record, canarySel, stableSel, canaryRev string) rolloutCohort {
	if isCanaryLabeled(rec, canaryRev) {
		return cohortCanary
	}
	haystack := strings.ToLower(rec.Entity.Pod + " " + rec.Entity.Name + " " + rec.Summary)
	if canarySel != "" && strings.Contains(haystack, canarySel) {
		return cohortCanary
	}
	if stableSel != "" && strings.Contains(haystack, stableSel) {
		return cohortStable
	}
	if rec.Entity.Pod != "" || isTelemetryCohortSignal(rec.Signal) {
		return cohortStable
	}
	return cohortUnknown
}

func isTelemetryCohortSignal(sig SignalKind) bool {
	switch sig {
	case SignalLog, SignalMetric, SignalTrace, SignalK8sEvent, SignalK8sResource:
		return true
	case SignalAlert, SignalRollout, SignalAnomaly:
		return false
	default:
		return false
	}
}

func isCanaryLabeled(rec *Record, canaryRev string) bool {
	if len(rec.Labels) == 0 {
		return false
	}
	if strings.EqualFold(rec.Labels["role"], "canary") || strings.EqualFold(rec.Labels["track"], "canary") || strings.EqualFold(rec.Labels["cohort"], "canary") {
		return true
	}
	return canaryRev != "" && strings.EqualFold(rec.Labels["revision"], canaryRev)
}

func updateWatchSignalsLocked(w *rolloutWatchState, rec *Record, cohort rolloutCohort, now time.Time) {
	switch rec.Signal {
	case SignalLog:
		observeWatchLogLocked(w, rec, cohort, now)
	case SignalK8sEvent, SignalK8sResource:
		observeWatchK8sLocked(w, rec, cohort)
	case SignalTrace:
		observeWatchTraceLocked(w, rec, cohort)
	case SignalMetric:
		observeWatchMetricLocked(w, rec, cohort)
	case SignalRollout, SignalAlert, SignalAnomaly:
		// Handled via dedicated auto-start / anomaly detector paths.
	}
}

func observeWatchLogLocked(w *rolloutWatchState, rec *Record, cohort rolloutCohort, now time.Time) {
	if rec.Severity < SeverityError {
		return
	}
	sig := normalizeLogSignature(firstNonEmpty(rec.Summary, rec.Body))
	if cohort == cohortStable {
		w.stableLogErrors++
		if sig != "" && len(w.stableLogSigs) < maxStableLogSigsPerWatch {
			w.stableLogSigs[sig] = struct{}{}
			delete(w.canaryNovelLogs, sig)
		}
		return
	}
	w.canaryLogErrors++
	if sig == "" {
		return
	}
	if _, knownStable := w.stableLogSigs[sig]; knownStable {
		return
	}
	if existing, ok := w.canaryNovelLogs[sig]; ok {
		existing.Count++
		existing.LastSeen = now
		return
	}
	if len(w.canaryNovelLogs) < maxCanaryNovelPerWatch {
		w.canaryNovelLogs[sig] = &NovelLogSignature{
			Hash:      shortHash(sig)[:10],
			Template:  sig,
			Sample:    truncateText(firstNonEmpty(rec.Summary, rec.Body), 160),
			Count:     1,
			FirstSeen: now,
			LastSeen:  now,
		}
	}
}

func observeWatchK8sLocked(w *rolloutWatchState, rec *Record, cohort rolloutCohort) {
	if rec.Severity < SeverityWarning {
		return
	}
	low := strings.ToLower(rec.Summary + " " + rec.Labels["reason"])
	if !containsAny(low, []string{"oomkilled", "crashloopbackoff", "unhealthy", "backoff", "imagepullbackoff", "failed"}) {
		return
	}
	if cohort == cohortCanary {
		w.canaryK8sFails++
	} else {
		w.stableK8sFails++
	}
}

func observeWatchTraceLocked(w *rolloutWatchState, rec *Record, cohort rolloutCohort) {
	if cohort == cohortCanary {
		if rec.Severity >= SeverityError {
			w.canaryTraceErrs++
		}
		if rec.SpanDurationMs > 0 {
			w.canaryLatEWMA = blendEWMA(w.canaryLatEWMA, rec.SpanDurationMs)
		}
		return
	}
	if rec.Severity >= SeverityError {
		w.stableTraceErrs++
	}
	if rec.SpanDurationMs > 0 {
		w.stableLatEWMA = blendEWMA(w.stableLatEWMA, rec.SpanDurationMs)
	}
}

func observeWatchMetricLocked(w *rolloutWatchState, rec *Record, cohort rolloutCohort) {
	if rec.Metric == nil {
		return
	}
	absZ := math.Abs(rec.Metric.ZScore)
	if absZ == 0 && rec.Severity >= SeverityError {
		absZ = 4.5
	}
	if cohort == cohortCanary {
		if absZ > w.canaryMaxZ {
			w.canaryMaxZ = absZ
		}
	} else if absZ > w.stableMaxZ {
		w.stableMaxZ = absZ
	}
}

func blendEWMA(prev, sample float64) float64 {
	if prev <= 0 {
		return sample
	}
	return 0.25*sample + 0.75*prev
}

func evaluateRolloutScoreLocked(w *rolloutWatchState) (score float64, verdict RolloutVerdict, reasons []string) {
	score = 100.0
	if w.canaryK8sFails > w.stableK8sFails {
		diff := w.canaryK8sFails - w.stableK8sFails
		score -= min(float64(diff)*32.0, 68.0)
		reasons = append(reasons, fmt.Sprintf("Canary K8s/probe failures: %d vs stable %d", w.canaryK8sFails, w.stableK8sFails))
	}
	if novel := len(w.canaryNovelLogs); novel > 0 {
		score -= min(float64(novel)*20.0, 56.0)
		reasons = append(reasons, fmt.Sprintf("%d novel canary-only error template(s) (0 on stable)", novel))
	}
	score, reasons = applyTraceDifferentialScore(w, score, reasons)
	score, reasons = applyMetricDifferentialScore(w, score, reasons)

	score = max(math.Round(score*10)/10, 0)
	switch {
	case score < rollbackScoreThreshold || (w.canaryK8sFails >= 2 && w.stableK8sFails == 0):
		return score, VerdictRollback, reasons
	case score < holdScoreThreshold:
		return score, VerdictHold, reasons
	default:
		return score, VerdictHealthy, reasons
	}
}

func applyTraceDifferentialScore(w *rolloutWatchState, score float64, reasons []string) (nextScore float64, nextReasons []string) {
	if w.canaryTraceErrs > w.stableTraceErrs+1 {
		score -= 26.0
		reasons = append(reasons, fmt.Sprintf("Canary trace errors: %d vs stable %d", w.canaryTraceErrs, w.stableTraceErrs))
	}
	if w.canaryLatEWMA >= 250 && w.stableLatEWMA > 0 && w.canaryLatEWMA >= w.stableLatEWMA*2.2 {
		ratio := w.canaryLatEWMA / w.stableLatEWMA
		score -= 24.0
		reasons = append(reasons, fmt.Sprintf("Canary latency %.0fms vs stable %.0fms (%.1fx)", w.canaryLatEWMA, w.stableLatEWMA, ratio))
	}
	return score, reasons
}

func applyMetricDifferentialScore(w *rolloutWatchState, score float64, reasons []string) (nextScore float64, nextReasons []string) {
	if w.canaryMaxZ >= 4.0 && w.stableMaxZ < 2.5 {
		score -= 28.0
		reasons = append(reasons, fmt.Sprintf("Canary metric spike %.1fσ vs stable %.1fσ", w.canaryMaxZ, w.stableMaxZ))
	} else if w.canaryMaxZ >= 3.0 && w.stableMaxZ < 2.0 {
		score -= 16.0
		reasons = append(reasons, fmt.Sprintf("Canary metric drift %.1fσ vs stable %.1fσ", w.canaryMaxZ, w.stableMaxZ))
	}
	return score, reasons
}

func normalizeRolloutWatchRequest(req *RolloutWatchRequest) RolloutWatchRequest {
	c := *req
	c.Cluster = canonicalCluster(c.Cluster)
	c.Application = firstNonEmpty(c.Application, c.RolloutName)
	c.RolloutName = firstNonEmpty(c.RolloutName, c.Application)
	c.CanarySelector = strings.ToLower(strings.TrimSpace(firstNonEmpty(c.CanarySelector, "canary")))
	c.StableSelector = strings.ToLower(strings.TrimSpace(c.StableSelector))
	if c.TTL <= 0 {
		c.TTL = defaultRolloutWatchTTL
	}
	return c
}

func newRolloutWatchState(req *RolloutWatchRequest, focusKey string, now time.Time) *rolloutWatchState {
	return &rolloutWatchState{
		id:              "guard-" + shortHash(focusKey + "|" + req.RolloutName)[:10],
		focusKey:        focusKey,
		cluster:         req.Cluster,
		namespace:       req.Namespace,
		rolloutName:     req.RolloutName,
		application:     req.Application,
		canaryRevision:  req.CanaryRevision,
		canarySelector:  req.CanarySelector,
		stableSelector:  req.StableSelector,
		canaryWeight:    req.CanaryWeight,
		verdict:         VerdictHealthy,
		score:           100.0,
		startedAt:       now,
		updatedAt:       now,
		expiresAt:       now.Add(req.TTL),
		active:          true,
		stableLogSigs:   make(map[string]struct{}, 16),
		canaryNovelLogs: make(map[string]*NovelLogSignature, 8),
	}
}

func (g *RolloutGuardian) refreshExistingWatch(w *rolloutWatchState, req *RolloutWatchRequest, now time.Time) RolloutGuardStatus {
	w.mu.Lock()
	if req.CanaryRevision != "" && req.CanaryRevision != w.canaryRevision {
		w.canaryRevision = req.CanaryRevision
	}
	if req.CanaryWeight > 0 {
		w.canaryWeight = req.CanaryWeight
	}
	w.expiresAt = now.Add(req.TTL)
	w.updatedAt = now
	w.active = true
	snap := buildRolloutGuardStatusLocked(w)
	w.mu.Unlock()
	g.acquireWatchPin(w)
	return snap
}

func (g *RolloutGuardian) acquireWatchPin(w *rolloutWatchState) {
	if g.attention == nil || w == nil {
		return
	}
	w.mu.Lock()
	needPin := !w.pinHeld && w.active
	if needPin {
		w.pinHeld = true
	}
	cluster, ns, app := w.cluster, w.namespace, w.application
	w.mu.Unlock()
	if needPin {
		g.attention.AcquireCapturePin(cluster, ns, app)
	}
}

func (g *RolloutGuardian) deactivateWatch(w *rolloutWatchState) {
	w.mu.Lock()
	wasActive := w.active
	releasePin := w.pinHeld
	w.active = false
	w.pinHeld = false
	focusKey, id := w.focusKey, w.id
	cluster, ns, app := w.cluster, w.namespace, w.application
	w.stableLogSigs = nil
	w.canaryNovelLogs = nil
	w.mu.Unlock()

	if g.watches.CompareAndDelete(focusKey, w) {
		g.activeCount.Add(-1)
	}
	g.byID.CompareAndDelete(id, w)
	if releasePin && g.attention != nil {
		g.attention.ReleaseCapturePin(cluster, ns, app)
	}
	_ = wasActive
}

func (g *RolloutGuardian) loadWatch(focusKey string) *rolloutWatchState {
	raw, ok := g.watches.Load(focusKey)
	if !ok {
		return nil
	}
	w, ok := raw.(*rolloutWatchState)
	if !ok {
		return nil
	}
	return w
}

func (g *RolloutGuardian) findWatchByRolloutName(cluster, namespace, name string) *rolloutWatchState {
	var found *rolloutWatchState
	g.watches.Range(func(_, v any) bool {
		w, ok := v.(*rolloutWatchState)
		if !ok || w == nil {
			return true
		}
		if strings.EqualFold(w.cluster, cluster) && strings.EqualFold(w.namespace, namespace) &&
			(strings.EqualFold(w.rolloutName, name) || strings.EqualFold(w.application, name)) {
			found = w
			return false
		}
		return true
	})
	return found
}

func (g *RolloutGuardian) snapshotWatch(w *rolloutWatchState) RolloutGuardStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	return buildRolloutGuardStatusLocked(w)
}

func buildRolloutGuardStatusLocked(w *rolloutWatchState) RolloutGuardStatus {
	return RolloutGuardStatus{
		ID:             w.id,
		Cluster:        w.cluster,
		Namespace:      w.namespace,
		RolloutName:    w.rolloutName,
		Application:    w.application,
		CanaryRevision: w.canaryRevision,
		CanaryWeight:   w.canaryWeight,
		Verdict:        w.verdict,
		Score:          w.score,
		Reasons:        append([]string(nil), w.reasons...),
		Delta: RolloutSignalDelta{
			CanaryLogErrors:         w.canaryLogErrors,
			StableLogErrors:         w.stableLogErrors,
			NovelCanaryLogTemplates: sortedNovelLogs(w.canaryNovelLogs),
			CanaryK8sFailures:       w.canaryK8sFails,
			StableK8sFailures:       w.stableK8sFails,
			CanaryTraceErrors:       w.canaryTraceErrs,
			StableTraceErrors:       w.stableTraceErrs,
			CanaryTraceLatencyMs:    math.Round(w.canaryLatEWMA*10) / 10,
			StableTraceLatencyMs:    math.Round(w.stableLatEWMA*10) / 10,
			CanaryMetricMaxZ:        math.Round(w.canaryMaxZ*10) / 10,
			StableMetricMaxZ:        math.Round(w.stableMaxZ*10) / 10,
		},
		CapsuleID:     w.capsuleID,
		WaveBreakerID: w.waveBreakerID,
		StartedAt:     w.startedAt,
		UpdatedAt:     w.updatedAt,
		ExpiresAt:     w.expiresAt,
		Active:        w.active,
	}
}

func verdictSeverityRank(v RolloutVerdict) int {
	switch v {
	case VerdictRollback:
		return 3
	case VerdictHold:
		return 2
	case VerdictHealthy:
		return 1
	default:
		return 0
	}
}

func parseWeightLabel(raw string) int32 {
	cleaned := strings.TrimSuffix(strings.TrimSpace(raw), "%")
	if cleaned == "" {
		return 0
	}
	var val int32
	for i := range len(cleaned) {
		c := cleaned[i]
		if c < '0' || c > '9' {
			return 0
		}
		val = val*10 + int32(c-'0')
	}
	return min(val, 100)
}
