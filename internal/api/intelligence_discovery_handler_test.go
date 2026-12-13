package apiserver

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
)

func TestIntelligenceDiscoveryRPCs(t *testing.T) {
	srv := newTestIntelligenceServer(t, nil)
	ctx := context.Background()

	missionRes, err := srv.CompileMissionDashboard(ctx, connect.NewRequest(&intelligencev1.CompileMissionDashboardRequest{
		Namespace: "production", Project: "commerce", Objective: "Explain why checkout slowed after the release",
		RequestedCapabilities: []string{"timeseries", "3d_mesh_force_graph"},
	}))
	if err != nil || !missionRes.Msg.GetPlan().GetDraftOnly() || missionRes.Msg.GetPlan().GetAutoSaved() {
		t.Fatalf("unexpected mission dashboard compile result: err=%v", err)
	}

	resRes, err := srv.GetResilienceRiskWorkspace(ctx, connect.NewRequest(&intelligencev1.GetResilienceRiskWorkspaceRequest{
		Namespace: "production", Project: "commerce",
	}))
	if err != nil || !resRes.Msg.GetWorkspace().GetAutonomousDispatchBlocked() || len(resRes.Msg.GetWorkspace().GetConcerns()) != 3 {
		t.Fatalf("unexpected resilience workspace: err=%v", err)
	}

	aiRes, err := srv.GetAIWorkloadTraceFixture(ctx, connect.NewRequest(&intelligencev1.GetAIWorkloadTraceFixtureRequest{
		Namespace: "production", Project: "ai-apps",
	}))
	if err != nil || aiRes.Msg.GetWorkspace().GetPrivacyPolicy().GetRawPromptsCaptured() || len(aiRes.Msg.GetWorkspace().GetSpans()) != 4 {
		t.Fatalf("unexpected AI workload trace fixture: err=%v", err)
	}
}
