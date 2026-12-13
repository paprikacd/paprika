package workflows

import (
	"errors"
	"fmt"
	"time"

	"github.com/benebsworth/paprika/internal/engine"
)

// EvaluateEffectSafetyScenario runs one deterministic #267 verification scenario without
// touching any live Kubernetes cluster or external endpoint.
func EvaluateEffectSafetyScenario(scenario string, now time.Time) EffectSafetyScenarioReport {
	switch scenario {
	case "crash_after_mutation_before_persistence":
		return evalCrashAfterMutationScenario(now)
	case "desired_state_without_attribution":
		return evalDesiredStateWithoutAttributionScenario(now)
	case "stale_review_after_wait":
		return evalStaleReviewAfterWaitScenario(now)
	case "concurrent_target_change":
		return evalConcurrentTargetChangeScenario(now)
	case "cancel_with_active_external_effect":
		return evalCancelActiveExternalEffectScenario(now)
	default:
		return evalCrashAfterMutationScenario(now)
	}
}

func baseScenarioBinding() TargetEffectBinding {
	return TargetEffectBinding{
		TargetCluster:         "production/omega",
		TargetNamespace:       "commerce",
		TargetKind:            "Deployment",
		TargetName:            "checkout-api-canary",
		TargetUID:             "uid-dep-8841",
		ResourceRevision:      "rv-4102",
		ReleaseName:           "checkout-api-v2-8-1",
		ReleaseRevision:       "sha256:rel-281",
		PlanID:                "plan-42",
		PlanVersion:           "v1",
		PlanHash:              "sha256:plan-42-pool-50",
		ExecutionPolicy:       PolicyRequireApproval,
		JobExecutionNamespace: "paprika-jobs",
		RollbackBinding: &engine.RollbackBinding{
			PlanVersion:    "v1",
			CurrentRelease: "checkout-api-v2-8-1",
			RestoreRelease: "checkout-api-v2-8-0",
			SnapshotHash:   "sha256:snap-280",
			TargetStage:    "production",
			TargetCluster:  "production/omega",
			SelectionMode:  engine.RollbackSelectionController,
		},
		PreflightEvidenceHash: "sha256:preflight-42",
		LegacyDryRunForbidden: true,
	}
}

func baseScenarioIntent(invocationID string, now time.Time) (*EffectInvocationRecord, error) {
	return PersistEffectIntent(&EffectIntentRequest{
		InvocationID: invocationID,
		Namespace:    "commerce",
		Project:      "checkout",
		RunID:        "run-1843",
		StepName:     "apply-config",
		ActionRef: PinnedActionRef{
			ActionID: "apply-config-change", Version: 3, Digest: "sha256:apply-v3", EffectType: string(EffectMutateConfig),
		},
		Adapter:     AdapterKubernetesJob,
		RetryClass:  RetryTransientOnly,
		MaxAttempts: 3,
		Binding:     baseScenarioBinding(),
		Actor:       "alice",
	}, now)
}

func allNil(errs ...error) bool {
	for _, err := range errs {
		if err != nil {
			return false
		}
	}
	return true
}

func evalCrashAfterMutationScenario(now time.Time) EffectSafetyScenarioReport {
	rec, err := baseScenarioIntent("inv-crash-1", now)
	if err != nil {
		return EffectSafetyScenarioReport{Scenario: "crash_after_mutation_before_persistence", Summary: err.Error()}
	}
	crashErr := MarkCrashAfterMutation(rec, now.Add(2*time.Second))

	// Blind retry MUST be blocked while reconciling / uncertain.
	_, blindErr := RecordDispatchAttempt(rec, &DispatchOutcomeInput{Outcome: TransportAcknowledged}, now.Add(3*time.Second))
	blindBlocked := errors.Is(blindErr, ErrEffectReconcileRequired)

	// Reconciliation inspects provider receipt matching OperationKey and resolves cleanly without duplicate dispatch.
	dec, recErr := ReconcileUncertainEffect(rec, &EffectReconcileProbe{
		ProviderReceiptFound:        true,
		ProviderReceiptID:           "rcpt-9921",
		ProviderReceiptOperationKey: rec.OperationKey,
		TargetAtDesiredValue:        true,
		TargetObservedRevision:      "rv-4103",
		ProbedAt:                    now.Add(5 * time.Second),
	}, now.Add(5*time.Second))

	verErr := RecordVerificationAndRecovery(
		rec,
		VerificationPassed, "DB_POOL_MAX observed at 50 on checkout-api-canary",
		RecoveryRecovered, "Canary p95 latency recovered to 205ms",
		now.Add(20*time.Second),
	)

	reconciledOK := dec != nil && dec.Attribution == AttributionConfirmedThisInvocation
	stateOK := rec.Phase == EffectActionCompleted && rec.PostChangeVerification == VerificationPassed && rec.RecoveryOutcome == RecoveryRecovered
	passed := allNil(crashErr, recErr, verErr) && blindBlocked && reconciledOK && stateOK && len(rec.Attempts) == 0

	return EffectSafetyScenarioReport{
		Scenario:         "crash_after_mutation_before_persistence",
		PassedInvariants: passed,
		Summary:          "Worker crashed after external mutation before ack persistence; reload blocked blind retry and reconciled via operation-key receipt without duplicate mutation.",
		Assertions: []string{
			"Intent persisted before dispatch with stable operation key " + rec.OperationKey,
			"Blind duplicate retry blocked while phase=reconciling",
			"Receipt rcpt-9921 attributed state change to this invocation without re-dispatching",
			"Action completion, post-change verification, and incident recovery recorded separately",
			"Job execution namespace (paprika-jobs) isolated from target namespace (commerce)",
		},
		Invocation:        *rec,
		NamespaceIsolated: rec.Binding.JobExecutionNamespace != rec.Binding.TargetNamespace,
	}
}

func evalDesiredStateWithoutAttributionScenario(now time.Time) EffectSafetyScenarioReport {
	rec, err := baseScenarioIntent("inv-unattr-2", now)
	if err != nil {
		return EffectSafetyScenarioReport{Scenario: "desired_state_without_attribution", Summary: err.Error()}
	}
	_, attErr := RecordDispatchAttempt(rec, &DispatchOutcomeInput{
		Outcome:        TransportLostResponse,
		ErrorClass:     "transport_eof",
		ErrorMessage:   "connection reset before response headers",
		ActiveExternal: true,
	}, now.Add(2*time.Second))

	dec, recErr := ReconcileUncertainEffect(rec, &EffectReconcileProbe{
		ProviderReceiptFound:   false,
		TargetAtDesiredValue:   true,
		TargetObservedRevision: "rv-4104",
		AdapterNote:            "Target already at DB_POOL_MAX=50, but no receipt or operation-key annotation matched.",
		ProbedAt:               now.Add(6 * time.Second),
	}, now.Add(6*time.Second))

	verErr := RecordVerificationAndRecovery(
		rec,
		VerificationPassed, "Target value matches desired config",
		RecoveryInconclusive, "Causal attribution unconfirmed — human review required",
		now.Add(8*time.Second),
	)

	passed := attErr == nil && recErr == nil && verErr == nil &&
		dec != nil &&
		dec.TargetAlreadyDesiredState &&
		dec.Attribution == AttributionDesiredStateUnattributed &&
		rec.Phase == EffectOutcomeUnknown &&
		!dec.SafeToTransportRetry

	return EffectSafetyScenarioReport{
		Scenario:         "desired_state_without_attribution",
		PassedInvariants: passed,
		Summary:          "Lost response where target was already at desired value without matching provider receipt; preserved outcome_unknown and desired_state_unattributed instead of claiming causation.",
		Assertions: []string{
			"Lost response transitioned into outcome_unknown",
			"Distinguished target already at desired state from proof this invocation caused it",
			"Blocked blind retry when causal attribution could not be established",
		},
		Invocation:        *rec,
		NamespaceIsolated: rec.Binding.JobExecutionNamespace != rec.Binding.TargetNamespace,
	}
}

func evalStaleReviewAfterWaitScenario(now time.Time) EffectSafetyScenarioReport {
	rec, err := baseScenarioIntent("inv-stale-3", now)
	if err != nil {
		return EffectSafetyScenarioReport{Scenario: "stale_review_after_wait", Summary: err.Error()}
	}
	check, revalErr := RevalidateTargetBinding(rec, &LiveTargetSnapshot{
		TargetCluster:    "production/omega",
		TargetNamespace:  "commerce",
		TargetKind:       "Deployment",
		TargetName:       "checkout-api-canary",
		TargetUID:        "uid-dep-8841",
		ResourceRevision: "rv-4199",
		ReleaseRevision:  "sha256:rel-282",
		PlanHash:         "sha256:plan-42-pool-50",
		ObservedAt:       now.Add(10 * time.Minute),
	}, "post_wait", now.Add(10*time.Minute))

	retryClass := ClassifyEffectRetry(rec)
	passed := errors.Is(revalErr, ErrApprovalReviewStale) &&
		check != nil && !check.Passed &&
		rec.Phase == EffectConflictStaleTarget &&
		!retryClass.Allowed && retryClass.NextTriggerKind == "new_user_execution_required"

	return EffectSafetyScenarioReport{
		Scenario:         "stale_review_after_wait",
		PassedInvariants: passed,
		Summary:          "Post-wait revalidation detected target and release drift after approval wait and rejected dispatch before any mutation.",
		Assertions: []string{
			"Post-wait revalidation rejected drifted revision rv-4102 -> rv-4199",
			"Zero mutation attempts dispatched after stale approval",
			"Requires new user-requested execution with fresh preflight & operation key",
		},
		Invocation:        *rec,
		NamespaceIsolated: rec.Binding.JobExecutionNamespace != rec.Binding.TargetNamespace,
	}
}

func evalConcurrentTargetChangeScenario(now time.Time) EffectSafetyScenarioReport {
	rec, err := baseScenarioIntent("inv-concurrent-4", now)
	if err != nil {
		return EffectSafetyScenarioReport{Scenario: "concurrent_target_change", Summary: err.Error()}
	}
	check, revalErr := RevalidateTargetBinding(rec, &LiveTargetSnapshot{
		TargetCluster:    "production/omega",
		TargetNamespace:  "commerce",
		TargetKind:       "Deployment",
		TargetName:       "checkout-api-canary",
		TargetUID:        "uid-dep-8841",
		ResourceRevision: "rv-4105",
		PlanHash:         "sha256:different-plan-hash",
		ObservedAt:       now.Add(3 * time.Second),
	}, "dispatch", now.Add(3*time.Second))

	passed := errors.Is(revalErr, ErrTargetBindingDrift) &&
		check != nil && !check.Passed &&
		len(check.Mismatches) == 2 &&
		rec.Phase == EffectConflictStaleTarget

	return EffectSafetyScenarioReport{
		Scenario:         "concurrent_target_change",
		PassedInvariants: passed,
		Summary:          "Dispatch-time revalidation caught concurrent target revision and plan-hash mutation before adapter dispatch.",
		Assertions: []string{
			"Detected concurrent target revision drift (rv-4102 -> rv-4105)",
			"Detected plan hash mismatch before mutating target",
			"Transitioned to conflict_stale_target with zero external calls",
		},
		Invocation:        *rec,
		NamespaceIsolated: rec.Binding.JobExecutionNamespace != rec.Binding.TargetNamespace,
	}
}

func evalCancelActiveExternalEffectScenario(now time.Time) EffectSafetyScenarioReport {
	rec, err := baseScenarioIntent("inv-cancel-5", now)
	if err != nil {
		return EffectSafetyScenarioReport{Scenario: "cancel_with_active_external_effect", Summary: err.Error()}
	}
	_, attErr := RecordDispatchAttempt(rec, &DispatchOutcomeInput{
		Outcome:        TransportLostResponse,
		ErrorMessage:   "operator cancelled while provider mutation in flight",
		ActiveExternal: true,
	}, now.Add(2*time.Second))
	cancelErr := CancelEffectInvocation(rec, "Operator abort during canary incident", now.Add(4*time.Second))

	// Compensation is a SEPARATE action invocation with its own OperationKey and receipt.
	compBinding := baseScenarioBinding()
	compBinding.PlanID = "plan-42-rollback"
	compBinding.PlanHash = "sha256:plan-42-rollback-v280"
	comp, compErr := CreateCompensationInvocation(rec, "inv-comp-5", PinnedActionRef{
		ActionID: "rollback-release-snapshot", Version: 1, Digest: "sha256:rollback-v1", EffectType: string(EffectMutateRelease),
	}, &compBinding, "alice", now.Add(6*time.Second))
	if compErr != nil || comp == nil {
		return EffectSafetyScenarioReport{Scenario: "cancel_with_active_external_effect", Summary: fmt.Sprintf("compensation error: %v", compErr)}
	}
	_, compAttErr := RecordDispatchAttempt(comp, &DispatchOutcomeInput{
		Outcome:             TransportAcknowledged,
		ProviderAckID:       "ack-comp-551",
		ProviderReceiptHash: "sha256:comp-rcpt-551",
	}, now.Add(7*time.Second))
	verErr := RecordVerificationAndRecovery(
		comp,
		VerificationPassed, "Restored checkout-api-v2-8-0 manifests via #241 RollbackBinding",
		RecoveryRecovered, "Canary error rate returned to baseline",
		now.Add(12*time.Second),
	)

	cancelOK := rec.Phase == EffectCancelledEffectActive && rec.ActiveExternalEffect
	compLinked := comp.OperationKey != rec.OperationKey && comp.CompensatesInvocationID == rec.InvocationID && rec.CompensationReceiptID == comp.InvocationID
	passed := allNil(attErr, cancelErr, compAttErr, verErr) && cancelOK && compLinked && comp.ActionCompletion == CompletionCompleted

	return EffectSafetyScenarioReport{
		Scenario:         "cancel_with_active_external_effect",
		PassedInvariants: passed,
		Summary:          fmt.Sprintf("Cancellation preserved active external effect separately from compensation action %s (distinct operation key %s).", comp.InvocationID, comp.OperationKey),
		Assertions: []string{
			"Cancellation recorded cancelled_effect_active with activeExternalEffect=true",
			"Compensation dispatched as separate action inv-comp-5 with distinct operation key " + comp.OperationKey,
			"Original invocation links compensation receipt without rewriting cancellation outcome",
			"Job execution namespace (paprika-jobs) isolated from target namespace (commerce)",
		},
		Invocation:        *rec,
		Compensation:      comp,
		NamespaceIsolated: rec.Binding.JobExecutionNamespace != rec.Binding.TargetNamespace,
	}
}
