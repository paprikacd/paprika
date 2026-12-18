package stream

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const (
	streamMeterName  = "paprika"
	streamTracerName = "paprika.stream"
)

var (
	streamDurationBuckets = []float64{0.00005, 0.00025, 0.001, 0.005, 0.025, 0.1, 0.5, 1.0, 5.0}
	streamTracer          = otel.Tracer(streamTracerName)
)

// ResourceProfile captures a real-time memory, CPU, disk, GC, goroutine, and
// LRU cache efficiency snapshot for the streaming subsystem.
type ResourceProfile struct {
	HorizonBytes       int64
	CacheBytes         int64
	HeapInuseBytes     int64
	HeapAllocBytes     int64
	DiskBytes          int64
	StreamCPUSeconds   float64
	ProcessUserCPU     float64
	ProcessGCCPU       float64
	CPUUtilizationPct  float64
	GCCycles           uint64
	Goroutines         int64
	QueryCacheHitRatio float64
	CRDCacheHitRatio   float64
	DetectorCacheRatio float64
	SampledAt          time.Time
}

// DebugSnapshot exposes deep internal profiling and debugging state for
// operators and diagnostics endpoints.
type DebugSnapshot struct {
	Stats         HorizonStats
	Resources     ResourceProfile
	Governor      GovernorStats
	Recorder      FlightRecorderStats
	Contagions    []ContagionAlert
	RolloutGuards []RolloutGuardStatus
	WaveBreakers  []WaveBreaker
	QueryCache    CacheStats
	CRDCache      CacheStats
	DetectorCache CacheStats
	Subscribers   []SubscriberStats
	Clusters      []string
}

// Instrumentation wires OpenTelemetry metrics (exported to /metrics via the
// OTel Prometheus exporter) and spans for one Engine instance.
type Instrumentation struct {
	recordsIngested    metric.Int64Counter
	recordsShed        metric.Int64Counter
	capsulesEvicted    metric.Int64Counter
	rolloutVerdicts    metric.Int64Counter
	ingestDuration     metric.Float64Histogram
	queryDuration      metric.Float64Histogram
	k8sIngressFiltered metric.Int64Counter
	crdPromotions      metric.Int64Counter
	anomaliesSurfaced  metric.Int64Counter
	subscriberDrops    metric.Int64Counter
	registration       metric.Registration
	bgCtx              context.Context

	streamCPUNanos atomic.Int64
	diskDir        atomic.Pointer[string]
	lastSample     atomic.Pointer[cpuSample]
	lastDisk       atomic.Pointer[diskSample]
	profileMu      sync.Mutex
}

type cpuSample struct {
	at       time.Time
	userSec  float64
	gcSec    float64
	streamNs int64
	utilPct  float64
}

type diskSample struct {
	at    time.Time
	bytes int64
}

// NewInstrumentation creates OTel instruments on m (defaulting to the global
// "paprika" meter) and registers zero-STW observable gauges bound to providers.
func NewInstrumentation(
	m metric.Meter,
	provider func() ResourceProfile,
	statsProvider func() HorizonStats,
	recorderProvider func() FlightRecorderStats,
) (*Instrumentation, error) {
	if m == nil {
		m = otel.Meter(streamMeterName)
	}
	inst := &Instrumentation{bgCtx: context.Background()}
	if err := inst.initSyncInstruments(m); err != nil {
		return nil, err
	}
	if err := inst.initObservableInstruments(m, provider, statsProvider, recorderProvider); err != nil {
		return nil, err
	}
	return inst, nil
}

func bindInstrument[T any](dst *T) func(T, error) error {
	return func(inst T, err error) error {
		if err != nil {
			return err
		}
		*dst = inst
		return nil
	}
}

func (i *Instrumentation) initSyncInstruments(m metric.Meter) error {
	return errors.Join(
		bindInstrument(&i.recordsIngested)(m.Int64Counter(
			"paprika.stream.records.ingested",
			metric.WithDescription("Total signal records ingested into the Paprika stream horizon"),
			metric.WithUnit("1"),
		)),
		bindInstrument(&i.recordsShed)(m.Int64Counter(
			"paprika.stream.records.shed",
			metric.WithDescription("Signal records adaptively shed or duplicate-coalesced by the fleet admission governor"),
			metric.WithUnit("1"),
		)),
		bindInstrument(&i.capsulesEvicted)(m.Int64Counter(
			"paprika.stream.capsules.evicted",
			metric.WithDescription("Flight Recorder incident capsules evicted from the persistent LRU store by reason"),
			metric.WithUnit("1"),
		)),
		bindInstrument(&i.rolloutVerdicts)(m.Int64Counter(
			"paprika.stream.rollout.verdicts",
			metric.WithDescription("Streaming Rollout Guardian canary verdicts issued by verdict outcome"),
			metric.WithUnit("1"),
		)),
		bindInstrument(&i.ingestDuration)(m.Float64Histogram(
			"paprika.stream.ingest.duration",
			metric.WithDescription("End-to-end processing latency of a single stream record ingest"),
			metric.WithUnit("s"),
			metric.WithExplicitBucketBoundaries(streamDurationBuckets...),
		)),
		bindInstrument(&i.queryDuration)(m.Float64Histogram(
			"paprika.stream.query.duration",
			metric.WithDescription("Query Horizon snapshot and replay execution latency"),
			metric.WithUnit("s"),
			metric.WithExplicitBucketBoundaries(streamDurationBuckets...),
		)),
		bindInstrument(&i.k8sIngressFiltered)(m.Int64Counter(
			"paprika.stream.k8s.ingress.filtered",
			metric.WithDescription("Routine Normal Kubernetes events filtered at informer ingress by the Query Horizon"),
			metric.WithUnit("1"),
		)),
		bindInstrument(&i.crdPromotions)(m.Int64Counter(
			"paprika.stream.crd.promotions",
			metric.WithDescription("Tier-2 full CRD JSON promotion lookups by outcome"),
			metric.WithUnit("1"),
		)),
		bindInstrument(&i.anomaliesSurfaced)(m.Int64Counter(
			"paprika.stream.anomalies.surfaced",
			metric.WithDescription("Anomaly events surfaced or escalated by the online stream detector"),
			metric.WithUnit("1"),
		)),
		bindInstrument(&i.subscriberDrops)(m.Int64Counter(
			"paprika.stream.subscriber.drops",
			metric.WithDescription("Records dropped due to slow stream subscribers"),
			metric.WithUnit("1"),
		)),
	)
}

type streamObservableSet struct {
	horizonMem      metric.Int64ObservableGauge
	horizonRecs     metric.Int64ObservableGauge
	horizonPressure metric.Float64ObservableGauge
	cpuUsage        metric.Float64ObservableGauge
	diskUsage       metric.Int64ObservableGauge
	cacheHitRatio   metric.Float64ObservableGauge
	activeSubs      metric.Int64ObservableGauge
	activeWatchers  metric.Int64ObservableGauge
	capsulesStored  metric.Int64ObservableGauge
	waveBreakers    metric.Int64ObservableGauge
}

func createStreamObservables(m metric.Meter) (*streamObservableSet, error) {
	var s streamObservableSet
	err := errors.Join(
		bindInstrument(&s.horizonMem)(m.Int64ObservableGauge(
			"paprika.stream.horizon.memory",
			metric.WithDescription("Memory footprint of the stream horizon, LRU caches, and process heap"),
			metric.WithUnit("By"),
		)),
		bindInstrument(&s.horizonRecs)(m.Int64ObservableGauge(
			"paprika.stream.horizon.records",
			metric.WithDescription("Current number of buffered records in the stream query horizon"),
			metric.WithUnit("{record}"),
		)),
		bindInstrument(&s.horizonPressure)(m.Float64ObservableGauge(
			"paprika.stream.horizon.pressure",
			metric.WithDescription("Stream query horizon memory/record budget pressure ratio"),
			metric.WithUnit("1"),
		)),
		bindInstrument(&s.cpuUsage)(m.Float64ObservableGauge(
			"paprika.stream.cpu.usage",
			metric.WithDescription("Cumulative CPU seconds spent in stream processing, process user CPU, and GC"),
			metric.WithUnit("s"),
		)),
		bindInstrument(&s.diskUsage)(m.Int64ObservableGauge(
			"paprika.stream.disk.usage",
			metric.WithDescription("Disk bytes used by optional stream spill or checkpoint storage"),
			metric.WithUnit("By"),
		)),
		bindInstrument(&s.cacheHitRatio)(m.Float64ObservableGauge(
			"paprika.stream.cache.hit",
			metric.WithDescription("Hit ratio of stream sharded LRU caches"),
			metric.WithUnit("1"),
		)),
		bindInstrument(&s.activeSubs)(m.Int64ObservableGauge(
			"paprika.stream.subscriptions.active",
			metric.WithDescription("Current number of active stream subscriptions"),
			metric.WithUnit("{subscription}"),
		)),
		bindInstrument(&s.activeWatchers)(m.Int64ObservableGauge(
			"paprika.stream.watchers.active",
			metric.WithDescription("Active Kubernetes protobuf, CRD metadata, CRD full, and pod log tail watchers"),
			metric.WithUnit("{watcher}"),
		)),
		bindInstrument(&s.capsulesStored)(m.Int64ObservableGauge(
			"paprika.stream.capsules.stored",
			metric.WithDescription("Flight Recorder incident capsules currently stored or capturing"),
			metric.WithUnit("{capsule}"),
		)),
		bindInstrument(&s.waveBreakers)(m.Int64ObservableGauge(
			"paprika.stream.wave.breakers.active",
			metric.WithDescription("Currently tripped multi-cluster promotion wave circuit breakers"),
			metric.WithUnit("{breaker}"),
		)),
	)
	if err != nil {
		return nil, fmt.Errorf("create stream observable gauges: %w", err)
	}
	return &s, nil
}

func (i *Instrumentation) initObservableInstruments(
	m metric.Meter,
	profileProvider func() ResourceProfile,
	statsProvider func() HorizonStats,
	recorderProvider func() FlightRecorderStats,
) error {
	s, err := createStreamObservables(m)
	if err != nil {
		return err
	}
	reg, err := m.RegisterCallback(func(_ context.Context, obs metric.Observer) error {
		observeProfileMetrics(obs, s, profileProvider)
		observeStatsMetrics(obs, s, statsProvider)
		observeRecorderMetrics(obs, s, recorderProvider)
		return nil
	}, s.horizonMem, s.horizonRecs, s.horizonPressure, s.cpuUsage, s.diskUsage, s.cacheHitRatio, s.activeSubs, s.activeWatchers, s.capsulesStored, s.waveBreakers)
	if err != nil {
		return fmt.Errorf("register stream metric callback: %w", err)
	}
	i.registration = reg
	return nil
}

func observeProfileMetrics(obs metric.Observer, s *streamObservableSet, provider func() ResourceProfile) {
	if provider == nil {
		return
	}
	p := provider()
	obs.ObserveInt64(s.horizonMem, p.HorizonBytes, metric.WithAttributes(attribute.String("component", "horizon")))
	obs.ObserveInt64(s.horizonMem, p.CacheBytes, metric.WithAttributes(attribute.String("component", "cache")))
	obs.ObserveInt64(s.horizonMem, p.HeapInuseBytes, metric.WithAttributes(attribute.String("component", "heap_inuse")))
	obs.ObserveFloat64(s.cpuUsage, p.StreamCPUSeconds, metric.WithAttributes(attribute.String("scope", "stream_pipeline")))
	obs.ObserveFloat64(s.cpuUsage, p.ProcessUserCPU, metric.WithAttributes(attribute.String("scope", "process_user")))
	obs.ObserveFloat64(s.cpuUsage, p.ProcessGCCPU, metric.WithAttributes(attribute.String("scope", "process_gc")))
	obs.ObserveInt64(s.diskUsage, p.DiskBytes)
	obs.ObserveFloat64(s.cacheHitRatio, p.QueryCacheHitRatio, metric.WithAttributes(attribute.String("cache", "query")))
	obs.ObserveFloat64(s.cacheHitRatio, p.CRDCacheHitRatio, metric.WithAttributes(attribute.String("cache", "crd")))
	obs.ObserveFloat64(s.cacheHitRatio, p.DetectorCacheRatio, metric.WithAttributes(attribute.String("cache", "detector")))
}

func observeStatsMetrics(obs metric.Observer, s *streamObservableSet, provider func() HorizonStats) {
	if provider == nil {
		return
	}
	st := provider()
	obs.ObserveInt64(s.horizonRecs, int64(st.BufferedRecords))
	obs.ObserveFloat64(s.horizonPressure, st.MemoryPressureRatio)
	obs.ObserveInt64(s.activeSubs, int64(st.ActiveSubscriptions))
	obs.ObserveInt64(s.activeWatchers, int64(st.ProtobufWatchers), metric.WithAttributes(attribute.String("kind", "k8s_protobuf")))
	obs.ObserveInt64(s.activeWatchers, int64(st.CRDMetadataWatchers), metric.WithAttributes(attribute.String("kind", "crd_meta")))
	obs.ObserveInt64(s.activeWatchers, int64(st.CRDFullPromotions), metric.WithAttributes(attribute.String("kind", "crd_full")))
	obs.ObserveInt64(s.activeWatchers, int64(st.ActiveLogTails), metric.WithAttributes(attribute.String("kind", "log_tail")))
}

func observeRecorderMetrics(obs metric.Observer, s *streamObservableSet, provider func() FlightRecorderStats) {
	if provider == nil {
		return
	}
	st := provider()
	obs.ObserveInt64(s.capsulesStored, int64(st.Store.StoredCapsules), metric.WithAttributes(attribute.String("state", "stored")))
	obs.ObserveInt64(s.capsulesStored, int64(st.ActiveCaptures), metric.WithAttributes(attribute.String("state", "capturing")))
	obs.ObserveInt64(s.capsulesStored, int64(st.Store.PinnedCapsules), metric.WithAttributes(attribute.String("state", "pinned")))
	obs.ObserveInt64(s.waveBreakers, int64(st.TrippedWaveBreakers))
}

// RecordRolloutVerdict increments the Streaming Rollout Guardian verdict counter.
func (i *Instrumentation) RecordRolloutVerdict(verdict RolloutVerdict) {
	if i == nil {
		return
	}
	v := string(verdict)
	if v == "" {
		v = string(VerdictHealthy)
	}
	i.rolloutVerdicts.Add(i.bgCtx, 1, metric.WithAttributes(attribute.String("verdict", v)))
}

// RecordCapsuleEvicted increments the Flight Recorder persistent LRU eviction counter.
func (i *Instrumentation) RecordCapsuleEvicted(reason string) {
	if i == nil {
		return
	}
	if reason == "" {
		reason = "lru"
	}
	i.capsulesEvicted.Add(i.bgCtx, 1, metric.WithAttributes(attribute.String("reason", reason)))
}

// Close unregisters observable OTel metric callbacks cleanly.
func (i *Instrumentation) Close() {
	if i != nil && i.registration != nil {
		if err := i.registration.Unregister(); err != nil {
			return
		}
	}
}

// SetDiskDir configures an optional directory whose recursive byte footprint is
// sampled into ResourceProfile.DiskBytes and paprika.stream.disk.usage.
func (i *Instrumentation) SetDiskDir(dir string) {
	if i == nil {
		return
	}
	if dir == "" {
		i.diskDir.Store(nil)
		return
	}
	cp := dir
	i.diskDir.Store(&cp)
}

// RecordIngest records per-record counters, latency histogram, and stream CPU nanoseconds.
func (i *Instrumentation) RecordIngest(signal SignalKind, wire WireEncoding, sev Severity, elapsed time.Duration) {
	if i == nil {
		return
	}
	i.streamCPUNanos.Add(elapsed.Nanoseconds())
	i.recordsIngested.Add(i.bgCtx, 1, metric.WithAttributes(
		attribute.String("signal", string(signal)),
		attribute.String("wire", string(wire)),
		attribute.String("severity", sev.String()),
	))
	i.ingestDuration.Record(i.bgCtx, elapsed.Seconds())
}

// RecordQuery records query execution latency and attributes (`snapshot` or `replay`).
func (i *Instrumentation) RecordQuery(op string, elapsed time.Duration) {
	if i == nil {
		return
	}
	i.streamCPUNanos.Add(elapsed.Nanoseconds())
	i.queryDuration.Record(i.bgCtx, elapsed.Seconds(), metric.WithAttributes(
		attribute.String("op", op),
	))
}

// RecordShed increments the adaptive load-shedding / duplicate-coalescing counter.
func (i *Instrumentation) RecordShed(reason ShedReason, sev Severity) {
	if i == nil || reason == ShedNone {
		return
	}
	i.recordsShed.Add(i.bgCtx, 1, metric.WithAttributes(
		attribute.String("reason", string(reason)),
		attribute.String("severity", sev.String()),
	))
}

// RecordK8sIngressFiltered increments the suppressed routine K8s event counter.
func (i *Instrumentation) RecordK8sIngressFiltered(reason string) {
	if i == nil {
		return
	}
	if reason == "" {
		reason = "routine"
	}
	i.k8sIngressFiltered.Add(i.bgCtx, 1, metric.WithAttributes(
		attribute.String("reason", reason),
	))
}

// RecordCRDPromotion records a Tier-2 full CRD JSON read outcome (`cache_hit`, `fetch`, `error`).
func (i *Instrumentation) RecordCRDPromotion(ctx context.Context, outcome string) {
	if i == nil {
		return
	}
	i.crdPromotions.Add(ctx, 1, metric.WithAttributes(
		attribute.String("outcome", outcome),
	))
}

// RecordAnomaly increments the surfaced anomaly counter.
func (i *Instrumentation) RecordAnomaly(detector string, sev Severity) {
	if i == nil {
		return
	}
	i.anomaliesSurfaced.Add(i.bgCtx, 1, metric.WithAttributes(
		attribute.String("detector", detector),
		attribute.String("severity", sev.String()),
	))
}

// RecordSubscriberDrops increments the slow-consumer drop counter.
func (i *Instrumentation) RecordSubscriberDrops(n uint64) {
	if i == nil || n == 0 {
		return
	}
	i.subscriberDrops.Add(i.bgCtx, int64(min(n, uint64(math.MaxInt64))))
}

// SampleResources reads zero-STW Go `runtime/metrics` heap, GC, goroutine, and
// CPU counters alongside stream-specific CPU time and optional disk footprint.
func (i *Instrumentation) SampleResources(
	horizonBytes int64,
	queryCache, crdCache, detectorCache CacheStats,
	now time.Time,
) ResourceProfile {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	samples := [6]metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
		{Name: "/memory/classes/heap/free:bytes"},
		{Name: "/gc/cycles/total:gc-cycles"},
		{Name: "/sched/goroutines:goroutines"},
		{Name: "/cpu/classes/user:cpu-seconds"},
	}
	gcSample := [1]metrics.Sample{
		{Name: "/cpu/classes/gc/total:cpu-seconds"},
	}
	metrics.Read(samples[:])
	metrics.Read(gcSample[:])

	heapAlloc := sampleUint64(&samples[0])
	heapFree := sampleUint64(&samples[2])
	heapInuse := heapAlloc + heapFree
	gcCycles := sampleUint64(&samples[3])
	goroutines := sampleUint64(&samples[4])
	userCPU := sampleFloat64(&samples[5])
	gcCPU := sampleFloat64(&gcSample[0])

	var streamNs int64
	if i != nil {
		streamNs = i.streamCPUNanos.Load()
	}
	utilPct := i.computeCPUUtilization(now, userCPU, gcCPU, streamNs)
	diskBytes := i.sampleDiskBytes(now)

	return ResourceProfile{
		HorizonBytes:       horizonBytes,
		CacheBytes:         queryCache.Bytes + crdCache.Bytes + detectorCache.Bytes,
		HeapInuseBytes:     int64(min(heapInuse, uint64(math.MaxInt64))),
		HeapAllocBytes:     int64(min(heapAlloc, uint64(math.MaxInt64))),
		DiskBytes:          diskBytes,
		StreamCPUSeconds:   float64(streamNs) / float64(time.Second),
		ProcessUserCPU:     userCPU,
		ProcessGCCPU:       gcCPU,
		CPUUtilizationPct:  utilPct,
		GCCycles:           gcCycles,
		Goroutines:         int64(min(goroutines, uint64(math.MaxInt64))),
		QueryCacheHitRatio: math.Round(queryCache.HitRatio*1000) / 1000,
		CRDCacheHitRatio:   math.Round(crdCache.HitRatio*1000) / 1000,
		DetectorCacheRatio: math.Round(detectorCache.HitRatio*1000) / 1000,
		SampledAt:          now,
	}
}

func (i *Instrumentation) computeCPUUtilization(now time.Time, userSec, gcSec float64, streamNs int64) float64 {
	if i == nil {
		return 0
	}
	prev := i.lastSample.Load()
	if prev == nil {
		i.lastSample.Store(&cpuSample{at: now, userSec: userSec, gcSec: gcSec, streamNs: streamNs})
		return 0
	}
	elapsed := now.Sub(prev.at).Seconds()
	if elapsed < 0.25 {
		return prev.utilPct
	}
	deltaCPU := max((userSec+gcSec)-(prev.userSec+prev.gcSec), 0)
	pct := math.Round((deltaCPU/elapsed)*1000) / 10
	i.lastSample.Store(&cpuSample{at: now, userSec: userSec, gcSec: gcSec, streamNs: streamNs, utilPct: pct})
	return pct
}

func (i *Instrumentation) sampleDiskBytes(now time.Time) int64 {
	if i == nil {
		return 0
	}
	dirPtr := i.diskDir.Load()
	if dirPtr == nil || *dirPtr == "" {
		return 0
	}
	if prev := i.lastDisk.Load(); prev != nil && now.Sub(prev.at) < 5*time.Second {
		return prev.bytes
	}
	i.profileMu.Lock()
	defer i.profileMu.Unlock()
	if prev := i.lastDisk.Load(); prev != nil && now.Sub(prev.at) < 5*time.Second {
		return prev.bytes
	}
	total := computeDirBytes(*dirPtr)
	i.lastDisk.Store(&diskSample{at: now, bytes: total})
	return total
}

func computeDirBytes(root string) int64 {
	var total int64
	if err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	}); err != nil {
		return total
	}
	return total
}

func sampleUint64(s *metrics.Sample) uint64 {
	if s.Value.Kind() == metrics.KindUint64 {
		return s.Value.Uint64()
	}
	return 0
}

func sampleFloat64(s *metrics.Sample) float64 {
	if s.Value.Kind() == metrics.KindFloat64 {
		return s.Value.Float64()
	}
	return 0
}

// StartStreamSpan opens an OpenTelemetry span on the `paprika.stream` tracer.
func StartStreamSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return streamTracer.Start(ctx, name, trace.WithAttributes(attrs...))
}

// startBackgroundSpan starts an OpenTelemetry span using the engine's
// instrumentation background context for non-request pipeline events.
func (i *Instrumentation) startBackgroundSpan(name string, attrs ...attribute.KeyValue) trace.Span {
	if i == nil || i.bgCtx == nil {
		return nil
	}
	_, span := streamTracer.Start(i.bgCtx, name, trace.WithAttributes(attrs...))
	return span
}

// EnsureDiskDirExists returns the verified path when a non-empty spill or state
// directory exists on disk.
func EnsureDiskDirExists(dir string) bool {
	if dir == "" {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}
