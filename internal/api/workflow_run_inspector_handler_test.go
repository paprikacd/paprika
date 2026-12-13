package apiserver

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
)

func TestRunInspectorLifecycleAndPromotionHandler(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wfSrv := newTestWorkflowDefServer(t)

	// 1. Author and publish v1 workflow with manual positions, then save draft r2.
	if _, err := wfSrv.SaveWorkflowDraft(ctx, connect.NewRequest(&workflowsv1.SaveWorkflowDraftRequest{
		Namespace:  "commerce",
		Project:    "checkout",
		WorkflowId: "canary-recovery",
		Draft:      sampleWorkflowDraftProto(),
	})); err != nil {
		t.Fatalf("SaveWorkflowDraft: %v", err)
	}
	pubRes, err := wfSrv.PublishWorkflowVersion(ctx, connect.NewRequest(&workflowsv1.PublishWorkflowVersionRequest{
		Namespace:        "commerce",
		Project:          "checkout",
		WorkflowId:       "canary-recovery",
		ExpectedRevision: 1,
	}))
	if err != nil {
		t.Fatalf("PublishWorkflowVersion: %v", err)
	}

	// 2. Start a durable run pinned to v1 via PaprikaServer.
	runRes, err := wfSrv.CreateWorkflowRun(ctx, connect.NewRequest(&paprikav1.CreateWorkflowRunRequest{
		Namespace:   "commerce",
		Project:     "checkout",
		Application: "checkout-api",
		PinnedWorkflow: &paprikav1.PinnedWorkflowVersionProto{
			WorkflowId: "canary-recovery",
			Title:      "Canary recovery",
			Version:    pubRes.Msg.GetPublished().GetVersion(),
			Digest:     pubRes.Msg.GetPublished().GetDigest(),
		},
		Trigger: &paprikav1.WorkflowTriggerDeliveryProto{
			SourceEventId: "evt-284",
			TriggerId:     "trig-canary",
			IncidentId:    "INC-284",
		},
		Steps: []*paprikav1.WorkflowStepDefProto{
			{Name: "collect-diff", Kind: "action", ActionId: "inspect-release-diff"},
			{Name: "apply-config", Kind: "action", ActionId: "apply-config-change", DependsOn: []string{"collect-diff"}, HasExternalSide: true},
		},
	}))
	if err != nil {
		t.Fatalf("CreateWorkflowRun: %v", err)
	}
	runID := runRes.Msg.GetRun().GetRunId()

	// 3. Inspect run (read-only, dispatches 0 calls, reuses authored positions, links #221/#234).
	insp, err := wfSrv.GetRunInspector(ctx, connect.NewRequest(&workflowsv1.GetRunInspectorRequest{
		Namespace: "commerce",
		Project:   "checkout",
		RunId:     runID,
		PageSize:  10,
	}))
	if err != nil {
		t.Fatalf("GetRunInspector: %v", err)
	}
	if insp.Msg.GetDispatchedLiveCalls() != 0 || len(insp.Msg.GetLinkedArtifacts()) < 2 || insp.Msg.GetJournalPage().GetCompleteness() != "complete" {
		t.Fatalf("unexpected run inspector response: %+v", insp.Msg)
	}

	// 4. Test recorded inputs blocks production calls and stubs mutating step.
	testRes, err := wfSrv.TestRunRecordedInputs(ctx, connect.NewRequest(&workflowsv1.TestRunRecordedInputsRequest{
		Namespace: "commerce",
		Project:   "checkout",
		RunId:     runID,
	}))
	if err != nil || !testRes.Msg.GetProductionBlocked() || testRes.Msg.GetDispatchedLive() != 0 {
		t.Fatalf("TestRunRecordedInputs failed: %+v err=%v", testRes, err)
	}

	// 5. Fork run produces a brand-new run ID.
	forkRes, err := wfSrv.ForkWorkflowRun(ctx, connect.NewRequest(&workflowsv1.ForkWorkflowRunRequest{
		Namespace:   "commerce",
		Project:     "checkout",
		SourceRunId: runID,
		NewRunId:    "fork-run-1",
	}))
	if err != nil || forkRes.Msg.GetForkedRunId() == runID {
		t.Fatalf("ForkWorkflowRun failed: %+v err=%v", forkRes, err)
	}

	// 6. Promote to template draft creates an UNPUBLISHED, DISABLED workflow draft (#266).
	promoRes, err := wfSrv.PromoteRunToTemplateDraft(ctx, connect.NewRequest(&workflowsv1.PromoteRunToTemplateDraftRequest{
		Namespace:       "commerce",
		Project:         "checkout",
		SourceRunId:     runID,
		DraftWorkflowId: "canary-recovery-template",
	}))
	if err != nil || promoRes.Msg.GetPublished() || promoRes.Msg.GetAutoEnabled() || promoRes.Msg.GetDraftRevision() != 1 {
		t.Fatalf("PromoteRunToTemplateDraft failed: %+v err=%v", promoRes, err)
	}
}
