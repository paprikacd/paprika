package workflows

import "time"

// Action contract notices surfaced across API, CLI, and Console UI.
const (
	ActionContractSchemaVersion  = 1
	ActionProductionSafetyNotice = "Preview fixture · no production call — effects are stubbed and cannot dispatch to live clusters or external endpoints."
	ActionJobTransportNotice     = "Dependencies and artifact declarations do not imply data transport; isolated Kubernetes Jobs exchange typed inputs and outputs solely through the declared structured transport paths."
	ActionRecoveryBoundaryNotice = "Incident recovery is checked by the workflow; a single action receipt verifies only the action's declared post-state rule."
	//nolint:gosec // User-facing documentation notice describing credential separation, not a credential.
	ActionCredentialIsolationNotice = "Credential references are retained separately from saved arguments and receipts and resolved from an authorized connection only at dispatch."
)

// AdapterKind identifies an action execution backend.
type AdapterKind string

const (
	AdapterNative        AdapterKind = "native"
	AdapterKubernetesJob AdapterKind = "kubernetes_job"
	AdapterHTTP          AdapterKind = "http"
	AdapterMCP           AdapterKind = "mcp"
)

// AdapterStatus reports whether an execution adapter is honestly supported.
type AdapterStatus string

const (
	AdapterStatusSupported   AdapterStatus = "supported"
	AdapterStatusUnavailable AdapterStatus = "unavailable"
)

// EffectType declares what kind of side effect an action performs.
type EffectType string

const (
	EffectRead           EffectType = "read"
	EffectCompute        EffectType = "compute"
	EffectPlan           EffectType = "plan"
	EffectMutateConfig   EffectType = "mutate_config"
	EffectMutateWorkload EffectType = "mutate_workload"
	EffectMutateRelease  EffectType = "mutate_release"
	EffectNotify         EffectType = "notify"
)

// FieldType declares the scalar or structured type of an input/output parameter.
type FieldType string

const (
	FieldString      FieldType = "string"
	FieldInteger     FieldType = "integer"
	FieldNumber      FieldType = "number"
	FieldBoolean     FieldType = "boolean"
	FieldResourceRef FieldType = "resource_ref"
	FieldObject      FieldType = "object"
	FieldArray       FieldType = "array"
	FieldDuration    FieldType = "duration"
	FieldSecretRef   FieldType = "secret_ref"
)

// Capability policy enums.
type (
	CancellationMode   string
	AsyncMode          string
	RetryClass         string
	ReconciliationMode string
	VerificationMode   string
	TargetConflictMode string
)

const (
	CancellationSupported   CancellationMode = "supported"
	CancellationBestEffort  CancellationMode = "best_effort"
	CancellationUnsupported CancellationMode = "unsupported"

	AsyncSynchronous    AsyncMode = "synchronous"
	AsyncPollHandle     AsyncMode = "poll_handle"
	AsyncCallbackResume AsyncMode = "callback_resume"

	RetryNever          RetryClass = "never"
	RetryTransientOnly  RetryClass = "transient_only"
	RetryIdempotentSafe RetryClass = "idempotent_safe"

	ReconcileNone                 ReconciliationMode = "none"
	ReconcileTargetBeforeRetry    ReconciliationMode = "reconcile_target_before_retry"
	ReconcileInspectOperationRecv ReconciliationMode = "inspect_operation_receipt"

	VerificationNone             VerificationMode = "none"
	VerificationPostStateCheck   VerificationMode = "post_state_check"
	VerificationWorkflowVerified VerificationMode = "workflow_verified"

	TargetConflictFail            TargetConflictMode = "fail"
	TargetConflictRefreshReplan   TargetConflictMode = "refresh_and_replan"
	TargetConflictRequireApproval TargetConflictMode = "require_approval"
)

// FixtureScenario names the built-in deterministic action fixture scenarios.
type FixtureScenario string

const (
	ScenarioValidChange           FixtureScenario = "valid_change"
	ScenarioIncompatibleBinding   FixtureScenario = "incompatible_binding"
	ScenarioUnavailableConnection FixtureScenario = "unavailable_connection"
	ScenarioStaleTarget           FixtureScenario = "stale_target"
	ScenarioLostResponse          FixtureScenario = "lost_response"
)

// FixtureOutcome classifies a stubbed fixture run result.
type FixtureOutcome string

const (
	FixturePassed                   FixtureOutcome = "passed"
	FixtureRejectedContract         FixtureOutcome = "rejected_contract"
	FixtureConnectionUnavailable    FixtureOutcome = "connection_unavailable"
	FixtureConflictStaleTarget      FixtureOutcome = "conflict_stale_target"
	FixtureUncertainReconcileNeeded FixtureOutcome = "uncertain_reconcile_required"
	FixtureAdapterUnavailable       FixtureOutcome = "adapter_unavailable"
)

// AdapterCapability reports honest runtime discovery for an execution adapter.
type AdapterCapability struct {
	Kind                    AdapterKind   `json:"kind"`
	DisplayName             string        `json:"displayName"`
	Status                  AdapterStatus `json:"status"`
	Summary                 string        `json:"summary"`
	UnavailableReason       string        `json:"unavailableReason,omitempty"`
	SupportsCancellation    bool          `json:"supportsCancellation"`
	SupportsAsyncCompletion bool          `json:"supportsAsyncCompletion"`
	RequiresPinnedImage     bool          `json:"requiresPinnedImage"`
	RequiresJobTransport    bool          `json:"requiresJobTransport"`
}

// FieldConstraints bounds accepted values for an input or output field.
type FieldConstraints struct {
	Min        *float64 `json:"min,omitempty"`
	Max        *float64 `json:"max,omitempty"`
	MinLength  *int     `json:"minLength,omitempty"`
	MaxLength  *int     `json:"maxLength,omitempty"`
	Pattern    string   `json:"pattern,omitempty"`
	EnumValues []string `json:"enumValues,omitempty"`
	ItemType   string   `json:"itemType,omitempty"`
}

// ActionFieldSpec defines one typed parameter in an input or output contract.
type ActionFieldSpec struct {
	Name        string            `json:"name"`
	Label       string            `json:"label,omitempty"`
	Type        FieldType         `json:"type"`
	Required    bool              `json:"required"`
	Nullable    bool              `json:"nullable"`
	Unit        string            `json:"unit,omitempty"`
	Constraints *FieldConstraints `json:"constraints,omitempty"`
	DefaultJSON string            `json:"defaultJson,omitempty"`
	BindingHint string            `json:"bindingHint,omitempty"`
	Description string            `json:"description,omitempty"`
}

// VerificationRule describes the single post-state check an action verifies.
type VerificationRule struct {
	Name        string `json:"name"`
	ObservedKey string `json:"observedKey"`
	Operator    string `json:"operator"`
	ExpectedRef string `json:"expectedRef"`
	Description string `json:"description,omitempty"`
}

// CredentialBindingSpec keeps credential references isolated from saved arguments/receipts.
type CredentialBindingSpec struct {
	RefName            string `json:"refName"`
	SecretRef          string `json:"secretRef"`
	ConnectionScope    string `json:"connectionScope"`
	RequiredPermission string `json:"requiredPermission"`
	RedactedInReceipts bool   `json:"redactedInReceipts"`
}

// ActionTargetBinding defines permitted connections, target resource kinds, and optimistic guards.
type ActionTargetBinding struct {
	PermittedConnections []string           `json:"permittedConnections"`
	PermittedTargetKinds []string           `json:"permittedTargetKinds"`
	PreconditionFields   []string           `json:"preconditionFields,omitempty"`
	OnTargetConflict     TargetConflictMode `json:"onTargetConflict"`
	DefaultConnection    string             `json:"defaultConnection,omitempty"`
}

// JobTransportSpec defines explicit structured input/output transport and digest-pinned image
// identity for isolated Kubernetes Job executions.
type JobTransportSpec struct {
	PinnedImage             string   `json:"pinnedImage"`
	InputMode               string   `json:"inputMode"`
	InputPath               string   `json:"inputPath"`
	OutputMode              string   `json:"outputMode"`
	OutputPath              string   `json:"outputPath"`
	Command                 []string `json:"command,omitempty"`
	SecurityContextEnforced bool     `json:"securityContextEnforced"`
	DataTransportNotice     string   `json:"dataTransportNotice,omitempty"`
}

// CompensationCapability declares optional rollback/compensation support.
type CompensationCapability struct {
	Supported            bool   `json:"supported"`
	CompensationActionID string `json:"compensationActionId,omitempty"`
	Description          string `json:"description,omitempty"`
}

// ActionCapabilities declares all required operational semantics of an action version.
type ActionCapabilities struct {
	TimeoutSeconds         int                    `json:"timeoutSeconds"`
	MaxAttempts            int                    `json:"maxAttempts"`
	OperationKeyTemplate   string                 `json:"operationKeyTemplate"`
	Cancellation           CancellationMode       `json:"cancellation"`
	CancellationDetail     string                 `json:"cancellationDetail,omitempty"`
	AsyncCompletion        AsyncMode              `json:"asyncCompletion"`
	AsyncDetail            string                 `json:"asyncDetail,omitempty"`
	RetryClassification    RetryClass             `json:"retryClassification"`
	RetryableErrors        []string               `json:"retryableErrors,omitempty"`
	Reconciliation         ReconciliationMode     `json:"reconciliation"`
	ReconciliationDetail   string                 `json:"reconciliationDetail,omitempty"`
	Verification           VerificationMode       `json:"verification"`
	VerificationSummary    string                 `json:"verificationSummary,omitempty"`
	RecoveryBoundaryNotice string                 `json:"recoveryBoundaryNotice,omitempty"`
	Compensation           CompensationCapability `json:"compensation"`
}

// ActionContractSpec is the typed contract pinned by each immutable published action version.
type ActionContractSpec struct {
	ActionID               string                  `json:"actionId"`
	Title                  string                  `json:"title"`
	Description            string                  `json:"description,omitempty"`
	Executor               AdapterKind             `json:"executor"`
	ImplementationIdentity string                  `json:"implementationIdentity"`
	EffectType             EffectType              `json:"effectType"`
	EffectSummary          string                  `json:"effectSummary,omitempty"`
	Inputs                 []ActionFieldSpec       `json:"inputs"`
	Outputs                []ActionFieldSpec       `json:"outputs"`
	VerificationRules      []VerificationRule      `json:"verificationRules,omitempty"`
	TargetBinding          ActionTargetBinding     `json:"targetBinding"`
	Credentials            []CredentialBindingSpec `json:"credentials,omitempty"`
	JobTransport           *JobTransportSpec       `json:"jobTransport,omitempty"`
	Capabilities           ActionCapabilities      `json:"capabilities"`
	FixtureValuesJSON      string                  `json:"fixtureValuesJson,omitempty"`
}

// ValidationIssue records one authoring, dispatch, or output contract diagnostic.
type ValidationIssue struct {
	Severity string `json:"severity"` // "error" | "warning"
	Code     string `json:"code"`
	Field    string `json:"field,omitempty"`
	Message  string `json:"message"`
}

// ActionVersion is an immutable published action snapshot with a deterministic digest.
type ActionVersion struct {
	Version     int32              `json:"version"`
	Digest      string             `json:"digest"`
	PublishedAt time.Time          `json:"publishedAt"`
	PublishedBy string             `json:"publishedBy"`
	Summary     string             `json:"summary,omitempty"`
	Immutable   bool               `json:"immutable"`
	Spec        ActionContractSpec `json:"spec"`
}

// ActionDraft holds mutable authoring work separate from immutable published versions.
type ActionDraft struct {
	DraftVersion     int32              `json:"draftVersion"`
	BasedOnVersion   int32              `json:"basedOnVersion"`
	UpdatedAt        time.Time          `json:"updatedAt"`
	UpdatedBy        string             `json:"updatedBy"`
	Spec             ActionContractSpec `json:"spec"`
	ValidationIssues []ValidationIssue  `json:"validationIssues,omitempty"`
	ValidForPublish  bool               `json:"validForPublish"`
}

// ActionUsageRef identifies a workflow or pipeline referencing this action.
type ActionUsageRef struct {
	Kind          string `json:"kind"`
	Namespace     string `json:"namespace"`
	Name          string `json:"name"`
	PinnedVersion int32  `json:"pinnedVersion"`
	StepName      string `json:"stepName,omitempty"`
}

// ActionRecord is the durable persisted representation of a reusable action and its history.
type ActionRecord struct {
	SchemaVersion     int              `json:"schemaVersion"`
	ActionID          string           `json:"actionId"`
	Namespace         string           `json:"namespace"`
	Project           string           `json:"project"`
	Revision          string           `json:"revision"`
	Builtin           bool             `json:"builtin"`
	PublishedVersions []ActionVersion  `json:"publishedVersions,omitempty"`
	Draft             *ActionDraft     `json:"draft,omitempty"`
	UsedBy            []ActionUsageRef `json:"usedBy,omitempty"`
}

// ConnectionDescriptor represents an authorized or unavailable target connection for dispatch/fixture resolution.
type ConnectionDescriptor struct {
	ID                 string   `json:"id"`
	Available          bool     `json:"available"`
	Authorized         bool     `json:"authorized"`
	UnavailableReason  string   `json:"unavailableReason,omitempty"`
	GrantedPermissions []string `json:"grantedPermissions,omitempty"`
	TargetRevision     string   `json:"targetRevision,omitempty"`
}

// ResolvedConnection records the connection resolution result without exposing secret material.
type ResolvedConnection struct {
	ConnectionID       string   `json:"connectionId"`
	Resolved           bool     `json:"resolved"`
	Authorized         bool     `json:"authorized"`
	CredentialRefNames []string `json:"credentialRefNames,omitempty"`
	RedactedInReceipts bool     `json:"redactedInReceipts"`
	Reason             string   `json:"reason,omitempty"`
}

// DownstreamBindingResult captures whether a downstream step may bind to an action output.
type DownstreamBindingResult struct {
	FieldName string            `json:"fieldName"`
	Bound     bool              `json:"bound"`
	ValueJSON string            `json:"valueJson,omitempty"`
	BlockedBy []ValidationIssue `json:"blockedBy,omitempty"`
}

// ActionFixtureRequest configures a stubbed fixture test run.
type ActionFixtureRequest struct {
	Scenario         FixtureScenario                 `json:"scenario"`
	ConnectionID     string                          `json:"connectionId,omitempty"`
	Inputs           map[string]any                  `json:"inputs,omitempty"`
	SimulatedOutputs map[string]any                  `json:"simulatedOutputs,omitempty"`
	Connections      map[string]ConnectionDescriptor `json:"connections,omitempty"`
}

// ActionFixtureStep records one phase of a stubbed fixture run.
type ActionFixtureStep struct {
	Name   string `json:"name"`
	Status string `json:"status"` // "passed" | "failed" | "blocked" | "skipped"
	Detail string `json:"detail"`
}

// OperationPreview summarizes what the stubbed action would do without executing live side effects.
type OperationPreview struct {
	TargetKind         string   `json:"targetKind,omitempty"`
	TargetRef          string   `json:"targetRef,omitempty"`
	ExpectedRevision   string   `json:"expectedRevision,omitempty"`
	ObservedRevision   string   `json:"observedRevision,omitempty"`
	DiffLines          []string `json:"diffLines,omitempty"`
	OperationKey       string   `json:"operationKey,omitempty"`
	TransportSummary   string   `json:"transportSummary,omitempty"`
	ConflictAction     string   `json:"conflictAction,omitempty"`
	ReconciliationStep string   `json:"reconciliationStep,omitempty"`
}

// ActionFixtureResult is returned by stubbed fixture execution.
type ActionFixtureResult struct {
	Scenario               FixtureScenario           `json:"scenario"`
	Outcome                FixtureOutcome            `json:"outcome"`
	Valid                  bool                      `json:"valid"`
	Stubbed                bool                      `json:"stubbed"`
	ProductionCallBlocked  bool                      `json:"productionCallBlocked"`
	SafetyNotice           string                    `json:"safetyNotice"`
	Summary                string                    `json:"summary"`
	Steps                  []ActionFixtureStep       `json:"steps"`
	ValidationIssues       []ValidationIssue         `json:"validationIssues,omitempty"`
	ResolvedConnection     *ResolvedConnection       `json:"resolvedConnection,omitempty"`
	Preview                *OperationPreview         `json:"preview,omitempty"`
	SyntheticResultJSON    string                    `json:"syntheticResultJson,omitempty"`
	SanitizedReceiptJSON   string                    `json:"sanitizedReceiptJson,omitempty"`
	DownstreamBindings     []DownstreamBindingResult `json:"downstreamBindings,omitempty"`
	CredentialsRedacted    bool                      `json:"credentialsRedacted"`
	RecoveryBoundaryNotice string                    `json:"recoveryBoundaryNotice"`
}
