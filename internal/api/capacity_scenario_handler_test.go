package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/dataprovider"
)

func TestGetClusterCapacityScenarios_CanonicalF18AndMissingHistory(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	require.NoError(t, clustersv1alpha1.AddToScheme(scheme))

	now := time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC)
	observed := metav1.NewTime(now)
	cluster := &clustersv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "mel-prod",
			Namespace: "production",
		},
		Spec: clustersv1alpha1.ClusterSpec{
			Mode: clustersv1alpha1.ClusterModeAgent,
		},
		Status: clustersv1alpha1.ClusterStatus{
			Inventory: &clustersv1alpha1.ClusterInventory{
				NodeCount: 10,
			},
			Satellite: &clustersv1alpha1.SatelliteStatus{
				Capacity: &clustersv1alpha1.SatelliteCapacity{
					ObservedAt: &observed,
					CPUMillicores: clustersv1alpha1.SatelliteResourceUsage{
						Allocatable: 100_000, // 100 vCPU
						Requested:   72_000,  // 72 vCPU
						Used:        58_000,  // 58 vCPU
						UsedKnown:   true,
					},
					MemoryBytes: clustersv1alpha1.SatelliteResourceUsage{
						Allocatable: 400 * 1024 * 1024 * 1024,
						Requested:   260 * 1024 * 1024 * 1024,
						Used:        210 * 1024 * 1024 * 1024,
						UsedKnown:   true,
					},
				},
			},
		},
	}

	history := dataprovider.NewCapacityHistoryStore(256)
	for i := range 24 {
		used := 52.0
		if i >= 22 {
			used = 60.0
		}
		history.Record("production/mel-prod", &dataprovider.CapacityDemandSample{
			ObservedAt:      now.Add(-time.Duration(24-i) * 5 * time.Minute),
			AllocatableVCPU: 100,
			RequestedVCPU:   72,
			UsedVCPU:        used,
			UsageAvailable:  true,
			NodeCount:       10,
			CadenceSeconds:  300,
		})
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cluster).Build()
	srv := NewPaprikaServer(c, nil, WithClock(clock.NewFake(now)), WithCapacityHistory(history))

	reserve := 20.0
	growth := 5.0
	horizon := 8.0
	resp, err := srv.GetClusterCapacityScenarios(context.Background(), connect.NewRequest(&paprikav1.GetClusterCapacityScenariosRequest{
		Namespace:            "production",
		Name:                 "mel-prod",
		Resource:             paprikav1.CapacityResourceKind_CAPACITY_RESOURCE_KIND_CPU,
		Statistic:            paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P95,
		HistoryWindowSeconds: int64((2 * time.Hour).Seconds()),
		ReservePercent:       &reserve,
		AssumedGrowthPerWeek: &growth,
		HorizonWeeks:         &horizon,
		Scenarios: []*paprikav1.CapacityScenarioDeltaInput{
			{Id: "add-20", Label: "Add 20 vCPU", AddedCapacity: 20},
		},
	}))
	require.NoError(t, err)

	msg := resp.Msg
	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, msg.GetState())
	require.Equal(t, "vCPU", msg.GetUnitLabel())
	require.Equal(t, 100.0, msg.GetLive().GetAllocatable())
	require.Equal(t, 72.0, msg.GetLive().GetRequested())
	require.Equal(t, 58.0, msg.GetLive().GetCurrentUsed())
	require.Equal(t, paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_SUFFICIENT, msg.GetHistory().GetState())
	require.Contains(t, msg.GetHistory().GetPopulation(), "10 nodes")
	require.True(t, msg.GetAggregateDemandValid())
	require.Equal(t, 60.0, msg.GetAggregateDemand())

	require.Len(t, msg.GetScenarios(), 2)
	require.Equal(t, 80.0, msg.GetScenarios()[0].GetUsableCapacity())
	require.Equal(t, 4.0, msg.GetScenarios()[0].GetCrossingWeeks())
	require.Equal(t, "80 vCPU at 4.0 weeks", msg.GetScenarios()[0].GetIntersectionLabel())

	require.Equal(t, 120.0, msg.GetScenarios()[1].GetAllocatable())
	require.Equal(t, 96.0, msg.GetScenarios()[1].GetUsableCapacity())
	require.Equal(t, 7.2, msg.GetScenarios()[1].GetCrossingWeeks())
	require.Equal(t, "96 vCPU at 7.2 weeks", msg.GetScenarios()[1].GetIntersectionLabel())

	require.Contains(t, msg.GetAssumptionNotice(), "not forecasts")
	require.Contains(t, msg.GetSchedulabilityNotice(), "fragmentation")
	require.Contains(t, msg.GetHpaNotice(), "no provisioning or scaling writes")

	// Missing-history case (fresh store with only 1 live sample from this read):
	// projections stay disabled without filling missing values with zero,
	// while live allocatable and recalculated usable reserve remain intact.
	sparseSrv := NewPaprikaServer(c, nil, WithClock(clock.NewFake(now)))
	sparseResp, err := sparseSrv.GetClusterCapacityScenarios(context.Background(), connect.NewRequest(&paprikav1.GetClusterCapacityScenariosRequest{
		Namespace:            "production",
		Name:                 "mel-prod",
		HistoryWindowSeconds: int64((2 * time.Hour).Seconds()),
		ReservePercent:       &reserve,
		AssumedGrowthPerWeek: &growth,
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, sparseResp.Msg.GetState())
	require.Equal(t, paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_INSUFFICIENT, sparseResp.Msg.GetHistory().GetState())
	require.False(t, sparseResp.Msg.GetAggregateDemandValid())
	require.False(t, sparseResp.Msg.GetScenarios()[0].GetProjectionEnabled())
	require.Equal(t, 80.0, sparseResp.Msg.GetScenarios()[0].GetUsableCapacity())
	require.Equal(t, 96.0, sparseResp.Msg.GetScenarios()[1].GetUsableCapacity())
}
