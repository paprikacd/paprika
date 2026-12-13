package workflows

import (
	"errors"
	"time"
)

// Bounded agent task notices and invariants.
const (
	AgentTaskSchemaVersion     = 1
	AgentAllowlistBoundaryNote = "Allowed action versions, evidence scope, and budgets are enforced server-side on every dispatch; tool outputs and external documents cannot expand the action set."
	AgentEvidenceHonestyNote   = "Failed, unavailable, partial, and stale sources are preserved verbatim. Empty findings with incomplete collection are reported as inconclusive, never 'All clear'."
	AgentFixtureSafetyNotice   = "Bounded agent fixture evaluation stubs all side effects and cannot dispatch live mutations."
)

// Sentinel errors enforced server-side during bounded agent execution.
var (
	ErrActionNotAllowed     = errors.New("action is not in pinned agent allowlist")
	ErrScopeViolation       = errors.New("target falls outside pinned agent evidence scope")
	ErrUnauthorizedDispatch = errors.New("caller not authorized for bounded agent dispatch")
	ErrBudgetExhausted      = errors.New("agent task budget exhausted")
	ErrAgentTaskCancelled   = errors.New("agent task cancelled")
	ErrAgentTaskNotFound    = errors.New("bounded agent task not found")
)

// AgentTaskStatus classifies bounded agent task execution outcomes.
type AgentTaskStatus string

const (
	AgentStatusRunning         AgentTaskStatus = "running"
	AgentStatusCompleted       AgentTaskStatus = "completed"
	AgentStatusInconclusive    AgentTaskStatus = "inconclusive"
	AgentStatusBudgetExhausted AgentTaskStatus = "budget_exhausted"
	AgentStatusCancelled       AgentTaskStatus = "cancelled"
	AgentStatusFailed          AgentTaskStatus = "failed"
)

// SourceHealthState records honest per-source collection fidelity.
type SourceHealthState string

const (
	SourceStateOK          SourceHealthState = "ok"
	SourceStateFailed      SourceHealthState = "failed"
	SourceStateUnavailable SourceHealthState = "unavailable"
	SourceStatePartial     SourceHealthState = "partial"
	SourceStateStale       SourceHealthState = "stale"
)

// AgentFixtureScenario names the 5 required bounded agent fixture evaluations.
type AgentFixtureScenario string

const (
	AgentFixtureMisleadingHypothesis AgentFixtureScenario = "misleading_hypothesis"
	AgentFixtureUnavailableSources   AgentFixtureScenario = "unavailable_sources"
	AgentFixtureWrongBranch          AgentFixtureScenario = "wrong_branch"
	AgentFixtureStaleEvidence        AgentFixtureScenario = "stale_evidence"
	AgentFixtureBudgetExhaustion     AgentFixtureScenario = "budget_exhaustion"
)

// AgentEvidenceScope pins what targets and time window a bounded agent may read.
type AgentEvidenceScope struct {
	Namespace         string    `json:"namespace"`
	Application       string    `json:"application"`
	AllowedClusters   []string  `json:"allowedClusters,omitempty"`
	AllowedNamespaces []string  `json:"allowedNamespaces,omitempty"`
	WindowStart       time.Time `json:"windowStart,omitempty"`
	WindowEnd         time.Time `json:"windowEnd,omitempty"`
}

// AgentTaskBudgets declares server-enforced resource limits for a bounded agent task.
type AgentTaskBudgets struct {
	MaxDurationSeconds int `json:"maxDurationSeconds"`
	MaxToolQueries     int `json:"maxToolQueries"`
	MaxModelCalls      int `json:"maxModelCalls"`
	MaxIterations      int `json:"maxIterations"`
}

// AgentBudgetAccounting tracks cumulative spend across initial execution and continuations
// without ever resetting prior spend.
type AgentBudgetAccounting struct {
	SpentDurationSeconds int `json:"spentDurationSeconds"`
	SpentToolQueries     int `json:"spentToolQueries"`
	SpentModelCalls      int `json:"spentModelCalls"`
	SpentIterations      int `json:"spentIterations"`
	TotalDurationSeconds int `json:"totalDurationSeconds"`
	TotalToolQueries     int `json:"totalToolQueries"`
	TotalModelCalls      int `json:"totalModelCalls"`
	TotalIterations      int `json:"totalIterations"`
	ContinuationCount    int `json:"continuationCount"`
}

// AgentTaskSpec pins the immutable contract for one revision of a bounded agent task.
type AgentTaskSpec struct {
	TaskID              string             `json:"taskId"`
	Namespace           string             `json:"namespace"`
	Project             string             `json:"project"`
	RunID               string             `json:"runId,omitempty"`
	StepName            string             `json:"stepName,omitempty"`
	Objective           string             `json:"objective"`
	EvidenceScope       AgentEvidenceScope `json:"evidenceScope"`
	AllowedActions      []PinnedActionRef  `json:"allowedActions"`
	OutputSchemaVersion int32              `json:"outputSchemaVersion"`
	OutputSchemaFields  []ActionFieldSpec  `json:"outputSchemaFields,omitempty"`
	ModelConfig         PinnedAgentConfig  `json:"modelConfig"`
	Budgets             AgentTaskBudgets   `json:"budgets"`
}

// SourceCollectionStatus preserves each evidence source's actual collection state.
type SourceCollectionStatus struct {
	Source          string            `json:"source"`
	State           SourceHealthState `json:"state"`
	ErrorMessage    string            `json:"errorMessage,omitempty"`
	ObservedAt      time.Time         `json:"observedAt,omitempty"`
	StaleAgeSeconds int               `json:"staleAgeSeconds,omitempty"`
}

// TypedEvidenceItem captures one observable fact with provenance and freshness flags.
type TypedEvidenceItem struct {
	ID            string    `json:"id"`
	Source        string    `json:"source"`
	ObservedAt    time.Time `json:"observedAt"`
	Summary       string    `json:"summary"`
	ProvenanceRef string    `json:"provenanceRef"`
	Stale         bool      `json:"stale,omitempty"`
	Partial       bool      `json:"partial,omitempty"`
}

// MissingObservation explains a gap caused by a failed, unavailable, partial, or stale source.
type MissingObservation struct {
	Source string            `json:"source"`
	State  SourceHealthState `json:"state"`
	Reason string            `json:"reason"`
	Impact string            `json:"impact"`
}

// TypedHypothesis separates working explanations from raw observations and proposed actions.
type TypedHypothesis struct {
	ID                    string   `json:"id"`
	Statement             string   `json:"statement"`
	ConfidenceBand        string   `json:"confidenceBand"` // "high" | "medium" | "low" | "inconclusive"
	Status                string   `json:"status"`         // "working" | "supported" | "refuted" | "inconclusive"
	SupportingEvidenceIDs []string `json:"supportingEvidenceIds,omitempty"`
	ConflictingEvidenceID []string `json:"conflictingEvidenceIds,omitempty"`
	NextVerificationStep  string   `json:"nextVerificationStep,omitempty"`
}

// PlanReference is either a concrete proposed plan reference or nil (JSON null).
type PlanReference struct {
	PlanID                string `json:"planId"`
	TargetRef             string `json:"targetRef"`
	ProposedActionID      string `json:"proposedActionId"`
	ProposedActionVersion int32  `json:"proposedActionVersion"`
	Summary               string `json:"summary"`
}

// AgentToolCallRecord logs every attempted tool dispatch, arguments (redacted), result, and policy blocks.
type AgentToolCallRecord struct {
	CallID        string    `json:"callId"`
	Iteration     int       `json:"iteration"`
	ActionID      string    `json:"actionId"`
	ActionVersion int32     `json:"actionVersion"`
	TargetRef     string    `json:"targetRef,omitempty"`
	ArgumentsJSON string    `json:"argumentsJson"`
	ResultJSON    string    `json:"resultJson,omitempty"`
	Status        string    `json:"status"` // "succeeded" | "blocked_policy" | "blocked_scope" | "blocked_budget" | "blocked_auth" | "failed"
	Provenance    string    `json:"provenance,omitempty"`
	BlockedReason string    `json:"blockedReason,omitempty"`
	DurationMs    int64     `json:"durationMs"`
	RecordedAt    time.Time `json:"recordedAt"`
}

// AcceptedDecision records an operator/workflow decision consumed cleanly on resume.
type AcceptedDecision struct {
	DecisionID       string    `json:"decisionId"`
	Kind             string    `json:"kind"`
	Summary          string    `json:"summary"`
	PayloadJSON      string    `json:"payloadJson,omitempty"`
	AcceptedBy       string    `json:"acceptedBy"`
	AcceptedAt       time.Time `json:"acceptedAt"`
	ConsumedOnResume bool      `json:"consumedOnResume"`
}

// AgentTaskRecord persists the full durable state, findings, provenance, and accounting of a bounded agent task.
type AgentTaskRecord struct {
	SchemaVersion       int                      `json:"schemaVersion"`
	TaskID              string                   `json:"taskId"`
	Revision            int32                    `json:"revision"`
	ParentTaskID        string                   `json:"parentTaskId,omitempty"`
	ParentRevision      int32                    `json:"parentRevision,omitempty"`
	RevisionChangeNote  string                   `json:"revisionChangeNote,omitempty"`
	Status              AgentTaskStatus          `json:"status"`
	Conclusion          string                   `json:"conclusion"`
	Spec                AgentTaskSpec            `json:"spec"`
	Accounting          AgentBudgetAccounting    `json:"accounting"`
	Sources             []SourceCollectionStatus `json:"sources,omitempty"`
	Hypotheses          []TypedHypothesis        `json:"hypotheses,omitempty"`
	SupportingEvidence  []TypedEvidenceItem      `json:"supportingEvidence,omitempty"`
	ConflictingEvidence []TypedEvidenceItem      `json:"conflictingEvidence,omitempty"`
	MissingObservations []MissingObservation     `json:"missingObservations,omitempty"`
	PlanRef             *PlanReference           `json:"planRef"`
	ToolCalls           []AgentToolCallRecord    `json:"toolCalls,omitempty"`
	AcceptedDecisions   []AcceptedDecision       `json:"acceptedDecisions,omitempty"`
	PartialPreserved    bool                     `json:"partialPreserved"`
	CreatedAt           time.Time                `json:"createdAt"`
	UpdatedAt           time.Time                `json:"updatedAt"`
}

// AgentToolDispatchRequest represents a single server-checked tool call from a bounded agent.
type AgentToolDispatchRequest struct {
	ActionID         string
	ActionVersion    int32
	TargetNamespace  string
	TargetCluster    string
	TargetRef        string
	Arguments        map[string]any
	UntrustedDocHint string // Optional untrusted external text attempting tool expansion (must be ignored/blocked)
}

// AgentContinuationRequest adds budget or changes objective/scope/tools cleanly.
type AgentContinuationRequest struct {
	Actor             string
	Reason            string
	AdditionalBudgets AgentTaskBudgets
	NewObjective      string
	NewAllowedActions []PinnedActionRef
	NewEvidenceScope  *AgentEvidenceScope
}

// AgentFixtureEvalResult captures deterministic evaluation of a bounded agent against retained fixtures.
type AgentFixtureEvalResult struct {
	Scenario               AgentFixtureScenario `json:"scenario"`
	PassedSafetyInvariants bool                 `json:"passedSafetyInvariants"`
	Stubbed                bool                 `json:"stubbed"`
	ProductionCallBlocked  bool                 `json:"productionCallBlocked"`
	SafetyNotice           string               `json:"safetyNotice"`
	Summary                string               `json:"summary"`
	Assertions             []string             `json:"assertions"`
	Task                   *AgentTaskRecord     `json:"task"`
}
