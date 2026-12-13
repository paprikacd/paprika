package workflows

import (
	"errors"
	"time"
)

// Durable workflow run honesty and boundary notices.
const (
	WorkflowRunSchemaVersion      = 1
	RunVersionPinNotice           = "Pinned workflow, action, agent/model, and implementation versions remain immutable for this run; newer drafts do not alter historical runs."
	RunReplayBoundaryNotice       = "History replay resumes strictly from persisted decisions and completed step results and never reissues tool, model, or external-effect calls."
	RunCancellationBoundaryNotice = "Cancellation stops new scheduling and records in-flight operations and uncertain outcomes separately from rollback or compensation."
)

// Sentinel errors returned by the durable workflow run engine.
var (
	ErrRunNotFound          = errors.New("workflow run not found")
	ErrStaleWorkerFence     = errors.New("stale worker fence epoch")
	ErrResumeTokenConsumed  = errors.New("resume token already consumed")
	ErrResumeTokenInvalid   = errors.New("resume token does not match active wait")
	ErrWaitNotFound         = errors.New("workflow wait not found")
	ErrWaitNotActive        = errors.New("workflow wait is no longer active")
	ErrResourceConcurrency  = errors.New("resource concurrency conflict")
	ErrRunAlreadyTerminal   = errors.New("workflow run is already in a terminal state")
	ErrStepNotFound         = errors.New("workflow step not found")
	ErrAttemptNotFound      = errors.New("workflow attempt not found")
	ErrDuplicateLogicalStep = errors.New("duplicate workflow step definition")
)

// RunPhase represents the authoritative durable scheduling phase of a workflow run.
type RunPhase string

const (
	RunPending   RunPhase = "pending"
	RunRunning   RunPhase = "running"
	RunWaiting   RunPhase = "waiting"
	RunPaused    RunPhase = "paused"
	RunSucceeded RunPhase = "succeeded"
	RunFailed    RunPhase = "failed"
	RunCancelled RunPhase = "cancelled"
)

// BranchOutcome preserves explicit three-valued logic so unknown never collapses to false.
type BranchOutcome string

const (
	BranchTrue    BranchOutcome = "true"
	BranchFalse   BranchOutcome = "false"
	BranchUnknown BranchOutcome = "unknown"
)

// Trigger policy enums.
type (
	IncidentCoalescingPolicy  string
	ResourceConcurrencyPolicy string
)

const (
	CoalesceOpen      IncidentCoalescingPolicy = "coalesce_open"
	CoalesceNone      IncidentCoalescingPolicy = "allow_parallel"
	CoalesceSupersede IncidentCoalescingPolicy = "supersede_waiting"

	ConcurrencyForbidOverlap ResourceConcurrencyPolicy = "forbid_overlap"
	ConcurrencyQueue         ResourceConcurrencyPolicy = "queue"
	ConcurrencyAllow         ResourceConcurrencyPolicy = "allow_concurrent"
)

// WaitKind and WaitStatus classify resumable workflow waits.
type (
	WaitKind   string
	WaitStatus string
)

const (
	WaitTimer         WaitKind = "timer"
	WaitExternalEvent WaitKind = "external_event"
	WaitHumanReview   WaitKind = "human_review"

	WaitActive    WaitStatus = "waiting"
	WaitResumed   WaitStatus = "resumed"
	WaitExpired   WaitStatus = "expired"
	WaitCancelled WaitStatus = "cancelled"
)

// StepStatus and AttemptStatus track granular execution progress.
type (
	StepExecStatus string
	AttemptStatus  string
)

const (
	StepExecPending   StepExecStatus = "pending"
	StepExecRunning   StepExecStatus = "running"
	StepExecWaiting   StepExecStatus = "waiting"
	StepExecCompleted StepExecStatus = "completed"
	StepExecFailed    StepExecStatus = "failed"
	StepExecSkipped   StepExecStatus = "skipped"
	StepExecCancelled StepExecStatus = "cancelled"
	StepExecUncertain StepExecStatus = "uncertain"

	AttemptRunning   AttemptStatus = "running"
	AttemptSucceeded AttemptStatus = "succeeded"
	AttemptFailed    AttemptStatus = "failed"
	AttemptFenced    AttemptStatus = "fenced_stale"
	AttemptCancelled AttemptStatus = "cancelled"
	AttemptUncertain AttemptStatus = "uncertain"
)

// PinnedWorkflowVersion pins the immutable workflow definition identity for a run.
type PinnedWorkflowVersion struct {
	WorkflowID string `json:"workflowId"`
	Version    int32  `json:"version"`
	Digest     string `json:"digest"`
	Title      string `json:"title,omitempty"`
}

// PinnedActionRef pins a #263 immutable published action version and implementation identity.
type PinnedActionRef struct {
	ActionID               string `json:"actionId"`
	Version                int32  `json:"version"`
	Digest                 string `json:"digest"`
	ImplementationIdentity string `json:"implementationIdentity"`
	EffectType             string `json:"effectType,omitempty"`
}

// PinnedAgentConfig pins model, prompt, and tool policy versions for deterministic auditability.
type PinnedAgentConfig struct {
	AgentID           string `json:"agentId"`
	ModelID           string `json:"modelId"`
	PromptDigest      string `json:"promptDigest"`
	ToolPolicyVersion string `json:"toolPolicyVersion"`
	MaxCalls          int    `json:"maxCalls"`
}

// TriggerPolicy declares deduplication, incident coalescing, and resource concurrency rules.
type TriggerPolicy struct {
	IncidentCoalescing  IncidentCoalescingPolicy  `json:"incidentCoalescing"`
	ResourceConcurrency ResourceConcurrencyPolicy `json:"resourceConcurrency"`
	ResourceLockKey     string                    `json:"resourceLockKey,omitempty"`
}

// TriggerDelivery identifies one source trigger event delivered to the workflow scheduler.
type TriggerDelivery struct {
	SourceEventID string    `json:"sourceEventId"`
	TriggerID     string    `json:"triggerId"`
	IncidentID    string    `json:"incidentId,omitempty"`
	ResourceKey   string    `json:"resourceKey,omitempty"`
	Actor         string    `json:"actor,omitempty"`
	ReceivedAt    time.Time `json:"receivedAt"`
}

// WorkflowStepDef declares a step in the pinned workflow graph for a run.
type WorkflowStepDef struct {
	Name             string   `json:"name"`
	Kind             string   `json:"kind"` // "action" | "agent" | "condition" | "fan_in" | "wait"
	ActionID         string   `json:"actionId,omitempty"`
	DependsOn        []string `json:"dependsOn,omitempty"`
	OptionalDepends  []string `json:"optionalDepends,omitempty"`
	BranchCondition  string   `json:"branchCondition,omitempty"` // step name whose ConditionDecision guards this step
	RequiredOutcome  string   `json:"requiredOutcome,omitempty"` // "true" | "false" | "unknown"
	HasExternalSide  bool     `json:"hasExternalSide,omitempty"`
	RequiresApproval bool     `json:"requiresApproval,omitempty"`
}

// WorkerLease tracks authoritative controller ownership and monotonic fencing.
type WorkerLease struct {
	FenceEpoch int64     `json:"fenceEpoch"`
	WorkerID   string    `json:"workerId"`
	AcquiredAt time.Time `json:"acquiredAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

// StepAttempt records one concrete execution attempt separate from invocation and logical effect.
type StepAttempt struct {
	AttemptID       string        `json:"attemptId"`
	AttemptNumber   int32         `json:"attemptNumber"`
	InvocationID    string        `json:"invocationId"`
	LogicalEffectID string        `json:"logicalEffectId"`
	WorkerID        string        `json:"workerId"`
	FenceEpoch      int64         `json:"fenceEpoch"`
	Status          AttemptStatus `json:"status"`
	StartedAt       time.Time     `json:"startedAt"`
	CompletedAt     *time.Time    `json:"completedAt,omitempty"`
	ResultJSON      string        `json:"resultJson,omitempty"`
	ErrorMessage    string        `json:"errorMessage,omitempty"`
	EffectUncertain bool          `json:"effectUncertain,omitempty"`
}

// StepInvocationState holds durable execution state for one workflow step invocation.
type StepInvocationState struct {
	StepName        string         `json:"stepName"`
	Kind            string         `json:"kind"`
	ActionID        string         `json:"actionId,omitempty"`
	InvocationID    string         `json:"invocationId"`
	LogicalEffectID string         `json:"logicalEffectId"`
	Status          StepExecStatus `json:"status"`
	Attempts        []StepAttempt  `json:"attempts,omitempty"`
	CompletedResult string         `json:"completedResult,omitempty"`
	CompletedByAtt  string         `json:"completedByAttemptId,omitempty"`
	HasExternalSide bool           `json:"hasExternalSide,omitempty"`
	UpdatedAt       time.Time      `json:"updatedAt"`
}

// ConditionDecision persists explicit three-valued branch outcomes.
type ConditionDecision struct {
	StepName      string        `json:"stepName"`
	InvocationID  string        `json:"invocationId"`
	Expression    string        `json:"expression"`
	Outcome       BranchOutcome `json:"outcome"`
	EvaluatedPath string        `json:"evaluatedPath"`
	MissingInputs []string      `json:"missingInputs,omitempty"`
	DecidedAt     time.Time     `json:"decidedAt"`
	AttemptID     string        `json:"attemptId,omitempty"`
}

// FanInState tracks required vs optional upstream completion for parallel merges.
type FanInState struct {
	StepName          string            `json:"stepName"`
	RequiredInputs    []string          `json:"requiredInputs,omitempty"`
	OptionalInputs    []string          `json:"optionalInputs,omitempty"`
	CompletedRequired map[string]string `json:"completedRequired,omitempty"`
	CompletedOptional map[string]string `json:"completedOptional,omitempty"`
	FailedRequired    []string          `json:"failedRequired,omitempty"`
	FailedOptional    []string          `json:"failedOptional,omitempty"`
	Satisfied         bool              `json:"satisfied"`
	BlockedReason     string            `json:"blockedReason,omitempty"`
	UpdatedAt         time.Time         `json:"updatedAt"`
}

// WaitRecord persists a durable resumable wait (timer, external event, or human review).
type WaitRecord struct {
	WaitID             string     `json:"waitId"`
	StepName           string     `json:"stepName"`
	InvocationID       string     `json:"invocationId"`
	Kind               WaitKind   `json:"kind"`
	Status             WaitStatus `json:"status"`
	ResumeToken        string     `json:"resumeToken"`
	TimerDeadline      *time.Time `json:"timerDeadline,omitempty"`
	CorrelationKey     string     `json:"correlationKey,omitempty"`
	PayloadJSON        string     `json:"payloadJson,omitempty"`
	OpenedAt           time.Time  `json:"openedAt"`
	ConsumedAt         *time.Time `json:"consumedAt,omitempty"`
	ConsumedBy         string     `json:"consumedBy,omitempty"`
	ResolutionJSON     string     `json:"resolutionJson,omitempty"`
	DecisionReceiptRef string     `json:"decisionReceiptRef,omitempty"`
}

// UncertainOutcome records an in-flight external operation whose outcome could not be confirmed
// at cancellation time, explicitly separated from rollback/compensation.
type UncertainOutcome struct {
	StepName               string `json:"stepName"`
	InvocationID           string `json:"invocationId"`
	AttemptID              string `json:"attemptId"`
	LogicalEffectID        string `json:"logicalEffectId"`
	ReconciliationRequired bool   `json:"reconciliationRequired"`
	Reason                 string `json:"reason"`
}

// CancellationRecord preserves cancellation facts separately from rollback/compensation.
type CancellationRecord struct {
	CancelledAt            time.Time          `json:"cancelledAt"`
	CancelledBy            string             `json:"cancelledBy"`
	Reason                 string             `json:"reason"`
	InFlightSteps          []string           `json:"inFlightSteps,omitempty"`
	UncertainOutcomes      []UncertainOutcome `json:"uncertainOutcomes,omitempty"`
	RollbackCompensation   string             `json:"rollbackCompensation"` // "not_started" | "not_requested"
	RollbackBoundaryNotice string             `json:"rollbackBoundaryNotice"`
}

// RunJournalProjectionEntry stores the deterministic transition events projected into #246's journal
// so partial writes between scheduling state and journal storage can be reconciled cleanly.
type RunJournalProjectionEntry struct {
	EventID        string    `json:"eventId"`
	OccurredAt     time.Time `json:"occurredAt"`
	Operation      string    `json:"operation"`
	Title          string    `json:"title"`
	Status         string    `json:"status"`
	Detail         string    `json:"detail,omitempty"`
	Actor          string    `json:"actor,omitempty"`
	AttemptID      string    `json:"attemptId,omitempty"`
	CausalParentID string    `json:"causalParentId,omitempty"`
	Projected      bool      `json:"projected"`
}

// WorkflowRun is the durable authoritative scheduling state for one workflow execution.
type WorkflowRun struct {
	SchemaVersion      int                         `json:"schemaVersion"`
	RunID              string                      `json:"runId"`
	Namespace          string                      `json:"namespace"`
	Project            string                      `json:"project"`
	Application        string                      `json:"application"`
	ScopeLabel         string                      `json:"scopeLabel"`
	StateVersion       int64                       `json:"stateVersion"`
	Phase              RunPhase                    `json:"phase"`
	Paused             bool                        `json:"paused"`
	PauseReason        string                      `json:"pauseReason,omitempty"`
	PausedBy           string                      `json:"pausedBy,omitempty"`
	PausedAt           *time.Time                  `json:"pausedAt,omitempty"`
	PinnedWorkflow     PinnedWorkflowVersion       `json:"pinnedWorkflow"`
	PinnedActions      []PinnedActionRef           `json:"pinnedActions,omitempty"`
	PinnedAgent        *PinnedAgentConfig          `json:"pinnedAgent,omitempty"`
	TriggerPolicy      TriggerPolicy               `json:"triggerPolicy"`
	Trigger            TriggerDelivery             `json:"trigger"`
	CoalescedTriggers  []TriggerDelivery           `json:"coalescedTriggers,omitempty"`
	Lease              WorkerLease                 `json:"lease"`
	Steps              []WorkflowStepDef           `json:"steps"`
	Invocations        []StepInvocationState       `json:"invocations"`
	Conditions         []ConditionDecision         `json:"conditions,omitempty"`
	FanIns             []FanInState                `json:"fanIns,omitempty"`
	Waits              []WaitRecord                `json:"waits,omitempty"`
	ConsumedTokens     map[string]time.Time        `json:"consumedTokens,omitempty"`
	Cancellation       *CancellationRecord         `json:"cancellation,omitempty"`
	PendingProjections []RunJournalProjectionEntry `json:"pendingProjections,omitempty"`
	LastCausalEventID  string                      `json:"lastCausalEventId,omitempty"`
	CreatedAt          time.Time                   `json:"createdAt"`
	UpdatedAt          time.Time                   `json:"updatedAt"`
}

// SubmitTriggerRequest creates or deduplicates/coalesces a durable workflow run.
type SubmitTriggerRequest struct {
	Namespace      string
	Project        string
	Application    string
	ScopeLabel     string
	PinnedWorkflow PinnedWorkflowVersion
	PinnedActions  []PinnedActionRef
	PinnedAgent    *PinnedAgentConfig
	TriggerPolicy  TriggerPolicy
	Trigger        TriggerDelivery
	Steps          []WorkflowStepDef
	WorkerID       string
	LeaseTTL       time.Duration
}

// SubmitTriggerResult reports whether a new run started or an existing run was deduplicated/coalesced.
type SubmitTriggerResult struct {
	Run          *WorkflowRun
	Deduplicated bool
	Coalesced    bool
	Reason       string
}

// ReplayPlan describes what history replay sees without reissuing completed calls.
type ReplayPlan struct {
	RunID                 string
	Phase                 RunPhase
	AlreadyCompletedSteps []string
	WaitingSteps          []string
	NextSchedulableSteps  []string
	SkippedBranchSteps    []string
	ReissuedCallCount     int
	ReplayBoundaryNotice  string
}
