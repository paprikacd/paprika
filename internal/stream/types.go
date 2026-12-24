// Package stream implements Paprika's activity-driven real-time telemetry,
// Kubernetes resource/event, pod log, metric, trace, and anomaly-correlation
// streaming library.
//
// Built-in Kubernetes resources are watched over Kubernetes protobuf wire
// encoding, while CustomResourceDefinitions use lightweight protobuf
// PartialObjectMetadata watches and promote to targeted full JSON reads only
// when an entity enters the active attention window or changes generation.
package stream

import (
	"maps"
	"path/filepath"
	"strings"
	"time"

	"go.opentelemetry.io/otel/metric"
)

// SignalKind identifies the telemetry or Kubernetes domain of a stream record.
type SignalKind string

const (
	SignalK8sEvent    SignalKind = "k8s_event"
	SignalK8sResource SignalKind = "k8s_resource"
	SignalLog         SignalKind = "log"
	SignalMetric      SignalKind = "metric"
	SignalTrace       SignalKind = "trace"
	SignalAlert       SignalKind = "alert"
	SignalRollout     SignalKind = "rollout"
	SignalAnomaly     SignalKind = "anomaly"
)

// Severity orders record and anomaly urgency for filtering, compaction, and
// retention priority under memory pressure.
type Severity uint8

const (
	SeverityInfo Severity = iota + 1
	SeverityWarning
	SeverityError
	SeverityCritical
)

// String returns the canonical lowercase severity label.
func (s Severity) String() string {
	switch s {
	case SeverityInfo:
		return "info"
	case SeverityWarning:
		return "warning"
	case SeverityError:
		return "error"
	case SeverityCritical:
		return "critical"
	default:
		return "info"
	}
}

// WireEncoding records how a Kubernetes or telemetry record arrived so operators
// can verify protobuf vs CRD metadata-only vs targeted full JSON streaming.
type WireEncoding string

const (
	WireK8sProtobuf      WireEncoding = "k8s_protobuf"
	WireCRDMetadataProto WireEncoding = "crd_metadata_protobuf"
	WireCRDFullJSON      WireEncoding = "crd_full_json"
	WireTelemetry        WireEncoding = "telemetry"
	WireDerived          WireEncoding = "derived"
)

// FocusTier classifies how much streaming capacity the Attention Controller
// allocates to an entity.
type FocusTier uint8

const (
	FocusCool FocusTier = iota + 1
	FocusWarm
	FocusHot
	FocusPinned
)

// String returns the canonical lowercase focus tier label.
func (t FocusTier) String() string {
	switch t {
	case FocusCool:
		return "cool"
	case FocusWarm:
		return "warm"
	case FocusHot:
		return "hot"
	case FocusPinned:
		return "pinned"
	default:
		return "cool"
	}
}

// AnomalyStatus describes the lifecycle state of a surfaced anomaly event.
type AnomalyStatus string

const (
	AnomalyActive       AnomalyStatus = "active"
	AnomalyEscalating   AnomalyStatus = "escalating"
	AnomalyMitigating   AnomalyStatus = "mitigating"
	AnomalyAcknowledged AnomalyStatus = "acknowledged"
	AnomalyResolved     AnomalyStatus = "resolved"
)

// DrilldownKind categorizes a typed navigation target attached to a surfaced anomaly.
type DrilldownKind string

const (
	DrilldownDashboard   DrilldownKind = "dashboard"
	DrilldownApplication DrilldownKind = "application"
	DrilldownLogs        DrilldownKind = "logs"
	DrilldownAlerts      DrilldownKind = "alerts"
	DrilldownEvents      DrilldownKind = "events"
	DrilldownRollout     DrilldownKind = "rollout"
	DrilldownCluster     DrilldownKind = "cluster"
	DrilldownTrace       DrilldownKind = "trace"
)

// EntityKey identifies the Kubernetes / Paprika entity a record or anomaly
// belongs to, forming the canonical correlation key across signals.
type EntityKey struct {
	Cluster     string
	Namespace   string
	Application string
	Kind        string
	Name        string
	Pod         string
	Container   string
	APIVersion  string
}

// entityScopeKey is a comparable, allocation-free lookup key for canonical
// (cluster, namespace, application) scopes used by hot typed maps and LRUs.
type entityScopeKey struct {
	cluster   string
	namespace string
	app       string
}

func makeEntityScopeKey(e *EntityKey) entityScopeKey {
	if e == nil {
		return entityScopeKey{cluster: "in-cluster"}
	}
	c, ns, app := entityScope(e)
	return entityScopeKey{cluster: c, namespace: ns, app: app}
}

func (k entityScopeKey) String() string {
	switch {
	case k.namespace != "" && k.app != "":
		return k.cluster + "/" + k.namespace + "/" + k.app
	case k.namespace != "":
		return k.cluster + "/" + k.namespace
	default:
		return k.cluster
	}
}

func hashEntityScopeKey(k entityScopeKey) uint64 {
	h := HashString(k.cluster)
	h ^= HashString(k.namespace) * 11400714819323198485
	h ^= HashString(k.app) * 14029467366897019727
	return h
}

func parseFocusKeyScope(focusKey string) entityScopeKey {
	cluster, rest, hasNS := strings.Cut(focusKey, "/")
	if cluster == "" {
		cluster = "in-cluster"
	}
	if !hasNS {
		return entityScopeKey{cluster: cluster}
	}
	ns, app, hasApp := strings.Cut(rest, "/")
	if !hasApp {
		return entityScopeKey{cluster: cluster, namespace: ns}
	}
	return entityScopeKey{cluster: cluster, namespace: ns, app: app}
}

// trimSpaceFast avoids scanning ASCII strings that have no leading or trailing
// whitespace (99.9%+ of interned Kubernetes metadata strings).
func trimSpaceFast(s string) string {
	n := len(s)
	if n == 0 {
		return ""
	}
	if s[0] > ' ' && s[n-1] > ' ' {
		return s
	}
	return strings.TrimSpace(s)
}

// FocusKey returns the canonical attention and correlation scope key
// ("cluster/namespace/app", degrading cleanly when app or namespace is empty).
func (e *EntityKey) FocusKey() string {
	return makeEntityScopeKey(e).String()
}

// entityScope extracts the canonical (cluster, namespace, application) tuple
// without allocating a joined string key.
func entityScope(e *EntityKey) (cluster, ns, app string) {
	cluster = trimSpaceFast(e.Cluster)
	if cluster == "" {
		cluster = "in-cluster"
	}
	ns = trimSpaceFast(e.Namespace)
	app = trimSpaceFast(e.Application)
	if app == "" && e.Kind != "" && e.Name != "" {
		app = inferAppFromName(e.Kind, e.Name)
	}
	return cluster, ns, app
}

func inferAppFromName(kind, name string) string {
	if strings.EqualFold(kind, "rollout") {
		if base := strings.TrimSuffix(name, "-rollout"); base != "" {
			return base
		}
		return name
	}
	isPod := strings.EqualFold(kind, "pod")
	if !isPod && !strings.EqualFold(kind, "replicaset") {
		return name
	}
	last := strings.LastIndexByte(name, '-')
	if last <= 0 {
		return name
	}
	base := name[:last]
	if isPod && !isStatefulOrdinal(name[last+1:]) {
		if prev := strings.LastIndexByte(base, '-'); prev > 0 {
			base = base[:prev]
		}
	}
	return stripRolloutTrackSuffix(base)
}

func isStatefulOrdinal(seg string) bool {
	if seg == "" || len(seg) > 3 {
		return false
	}
	if len(seg) > 1 && seg[0] == '0' {
		return false
	}
	for i := range len(seg) {
		if seg[i] < '0' || seg[i] > '9' {
			return false
		}
	}
	return true
}

func stripRolloutTrackSuffix(name string) string {
	for _, suffix := range []string{"-canary", "-preview", "-stable"} {
		if strings.HasSuffix(name, suffix) && len(name) > len(suffix) {
			return name[:len(name)-len(suffix)]
		}
	}
	return name
}

// MetricReading holds an observed numeric telemetry value and its online
// anomaly baseline statistics.
type MetricReading struct {
	MetricName   string
	Value        float64
	BaselineMean float64
	ZScore       float64
	Unit         string
}

// Record is one immutable signal observation flowing through the stream engine.
type Record struct {
	Sequence         uint64
	ID               string
	Timestamp        time.Time
	Signal           SignalKind
	Severity         Severity
	Entity           EntityKey
	Source           string
	WireEncoding     WireEncoding
	Summary          string
	Body             string
	Labels           map[string]string
	Object           map[string]any `json:"object,omitempty"`
	Metric           *MetricReading
	TraceID          string
	SpanDurationMs   float64
	ResourceVersion  string
	Fingerprint      string
	CoalescedCount   uint32
	AnomalyID        string
	EstimatedBytes   int
	metadataEnriched bool
	objectSanitized  bool
}

// Clone returns a deep copy safe for concurrent readers.
func (r *Record) Clone() Record {
	out := *r
	if r.Labels != nil {
		out.Labels = maps.Clone(r.Labels)
	}
	if r.Object != nil {
		out.Object = cloneAnyMap(r.Object)
	}
	if r.Metric != nil {
		m := *r.Metric
		out.Metric = &m
	}
	return out
}

// cloneSharedObject copies mutable top-level fields (Labels, Metric) while
// sharing the immutable sanitized Object map across internal caches (CRD LRU,
// FlightRecorder capsules). Callers must never mutate Record.Object in place.
func (r *Record) cloneSharedObject() Record {
	out := *r
	if r.Labels != nil {
		out.Labels = maps.Clone(r.Labels)
	}
	if r.Metric != nil {
		m := *r.Metric
		out.Metric = &m
	}
	return out
}

// EstimateBytes returns a deterministic memory footprint estimate for bounded
// horizon accounting.
func (r *Record) EstimateBytes() int {
	const fixedOverhead = 256
	n := fixedOverhead +
		len(r.ID) + len(r.Signal) + len(r.Source) + len(r.WireEncoding) +
		len(r.Summary) + len(r.Body) + len(r.TraceID) + len(r.ResourceVersion) +
		len(r.Fingerprint) + len(r.AnomalyID) +
		len(r.Entity.Cluster) + len(r.Entity.Namespace) + len(r.Entity.Application) +
		len(r.Entity.Kind) + len(r.Entity.Name) + len(r.Entity.Pod) +
		len(r.Entity.Container) + len(r.Entity.APIVersion)
	for k, v := range r.Labels {
		n += len(k) + len(v) + 32
	}
	if len(r.Object) > 0 {
		n += estimateObjectMapBytes(r.Object, 0)
	}
	if r.Metric != nil {
		n += 64 + len(r.Metric.MetricName) + len(r.Metric.Unit)
	}
	return n
}

const (
	maxRecordObjectDepth   = 6
	maxRecordObjectKeys    = 64
	maxRecordObjectListLen = 32
	maxRecordObjectStrLen  = 512
)

func sanitizeRecordObject(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	return sanitizeMapDepth(in, 0)
}

func isIgnoredObjectKey(k string) bool {
	return k == "managedFields" || k == "last-applied-configuration" || k == "kubectl.kubernetes.io/last-applied-configuration"
}

func isMetadataStringMapKey(k string, depth int) bool {
	return depth == 1 && (k == "annotations" || k == "labels")
}

func sanitizeMapDepth(in map[string]any, depth int) map[string]any {
	if len(in) == 0 || depth > maxRecordObjectDepth {
		return nil
	}
	limit := min(len(in), maxRecordObjectKeys)
	out := make(map[string]any, limit)
	for k, v := range in {
		if len(out) >= limit {
			break
		}
		if isIgnoredObjectKey(k) {
			continue
		}
		if isMetadataStringMapKey(k, depth) {
			if sm, ok := coerceStringMap(v); ok {
				out[k] = sm
				continue
			}
		}
		if clean, ok := sanitizeObjectValue(v, depth+1); ok {
			out[k] = clean
		}
	}
	return out
}

func coerceStringMap(v any) (map[string]string, bool) {
	switch raw := v.(type) {
	case map[string]string:
		if len(raw) == 0 {
			return nil, false
		}
		return cloneSmallMap(raw), true
	case map[string]any:
		return coerceAnyStringMap(raw)
	default:
		return nil, false
	}
}

func coerceAnyStringMap(raw map[string]any) (map[string]string, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	limit := min(len(raw), maxRecordObjectKeys)
	out := make(map[string]string, limit)
	for k, val := range raw {
		if len(out) >= limit {
			break
		}
		if s, ok := val.(string); ok {
			if len(s) > maxRecordObjectStrLen {
				s = s[:maxRecordObjectStrLen]
			}
			out[internString(k)] = s
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func sanitizeObjectValue(v any, depth int) (any, bool) {
	switch val := v.(type) {
	case nil:
		return nil, false
	case string:
		if len(val) > maxRecordObjectStrLen {
			return val[:maxRecordObjectStrLen], true
		}
		return val, true
	case bool, int, int32, int64, uint32, uint64, float32, float64:
		return val, true
	case map[string]any:
		sub := sanitizeMapDepth(val, depth)
		if len(sub) == 0 {
			return nil, false
		}
		return sub, true
	case map[string]string:
		return cloneSmallMap(val), len(val) > 0
	case []any:
		return sanitizeSliceDepth(val, depth)
	default:
		return nil, false
	}
}

func sanitizeSliceDepth(in []any, depth int) ([]any, bool) {
	if len(in) == 0 || depth > maxRecordObjectDepth {
		return nil, false
	}
	limit := min(len(in), maxRecordObjectListLen)
	out := make([]any, 0, limit)
	for i := range limit {
		if clean, ok := sanitizeObjectValue(in[i], depth+1); ok {
			out = append(out, clean)
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func cloneAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneAnyValue(v)
	}
	return out
}

func cloneAnyValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneAnyMap(val)
	case map[string]string:
		return maps.Clone(val)
	case []any:
		cp := make([]any, len(val))
		for i := range val {
			cp[i] = cloneAnyValue(val[i])
		}
		return cp
	default:
		return val
	}
}

func estimateObjectMapBytes(m map[string]any, depth int) int {
	if len(m) == 0 || depth > maxRecordObjectDepth {
		return 0
	}
	total := 48
	for k, v := range m {
		total += len(k) + 24
		switch val := v.(type) {
		case string:
			total += len(val)
		case map[string]any:
			total += estimateObjectMapBytes(val, depth+1)
		case map[string]string:
			for lk, lv := range val {
				total += len(lk) + len(lv) + 16
			}
		case []any:
			total += len(val) * 32
		}
	}
	return total
}

// EvidenceItem captures one supporting observation attached to an AnomalyEvent.
type EvidenceItem struct {
	Timestamp time.Time
	Signal    SignalKind
	Severity  Severity
	Summary   string
	Detail    string
	Source    string
	TraceID   string
}

// DrilldownLink is a typed operational jump link attached to an AnomalyEvent.
type DrilldownLink struct {
	Kind     DrilldownKind
	Label    string
	Href     string
	TargetID string
}

// AnomalyEvent is an automatically detected and correlated operational issue
// bubbled up by the stream processor with full metadata and drilldowns.
type AnomalyEvent struct {
	ID              string
	Sequence        uint64
	Fingerprint     string
	Title           string
	Summary         string
	Detector        string
	Severity        Severity
	Confidence      float64
	Status          AnomalyStatus
	FirstSeen       time.Time
	LastSeen        time.Time
	OccurrenceCount uint32
	Entity          EntityKey
	AffectedSignals []SignalKind
	Evidence        []EvidenceItem
	Metadata        map[string]string
	Drilldowns      []DrilldownLink
	CausalityHint   string
}

// Clone returns a deep copy of AnomalyEvent safe for concurrent delivery.
func (a *AnomalyEvent) Clone() AnomalyEvent {
	out := *a
	if len(a.AffectedSignals) > 0 {
		out.AffectedSignals = append([]SignalKind(nil), a.AffectedSignals...)
	}
	if len(a.Evidence) > 0 {
		out.Evidence = append([]EvidenceItem(nil), a.Evidence...)
	}
	if a.Metadata != nil {
		out.Metadata = maps.Clone(a.Metadata)
	}
	if len(a.Drilldowns) > 0 {
		out.Drilldowns = append([]DrilldownLink(nil), a.Drilldowns...)
	}
	return out
}

// FocusTarget describes one entity tracked by the Attention Controller.
type FocusTarget struct {
	Key             string
	Cluster         string
	Namespace       string
	Application     string
	Score           float64
	Tier            FocusTier
	Pinned          bool
	ActiveLogTails  int
	CRDFullPromoted bool
	AnomalyCount    int
	LastActivity    time.Time
	TopReason       string
}

// WatcherStats summarizes active K8s protobuf, CRD metadata, CRD full, and pod
// log streaming attachments across the cluster or fleet.
type WatcherStats struct {
	ActiveLogTails      int
	MaxLogTails         int
	ProtobufWatchers    int
	CRDMetadataWatchers int
	CRDFullPromotions   int
}

// HorizonStats reports live memory budget, horizon window, eviction, coalescing,
// subscription demand, observed facets, and watcher telemetry.
type HorizonStats struct {
	MaxBytes             int64
	UsedBytes            int64
	MaxRecords           int
	BufferedRecords      int
	HotWindow            time.Duration
	WarmWindow           time.Duration
	OldestSequence       uint64
	LatestSequence       uint64
	OldestTimestamp      time.Time
	EvictedCount         uint64
	CoalescedCount       uint64
	DroppedCount         uint64
	IngestRatePerSec     float64
	HotEntities          int
	WarmEntities         int
	ActiveLogTails       int
	MaxLogTails          int
	ProtobufWatchers     int
	CRDMetadataWatchers  int
	CRDFullPromotions    int
	ActiveAnomalies      int
	MemoryPressureRatio  float64
	ActiveSubscriptions  int
	FilteredIngressCount uint64
	ObservedClusters     []string
	ObservedNamespaces   []string
	ObservedKinds        []string
	HeapInuseBytes       int64
	CacheBytes           int64
	DiskBytes            int64
	CPUUtilizationPct    float64
	StreamCPUSeconds     float64
	CacheHitRatio        float64
	Goroutines           int64
	GCCycles             uint64
}

// ReplayResult is returned by Horizon.ReplaySince with exact cursor bounds.
type ReplayResult struct {
	Records        []Record
	CurrentSeq     uint64
	OldestSeq      uint64
	ResyncRequired bool
}

// SnapshotResult is returned by Engine.Snapshot for point-in-time reads.
type SnapshotResult struct {
	Records      []Record
	Anomalies    []AnomalyEvent
	FocusTargets []FocusTarget
	Stats        HorizonStats
	CurrentSeq   uint64
	OldestSeq    uint64
}

// Filter scopes stream queries, replays, and live subscriptions.
// Search supports both plain substring matching and the Query Horizon DSL
// (e.g. `cluster:prod-eu ns:commerce severity>=warning kind:Pod -ns:kube-system`).
type Filter struct {
	Clusters          map[string]bool
	Namespaces        map[string]bool
	ExcludeNamespaces map[string]bool
	Applications      map[string]bool
	Kinds             map[string]bool
	APIVersions       map[string]bool
	APIGroups         map[string]bool
	Reasons           map[string]bool
	Signals           map[string]bool
	WireEncodings     map[string]bool
	LabelSelector     map[string]string
	MinSeverity       Severity
	Search            string
	Window            time.Duration
}

// Clone returns a deep copy of Filter.
func (f *Filter) Clone() Filter {
	if f == nil {
		return Filter{}
	}
	out := *f
	out.Clusters = cloneFilterMap(f.Clusters)
	out.Namespaces = cloneFilterMap(f.Namespaces)
	out.ExcludeNamespaces = cloneFilterMap(f.ExcludeNamespaces)
	out.Applications = cloneFilterMap(f.Applications)
	out.Kinds = cloneFilterMap(f.Kinds)
	out.APIVersions = cloneFilterMap(f.APIVersions)
	out.APIGroups = cloneFilterMap(f.APIGroups)
	out.Reasons = cloneFilterMap(f.Reasons)
	out.Signals = cloneFilterMap(f.Signals)
	out.WireEncodings = cloneFilterMap(f.WireEncodings)
	if f.LabelSelector != nil {
		out.LabelSelector = maps.Clone(f.LabelSelector)
	}
	return out
}

// Matches reports whether rec satisfies the filter at reference time now.
func (f *Filter) Matches(rec *Record, now time.Time) bool {
	return CompileFilter(f).MatchesRecord(rec, now)
}

// MatchesAnomaly reports whether ev satisfies the filter criteria.
func (f *Filter) MatchesAnomaly(ev *AnomalyEvent) bool {
	return CompileFilter(f).MatchesAnomaly(ev)
}

// MatchesFocusTarget reports whether target matches the filter's cluster,
// namespace, and application scope.
func (f *Filter) MatchesFocusTarget(target *FocusTarget) bool {
	return CompileFilter(f).MatchesFocusTarget(target)
}

// Config configures the stream Engine, Query Horizon, Attention Controller, and
// Anomaly Detector with safe bounded defaults.
type Config struct {
	MaxBytes             int64
	MaxRecords           int
	HotWindow            time.Duration
	MinHotWindow         time.Duration
	MaxHotWindow         time.Duration
	WarmWindow           time.Duration
	HighWatermarkRatio   float64
	HalfLife             time.Duration
	MaxTrackedEntities   int
	MaxLogTails          int
	MaxCRDFullPromotions int
	CorrelationWindow    time.Duration
	MaxAnomalies         int
	SubscriberBuffer     int
	Governor             GovernorConfig
	FlightRecorder       FlightRecorderConfig
	DiskSpillDir         string
	Meter                metric.Meter
	DisableMetrics       bool
	Now                  func() time.Time
}

// DefaultConfig returns production-safe bounded memory and streaming budgets.
func DefaultConfig() Config {
	return Config{
		MaxBytes:             32 << 20, // 32 MiB hard horizon cap
		MaxRecords:           8192,
		HotWindow:            5 * time.Minute,
		MinHotWindow:         30 * time.Second,
		MaxHotWindow:         30 * time.Minute,
		WarmWindow:           30 * time.Minute,
		HighWatermarkRatio:   0.75,
		HalfLife:             90 * time.Second,
		MaxTrackedEntities:   512,
		MaxLogTails:          12,
		MaxCRDFullPromotions: 8,
		CorrelationWindow:    10 * time.Minute,
		MaxAnomalies:         256,
		SubscriberBuffer:     256,
		Governor:             DefaultGovernorConfig(),
		FlightRecorder:       DefaultFlightRecorderConfig(),
		Now:                  func() time.Time { return time.Now().UTC() },
	}
}

func normalizeConfig(in *Config) Config {
	def := DefaultConfig()
	if in == nil {
		return def
	}
	c := *in
	applyMemoryDefaults(&c, &def)
	applyWindowDefaults(&c, &def)
	applyBudgetDefaults(&c, &def)
	c.Governor = normalizeGovernorConfig(&c.Governor)
	fallbackDir := ""
	if c.DiskSpillDir != "" {
		fallbackDir = filepath.Join(c.DiskSpillDir, "flight-recorder")
	}
	c.FlightRecorder = normalizeFlightRecorderConfig(&c.FlightRecorder, fallbackDir)
	if c.Now == nil {
		c.Now = def.Now
	}
	return c
}

func applyMemoryDefaults(c, def *Config) {
	if c.MaxBytes <= 0 {
		c.MaxBytes = def.MaxBytes
	}
	if c.MaxRecords <= 0 {
		c.MaxRecords = def.MaxRecords
	}
	if c.HighWatermarkRatio <= 0 || c.HighWatermarkRatio >= 0.95 {
		c.HighWatermarkRatio = def.HighWatermarkRatio
	}
}

func applyWindowDefaults(c, def *Config) {
	if c.HotWindow <= 0 {
		c.HotWindow = def.HotWindow
	}
	if c.MinHotWindow <= 0 {
		c.MinHotWindow = def.MinHotWindow
	}
	if c.MaxHotWindow <= 0 {
		c.MaxHotWindow = def.MaxHotWindow
	}
	c.HotWindow = min(max(c.HotWindow, c.MinHotWindow), c.MaxHotWindow)
	if c.WarmWindow < c.HotWindow {
		c.WarmWindow = max(def.WarmWindow, c.HotWindow*2)
	}
	if c.HalfLife <= 0 {
		c.HalfLife = def.HalfLife
	}
	if c.CorrelationWindow <= 0 {
		c.CorrelationWindow = def.CorrelationWindow
	}
}

func applyBudgetDefaults(c, def *Config) {
	if c.MaxTrackedEntities <= 0 {
		c.MaxTrackedEntities = def.MaxTrackedEntities
	}
	if c.MaxLogTails <= 0 {
		c.MaxLogTails = def.MaxLogTails
	}
	if c.MaxCRDFullPromotions <= 0 {
		c.MaxCRDFullPromotions = def.MaxCRDFullPromotions
	}
	if c.MaxAnomalies <= 0 {
		c.MaxAnomalies = def.MaxAnomalies
	}
	if c.SubscriberBuffer <= 0 {
		c.SubscriberBuffer = def.SubscriberBuffer
	}
}
