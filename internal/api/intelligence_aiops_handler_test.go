package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	observabilityv1alpha1 "github.com/benebsworth/paprika/api/observability/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	"github.com/benebsworth/paprika/internal/intelligence"
)

func newLiveIntelligenceTestServer(t *testing.T, objs ...client.Object) *IntelligenceServer {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		corev1.AddToScheme,
		pipelinesv1alpha1.AddToScheme,
		rolloutsv1alpha1.AddToScheme,
		clustersv1alpha1.AddToScheme,
		observabilityv1alpha1.AddToScheme,
	} {
		if err := add(scheme); err != nil {
			t.Fatalf("add scheme: %v", err)
		}
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	base := NewPaprikaServer(k8sClient, nil)
	return NewIntelligenceServer(base)
}

func TestIntelligenceLiveEmptyStatesNeverLeakFixtures(t *testing.T) {
	srv := newLiveIntelligenceTestServer(t)
	ctx := context.Background()

	atlasRes, err := srv.GetTemporalSystemAtlas(ctx, connect.NewRequest(&intelligencev1.GetTemporalSystemAtlasRequest{}))
	if err != nil {
		t.Fatalf("empty atlas failed: %v", err)
	}
	if len(atlasRes.Msg.GetAtlas().GetNodes()) != 0 || atlasRes.Msg.GetAtlas().GetIncidentCaseId() != "" {
		t.Fatalf("empty cluster must not fabricate atlas nodes or INC-284: %+v", atlasRes.Msg.GetAtlas())
	}

	recRes, err := srv.GetRecoveryRehearsal(ctx, connect.NewRequest(&intelligencev1.GetRecoveryRehearsalRequest{}))
	if err != nil || len(recRes.Msg.GetWorkspace().GetCandidates()) != 0 || recRes.Msg.GetWorkspace().GetEffectDispatched() {
		t.Fatalf("empty cluster must return zero recovery candidates: err=%v count=%d", err, len(recRes.Msg.GetWorkspace().GetCandidates()))
	}

	agentRes, err := srv.GetAgentOpsBoard(ctx, connect.NewRequest(&intelligencev1.GetAgentOpsBoardRequest{}))
	if err != nil || len(agentRes.Msg.GetBoard().GetStreams()) != 0 || agentRes.Msg.GetBoard().GetRunState() != "idle" {
		t.Fatalf("empty cluster must return idle empty agent-ops board: err=%v state=%q", err, agentRes.Msg.GetBoard().GetRunState())
	}

	memRes, err := srv.GetIncidentMemory(ctx, connect.NewRequest(&intelligencev1.GetIncidentMemoryRequest{}))
	if err != nil || len(memRes.Msg.GetWorkspace().GetRetrievedPrecedents()) != 0 {
		t.Fatalf("empty cluster must return zero precedents: err=%v count=%d", err, len(memRes.Msg.GetWorkspace().GetRetrievedPrecedents()))
	}
}

func TestIntelligenceAtlasAndRecoveryRPCs(t *testing.T) {
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "payments-api", Namespace: "prod", UID: types.UID("uid-app-1"), ResourceVersion: "42"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{Project: "payments"},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Phase:          pipelinesv1alpha1.ApplicationDegraded,
			Health:         pipelinesv1alpha1.HealthDegraded,
			OutOfSync:      2,
			ReleaseRef:     "payments-api-r2",
			SourceRevision: "abc1234",
		},
	}
	prevRelease := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "payments-api-r1",
			Namespace:       "prod",
			UID:             types.UID("uid-rel-1"),
			ResourceVersion: "11",
			Labels:          map[string]string{"app.paprika.io/name": "payments-api", incidentCaseProjectLabel: "payments"},
		},
		Spec:   pipelinesv1alpha1.ReleaseSpec{Target: "prod"},
		Status: pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleaseComplete},
	}
	cluster := &clustersv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "omega", Namespace: "prod"},
		Spec:       clustersv1alpha1.ClusterSpec{Mode: clustersv1alpha1.ClusterModeInCluster},
		Status:     clustersv1alpha1.ClusterStatus{Phase: clustersv1alpha1.ClusterPhaseHealthy},
	}
	rollout := &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "payments-api",
			Namespace:       "prod",
			UID:             types.UID("uid-ro-1"),
			ResourceVersion: "77",
			Labels:          map[string]string{"app.paprika.io/name": "payments-api", incidentCaseProjectLabel: "payments"},
		},
		Status: rolloutsv1alpha1.RolloutStatus{
			Phase:               rolloutsv1alpha1.RolloutPhasePaused,
			CurrentStepWeight:   20,
			StableRS:            "payments-rs-1",
			CanaryRS:            "payments-rs-2",
			StableReadyReplicas: 4,
			CanaryReadyReplicas: 1,
		},
	}

	srv := newLiveIntelligenceTestServer(t, app, prevRelease, cluster, rollout)
	ctx := context.Background()

	atlasObs, err := srv.GetTemporalSystemAtlas(ctx, connect.NewRequest(&intelligencev1.GetTemporalSystemAtlasRequest{
		Namespace: "prod", Project: "payments", Mode: "observed",
	}))
	if err != nil || atlasObs.Msg.GetAtlas().GetHypotheticalOverlay() || len(atlasObs.Msg.GetAtlas().GetNodes()) != 2 {
		t.Fatalf("unexpected live observed atlas: err=%v nodes=%d", err, len(atlasObs.Msg.GetAtlas().GetNodes()))
	}
	atlasScen, err := srv.GetTemporalSystemAtlas(ctx, connect.NewRequest(&intelligencev1.GetTemporalSystemAtlasRequest{
		Namespace: "prod", Project: "payments", Mode: "scenario",
	}))
	if err != nil || !atlasScen.Msg.GetAtlas().GetHypotheticalOverlay() {
		t.Fatalf("expected hypothetical scenario overlay: err=%v", err)
	}

	recRes, err := srv.GetRecoveryRehearsal(ctx, connect.NewRequest(&intelligencev1.GetRecoveryRehearsalRequest{
		Namespace: "prod", Project: "payments",
	}))
	if err != nil || recRes.Msg.GetWorkspace().GetEffectDispatched() || len(recRes.Msg.GetWorkspace().GetCandidates()) < 2 {
		t.Fatalf("unexpected live recovery workspace: err=%v count=%d", err, len(recRes.Msg.GetWorkspace().GetCandidates()))
	}
	planID := recRes.Msg.GetWorkspace().GetCandidates()[0].GetPlanId()
	handoffRes, err := srv.PrepareRecoveryHandoff(ctx, connect.NewRequest(&intelligencev1.PrepareRecoveryHandoffRequest{
		Namespace: "prod", Project: "payments", PlanId: planID,
	}))
	if err != nil || handoffRes.Msg.GetHandoff().GetEffectDispatched() || !handoffRes.Msg.GetHandoff().GetRevalidationRequiredAtDispatch() {
		t.Fatalf("unexpected recovery handoff: err=%v", err)
	}
}

func TestIntelligenceAgentOpsAndMemoryRPCs(t *testing.T) {
	srv := newLiveIntelligenceTestServer(t)
	ctx := context.Background()

	// Seed a persisted AgentOps board with a live conflict to verify steering & persistence.
	seededBoard := intelligence.BuildINC284AgentOpsBoard(time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC))
	seededBoard.IncidentCaseID = "INC-LIVE-1"
	if err := srv.saveJSONConfigMap(ctx, "prod", "payments", agentOpsConfigMapName("INC-LIVE-1"), agentOpsKindValue, agentOpsPayloadKey, &seededBoard); err != nil {
		t.Fatalf("seed agent ops board: %v", err)
	}

	compRes, err := srv.CreateSamplingWindowComparison(ctx, connect.NewRequest(&intelligencev1.CreateSamplingWindowComparisonRequest{
		Namespace: "prod", Project: "payments", IncidentCaseId: "INC-LIVE-1", ConflictId: "conflict-onset-window",
	}))
	if err != nil || compRes.Msg.GetBoard().GetQueryBudgetUsed() != 9 {
		t.Fatalf("create comparison failed: err=%v used=%d", err, compRes.Msg.GetBoard().GetQueryBudgetUsed())
	}
	// No task or run is behind this kept board, so there is nothing to steer and its figures stay as they were.
	if _, steerErr := srv.SteerAgentOps(ctx, connect.NewRequest(&intelligencev1.SteerAgentOpsRequest{
		Namespace: "prod", Project: "payments", IncidentCaseId: "INC-LIVE-1", Action: "redirect_scope", ExtraBudget: 4,
	})); connect.CodeOf(steerErr) != connect.CodeFailedPrecondition {
		t.Fatalf("expected nothing to steer, got: %v", steerErr)
	}
	reloaded, err := srv.GetAgentOpsBoard(ctx, connect.NewRequest(&intelligencev1.GetAgentOpsBoardRequest{
		Namespace: "prod", Project: "payments", IncidentCaseId: "INC-LIVE-1",
	}))
	if err != nil || reloaded.Msg.GetBoard().GetQueryBudgetLimit() != 12 || reloaded.Msg.GetBoard().GetQueryBudgetUsed() != 9 {
		t.Fatalf("expected the kept board unchanged across reload: err=%v", err)
	}

	// Seed two real incident cases in scope so Incident Memory compares them cleanly.
	caseA := intelligence.BuildINC284SyntheticCase(time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC))
	caseA.CaseID = "CASE-2026-02"
	caseA.OpenQuestionsCount = 1
	caseA.Scope = intelligence.IncidentScope{Namespace: "prod", Project: "payments", Application: "payments-api", Environment: "prod", Cluster: "omega"}
	caseB := intelligence.BuildINC284SyntheticCase(time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC))
	caseB.CaseID = "CASE-2026-01"
	caseB.OpenQuestionsCount = 0
	caseB.Scope = caseA.Scope
	if saveErr := srv.saveIncidentCaseConfigMap(ctx, &caseA); saveErr != nil {
		t.Fatalf("seed caseA: %v", saveErr)
	}
	if saveErr := srv.saveIncidentCaseConfigMap(ctx, &caseB); saveErr != nil {
		t.Fatalf("seed caseB: %v", saveErr)
	}

	memRes, err := srv.GetIncidentMemory(ctx, connect.NewRequest(&intelligencev1.GetIncidentMemoryRequest{
		Namespace: "prod", Project: "payments", IncidentCaseId: "CASE-2026-02",
	}))
	if err != nil || len(memRes.Msg.GetWorkspace().GetRetrievedPrecedents()) != 1 || memRes.Msg.GetWorkspace().GetRetrievedPrecedents()[0].GetCaseId() != "CASE-2026-01" {
		t.Fatalf("unexpected live incident memory workspace: err=%v count=%d", err, len(memRes.Msg.GetWorkspace().GetRetrievedPrecedents()))
	}
	draftRes, err := srv.PromotePrecedentTemplateDraft(ctx, connect.NewRequest(&intelligencev1.PromotePrecedentTemplateDraftRequest{
		Namespace: "prod", Project: "payments", IncidentCaseId: "CASE-2026-02", PrecedentId: "CASE-2026-01",
	}))
	if err != nil || draftRes.Msg.GetDraft().GetPublished() || draftRes.Msg.GetDraft().GetAutoEnabled() {
		t.Fatalf("template draft must stay unpublished and disabled: err=%v", err)
	}
}
