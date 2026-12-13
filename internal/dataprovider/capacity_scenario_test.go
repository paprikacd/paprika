package dataprovider

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEvaluateCapacityScenarios_CanonicalF18FixtureAndMissingHistory(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC)

	// Build 24 aggregate samples across 2 hours (5m cadence) with aggregate p95 = 60 vCPU.
	samples := make([]CapacityDemandSample, 0, 24)
	for i := range 24 {
		used := 52.0
		if i >= 22 {
			used = 60.0 // 95th percentile of 24 samples (ceil(0.95*24)-1 = 22) -> exactly 60 vCPU!
		}
		samples = append(samples, CapacityDemandSample{
			ObservedAt:      now.Add(-time.Duration(24-i) * 5 * time.Minute),
			AllocatableVCPU: 100,
			RequestedVCPU:   72,
			UsedVCPU:        used,
			UsageAvailable:  true,
			NodeCount:       10,
			CadenceSeconds:  300,
		})
	}

	eval := EvaluateCapacityScenarios(&CapacityScenarioInput{
		Population:           "cluster production/mel-prod (10 nodes)",
		Resource:             CapacityResourceCPU,
		Statistic:            DemandStatisticAggregateP95,
		HistoryWindow:        2 * time.Hour,
		CadenceSeconds:       300,
		ReservePercent:       20,
		AssumedGrowthPerWeek: 5,
		HorizonWeeks:         8,
		Live: CapacityLiveSnapshot{
			Allocatable:          100,
			AllocatableAvailable: true,
			Requested:            72,
			RequestedAvailable:   true,
			CurrentUsed:          58,
			CurrentUsedAvailable: true,
			UsageProvider:        "metrics-server",
			ObservedAt:           now,
		},
		Samples: samples,
		Scenarios: []CapacityScenarioDelta{
			{ID: "add-20", Label: "Add 20 vCPU", AddedCapacity: 20},
		},
		Now: now,
	})

	require.Equal(t, HistoryStateSufficient, eval.History.State)
	require.Equal(t, 100.0, eval.History.CoveragePercent)
	require.True(t, eval.AggregateDemandValid)
	require.Equal(t, 60.0, eval.AggregateDemand)
	require.Len(t, eval.Scenarios, 2)

	// Baseline: 100 vCPU allocatable, 20% reserve -> 80 vCPU usable -> (80-60)/5 = 4.0 weeks.
	baseline := eval.Scenarios[0]
	require.Equal(t, 100.0, baseline.Allocatable)
	require.Equal(t, 80.0, baseline.UsableCapacity)
	require.Equal(t, 20.0, baseline.ReserveCapacity)
	require.True(t, baseline.ProjectionEnabled)
	require.Equal(t, 4.0, baseline.CrossingWeeks)
	require.Equal(t, "80 vCPU at 4.0 weeks", baseline.IntersectionLabel)

	// Add 20 vCPU: 120 vCPU allocatable, 20% reserve recalculated -> 96 vCPU usable -> (96-60)/5 = 7.2 weeks.
	added := eval.Scenarios[1]
	require.Equal(t, 120.0, added.Allocatable)
	require.Equal(t, 96.0, added.UsableCapacity)
	require.Equal(t, 24.0, added.ReserveCapacity)
	require.True(t, added.ProjectionEnabled)
	require.Equal(t, 7.2, added.CrossingWeeks)
	require.Equal(t, "96 vCPU at 7.2 weeks", added.IntersectionLabel)

	// Missing/insufficient history disables projections WITHOUT converting missing usage to zero,
	// while still retaining live allocatable and recalculated usable reserve!
	missingEval := EvaluateCapacityScenarios(&CapacityScenarioInput{
		Population:           "cluster production/mel-prod (10 nodes)",
		Resource:             CapacityResourceCPU,
		Statistic:            DemandStatisticAggregateP95,
		HistoryWindow:        2 * time.Hour,
		CadenceSeconds:       300,
		ReservePercent:       20,
		AssumedGrowthPerWeek: 5,
		Live: CapacityLiveSnapshot{
			Allocatable:          100,
			AllocatableAvailable: true,
			Requested:            72,
			RequestedAvailable:   true,
			CurrentUsedAvailable: false,
		},
		Samples: []CapacityDemandSample{
			{ObservedAt: now.Add(-5 * time.Minute), AllocatableVCPU: 100, UsageAvailable: false},
		},
		Scenarios: []CapacityScenarioDelta{{AddedCapacity: 20}},
		Now:       now,
	})
	require.Equal(t, HistoryStateMissing, missingEval.History.State)
	require.False(t, missingEval.AggregateDemandValid)
	require.False(t, missingEval.Scenarios[0].ProjectionEnabled)
	require.False(t, missingEval.Scenarios[0].CrossingAvailable)
	require.Equal(t, 80.0, missingEval.Scenarios[0].UsableCapacity)
	require.Equal(t, 96.0, missingEval.Scenarios[1].UsableCapacity)
	require.Contains(t, missingEval.SchedulabilityNotice, "fragmentation")
	require.Contains(t, missingEval.HPANotice, "no provisioning or scaling writes")

	// Incompatible history (mixed cadences) disables projections while keeping live capacity intact.
	incompatEval := EvaluateCapacityScenarios(&CapacityScenarioInput{
		Population:           "cluster production/mel-prod (10 nodes)",
		Resource:             CapacityResourceCPU,
		Statistic:            DemandStatisticAggregateP95,
		HistoryWindow:        2 * time.Hour,
		CadenceSeconds:       300,
		ReservePercent:       20,
		AssumedGrowthPerWeek: 5,
		Live: CapacityLiveSnapshot{
			Allocatable:          100,
			AllocatableAvailable: true,
		},
		Samples: []CapacityDemandSample{
			{ObservedAt: now.Add(-15 * time.Minute), UsedVCPU: 55, UsageAvailable: true, CadenceSeconds: 60},
			{ObservedAt: now.Add(-5 * time.Minute), UsedVCPU: 60, UsageAvailable: true, CadenceSeconds: 900},
		},
		Scenarios: []CapacityScenarioDelta{{AddedCapacity: 20}},
		Now:       now,
	})
	require.Equal(t, HistoryStateIncompatible, incompatEval.History.State)
	require.False(t, incompatEval.AggregateDemandValid)
	require.False(t, incompatEval.Scenarios[0].ProjectionEnabled)
	require.Equal(t, 80.0, incompatEval.Scenarios[0].UsableCapacity)
}

func TestCapacityHistoryStore_RecordAndFilter(t *testing.T) {
	t.Parallel()

	store := NewCapacityHistoryStore(3)
	base := time.Date(2026, 11, 11, 14, 0, 0, 0, time.UTC)
	for i := range 5 {
		store.Record("production/mel-prod", &CapacityDemandSample{
			ObservedAt:      base.Add(time.Duration(i) * 5 * time.Minute),
			AllocatableVCPU: 100,
			UsedVCPU:        float64(50 + i),
			UsageAvailable:  true,
		})
	}
	got := store.Samples("production/mel-prod", base.Add(10*time.Minute))
	require.Len(t, got, 3)
	require.Equal(t, 52.0, got[0].UsedVCPU)
	require.Equal(t, 54.0, got[2].UsedVCPU)
}
