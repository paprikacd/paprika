package workflows

import (
	"errors"
	"testing"
	"time"
)

func sampleValidWorkflowSpec() WorkflowGraphSpec {
	return WorkflowGraphSpec{
		SchemaVersion: WorkflowDefinitionSchemaVersion,
		Title:         "Canary recovery",
		Description:   "Investigate canary regression, verify plan readiness, and apply guarded recovery.",
		TriggerPolicy: TriggerPolicy{
			IncidentCoalescing:  CoalesceOpen,
			ResourceConcurrency: ConcurrencyForbidOverlap,
		},
		Nodes: []WorkflowNodeSpec{
			{
				ID:       "incident-trigger",
				Title:    "Incident trigger",
				Kind:     NodeTrigger,
				Order:    1,
				Position: NodePosition{X: 280, Y: 36, Manual: true},
				DeclaredOutputs: []ActionFieldSpec{
					{Name: "resourceRef", Type: FieldResourceRef},
				},
			},
			{
				ID:        "release-diff",
				Title:     "Release diff",
				Kind:      NodeAction,
				Order:     2,
				Position:  NodePosition{X: 120, Y: 164, Manual: true},
				DependsOn: []string{"incident-trigger"},
				ActionRef: &PinnedActionRef{
					ActionID:               "inspect-release-diff",
					Version:                2,
					Digest:                 "sha256:release-diff-v2",
					ImplementationIdentity: "native/inspect-release-diff@v2",
					EffectType:             string(EffectRead),
				},
				Bindings: []NodeInputBinding{{
					InputName:        "target",
					ExpectedType:     FieldResourceRef,
					Required:         true,
					SourceNodeID:     "incident-trigger",
					SourceOutputName: "resourceRef",
					SourceOutputType: FieldResourceRef,
				}},
				DeclaredOutputs: []ActionFieldSpec{{Name: "evidence", Type: FieldArray}},
			},
			{
				ID:        "trace-waits",
				Title:     "Trace waits",
				Kind:      NodeAction,
				Order:     3,
				Position:  NodePosition{X: 440, Y: 164, Manual: true},
				DependsOn: []string{"incident-trigger"},
				ActionRef: &PinnedActionRef{
					ActionID:               "query-trace-waits",
					Version:                1,
					Digest:                 "sha256:trace-waits-v1",
					ImplementationIdentity: "native/query-trace-waits@v1",
					EffectType:             string(EffectRead),
				},
				DeclaredOutputs: []ActionFieldSpec{{Name: "spans", Type: FieldArray}},
			},
			{
				ID:       "collect-evidence",
				Title:    "Collect evidence",
				Kind:     NodeFanIn,
				Order:    4,
				Position: NodePosition{X: 280, Y: 292, Manual: true},
				FanIn: &FanInNodeConfig{
					RequiredUpstream:    []string{"release-diff"},
					OptionalUpstream:    []string{"trace-waits"},
					MinRequiredEvidence: 1,
				},
				DeclaredOutputs: []ActionFieldSpec{{Name: "bundle", Type: FieldArray}},
			},
			{
				ID:        "investigate-cause",
				Title:     "Investigate cause",
				Kind:      NodeAgent,
				Order:     5,
				Position:  NodePosition{X: 280, Y: 420, Manual: true},
				DependsOn: []string{"collect-evidence"},
				AgentConfig: &AgentNodeConfig{
					Goal:              "Explain regression and propose a safe recovery plan.",
					MaxToolCalls:      12,
					MaxIterations:     3,
					MaxDurationSec:    90,
					OnMissingEvidence: "capture-investigation",
				},
				Bindings: []NodeInputBinding{{
					InputName:        "evidence",
					ExpectedType:     FieldArray,
					Required:         true,
					SourceNodeID:     "collect-evidence",
					SourceOutputName: "bundle",
					SourceOutputType: FieldArray,
				}},
				DeclaredOutputs: []ActionFieldSpec{{Name: "planReady", Type: FieldBoolean}},
			},
			{
				ID:        "plan-ready",
				Title:     "Plan ready?",
				Kind:      NodeCondition,
				Order:     6,
				Position:  NodePosition{X: 280, Y: 548, Manual: true},
				DependsOn: []string{"investigate-cause"},
				Condition: &ConditionNodeConfig{
					Expression:    "investigate-cause.planReady == true",
					TrueTarget:    "prepare-recovery",
					FalseTarget:   "close-no-change",
					UnknownTarget: "capture-investigation",
					UnknownLabel:  "Needs evidence",
				},
			},
			{
				ID:        "prepare-recovery",
				Title:     "Prepare recovery",
				Kind:      NodeAction,
				Order:     7,
				Position:  NodePosition{X: 90, Y: 688, Manual: true},
				DependsOn: []string{"plan-ready"},
				ActionRef: &PinnedActionRef{
					ActionID:               "apply-config-change",
					Version:                3,
					Digest:                 "sha256:apply-config-v3",
					ImplementationIdentity: "native/apply-config@v3",
					EffectType:             string(EffectMutateConfig),
				},
			},
			{
				ID:        "close-no-change",
				Title:     "Record no change",
				Kind:      NodeAction,
				Order:     8,
				Position:  NodePosition{X: 280, Y: 688, Manual: true},
				DependsOn: []string{"plan-ready"},
				ActionRef: &PinnedActionRef{
					ActionID:               "record-note",
					Version:                1,
					Digest:                 "sha256:record-note-v1",
					ImplementationIdentity: "native/record-note@v1",
					EffectType:             string(EffectRead),
				},
			},
			{
				ID:        "capture-investigation",
				Title:     "Capture investigation",
				Kind:      NodeAction,
				Order:     9,
				Position:  NodePosition{X: 470, Y: 688, Manual: true},
				DependsOn: []string{"plan-ready"},
				ActionRef: &PinnedActionRef{
					ActionID:               "capture-casebook",
					Version:                1,
					Digest:                 "sha256:capture-casebook-v1",
					ImplementationIdentity: "native/capture-casebook@v1",
					EffectType:             string(EffectRead),
				},
			},
		},
	}
}

func TestValidateWorkflowGraphComprehensive(t *testing.T) {
	t.Parallel()

	spec := sampleValidWorkflowSpec()
	res := ValidateWorkflowGraph(&spec, nil)
	if !res.Valid {
		t.Fatalf("expected valid workflow graph, got diagnostics: %+v", res.Diagnostics)
	}

	// 1. Cycle detection.
	cyclic := CloneWorkflowGraphSpec(&spec)
	cyclic.Nodes[0].DependsOn = []string{"prepare-recovery"}
	cycleRes := ValidateWorkflowGraph(&cyclic, nil)
	if cycleRes.Valid || !hasDiagCode(cycleRes.Diagnostics, "workflow_cycle") {
		t.Fatalf("expected workflow_cycle diagnostic, got: %+v", cycleRes.Diagnostics)
	}

	// 2. Typed binding mismatch (FieldArray wired into FieldInteger).
	badBind := CloneWorkflowGraphSpec(&spec)
	badBind.Nodes[4].Bindings[0].ExpectedType = FieldInteger
	bindRes := ValidateWorkflowGraph(&badBind, nil)
	if bindRes.Valid || !hasDiagCode(bindRes.Diagnostics, "incompatible_binding_type") {
		t.Fatalf("expected incompatible_binding_type diagnostic, got: %+v", bindRes.Diagnostics)
	}

	// 3. Collapsed unknown into false without explicit acknowledgement or distinct target.
	collapsed := CloneWorkflowGraphSpec(&spec)
	collapsed.Nodes[5].Condition.UnknownTarget = "close-no-change"
	collapsed.Nodes[5].Condition.UnknownLabel = ""
	condRes := ValidateWorkflowGraph(&collapsed, nil)
	if condRes.Valid || !hasDiagCode(condRes.Diagnostics, "collapsed_unknown_into_false") {
		t.Fatalf("expected collapsed_unknown_into_false diagnostic, got: %+v", condRes.Diagnostics)
	}

	// 4. Fan-in missing required upstream evidence.
	badFanIn := CloneWorkflowGraphSpec(&spec)
	badFanIn.Nodes[3].FanIn.RequiredUpstream = nil
	fanRes := ValidateWorkflowGraph(&badFanIn, nil)
	if fanRes.Valid || !hasDiagCode(fanRes.Diagnostics, "missing_fanin_required_evidence") {
		t.Fatalf("expected missing_fanin_required_evidence diagnostic, got: %+v", fanRes.Diagnostics)
	}

	// 5. Unpinned action version.
	unpinned := CloneWorkflowGraphSpec(&spec)
	unpinned.Nodes[1].ActionRef.Version = 0
	pinRes := ValidateWorkflowGraph(&unpinned, nil)
	if pinRes.Valid || !hasDiagCode(pinRes.Diagnostics, "unpinned_action_version") {
		t.Fatalf("expected unpinned_action_version diagnostic, got: %+v", pinRes.Diagnostics)
	}
}

func TestDraftPersistenceRevisionGuardLastValidAndImmutablePublish(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

	spec := sampleValidWorkflowSpec()
	rec, err := NewWorkflowDefinition("canary-recovery", "default", "checkout", "alice", &spec, nil, now)
	if err != nil {
		t.Fatalf("NewWorkflowDefinition: %v", err)
	}
	if rec.LastValidSnapshot == nil || rec.LastValidRevision != 1 {
		t.Fatalf("expected LastValidSnapshot at revision 1")
	}

	// Publish immutable v1.
	v1, err := PublishWorkflowVersion(rec, 1, "Initial canary recovery", "alice", nil, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("PublishWorkflowVersion: %v", err)
	}
	if v1.Version != 1 || v1.Digest == "" {
		t.Fatalf("expected published v1 with digest, got %+v", v1)
	}

	// Save an INVALID draft — must succeed (retain invalid work) AND preserve LastValidSnapshot!
	broken := CloneWorkflowGraphSpec(&rec.Draft)
	broken.Nodes[5].Condition.UnknownTarget = ""
	if saveErr := SaveWorkflowDraft(rec, 1, &broken, "bob", nil, now.Add(2*time.Minute)); saveErr != nil {
		t.Fatalf("SaveWorkflowDraft (invalid draft): %v", saveErr)
	}
	if rec.DraftRevision != 2 || rec.DraftValidation.Valid {
		t.Fatalf("expected invalid draft at revision 2, got rev=%d valid=%v", rec.DraftRevision, rec.DraftValidation.Valid)
	}
	if rec.LastValidRevision != 1 || rec.LastValidSnapshot == nil {
		t.Fatalf("expected LastValidSnapshot retained at revision 1")
	}

	// Optimistic concurrency guard must reject stale expected_revision.
	err = SaveWorkflowDraft(rec, 1, &broken, "carol", nil, now.Add(3*time.Minute))
	if !errors.Is(err, ErrDraftRevisionConflict) {
		t.Fatalf("expected ErrDraftRevisionConflict, got %v", err)
	}

	// Publishing an invalid draft must be rejected.
	_, err = PublishWorkflowVersion(rec, 2, "should fail", "bob", nil, now.Add(4*time.Minute))
	if !errors.Is(err, ErrWorkflowInvalidPublish) {
		t.Fatalf("expected ErrWorkflowInvalidPublish, got %v", err)
	}

	// Immutable v1 must be completely untouched by invalid draft edits.
	if rec.PublishedVersions[0].Spec.Nodes[5].Condition.UnknownTarget != "capture-investigation" {
		t.Fatalf("draft edit mutated published v1!")
	}

	// Project v1 into #264 pinned run contract.
	pinned, steps, actions := ToPinnedRunContract(rec.WorkflowID, &rec.PublishedVersions[0])
	if pinned.Version != 1 || pinned.Digest != v1.Digest || len(steps) == 0 || len(actions) == 0 {
		t.Fatalf("unexpected pinned run contract: pinned=%+v steps=%d actions=%d", pinned, len(steps), len(actions))
	}
}

func TestAIProposalAndStubbedTestPreviewBoundaries(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

	broken := sampleValidWorkflowSpec()
	broken.Nodes[5].Condition.UnknownTarget = "close-no-change"
	broken.Nodes[5].Condition.UnknownLabel = ""
	rec, err := NewWorkflowDefinition("canary-recovery", "default", "checkout", "alice", &broken, nil, now)
	if err != nil {
		t.Fatalf("NewWorkflowDefinition: %v", err)
	}

	// AI proposal adds review wait + fixes unknown branch + scope without mutating saved draft!
	prop, err := ProposeWorkflowDiff(rec, "Add missing evidence branch, approval review gate, and restrict scope to production namespace", nil)
	if err != nil {
		t.Fatalf("ProposeWorkflowDiff: %v", err)
	}
	if len(prop.Changes) < 3 {
		t.Fatalf("expected multi-category diff changes, got %+v", prop.Changes)
	}
	if rec.Draft.Nodes[5].Condition.UnknownTarget != "close-no-change" {
		t.Fatalf("ProposeWorkflowDiff must not mutate draft before explicit Apply")
	}

	// Test preview stubs all mutations and never dispatches production calls.
	validSpec := sampleValidWorkflowSpec()
	validRec, err := NewWorkflowDefinition("canary-recovery", "default", "checkout", "alice", &validSpec, nil, now)
	if err != nil {
		t.Fatalf("NewWorkflowDefinition valid: %v", err)
	}
	preview := PreviewWorkflowDraft(validRec, "unknown", nil)
	if !preview.ProductionBlocked || !preview.Valid {
		t.Fatalf("expected valid stubbed preview with productionBlocked=true, got %+v", preview)
	}
	foundUnknownStep := false
	for _, s := range preview.Steps {
		if s.NodeID == "capture-investigation" && s.Status == "stubbed_ok" {
			foundUnknownStep = true
		}
		if s.NodeID == "prepare-recovery" && s.Status != "skipped_branch" {
			t.Fatalf("expected prepare-recovery skipped under unknown scenario, got %+v", s)
		}
	}
	if !foundUnknownStep {
		t.Fatalf("expected capture-investigation active under unknown branch scenario")
	}
}

func hasDiagCode(diags []ValidationDiagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}
