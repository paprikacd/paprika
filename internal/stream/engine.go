package stream

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

// AnomalySink receives newly surfaced or escalated AnomalyEvents asynchronously
// (for example, to persist high-confidence incidents into Paprika Insights Events).
type AnomalySink func(ev *AnomalyEvent)

// Subscription delivers resumable, backpressure-aware live stream updates to
// one consumer (such as a ConnectRPC WatchStream handler or CLI tailer).
type Subscription struct {
	ID             string
	Records        <-chan Record
	Anomalies      <-chan AnomalyEvent
	Overflow       <-chan struct{}
	Replayed       []Record
	Snapshot       []Record
	ActiveAnom     []AnomalyEvent
	FocusTargets   []FocusTarget
	HorizonStats   HorizonStats
	CurrentSeq     uint64
	OldestSeq      uint64
	ResyncRequired bool

	updateFn  func(*Filter)
	statsFn   func() SubscriberStats
	closeFn   func()
	closeOnce sync.Once
}

// UpdateFilter atomically updates the live query/filter predicate of this
// subscription without dropping the stream connection.
func (s *Subscription) UpdateFilter(filter *Filter) {
	if s != nil && s.updateFn != nil {
		s.updateFn(filter)
	}
}

// Stats returns live delivery and backpressure metrics for this subscription.
func (s *Subscription) Stats() SubscriberStats {
	if s == nil || s.statsFn == nil {
		return SubscriberStats{}
	}
	return s.statsFn()
}

// Close detaches the subscription from the Engine. Safe to call multiple times.
func (s *Subscription) Close() {
	if s == nil || s.closeFn == nil {
		return
	}
	s.closeOnce.Do(s.closeFn)
}

// Engine is the core Go runtime coordinating the Query Horizon, Attention
// Controller, Anomaly Detector, Subscription Manager, ShardedLRU query cache,
// OpenTelemetry instrumentation, Kubernetes Protobuf/CRD streamers, dynamic
// Pod Log tailer, and telemetry pollers.
//
// Engine holds zero mutexes of its own; mutable control pointers use
// `atomic.Pointer` for lock-free concurrent access.
type queryCacheKey struct {
	minSeverity Severity
	search      string
}

func hashQueryCacheKey(k queryCacheKey) uint64 {
	return HashString(k.search) ^ uint64(k.minSeverity)*11400714819323198485
}

type Engine struct {
	cfg          Config
	horizon      *Horizon
	attention    *AttentionController
	detector     *Detector
	subs         *SubscriptionManager
	governor     *AdmissionGovernor
	contagion    *ContagionTracker
	recorder     *FlightRecorder
	triggers     *TriggerEngine
	savedQueries *SavedQueryStore
	schema       *SchemaCatalog
	breakers     *WaveBreakerManager
	guardian     *RolloutGuardian
	queryCache   *ShardedLRU[queryCacheKey, *CompiledQuery]
	inst         *Instrumentation

	watcherMu        sync.Mutex // serializes rare read-modify-write watcher stats updates
	watcherStats     atomic.Pointer[WatcherStats]
	attachedClusters atomic.Pointer[[]string]
	watchedKinds     atomic.Pointer[[]string]
	anomalySink      atomic.Pointer[AnomalySink]
	sinkStartOnce    sync.Once
	sinkQueue        chan AnomalyEvent
	sinkStop         chan struct{}
	sinkWG           sync.WaitGroup
	crdCacheStatsFn  atomic.Pointer[func() CacheStats]
	closed           atomic.Bool
}

// NewEngine constructs a ready-to-use stream Engine with bounded memory,
// sharded LRU caching, demand-aware retention, lock-free subscription fan-out,
// and OpenTelemetry metrics/tracing instrumentation.
func NewEngine(cfg *Config) *Engine {
	c := normalizeConfig(cfg)
	horizon := NewHorizon(&c)
	attention := NewAttentionController(&c)
	subs := NewSubscriptionManager(c.SubscriberBuffer, c.Now)
	horizon.SetRetentionProtector(subs.HasActiveInterest)
	subs.SetDemandCallback(attention.ObserveSubscriptionDemand)

	contagion := NewContagionTracker(defaultContagionWindow, c.Now)
	breakers := NewWaveBreakerManager(defaultWaveBreakerTTL, c.Now)
	eng := &Engine{
		cfg:       c,
		horizon:   horizon,
		attention: attention,
		detector:  NewDetector(&c),
		subs:      subs,
		governor:  NewAdmissionGovernor(&c.Governor, c.Now),
		contagion: contagion,
		breakers:  breakers,
		sinkQueue: make(chan AnomalyEvent, 128),
		sinkStop:  make(chan struct{}),
		queryCache: NewShardedLRU[queryCacheKey, *CompiledQuery](LRUOptions[queryCacheKey, *CompiledQuery]{
			Shards:     16,
			MaxEntries: 512,
			MaxBytes:   512 << 10,
			TTL:        15 * time.Minute,
			HashFn:     hashQueryCacheKey,
			Now:        c.Now,
		}),
	}
	initWS := WatcherStats{MaxLogTails: c.MaxLogTails}
	eng.watcherStats.Store(&initWS)
	emptyClusters := make([]string, 0)
	eng.attachedClusters.Store(&emptyClusters)
	emptyKinds := make([]string, 0)
	eng.watchedKinds.Store(&emptyKinds)

	if rec, err := NewFlightRecorder(&c.FlightRecorder, horizon, attention, contagion, c.Now, func(_ IncidentCapsuleSummary, reason string) {
		eng.inst.RecordCapsuleEvicted(reason)
	}); err == nil {
		eng.recorder = rec
	} else {
		// Fallback to in-memory compressed LRU if disk path is unavailable.
		memCfg := c.FlightRecorder
		memCfg.Dir = ""
		if fallback, ferr := NewFlightRecorder(&memCfg, horizon, attention, contagion, c.Now, func(_ IncidentCapsuleSummary, reason string) {
			eng.inst.RecordCapsuleEvicted(reason)
		}); ferr == nil {
			eng.recorder = fallback
		}
	}

	eng.guardian = NewRolloutGuardian(
		attention,
		eng.recorder,
		breakers,
		c.Now,
		eng.knownFleetClusters,
		func(v RolloutVerdict) {
			eng.inst.RecordRolloutVerdict(v)
		},
	)

	if eng.recorder != nil {
		eng.recorder.SetDashboardResolver(eng.detector.DashboardHint)
	}
	eng.triggers = NewTriggerEngine(c.FlightRecorder.Dir, horizon, eng.recorder, c.Now)
	eng.savedQueries = NewSavedQueryStore(c.FlightRecorder.Dir, c.Now)
	eng.schema = NewSchemaCatalog(horizon, c.Now)
	if eng.recorder != nil {
		// The recorder's sweep is already running, so it gets this hook only once
		// every part that PurgeExpiredCaches reads is in place.
		eng.recorder.SetSweepHook(func() {
			_ = eng.PurgeExpiredCaches()
		})
	}

	if !c.DisableMetrics {
		if inst, err := NewInstrumentation(c.Meter, eng.ResourceProfile, eng.baseStatsForMetrics, eng.recorderStatsForMetrics); err == nil {
			if c.DiskSpillDir != "" {
				inst.SetDiskDir(c.DiskSpillDir)
			} else if c.FlightRecorder.Dir != "" {
				inst.SetDiskDir(c.FlightRecorder.Dir)
			}
			eng.inst = inst
		}
	}
	return eng
}

// Config returns the normalized effective configuration.
func (e *Engine) Config() Config { return e.cfg }

// Horizon returns the underlying bounded Query Horizon.
func (e *Engine) Horizon() *Horizon { return e.horizon }

// Attention returns the activity-driven Attention Controller.
func (e *Engine) Attention() *AttentionController { return e.attention }

// Detector returns the real-time Anomaly Detector & Correlator.
func (e *Engine) Detector() *Detector { return e.detector }

// Subscriptions returns the underlying SubscriptionManager.
func (e *Engine) Subscriptions() *SubscriptionManager { return e.subs }

// Governor returns the adaptive fleet load-shedding and fair-share admission governor.
func (e *Engine) Governor() *AdmissionGovernor { return e.governor }

// FlightRecorder returns the Black-Box Flight Recorder & persistent LRU capsule store.
func (e *Engine) FlightRecorder() *FlightRecorder { return e.recorder }

// RecordingTriggers returns the CEL-based recording trigger rule engine.
func (e *Engine) RecordingTriggers() *TriggerEngine { return e.triggers }

// SavedQueries returns the persistent store of reusable named stream filters/views.
func (e *Engine) SavedQueries() *SavedQueryStore { return e.savedQueries }

// SchemaCatalog returns the live cluster CRD / K8s type / telemetry schema
// catalog powering the CEL rule constructor and autocomplete engine.
func (e *Engine) SchemaCatalog() *SchemaCatalog { return e.schema }

// Contagion returns the cross-cluster fleet contagion tracker.
func (e *Engine) Contagion() *ContagionTracker { return e.contagion }

// RolloutGuardian returns the sub-second streaming canary-vs-baseline judge.
func (e *Engine) RolloutGuardian() *RolloutGuardian { return e.guardian }

// WaveBreakers returns the automatic multi-cluster promotion wave circuit-breaker manager.
func (e *Engine) WaveBreakers() *WaveBreakerManager { return e.breakers }

// EnsureRolloutWatch satisfies the RolloutReconciler StreamGuardian seam.
func (e *Engine) EnsureRolloutWatch(cluster, namespace, rolloutName, application, stableSelector, canarySelector, revision string) {
	e.guardian.EnsureRolloutWatch(cluster, namespace, rolloutName, application, stableSelector, canarySelector, revision)
}

// EvaluateRolloutVerdict satisfies the RolloutReconciler StreamGuardian seam.
func (e *Engine) EvaluateRolloutVerdict(cluster, namespace, rolloutName string) (verdict, reason, capsuleID string) {
	v, r, cid := e.guardian.EvaluateVerdict(cluster, namespace, rolloutName)
	return string(v), r, cid
}

// CompleteRolloutWatch satisfies the RolloutReconciler StreamGuardian seam.
func (e *Engine) CompleteRolloutWatch(cluster, namespace, rolloutName string) {
	_ = e.guardian.CompleteWatch(cluster, namespace, rolloutName)
}

// ShouldBlockPromotion satisfies the ApplicationReconciler WavePromotionGate seam.
func (e *Engine) ShouldBlockPromotion(cluster, namespace, application, pipeline string) (blocked bool, reason, breakerID string) {
	return e.breakers.ShouldBlockPromotion(cluster, namespace, application, pipeline)
}

func (e *Engine) knownFleetClusters() []string {
	var attached []string
	if ptr := e.attachedClusters.Load(); ptr != nil {
		attached = *ptr
	}
	// Fast lock-free path when K8sStreamer has already registered fleet clusters.
	if cached := e.horizon.CachedClusters(); len(attached) > 0 {
		return mergeSortedUniqueStrings(cached, attached)
	}
	clusters, _, _ := e.horizon.Facets()
	return mergeSortedUniqueStrings(clusters, attached)
}

// TriggerCapture opens or extends a Flight Recorder capture on demand.
func (e *Engine) TriggerCapture(req *CaptureTriggerRequest) (IncidentCapsuleSummary, error) {
	return e.recorder.Trigger(req)
}

// NotifyApplicationHealth notifies the stream engine when a top-level
// Application, Release, or Rollout changes health or phase. Degraded/Failed
// transitions automatically trigger a Black-Box Flight Recorder capture.
func (e *Engine) NotifyApplicationHealth(entity *EntityKey, phase, health, reason, detail string) (IncidentCapsuleSummary, bool) {
	if entity == nil {
		return IncidentCapsuleSummary{}, false
	}
	ent := *entity
	sev := classifyStatusSeverity(phase, health, reason+" "+detail)
	if ent.Kind == "" {
		ent.Kind = "Application"
	}
	if ent.Cluster == "" {
		ent.Cluster = "in-cluster"
	}
	summary := fmt.Sprintf("%s %s/%s: phase=%s health=%s", ent.Kind, ent.Namespace, firstNonEmpty(ent.Application, ent.Name), firstNonEmpty(phase, "Active"), firstNonEmpty(health, "Unknown"))
	if reason != "" {
		summary += " (" + reason + ")"
	}
	var capSum IncidentCapsuleSummary
	var triggered bool
	if sev >= SeverityWarning {
		capSum, triggered = e.recorder.OnApplicationFailure(&ent, phase, health, reason, detail)
	}
	e.Ingest(&Record{
		Timestamp:    e.cfg.Now(),
		Signal:       SignalK8sResource,
		Severity:     sev,
		Entity:       ent,
		Source:       "paprika/controller",
		WireEncoding: WireDerived,
		Summary:      summary,
		Body:         detail,
		Labels:       map[string]string{"phase": phase, "health": health, "reason": reason},
		Fingerprint:  "app-health:" + ent.FocusKey() + ":" + phase + ":" + health,
	})
	return capSum, triggered
}

// Instrumentation returns the engine's OpenTelemetry metrics & resource profiler.
func (e *Engine) Instrumentation() *Instrumentation { return e.inst }

// SetDiskDir configures an optional directory monitored for disk footprint metrics.
func (e *Engine) SetDiskDir(dir string) {
	if e.inst != nil {
		e.inst.SetDiskDir(dir)
	}
}

// SetCRDCacheStatsFn wires K8sStreamer's Tier-2 CRD LRU stats into engine metrics.
func (e *Engine) SetCRDCacheStatsFn(fn func() CacheStats) {
	if fn == nil {
		e.crdCacheStatsFn.Store(nil)
		return
	}
	e.crdCacheStatsFn.Store(&fn)
}

// SetAnomalySink installs an optional non-blocking callback invoked when an
// anomaly event is surfaced or updated. Delivery runs through a single bounded
// worker queue (never spawning unbounded goroutines under anomaly storms).
func (e *Engine) SetAnomalySink(sink AnomalySink) {
	if e.closed.Load() {
		return
	}
	if sink == nil {
		e.anomalySink.Store(nil)
		return
	}
	e.anomalySink.Store(&sink)
	e.sinkStartOnce.Do(func() {
		e.sinkWG.Add(1)
		go e.runAnomalySinkLoop()
	})
}

func (e *Engine) runAnomalySinkLoop() {
	defer e.sinkWG.Done()
	for {
		select {
		case <-e.sinkStop:
			return
		case ev := <-e.sinkQueue:
			if sinkPtr := e.anomalySink.Load(); sinkPtr != nil && *sinkPtr != nil {
				(*sinkPtr)(&ev)
			}
		}
	}
}

// PurgeExpiredCaches proactively reclaims TTL-expired entries across all
// bounded ShardedLRU caches (query cache, admission governor, detector
// baselines, attention probation, and contagion buckets) even when idle.
func (e *Engine) PurgeExpiredCaches() int {
	purged := e.queryCache.PurgeExpired()
	purged += e.governor.PurgeExpired()
	purged += e.detector.PurgeExpired()
	purged += e.attention.PurgeExpired()
	if e.contagion != nil {
		purged += e.contagion.Sweep()
	}
	if e.recorder != nil && e.recorder.cooldown != nil {
		purged += e.recorder.cooldown.PurgeExpired()
	}
	if e.triggers != nil {
		purged += e.triggers.PurgeExpired()
	}
	if e.guardian != nil {
		purged += e.guardian.Sweep()
	}
	if e.breakers != nil {
		purged += e.breakers.Sweep()
	}
	return purged
}

// RegisterDashboardHint maps an application name to a preferred Insights
// dashboard ID for anomaly drilldown links.
func (e *Engine) RegisterDashboardHint(app, dashboardID string) {
	e.detector.RegisterDashboardHint(app, dashboardID)
}

// RegisterAnalyzer installs or replaces a pluggable SignalAnalyzer on the
// engine's anomaly detector.
func (e *Engine) RegisterAnalyzer(a SignalAnalyzer) {
	e.detector.RegisterAnalyzer(a)
}

// UnregisterAnalyzer removes a previously registered SignalAnalyzer by name.
func (e *Engine) UnregisterAnalyzer(name string) bool {
	return e.detector.UnregisterAnalyzer(name)
}

// SetAttachedClusters records the sorted list of Kubernetes clusters currently
// attached to K8sStreamer so they appear immediately in ObservedClusters facets.
func (e *Engine) SetAttachedClusters(clusters []string) {
	cp := append([]string(nil), clusters...)
	e.attachedClusters.Store(&cp)
}

// SetWatchedKinds records the sorted Kubernetes resource/CRD kinds actively
// watched by K8sStreamer so operators can filter them immediately in the UI.
func (e *Engine) SetWatchedKinds(kinds []string) {
	cp := append([]string(nil), kinds...)
	e.watchedKinds.Store(&cp)
}

// ShouldAdmitK8sEvent consults the lock-free Attention Controller,
// SubscriptionManager, and Adaptive Admission Governor to suppress routine
// Normal Kubernetes events and noisy-neighbor floods at informer ingress while
// preserving warnings, errors, hot/pinned entities, and actively subscribed scopes.
func (e *Engine) ShouldAdmitK8sEvent(entity *EntityKey, reason string, sev Severity) bool {
	if entity == nil {
		return true
	}
	tier, pinned := e.attention.EntityTier(entity)
	isHot := pinned || tier >= FocusHot
	admitted := e.subs.ShouldAdmitK8sEvent(entity.Cluster, entity.Namespace, entity.Application, entity.Kind, reason, sev, isHot)
	if !admitted {
		e.inst.RecordK8sIngressFiltered(reason)
		return false
	}
	return e.peekGovernorAdmission(entity, SignalK8sEvent, sev, isHot, pinned)
}

// ShouldAdmitSignal performs a read-only fast-path admission peek before
// Kubernetes resource/CRD informers allocate formatted summaries and label maps.
func (e *Engine) ShouldAdmitSignal(entity *EntityKey, signal SignalKind, sev Severity) bool {
	if entity == nil || sev >= SeverityError || signal == SignalAnomaly {
		return true
	}
	tier, pinned := e.attention.EntityTier(entity)
	isHot := pinned || tier >= FocusHot
	return e.peekGovernorAdmission(entity, signal, sev, isHot, pinned)
}

func (e *Engine) peekGovernorAdmission(entity *EntityKey, signal SignalKind, sev Severity, isHot, pinned bool) bool {
	if e.governor == nil || e.governor.cfg.Disabled {
		return true
	}
	actx := AdmissionContext{
		Now:          e.cfg.Now(),
		Pressure:     e.horizon.PressureRatio(),
		IsHot:        isHot,
		IsPinned:     pinned,
		IsSubscribed: e.subs.HasActiveScopeMatch(entity),
		IsCapturing:  e.recorder.IsCapturing(entity),
	}
	if shedReason := e.governor.PeekFast(entity.Cluster, entity.Namespace, signal, sev, actx); shedReason != ShedNone {
		e.inst.RecordShed(shedReason, sev)
		return false
	}
	return true
}

// UpdateWatcherStats updates live protobuf, CRD metadata, CRD full, and pod
// log tailer counts reported in HorizonStats using atomic pointer swap.
func (e *Engine) UpdateWatcherStats(fn func(*WatcherStats)) {
	e.watcherMu.Lock()
	var next WatcherStats
	if cur := e.watcherStats.Load(); cur != nil {
		next = *cur
	}
	fn(&next)
	if next.MaxLogTails == 0 {
		next.MaxLogTails = e.cfg.MaxLogTails
	}
	e.watcherStats.Store(&next)
	e.watcherMu.Unlock()
}

// CompileFilter compiles filter using the engine's sharded LRU query cache for
// pure DSL string filters, avoiding repeated tokenization and string key
// allocations on hot reads.
func (e *Engine) CompileFilter(filter *Filter) *CompiledQuery {
	if filter == nil {
		return CompileFilter(nil)
	}
	if key, cacheable := filterCacheKey(filter); cacheable {
		if cached, ok := e.queryCache.Get(key); ok && cached != nil {
			return cached
		}
		compiled := CompileFilter(filter)
		e.queryCache.Put(key, compiled, int64(len(key.search)+256))
		return compiled
	}
	return CompileFilter(filter)
}

func filterCacheKey(f *Filter) (queryCacheKey, bool) {
	if hasStructuredFilterFields(f) {
		return queryCacheKey{}, false
	}
	return queryCacheKey{minSeverity: f.MinSeverity, search: f.Search}, true
}

func hasStructuredFilterFields(f *Filter) bool {
	return f.Window > 0 || hasStructuredEntityFilter(f) || hasStructuredMetaFilter(f)
}

func hasStructuredEntityFilter(f *Filter) bool {
	return len(f.Clusters) > 0 || len(f.Namespaces) > 0 || len(f.ExcludeNamespaces) > 0 ||
		len(f.Applications) > 0 || len(f.Kinds) > 0 || len(f.APIVersions) > 0 || len(f.APIGroups) > 0
}

func hasStructuredMetaFilter(f *Filter) bool {
	return len(f.Reasons) > 0 || len(f.Signals) > 0 || len(f.WireEncodings) > 0 || len(f.LabelSelector) > 0
}

// Ingest feeds a single normalized record into the streaming pipeline:
// 1. Evaluates the Adaptive Admission Governor (pressure gate, per-namespace fair-share, duplicate coalescing).
// 2. Runs online anomaly detection & multi-signal correlation.
// 3. Interns and appends the record into the bounded Query Horizon.
// 4. Updates Attention Controller activity scores & tier promotions.
// 5. Fans out lock-free to matching subscribers and records OTel metrics/spans.
func (e *Engine) Ingest(rec *Record) (stored Record, anomaly *AnomalyEvent) {
	return e.ingest(rec, false, true)
}

// ingestOwned feeds a freshly constructed, caller-owned Record whose return
// value is discarded by internal stream producers (PodLogTailer, K8sStreamer).
// It interns strings in-place and skips the defensive return clone.
func (e *Engine) ingestOwned(rec *Record) {
	_, _ = e.ingest(rec, true, false)
}

func prepareIngestRecord(rec *Record, now time.Time, rollupCount uint32, owned bool) Record {
	var work Record
	if owned {
		work = internRecordInPlace(rec)
	} else {
		work = cloneRecordInterned(rec)
	}
	if work.Timestamp.IsZero() {
		work.Timestamp = now
	}
	if rollupCount > work.CoalescedCount {
		work.CoalescedCount = rollupCount
	}
	if !work.metadataEnriched {
		enrichRecordMetadata(&work)
	}
	return work
}

func (e *Engine) ingest(rec *Record, owned, wantReturn bool) (stored Record, anomaly *AnomalyEvent) {
	if rec == nil || e.closed.Load() {
		return Record{}, nil
	}
	start := time.Now()
	now := rec.Timestamp
	if now.IsZero() {
		now = e.cfg.Now()
	}

	admit, shedReason, rollupCount := e.evaluateAdmission(rec, now)
	if !admit {
		e.inst.RecordShed(shedReason, rec.Severity)
		return Record{}, nil
	}

	work := prepareIngestRecord(rec, now, rollupCount, owned)

	anomaly = e.detector.Process(&work)
	stored = e.horizon.appendOwned(&work)
	e.attention.Observe(&stored)
	e.recorder.ObserveRecord(&stored)
	e.triggers.Evaluate(&stored)
	e.guardian.ObserveRecord(&stored)

	var anomalyRec *Record
	if anomaly != nil {
		anomalyRec = e.recordSurfacedAnomaly(anomaly)
	}

	e.fanOut(&stored, anomalyRec, anomaly)
	e.inst.RecordIngest(stored.Signal, stored.WireEncoding, stored.Severity, time.Since(start))
	if !wantReturn {
		return Record{}, anomaly
	}
	return cloneIfMutable(&stored), anomaly
}

func cloneIfMutable(rec *Record) Record {
	if rec.Labels != nil || rec.Metric != nil || rec.Object != nil {
		return rec.Clone()
	}
	return *rec
}

func (e *Engine) recordSurfacedAnomaly(anomaly *AnomalyEvent) *Record {
	span := e.inst.startBackgroundSpan("stream.detector.surface_anomaly",
		attribute.String("detector", anomaly.Detector),
		attribute.String("severity", anomaly.Severity.String()),
		attribute.String("cluster", anomaly.Entity.Cluster),
		attribute.String("namespace", anomaly.Entity.Namespace),
		attribute.Int("affected_signals", len(anomaly.AffectedSignals)),
	)
	e.inst.RecordAnomaly(anomaly.Detector, anomaly.Severity)
	e.attention.ObserveAnomaly(anomaly)
	fk := anomaly.Entity.FocusKey()
	e.attention.SetEntityAnomalyCount(fk, e.detector.ActiveCountForEntity(fk))
	derivedWork := cloneRecordInterned(&Record{
		Timestamp:    anomaly.LastSeen,
		Signal:       SignalAnomaly,
		Severity:     anomaly.Severity,
		Entity:       anomaly.Entity,
		Source:       "detector/" + anomaly.Detector,
		WireEncoding: WireDerived,
		Summary:      anomaly.Title,
		Body:         anomaly.Summary,
		Labels:       anomaly.Metadata,
		Fingerprint:  "anom:" + anomaly.Fingerprint,
		AnomalyID:    anomaly.ID,
	})
	derived := e.horizon.appendOwned(&derivedWork)
	e.recorder.ObserveRecord(&derived)
	e.triggers.Evaluate(&derived)
	contagionID, clusterCount, newlyInfected, sevEscalated := e.contagion.ObserveAnomalyFast(anomaly)
	_, _ = e.recorder.OnAnomalyFast(anomaly, contagionID, clusterCount, newlyInfected)
	if contagionID != "" && clusterCount >= 2 && (newlyInfected || sevEscalated) && e.breakers != nil {
		if alert, ok := e.contagion.AlertByID(contagionID); ok {
			_, _ = e.breakers.TripFromContagion(&alert, e.knownFleetClusters())
		}
	}
	if span != nil {
		span.End()
	}
	return &derived
}

func (e *Engine) evaluateAdmission(rec *Record, now time.Time) (admit bool, reason ShedReason, rollup uint32) {
	if e.governor == nil || e.governor.cfg.Disabled {
		return true, ShedNone, 1
	}
	tier, pinned := e.attention.EntityTier(&rec.Entity)
	actx := AdmissionContext{
		Now:          now,
		Pressure:     e.horizon.PressureRatio(),
		IsHot:        pinned || tier >= FocusHot,
		IsPinned:     pinned,
		IsSubscribed: e.subs.HasActiveInterest(rec, now),
		IsCapturing:  e.recorder.IsCapturing(&rec.Entity),
	}
	return e.governor.Evaluate(rec, actx)
}

// Snapshot returns a point-in-time read of records, anomalies, scoped focus
// targets, and horizon stats matching filter.
func (e *Engine) Snapshot(filter *Filter, limit int) SnapshotResult {
	start := time.Now()
	q := e.CompileFilter(filter)
	records, currentSeq, oldestSeq := e.horizon.Query(q, limit)
	e.inst.RecordQuery("snapshot", time.Since(start))
	return SnapshotResult{
		Records:      records,
		Anomalies:    e.detector.AnomaliesForQuery(q),
		FocusTargets: e.FocusTargetsForQuery(q),
		Stats:        e.Stats(),
		CurrentSeq:   currentSeq,
		OldestSeq:    oldestSeq,
	}
}

// QuerySnapshotWithCEL returns a point-in-time snapshot filtered by both the
// Query Horizon filter and an optional boolean CEL expression evaluated
// zero-copy using the compiled CEL program LRU cache and AST fast-path guards.
func (e *Engine) QuerySnapshotWithCEL(filter *Filter, celExpr string, limit int) (SnapshotResult, error) {
	cleanCEL := strings.TrimSpace(celExpr)
	if cleanCEL == "" {
		return e.Snapshot(filter, limit), nil
	}
	start := time.Now()
	cached, err := e.triggers.compileCached(cleanCEL)
	if err != nil {
		return SnapshotResult{}, err
	}
	q := e.CompileFilter(filter)
	if limit <= 0 {
		limit = 200
	}
	scanLimit := min(max(limit*8, 2000), e.cfg.MaxRecords)
	dryRun := evalTriggerDryRunZeroCopy(e.horizon, q, cached, scanLimit, limit)
	if !dryRun.Valid {
		return SnapshotResult{}, errors.New(dryRun.Error)
	}
	stats := e.Stats()
	e.inst.RecordQuery("snapshot_cel", time.Since(start))
	return SnapshotResult{
		Records:      dryRun.MatchedRecords,
		Anomalies:    e.detector.AnomaliesForQuery(q),
		FocusTargets: e.FocusTargetsForQuery(q),
		Stats:        stats,
		CurrentSeq:   stats.LatestSequence,
		OldestSeq:    stats.OldestSequence,
	}, nil
}

// DiagnoseTriggerExpression validates a CEL expression against live Kubernetes
// API discovery and OpenAPI v3 schemas, reporting fast-path guards, resolved
// cluster resources, and warnings for unknown kinds or field typos.
func (e *Engine) DiagnoseTriggerExpression(ctx context.Context, expr string) CELSchemaDiagnostics {
	if e == nil {
		return CELSchemaDiagnostics{}
	}
	return e.schema.DiagnoseExpression(ctx, e.triggers, expr)
}

// FocusTargetsForQuery returns the current attention plan's targets scoped to q.
func (e *Engine) FocusTargetsForQuery(q *CompiledQuery) []FocusTarget {
	plan := e.attention.Plan(e.cfg.Now())
	if q == nil || q.IsUnscoped() && len(q.ExcludeClusters) == 0 && len(q.ExcludeNamespaces) == 0 && len(q.ExcludeApps) == 0 {
		return plan.Targets
	}
	out := make([]FocusTarget, 0, len(plan.Targets))
	for i := range plan.Targets {
		if q.MatchesFocusTarget(&plan.Targets[i]) {
			out = append(out, plan.Targets[i])
		}
	}
	return out
}

// ResourceProfile samples zero-STW Go runtime memory/CPU/GC/goroutine metrics,
// stream-specific CPU time, disk usage, and sharded LRU cache hit ratios
// without scanning Horizon facets.
func (e *Engine) ResourceProfile() ResourceProfile {
	return e.resourceProfileWithHorizonBytes(e.horizon.UsedBytes())
}

func (e *Engine) resourceProfileWithHorizonBytes(horizonBytes int64) ResourceProfile {
	qStats := e.queryCache.Stats()
	dStats := e.detector.CacheStats()
	var crdStats CacheStats
	if fn := e.crdCacheStatsFn.Load(); fn != nil && *fn != nil {
		crdStats = (*fn)()
	}
	prof := e.inst.SampleResources(horizonBytes, qStats, crdStats, dStats, e.cfg.Now())
	if e.recorder != nil && e.cfg.FlightRecorder.Dir != "" {
		if capDisk := e.recorder.Store().UsedDiskBytes(); capDisk > prof.DiskBytes {
			prof.DiskBytes = capDisk
		}
	}
	return prof
}

func (e *Engine) recorderStatsForMetrics() FlightRecorderStats {
	st := e.recorder.Stats()
	if e.breakers != nil {
		st.TrippedWaveBreakers = e.breakers.TrippedCount()
	}
	return st
}

// DebugSnapshot collects a full profiling and diagnostic snapshot for operators.
func (e *Engine) DebugSnapshot() DebugSnapshot {
	var crdStats CacheStats
	if fn := e.crdCacheStatsFn.Load(); fn != nil && *fn != nil {
		crdStats = (*fn)()
	}
	var clusters []string
	if ptr := e.attachedClusters.Load(); ptr != nil {
		clusters = append([]string(nil), *ptr...)
	}
	stats := e.Stats()
	return DebugSnapshot{
		Stats:         stats,
		Resources:     e.resourceProfileWithHorizonBytes(stats.UsedBytes),
		Governor:      e.governor.Stats(),
		Recorder:      e.recorderStatsForMetrics(),
		Contagions:    e.contagion.Active(),
		RolloutGuards: e.guardian.Active(),
		WaveBreakers:  e.breakers.List(),
		QueryCache:    e.queryCache.Stats(),
		CRDCache:      crdStats,
		DetectorCache: e.detector.CacheStats(),
		Subscribers:   e.subs.Stats(),
		Clusters:      clusters,
	}
}

func (e *Engine) baseStatsForMetrics() HorizonStats {
	stats := e.horizon.Stats()
	plan := e.attention.Plan(e.cfg.Now())
	activeAnom := e.detector.ActiveTotal()

	var ws WatcherStats
	if ptr := e.watcherStats.Load(); ptr != nil {
		ws = *ptr
	}
	var attached []string
	if ptr := e.attachedClusters.Load(); ptr != nil {
		attached = *ptr
	}
	var watchedKinds []string
	if ptr := e.watchedKinds.Load(); ptr != nil {
		watchedKinds = *ptr
	}

	stats.HotEntities = plan.HotCount
	stats.WarmEntities = plan.WarmCount
	stats.ActiveLogTails = ws.ActiveLogTails
	stats.MaxLogTails = ws.MaxLogTails
	stats.ProtobufWatchers = ws.ProtobufWatchers
	stats.CRDMetadataWatchers = ws.CRDMetadataWatchers
	stats.CRDFullPromotions = ws.CRDFullPromotions
	stats.ActiveAnomalies = activeAnom
	stats.ActiveSubscriptions = e.subs.Count()
	stats.FilteredIngressCount = e.subs.FilteredIngressCount() + e.governor.Stats().ShedTotal
	stats.ObservedClusters = mergeSortedUniqueStrings(stats.ObservedClusters, attached)
	stats.ObservedKinds = mergeSortedUniqueStrings(stats.ObservedKinds, watchedKinds)
	return stats
}

// Stats returns a complete HorizonStats snapshot combining memory/horizon
// watermarks, attention tiers, subscription telemetry, observed facets,
// resource profile (CPU/heap/cache/disk), anomaly counts, and watcher telemetry.
func (e *Engine) Stats() HorizonStats {
	stats := e.baseStatsForMetrics()
	prof := e.resourceProfileWithHorizonBytes(stats.UsedBytes)
	stats.HeapInuseBytes = prof.HeapInuseBytes
	stats.CacheBytes = prof.CacheBytes
	stats.DiskBytes = prof.DiskBytes
	stats.CPUUtilizationPct = prof.CPUUtilizationPct
	stats.StreamCPUSeconds = prof.StreamCPUSeconds
	stats.Goroutines = prof.Goroutines
	stats.GCCycles = prof.GCCycles
	stats.CacheHitRatio = e.combinedCacheHitRatio()
	return stats
}

func (e *Engine) combinedCacheHitRatio() float64 {
	q := e.queryCache.Stats()
	d := e.detector.CacheStats()
	var c CacheStats
	if fn := e.crdCacheStatsFn.Load(); fn != nil && *fn != nil {
		c = (*fn)()
	}
	hits := q.Hits + d.Hits + c.Hits
	misses := q.Misses + d.Misses + c.Misses
	if total := hits + misses; total > 0 {
		return math.Round((float64(hits)/float64(total))*1000) / 1000
	}
	return 0
}

func mergeSortedUniqueStrings(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	set := make(map[string]struct{}, len(a)+len(b))
	for _, s := range a {
		if s != "" {
			set[s] = struct{}{}
		}
	}
	for _, s := range b {
		if s != "" {
			set[s] = struct{}{}
		}
	}
	return sortedMapKeys(set)
}

// SetFocusPin pins or unpins a cluster/namespace/application in the Attention
// Controller and optionally updates the hot query horizon window.
func (e *Engine) SetFocusPin(cluster, namespace, application string, pinned bool, hotWindow time.Duration) (HorizonStats, []FocusTarget) {
	if cluster != "" || namespace != "" || application != "" {
		e.attention.SetPin(cluster, namespace, application, pinned)
	}
	if hotWindow > 0 {
		e.horizon.SetHotWindow(hotWindow)
	}
	plan := e.attention.Plan(e.cfg.Now())
	return e.Stats(), plan.Targets
}

// AcknowledgeAnomaly marks an anomaly acknowledged or resolved and broadcasts
// the update to live subscribers.
func (e *Engine) AcknowledgeAnomaly(id string, resolve bool) (AnomalyEvent, bool) {
	ev, ok := e.detector.Acknowledge(id, resolve)
	if !ok {
		return AnomalyEvent{}, false
	}
	fk := ev.Entity.FocusKey()
	e.attention.SetEntityAnomalyCount(fk, e.detector.ActiveCountForEntity(fk))
	e.broadcastAnomaly(&ev)
	return ev, true
}

// Subscribe atomically registers a subscriber with a compiled Query Horizon
// predicate and captures either cursor replay (when afterSeq > 0) or an initial
// bounded snapshot (when includeSnapshot is true).
func (e *Engine) Subscribe(filter *Filter, afterSeq uint64, includeSnapshot bool, snapshotLimit int) *Subscription {
	if e.closed.Load() {
		return nil
	}
	start := time.Now()
	q := e.CompileFilter(filter)
	sub := e.subs.register(q)
	if e.closed.Load() {
		e.subs.unregister(sub)
		return nil
	}

	var (
		replayed       []Record
		snapshot       []Record
		currentSeq     uint64
		oldestSeq      uint64
		resyncRequired bool
	)
	if afterSeq > 0 {
		rep := e.horizon.ReplaySinceQuery(afterSeq, q, max(snapshotLimit, 500))
		replayed, currentSeq, oldestSeq, resyncRequired = rep.Records, rep.CurrentSeq, rep.OldestSeq, rep.ResyncRequired
		e.inst.RecordQuery("replay", time.Since(start))
	}
	if includeSnapshot || resyncRequired {
		snapshot, currentSeq, oldestSeq = e.horizon.Query(q, snapshotLimit)
		e.inst.RecordQuery("snapshot", time.Since(start))
	} else if afterSeq == 0 {
		_, currentSeq, oldestSeq = e.horizon.Query(q, 1)
	}

	return &Subscription{
		ID:             sub.id,
		Records:        sub.records,
		Anomalies:      sub.anomalies,
		Overflow:       sub.overflow,
		Replayed:       replayed,
		Snapshot:       snapshot,
		ActiveAnom:     e.detector.AnomaliesForQuery(q),
		FocusTargets:   e.FocusTargetsForQuery(q),
		HorizonStats:   e.Stats(),
		CurrentSeq:     currentSeq,
		OldestSeq:      oldestSeq,
		ResyncRequired: resyncRequired,
		updateFn: func(next *Filter) {
			e.subs.updateFilter(sub, next)
		},
		statsFn: sub.stats,
		closeFn: func() {
			e.subs.unregister(sub)
		},
	}
}

// Close shuts down the Engine, seals any active Flight Recorder captures,
// stops the bounded anomaly sink worker, closes all subscriber channels, and
// unregisters observable OTel callbacks cleanly with zero leaked goroutines.
func (e *Engine) Close() {
	if !e.closed.CompareAndSwap(false, true) {
		return
	}
	e.guardian.Close()
	e.triggers.Flush()
	e.recorder.Close()
	close(e.sinkStop)
	e.sinkWG.Wait()
	e.subs.CloseAll()
	e.inst.Close()
}

func (e *Engine) fanOut(rec, derived *Record, anom *AnomalyEvent) {
	now := e.cfg.Now()
	if sinkPtr := e.anomalySink.Load(); sinkPtr != nil && *sinkPtr != nil && anom != nil {
		select {
		case e.sinkQueue <- anom.Clone():
		default:
			e.inst.RecordSubscriberDrops(1)
		}
	}
	if dropped := e.subs.FanOut(rec, derived, anom, now); dropped > 0 {
		e.horizon.RecordDropped(dropped)
		e.inst.RecordSubscriberDrops(dropped)
	}
}

func (e *Engine) broadcastAnomaly(ev *AnomalyEvent) {
	e.subs.BroadcastAnomaly(ev)
}
