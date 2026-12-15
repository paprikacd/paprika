package apiserver

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	observabilityv1alpha1 "github.com/benebsworth/paprika/api/observability/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
)

func TestIntelligenceDiscoveryRPCsEmptyStates(t *testing.T) {
	srv := newLiveIntelligenceTestServer(t)
	ctx := context.Background()

	missionRes, err := srv.CompileMissionDashboard(ctx, connect.NewRequest(&intelligencev1.CompileMissionDashboardRequest{
		Objective:             "Investigate API latency",
		RequestedCapabilities: []string{"timeseries", "3d_mesh_force_graph"},
	}))
	if err != nil || !missionRes.Msg.GetPlan().GetDraftOnly() || missionRes.Msg.GetPlan().GetAutoSaved() {
		t.Fatalf("unexpected mission compile result: err=%v", err)
	}
	if len(missionRes.Msg.GetPlan().GetRepairs()) < 4 {
		t.Fatalf("expected missing_source repairs + unsupported_capability blocker when no providers exist, got %d", len(missionRes.Msg.GetPlan().GetRepairs()))
	}

	resRes, err := srv.GetResilienceRiskWorkspace(ctx, connect.NewRequest(&intelligencev1.GetResilienceRiskWorkspaceRequest{}))
	if err != nil || !resRes.Msg.GetWorkspace().GetAutonomousDispatchBlocked() || len(resRes.Msg.GetWorkspace().GetConcerns()) != 0 {
		t.Fatalf("empty cluster must report zero resilience concerns: err=%v count=%d", err, len(resRes.Msg.GetWorkspace().GetConcerns()))
	}

	aiRes, err := srv.GetAIWorkloadTraceFixture(ctx, connect.NewRequest(&intelligencev1.GetAIWorkloadTraceFixtureRequest{}))
	if err != nil || aiRes.Msg.GetWorkspace().GetPrivacyPolicy().GetRawPromptsCaptured() || len(aiRes.Msg.GetWorkspace().GetSpans()) != 0 || aiRes.Msg.GetWorkspace().GetCostAvailable() || aiRes.Msg.GetWorkspace().GetEvalAvailable() {
		t.Fatalf("uninstrumented cluster must not fabricate AI workload spans: err=%v spans=%d", err, len(aiRes.Msg.GetWorkspace().GetSpans()))
	}
}

func TestIntelligenceDiscoveryRPCsLiveClusterData(t *testing.T) {
	prom := &observabilityv1alpha1.ObservabilityProvider{
		ObjectMeta: metav1.ObjectMeta{Name: "prom-main", Namespace: "observability"},
		Spec:       observabilityv1alpha1.ObservabilityProviderSpec{Type: "prometheus"},
	}
	tempo := &observabilityv1alpha1.ObservabilityProvider{
		ObjectMeta: metav1.ObjectMeta{Name: "tempo-main", Namespace: "observability"},
		Spec:       observabilityv1alpha1.ObservabilityProviderSpec{Type: "tempo"},
	}
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "orders-api", Namespace: "prod"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{Project: "commerce"},
		Status:     pipelinesv1alpha1.ApplicationStatus{Phase: pipelinesv1alpha1.ApplicationDegraded, OutOfSync: 3},
	}
	cl := &clustersv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "omega", Namespace: "prod"},
		Spec:       clustersv1alpha1.ClusterSpec{Mode: clustersv1alpha1.ClusterModeInCluster},
		Status: clustersv1alpha1.ClusterStatus{
			Phase:     clustersv1alpha1.ClusterPhaseUnhealthy,
			Inventory: &clustersv1alpha1.ClusterInventory{NodeCount: 3, ReadyNodeCount: 2},
		},
	}
	srv := newLiveIntelligenceTestServer(t, prom, tempo, app, cl)
	ctx := context.Background()

	missionRes, err := srv.CompileMissionDashboard(ctx, connect.NewRequest(&intelligencev1.CompileMissionDashboardRequest{
		Namespace: "prod", Project: "commerce", Objective: "Diagnose orders-api latency",
	}))
	if err != nil || len(missionRes.Msg.GetPlan().GetWidgets()) != 3 {
		t.Fatalf("expected 3 widgets (ledger + prometheus + tempo) for live providers: err=%v widgets=%d", err, len(missionRes.Msg.GetPlan().GetWidgets()))
	}

	resRes, err := srv.GetResilienceRiskWorkspace(ctx, connect.NewRequest(&intelligencev1.GetResilienceRiskWorkspaceRequest{
		Namespace: "prod", Project: "commerce",
	}))
	if err != nil || !resRes.Msg.GetWorkspace().GetAutonomousDispatchBlocked() || len(resRes.Msg.GetWorkspace().GetConcerns()) != 2 {
		t.Fatalf("expected 2 live resilience concerns (degraded app + unhealthy cluster): err=%v concerns=%d", err, len(resRes.Msg.GetWorkspace().GetConcerns()))
	}
}
