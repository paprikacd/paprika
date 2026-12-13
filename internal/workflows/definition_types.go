package workflows

import (
	"errors"
	"time"
)

// Workflow studio honesty and immutability notices surfaced across API, CLI, and Console UI.
const (
	WorkflowDefinitionSchemaVersion = 1
	DraftChangesBoundaryNotice      = "Draft changes do not affect running executions. Published workflow versions are immutable and pinned when a run starts."
	AIProposalBoundaryNotice        = "Applying an AI proposal edits only the working draft. Test, Publish, and Run remain separate explicit actions."
	WorkflowTestPreviewNotice       = "Test workflow preview · no production call — external effects are stubbed and cannot mutate live clusters."
	AuthoredEdgeBoundaryNotice      = "Authored workflow execution dependencies are distinct from observed service-dependency telemetry."
)

// Sentinel errors returned by workflow definition authoring and publication.
var (
	ErrWorkflowNotFound       = errors.New("workflow definition not found")
	ErrDraftRevisionConflict  = errors.New("workflow draft revision conflict")
	ErrWorkflowInvalidPublish = errors.New("workflow draft failed validation and cannot be published")
	ErrWorkflowVersionExists  = errors.New("workflow version already published")
)

// WorkflowNodeKind classifies authored workflow graph nodes.
type WorkflowNodeKind string

const (
	NodeTrigger   WorkflowNodeKind = "trigger"
	NodeAction    WorkflowNodeKind = "action"
	NodeAgent     WorkflowNodeKind = "agent"
	NodeCondition WorkflowNodeKind = "condition"
	NodeWait      WorkflowNodeKind = "wait"
	NodeFanIn     WorkflowNodeKind = "fan_in"
	NodeVerify    WorkflowNodeKind = "verify"
	NodeGroup     WorkflowNodeKind = "group"
)

// NodePosition stores deliberate canvas geometry persisted across refreshes and run inspection.
type NodePosition struct {
	X      int32 `json:"x"`
	Y      int32 `json:"y"`
	Manual bool  `json:"manual"`
}

// NodeInputBinding wires one typed input field on a node to an upstream node output or literal.
type NodeInputBinding struct {
	InputName        string    `json:"inputName"`
	ExpectedType     FieldType `json:"expectedType"`
	Required         bool      `json:"required"`
	SourceNodeID     string    `json:"sourceNodeId,omitempty"`
	SourceOutputName string    `json:"sourceOutputName,omitempty"`
	SourceOutputType FieldType `json:"sourceOutputType,omitempty"`
	LiteralJSON      string    `json:"literalJson,omitempty"`
}

// ConditionNodeConfig models explicit three-valued condition routing (true / false / unknown).
type ConditionNodeConfig struct {
	Expression    string `json:"expression"`
	TrueTarget    string `json:"trueTarget"`
	FalseTarget   string `json:"falseTarget"`
	UnknownTarget string `json:"unknownTarget"`
	UnknownLabel  string `json:"unknownLabel,omitempty"`
}

// FanInNodeConfig distinguishes required upstream evidence from optional branches.
type FanInNodeConfig struct {
	RequiredUpstream    []string `json:"requiredUpstream,omitempty"`
	OptionalUpstream    []string `json:"optionalUpstream,omitempty"`
	MinRequiredEvidence int32    `json:"minRequiredEvidence"`
}

// AgentNodeConfig configures a bounded #265 agent task embedded inside an authored workflow.
type AgentNodeConfig struct {
	Goal              string            `json:"goal"`
	AllowedActions    []PinnedActionRef `json:"allowedActions,omitempty"`
	MaxToolCalls      int32             `json:"maxToolCalls"`
	MaxIterations     int32             `json:"maxIterations"`
	MaxDurationSec    int32             `json:"maxDurationSec"`
	OnMissingEvidence string            `json:"onMissingEvidence,omitempty"`
}

// WorkflowNodeSpec represents one node in the canonical workflow graph draft.
type WorkflowNodeSpec struct {
	ID               string               `json:"id"`
	Title            string               `json:"title"`
	Kind             WorkflowNodeKind     `json:"kind"`
	Order            int32                `json:"order"`
	GroupID          string               `json:"groupId,omitempty"`
	Position         NodePosition         `json:"position"`
	ActionRef        *PinnedActionRef     `json:"actionRef,omitempty"`
	AgentConfig      *AgentNodeConfig     `json:"agentConfig,omitempty"`
	Condition        *ConditionNodeConfig `json:"condition,omitempty"`
	FanIn            *FanInNodeConfig     `json:"fanIn,omitempty"`
	Bindings         []NodeInputBinding   `json:"bindings,omitempty"`
	DeclaredOutputs  []ActionFieldSpec    `json:"declaredOutputs,omitempty"`
	DependsOn        []string             `json:"dependsOn,omitempty"`
	OptionalDepends  []string             `json:"optionalDepends,omitempty"`
	RequiresApproval bool                 `json:"requiresApproval,omitempty"`
	ScopeNamespaces  []string             `json:"scopeNamespaces,omitempty"`
	ScopeClusters    []string             `json:"scopeClusters,omitempty"`
}

// WorkflowGraphSpec is the canonical definition edited across Canvas, Outline, and Source views.
type WorkflowGraphSpec struct {
	SchemaVersion int                `json:"schemaVersion"`
	Title         string             `json:"title"`
	Description   string             `json:"description,omitempty"`
	TriggerPolicy TriggerPolicy      `json:"triggerPolicy"`
	Nodes         []WorkflowNodeSpec `json:"nodes"`
}

// ValidationDiagnostic describes one actionable authoring validation issue.
type ValidationDiagnostic struct {
	Code     string `json:"code"`
	Severity string `json:"severity"` // "error" | "warning"
	NodeID   string `json:"nodeId,omitempty"`
	Field    string `json:"field,omitempty"`
	Message  string `json:"message"`
}

// WorkflowValidationResult reports whether a draft is publishable alongside exact diagnostics.
type WorkflowValidationResult struct {
	Valid       bool                   `json:"valid"`
	Diagnostics []ValidationDiagnostic `json:"diagnostics,omitempty"`
}

// PublishedWorkflowVersion is an immutable published snapshot referenced by durable runs.
type PublishedWorkflowVersion struct {
	Version     int32             `json:"version"`
	Digest      string            `json:"digest"`
	PublishedAt time.Time         `json:"publishedAt"`
	PublishedBy string            `json:"publishedBy,omitempty"`
	ReleaseNote string            `json:"releaseNote,omitempty"`
	Spec        WorkflowGraphSpec `json:"spec"`
}

// WorkflowDefinitionRecord holds the canonical editable draft, last valid preview, and
// immutable published versions for one workflow.
type WorkflowDefinitionRecord struct {
	SchemaVersion     int                        `json:"schemaVersion"`
	WorkflowID        string                     `json:"workflowId"`
	Namespace         string                     `json:"namespace"`
	Project           string                     `json:"project"`
	DraftRevision     int32                      `json:"draftRevision"`
	BasedOnVersion    int32                      `json:"basedOnVersion"`
	Draft             WorkflowGraphSpec          `json:"draft"`
	DraftValidation   WorkflowValidationResult   `json:"draftValidation"`
	LastValidRevision int32                      `json:"lastValidRevision,omitempty"`
	LastValidSnapshot *WorkflowGraphSpec         `json:"lastValidSnapshot,omitempty"`
	PublishedVersions []PublishedWorkflowVersion `json:"publishedVersions,omitempty"`
	UpdatedAt         time.Time                  `json:"updatedAt"`
	UpdatedBy         string                     `json:"updatedBy,omitempty"`
	CreatedAt         time.Time                  `json:"createdAt"`
}

// WorkflowGraphDiffChange summarizes one inspectable AI-proposed change to the draft.
type WorkflowGraphDiffChange struct {
	Category  string `json:"category"`  // "node" | "binding" | "effect" | "scope"
	Operation string `json:"operation"` // "add" | "update" | "remove"
	TargetID  string `json:"targetId"`
	Summary   string `json:"summary"`
	Detail    string `json:"detail,omitempty"`
	RiskLevel string `json:"riskLevel,omitempty"` // "read" | "low" | "mutating"
}

// WorkflowGraphDiffProposal carries an inspectable AI authoring proposal before Apply.
type WorkflowGraphDiffProposal struct {
	ProposalID         string                    `json:"proposalId"`
	WorkflowID         string                    `json:"workflowId"`
	BaseDraftRevision  int32                     `json:"baseDraftRevision"`
	Prompt             string                    `json:"prompt"`
	Summary            string                    `json:"summary"`
	Changes            []WorkflowGraphDiffChange `json:"changes"`
	ProposedDraft      WorkflowGraphSpec         `json:"proposedDraft"`
	ProposedValidation WorkflowValidationResult  `json:"proposedValidation"`
	BoundaryNotice     string                    `json:"boundaryNotice"`
}

// WorkflowTestStepPreview records one stubbed step evaluation from TestWorkflowDraft.
type WorkflowTestStepPreview struct {
	NodeID        string `json:"nodeId"`
	Kind          string `json:"kind"`
	Status        string `json:"status"` // "stubbed_ok" | "blocked_invalid" | "skipped_branch"
	EffectType    string `json:"effectType,omitempty"`
	EffectStubbed bool   `json:"effectStubbed"`
	Summary       string `json:"summary"`
}

// WorkflowTestPreviewResult captures a strictly non-mutating preview of a draft.
type WorkflowTestPreviewResult struct {
	WorkflowID        string                    `json:"workflowId"`
	DraftRevision     int32                     `json:"draftRevision"`
	Valid             bool                      `json:"valid"`
	ProductionBlocked bool                      `json:"productionBlocked"`
	SafetyNotice      string                    `json:"safetyNotice"`
	BranchScenario    string                    `json:"branchScenario"` // "true" | "false" | "unknown"
	Steps             []WorkflowTestStepPreview `json:"steps"`
	Diagnostics       []ValidationDiagnostic    `json:"diagnostics,omitempty"`
}

// PublishedActionLookup resolves published #263 action versions for signature validation.
type PublishedActionLookup func(actionID string, version int32) (*ActionVersion, bool)
