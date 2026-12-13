package workflows

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/engine"
)

// DeriveEffectOperationKey produces a deterministic idempotency key for ONE invocation.
// All transport retries of this invocation reuse this exact key; a distinct user execution
// receives a new invocationID and therefore a new operation key.
func DeriveEffectOperationKey(runID, stepName, invocationID, planHash string) string {
	raw := fmt.Sprintf("paprika-effect:%s:%s:%s:%s",
		strings.TrimSpace(runID),
		strings.TrimSpace(stepName),
		strings.TrimSpace(invocationID),
		strings.TrimSpace(planHash),
	)
	sum := sha256.Sum256([]byte(raw))
	return "opk-" + hex.EncodeToString(sum[:12])
}

// EffectIntentRequest describes the durable intent persisted BEFORE any external dispatch.
type EffectIntentRequest struct {
	InvocationID           string
	Namespace              string
	Project                string
	RunID                  string
	StepName               string
	ActionRef              PinnedActionRef
	Adapter                AdapterKind
	RetryClass             RetryClass
	MaxAttempts            int32
	TriggerOrigin          string
	SupersedesInvocationID string
	Binding                TargetEffectBinding
	Actor                  string
}

// PersistEffectIntent validates target binding and Job/target namespace isolation, then builds
// the durable EffectInvocationRecord that MUST be stored before any dispatch attempt occurs.
func PersistEffectIntent(req *EffectIntentRequest, now time.Time) (*EffectInvocationRecord, error) {
	if req == nil {
		return nil, errors.New("effect intent request is required")
	}
	if err := validateEffectIntentRequest(req); err != nil {
		return nil, err
	}
	binding := req.Binding
	binding.LegacyDryRunForbidden = true
	if binding.PreflightPointInTime == "" {
		binding.PreflightPointInTime = engine.DeploymentPreflightPointInTimeNotice
	}
	if binding.PreflightRevalidation == "" {
		binding.PreflightRevalidation = engine.DeploymentPreflightRevalidationNotice
	}
	maxAttempts := req.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	retryClass := req.RetryClass
	if retryClass == "" {
		retryClass = RetryTransientOnly
	}
	origin := strings.TrimSpace(req.TriggerOrigin)
	if origin == "" {
		origin = "workflow_step"
	}

	ts := now.UTC()
	return &EffectInvocationRecord{
		SchemaVersion:          EffectDispatchSchemaVersion,
		InvocationID:           strings.TrimSpace(req.InvocationID),
		Namespace:              strings.TrimSpace(req.Namespace),
		Project:                strings.TrimSpace(req.Project),
		RunID:                  strings.TrimSpace(req.RunID),
		StepName:               strings.TrimSpace(req.StepName),
		ActionRef:              req.ActionRef,
		Adapter:                req.Adapter,
		OperationKey:           DeriveEffectOperationKey(req.RunID, req.StepName, req.InvocationID, binding.PlanHash),
		RetryClass:             retryClass,
		MaxAttempts:            maxAttempts,
		TriggerOrigin:          origin,
		SupersedesInvocationID: strings.TrimSpace(req.SupersedesInvocationID),
		Binding:                binding,
		Phase:                  EffectIntentPersisted,
		IntentPersisted:        true,
		IntentPersistedAt:      ts,
		Attribution:            AttributionPending,
		ActionCompletion:       CompletionPending,
		PostChangeVerification: VerificationNotRun,
		RecoveryOutcome:        RecoveryNotEvaluated,
		CreatedBy:              strings.TrimSpace(req.Actor),
		CreatedAt:              ts,
		UpdatedAt:              ts,
	}, nil
}

func validateEffectIntentRequest(req *EffectIntentRequest) error {
	if strings.TrimSpace(req.InvocationID) == "" {
		return errors.New("invocation_id is required")
	}
	if strings.TrimSpace(req.RunID) == "" || strings.TrimSpace(req.StepName) == "" {
		return errors.New("run_id and step_name are required")
	}
	if strings.TrimSpace(req.ActionRef.ActionID) == "" || req.ActionRef.Version <= 0 {
		return errors.New("pinned action_id and version > 0 are required")
	}
	return validateTargetEffectBinding(&req.Binding, req.Adapter)
}

func validateTargetEffectBinding(b *TargetEffectBinding, adapter AdapterKind) error {
	if err := validateTargetIdentityFields(b); err != nil {
		return err
	}
	if strings.TrimSpace(b.PlanID) == "" || strings.TrimSpace(b.PlanHash) == "" {
		return errors.New("plan_id and plan_hash are required to bind target mutations")
	}
	if adapter == AdapterKubernetesJob {
		execNS := strings.TrimSpace(b.JobExecutionNamespace)
		if execNS == "" || strings.EqualFold(execNS, strings.TrimSpace(b.TargetNamespace)) {
			return fmt.Errorf("%w: execution=%q target=%q", ErrJobTargetNamespaceCollision, execNS, b.TargetNamespace)
		}
	}
	return nil
}

func validateTargetIdentityFields(b *TargetEffectBinding) error {
	if strings.TrimSpace(b.TargetCluster) == "" || strings.TrimSpace(b.TargetNamespace) == "" ||
		strings.TrimSpace(b.TargetKind) == "" || strings.TrimSpace(b.TargetName) == "" {
		return errors.New("target cluster, namespace, kind, and name are required")
	}
	if strings.TrimSpace(b.ResourceRevision) == "" {
		return errors.New("target resource_revision is required for dispatch-time revalidation")
	}
	return nil
}

// RevalidateTargetBinding checks live target identity, revision, release revision, and plan hash
// at dispatch time or after a human review / timer wait. Any drift blocks execution cleanly.
func RevalidateTargetBinding(
	rec *EffectInvocationRecord,
	live *LiveTargetSnapshot,
	phase string,
	now time.Time,
) (*RevalidationCheck, error) {
	if rec == nil {
		return nil, ErrEffectNotFound
	}
	if !rec.IntentPersisted {
		return nil, ErrIntentNotPersisted
	}
	if live == nil {
		return nil, errors.New("live target snapshot is required for revalidation")
	}
	if phase != "post_wait" {
		phase = "dispatch"
	}

	mismatches := collectTargetMismatches(&rec.Binding, live)
	check := RevalidationCheck{
		Phase:            phase,
		Passed:           len(mismatches) == 0,
		ObservedRevision: live.ResourceRevision,
		ObservedPlanHash: live.PlanHash,
		Mismatches:       mismatches,
		CheckedAt:        now.UTC(),
	}
	rec.Revalidations = append(rec.Revalidations, check)
	rec.UpdatedAt = now.UTC()

	if !check.Passed {
		rec.Phase = EffectConflictStaleTarget
		rec.ActionCompletion = CompletionFailed
		if phase == "post_wait" {
			return &check, fmt.Errorf("%w: %s", ErrApprovalReviewStale, strings.Join(mismatches, "; "))
		}
		return &check, fmt.Errorf("%w: %s", ErrTargetBindingDrift, strings.Join(mismatches, "; "))
	}
	if rec.Phase == EffectIntentPersisted {
		rec.Phase = EffectPreflightRevalidated
	}
	return &check, nil
}

func collectTargetMismatches(b *TargetEffectBinding, live *LiveTargetSnapshot) []string {
	var out []string
	if !targetIdentityMatches(b, live) {
		out = append(out, fmt.Sprintf("target identity mismatch (bound %s/%s %s/%s, live %s/%s %s/%s)",
			b.TargetCluster, b.TargetNamespace, b.TargetKind, b.TargetName,
			live.TargetCluster, live.TargetNamespace, live.TargetKind, live.TargetName))
	}
	if b.TargetUID != "" && live.TargetUID != "" && b.TargetUID != live.TargetUID {
		out = append(out, fmt.Sprintf("target UID changed (%s -> %s)", b.TargetUID, live.TargetUID))
	}
	return append(out, collectRevisionAndPlanMismatches(b, live)...)
}

func targetIdentityMatches(b *TargetEffectBinding, live *LiveTargetSnapshot) bool {
	return strings.EqualFold(b.TargetCluster, live.TargetCluster) &&
		strings.EqualFold(b.TargetNamespace, live.TargetNamespace) &&
		strings.EqualFold(b.TargetKind, live.TargetKind) &&
		b.TargetName == live.TargetName
}

func collectRevisionAndPlanMismatches(b *TargetEffectBinding, live *LiveTargetSnapshot) []string {
	var out []string
	if b.ResourceRevision != live.ResourceRevision {
		out = append(out, fmt.Sprintf("resource revision drifted (bound %s, live %s)", b.ResourceRevision, live.ResourceRevision))
	}
	if b.ReleaseRevision != "" && live.ReleaseRevision != "" && b.ReleaseRevision != live.ReleaseRevision {
		out = append(out, fmt.Sprintf("release revision drifted (bound %s, live %s)", b.ReleaseRevision, live.ReleaseRevision))
	}
	if live.PlanHash != "" && b.PlanHash != live.PlanHash {
		out = append(out, fmt.Sprintf("plan hash mismatch (bound %s, live %s)", b.PlanHash, live.PlanHash))
	}
	return out
}

// DispatchOutcomeInput records what the adapter returned (or failed to return) for one attempt.
type DispatchOutcomeInput struct {
	Outcome             AttemptTransportOutcome
	ProviderAckID       string
	ProviderReceiptHash string
	ErrorClass          string
	ErrorMessage        string
	ActiveExternal      bool
}

// RecordDispatchAttempt persists one attempt reusing the invocation's stable OperationKey.
// Requires durable intent persistence AND rejects blind retries while outcome is uncertain.
func RecordDispatchAttempt(
	rec *EffectInvocationRecord,
	input *DispatchOutcomeInput,
	now time.Time,
) (*EffectAttemptRecord, error) {
	if rec == nil {
		return nil, ErrEffectNotFound
	}
	if input == nil {
		return nil, errors.New("dispatch outcome input is required")
	}
	if !rec.IntentPersisted {
		return nil, ErrIntentNotPersisted
	}
	if err := guardBeforeAttempt(rec); err != nil {
		return nil, err
	}

	attemptNum := safeInt32(len(rec.Attempts) + 1)
	triggerKind := "initial"
	if attemptNum > 1 {
		triggerKind = "transport_retry"
	}
	ts := now.UTC()
	completed := ts
	attempt := EffectAttemptRecord{
		AttemptID:           fmt.Sprintf("%s-att-%d", rec.InvocationID, attemptNum),
		AttemptNumber:       attemptNum,
		OperationKey:        rec.OperationKey,
		TriggerKind:         triggerKind,
		Outcome:             input.Outcome,
		ProviderAckID:       strings.TrimSpace(input.ProviderAckID),
		ProviderReceiptHash: strings.TrimSpace(input.ProviderReceiptHash),
		ErrorClass:          strings.TrimSpace(input.ErrorClass),
		ErrorMessage:        strings.TrimSpace(input.ErrorMessage),
		DispatchedAt:        ts,
		CompletedAt:         &completed,
	}
	rec.Attempts = append(rec.Attempts, attempt)
	rec.ActiveExternalEffect = input.ActiveExternal
	applyAttemptOutcomeState(rec, input)
	rec.UpdatedAt = ts
	return &attempt, nil
}

func guardBeforeAttempt(rec *EffectInvocationRecord) error {
	switch rec.Phase {
	case EffectOutcomeUnknown, EffectReconciling:
		return fmt.Errorf("%w: phase=%s", ErrEffectReconcileRequired, rec.Phase)
	case EffectActionCompleted, EffectConflictStaleTarget, EffectCancelledEffectActive:
		return fmt.Errorf("%w: phase=%s", ErrEffectAlreadyTerminal, rec.Phase)
	case EffectIntentPersisted, EffectPreflightRevalidated, EffectDispatched, EffectFailed:
	}
	if safeInt32(len(rec.Attempts)) >= rec.MaxAttempts {
		return fmt.Errorf("%w: %d/%d attempts used", ErrEffectRetryLimitExceeded, len(rec.Attempts), rec.MaxAttempts)
	}
	return nil
}

func applyAttemptOutcomeState(rec *EffectInvocationRecord, input *DispatchOutcomeInput) {
	switch input.Outcome {
	case TransportAcknowledged:
		rec.Phase = EffectActionCompleted
		rec.ActionCompletion = CompletionCompleted
		rec.Attribution = AttributionConfirmedThisInvocation
		rec.ActiveExternalEffect = false
	case TransportLostResponse:
		rec.Phase = EffectOutcomeUnknown
		rec.ActionCompletion = CompletionOutcomeUnknown
		rec.Attribution = AttributionUncertainPreserved
		rec.ActiveExternalEffect = true
	case TransportRetryableError:
		rec.Phase = EffectFailed
		rec.ActionCompletion = CompletionFailed
	case TransportNonRetryable:
		rec.Phase = EffectFailed
		rec.ActionCompletion = CompletionFailed
	case TransportCancelledActive:
		rec.Phase = EffectCancelledEffectActive
		rec.ActionCompletion = CompletionCancelledActive
		rec.ActiveExternalEffect = true
	}
}

// MarkCrashAfterMutation simulates or records recovery when a worker persisted intent,
// dispatched an external mutation, and crashed before persisting the provider acknowledgement.
// Reloading immediately enters EffectReconciling / OutcomeUnknown rather than re-dispatching.
func MarkCrashAfterMutation(rec *EffectInvocationRecord, now time.Time) error {
	if rec == nil {
		return ErrEffectNotFound
	}
	if !rec.IntentPersisted {
		return ErrIntentNotPersisted
	}
	rec.Phase = EffectReconciling
	rec.ActionCompletion = CompletionOutcomeUnknown
	rec.Attribution = AttributionUncertainPreserved
	rec.ActiveExternalEffect = true
	rec.UpdatedAt = now.UTC()
	return nil
}

// ReconcileUncertainEffect inspects provider receipts AND live target state before retry.
// Explicitly distinguishes a target already at the desired value from causal proof of attribution.
func ReconcileUncertainEffect(
	rec *EffectInvocationRecord,
	probe *EffectReconcileProbe,
	now time.Time,
) (*EffectReconcileDecision, error) {
	if rec == nil {
		return nil, ErrEffectNotFound
	}
	if probe == nil {
		return nil, errors.New("reconcile probe is required")
	}

	decision := classifyReconcileProbe(rec, probe, now.UTC())
	rec.Reconciliations = append(rec.Reconciliations, decision)
	rec.Attribution = decision.Attribution
	rec.Phase = decision.ResultingPhase
	switch decision.ResultingPhase {
	case EffectActionCompleted:
		rec.ActionCompletion = CompletionCompleted
		rec.ActiveExternalEffect = false
	case EffectPreflightRevalidated:
		rec.ActionCompletion = CompletionPending
		rec.ActiveExternalEffect = false
	case EffectOutcomeUnknown:
		rec.ActionCompletion = CompletionOutcomeUnknown
	case EffectIntentPersisted, EffectDispatched, EffectReconciling, EffectFailed, EffectConflictStaleTarget, EffectCancelledEffectActive:
	}
	rec.UpdatedAt = now.UTC()
	return &decision, nil
}

func probeMatchesInvocationKey(operationKey string, probe *EffectReconcileProbe) bool {
	if probe.ProviderReceiptFound && probe.ProviderReceiptOperationKey == operationKey {
		return true
	}
	return probe.TargetOperationKeyMarker != "" && probe.TargetOperationKeyMarker == operationKey
}

func classifyReconcileProbe(rec *EffectInvocationRecord, probe *EffectReconcileProbe, ts time.Time) EffectReconcileDecision {
	attributed := probeMatchesInvocationKey(rec.OperationKey, probe)
	if attributed && probe.TargetAtDesiredValue {
		return EffectReconcileDecision{
			Attribution:               AttributionConfirmedThisInvocation,
			TargetAlreadyDesiredState: true,
			SafeToTransportRetry:      false,
			ResultingPhase:            EffectActionCompleted,
			ProviderReceiptID:         probe.ProviderReceiptID,
			Summary:                   fmt.Sprintf("Matched provider receipt/marker for operation key %s and observed target at desired state.", rec.OperationKey),
			RecordedAt:                ts,
		}
	}
	if probe.TargetAtDesiredValue {
		return EffectReconcileDecision{
			Attribution:               AttributionDesiredStateUnattributed,
			TargetAlreadyDesiredState: true,
			SafeToTransportRetry:      false,
			ResultingPhase:            EffectOutcomeUnknown,
			Summary:                   "Target is already at the desired value, but no provider receipt or operation-key marker proves this invocation caused it; uncertainty preserved.",
			RecordedAt:                ts,
		}
	}
	if probe.ProviderConfirmedNotApplied {
		return EffectReconcileDecision{
			Attribution:               AttributionConfirmedNotApplied,
			TargetAlreadyDesiredState: false,
			SafeToTransportRetry:      true,
			ResultingPhase:            EffectPreflightRevalidated,
			Summary:                   fmt.Sprintf("Provider confirmed operation key %s was not applied and target remains unchanged; safe to transport-retry with the same operation key.", rec.OperationKey),
			RecordedAt:                ts,
		}
	}
	return EffectReconcileDecision{
		Attribution:               AttributionUncertainPreserved,
		TargetAlreadyDesiredState: false,
		SafeToTransportRetry:      false,
		ResultingPhase:            EffectOutcomeUnknown,
		Summary:                   "Adapter cannot establish causal attribution or confirm non-application; preserving outcome_unknown and blocking blind retry.",
		RecordedAt:                ts,
	}
}

// ClassifyEffectRetry classifies whether a transport retry is permitted under #244 semantics
// versus requiring reconciliation or a new user-requested execution with a new operation key.
func ClassifyEffectRetry(rec *EffectInvocationRecord) EffectRetryClassification {
	if rec == nil {
		return EffectRetryClassification{
			Allowed: false, NextTriggerKind: "blocked", Reason: "effect invocation not found", RetryBoundaryNotice: EffectRetryDistinctionNotice,
		}
	}
	used := safeInt32(len(rec.Attempts))
	remaining := rec.MaxAttempts - used
	if remaining < 0 {
		remaining = 0
	}
	if rec.Phase == EffectOutcomeUnknown || rec.Phase == EffectReconciling {
		return EffectRetryClassification{
			Allowed: false, NextTriggerKind: "blocked", ReusesOperationKey: false, RemainingAttempts: remaining,
			Reason:              "Outcome is unknown/reconciling; inspect provider receipts and live target state before retrying.",
			RetryBoundaryNotice: EffectRetryDistinctionNotice,
		}
	}
	if rec.Phase == EffectConflictStaleTarget {
		return EffectRetryClassification{
			Allowed: false, NextTriggerKind: "new_user_execution_required", ReusesOperationKey: false, RemainingAttempts: 0,
			Reason:              "Target binding or review drifted; refresh preflight/plan and start a new user-requested execution with a new operation key.",
			RetryBoundaryNotice: EffectRetryDistinctionNotice,
		}
	}
	if rec.RetryClass == RetryNever || remaining == 0 {
		return EffectRetryClassification{
			Allowed: false, NextTriggerKind: "new_user_execution_required", ReusesOperationKey: false, RemainingAttempts: remaining,
			Reason:              "Retry policy forbids automatic transport retries or attempt limit reached; a new user-requested execution requires a fresh invocation and operation key.",
			RetryBoundaryNotice: EffectRetryDistinctionNotice,
		}
	}
	if len(rec.Attempts) > 0 && rec.Attempts[len(rec.Attempts)-1].Outcome == TransportNonRetryable {
		return EffectRetryClassification{
			Allowed: false, NextTriggerKind: "new_user_execution_required", ReusesOperationKey: false, RemainingAttempts: remaining,
			Reason:              "Last attempt failed with a non-retryable error class; resolve root cause and start a new user-requested execution.",
			RetryBoundaryNotice: EffectRetryDistinctionNotice,
		}
	}
	return EffectRetryClassification{
		Allowed: true, NextTriggerKind: "transport_retry", ReusesOperationKey: true, RemainingAttempts: remaining,
		Reason:              fmt.Sprintf("Eligible for transport retry reusing operation key %s (%d attempt(s) remaining).", rec.OperationKey, remaining),
		RetryBoundaryNotice: EffectRetryDistinctionNotice,
	}
}

// CancelEffectInvocation stops further scheduling and explicitly preserves whether an
// external effect is still active (never claiming cancellation rolled back an external mutation).
func CancelEffectInvocation(rec *EffectInvocationRecord, reason string, now time.Time) error {
	if rec == nil {
		return ErrEffectNotFound
	}
	rec.CancellationNote = strings.TrimSpace(reason)
	if rec.ActiveExternalEffect || rec.Phase == EffectDispatched || rec.Phase == EffectReconciling || rec.Phase == EffectOutcomeUnknown {
		rec.Phase = EffectCancelledEffectActive
		rec.ActionCompletion = CompletionCancelledActive
		rec.ActiveExternalEffect = true
	} else {
		rec.Phase = EffectFailed
		rec.ActionCompletion = CompletionFailed
	}
	rec.UpdatedAt = now.UTC()
	return nil
}

// RecordVerificationAndRecovery updates post-change verification and incident recovery
// strictly separately from action completion.
func RecordVerificationAndRecovery(
	rec *EffectInvocationRecord,
	verifyState PostVerificationState,
	verifySummary string,
	recoveryState RecoveryOutcomeState,
	recoverySummary string,
	now time.Time,
) error {
	if rec == nil {
		return ErrEffectNotFound
	}
	rec.PostChangeVerification = verifyState
	rec.VerificationSummary = strings.TrimSpace(verifySummary)
	rec.RecoveryOutcome = recoveryState
	rec.RecoverySummary = strings.TrimSpace(recoverySummary)
	rec.UpdatedAt = now.UTC()
	return nil
}

// CreateCompensationInvocation creates a SEPARATE target-bound compensation action invocation
// with its own InvocationID, OperationKey, intent persistence, and receipt.
func CreateCompensationInvocation(
	original *EffectInvocationRecord,
	compInvocationID string,
	compAction PinnedActionRef,
	compBinding *TargetEffectBinding,
	actor string,
	now time.Time,
) (*EffectInvocationRecord, error) {
	if original == nil {
		return nil, ErrEffectNotFound
	}
	if compBinding == nil {
		return nil, errors.New("compensation target binding is required")
	}
	comp, err := PersistEffectIntent(&EffectIntentRequest{
		InvocationID:  compInvocationID,
		Namespace:     original.Namespace,
		Project:       original.Project,
		RunID:         original.RunID,
		StepName:      original.StepName + "-compensate",
		ActionRef:     compAction,
		Adapter:       original.Adapter,
		RetryClass:    RetryTransientOnly,
		MaxAttempts:   original.MaxAttempts,
		TriggerOrigin: "compensation",
		Binding:       *compBinding,
		Actor:         actor,
	}, now)
	if err != nil {
		return nil, err
	}
	comp.CompensatesInvocationID = original.InvocationID
	original.CompensationReceiptID = comp.InvocationID
	original.UpdatedAt = now.UTC()
	return comp, nil
}
