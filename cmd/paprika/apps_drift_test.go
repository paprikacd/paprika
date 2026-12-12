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

type fakeDriftCLI struct {
	v1connect.PaprikaServiceClient
	listResp  *paprikav1.ListDriftDetailsResponse
	fleetResp *paprikav1.GetFleetDriftReviewResponse
	lastList  *paprikav1.ListDriftDetailsRequest
	lastFleet *paprikav1.GetFleetDriftReviewRequest
}

func (f *fakeDriftCLI) ListDriftDetails(
	_ context.Context,
	req *connect.Request[paprikav1.ListDriftDetailsRequest],
) (*connect.Response[paprikav1.ListDriftDetailsResponse], error) {
	f.lastList = req.Msg
	return connect.NewResponse(f.listResp), nil
}

func (f *fakeDriftCLI) GetFleetDriftReview(
	_ context.Context,
	req *connect.Request[paprikav1.GetFleetDriftReviewRequest],
) (*connect.Response[paprikav1.GetFleetDriftReviewResponse], error) {
	f.lastFleet = req.Msg
	return connect.NewResponse(f.fleetResp), nil
}

func TestDriftCLI_SingleAppAndFleetReview(t *testing.T) {
	t.Parallel()

	t.Run("single application drift inspect prints actionable and ignored fields", func(t *testing.T) {
		t.Parallel()
		stub := &fakeDriftCLI{
			listResp: &paprikav1.ListDriftDetailsResponse{
				State:             paprikav1.DataState_DATA_STATE_OK,
				DriftedCount:      1,
				EvaluatedAtUnixMs: 1762784100000,
				Resources: []*paprikav1.ResourceDriftDetail{
					{
						Group:             "apps",
						Version:           "v1",
						Kind:              "Deployment",
						Name:              "checkout-service",
						Namespace:         "payments",
						Sync:              paprikav1.FleetSyncState_FLEET_SYNC_STATE_OUT_OF_SYNC,
						Reason:            paprikav1.DriftReason_DRIFT_REASON_FIELD_CHANGED,
						ChangedFieldCount: 2,
						LastAppliedBy:     "kube-controller-manager",
						Fields: []*paprikav1.DriftedField{
							{Path: "/spec/replicas", Desired: "4", Live: "3", Ignored: true},
							{Path: "/spec/template/spec/containers/0/resources/requests/cpu", Desired: "200m", Live: "250m", Ignored: false},
						},
					},
				},
			},
		}
		var out bytes.Buffer
		output := outputTable
		cmd := driftAppCmd(t.Context(), func() (v1connect.PaprikaServiceClient, error) { return stub, nil }, func() string { return "payments" }, &output)
		cmd.SetOut(&out)
		cmd.SetArgs([]string{"checkout"})
		require.NoError(t, cmd.Execute())

		require.NotNil(t, stub.lastList)
		require.Equal(t, "payments", stub.lastList.Namespace)
		require.Equal(t, "checkout", stub.lastList.Application)
		require.True(t, stub.lastList.IncludeFields)

		text := out.String()
		require.Contains(t, text, "Application: payments/checkout")
		require.Contains(t, text, "[ignored] /spec/replicas: desired=4 live=3")
		require.Contains(t, text, "[actionable] /spec/template/spec/containers/0/resources/requests/cpu: desired=200m live=250m")
	})

	t.Run("fleet mode prints cluster matrix, resources, recurring diffs, and honesty note", func(t *testing.T) {
		t.Parallel()
		stub := &fakeDriftCLI{
			fleetResp: &paprikav1.GetFleetDriftReviewResponse{
				State:                    paprikav1.DataState_DATA_STATE_OK,
				TotalClusters:            3,
				AlignedClusters:          1,
				DriftedClusters:          1,
				UnreachableClusters:      1,
				TotalApplicationsScanned: 4,
				RecurrenceNotice:         "Cross-fleet recurrence groups identical differences observed in the current snapshot.",
				Clusters: []*paprikav1.FleetDriftClusterCell{
					{ClusterLabel: "clu-a1", Status: paprikav1.FleetDriftClusterStatus_FLEET_DRIFT_CLUSTER_STATUS_ALIGNED, TotalApplications: 2},
					{ClusterLabel: "clu-d2", Status: paprikav1.FleetDriftClusterStatus_FLEET_DRIFT_CLUSTER_STATUS_UNREACHABLE, StatusReason: "API unreachable"},
					{ClusterLabel: "clu-d3", Status: paprikav1.FleetDriftClusterStatus_FLEET_DRIFT_CLUSTER_STATUS_DRIFTED, TotalApplications: 2, DriftedApplications: 2},
				},
				Resources: []*paprikav1.FleetDriftResourceEntry{
					{
						ClusterLabel:         "clu-d3",
						ApplicationNamespace: "payments",
						ApplicationName:      "checkout",
						Kind:                 "Deployment",
						ResourceName:         "checkout-service",
						SyncState:            paprikav1.FleetSyncState_FLEET_SYNC_STATE_OUT_OF_SYNC,
						ActionableFieldCount: 1,
						IgnoredFieldCount:    1,
						OwnerLabel:           "checkout",
					},
				},
				RecurringDifferences: []*paprikav1.FleetDriftRecurrenceGroup{
					{Kind: "Deployment", FieldPath: "/spec/template/spec/containers/0/resources/requests/cpu", Desired: "200m", Live: "250m", OccurrenceCount: 2, Clusters: []string{"clu-d3"}},
				},
			},
		}
		var out bytes.Buffer
		output := outputTable
		cmd := driftAppCmd(t.Context(), func() (v1connect.PaprikaServiceClient, error) { return stub, nil }, func() string { return "payments" }, &output)
		cmd.SetOut(&out)
		cmd.SetArgs([]string{"--all-namespaces", "--cluster", "clu-d3"})
		require.NoError(t, cmd.Execute())

		require.NotNil(t, stub.lastFleet)
		require.Empty(t, stub.lastFleet.Namespace)
		require.Equal(t, "clu-d3", stub.lastFleet.Cluster)

		text := out.String()
		require.Contains(t, text, "Clusters:    3 total (1 aligned · 1 drifted · 1 unreachable)")
		require.Contains(t, text, "API unreachable")
		require.Contains(t, text, "2x Deployment /spec/template/spec/containers/0/resources/requests/cpu")
		require.Contains(t, text, "current snapshot")
	})
}
