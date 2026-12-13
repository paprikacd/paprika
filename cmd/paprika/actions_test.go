package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakeActionsClient struct {
	v1connect.PaprikaServiceClient
	listResp    *paprikav1.ListWorkflowActionsResponse
	getResp     *paprikav1.GetWorkflowActionResponse
	draftResp   *paprikav1.SaveWorkflowActionDraftResponse
	publishResp *paprikav1.PublishWorkflowActionVersionResponse
	testResp    *paprikav1.TestWorkflowActionFixtureResponse
	lastDraft   *paprikav1.SaveWorkflowActionDraftRequest
	lastTest    *paprikav1.TestWorkflowActionFixtureRequest
}

func (f *fakeActionsClient) ListWorkflowActions(_ context.Context, _ *connect.Request[paprikav1.ListWorkflowActionsRequest]) (*connect.Response[paprikav1.ListWorkflowActionsResponse], error) {
	return connect.NewResponse(f.listResp), nil
}

func (f *fakeActionsClient) GetWorkflowAction(_ context.Context, _ *connect.Request[paprikav1.GetWorkflowActionRequest]) (*connect.Response[paprikav1.GetWorkflowActionResponse], error) {
	return connect.NewResponse(f.getResp), nil
}

func (f *fakeActionsClient) SaveWorkflowActionDraft(_ context.Context, req *connect.Request[paprikav1.SaveWorkflowActionDraftRequest]) (*connect.Response[paprikav1.SaveWorkflowActionDraftResponse], error) {
	f.lastDraft = req.Msg
	return connect.NewResponse(f.draftResp), nil
}

func (f *fakeActionsClient) PublishWorkflowActionVersion(_ context.Context, _ *connect.Request[paprikav1.PublishWorkflowActionVersionRequest]) (*connect.Response[paprikav1.PublishWorkflowActionVersionResponse], error) {
	return connect.NewResponse(f.publishResp), nil
}

func (f *fakeActionsClient) TestWorkflowActionFixture(_ context.Context, req *connect.Request[paprikav1.TestWorkflowActionFixtureRequest]) (*connect.Response[paprikav1.TestWorkflowActionFixtureResponse], error) {
	f.lastTest = req.Msg
	return connect.NewResponse(f.testResp), nil
}

func TestActionsCmd_ListDraftPublishAndFixtureTest(t *testing.T) {
	t.Parallel()
	client := &fakeActionsClient{
		listResp: &paprikav1.ListWorkflowActionsResponse{
			Actions: []*paprikav1.WorkflowActionSummary{{
				ActionId:               "kubernetes.patch-env",
				Title:                  "Restore connection pool",
				Executor:               "native",
				EffectType:             "mutate_config",
				LatestPublishedVersion: 2,
			}},
			Adapters: []*paprikav1.WorkflowActionAdapter{
				{Kind: "native", Status: "supported", Summary: "Maintained native"},
				{Kind: "http", Status: "unavailable", UnavailableReason: "HTTP adapter unavailable"},
			},
		},
		getResp: &paprikav1.GetWorkflowActionResponse{
			Action: &paprikav1.WorkflowActionDetail{
				ActionId: "kubernetes.patch-env",
				Revision: "builtin-v2",
				PublishedVersions: []*paprikav1.WorkflowActionVersion{{
					Version: 2,
					Spec: &paprikav1.WorkflowActionContractSpec{
						ActionId: "kubernetes.patch-env",
						Title:    "Restore connection pool",
						Executor: "native",
						Capabilities: &paprikav1.WorkflowActionCapabilities{
							TimeoutSeconds: 60, MaxAttempts: 2, RetryClassification: "transient_only",
							Reconciliation: "reconcile_target_before_retry", Verification: "post_state_check",
							Cancellation: "supported", AsyncCompletion: "synchronous",
						},
					},
				}},
			},
		},
		draftResp: &paprikav1.SaveWorkflowActionDraftResponse{
			ValidForPublish: true,
			Action: &paprikav1.WorkflowActionDetail{
				ActionId: "kubernetes.patch-env",
				Revision: "rev-3",
				Draft:    &paprikav1.WorkflowActionDraft{DraftVersion: 3, BasedOnVersion: 2},
			},
		},
		publishResp: &paprikav1.PublishWorkflowActionVersionResponse{
			PublishedVersion: &paprikav1.WorkflowActionVersion{Version: 3, Digest: "sha256:abc123", Immutable: true},
		},
		testResp: &paprikav1.TestWorkflowActionFixtureResponse{
			ActionId:             "kubernetes.patch-env",
			EvaluatedTargetLabel: "Published v2",
			Result: &paprikav1.WorkflowActionFixtureResult{
				Scenario:              "lost_response",
				Outcome:               "uncertain_reconcile_required",
				Stubbed:               true,
				ProductionCallBlocked: true,
				SafetyNotice:          "Preview fixture · no production call",
				Summary:               "Reconcile target before retry",
				Steps:                 []*paprikav1.WorkflowActionFixtureStep{{Name: "Reconciliation policy", Status: "blocked", Detail: "Reconcile before retry"}},
			},
		},
	}

	outFmt := outputTable
	clientFn := func() (v1connect.PaprikaServiceClient, error) { return client, nil }
	nsFn := func() string { return "commerce" }

	runSub := func(args ...string) string {
		var buf bytes.Buffer
		cmd := newActionsCmd(context.Background(), clientFn, nsFn, &outFmt)
		cmd.SetOut(&buf)
		cmd.SetArgs(args)
		require.NoError(t, cmd.Execute())
		return buf.String()
	}

	listOut := runSub("list")
	assert.Contains(t, listOut, "kubernetes.patch-env")
	assert.Contains(t, listOut, "UNAVAILABLE")
	assert.Contains(t, listOut, "HTTP adapter unavailable")

	getOut := runSub("get", "kubernetes.patch-env")
	assert.Contains(t, getOut, "Restore connection pool")
	assert.Contains(t, getOut, "reconcile_target_before_retry")

	specPath := filepath.Join(t.TempDir(), "spec.json")
	require.NoError(t, os.WriteFile(specPath, []byte(`{"actionId":"kubernetes.patch-env"}`), 0o600))
	draftOut := runSub("draft", "kubernetes.patch-env", "--spec-file", specPath, "--expected-revision", "builtin-v2")
	assert.Contains(t, draftOut, "Draft v3")
	assert.Equal(t, "builtin-v2", client.lastDraft.GetExpectedRevision())

	pubOut := runSub("publish", "kubernetes.patch-env", "--expected-revision", "rev-3", "--summary", "Release v3")
	assert.Contains(t, pubOut, "Published kubernetes.patch-env v3")

	testOut := runSub("test", "kubernetes.patch-env", "--version", "2", "--scenario", "lost_response")
	assert.Contains(t, testOut, "Preview fixture · no production call")
	assert.Contains(t, testOut, "uncertain_reconcile_required")
	assert.Equal(t, "lost_response", client.lastTest.GetScenario())
}
