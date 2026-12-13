package workflows

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

func safeInt32(n int) int32 {
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	if n < math.MinInt32 {
		return math.MinInt32
	}
	return int32(n)
}

// CloneWorkflowGraphSpec returns a deep copy of a WorkflowGraphSpec so drafts,
// last valid snapshots, and immutable published versions never alias slices/pointers.
func CloneWorkflowGraphSpec(src *WorkflowGraphSpec) WorkflowGraphSpec {
	if src == nil {
		return WorkflowGraphSpec{}
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return *src
	}
	var dst WorkflowGraphSpec
	if err := json.Unmarshal(raw, &dst); err != nil {
		return *src
	}
	return dst
}

// ComputeWorkflowDigest computes a deterministic SHA-256 digest over the canonical graph JSON.
func ComputeWorkflowDigest(spec *WorkflowGraphSpec) string {
	normalized := CloneWorkflowGraphSpec(spec)
	if normalized.SchemaVersion == 0 {
		normalized.SchemaVersion = WorkflowDefinitionSchemaVersion
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// NewWorkflowDefinition initializes a canonical workflow definition record (valid or invalid draft).
func NewWorkflowDefinition(
	workflowID, namespace, project, actor string,
	draft *WorkflowGraphSpec,
	lookup PublishedActionLookup,
	now time.Time,
) (*WorkflowDefinitionRecord, error) {
	id := strings.TrimSpace(workflowID)
	if id == "" {
		return nil, errors.New("workflow_id is required")
	}
	cloned := CloneWorkflowGraphSpec(draft)
	if cloned.SchemaVersion == 0 {
		cloned.SchemaVersion = WorkflowDefinitionSchemaVersion
	}
	ensureNodeOrdersAndPositions(&cloned)
	validation := ValidateWorkflowGraph(&cloned, lookup)

	rec := &WorkflowDefinitionRecord{
		SchemaVersion:   WorkflowDefinitionSchemaVersion,
		WorkflowID:      id,
		Namespace:       strings.TrimSpace(namespace),
		Project:         strings.TrimSpace(project),
		DraftRevision:   1,
		Draft:           cloned,
		DraftValidation: validation,
		UpdatedAt:       now.UTC(),
		UpdatedBy:       strings.TrimSpace(actor),
		CreatedAt:       now.UTC(),
	}
	if validation.Valid {
		snap := CloneWorkflowGraphSpec(&cloned)
		rec.LastValidRevision = 1
		rec.LastValidSnapshot = &snap
	}
	return rec, nil
}

// SaveWorkflowDraft persists edits to the canonical draft with optimistic revision locking.
// Invalid drafts are retained while preserving LastValidSnapshot for safe editing recovery.
func SaveWorkflowDraft(
	rec *WorkflowDefinitionRecord,
	expectedRevision int32,
	draft *WorkflowGraphSpec,
	actor string,
	lookup PublishedActionLookup,
	now time.Time,
) error {
	if rec == nil {
		return ErrWorkflowNotFound
	}
	if expectedRevision > 0 && expectedRevision != rec.DraftRevision {
		return fmt.Errorf("%w: expected revision %d, current revision is %d", ErrDraftRevisionConflict, expectedRevision, rec.DraftRevision)
	}
	cloned := CloneWorkflowGraphSpec(draft)
	if cloned.SchemaVersion == 0 {
		cloned.SchemaVersion = WorkflowDefinitionSchemaVersion
	}
	ensureNodeOrdersAndPositions(&cloned)
	validation := ValidateWorkflowGraph(&cloned, lookup)

	rec.DraftRevision++
	rec.Draft = cloned
	rec.DraftValidation = validation
	rec.UpdatedAt = now.UTC()
	rec.UpdatedBy = strings.TrimSpace(actor)
	if validation.Valid {
		snap := CloneWorkflowGraphSpec(&cloned)
		rec.LastValidRevision = rec.DraftRevision
		rec.LastValidSnapshot = &snap
	}
	return nil
}

// PublishWorkflowVersion validates the canonical draft and appends an immutable published version.
// Existing published versions and running executions pinned to them are never modified.
func PublishWorkflowVersion(
	rec *WorkflowDefinitionRecord,
	expectedRevision int32,
	releaseNote, actor string,
	lookup PublishedActionLookup,
	now time.Time,
) (*PublishedWorkflowVersion, error) {
	if rec == nil {
		return nil, ErrWorkflowNotFound
	}
	if expectedRevision > 0 && expectedRevision != rec.DraftRevision {
		return nil, fmt.Errorf("%w: expected revision %d, current revision is %d", ErrDraftRevisionConflict, expectedRevision, rec.DraftRevision)
	}
	validation := ValidateWorkflowGraph(&rec.Draft, lookup)
	rec.DraftValidation = validation
	if !validation.Valid {
		return nil, fmt.Errorf("%w (%d diagnostic(s))", ErrWorkflowInvalidPublish, len(validation.Diagnostics))
	}

	nextVersion := int32(1)
	for i := range rec.PublishedVersions {
		if rec.PublishedVersions[i].Version >= nextVersion {
			nextVersion = rec.PublishedVersions[i].Version + 1
		}
	}
	specCopy := CloneWorkflowGraphSpec(&rec.Draft)
	ver := PublishedWorkflowVersion{
		Version:     nextVersion,
		Digest:      ComputeWorkflowDigest(&specCopy),
		PublishedAt: now.UTC(),
		PublishedBy: strings.TrimSpace(actor),
		ReleaseNote: strings.TrimSpace(releaseNote),
		Spec:        specCopy,
	}
	rec.PublishedVersions = append(rec.PublishedVersions, ver)
	rec.BasedOnVersion = nextVersion
	snap := CloneWorkflowGraphSpec(&specCopy)
	rec.LastValidRevision = rec.DraftRevision
	rec.LastValidSnapshot = &snap
	rec.UpdatedAt = now.UTC()
	rec.UpdatedBy = strings.TrimSpace(actor)
	return &ver, nil
}

// ToPinnedRunContract projects an immutable published workflow version onto the #264
// durable workflow run contract so execution runs stay decoupled from future draft edits.
func ToPinnedRunContract(
	workflowID string,
	ver *PublishedWorkflowVersion,
) (PinnedWorkflowVersion, []WorkflowStepDef, []PinnedActionRef) {
	pinned := PinnedWorkflowVersion{
		WorkflowID: workflowID,
		Version:    ver.Version,
		Digest:     ver.Digest,
		Title:      ver.Spec.Title,
	}
	condParents := indexConditionParents(ver.Spec.Nodes)
	steps := make([]WorkflowStepDef, 0, len(ver.Spec.Nodes))
	actions := make([]PinnedActionRef, 0)
	seenActions := make(map[string]bool)

	for i := range ver.Spec.Nodes {
		n := &ver.Spec.Nodes[i]
		if n.Kind == NodeGroup || n.Kind == NodeTrigger {
			continue
		}
		sd := projectNodeToRunStep(n, condParents)
		if n.ActionRef != nil {
			key := fmt.Sprintf("%s@v%d", n.ActionRef.ActionID, n.ActionRef.Version)
			if !seenActions[key] {
				seenActions[key] = true
				actions = append(actions, *n.ActionRef)
			}
		}
		steps = append(steps, sd)
	}
	return pinned, steps, actions
}

func indexConditionParents(nodes []WorkflowNodeSpec) map[string][2]string {
	condParents := make(map[string][2]string)
	for i := range nodes {
		n := &nodes[i]
		if n.Kind != NodeCondition || n.Condition == nil {
			continue
		}
		if n.Condition.TrueTarget != "" {
			condParents[n.Condition.TrueTarget] = [2]string{n.ID, string(BranchTrue)}
		}
		if n.Condition.FalseTarget != "" {
			condParents[n.Condition.FalseTarget] = [2]string{n.ID, string(BranchFalse)}
		}
		if n.Condition.UnknownTarget != "" && n.Condition.UnknownTarget != n.Condition.FalseTarget {
			condParents[n.Condition.UnknownTarget] = [2]string{n.ID, string(BranchUnknown)}
		}
	}
	return condParents
}

func projectNodeToRunStep(n *WorkflowNodeSpec, condParents map[string][2]string) WorkflowStepDef {
	sd := WorkflowStepDef{
		Name:             n.ID,
		Kind:             string(n.Kind),
		DependsOn:        slices.Clone(n.DependsOn),
		OptionalDepends:  slices.Clone(n.OptionalDepends),
		RequiresApproval: n.RequiresApproval,
	}
	if n.Kind == NodeFanIn && n.FanIn != nil {
		sd.DependsOn = slices.Clone(n.FanIn.RequiredUpstream)
		sd.OptionalDepends = slices.Clone(n.FanIn.OptionalUpstream)
	}
	if n.ActionRef != nil {
		sd.ActionID = n.ActionRef.ActionID
		sd.HasExternalSide = isMutatingEffectType(n.ActionRef.EffectType)
	}
	if parent, ok := condParents[n.ID]; ok {
		sd.BranchCondition = parent[0]
		sd.RequiredOutcome = parent[1]
	}
	return sd
}

func isMutatingEffectType(effectType string) bool {
	return strings.HasPrefix(effectType, "mutate_") || effectType == string(EffectNotify)
}

// PreviewWorkflowDraft runs a strictly non-mutating stubbed simulation of the current draft.
// External effects are always stubbed and production calls are never dispatched.
func PreviewWorkflowDraft(
	rec *WorkflowDefinitionRecord,
	branchScenario string,
	lookup PublishedActionLookup,
) WorkflowTestPreviewResult {
	scenario := normalizeBranchScenario(branchScenario)
	validation := ValidateWorkflowGraph(&rec.Draft, lookup)
	skipped := collectSkippedBranchTargets(rec.Draft.Nodes, scenario)
	steps := make([]WorkflowTestStepPreview, 0, len(rec.Draft.Nodes))
	for i := range rec.Draft.Nodes {
		n := &rec.Draft.Nodes[i]
		if n.Kind == NodeGroup {
			continue
		}
		steps = append(steps, simulatePreviewStep(n, validation.Valid, skipped[n.ID], scenario))
	}
	return WorkflowTestPreviewResult{
		WorkflowID:        rec.WorkflowID,
		DraftRevision:     rec.DraftRevision,
		Valid:             validation.Valid,
		ProductionBlocked: true,
		SafetyNotice:      WorkflowTestPreviewNotice,
		BranchScenario:    scenario,
		Steps:             steps,
		Diagnostics:       validation.Diagnostics,
	}
}

func normalizeBranchScenario(branchScenario string) string {
	scenario := strings.ToLower(strings.TrimSpace(branchScenario))
	if scenario != string(BranchTrue) && scenario != string(BranchFalse) && scenario != string(BranchUnknown) {
		return string(BranchTrue)
	}
	return scenario
}

func simulatePreviewStep(n *WorkflowNodeSpec, valid, skipped bool, scenario string) WorkflowTestStepPreview {
	effectType := ""
	mutating := false
	if n.ActionRef != nil {
		effectType = n.ActionRef.EffectType
		mutating = isMutatingEffectType(effectType)
	}
	step := WorkflowTestStepPreview{
		NodeID:        n.ID,
		Kind:          string(n.Kind),
		EffectType:    effectType,
		EffectStubbed: mutating,
	}
	switch {
	case !valid:
		step.Status = "blocked_invalid"
		step.Summary = "Draft validation failed; fix diagnostics before running."
	case skipped:
		step.Status = "skipped_branch"
		step.Summary = fmt.Sprintf("Not selected under branch scenario=%s.", scenario)
	case mutating:
		step.Status = "stubbed_ok"
		step.Summary = fmt.Sprintf("Stubbed %s effect — no live cluster mutation performed.", effectType)
	default:
		step.Status = "stubbed_ok"
		step.Summary = fmt.Sprintf("Simulated %s step with declared typed bindings.", n.Kind)
	}
	return step
}

func collectSkippedBranchTargets(nodes []WorkflowNodeSpec, activeBranch string) map[string]bool {
	skipped := make(map[string]bool)
	for i := range nodes {
		n := &nodes[i]
		if n.Kind != NodeCondition || n.Condition == nil {
			continue
		}
		targets := map[string]string{
			string(BranchTrue):    n.Condition.TrueTarget,
			string(BranchFalse):   n.Condition.FalseTarget,
			string(BranchUnknown): n.Condition.UnknownTarget,
		}
		chosen := targets[activeBranch]
		for branch, target := range targets {
			if branch != activeBranch && target != "" && target != chosen {
				skipped[target] = true
			}
		}
	}
	return skipped
}

// ProposeWorkflowDiff generates a deterministic, inspectable graph diff proposal from an
// authoring prompt. Apply edits only the draft; Test, Publish, and Run remain separate actions.
func ProposeWorkflowDiff(
	rec *WorkflowDefinitionRecord,
	prompt string,
	lookup PublishedActionLookup,
) (*WorkflowGraphDiffProposal, error) {
	if rec == nil {
		return nil, ErrWorkflowNotFound
	}
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return nil, errors.New("prompt is required to propose a workflow diff")
	}

	proposed := CloneWorkflowGraphSpec(&rec.Draft)
	lower := strings.ToLower(trimmed)
	var changes []WorkflowGraphDiffChange

	changes = append(changes, proposeMissingEvidenceBranch(&proposed, lower)...)
	changes = append(changes, proposeApprovalGateNode(&proposed, lower)...)
	changes = append(changes, proposeVerifyNode(&proposed, lower)...)
	changes = append(changes, proposeScopeTightening(&proposed, lower)...)

	if len(changes) == 0 {
		changes = append(changes, appendDefaultVerifyStep(&proposed))
	}

	ensureNodeOrdersAndPositions(&proposed)
	validation := ValidateWorkflowGraph(&proposed, lookup)

	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s", rec.WorkflowID, rec.DraftRevision, trimmed)))
	return &WorkflowGraphDiffProposal{
		ProposalID:         "prop-" + hex.EncodeToString(sum[:6]),
		WorkflowID:         rec.WorkflowID,
		BaseDraftRevision:  rec.DraftRevision,
		Prompt:             trimmed,
		Summary:            fmt.Sprintf("Proposed %d inspectable change(s) to draft revision %d (draft-only until Applied).", len(changes), rec.DraftRevision),
		Changes:            changes,
		ProposedDraft:      proposed,
		ProposedValidation: validation,
		BoundaryNotice:     AIProposalBoundaryNotice,
	}, nil
}

func proposeMissingEvidenceBranch(proposed *WorkflowGraphSpec, lower string) []WorkflowGraphDiffChange {
	if !strings.Contains(lower, "unknown") && !strings.Contains(lower, "missing") && !strings.Contains(lower, "inconclusive") {
		return nil
	}
	var changes []WorkflowGraphDiffChange
	fallbackID := "capture-investigation"
	hasFallback := hasNodeID(proposed.Nodes, fallbackID)
	for i := range proposed.Nodes {
		n := &proposed.Nodes[i]
		if n.Kind != NodeCondition || n.Condition == nil {
			continue
		}
		if n.Condition.UnknownTarget != "" && n.Condition.UnknownTarget != n.Condition.FalseTarget {
			continue
		}
		if !hasFallback {
			proposed.Nodes = append(proposed.Nodes, WorkflowNodeSpec{
				ID:        fallbackID,
				Title:     "Capture investigation evidence",
				Kind:      NodeAction,
				Order:     safeInt32(len(proposed.Nodes) + 1),
				Position:  NodePosition{X: n.Position.X + 260, Y: n.Position.Y + 130, Manual: true},
				DependsOn: []string{n.ID},
				ActionRef: &PinnedActionRef{
					ActionID:               "capture-casebook",
					Version:                1,
					Digest:                 "sha256:capture-casebook-v1",
					ImplementationIdentity: "native/capture-casebook@v1",
					EffectType:             string(EffectRead),
				},
				Bindings: []NodeInputBinding{{
					InputName:        "evidence",
					ExpectedType:     FieldArray,
					Required:         true,
					SourceNodeID:     n.ID,
					SourceOutputName: "evidence",
					SourceOutputType: FieldArray,
				}},
			})
			hasFallback = true
			changes = append(changes,
				WorkflowGraphDiffChange{
					Category:  "node",
					Operation: "add",
					TargetID:  fallbackID,
					Summary:   "Add read-only Capture investigation step for missing/unknown evidence",
					Detail:    "Pinned action capture-casebook@v1; handles three-valued unknown branch without mutating target.",
					RiskLevel: "read",
				},
				WorkflowGraphDiffChange{
					Category:  "binding",
					Operation: "add",
					TargetID:  fallbackID + ".evidence",
					Summary:   fmt.Sprintf("Bind %s.evidence (array) <- %s.evidence", fallbackID, n.ID),
					RiskLevel: "read",
				},
			)
		}
		n.Condition.UnknownTarget = fallbackID
		n.Condition.UnknownLabel = "Needs evidence"
		changes = append(changes, WorkflowGraphDiffChange{
			Category:  "node",
			Operation: "update",
			TargetID:  n.ID,
			Summary:   fmt.Sprintf("Route %s unknown outcome explicitly to %s", n.ID, fallbackID),
			Detail:    "Separates unknown/missing evidence from false branch.",
			RiskLevel: "read",
		})
	}
	return changes
}

func proposeApprovalGateNode(proposed *WorkflowGraphSpec, lower string) []WorkflowGraphDiffChange {
	if !strings.Contains(lower, "approval") && !strings.Contains(lower, "review") && !strings.Contains(lower, "preflight") {
		return nil
	}
	waitID := "review-change"
	if hasNodeID(proposed.Nodes, waitID) {
		return nil
	}
	deps := parentDeps(proposed.Nodes)
	proposed.Nodes = append(proposed.Nodes, WorkflowNodeSpec{
		ID:               waitID,
		Title:            "Review change before dispatch",
		Kind:             NodeWait,
		Order:            safeInt32(len(proposed.Nodes) + 1),
		Position:         NodePosition{X: 320, Y: safeInt32(len(proposed.Nodes)*120 + 80), Manual: true},
		DependsOn:        deps,
		RequiresApproval: true,
	})
	return []WorkflowGraphDiffChange{
		{
			Category:  "node",
			Operation: "add",
			TargetID:  waitID,
			Summary:   "Insert human review wait step before mutating dispatch",
			Detail:    "Requires explicit approval resume token before downstream mutations execute.",
			RiskLevel: "low",
		},
		{
			Category:  "effect",
			Operation: "update",
			TargetID:  waitID,
			Summary:   "Gate mutating workflow branch behind operator review & preflight revalidation",
			RiskLevel: "low",
		},
	}
}

func proposeVerifyNode(proposed *WorkflowGraphSpec, lower string) []WorkflowGraphDiffChange {
	if !strings.Contains(lower, "verify") && !strings.Contains(lower, "rollback") && !strings.Contains(lower, "post-check") {
		return nil
	}
	verifyID := "verify-outcome"
	if hasNodeID(proposed.Nodes, verifyID) {
		return nil
	}
	deps := parentDeps(proposed.Nodes)
	proposed.Nodes = append(proposed.Nodes, WorkflowNodeSpec{
		ID:        verifyID,
		Title:     "Verify post-change outcome",
		Kind:      NodeVerify,
		Order:     safeInt32(len(proposed.Nodes) + 1),
		Position:  NodePosition{X: 320, Y: safeInt32(len(proposed.Nodes)*120 + 80), Manual: true},
		DependsOn: deps,
		ActionRef: &PinnedActionRef{
			ActionID:               "verify-slo-recovery",
			Version:                1,
			Digest:                 "sha256:verify-slo-recovery-v1",
			ImplementationIdentity: "native/verify-slo-recovery@v1",
			EffectType:             string(EffectRead),
		},
	})
	return []WorkflowGraphDiffChange{
		{
			Category:  "node",
			Operation: "add",
			TargetID:  verifyID,
			Summary:   "Add post-change SLO verification step (verify-slo-recovery@v1)",
			RiskLevel: "read",
		},
		{
			Category:  "effect",
			Operation: "add",
			TargetID:  verifyID,
			Summary:   "Read-only verification separates action completion from incident recovery",
			RiskLevel: "read",
		},
	}
}

func parentDeps(nodes []WorkflowNodeSpec) []string {
	if parentID := lastNonGroupNodeID(nodes); parentID != "" {
		return []string{parentID}
	}
	return nil
}

func proposeScopeTightening(proposed *WorkflowGraphSpec, lower string) []WorkflowGraphDiffChange {
	if !strings.Contains(lower, "namespace") && !strings.Contains(lower, "scope") && !strings.Contains(lower, "production") {
		return nil
	}
	targetNS := "production"
	if strings.Contains(lower, "staging") {
		targetNS = "staging"
	}
	for i := range proposed.Nodes {
		n := &proposed.Nodes[i]
		if n.Kind == NodeAction || n.Kind == NodeAgent || n.Kind == NodeVerify {
			if !slices.Contains(n.ScopeNamespaces, targetNS) {
				n.ScopeNamespaces = append(n.ScopeNamespaces, targetNS)
				return []WorkflowGraphDiffChange{{
					Category:  "scope",
					Operation: "update",
					TargetID:  n.ID,
					Summary:   fmt.Sprintf("Restrict %s allowed namespace scope to %q", n.ID, targetNS),
					RiskLevel: "low",
				}}
			}
		}
	}
	return nil
}

func appendDefaultVerifyStep(proposed *WorkflowGraphSpec) WorkflowGraphDiffChange {
	id := fmt.Sprintf("verify-step-%d", len(proposed.Nodes)+1)
	proposed.Nodes = append(proposed.Nodes, WorkflowNodeSpec{
		ID:        id,
		Title:     "Verify workflow health",
		Kind:      NodeVerify,
		Order:     safeInt32(len(proposed.Nodes) + 1),
		Position:  NodePosition{X: 320, Y: safeInt32(len(proposed.Nodes)*120 + 80), Manual: true},
		DependsOn: parentDeps(proposed.Nodes),
		ActionRef: &PinnedActionRef{
			ActionID:               "verify-slo-recovery",
			Version:                1,
			Digest:                 "sha256:verify-slo-recovery-v1",
			ImplementationIdentity: "native/verify-slo-recovery@v1",
			EffectType:             string(EffectRead),
		},
	})
	return WorkflowGraphDiffChange{
		Category:  "node",
		Operation: "add",
		TargetID:  id,
		Summary:   "Append read-only verification node verify-slo-recovery@v1",
		Detail:    "Draft-only proposal; inspect bindings and effect scope before Applying.",
		RiskLevel: "read",
	}
}

func ensureNodeOrdersAndPositions(spec *WorkflowGraphSpec) {
	for i := range spec.Nodes {
		n := &spec.Nodes[i]
		if n.Order <= 0 {
			n.Order = safeInt32(i + 1)
		}
		if !n.Position.Manual && n.Position.X == 0 && n.Position.Y == 0 {
			n.Position = NodePosition{
				X:      280,
				Y:      safeInt32(i*128 + 40),
				Manual: false,
			}
		}
	}
}

func hasNodeID(nodes []WorkflowNodeSpec, id string) bool {
	for i := range nodes {
		if nodes[i].ID == id {
			return true
		}
	}
	return false
}

func lastNonGroupNodeID(nodes []WorkflowNodeSpec) string {
	for i := len(nodes) - 1; i >= 0; i-- {
		if nodes[i].Kind != NodeGroup && nodes[i].ID != "" {
			return nodes[i].ID
		}
	}
	return ""
}
