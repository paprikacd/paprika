package main

import (
	"bytes"
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakeRunsClient struct {
	v1connect.PaprikaServiceClient
	listResp   *paprikav1.ListWorkflowRunsResponse
	detail     *paprikav1.WorkflowRunDetail
	lastResume *paprikav1.ResumeWorkflowWaitRequest
}

func (f *fakeRunsClient) ListWorkflowRuns(_ context.Context, _ *connect.Request[paprikav1.ListWorkflowRunsRequest]) (*connect.Response[paprikav1.ListWorkflowRunsResponse], error) {
	return connect.NewResponse(f.listResp), nil
}

func (f *fakeRunsClient) GetWorkflowRun(_ context.Context, _ *connect.Request[paprikav1.GetWorkflowRunRequest]) (*connect.Response[paprikav1.GetWorkflowRunResponse], error) {
	return connect.NewResponse(&paprikav1.GetWorkflowRunResponse{Run: f.detail}), nil
}

func (f *fakeRunsClient) HoldWorkflowRun(_ context.Context, _ *connect.Request[paprikav1.HoldWorkflowRunRequest]) (*connect.Response[paprikav1.HoldWorkflowRunResponse], error) {
	return connect.NewResponse(&paprikav1.HoldWorkflowRunResponse{Run: f.detail}), nil
}

func (f *fakeRunsClient) ResumeWorkflowRun(_ context.Context, _ *connect.Request[paprikav1.ResumeWorkflowRunRequest]) (*connect.Response[paprikav1.ResumeWorkflowRunResponse], error) {
	return connect.NewResponse(&paprikav1.ResumeWorkflowRunResponse{Run: f.detail}), nil
}

func (f *fakeRunsClient) ResumeWorkflowWait(_ context.Context, req *connect.Request[paprikav1.ResumeWorkflowWaitRequest]) (*connect.Response[paprikav1.ResumeWorkflowWaitResponse], error) {
	f.lastResume = req.Msg
	return connect.NewResponse(&paprikav1.ResumeWorkflowWaitResponse{Run: f.detail}), nil
}

func (f *fakeRunsClient) CancelWorkflowRun(_ context.Context, _ *connect.Request[paprikav1.CancelWorkflowRunRequest]) (*connect.Response[paprikav1.CancelWorkflowRunResponse], error) {
	return connect.NewResponse(&paprikav1.CancelWorkflowRunResponse{Run: f.detail}), nil
}

func TestRunsCmd_ListGetPauseResumeWaitAndCancel(t *testing.T) {
	t.Parallel()
	detail := &paprikav1.WorkflowRunDetail{
		RunId:          "run-1843",
		Phase:          "waiting",
		ScopeLabel:     "checkout-api · Production / omega",
		PinnedWorkflow: &paprikav1.PinnedWorkflowVersionProto{WorkflowId: "canary-recovery", Version: 7},
		Trigger:        &paprikav1.WorkflowTriggerDeliveryProto{IncidentId: "INC-284"},
		Lease:          &paprikav1.WorkflowWorkerLeaseProto{FenceEpoch: 2},
		ReplayPlan:     &paprikav1.WorkflowReplayPlanProto{AlreadyCompletedSteps: []string{"collect_metrics"}, WaitingSteps: []string{"review_change"}, NextSchedulableSteps: []string{"apply_patch"}},
		Cancellation:   &paprikav1.WorkflowCancellationRecordProto{InFlightSteps: []string{"apply_patch"}, RollbackCompensation: "not_started"},
	}
	client := &fakeRunsClient{
		listResp: &paprikav1.ListWorkflowRunsResponse{
			Runs: []*paprikav1.WorkflowRunSummary{{
				RunId: "run-1843", WorkflowId: "canary-recovery", WorkflowVersion: 7, Phase: "waiting",
				CompletedSteps: 4, TotalSteps: 9, ActiveWaits: 1, FenceEpoch: 2, IncidentId: "INC-284",
			}},
		},
		detail: detail,
	}

	outFmt := outputTable
	clientFn := func() (v1connect.PaprikaServiceClient, error) { return client, nil }
	nsFn := func() string { return "commerce" }

	runSub := func(args ...string) string {
		var buf bytes.Buffer
		cmd := newRunsCmd(context.Background(), clientFn, nsFn, &outFmt)
		cmd.SetOut(&buf)
		cmd.SetArgs(args)
		require.NoError(t, cmd.Execute())
		return buf.String()
	}

	assert.Contains(t, runSub("list"), "run-1843")
	assert.Contains(t, runSub("get", "run-1843"), "reissuedCalls=0")
	assert.Contains(t, runSub("pause", "run-1843", "--reason", "freeze"), "Paused workflow run run-1843")
	assert.Contains(t, runSub("resume", "run-1843"), "Resumed workflow run run-1843")

	waitOut := runSub("resume-wait", "run-1843", "--wait-id", "wait-review-1", "--token", "rtok-123", "--fence-epoch", "2")
	assert.Contains(t, waitOut, "Resumed wait on run-1843")
	assert.Equal(t, int64(2), client.lastResume.GetExpectedFenceEpoch())

	cancelOut := runSub("cancel", "run-1843", "--reason", "abort")
	assert.Contains(t, cancelOut, "rollback=not_started")
}
