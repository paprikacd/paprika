package workflows

import (
	"errors"
	"time"

	"github.com/benebsworth/paprika/internal/engine"
)

// Target-bound effect dispatch and uncertain reconciliation boundary notices (#267).
const (
	EffectDispatchSchemaVersion      = 1
	EffectPreflightPlannerNotice     = "Non-mutating preflight reuses #242 target-aware planning; legacy ApplyBundle DryRun is never treated as a guaranteed read-only planner."
	EffectAttributionBoundaryNotice  = "A target already at the desired value is distinguished from proof that this invocation caused it. Without a matching provider receipt or causal token, uncertainty is preserved."
	EffectRetryDistinctionNotice     = "Transport retries reuse the invocation's operation key after reconciliation confirms non-application; a new user-requested execution always creates a fresh invocation and operation key (#244)."
	EffectCompensationBoundaryNotice = "Action completion, post-change verification, and incident recovery (recovered / not_recovered / inconclusive) are tracked separately. Compensation is a distinct action with its own operation key and receipt."
	EffectNamespaceIsolationNotice   = "Kubernetes Job execution namespace is strictly isolated from the mutated target namespace."
)

// Sentinel errors returned by target-bound effect dispatch and reconciliation.
var (
	ErrEffectNotFound              = errors.New("effect invocation not found")
	ErrIntentNotPersisted          = errors.New("effect intent must be persisted before dispatch")
	ErrTargetBindingDrift          = errors.New("target binding drifted since plan or review")
	ErrApprovalReviewStale         = errors.New("approval review is stale relative to live target state")
	ErrEffectReconcileRequired     = errors.New("uncertain effect must be reconciled before retrying")
	ErrEffectRetryNotPermitted     = errors.New("effect failure class or policy does not allow transport retry")
	ErrEffectRetryLimitExceeded    = errors.New("effect retry attempt limit exceeded")
	ErrJobTargetNamespaceCollision = errors.New("job execution namespace must remain isolated from target namespace")
	ErrEffectAlreadyTerminal       = errors.New("effect invocation is already terminal")
)

// EffectPhase tracks the lifecycle of one target-bound effect invocation.
type EffectPhase string

const (
	EffectIntentPersisted       EffectPhase = "intent_persisted"
	EffectPreflightRevalidated  EffectPhase = "preflight_revalidated"
	EffectDispatched            EffectPhase = "dispatched"
	EffectReconciling           EffectPhase = "reconciling"
	EffectOutcomeUnknown        EffectPhase = "outcome_unknown"
	EffectActionCompleted       EffectPhase = "action_completed"
	EffectFailed                EffectPhase = "failed"
	EffectConflictStaleTarget   EffectPhase = "conflict_stale_target"
	EffectCancelledEffectActive EffectPhase = "cancelled_effect_active"
)

// CausalAttribution distinguishes observed desired state from causal proof of attribution.
type CausalAttribution string

const (
	AttributionPending                  CausalAttribution = "pending"
	AttributionConfirmedThisInvocation  CausalAttribution = "attributed_to_this_invocation"
	AttributionDesiredStateUnattributed CausalAttribution = "desired_state_unattributed"
	AttributionConfirmedNotApplied      CausalAttribution = "confirmed_not_applied"
	AttributionUncertainPreserved       CausalAttribution = "uncertain_preserved"
)

// ExecutionPolicyClass defines how the product runtime gates a mutating action.
type ExecutionPolicyClass string

const (
	PolicyAutomaticBounded  ExecutionPolicyClass = "automatic_bounded"
	PolicyRequireApproval   ExecutionPolicyClass = "require_approval"
	PolicyPreflightRequired ExecutionPolicyClass = "preflight_required"
)

// Independent completion, verification, and recovery state axes.
type (
	ActionCompletionState string
	PostVerificationState string
	RecoveryOutcomeState  string
)

const (
	CompletionPending         ActionCompletionState = "pending"
	CompletionCompleted       ActionCompletionState = "completed"
	CompletionFailed          ActionCompletionState = "failed"
	CompletionOutcomeUnknown  ActionCompletionState = "outcome_unknown"
	CompletionCancelledActive ActionCompletionState = "cancelled_active"

	VerificationNotRun       PostVerificationState = "not_run"
	VerificationPassed       PostVerificationState = "passed"
	VerificationFailed       PostVerificationState = "failed"
	VerificationInconclusive PostVerificationState = "inconclusive"

	RecoveryNotEvaluated RecoveryOutcomeState = "not_evaluated"
	RecoveryRecovered    RecoveryOutcomeState = "recovered"
	RecoveryNotRecovered RecoveryOutcomeState = "not_recovered"
	RecoveryInconclusive RecoveryOutcomeState = "inconclusive"
)

// AttemptTransportOutcome classifies what happened during one concrete adapter dispatch attempt.
type AttemptTransportOutcome string

const (
	TransportAcknowledged    AttemptTransportOutcome = "acknowledged"
	TransportLostResponse    AttemptTransportOutcome = "lost_response"
	TransportRetryableError  AttemptTransportOutcome = "retryable_error"
	TransportNonRetryable    AttemptTransportOutcome = "non_retryable_error"
	TransportCancelledActive AttemptTransportOutcome = "cancelled_active"
)

// TargetEffectBinding binds execution to exact target identity, revision, plan hash, policy,
// #241 rollback binding, and isolated Job execution namespace.
type TargetEffectBinding struct {
	TargetCluster         string                  `json:"targetCluster"`
	TargetNamespace       string                  `json:"targetNamespace"`
	TargetKind            string                  `json:"targetKind"`
	TargetName            string                  `json:"targetName"`
	TargetUID             string                  `json:"targetUid,omitempty"`
	ResourceRevision      string                  `json:"resourceRevision"`
	ReleaseName           string                  `json:"releaseName,omitempty"`
	ReleaseRevision       string                  `json:"releaseRevision,omitempty"`
	PlanID                string                  `json:"planId"`
	PlanVersion           string                  `json:"planVersion"`
	PlanHash              string                  `json:"planHash"`
	ExecutionPolicy       ExecutionPolicyClass    `json:"executionPolicy"`
	JobExecutionNamespace string                  `json:"jobExecutionNamespace,omitempty"`
	RollbackBinding       *engine.RollbackBinding `json:"rollbackBinding,omitempty"`
	PreflightEvidenceHash string                  `json:"preflightEvidenceHash,omitempty"`
	PreflightPointInTime  string                  `json:"preflightPointInTime,omitempty"`
	PreflightRevalidation string                  `json:"preflightRevalidation,omitempty"`
	LegacyDryRunForbidden bool                    `json:"legacyDryRunForbidden"`
	ApprovalTokenID       string                  `json:"approvalTokenId,omitempty"`
	ApprovedAt            *time.Time              `json:"approvedAt,omitempty"`
}

// LiveTargetSnapshot captures freshly observed live target state for dispatch/post-wait revalidation.
type LiveTargetSnapshot struct {
	TargetCluster    string    `json:"targetCluster"`
	TargetNamespace  string    `json:"targetNamespace"`
	TargetKind       string    `json:"targetKind"`
	TargetName       string    `json:"targetName"`
	TargetUID        string    `json:"targetUid,omitempty"`
	ResourceRevision string    `json:"resourceRevision"`
	ReleaseName      string    `json:"releaseName,omitempty"`
	ReleaseRevision  string    `json:"releaseRevision,omitempty"`
	PlanHash         string    `json:"planHash,omitempty"`
	ObservedAt       time.Time `json:"observedAt"`
}

// RevalidationCheck records one dispatch-time or post-wait target binding check.
type RevalidationCheck struct {
	Phase            string    `json:"phase"` // "dispatch" | "post_wait"
	Passed           bool      `json:"passed"`
	ObservedRevision string    `json:"observedRevision"`
	ObservedPlanHash string    `json:"observedPlanHash,omitempty"`
	Mismatches       []string  `json:"mismatches,omitempty"`
	CheckedAt        time.Time `json:"checkedAt"`
}

// EffectAttemptRecord captures one transport attempt under the invocation's stable OperationKey.
type EffectAttemptRecord struct {
	AttemptID           string                  `json:"attemptId"`
	AttemptNumber       int32                   `json:"attemptNumber"`
	OperationKey        string                  `json:"operationKey"`
	TriggerKind         string                  `json:"triggerKind"` // "initial" | "transport_retry"
	Outcome             AttemptTransportOutcome `json:"outcome"`
	ProviderAckID       string                  `json:"providerAckId,omitempty"`
	ProviderReceiptHash string                  `json:"providerReceiptHash,omitempty"`
	ErrorClass          string                  `json:"errorClass,omitempty"`
	ErrorMessage        string                  `json:"errorMessage,omitempty"`
	DispatchedAt        time.Time               `json:"dispatchedAt"`
	CompletedAt         *time.Time              `json:"completedAt,omitempty"`
}

// EffectReconcileProbe supplies adapter receipt lookup and live target observation for reconciliation.
type EffectReconcileProbe struct {
	ProviderReceiptFound        bool      `json:"providerReceiptFound"`
	ProviderReceiptID           string    `json:"providerReceiptId,omitempty"`
	ProviderReceiptOperationKey string    `json:"providerReceiptOperationKey,omitempty"`
	ProviderConfirmedNotApplied bool      `json:"providerConfirmedNotApplied"`
	TargetAtDesiredValue        bool      `json:"targetAtDesiredValue"`
	TargetObservedRevision      string    `json:"targetObservedRevision,omitempty"`
	TargetOperationKeyMarker    string    `json:"targetOperationKeyMarker,omitempty"`
	AdapterNote                 string    `json:"adapterNote,omitempty"`
	ProbedAt                    time.Time `json:"probedAt"`
}

// EffectReconcileDecision records the explicit outcome of reconciling an uncertain effect.
type EffectReconcileDecision struct {
	Attribution               CausalAttribution `json:"attribution"`
	TargetAlreadyDesiredState bool              `json:"targetAlreadyDesiredState"`
	SafeToTransportRetry      bool              `json:"safeToTransportRetry"`
	ResultingPhase            EffectPhase       `json:"resultingPhase"`
	ProviderReceiptID         string            `json:"providerReceiptId,omitempty"`
	Summary                   string            `json:"summary"`
	RecordedAt                time.Time         `json:"recordedAt"`
}

// EffectRetryClassification describes retry eligibility under #244 semantics.
type EffectRetryClassification struct {
	Allowed             bool   `json:"allowed"`
	NextTriggerKind     string `json:"nextTriggerKind"` // "transport_retry" | "new_user_execution_required" | "blocked"
	ReusesOperationKey  bool   `json:"reusesOperationKey"`
	RemainingAttempts   int32  `json:"remainingAttempts"`
	Reason              string `json:"reason"`
	RetryBoundaryNotice string `json:"retryBoundaryNotice"`
}

// EffectInvocationRecord is the durable record of one target-bound effect invocation,
// separating intent, dispatch attempts, receipts, observed state, verification, and recovery.
type EffectInvocationRecord struct {
	SchemaVersion           int                       `json:"schemaVersion"`
	InvocationID            string                    `json:"invocationId"`
	Namespace               string                    `json:"namespace"`
	Project                 string                    `json:"project"`
	RunID                   string                    `json:"runId"`
	StepName                string                    `json:"stepName"`
	ActionRef               PinnedActionRef           `json:"actionRef"`
	Adapter                 AdapterKind               `json:"adapter"`
	OperationKey            string                    `json:"operationKey"`
	RetryClass              RetryClass                `json:"retryClass"`
	MaxAttempts             int32                     `json:"maxAttempts"`
	TriggerOrigin           string                    `json:"triggerOrigin"` // "workflow_step" | "user_new_execution" | "compensation"
	SupersedesInvocationID  string                    `json:"supersedesInvocationId,omitempty"`
	CompensatesInvocationID string                    `json:"compensatesInvocationId,omitempty"`
	CompensationReceiptID   string                    `json:"compensationReceiptId,omitempty"`
	Binding                 TargetEffectBinding       `json:"binding"`
	Phase                   EffectPhase               `json:"phase"`
	IntentPersisted         bool                      `json:"intentPersisted"`
	IntentPersistedAt       time.Time                 `json:"intentPersistedAt"`
	Revalidations           []RevalidationCheck       `json:"revalidations,omitempty"`
	Attempts                []EffectAttemptRecord     `json:"attempts,omitempty"`
	Reconciliations         []EffectReconcileDecision `json:"reconciliations,omitempty"`
	Attribution             CausalAttribution         `json:"attribution"`
	ActionCompletion        ActionCompletionState     `json:"actionCompletion"`
	PostChangeVerification  PostVerificationState     `json:"postChangeVerification"`
	VerificationSummary     string                    `json:"verificationSummary,omitempty"`
	RecoveryOutcome         RecoveryOutcomeState      `json:"recoveryOutcome"`
	RecoverySummary         string                    `json:"recoverySummary,omitempty"`
	ActiveExternalEffect    bool                      `json:"activeExternalEffect"`
	CancellationNote        string                    `json:"cancellationNote,omitempty"`
	CreatedBy               string                    `json:"createdBy,omitempty"`
	CreatedAt               time.Time                 `json:"createdAt"`
	UpdatedAt               time.Time                 `json:"updatedAt"`
}

// EffectSafetyScenarioReport captures deterministic verification of one #267 fault scenario.
type EffectSafetyScenarioReport struct {
	Scenario          string                  `json:"scenario"`
	PassedInvariants  bool                    `json:"passedInvariants"`
	Summary           string                  `json:"summary"`
	Assertions        []string                `json:"assertions"`
	Invocation        EffectInvocationRecord  `json:"invocation"`
	Compensation      *EffectInvocationRecord `json:"compensation,omitempty"`
	NamespaceIsolated bool                    `json:"namespaceIsolated"`
}
