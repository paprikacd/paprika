package apiserver

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/dataprovider"
)

const (
	bytesPerGiB                       = 1024.0 * 1024.0 * 1024.0
	millicoresPerVCPU                 = 1000.0
	defaultCapacityHistoryWindow      = 7 * 24 * time.Hour
	minCapacityHistoryWindow          = 15 * time.Minute
	maxCapacityHistoryWindow          = 30 * 24 * time.Hour
	defaultCapacityReservePercent     = 20.0
	defaultCapacityCPUGrowthPerWeek   = 5.0
	defaultCapacityMemGrowthPerWeek   = 16.0
	defaultCapacityHorizonWeeks       = 8.0
	defaultCapacitySampleCadenceSec   = int32(300)
	maxCapacityScenariosPerComparison = 8
)

// recordClusterCapacitySample records a live cluster capacity observation into
// the bounded in-memory aggregate history store. Missing usage stays explicit
// (UsageAvailable=false) and is never converted to zero.
func (s *PaprikaServer) recordClusterCapacitySample(namespace, name string, capMsg *paprikav1.ClusterCapacity) {
	if s == nil || s.capacityHistory == nil || capMsg == nil || namespace == "" || name == "" {
		return
	}
	cpu := capMsg.GetCpu()
	mem := capMsg.GetMemory()
	cpuAllocOK := meterAllocatableOK(cpu)
	memAllocOK := meterAllocatableOK(mem)
	if !cpuAllocOK && !memAllocOK {
		return
	}

	sample := dataprovider.CapacityDemandSample{
		ObservedAt:     resolveSampleObservedAt(s.now().UTC(), cpu, mem),
		CadenceSeconds: defaultCapacitySampleCadenceSec,
	}
	if cpuAllocOK {
		populateCPUSample(&sample, cpu)
	}
	if memAllocOK {
		populateMemSample(&sample, mem)
	}

	s.capacityHistory.Record(namespace+"/"+name, &sample)
}

func meterAllocatableOK(meter *paprikav1.ResourceMeter) bool {
	return meter != nil && meter.GetAllocatableState() == paprikav1.DataState_DATA_STATE_OK
}

func resolveSampleObservedAt(fallback time.Time, cpu, mem *paprikav1.ResourceMeter) time.Time {
	if cpu != nil && cpu.GetObservedAtUnixMs() > 0 {
		return time.UnixMilli(cpu.GetObservedAtUnixMs()).UTC()
	}
	if mem != nil && mem.GetObservedAtUnixMs() > 0 {
		return time.UnixMilli(mem.GetObservedAtUnixMs()).UTC()
	}
	return fallback
}

func populateCPUSample(sample *dataprovider.CapacityDemandSample, cpu *paprikav1.ResourceMeter) {
	sample.AllocatableVCPU = cpu.GetAllocatable() / millicoresPerVCPU
	if cpu.GetRequestedState() == paprikav1.DataState_DATA_STATE_OK {
		sample.RequestedVCPU = cpu.GetRequested() / millicoresPerVCPU
	}
	if cpu.GetUsedState() == paprikav1.DataState_DATA_STATE_OK {
		sample.UsedVCPU = cpu.GetUsed() / millicoresPerVCPU
		sample.UsageAvailable = true
	}
}

func populateMemSample(sample *dataprovider.CapacityDemandSample, mem *paprikav1.ResourceMeter) {
	sample.AllocatableMemGiB = mem.GetAllocatable() / bytesPerGiB
	if mem.GetRequestedState() == paprikav1.DataState_DATA_STATE_OK {
		sample.RequestedMemGiB = mem.GetRequested() / bytesPerGiB
	}
	if mem.GetUsedState() == paprikav1.DataState_DATA_STATE_OK {
		sample.UsedMemGiB = mem.GetUsed() / bytesPerGiB
		sample.MemUsageAvailable = true
	}
}

type capacityScopeResolution struct {
	scopeLabel        string
	population        string
	live              dataprovider.CapacityLiveSnapshot
	samples           []dataprovider.CapacityDemandSample
	unavailableReason string
}

// GetClusterCapacityScenarios serves the read-only F18 historical saturation
// and bounded capacity scenario planner. It joins live cluster capacity
// (allocatable, requested, used kept distinct) with historical aggregate demand
// and declared scenario assumptions. No provisioning or scaling writes occur.
func (s *PaprikaServer) GetClusterCapacityScenarios(
	ctx context.Context,
	req *connect.Request[paprikav1.GetClusterCapacityScenariosRequest],
) (*connect.Response[paprikav1.GetClusterCapacityScenariosResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	msg := req.Msg
	if len(msg.GetScenarios()) > maxCapacityScenariosPerComparison {
		return nil, fleetInvalidArgument("scenarios must not exceed %d entries", maxCapacityScenariosPerComparison)
	}

	resource := protoToCapacityResource(msg.GetResource())
	stat := protoToCapacityStatistic(msg.GetStatistic())
	window := clampCapacityWindow(msg.GetHistoryWindowSeconds())
	now := s.now().UTC()
	since := now.Add(-window)

	resolved, err := s.resolveCapacityScenarioScope(
		ctx, msg.GetNamespace(), msg.GetName(), resource, since,
	)
	if err != nil {
		return nil, err
	}

	reservePct, growthPerWeek, horizonWeeks := resolveScenarioAssumptions(msg, resource)
	deltas := buildCapacityScenarioDeltas(msg.GetScenarios(), &resolved.live, resource)
	eval := dataprovider.EvaluateCapacityScenarios(&dataprovider.CapacityScenarioInput{
		Population:           resolved.population,
		Resource:             resource,
		Statistic:            stat,
		HistoryWindow:        window,
		CadenceSeconds:       inferSampleCadence(resolved.samples),
		ReservePercent:       reservePct,
		AssumedGrowthPerWeek: growthPerWeek,
		HorizonWeeks:         horizonWeeks,
		Live:                 resolved.live,
		Samples:              resolved.samples,
		Scenarios:            deltas,
		Now:                  now,
	})

	respState, respUnavailable := capacityResponseState(eval.Live.AllocatableAvailable, resolved.unavailableReason)

	return connect.NewResponse(&paprikav1.GetClusterCapacityScenariosResponse{
		State:                respState,
		UnavailableReason:    respUnavailable,
		ScopeLabel:           resolved.scopeLabel,
		Namespace:            msg.GetNamespace(),
		ClusterName:          msg.GetName(),
		Resource:             capacityResourceToProto(eval.Resource),
		UnitLabel:            eval.UnitLabel,
		Live:                 capacityLiveToProto(&eval.Live),
		History:              capacityHistoryToProto(&eval.History),
		AggregateDemand:      eval.AggregateDemand,
		AggregateDemandValid: eval.AggregateDemandValid,
		ReservePercent:       eval.ReservePercent,
		AssumedGrowthPerWeek: eval.AssumedGrowthPerWeek,
		HorizonWeeks:         eval.HorizonWeeks,
		Scenarios:            capacityRowsToProto(eval.Scenarios),
		AssumptionNotice:     eval.AssumptionNotice,
		SchedulabilityNotice: eval.SchedulabilityNotice,
		HpaNotice:            eval.HPANotice,
		ObservedAtUnixMs:     eval.ObservedAt.UnixMilli(),
	}), nil
}

func resolveScenarioAssumptions(
	msg *paprikav1.GetClusterCapacityScenariosRequest,
	resource dataprovider.CapacityResourceKind,
) (reservePct, growthPerWeek, horizonWeeks float64) {
	reservePct = defaultCapacityReservePercent
	if msg.ReservePercent != nil {
		reservePct = msg.GetReservePercent()
	}
	growthPerWeek = defaultCapacityCPUGrowthPerWeek
	if resource == dataprovider.CapacityResourceMemory {
		growthPerWeek = defaultCapacityMemGrowthPerWeek
	}
	if msg.AssumedGrowthPerWeek != nil {
		growthPerWeek = max(0, msg.GetAssumedGrowthPerWeek())
	}
	horizonWeeks = defaultCapacityHorizonWeeks
	if msg.HorizonWeeks != nil {
		horizonWeeks = clampScenarioHorizon(msg.GetHorizonWeeks())
	}
	return reservePct, growthPerWeek, horizonWeeks
}

func capacityResponseState(allocatableAvailable bool, unavailableReason string) (state paprikav1.DataState, reason string) {
	if allocatableAvailable {
		return paprikav1.DataState_DATA_STATE_OK, ""
	}
	if unavailableReason == "" {
		unavailableReason = clusterCapacityUnavailableReason
	}
	return paprikav1.DataState_DATA_STATE_NOT_CONFIGURED, unavailableReason
}

func (s *PaprikaServer) resolveCapacityScenarioScope(
	ctx context.Context,
	namespace, name string,
	resource dataprovider.CapacityResourceKind,
	since time.Time,
) (capacityScopeResolution, error) {
	if strings.TrimSpace(name) != "" {
		if err := validateFleetObjectTarget(namespace, name, "name"); err != nil {
			return capacityScopeResolution{}, err
		}
		if err := s.authorizeNamedClusterCapacityRead(ctx, namespace, name); err != nil {
			return capacityScopeResolution{}, err
		}
		capMsg := s.clusterCapacity(ctx, namespace, name)
		live, unavailableReason := capacityLiveFromProto(capMsg, resource)
		nodeCount := s.clusterNodeCount(ctx, namespace, name)
		scopeLabel := fmt.Sprintf("%s/%s", namespace, name)
		var samples []dataprovider.CapacityDemandSample
		if s.capacityHistory != nil {
			samples = s.capacityHistory.Samples(scopeLabel, since)
		}
		return capacityScopeResolution{
			scopeLabel:        scopeLabel,
			population:        formatClusterPopulation(namespace, name, nodeCount),
			live:              live,
			samples:           samples,
			unavailableReason: unavailableReason,
		}, nil
	}

	if err := s.authorizeCapacityRead(ctx, namespace); err != nil {
		return capacityScopeResolution{}, err
	}
	return s.resolveFleetCapacityScope(ctx, namespace, resource, since)
}

func (s *PaprikaServer) authorizeNamedClusterCapacityRead(ctx context.Context, namespace, name string) error {
	if s.fleetIndex != nil {
		snapshot, scope, err := s.authorizedFleetSnapshot(ctx, []string{namespace})
		if err != nil {
			return err
		}
		return s.authorizeClusterRead(ctx, snapshot, scope, namespace, name)
	}
	if err := s.authorizeProject(ctx, auth.ActionRead, auth.ResourceApplications, namespace, ""); err != nil {
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	return nil
}

func (s *PaprikaServer) authorizeCapacityRead(ctx context.Context, namespace string) error {
	if s.fleetIndex != nil {
		var nsPtr *string
		if namespace != "" {
			nsPtr = &namespace
		}
		namespaces, err := optionalNamespaceScope(nsPtr)
		if err != nil {
			return err
		}
		_, _, err = s.authorizedFleetSnapshot(ctx, namespaces)
		return err
	}
	if err := s.authorizeProject(ctx, auth.ActionRead, auth.ResourceApplications, namespace, ""); err != nil {
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	return nil
}

func (s *PaprikaServer) resolveFleetCapacityScope(
	ctx context.Context,
	namespace string,
	resource dataprovider.CapacityResourceKind,
	since time.Time,
) (capacityScopeResolution, error) {
	clusters, err := s.listClustersForCapacity(ctx, namespace)
	if err != nil {
		return capacityScopeResolution{}, err
	}
	scopeLabel := "fleet"
	if namespace != "" {
		scopeLabel = "namespace/" + namespace
	}
	if len(clusters) == 0 {
		var samples []dataprovider.CapacityDemandSample
		if s.capacityHistory != nil {
			samples = s.capacityHistory.Samples(scopeLabel, since)
		}
		return capacityScopeResolution{
			scopeLabel:        scopeLabel,
			population:        scopeLabel + " (0 clusters)",
			samples:           samples,
			unavailableReason: clusterCapacityUnavailableReason,
		}, nil
	}

	agg := fleetCapacityAggregator{usageKnownForAll: true, reqKnownForAll: true}
	for i := range clusters {
		c := &clusters[i]
		if c.Status.Inventory != nil {
			agg.totalNodes += c.Status.Inventory.NodeCount
		}
		capMsg := s.clusterCapacity(ctx, c.Namespace, c.Name)
		snap, reason := capacityLiveFromProto(capMsg, resource)
		agg.merge(&snap, reason, c.Namespace+"/"+c.Name)
	}
	agg.finalize()

	var samples []dataprovider.CapacityDemandSample
	if s.capacityHistory != nil {
		samples = s.capacityHistory.Samples(scopeLabel, since)
		if len(samples) == 0 && len(agg.scopeKeys) == 1 {
			samples = s.capacityHistory.Samples(agg.scopeKeys[0], since)
		}
	}
	return capacityScopeResolution{
		scopeLabel:        scopeLabel,
		population:        formatFleetPopulation(scopeLabel, len(clusters), agg.totalNodes),
		live:              agg.live,
		samples:           samples,
		unavailableReason: agg.unavailableReason,
	}, nil
}

type fleetCapacityAggregator struct {
	live              dataprovider.CapacityLiveSnapshot
	totalNodes        int32
	usageKnownForAll  bool
	reqKnownForAll    bool
	providers         []string
	scopeKeys         []string
	unavailableReason string
}

func (a *fleetCapacityAggregator) merge(snap *dataprovider.CapacityLiveSnapshot, reason, scopeKey string) {
	if !snap.AllocatableAvailable {
		if a.unavailableReason == "" {
			a.unavailableReason = reason
		}
		return
	}
	a.live.AllocatableAvailable = true
	a.live.Allocatable += snap.Allocatable
	if snap.RequestedAvailable {
		a.live.Requested += snap.Requested
	} else {
		a.reqKnownForAll = false
	}
	if snap.CurrentUsedAvailable {
		a.live.CurrentUsed += snap.CurrentUsed
	} else {
		a.usageKnownForAll = false
	}
	if snap.UsageProvider != "" && !slices.Contains(a.providers, snap.UsageProvider) {
		a.providers = append(a.providers, snap.UsageProvider)
	}
	if snap.ObservedAt.After(a.live.ObservedAt) {
		a.live.ObservedAt = snap.ObservedAt
	}
	a.scopeKeys = append(a.scopeKeys, scopeKey)
}

func (a *fleetCapacityAggregator) finalize() {
	if !a.live.AllocatableAvailable {
		return
	}
	a.live.RequestedAvailable = a.reqKnownForAll
	a.live.CurrentUsedAvailable = a.usageKnownForAll
	if !a.reqKnownForAll {
		a.live.Requested = 0
	}
	if !a.usageKnownForAll {
		a.live.CurrentUsed = 0
	}
	a.live.UsageProvider = strings.Join(a.providers, ", ")
}

func (s *PaprikaServer) listClustersForCapacity(ctx context.Context, namespace string) ([]clustersv1alpha1.Cluster, error) {
	if s.client == nil {
		return nil, nil
	}
	var list clustersv1alpha1.ClusterList
	opts := []client.ListOption{}
	if namespace != "" {
		opts = append(opts, client.InNamespace(namespace))
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list clusters for capacity scenarios: %w", err))
	}
	out := make([]clustersv1alpha1.Cluster, 0, len(list.Items))
	for i := range list.Items {
		if !s.authorizeProjectFromLabels(ctx, &list.Items[i], auth.ResourceApplications) {
			continue
		}
		out = append(out, list.Items[i])
	}
	return out, nil
}

func (s *PaprikaServer) clusterNodeCount(ctx context.Context, namespace, name string) int32 {
	if s.client == nil {
		return 0
	}
	var cluster clustersv1alpha1.Cluster
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &cluster); err != nil {
		return 0
	}
	if cluster.Status.Inventory == nil {
		return 0
	}
	return cluster.Status.Inventory.NodeCount
}

func capacityLiveFromProto(capMsg *paprikav1.ClusterCapacity, resource dataprovider.CapacityResourceKind) (snap dataprovider.CapacityLiveSnapshot, reason string) {
	if capMsg == nil {
		return snap, clusterCapacityUnavailableReason
	}
	meter := capMsg.GetCpu()
	divisor := millicoresPerVCPU
	if resource == dataprovider.CapacityResourceMemory {
		meter = capMsg.GetMemory()
		divisor = bytesPerGiB
	}
	if meter == nil {
		return snap, clusterCapacityUnavailableReason
	}

	snap.UsageProvider = capMsg.GetUsageProvider()
	if meter.GetObservedAtUnixMs() > 0 {
		snap.ObservedAt = time.UnixMilli(meter.GetObservedAtUnixMs()).UTC()
	}
	if meter.GetAllocatableState() == paprikav1.DataState_DATA_STATE_OK {
		snap.AllocatableAvailable = true
		snap.Allocatable = roundCapacity2(meter.GetAllocatable() / divisor)
	}
	if meter.GetRequestedState() == paprikav1.DataState_DATA_STATE_OK {
		snap.RequestedAvailable = true
		snap.Requested = roundCapacity2(meter.GetRequested() / divisor)
	}
	if meter.GetUsedState() == paprikav1.DataState_DATA_STATE_OK {
		snap.CurrentUsedAvailable = true
		snap.CurrentUsed = roundCapacity2(meter.GetUsed() / divisor)
	}
	return snap, meter.GetUnavailableReason()
}

func buildCapacityScenarioDeltas(
	reqDeltas []*paprikav1.CapacityScenarioDeltaInput,
	live *dataprovider.CapacityLiveSnapshot,
	resource dataprovider.CapacityResourceKind,
) []dataprovider.CapacityScenarioDelta {
	if len(reqDeltas) > 0 {
		out := make([]dataprovider.CapacityScenarioDelta, 0, len(reqDeltas))
		for _, d := range reqDeltas {
			if d == nil || d.GetAddedCapacity() <= 0 {
				continue
			}
			out = append(out, dataprovider.CapacityScenarioDelta{
				ID:            d.GetId(),
				Label:         d.GetLabel(),
				AddedCapacity: d.GetAddedCapacity(),
			})
		}
		return out
	}
	if !live.AllocatableAvailable || live.Allocatable <= 0 {
		return nil
	}
	// Default comparison: +20% rounded to a crisp increment (e.g., 100 vCPU -> +20 vCPU).
	suggested := math.Round((live.Allocatable*0.20)/5.0) * 5.0
	if suggested < 1 {
		suggested = math.Max(1, math.Round(live.Allocatable*0.20))
	}
	unit := "vCPU"
	if resource == dataprovider.CapacityResourceMemory {
		unit = "GiB"
	}
	return []dataprovider.CapacityScenarioDelta{
		{
			ID:            fmt.Sprintf("add-%g", suggested),
			Label:         fmt.Sprintf("Add %.0f %s", suggested, unit),
			AddedCapacity: suggested,
		},
	}
}

func inferSampleCadence(samples []dataprovider.CapacityDemandSample) int32 {
	for i := range samples {
		if samples[i].CadenceSeconds > 0 {
			return samples[i].CadenceSeconds
		}
	}
	return defaultCapacitySampleCadenceSec
}

func clampCapacityWindow(seconds int64) time.Duration {
	if seconds <= 0 {
		return defaultCapacityHistoryWindow
	}
	d := time.Duration(seconds) * time.Second
	if d < minCapacityHistoryWindow {
		return minCapacityHistoryWindow
	}
	if d > maxCapacityHistoryWindow {
		return maxCapacityHistoryWindow
	}
	return d
}

func clampScenarioHorizon(weeks float64) float64 {
	if weeks < 1 {
		return 1
	}
	if weeks > 104 {
		return 104
	}
	return weeks
}

func formatClusterPopulation(namespace, name string, nodes int32) string {
	if nodes > 0 {
		return fmt.Sprintf("cluster %s/%s (%d nodes)", namespace, name, nodes)
	}
	return fmt.Sprintf("cluster %s/%s", namespace, name)
}

func formatFleetPopulation(scopeLabel string, clusterCount int, nodes int32) string {
	if nodes > 0 {
		return fmt.Sprintf("%s (%d clusters, %d nodes)", scopeLabel, clusterCount, nodes)
	}
	return fmt.Sprintf("%s (%d clusters)", scopeLabel, clusterCount)
}

func protoToCapacityResource(r paprikav1.CapacityResourceKind) dataprovider.CapacityResourceKind {
	if r == paprikav1.CapacityResourceKind_CAPACITY_RESOURCE_KIND_MEMORY {
		return dataprovider.CapacityResourceMemory
	}
	return dataprovider.CapacityResourceCPU
}

func capacityResourceToProto(r dataprovider.CapacityResourceKind) paprikav1.CapacityResourceKind {
	if r == dataprovider.CapacityResourceMemory {
		return paprikav1.CapacityResourceKind_CAPACITY_RESOURCE_KIND_MEMORY
	}
	return paprikav1.CapacityResourceKind_CAPACITY_RESOURCE_KIND_CPU
}

func protoToCapacityStatistic(s paprikav1.CapacityDemandStatistic) dataprovider.DemandStatistic {
	switch s {
	case paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P99:
		return dataprovider.DemandStatisticAggregateP99
	case paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P50:
		return dataprovider.DemandStatisticAggregateP50
	case paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_UNSPECIFIED,
		paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P95:
		return dataprovider.DemandStatisticAggregateP95
	default:
		return dataprovider.DemandStatisticAggregateP95
	}
}

func capacityStatisticToProto(s dataprovider.DemandStatistic) paprikav1.CapacityDemandStatistic {
	switch s {
	case dataprovider.DemandStatisticAggregateP99:
		return paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P99
	case dataprovider.DemandStatisticAggregateP50:
		return paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P50
	case dataprovider.DemandStatisticAggregateP95:
		return paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P95
	default:
		return paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P95
	}
}

func capacityHistoryStateToProto(st dataprovider.HistoryQualityState) paprikav1.CapacityHistoryState {
	switch st {
	case dataprovider.HistoryStateSufficient:
		return paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_SUFFICIENT
	case dataprovider.HistoryStateInsufficient:
		return paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_INSUFFICIENT
	case dataprovider.HistoryStateMissing:
		return paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_MISSING
	case dataprovider.HistoryStateIncompatible:
		return paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_INCOMPATIBLE
	default:
		return paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_UNSPECIFIED
	}
}

func capacityLiveToProto(live *dataprovider.CapacityLiveSnapshot) *paprikav1.CapacityLiveSnapshot {
	var observedMs int64
	if !live.ObservedAt.IsZero() {
		observedMs = live.ObservedAt.UnixMilli()
	}
	return &paprikav1.CapacityLiveSnapshot{
		Allocatable:          live.Allocatable,
		AllocatableAvailable: live.AllocatableAvailable,
		Requested:            live.Requested,
		RequestedAvailable:   live.RequestedAvailable,
		CurrentUsed:          live.CurrentUsed,
		CurrentUsedAvailable: live.CurrentUsedAvailable,
		UsageProvider:        live.UsageProvider,
		ObservedAtUnixMs:     observedMs,
	}
}

func capacityHistoryToProto(h *dataprovider.CapacityHistorySummary) *paprikav1.CapacityHistorySummary {
	return &paprikav1.CapacityHistorySummary{
		Statistic:            capacityStatisticToProto(h.Statistic),
		Population:           h.Population,
		WindowStartUnixMs:    h.WindowStart.UnixMilli(),
		WindowEndUnixMs:      h.WindowEnd.UnixMilli(),
		HistoryIntervalLabel: h.HistoryIntervalLabel,
		CadenceSeconds:       h.CadenceSeconds,
		ValidSampleCount:     h.ValidSampleCount,
		TotalSampleCount:     h.TotalSampleCount,
		ExpectedSampleCount:  h.ExpectedSampleCount,
		CoveragePercent:      h.CoveragePercent,
		State:                capacityHistoryStateToProto(h.State),
		UnavailableReason:    h.UnavailableReason,
	}
}

func capacityRowsToProto(rows []dataprovider.CapacityScenarioRow) []*paprikav1.CapacityScenarioRow {
	out := make([]*paprikav1.CapacityScenarioRow, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		out = append(out, &paprikav1.CapacityScenarioRow{
			Id:                   r.ID,
			Label:                r.Label,
			IsBaseline:           r.IsBaseline,
			AddedCapacity:        r.AddedCapacity,
			Allocatable:          r.Allocatable,
			ReservePercent:       r.ReservePercent,
			ReserveCapacity:      r.ReserveCapacity,
			UsableCapacity:       r.UsableCapacity,
			AggregateDemand:      r.AggregateDemand,
			AggregateDemandValid: r.AggregateDemandValid,
			ProjectionEnabled:    r.ProjectionEnabled,
			ProjectionReason:     r.ProjectionReason,
			AlreadyExceeded:      r.AlreadyExceeded,
			CrossingWeeks:        r.CrossingWeeks,
			CrossingAvailable:    r.CrossingAvailable,
			IntersectionLabel:    r.IntersectionLabel,
		})
	}
	return out
}

func roundCapacity2(v float64) float64 {
	return math.Round(v*100) / 100
}
