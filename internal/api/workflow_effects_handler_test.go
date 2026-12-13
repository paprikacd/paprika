package apiserver

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
)

func TestEffectInvocationsLifecycleHandler(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newTestWorkflowDefServer(t)

	// Empty list never fabricates demo invocations.
	emptyRes, err := srv.ListEffectInvocations(ctx, connect.NewRequest(&workflowsv1.ListEffectInvocationsRequest{
		Namespace: "commerce",
	}))
	if err != nil {
		t.Fatalf("ListEffectInvocations empty: %v", err)
	}
	if len(emptyRes.Msg.GetInvocations()) != 0 {
		t.Fatalf("expected 0 invocations initially, got %d", len(emptyRes.Msg.GetInvocations()))
	}

	// Persist intent BEFORE dispatch with isolated Job execution namespace.
	createRes, err := srv.CreateEffectIntent(ctx, connect.NewRequest(&workflowsv1.CreateEffectIntentRequest{
		Namespace:    "commerce",
		Project:      "checkout",
		InvocationId: "inv-handler-1",
		RunId:        "run-1843",
		StepName:     "apply-config",
		ActionRef:    &workflowsv1.PinnedActionAllowlistEntry{ActionId: "apply-config-change", Version: 3, EffectType: "mutate_config"},
		Adapter:      "kubernetes_job",
		RetryClass:   "transient_only",
		MaxAttempts:  3,
		Binding: &workflowsv1.TargetEffectBindingProto{
			TargetCluster:         "production/omega",
			TargetNamespace:       "commerce",
			TargetKind:            "Deployment",
			TargetName:            "checkout-api-canary",
			ResourceRevision:      "rv-4102",
			PlanId:                "plan-42",
			PlanVersion:           "v1",
			PlanHash:              "sha256:plan-42",
			ExecutionPolicy:       "require_approval",
			JobExecutionNamespace: "paprika-jobs",
		},
	}))
	if err != nil {
		t.Fatalf("CreateEffectIntent: %v", err)
	}
	inv := createRes.Msg.GetInvocation()
	if !inv.GetIntentPersisted() || inv.GetOperationKey() == "" {
		t.Fatalf("expected persisted intent with operation key, got %+v", inv)
	}

	// Reconcile desired state WITHOUT matching receipt preserves uncertainty!
	recRes, err := srv.ReconcileEffectInvocation(ctx, connect.NewRequest(&workflowsv1.ReconcileEffectInvocationRequest{
		Namespace:            "commerce",
		Project:              "checkout",
		InvocationId:         "inv-handler-1",
		ProviderReceiptFound: false,
		TargetAtDesiredValue: true,
	}))
	if err != nil {
		t.Fatalf("ReconcileEffectInvocation: %v", err)
	}
	if recRes.Msg.GetDecision().GetAttribution() != "desired_state_unattributed" || recRes.Msg.GetInvocation().GetPhase() != "outcome_unknown" {
		t.Fatalf("expected desired_state_unattributed/outcome_unknown, got %+v", recRes.Msg)
	}

	// Separate verification and recovery states.
	verRes, err := srv.RecordEffectVerification(ctx, connect.NewRequest(&workflowsv1.RecordEffectVerificationRequest{
		Namespace:              "commerce",
		Project:                "checkout",
		InvocationId:           "inv-handler-1",
		PostChangeVerification: "passed",
		VerificationSummary:    "DB_POOL_MAX observed at 50",
		RecoveryOutcome:        "inconclusive",
		RecoverySummary:        "Attribution still unconfirmed",
	}))
	if err != nil {
		t.Fatalf("RecordEffectVerification: %v", err)
	}
	if verRes.Msg.GetInvocation().GetActionCompletion() != "outcome_unknown" || verRes.Msg.GetInvocation().GetRecoveryOutcome() != "inconclusive" {
		t.Fatalf("expected separate completion and recovery states, got %+v", verRes.Msg.GetInvocation())
	}
}

func TestEffectSafetyScenarioAndRevalidationHandler(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newTestWorkflowDefServer(t)

	scRes, err := srv.EvaluateEffectSafetyScenario(ctx, connect.NewRequest(&workflowsv1.EvaluateEffectSafetyScenarioRequest{
		Namespace: "commerce",
		Project:   "checkout",
		Scenario:  "cancel_with_active_external_effect",
	}))
	if err != nil {
		t.Fatalf("EvaluateEffectSafetyScenario: %v", err)
	}
	if !scRes.Msg.GetPassedInvariants() || !scRes.Msg.GetNamespaceIsolated() || scRes.Msg.GetCompensation() == nil {
		t.Fatalf("expected passing safety scenario with separate compensation receipt, got %+v", scRes.Msg)
	}
}
