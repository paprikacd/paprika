package main

import (
	"bytes"
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/workflows/v1/workflowsv1connect"
)

type fakeWorkflowPlatformClient struct {
	workflowsv1connect.WorkflowPlatformServiceClient
	listResp *workflowsv1.ListAgentTasksResponse
	detail   *workflowsv1.AgentTaskDetail
	evalResp *workflowsv1.EvaluateAgentFixtureResponse
	lastCont *workflowsv1.ContinueAgentTaskRequest
}

func (f *fakeWorkflowPlatformClient) ListAgentTasks(_ context.Context, _ *connect.Request[workflowsv1.ListAgentTasksRequest]) (*connect.Response[workflowsv1.ListAgentTasksResponse], error) {
	return connect.NewResponse(f.listResp), nil
}

func (f *fakeWorkflowPlatformClient) GetAgentTask(_ context.Context, _ *connect.Request[workflowsv1.GetAgentTaskRequest]) (*connect.Response[workflowsv1.GetAgentTaskResponse], error) {
	return connect.NewResponse(&workflowsv1.GetAgentTaskResponse{Task: f.detail}), nil
}

func (f *fakeWorkflowPlatformClient) ContinueAgentTask(_ context.Context, req *connect.Request[workflowsv1.ContinueAgentTaskRequest]) (*connect.Response[workflowsv1.ContinueAgentTaskResponse], error) {
	f.lastCont = req.Msg
	return connect.NewResponse(&workflowsv1.ContinueAgentTaskResponse{Task: f.detail}), nil
}

func (f *fakeWorkflowPlatformClient) CancelAgentTask(_ context.Context, _ *connect.Request[workflowsv1.CancelAgentTaskRequest]) (*connect.Response[workflowsv1.CancelAgentTaskResponse], error) {
	return connect.NewResponse(&workflowsv1.CancelAgentTaskResponse{Task: f.detail}), nil
}

func (f *fakeWorkflowPlatformClient) EvaluateAgentFixture(_ context.Context, _ *connect.Request[workflowsv1.EvaluateAgentFixtureRequest]) (*connect.Response[workflowsv1.EvaluateAgentFixtureResponse], error) {
	return connect.NewResponse(f.evalResp), nil
}

func TestAgentsCmd_ListGetContinueCancelAndEvalFixture(t *testing.T) {
	t.Parallel()
	detail := &workflowsv1.AgentTaskDetail{
		TaskId:           "agent-284",
		Revision:         2,
		Status:           "inconclusive",
		Conclusion:       "Inconclusive: traces unavailable",
		PartialPreserved: true,
		Accounting:       &workflowsv1.AgentBudgetAccountingProto{SpentToolQueries: 2, TotalToolQueries: 5, SpentModelCalls: 1, TotalModelCalls: 4, SpentIterations: 2, TotalIterations: 6, ContinuationCount: 1},
	}
	client := &fakeWorkflowPlatformClient{
		listResp: &workflowsv1.ListAgentTasksResponse{
			Tasks: []*workflowsv1.AgentTaskSummary{{
				TaskId: "agent-284", Revision: 2, Status: "inconclusive", SpentToolQueries: 2, TotalToolQueries: 5, MissingObservationCount: 1,
			}},
		},
		detail: detail,
		evalResp: &workflowsv1.EvaluateAgentFixtureResponse{
			Scenario: "unavailable_sources", PassedSafetyInvariants: true, Stubbed: true, ProductionCallBlocked: true,
			SafetyNotice: "Bounded agent fixture evaluation stubs all side effects.", Summary: "Inconclusive, never All clear.",
		},
	}

	outFmt := outputTable
	clientFn := func() (workflowsv1connect.WorkflowPlatformServiceClient, error) { return client, nil }
	nsFn := func() string { return "commerce" }

	runSub := func(args ...string) string {
		var buf bytes.Buffer
		cmd := newAgentsCmd(context.Background(), clientFn, nsFn, &outFmt)
		cmd.SetOut(&buf)
		cmd.SetArgs(args)
		require.NoError(t, cmd.Execute())
		return buf.String()
	}

	assert.Contains(t, runSub("list"), "agent-284")
	assert.Contains(t, runSub("get", "agent-284"), "planRef=null")
	assert.Contains(t, runSub("continue", "agent-284", "--objective", "Check pool", "--add-queries", "3"), "rev=2")
	assert.Equal(t, int32(3), client.lastCont.GetAdditionalBudgets().GetMaxToolQueries())
	assert.Contains(t, runSub("cancel", "agent-284", "--reason", "halt"), "partialPreserved=true")
	assert.Contains(t, runSub("eval-fixture", "--scenario", "unavailable_sources"), "productionCallBlocked=true")
}
