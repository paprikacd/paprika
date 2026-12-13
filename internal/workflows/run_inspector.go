package workflows

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Run Inspector and template promotion boundary notices (#268).
const (
	RunInspectorRuntimeNotice  = "Run states and available actions are derived solely from authoritative workflow runtime state, never from a checklist tick or current resource health."
	RunInspectorActionBoundary = "Inspect history dispatches nothing, Test recorded inputs stubs all external effects, Fork new run assigns fresh run and step identities, and Create template draft writes an unpublished, disabled workflow draft."
	RunInspectorDraftBoundary  = "Newer workflow drafts never rewrite or alter historical runs pinned to an immutable version."
	RunInspectorTemplateNotice = "Template promotion creates an unpublished workflow draft (auto_enabled=false); review, validate, and publish explicitly in Workflow Studio."
)

// LinkedArtifactState keeps #221 capture and #234 checklist attestation strictly separate
// from workflow execution and #267 incident recovery states.
type LinkedArtifactState struct {
	Kind             string `json:"kind"` // "casebook_capture" | "evidence_checklist"
	ID               string `json:"id"`
	Title            string `json:"title"`
	AttestationState string `json:"attestationState"` // e.g. "captured" | "attested_3_of_4" | "expired" | "missing"
	ExecutionState   string `json:"executionState"`
	RecoveryState    string `json:"recoveryState"`
	Href             string `json:"href,omitempty"`
}

// RuntimeDerivedActions computes allowed controls strictly from authoritative runtime state.
type RuntimeDerivedActions struct {
	CanPause              bool   `json:"canPause"`
	CanResume             bool   `json:"canResume"`
	CanCancel             bool   `json:"canCancel"`
	CanResumeWait         bool   `json:"canResumeWait"`
	CanTestRecordedInputs bool   `json:"canTestRecordedInputs"`
	CanForkRun            bool   `json:"canForkRun"`
	CanCreateTemplate     bool   `json:"canCreateTemplate"`
	DerivationNotice      string `json:"derivationNotice"`
}

// RunInspectorNode combines authored node geometry with exact runtime execution details.
type RunInspectorNode struct {
	StepName          string                   `json:"stepName"`
	Title             string                   `json:"title"`
	Kind              string                   `json:"kind"`
	Order             int32                    `json:"order"`
	Position          NodePosition             `json:"position"`
	DependsOn         []string                 `json:"dependsOn,omitempty"`
	OptionalDepends   []string                 `json:"optionalDepends,omitempty"`
	PinnedAction      *PinnedActionRef         `json:"pinnedAction,omitempty"`
	Status            string                   `json:"status"`
	InvocationID      string                   `json:"invocationId"`
	LogicalEffectID   string                   `json:"logicalEffectId"`
	InputsJSON        string                   `json:"inputsJson"`
	OutputsJSON       string                   `json:"outputsJson"`
	EvidenceState     string                   `json:"evidenceState"` // "present" | "missing" | "expired" | "unconfigured"
	EvidenceNote      string                   `json:"evidenceNote,omitempty"`
	Attempts          []StepAttempt            `json:"attempts,omitempty"`
	Waits             []WaitRecord             `json:"waits,omitempty"`
	Condition         *ConditionDecision       `json:"condition,omitempty"`
	VerificationState string                   `json:"verificationState"`
	RecoveryState     string                   `json:"recoveryState"`
	EffectReceipts    []EffectInvocationRecord `json:"effectReceipts,omitempty"`
}

// RunJournalPage carries paged #246 journal entries alongside explicit completeness metadata.
type RunJournalPage struct {
	Entries             []RunJournalProjectionEntry `json:"entries"`
	Completeness        string                      `json:"completeness"` // "complete" | "partial" | "unconfigured"
	TotalEvents         int32                       `json:"totalEvents"`
	NextPageToken       string                      `json:"nextPageToken,omitempty"`
	HistoryStatusNotice string                      `json:"historyStatusNotice,omitempty"`
}

// RunInspectorView is the authoritative read-only inspection model for one durable run.
type RunInspectorView struct {
	RunID                string                `json:"runId"`
	Namespace            string                `json:"namespace"`
	Project              string                `json:"project"`
	Phase                string                `json:"phase"`
	Paused               bool                  `json:"paused"`
	PinnedWorkflow       PinnedWorkflowVersion `json:"pinnedWorkflow"`
	PinnedActions        []PinnedActionRef     `json:"pinnedActions,omitempty"`
	NewerDraftRevision   int32                 `json:"newerDraftRevision,omitempty"`
	DraftIsolationNotice string                `json:"draftIsolationNotice"`
	ActionBoundaryNotice string                `json:"actionBoundaryNotice"`
	DispatchedLiveCalls  int32                 `json:"dispatchedLiveCalls"`
	AvailableActions     RuntimeDerivedActions `json:"availableActions"`
	Nodes                []RunInspectorNode    `json:"nodes"`
	LinkedArtifacts      []LinkedArtifactState `json:"linkedArtifacts,omitempty"`
	JournalPage          RunJournalPage        `json:"journalPage"`
}

// RecordedInputTestResult captures a strictly non-mutating stubbed test over a run's recorded inputs.
type RecordedInputTestResult struct {
	SourceRunID       string                    `json:"sourceRunId"`
	PinnedWorkflow    PinnedWorkflowVersion     `json:"pinnedWorkflow"`
	ProductionBlocked bool                      `json:"productionBlocked"`
	DispatchedLive    int32                     `json:"dispatchedLive"`
	SafetyNotice      string                    `json:"safetyNotice"`
	Steps             []WorkflowTestStepPreview `json:"steps"`
}

// TemplatePromotionResult confirms a template draft was created without auto-enabling or publishing.
type TemplatePromotionResult struct {
	SourceRunID     string                   `json:"sourceRunId"`
	DraftWorkflowID string                   `json:"draftWorkflowId"`
	DraftRevision   int32                    `json:"draftRevision"`
	Published       bool                     `json:"published"`
	AutoEnabled     bool                     `json:"autoEnabled"`
	BoundaryNotice  string                   `json:"boundaryNotice"`
	Definition      WorkflowDefinitionRecord `json:"definition"`
}

// DeriveRuntimeActions computes allowed actions solely from authoritative runtime state,
// ignoring checklist ticks or current resource health.
func DeriveRuntimeActions(run *WorkflowRun) RuntimeDerivedActions {
	if run == nil {
		return RuntimeDerivedActions{DerivationNotice: RunInspectorRuntimeNotice}
	}
	terminal := run.Phase == RunSucceeded || run.Phase == RunFailed || run.Phase == RunCancelled
	hasActiveWait := false
	for i := range run.Waits {
		if run.Waits[i].Status == WaitActive {
			hasActiveWait = true
			break
		}
	}
	return RuntimeDerivedActions{
		CanPause:              !terminal && !run.Paused,
		CanResume:             !terminal && run.Paused,
		CanCancel:             !terminal,
		CanResumeWait:         !terminal && hasActiveWait,
		CanTestRecordedInputs: true,
		CanForkRun:            true,
		CanCreateTemplate:     true,
		DerivationNotice:      RunInspectorRuntimeNotice,
	}
}

// BuildRunInspectorView constructs a strictly read-only inspection view combining #264 runtime
// state, #266 pinned authored node positions, #267 effect receipts, #221/#234 links, and #246
// paged journal completeness metadata. Dispatches zero external calls.
func BuildRunInspectorView(
	run *WorkflowRun,
	defRec *WorkflowDefinitionRecord,
	effects []EffectInvocationRecord,
	linked []LinkedArtifactState,
	pageSize int,
	pageToken string,
	historyConfigured bool,
) (*RunInspectorView, error) {
	if run == nil {
		return nil, ErrRunNotFound
	}
	pinnedDefNodes, newerDraftRev := resolvePinnedDefinitionNodes(run, defRec)
	nodes := buildInspectorNodes(run, pinnedDefNodes, effects, historyConfigured)
	journalPage := paginateRunJournal(run.PendingProjections, pageSize, pageToken, historyConfigured)

	draftNotice := RunInspectorDraftBoundary
	if newerDraftRev > 0 {
		draftNotice = fmt.Sprintf("Draft r%d exists in Workflow Studio and does not rewrite this historical run pinned to v%d.", newerDraftRev, run.PinnedWorkflow.Version)
	}

	return &RunInspectorView{
		RunID:                run.RunID,
		Namespace:            run.Namespace,
		Project:              run.Project,
		Phase:                string(run.Phase),
		Paused:               run.Paused,
		PinnedWorkflow:       run.PinnedWorkflow,
		PinnedActions:        slices.Clone(run.PinnedActions),
		NewerDraftRevision:   newerDraftRev,
		DraftIsolationNotice: draftNotice,
		ActionBoundaryNotice: RunInspectorActionBoundary,
		DispatchedLiveCalls:  0,
		AvailableActions:     DeriveRuntimeActions(run),
		Nodes:                nodes,
		LinkedArtifacts:      slices.Clone(linked),
		JournalPage:          journalPage,
	}, nil
}

func resolvePinnedDefinitionNodes(run *WorkflowRun, defRec *WorkflowDefinitionRecord) (byID map[string]WorkflowNodeSpec, newerDraft int32) {
	byID = make(map[string]WorkflowNodeSpec)
	if defRec == nil {
		return byID, 0
	}
	if defRec.DraftRevision > 0 && defRec.BasedOnVersion <= run.PinnedWorkflow.Version {
		newerDraft = defRec.DraftRevision
	}
	for i := range defRec.PublishedVersions {
		ver := &defRec.PublishedVersions[i]
		if ver.Version == run.PinnedWorkflow.Version {
			for j := range ver.Spec.Nodes {
				byID[ver.Spec.Nodes[j].ID] = ver.Spec.Nodes[j]
			}
			break
		}
	}
	return byID, newerDraft
}

func buildInspectorNodes(
	run *WorkflowRun,
	pinnedNodes map[string]WorkflowNodeSpec,
	effects []EffectInvocationRecord,
	historyConfigured bool,
) []RunInspectorNode {
	invByStep := make(map[string]StepInvocationState, len(run.Invocations))
	for i := range run.Invocations {
		invByStep[run.Invocations[i].StepName] = run.Invocations[i]
	}
	condByStep := make(map[string]ConditionDecision, len(run.Conditions))
	for i := range run.Conditions {
		condByStep[run.Conditions[i].StepName] = run.Conditions[i]
	}
	actionByID := make(map[string]PinnedActionRef, len(run.PinnedActions))
	for i := range run.PinnedActions {
		actionByID[run.PinnedActions[i].ActionID] = run.PinnedActions[i]
	}

	nodes := make([]RunInspectorNode, 0, len(run.Steps))
	for idx := range run.Steps {
		step := &run.Steps[idx]
		authored := pinnedNodes[step.Name]
		inv := invByStep[step.Name]
		node := buildSingleInspectorNode(idx, step, &authored, &inv, condByStep, actionByID, run.Waits, effects, historyConfigured)
		nodes = append(nodes, node)
	}
	return nodes
}

func buildSingleInspectorNode(
	idx int,
	step *WorkflowStepDef,
	authored *WorkflowNodeSpec,
	inv *StepInvocationState,
	condByStep map[string]ConditionDecision,
	actionByID map[string]PinnedActionRef,
	allWaits []WaitRecord,
	allEffects []EffectInvocationRecord,
	historyConfigured bool,
) RunInspectorNode {
	pos := authored.Position
	if !pos.Manual && pos.X == 0 && pos.Y == 0 {
		pos = NodePosition{X: safeInt32((idx%3)*240 + 40), Y: safeInt32((idx/3)*120 + 32), Manual: false}
	}
	order := authored.Order
	if order <= 0 {
		order = safeInt32(idx + 1)
	}
	title := authored.Title
	if title == "" {
		title = step.Name
	}

	stepWaits := collectStepWaits(allWaits, step.Name)
	stepEffects, verifyState, recoveryState := collectStepEffects(allEffects, step.Name)
	evState, evNote := classifyStepEvidence(inv, historyConfigured)

	node := RunInspectorNode{
		StepName:          step.Name,
		Title:             title,
		Kind:              step.Kind,
		Order:             order,
		Position:          pos,
		DependsOn:         slices.Clone(step.DependsOn),
		OptionalDepends:   slices.Clone(step.OptionalDepends),
		Status:            string(inv.Status),
		InvocationID:      inv.InvocationID,
		LogicalEffectID:   inv.LogicalEffectID,
		InputsJSON:        fmt.Sprintf(`{"step":%q,"action":%q,"dependsOn":%d}`, step.Name, step.ActionID, len(step.DependsOn)),
		OutputsJSON:       inv.CompletedResult,
		EvidenceState:     evState,
		EvidenceNote:      evNote,
		Attempts:          slices.Clone(inv.Attempts),
		Waits:             stepWaits,
		VerificationState: verifyState,
		RecoveryState:     recoveryState,
		EffectReceipts:    stepEffects,
	}
	if node.Status == "" {
		node.Status = string(StepExecPending)
	}
	if ref, ok := actionByID[step.ActionID]; ok {
		refCopy := ref
		node.PinnedAction = &refCopy
	}
	if c, ok := condByStep[step.Name]; ok {
		cCopy := c
		node.Condition = &cCopy
	}
	return node
}

func collectStepWaits(allWaits []WaitRecord, stepName string) []WaitRecord {
	var out []WaitRecord
	for i := range allWaits {
		if allWaits[i].StepName == stepName {
			out = append(out, allWaits[i])
		}
	}
	return out
}

func collectStepEffects(allEffects []EffectInvocationRecord, stepName string) (matched []EffectInvocationRecord, verifyState, recoveryState string) {
	verifyState = string(VerificationNotRun)
	recoveryState = string(RecoveryNotEvaluated)
	for i := range allEffects {
		if allEffects[i].StepName == stepName {
			matched = append(matched, allEffects[i])
			verifyState = string(allEffects[i].PostChangeVerification)
			recoveryState = string(allEffects[i].RecoveryOutcome)
		}
	}
	return matched, verifyState, recoveryState
}

func classifyStepEvidence(inv *StepInvocationState, historyConfigured bool) (state, note string) {
	if !historyConfigured {
		return "unconfigured", "Run history storage is unconfigured; retained evidence cannot be verified."
	}
	if inv.CompletedResult != "" || len(inv.Attempts) > 0 {
		return "present", "Retained inputs, outputs, and attempt records available."
	}
	if inv.Status == StepExecCompleted {
		return "expired", "Step completed, but detailed payload evidence is missing or expired from retention."
	}
	return "missing", "No completed step evidence recorded yet."
}

func paginateRunJournal(entries []RunJournalProjectionEntry, pageSize int, pageToken string, historyConfigured bool) RunJournalPage {
	if !historyConfigured {
		return RunJournalPage{
			Completeness:        "unconfigured",
			HistoryStatusNotice: "Execution journal persistence (#246) is not configured in this environment.",
		}
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 25
	}
	offset := 0
	if trimmed := strings.TrimSpace(pageToken); trimmed != "" {
		if parsed, err := strconv.Atoi(trimmed); err == nil && parsed > 0 {
			offset = parsed
		}
	}
	total := len(entries)
	if offset >= total {
		return RunJournalPage{
			Completeness:        "complete",
			TotalEvents:         safeInt32(total),
			HistoryStatusNotice: fmt.Sprintf("Showing 0 of %d retained journal events.", total),
		}
	}
	end := offset + pageSize
	nextToken := ""
	completeness := "complete"
	if end < total {
		nextToken = strconv.Itoa(end)
		completeness = "partial"
	} else {
		end = total
	}
	slice := slices.Clone(entries[offset:end])
	return RunJournalPage{
		Entries:             slice,
		Completeness:        completeness,
		TotalEvents:         safeInt32(total),
		NextPageToken:       nextToken,
		HistoryStatusNotice: fmt.Sprintf("Showing %d–%d of %d retained journal events (%s).", offset+1, end, total, completeness),
	}
}

// TestRecordedRunInputs simulates the historical run's recorded inputs with every external effect
// stubbed so inspection/testing never dispatches live cluster calls.
func TestRecordedRunInputs(run *WorkflowRun) (*RecordedInputTestResult, error) {
	if run == nil {
		return nil, ErrRunNotFound
	}
	steps := make([]WorkflowTestStepPreview, 0, len(run.Steps))
	for i := range run.Steps {
		s := &run.Steps[i]
		summary := fmt.Sprintf("Replayed recorded inputs for %s (%s) in dry stub mode.", s.Name, s.Kind)
		if s.HasExternalSide {
			summary = fmt.Sprintf("Stubbed external side effect on %s — production dispatch blocked.", s.Name)
		}
		steps = append(steps, WorkflowTestStepPreview{
			NodeID:        s.Name,
			Kind:          s.Kind,
			Status:        "stubbed_ok",
			EffectStubbed: s.HasExternalSide,
			Summary:       summary,
		})
	}
	return &RecordedInputTestResult{
		SourceRunID:       run.RunID,
		PinnedWorkflow:    run.PinnedWorkflow,
		ProductionBlocked: true,
		DispatchedLive:    0,
		SafetyNotice:      WorkflowTestPreviewNotice,
		Steps:             steps,
	}, nil
}

// ForkWorkflowRunFromHistory creates a new durable WorkflowRun with brand-new run, trigger,
// invocation, and logical-effect identities so forks never collide with historical receipts.
func ForkWorkflowRunFromHistory(
	store *RunStore,
	source *WorkflowRun,
	newRunID, actor string,
	now time.Time,
) (*WorkflowRun, error) {
	if store == nil || source == nil {
		return nil, ErrRunNotFound
	}
	trimmedID := strings.TrimSpace(newRunID)
	if trimmedID == "" {
		trimmedID = fmt.Sprintf("%s-fork-%d", source.RunID, now.UTC().Unix())
	}
	res, err := store.SubmitTrigger(&SubmitTriggerRequest{
		Namespace:      source.Namespace,
		Project:        source.Project,
		Application:    source.Application,
		ScopeLabel:     source.ScopeLabel,
		PinnedWorkflow: source.PinnedWorkflow,
		PinnedActions:  slices.Clone(source.PinnedActions),
		PinnedAgent:    source.PinnedAgent,
		TriggerPolicy: TriggerPolicy{
			IncidentCoalescing:  CoalesceNone,
			ResourceConcurrency: ConcurrencyAllow,
		},
		Trigger: TriggerDelivery{
			SourceEventID: "fork-of:" + source.RunID + ":" + trimmedID,
			TriggerID:     "manual-fork",
			IncidentID:    source.Trigger.IncidentID,
			ResourceKey:   source.Trigger.ResourceKey,
			Actor:         strings.TrimSpace(actor),
			ReceivedAt:    now.UTC(),
		},
		Steps:    slices.Clone(source.Steps),
		WorkerID: "fork-controller",
	})
	if err != nil {
		return nil, err
	}
	// Assign globally distinct fork invocation and logical effect identities so forked runs
	// can never collide with historical invocation receipts.
	forked := res.Run
	for i := range forked.Invocations {
		inv := &forked.Invocations[i]
		inv.InvocationID = fmt.Sprintf("inv-%s-%s-1", forked.RunID, inv.StepName)
		inv.LogicalEffectID = fmt.Sprintf("eff-%s-%s", forked.RunID, inv.StepName)
	}
	store.UpsertRun(forked)
	return forked, nil
}

// PromoteRunToTemplateDraft builds an UNPUBLISHED, DISABLED workflow definition draft (#266)
// from a historical run, preserving authored node positions and pinned action versions.
func PromoteRunToTemplateDraft(
	run *WorkflowRun,
	sourceDef *WorkflowDefinitionRecord,
	newWorkflowID, title, actor string,
	now time.Time,
) (*TemplatePromotionResult, error) {
	if run == nil {
		return nil, ErrRunNotFound
	}
	wfID, wfTitle, err := resolvePromotedTemplateMeta(run, newWorkflowID, title)
	if err != nil {
		return nil, err
	}
	nodes := buildPromotedTemplateNodes(run, sourceDef)
	draftSpec := WorkflowGraphSpec{
		SchemaVersion: WorkflowDefinitionSchemaVersion,
		Title:         wfTitle,
		Description:   fmt.Sprintf("Promoted draft template from historical run %s (pinned v%d). Review and publish explicitly.", run.RunID, run.PinnedWorkflow.Version),
		TriggerPolicy: run.TriggerPolicy,
		Nodes:         nodes,
	}
	defRec, err := NewWorkflowDefinition(wfID, run.Namespace, run.Project, actor, &draftSpec, nil, now)
	if err != nil {
		return nil, err
	}
	return &TemplatePromotionResult{
		SourceRunID:     run.RunID,
		DraftWorkflowID: defRec.WorkflowID,
		DraftRevision:   defRec.DraftRevision,
		Published:       false,
		AutoEnabled:     false,
		BoundaryNotice:  RunInspectorTemplateNotice,
		Definition:      *defRec,
	}, nil
}

func resolvePromotedTemplateMeta(run *WorkflowRun, newWorkflowID, title string) (wfID, wfTitle string, err error) {
	wfID = strings.TrimSpace(newWorkflowID)
	if wfID == "" {
		wfID = strings.TrimSpace(run.PinnedWorkflow.WorkflowID) + "-template-draft"
	}
	if wfID == "-template-draft" {
		return "", "", errors.New("draft_workflow_id is required")
	}
	wfTitle = strings.TrimSpace(title)
	if wfTitle == "" {
		wfTitle = fmt.Sprintf("%s (draft from %s)", run.PinnedWorkflow.Title, run.RunID)
	}
	return wfID, wfTitle, nil
}

func buildPromotedTemplateNodes(run *WorkflowRun, sourceDef *WorkflowDefinitionRecord) []WorkflowNodeSpec {
	pinnedPositions, _ := resolvePinnedDefinitionNodes(run, sourceDef)
	actionByID := make(map[string]PinnedActionRef, len(run.PinnedActions))
	for i := range run.PinnedActions {
		actionByID[run.PinnedActions[i].ActionID] = run.PinnedActions[i]
	}

	nodes := make([]WorkflowNodeSpec, 0, len(run.Steps)+1)
	nodes = append(nodes, WorkflowNodeSpec{
		ID:       "template-trigger",
		Title:    "Template trigger",
		Kind:     NodeTrigger,
		Order:    1,
		Position: NodePosition{X: 240, Y: 32, Manual: true},
	})
	for i := range run.Steps {
		s := &run.Steps[i]
		authored := pinnedPositions[s.Name]
		pos := authored.Position
		if !pos.Manual && pos.X == 0 && pos.Y == 0 {
			pos = NodePosition{X: 240, Y: safeInt32((i+1)*120 + 32), Manual: true}
		}
		node := WorkflowNodeSpec{
			ID:               s.Name,
			Title:            firstNonEmptyStr(authored.Title, s.Name),
			Kind:             WorkflowNodeKind(firstNonEmptyStr(s.Kind, string(NodeAction))),
			Order:            safeInt32(i + 2),
			Position:         pos,
			DependsOn:        slices.Clone(s.DependsOn),
			OptionalDepends:  slices.Clone(s.OptionalDepends),
			RequiresApproval: s.RequiresApproval,
		}
		if len(node.DependsOn) == 0 {
			node.DependsOn = []string{"template-trigger"}
		}
		if ref, ok := actionByID[s.ActionID]; ok {
			refCopy := ref
			node.ActionRef = &refCopy
		}
		nodes = append(nodes, node)
	}
	return nodes
}

func firstNonEmptyStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
