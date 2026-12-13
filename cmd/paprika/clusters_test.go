package main

import (
	"bytes"
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakeClustersCapacityClient struct {
	v1connect.PaprikaServiceClient
	lastReq *paprikav1.GetClusterCapacityScenariosRequest
	resp    *paprikav1.GetClusterCapacityScenariosResponse
}

func (f *fakeClustersCapacityClient) GetClusterCapacityScenarios(
	_ context.Context,
	req *connect.Request[paprikav1.GetClusterCapacityScenariosRequest],
) (*connect.Response[paprikav1.GetClusterCapacityScenariosResponse], error) {
	f.lastReq = req.Msg
	return connect.NewResponse(f.resp), nil
}

func TestClustersCapacityCmd_TableAndFlags(t *testing.T) {
	t.Parallel()

	fake := &fakeClustersCapacityClient{
		resp: &paprikav1.GetClusterCapacityScenariosResponse{
			State:                paprikav1.DataState_DATA_STATE_OK,
			ScopeLabel:           "production/mel-prod",
			UnitLabel:            "vCPU",
			ReservePercent:       20,
			AssumedGrowthPerWeek: 5,
			HorizonWeeks:         8,
			AggregateDemand:      60,
			AggregateDemandValid: true,
			Live: &paprikav1.CapacityLiveSnapshot{
				Allocatable:          100,
				AllocatableAvailable: true,
				Requested:            72,
				RequestedAvailable:   true,
				CurrentUsed:          58,
				CurrentUsedAvailable: true,
			},
			History: &paprikav1.CapacityHistorySummary{
				Statistic:            paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P95,
				Population:           "cluster production/mel-prod (10 nodes)",
				HistoryIntervalLabel: "7d",
				CadenceSeconds:       300,
				ValidSampleCount:     2016,
				ExpectedSampleCount:  2016,
				CoveragePercent:      100,
				State:                paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_SUFFICIENT,
			},
			Scenarios: []*paprikav1.CapacityScenarioRow{
				{
					Id:                   "baseline",
					Label:                "Baseline",
					IsBaseline:           true,
					Allocatable:          100,
					ReservePercent:       20,
					UsableCapacity:       80,
					AggregateDemand:      60,
					AggregateDemandValid: true,
					ProjectionEnabled:    true,
					CrossingWeeks:        4.0,
					CrossingAvailable:    true,
					IntersectionLabel:    "80 vCPU at 4.0 weeks",
				},
				{
					Id:                   "add-20",
					Label:                "Add 20 vCPU",
					AddedCapacity:        20,
					Allocatable:          120,
					ReservePercent:       20,
					UsableCapacity:       96,
					AggregateDemand:      60,
					AggregateDemandValid: true,
					ProjectionEnabled:    true,
					CrossingWeeks:        7.2,
					CrossingAvailable:    true,
					IntersectionLabel:    "96 vCPU at 7.2 weeks",
				},
			},
			AssumptionNotice:     "Scenario intersections use declared linear growth assumptions, not forecasts.",
			SchedulabilityNotice: "Aggregate headroom does not prove pod schedulability; node fragmentation remains separate.",
			HpaNotice:            "HPA depends on readiness and stabilization; no provisioning or scaling writes occur.",
		},
	}

	outFmt := outputTable
	cmd := newClustersCmd(
		context.Background(),
		func() (v1connect.PaprikaServiceClient, error) { return fake, nil },
		func() string { return "production" },
		&outFmt,
	)
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"capacity", "mel-prod", "--reserve", "20", "--growth", "5", "--add", "20"})
	require.NoError(t, cmd.Execute())

	require.NotNil(t, fake.lastReq)
	require.Equal(t, "production", fake.lastReq.GetNamespace())
	require.Equal(t, "mel-prod", fake.lastReq.GetName())
	require.InDelta(t, 20.0, fake.lastReq.GetReservePercent(), 0.001)
	require.InDelta(t, 5.0, fake.lastReq.GetAssumedGrowthPerWeek(), 0.001)
	require.Len(t, fake.lastReq.GetScenarios(), 1)
	require.InDelta(t, 20.0, fake.lastReq.GetScenarios()[0].GetAddedCapacity(), 0.001)

	text := stdout.String()
	require.Contains(t, text, "production/mel-prod")
	require.Contains(t, text, "80 vCPU at 4.0 weeks")
	require.Contains(t, text, "96 vCPU at 7.2 weeks")
	require.Contains(t, text, "not forecasts")
	require.Contains(t, text, "fragmentation")
}
