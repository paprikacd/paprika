/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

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

type fakeRollbackClient struct {
	v1connect.PaprikaServiceClient
	planResp       *paprikav1.GetReleaseRollbackPlanResponse
	execResp       *paprikav1.RollbackReleaseResponse
	lastPlanReq    *paprikav1.GetReleaseRollbackPlanRequest
	lastExecReq    *paprikav1.RollbackReleaseRequest
	rollbackCalled bool
}

func (f *fakeRollbackClient) GetReleaseRollbackPlan(
	_ context.Context,
	req *connect.Request[paprikav1.GetReleaseRollbackPlanRequest],
) (*connect.Response[paprikav1.GetReleaseRollbackPlanResponse], error) {
	f.lastPlanReq = req.Msg
	return connect.NewResponse(f.planResp), nil
}

func (f *fakeRollbackClient) RollbackRelease(
	_ context.Context,
	req *connect.Request[paprikav1.RollbackReleaseRequest],
) (*connect.Response[paprikav1.RollbackReleaseResponse], error) {
	f.rollbackCalled = true
	f.lastExecReq = req.Msg
	return connect.NewResponse(f.execResp), nil
}

func sampleCLIRollbackPlan(eligible bool) *paprikav1.GetReleaseRollbackPlanResponse {
	plan := &paprikav1.GetReleaseRollbackPlanResponse{
		ApplicationName:  "checkout",
		PlanVersion:      "rbp-042a1b2c3d4e",
		ObservedAtUnixMs: 1700000000000,
		Eligible:         eligible,
		SelectionMode:    "controller-selected",
		CurrentRelease: &paprikav1.RollbackReleaseIdentity{
			Namespace: "payments",
			Name:      "rel-281",
			Uid:       "uid-rel-281",
			Phase:     "Complete",
			Revision:  "v2.8.1",
		},
		RestoreSnapshot: &paprikav1.RollbackReleaseIdentity{
			Namespace:        "payments",
			Name:             "rel-280",
			Uid:              "uid-rel-280",
			Phase:            "Complete",
			Revision:         "v2.8.0",
			SnapshotName:     "snap-280",
			SnapshotUid:      "uid-snap-280",
			SnapshotHash:     "sha256:45b2d120999988887777",
			SnapshotRetained: eligible,
		},
		Target: &paprikav1.RollbackTargetIdentity{
			StageName:        "production",
			ClusterName:      "mel-prod",
			Ring:             2,
			TargetConfigHash: "sha256:abcdef1234567890",
			StageAvailable:   true,
		},
		Changes: []*paprikav1.RollbackResourceDelta{
			{Kind: "Deployment", Namespace: "payments", Name: "checkout-api", ChangeKind: "modify", BeforeSummary: "8ac4..91bf", AfterSummary: "45b2..d120", Summary: "Image changes"},
			{Kind: "ConfigMap", Namespace: "payments", Name: "checkout-config", ChangeKind: "modify", BeforeSummary: "config-42", AfterSummary: "config-39", Summary: "Config changes"},
			{Kind: "Service", Namespace: "payments", Name: "checkout", ChangeKind: "unchanged", Summary: "Unchanged"},
		},
		ScopeNotice:        "Resource rollback only; database migrations are not reversed.",
		SyncBehaviorNotice: "Auto sync may re-converge desired state on new commits.",
	}
	if !eligible {
		plan.Blockers = []*paprikav1.RollbackPlanBlocker{
			{Code: "SNAPSHOT_UNAVAILABLE", Message: "Restore snapshot ConfigMap \"snap-280\" is missing."},
		}
	}
	return plan
}

func TestAppsRollbackCmd_PreviewWithoutYesDoesNotMutate(t *testing.T) {
	t.Parallel()
	fc := &fakeRollbackClient{
		planResp: sampleCLIRollbackPlan(true),
	}
	output := outputTable
	cmd := rollbackAppCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "payments" },
		&output,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"rel-281"})

	require.NoError(t, cmd.Execute())
	require.False(t, fc.rollbackCalled)
	require.NotNil(t, fc.lastPlanReq)

	out := buf.String()
	require.Contains(t, out, "Current release:")
	require.Contains(t, out, "rel-281")
	require.Contains(t, out, "Restore snapshot:")
	require.Contains(t, out, "rel-280 / snap-280")
	require.Contains(t, out, "mel-prod / production")
	require.Contains(t, out, "Resource rollback only")
	require.Contains(t, out, "Preview only")
}

func TestAppsRollbackCmd_YesBindsAllSnapshotAndTargetFields(t *testing.T) {
	t.Parallel()
	fc := &fakeRollbackClient{
		planResp: sampleCLIRollbackPlan(true),
		execResp: &paprikav1.RollbackReleaseResponse{
			CurrentReleaseName: "rel-281",
			CurrentReleaseUid:  "uid-rel-281",
			RestoreReleaseName: "rel-280",
			RestoreReleaseUid:  "uid-rel-280",
			SnapshotName:       "snap-280",
			SnapshotHash:       "sha256:45b2d120999988887777",
			PlanVersion:        "rbp-042a1b2c3d4e",
		},
	}
	output := outputTable
	cmd := rollbackAppCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "payments" },
		&output,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"rel-281", "--yes"})

	require.NoError(t, cmd.Execute())
	require.True(t, fc.rollbackCalled)
	require.NotNil(t, fc.lastExecReq)
	require.Equal(t, "uid-rel-281", fc.lastExecReq.GetExpectedCurrentReleaseUid())
	require.Equal(t, "rel-280", fc.lastExecReq.GetRestoreReleaseName())
	require.Equal(t, "uid-rel-280", fc.lastExecReq.GetExpectedRestoreReleaseUid())
	require.Equal(t, "snap-280", fc.lastExecReq.GetExpectedSnapshotName())
	require.Equal(t, "uid-snap-280", fc.lastExecReq.GetExpectedSnapshotUid())
	require.Equal(t, "sha256:45b2d120999988887777", fc.lastExecReq.GetExpectedSnapshotHash())
	require.Equal(t, "sha256:abcdef1234567890", fc.lastExecReq.GetExpectedTargetConfigHash())
	require.Equal(t, "rbp-042a1b2c3d4e", fc.lastExecReq.GetExpectedPlanVersion())
	require.Contains(t, buf.String(), "Current release:")
	require.Contains(t, buf.String(), "Restore snapshot:")
}

func TestAppsRollbackCmd_BlockedPlanRefusesExecution(t *testing.T) {
	t.Parallel()
	fc := &fakeRollbackClient{
		planResp: sampleCLIRollbackPlan(false),
	}
	output := outputTable
	cmd := rollbackAppCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "payments" },
		&output,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs([]string{"rel-281", "--yes"})

	err := cmd.Execute()
	require.ErrorContains(t, err, "rollback blocked")
	require.False(t, fc.rollbackCalled)
}
