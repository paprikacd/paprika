package workflows

import (
	"errors"
	"testing"
	"time"
)

func TestEffectIntentNamespaceIsolationAndOperationKeys(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	// Kubernetes Job execution namespace MUST be isolated from target namespace.
	badBinding := baseScenarioBinding()
	badBinding.JobExecutionNamespace = badBinding.TargetNamespace
	_, err := PersistEffectIntent(&EffectIntentRequest{
		InvocationID: "inv-collide",
		Namespace:    "commerce",
		Project:      "checkout",
		RunID:        "run-1",
		StepName:     "apply",
		ActionRef:    PinnedActionRef{ActionID: "apply-config", Version: 1, EffectType: string(EffectMutateConfig)},
		Adapter:      AdapterKubernetesJob,
		Binding:      badBinding,
	}, now)
	if !errors.Is(err, ErrJobTargetNamespaceCollision) {
		t.Fatalf("expected ErrJobTargetNamespaceCollision, got %v", err)
	}

	// Same invocation keeps one operation key across transport retries; new user execution gets a new key.
	inv1, err := baseScenarioIntent("inv-a", now)
	if err != nil {
		t.Fatalf("inv1: %v", err)
	}
	inv2, err := baseScenarioIntent("inv-b", now)
	if err != nil {
		t.Fatalf("inv2: %v", err)
	}
	if inv1.OperationKey == inv2.OperationKey {
		t.Fatalf("distinct invocations must receive distinct operation keys")
	}

	// Confirm transport retry reuses inv1.OperationKey after reconciliation confirms non-application.
	att1, err := RecordDispatchAttempt(inv1, &DispatchOutcomeInput{
		Outcome: TransportLostResponse, ErrorClass: "eof", ActiveExternal: true,
	}, now.Add(time.Second))
	if err != nil {
		t.Fatalf("attempt 1: %v", err)
	}
	if _, recErr := ReconcileUncertainEffect(inv1, &EffectReconcileProbe{
		ProviderConfirmedNotApplied: true,
		TargetAtDesiredValue:        false,
		ProbedAt:                    now.Add(2 * time.Second),
	}, now.Add(2*time.Second)); recErr != nil {
		t.Fatalf("reconcile: %v", recErr)
	}
	retryClass := ClassifyEffectRetry(inv1)
	if !retryClass.Allowed || !retryClass.ReusesOperationKey {
		t.Fatalf("expected transport retry allowed reusing operation key, got %+v", retryClass)
	}
	att2, err := RecordDispatchAttempt(inv1, &DispatchOutcomeInput{
		Outcome: TransportAcknowledged, ProviderAckID: "ack-2",
	}, now.Add(3*time.Second))
	if err != nil {
		t.Fatalf("attempt 2: %v", err)
	}
	if att1.OperationKey != att2.OperationKey || att2.TriggerKind != "transport_retry" {
		t.Fatalf("expected transport retry reusing operation key, got att1=%+v att2=%+v", att1, att2)
	}
}

func TestAllFiveEffectSafetyScenariosPass(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 10, 15, 0, 0, time.UTC)

	scenarios := []string{
		"crash_after_mutation_before_persistence",
		"desired_state_without_attribution",
		"stale_review_after_wait",
		"concurrent_target_change",
		"cancel_with_active_external_effect",
	}
	for _, sc := range scenarios {
		rep := EvaluateEffectSafetyScenario(sc, now)
		if !rep.PassedInvariants {
			t.Fatalf("scenario %s failed safety invariants: %+v", sc, rep)
		}
		if !rep.NamespaceIsolated {
			t.Fatalf("scenario %s failed Job/target namespace isolation", sc)
		}
	}
}
