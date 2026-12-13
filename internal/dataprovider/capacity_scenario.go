package dataprovider

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultCapacityHistoryMinSamples bounds the minimum aggregate observations
	// required before a scenario intersection may be computed.
	DefaultCapacityHistoryMinSamples = 12
	// DefaultCapacityHistoryMinCoveragePercent requires at least 50% time-window coverage.
	DefaultCapacityHistoryMinCoveragePercent = 50.0
	// DefaultCapacityHistoryMaxSamples bounds in-memory retention per cluster scope.
	DefaultCapacityHistoryMaxSamples = 2016 // 7 days at 5-minute cadence

	// CapacityAssumptionNotice states clearly that scenario crossings are declared assumptions, not forecasts.
	CapacityAssumptionNotice = "Scenario intersections use declared linear growth assumptions against aggregate historical demand, not forecasts."
	// CapacitySchedulabilityNotice separates aggregate headroom from Kubernetes placement constraints.
	CapacitySchedulabilityNotice = "Aggregate headroom does not prove pod schedulability; node fragmentation, taints, affinity, and pod disruption constraints remain separate."
	// CapacityHPANotice clarifies autoscaler assumptions and confirms zero scaling writes occur.
	CapacityHPANotice = "Horizontal Pod Autoscaler (HPA) behavior depends on pod readiness, missing-metric handling, and stabilization windows; no provisioning or scaling writes occur."
)

// CapacityResourceKind selects the capacity dimension evaluated in a scenario.
type CapacityResourceKind string

const (
	CapacityResourceCPU    CapacityResourceKind = "cpu_vcpu"
	CapacityResourceMemory CapacityResourceKind = "memory_gib"
)

// DemandStatistic selects the aggregate historical statistic computed across the time series.
type DemandStatistic string

const (
	DemandStatisticAggregateP95 DemandStatistic = "aggregate_p95"
	DemandStatisticAggregateP99 DemandStatistic = "aggregate_p99"
	DemandStatisticAggregateP50 DemandStatistic = "aggregate_p50"
)

// HistoryQualityState describes whether historical aggregate demand supports scenario projection.
type HistoryQualityState string

const (
	HistoryStateSufficient   HistoryQualityState = "sufficient"
	HistoryStateInsufficient HistoryQualityState = "insufficient"
	HistoryStateMissing      HistoryQualityState = "missing"
	HistoryStateIncompatible HistoryQualityState = "incompatible"
)

// CapacityDemandSample records one cluster-aggregate capacity observation at a point in time.
// Missing usage stays explicit via UsageAvailable=false and is never converted to zero.
type CapacityDemandSample struct {
	ObservedAt        time.Time `json:"observedAt"`
	AllocatableVCPU   float64   `json:"allocatableVcpu"`
	RequestedVCPU     float64   `json:"requestedVcpu"`
	UsedVCPU          float64   `json:"usedVcpu"`
	UsageAvailable    bool      `json:"usageAvailable"`
	AllocatableMemGiB float64   `json:"allocatableMemGib"`
	RequestedMemGiB   float64   `json:"requestedMemGib"`
	UsedMemGiB        float64   `json:"usedMemGib"`
	MemUsageAvailable bool      `json:"memUsageAvailable"`
	NodeCount         int32     `json:"nodeCount"`
	CadenceSeconds    int32     `json:"cadenceSeconds"`
}

// CapacityHistoryStore retains bounded aggregate demand samples per scope key ("namespace/cluster").
type CapacityHistoryStore struct {
	mu         sync.RWMutex
	maxSamples int
	byScope    map[string][]CapacityDemandSample
}

// NewCapacityHistoryStore constructs an in-memory ring store for aggregate cluster capacity history.
func NewCapacityHistoryStore(maxSamples int) *CapacityHistoryStore {
	if maxSamples <= 0 {
		maxSamples = DefaultCapacityHistoryMaxSamples
	}
	return &CapacityHistoryStore{
		maxSamples: maxSamples,
		byScope:    make(map[string][]CapacityDemandSample),
	}
}

// Record appends one aggregate observation for a cluster scope, ignoring out-of-order duplicates
// within 1 second of the latest recorded sample.
func (s *CapacityHistoryStore) Record(scope string, sample *CapacityDemandSample) {
	if s == nil || sample == nil || strings.TrimSpace(scope) == "" {
		return
	}
	entry := *sample
	if entry.ObservedAt.IsZero() {
		entry.ObservedAt = time.Now().UTC()
	} else {
		entry.ObservedAt = entry.ObservedAt.UTC()
	}
	if entry.CadenceSeconds <= 0 {
		entry.CadenceSeconds = 300
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	series := s.byScope[scope]
	if len(series) > 0 && entry.ObservedAt.Sub(series[len(series)-1].ObservedAt) < time.Second &&
		!entry.ObservedAt.Before(series[len(series)-1].ObservedAt) {
		series[len(series)-1] = entry
		s.byScope[scope] = series
		return
	}
	series = append(series, entry)
	if len(series) > s.maxSamples {
		series = slices.Clone(series[len(series)-s.maxSamples:])
	}
	s.byScope[scope] = series
}

// Samples returns a copy of observations for scope at or after since.
func (s *CapacityHistoryStore) Samples(scope string, since time.Time) []CapacityDemandSample {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	series := s.byScope[scope]
	if len(series) == 0 {
		return nil
	}
	out := make([]CapacityDemandSample, 0, len(series))
	for i := range series {
		if !since.IsZero() && series[i].ObservedAt.Before(since) {
			continue
		}
		out = append(out, series[i])
	}
	return out
}

// CapacityLiveSnapshot carries the distinct live snapshot quantities (never conflated).
type CapacityLiveSnapshot struct {
	Allocatable          float64
	AllocatableAvailable bool
	Requested            float64
	RequestedAvailable   bool
	CurrentUsed          float64
	CurrentUsedAvailable bool
	UsageProvider        string
	ObservedAt           time.Time
}

// CapacityScenarioDelta declares one hypothetical capacity addition to compare against baseline.
type CapacityScenarioDelta struct {
	ID            string
	Label         string
	AddedCapacity float64
}

// CapacityScenarioInput contains all explicit assumptions and observations for scenario evaluation.
type CapacityScenarioInput struct {
	Population                string
	Resource                  CapacityResourceKind
	Statistic                 DemandStatistic
	HistoryWindow             time.Duration
	CadenceSeconds            int32
	MinRequiredSamples        int
	MinCoveragePercent        float64
	ReservePercent            float64
	AssumedGrowthPerWeek      float64
	HorizonWeeks              float64
	HistoryIncompatibleReason string
	Live                      CapacityLiveSnapshot
	Samples                   []CapacityDemandSample
	Scenarios                 []CapacityScenarioDelta
	Now                       time.Time
}

// CapacityHistorySummary makes population, statistic, interval, cadence, and coverage explicit.
type CapacityHistorySummary struct {
	Statistic            DemandStatistic
	Population           string
	WindowStart          time.Time
	WindowEnd            time.Time
	HistoryIntervalLabel string
	CadenceSeconds       int32
	ValidSampleCount     int32
	TotalSampleCount     int32
	ExpectedSampleCount  int32
	CoveragePercent      float64
	State                HistoryQualityState
	UnavailableReason    string
}

// CapacityScenarioRow is one evaluated capacity boundary (baseline or expanded capacity).
type CapacityScenarioRow struct {
	ID                   string
	Label                string
	IsBaseline           bool
	AddedCapacity        float64
	Allocatable          float64
	ReservePercent       float64
	ReserveCapacity      float64
	UsableCapacity       float64
	AggregateDemand      float64
	AggregateDemandValid bool
	ProjectionEnabled    bool
	ProjectionReason     string
	AlreadyExceeded      bool
	CrossingWeeks        float64
	CrossingAvailable    bool
	IntersectionLabel    string
}

// CapacityScenarioEvaluation is the complete read-only result for F18.
type CapacityScenarioEvaluation struct {
	Resource             CapacityResourceKind
	UnitLabel            string
	Live                 CapacityLiveSnapshot
	History              CapacityHistorySummary
	AggregateDemand      float64
	AggregateDemandValid bool
	ReservePercent       float64
	AssumedGrowthPerWeek float64
	HorizonWeeks         float64
	Scenarios            []CapacityScenarioRow
	AssumptionNotice     string
	SchedulabilityNotice string
	HPANotice            string
	ObservedAt           time.Time
}

// EvaluateCapacityScenarios joins live capacity with historical aggregate demand and
// explicit scenario assumptions. Reserve is recalculated per scenario; missing or
// insufficient history disables dependent projections without converting gaps to zero.
func EvaluateCapacityScenarios(in *CapacityScenarioInput) CapacityScenarioEvaluation {
	now := in.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	resource := in.Resource
	if resource == "" {
		resource = CapacityResourceCPU
	}
	stat := in.Statistic
	if stat == "" {
		stat = DemandStatisticAggregateP95
	}
	window := in.HistoryWindow
	if window <= 0 {
		window = 7 * 24 * time.Hour
	}
	cadence := in.CadenceSeconds
	if cadence <= 0 {
		cadence = 300
	}
	reservePct := clampFloat(in.ReservePercent, 0, 95)
	horizonWeeks := in.HorizonWeeks
	if horizonWeeks <= 0 {
		horizonWeeks = 8.0
	}

	history, aggDemand, aggValid := summarizeAggregateDemandHistory(in, resource, stat, window, cadence, now)
	deltas := normalizeScenarioDeltas(in.Scenarios, resourceUnitLabel(resource))

	rows := make([]CapacityScenarioRow, 0, len(deltas))
	for i := range deltas {
		rows = append(rows, evaluateSingleCapacityScenario(
			deltas[i],
			&in.Live,
			reservePct,
			in.AssumedGrowthPerWeek,
			aggDemand,
			aggValid,
			history.State,
			history.UnavailableReason,
			resourceUnitLabel(resource),
		))
	}

	return CapacityScenarioEvaluation{
		Resource:             resource,
		UnitLabel:            resourceUnitLabel(resource),
		Live:                 in.Live,
		History:              history,
		AggregateDemand:      aggDemand,
		AggregateDemandValid: aggValid,
		ReservePercent:       reservePct,
		AssumedGrowthPerWeek: in.AssumedGrowthPerWeek,
		HorizonWeeks:         horizonWeeks,
		Scenarios:            rows,
		AssumptionNotice:     CapacityAssumptionNotice,
		SchedulabilityNotice: CapacitySchedulabilityNotice,
		HPANotice:            CapacityHPANotice,
		ObservedAt:           now,
	}
}

func summarizeAggregateDemandHistory(
	in *CapacityScenarioInput,
	resource CapacityResourceKind,
	stat DemandStatistic,
	window time.Duration,
	cadence int32,
	now time.Time,
) (summary CapacityHistorySummary, aggDemand float64, valid bool) {
	windowStart := now.Add(-window)
	minSamples := in.MinRequiredSamples
	if minSamples <= 0 {
		minSamples = DefaultCapacityHistoryMinSamples
	}
	minCoverage := in.MinCoveragePercent
	if minCoverage <= 0 {
		minCoverage = DefaultCapacityHistoryMinCoveragePercent
	}

	expected := max(int(window.Seconds())/int(cadence), 1)
	validValues, incompatibleReason := extractValidAggregateValues(in.Samples, resource, windowStart)
	if in.HistoryIncompatibleReason != "" {
		incompatibleReason = in.HistoryIncompatibleReason
	}
	coverage := math.Min(100.0, (float64(len(validValues))/float64(expected))*100.0)

	summary = CapacityHistorySummary{
		Statistic:            stat,
		Population:           in.Population,
		WindowStart:          windowStart,
		WindowEnd:            now,
		HistoryIntervalLabel: formatHistoryWindowLabel(window),
		CadenceSeconds:       cadence,
		ValidSampleCount:     safeInt32Capacity(len(validValues)),
		TotalSampleCount:     safeInt32Capacity(len(in.Samples)),
		ExpectedSampleCount:  safeInt32Capacity(expected),
		CoveragePercent:      math.Round(coverage*10) / 10,
	}

	if incompatibleReason != "" {
		summary.State = HistoryStateIncompatible
		summary.UnavailableReason = incompatibleReason
		return summary, 0, false
	}
	if len(in.Samples) == 0 || len(validValues) == 0 {
		summary.State = HistoryStateMissing
		summary.UnavailableReason = "No historical aggregate usage observations are retained for this window; projections are disabled without filling missing values with zero."
		return summary, 0, false
	}
	if len(validValues) < minSamples || coverage < minCoverage {
		summary.State = HistoryStateInsufficient
		summary.UnavailableReason = fmt.Sprintf(
			"Insufficient historical aggregate demand (%d valid samples, %.1f%% coverage; need at least %d samples and %.0f%% coverage). Projections are disabled.",
			len(validValues), summary.CoveragePercent, minSamples, minCoverage,
		)
		return summary, 0, false
	}

	summary.State = HistoryStateSufficient
	aggDemand = computeAggregatePercentile(validValues, stat)
	return summary, aggDemand, true
}

func extractValidAggregateValues(
	samples []CapacityDemandSample,
	resource CapacityResourceKind,
	windowStart time.Time,
) (values []float64, incompatibleReason string) {
	values = make([]float64, 0, len(samples))
	var minCadence, maxCadence int32
	for i := range samples {
		s := samples[i]
		if !windowStart.IsZero() && s.ObservedAt.Before(windowStart) {
			continue
		}
		updateCadenceRange(s.CadenceSeconds, &minCadence, &maxCadence)
		val, ok := sampleAggregateValue(&s, resource)
		if !ok {
			continue
		}
		if math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
			return nil, "Historical aggregate demand series contains non-finite or negative values; projections are disabled without filling missing values with zero."
		}
		values = append(values, val)
	}
	if minCadence > 0 && maxCadence > minCadence*2 {
		return nil, fmt.Sprintf(
			"Historical aggregate demand series mixes incompatible sampling cadences (%ds to %ds); projections are disabled.",
			minCadence, maxCadence,
		)
	}
	return values, ""
}

func updateCadenceRange(cadence int32, minCadence, maxCadence *int32) {
	if cadence <= 0 {
		return
	}
	if *minCadence == 0 || cadence < *minCadence {
		*minCadence = cadence
	}
	if cadence > *maxCadence {
		*maxCadence = cadence
	}
}

func sampleAggregateValue(s *CapacityDemandSample, resource CapacityResourceKind) (float64, bool) {
	if resource == CapacityResourceMemory {
		return s.UsedMemGiB, s.MemUsageAvailable
	}
	return s.UsedVCPU, s.UsageAvailable
}

// computeAggregatePercentile computes the exact percentile from the sorted
// aggregate-demand time series (never summing per-host percentiles).
func computeAggregatePercentile(values []float64, stat DemandStatistic) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Clone(values)
	sort.Float64s(sorted)
	p := 0.95
	switch stat {
	case DemandStatisticAggregateP99:
		p = 0.99
	case DemandStatisticAggregateP50:
		p = 0.50
	case DemandStatisticAggregateP95:
		p = 0.95
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	idx = max(0, min(idx, len(sorted)-1))
	return math.Round(sorted[idx]*100) / 100
}

func evaluateSingleCapacityScenario(
	delta CapacityScenarioDelta,
	live *CapacityLiveSnapshot,
	reservePct, growthPerWeek, aggDemand float64,
	aggValid bool,
	historyState HistoryQualityState,
	historyReason, unit string,
) CapacityScenarioRow {
	allocatable := live.Allocatable + delta.AddedCapacity
	usable := round2(allocatable * (1.0 - reservePct/100.0))
	reserveCap := round2(allocatable - usable)

	row := CapacityScenarioRow{
		ID:                   delta.ID,
		Label:                delta.Label,
		IsBaseline:           delta.AddedCapacity == 0,
		AddedCapacity:        delta.AddedCapacity,
		Allocatable:          round2(allocatable),
		ReservePercent:       reservePct,
		ReserveCapacity:      reserveCap,
		UsableCapacity:       usable,
		AggregateDemand:      aggDemand,
		AggregateDemandValid: aggValid,
	}

	if !live.AllocatableAvailable || allocatable <= 0 {
		row.ProjectionReason = "Allocatable capacity is unavailable; reserve boundary cannot be computed."
		row.IntersectionLabel = "Unavailable"
		return row
	}
	if historyState != HistoryStateSufficient || !aggValid {
		row.ProjectionReason = historyReason
		row.IntersectionLabel = "Disabled (insufficient history)"
		return row
	}
	row.ProjectionEnabled = true

	if aggDemand >= usable {
		row.AlreadyExceeded = true
		row.CrossingAvailable = true
		row.CrossingWeeks = 0
		row.IntersectionLabel = formatQty(usable, unit) + " at 0.0 weeks (already at or above usable)"
		return row
	}
	if growthPerWeek <= 0 {
		row.ProjectionReason = "Assumed weekly demand growth is 0; demand stays below usable boundary under this assumption."
		row.IntersectionLabel = "No crossing (0 growth)"
		return row
	}
	weeks := round2((usable - aggDemand) / growthPerWeek)
	row.CrossingAvailable = true
	row.CrossingWeeks = weeks
	row.IntersectionLabel = fmt.Sprintf("%s at %.1f weeks", formatQty(usable, unit), weeks)
	return row
}

func normalizeScenarioDeltas(in []CapacityScenarioDelta, unit string) []CapacityScenarioDelta {
	out := make([]CapacityScenarioDelta, 0, len(in)+1)
	out = append(out, CapacityScenarioDelta{
		ID:            "baseline",
		Label:         "Baseline",
		AddedCapacity: 0,
	})
	for i := range in {
		d := in[i]
		if d.AddedCapacity <= 0 {
			continue
		}
		id := strings.TrimSpace(d.ID)
		if id == "" {
			id = fmt.Sprintf("add-%g", d.AddedCapacity)
		}
		lbl := strings.TrimSpace(d.Label)
		if lbl == "" {
			lbl = "Add " + formatQty(d.AddedCapacity, unit)
		}
		out = append(out, CapacityScenarioDelta{
			ID:            id,
			Label:         lbl,
			AddedCapacity: d.AddedCapacity,
		})
	}
	return out
}

func resourceUnitLabel(r CapacityResourceKind) string {
	if r == CapacityResourceMemory {
		return "GiB"
	}
	return "vCPU"
}

func formatQty(val float64, unit string) string {
	if math.Abs(val-math.Round(val)) < 0.005 {
		return fmt.Sprintf("%.0f %s", math.Round(val), unit)
	}
	return fmt.Sprintf("%.1f %s", val, unit)
}

func formatHistoryWindowLabel(d time.Duration) string {
	hours := int(d.Hours())
	if hours >= 24 && hours%24 == 0 {
		return fmt.Sprintf("%dd", hours/24)
	}
	return fmt.Sprintf("%dh", max(hours, 1))
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func safeInt32Capacity(n int) int32 {
	if n < 0 {
		return 0
	}
	if n > 1<<30 {
		return 1 << 30
	}
	return int32(n)
}
