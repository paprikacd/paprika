package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/benebsworth/paprika/internal/api/auth"
	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	"github.com/benebsworth/paprika/internal/intelligence"
)

func newTestIntelligenceServer(t *testing.T, authz auth.Authorizer) *IntelligenceServer {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1 scheme: %v", err)
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	var opts []ServerOption
	if authz != nil {
		opts = append(opts, WithAuthorizer(authz))
	}
	base := NewPaprikaServer(k8sClient, nil, opts...)
	return NewIntelligenceServer(base)
}

func TestIntelligenceIncidentLifecycleAndScopedDispatch(t *testing.T) {
	srv := newTestIntelligenceServer(t, nil)
	ctx := context.Background()

	// Empty production list returns zero fabricated rows.
	emptyRes, err := srv.ListIncidentCases(ctx, connect.NewRequest(&intelligencev1.ListIncidentCasesRequest{
		Namespace: "production",
		Project:   "commerce",
	}))
	if err != nil {
		t.Fatalf("list empty cases: %v", err)
	}
	if len(emptyRes.Msg.GetCases()) != 0 {
		t.Fatalf("expected 0 live cases before persistence, got %d", len(emptyRes.Msg.GetCases()))
	}

	// Evaluate synthetic INC-284 fixture (read-only, zero persistence side effect).
	evalRes, err := srv.EvaluateIncidentIntelligenceFixture(ctx, connect.NewRequest(&intelligencev1.EvaluateIncidentIntelligenceFixtureRequest{
		FixtureId: "INC-284",
	}))
	if err != nil {
		t.Fatalf("evaluate fixture: %v", err)
	}
	if !evalRes.Msg.GetPassed() || evalRes.Msg.GetMetrics().GetUnsupportedClaimsCount() != 0 || evalRes.Msg.GetMetrics().GetMissedContradictionsCount() != 0 {
		t.Fatalf("expected clean INC-284 evaluation, got %+v", evalRes.Msg.GetMetrics())
	}

	// Persist INC-284 case via UpsertIncidentCase.
	seed := intelligence.BuildINC284SyntheticCase(time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC))
	upRes, err := srv.UpsertIncidentCase(ctx, connect.NewRequest(&intelligencev1.UpsertIncidentCaseRequest{
		IncidentCase: toProtoIncidentCaseDetail(&seed),
		Actor:        "ada@paprika.io",
	}))
	if err != nil {
		t.Fatalf("upsert incident case: %v", err)
	}
	if upRes.Msg.GetIncidentCase().GetCaseId() != "INC-284" {
		t.Fatalf("unexpected case_id: %q", upRes.Msg.GetIncidentCase().GetCaseId())
	}

	// List & Get return persisted case.
	listRes, err := srv.ListIncidentCases(ctx, connect.NewRequest(&intelligencev1.ListIncidentCasesRequest{
		Namespace: "production",
		Project:   "commerce",
	}))
	if err != nil || len(listRes.Msg.GetCases()) != 1 {
		t.Fatalf("expected 1 persisted case, got %d (err=%v)", len(listRes.Msg.GetCases()), err)
	}

	// Reject mutating action dispatch on hypothesis test.
	_, err = srv.DispatchHypothesisTest(ctx, connect.NewRequest(&intelligencev1.DispatchHypothesisTestRequest{
		Namespace:     "production",
		Project:       "commerce",
		CaseId:        "INC-284",
		HypothesisId:  "hyp-pool-contention",
		ActionId:      "kubernetes.patch-env",
		ActionVersion: "v2",
		TargetScope:   toProtoIncidentScope(&seed.Scope),
	}))
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected PermissionDenied for mutating action, got %v", err)
	}

	// Dispatch scoped read-only test -> pending & excluded from support.
	dispRes, err := srv.DispatchHypothesisTest(ctx, connect.NewRequest(&intelligencev1.DispatchHypothesisTestRequest{
		Namespace:    "production",
		Project:      "commerce",
		CaseId:       "INC-284",
		HypothesisId: "hyp-pool-contention",
	}))
	if err != nil {
		t.Fatalf("dispatch scoped test: %v", err)
	}
	if dispRes.Msg.GetExecution().GetStatus() != "pending" || dispRes.Msg.GetExecution().GetCountsAsSupport() {
		t.Fatalf("pending test must not count as support: %+v", dispRes.Msg.GetExecution())
	}

	// Record completed outcome with observed evidence.
	recRes, err := srv.RecordHypothesisTestOutcome(ctx, connect.NewRequest(&intelligencev1.RecordHypothesisTestOutcomeRequest{
		Namespace:     "production",
		Project:       "commerce",
		CaseId:        "INC-284",
		HypothesisId:  "hyp-pool-contention",
		ExecutionId:   dispRes.Msg.GetExecution().GetExecutionId(),
		Status:        "completed",
		ResultSummary: "Stable v2.8.0 connection wait 8 ms vs canary 730 ms.",
		ProducedEvidence: &intelligencev1.IncidentEvidenceRef{
			EvidenceId:   "E-20",
			Kind:         "query_receipt",
			State:        "observed",
			Title:        "Wait by revision",
			Summary:      "Stable 8 ms vs canary 730 ms",
			DisplayValue: "730 ms vs 8 ms",
			Unit:         "ms",
			Population:   "canary vs stable",
		},
		SupportsHypothesis:   true,
		MaterialChangeReason: "Confirmed revision-specific connection wait.",
	}))
	if err != nil {
		t.Fatalf("record test outcome: %v", err)
	}
	if !recRes.Msg.GetExecution().GetCountsAsSupport() {
		t.Fatalf("expected completed test to count as support")
	}
}
