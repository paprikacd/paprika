package apiserver

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
)

func TestIntelligenceAtlasAndRecoveryRPCs(t *testing.T) {
	srv := newTestIntelligenceServer(t, nil)
	ctx := context.Background()

	atlasObs, err := srv.GetTemporalSystemAtlas(ctx, connect.NewRequest(&intelligencev1.GetTemporalSystemAtlasRequest{
		Namespace: "production", Project: "commerce", Mode: "observed", SelectedIdentityId: "svc-checkout-api",
	}))
	if err != nil || atlasObs.Msg.GetAtlas().GetHypotheticalOverlay() || len(atlasObs.Msg.GetAtlas().GetNodes()) < 10 {
		t.Fatalf("unexpected observed atlas: err=%v", err)
	}
	atlasScen, err := srv.GetTemporalSystemAtlas(ctx, connect.NewRequest(&intelligencev1.GetTemporalSystemAtlasRequest{
		Namespace: "production", Project: "commerce", Mode: "scenario", SelectedIdentityId: "svc-checkout-api",
	}))
	if err != nil || !atlasScen.Msg.GetAtlas().GetHypotheticalOverlay() {
		t.Fatalf("expected hypothetical scenario overlay: err=%v", err)
	}

	recRes, err := srv.GetRecoveryRehearsal(ctx, connect.NewRequest(&intelligencev1.GetRecoveryRehearsalRequest{
		Namespace: "production", Project: "commerce", IncidentCaseId: "INC-284",
	}))
	if err != nil || recRes.Msg.GetWorkspace().GetEffectDispatched() || len(recRes.Msg.GetWorkspace().GetCandidates()) != 3 {
		t.Fatalf("unexpected recovery workspace: err=%v", err)
	}
	handoffRes, err := srv.PrepareRecoveryHandoff(ctx, connect.NewRequest(&intelligencev1.PrepareRecoveryHandoffRequest{
		Namespace: "production", Project: "commerce", IncidentCaseId: "INC-284", PlanId: "plan-a-restore-pool",
	}))
	if err != nil || handoffRes.Msg.GetHandoff().GetEffectDispatched() || !handoffRes.Msg.GetHandoff().GetRevalidationRequiredAtDispatch() {
		t.Fatalf("unexpected recovery handoff: err=%v", err)
	}
}

func TestIntelligenceAgentOpsAndMemoryRPCs(t *testing.T) {
	srv := newTestIntelligenceServer(t, nil)
	ctx := context.Background()

	compRes, err := srv.CreateSamplingWindowComparison(ctx, connect.NewRequest(&intelligencev1.CreateSamplingWindowComparisonRequest{
		Namespace: "production", Project: "commerce", IncidentCaseId: "INC-284", ConflictId: "conflict-onset-window",
	}))
	if err != nil || compRes.Msg.GetBoard().GetQueryBudgetUsed() != 9 {
		t.Fatalf("create comparison failed: err=%v", err)
	}
	if _, steerErr := srv.SteerAgentOps(ctx, connect.NewRequest(&intelligencev1.SteerAgentOpsRequest{
		Namespace: "production", Project: "commerce", IncidentCaseId: "INC-284", Action: "redirect_scope", ExtraBudget: 4, Note: "Verify canary pool wait",
	})); steerErr != nil {
		t.Fatalf("steer agent ops failed: %v", steerErr)
	}
	reloaded, err := srv.GetAgentOpsBoard(ctx, connect.NewRequest(&intelligencev1.GetAgentOpsBoardRequest{
		Namespace: "production", Project: "commerce", IncidentCaseId: "INC-284",
	}))
	if err != nil || reloaded.Msg.GetBoard().GetQueryBudgetLimit() != 16 || reloaded.Msg.GetBoard().GetQueryBudgetUsed() != 9 {
		t.Fatalf("expected steered state persisted across reload: err=%v", err)
	}

	memRes, err := srv.GetIncidentMemory(ctx, connect.NewRequest(&intelligencev1.GetIncidentMemoryRequest{
		Namespace: "production", Project: "commerce", IncidentCaseId: "INC-284",
	}))
	if err != nil || !memRes.Msg.GetWorkspace().GetQuality().GetContrastInc219VsInc187Ok() || memRes.Msg.GetWorkspace().GetExcludedCount() != 2 {
		t.Fatalf("unexpected incident memory workspace: err=%v", err)
	}
	draftRes, err := srv.PromotePrecedentTemplateDraft(ctx, connect.NewRequest(&intelligencev1.PromotePrecedentTemplateDraftRequest{
		Namespace: "production", Project: "commerce", IncidentCaseId: "INC-284", PrecedentId: "INC-219",
	}))
	if err != nil || draftRes.Msg.GetDraft().GetPublished() || draftRes.Msg.GetDraft().GetAutoEnabled() {
		t.Fatalf("template draft must stay unpublished and disabled: err=%v", err)
	}
}
