package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/workflows"
)

func newTestWorkflowDefServer(t *testing.T) *WorkflowPlatformServer {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1: %v", err)
	}
	k8s := fake.NewClientBuilder().WithScheme(scheme).Build()
	base := NewPaprikaServer(k8s, nil, WithClock(clock.NewFake(time.Date(2026, 12, 13, 9, 30, 0, 0, time.UTC))))
	return NewWorkflowPlatformServer(base)
}

func sampleWorkflowDraftProto() *workflowsv1.WorkflowGraphSpecProto {
	return &workflowsv1.WorkflowGraphSpecProto{
		SchemaVersion: 1,
		Title:         "Canary recovery",
		Description:   "Investigate canary regression and apply guarded recovery.",
		TriggerPolicy: &workflowsv1.WorkflowTriggerPolicyProto{
			IncidentCoalescing:  "coalesce_open",
			ResourceConcurrency: "forbid_overlap",
		},
		Nodes: []*workflowsv1.WorkflowNodeSpecProto{
			{
				Id:       "incident-trigger",
				Title:    "Incident trigger",
				Kind:     "trigger",
				Order:    1,
				Position: &workflowsv1.NodePositionProto{X: 280, Y: 40, Manual: true},
				DeclaredOutputs: []*workflowsv1.DeclaredOutputFieldProto{
					{Name: "resourceRef", Type: "resource_ref"},
				},
			},
			{
				Id:        "collect-diff",
				Title:     "Release diff",
				Kind:      "action",
				Order:     2,
				Position:  &workflowsv1.NodePositionProto{X: 280, Y: 170, Manual: true},
				DependsOn: []string{"incident-trigger"},
				ActionRef: &workflowsv1.PinnedActionAllowlistEntry{
					ActionId: "inspect-release-diff", Version: 2, Digest: "sha256:release-diff-v2", EffectType: "read",
				},
				Bindings: []*workflowsv1.NodeInputBindingProto{{
					InputName: "target", ExpectedType: "resource_ref", Required: true,
					SourceNodeId: "incident-trigger", SourceOutputName: "resourceRef", SourceOutputType: "resource_ref",
				}},
			},
			{
				Id:        "plan-ready",
				Title:     "Plan ready?",
				Kind:      "condition",
				Order:     3,
				Position:  &workflowsv1.NodePositionProto{X: 280, Y: 300, Manual: true},
				DependsOn: []string{"collect-diff"},
				Condition: &workflowsv1.ConditionNodeConfigProto{
					Expression:    "collect-diff.ready == true",
					TrueTarget:    "apply-config",
					FalseTarget:   "record-noop",
					UnknownTarget: "capture-evidence",
					UnknownLabel:  "Needs evidence",
				},
			},
			{
				Id:        "apply-config",
				Title:     "Apply configuration",
				Kind:      "action",
				Order:     4,
				Position:  &workflowsv1.NodePositionProto{X: 110, Y: 440, Manual: true},
				DependsOn: []string{"plan-ready"},
				ActionRef: &workflowsv1.PinnedActionAllowlistEntry{
					ActionId: "apply-config-change", Version: 1, Digest: "sha256:apply-v1", EffectType: "mutate_config",
				},
			},
			{
				Id:        "record-noop",
				Title:     "Record no change",
				Kind:      "action",
				Order:     5,
				Position:  &workflowsv1.NodePositionProto{X: 280, Y: 440, Manual: true},
				DependsOn: []string{"plan-ready"},
				ActionRef: &workflowsv1.PinnedActionAllowlistEntry{
					ActionId: "record-note", Version: 1, Digest: "sha256:note-v1", EffectType: "read",
				},
			},
			{
				Id:        "capture-evidence",
				Title:     "Capture investigation",
				Kind:      "action",
				Order:     6,
				Position:  &workflowsv1.NodePositionProto{X: 450, Y: 440, Manual: true},
				DependsOn: []string{"plan-ready"},
				ActionRef: &workflowsv1.PinnedActionAllowlistEntry{
					ActionId: "capture-casebook", Version: 1, Digest: "sha256:casebook-v1", EffectType: "read",
				},
			},
		},
	}
}

func TestWorkflowDefinitionsLifecycleHandler(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newTestWorkflowDefServer(t)

	// 1. Empty list never fabricates demo workflows.
	emptyRes, err := srv.ListWorkflowDefinitions(ctx, connect.NewRequest(&workflowsv1.ListWorkflowDefinitionsRequest{
		Namespace: "default",
	}))
	if err != nil {
		t.Fatalf("ListWorkflowDefinitions empty: %v", err)
	}
	if len(emptyRes.Msg.GetWorkflows()) != 0 {
		t.Fatalf("expected 0 workflows initially, got %d", len(emptyRes.Msg.GetWorkflows()))
	}

	// 2. Save valid initial draft and publish immutable v1.
	saveRes, err := srv.SaveWorkflowDraft(ctx, connect.NewRequest(&workflowsv1.SaveWorkflowDraftRequest{
		Namespace:  "default",
		Project:    "checkout",
		WorkflowId: "canary-recovery",
		Draft:      sampleWorkflowDraftProto(),
	}))
	if err != nil {
		t.Fatalf("SaveWorkflowDraft: %v", err)
	}
	if saveRes.Msg.GetConflict() || !saveRes.Msg.GetWorkflow().GetDraftValidation().GetValid() {
		t.Fatalf("expected valid non-conflict draft, got %+v", saveRes.Msg)
	}

	pubRes, err := srv.PublishWorkflowVersion(ctx, connect.NewRequest(&workflowsv1.PublishWorkflowVersionRequest{
		Namespace:        "default",
		Project:          "checkout",
		WorkflowId:       "canary-recovery",
		ExpectedRevision: 1,
		ReleaseNote:      "First immutable version",
	}))
	if err != nil {
		t.Fatalf("PublishWorkflowVersion: %v", err)
	}
	if pubRes.Msg.GetPublished().GetVersion() != 1 || pubRes.Msg.GetPublished().GetDigest() == "" {
		t.Fatalf("expected published v1 with digest, got %+v", pubRes.Msg.GetPublished())
	}

	// 3. Save INVALID draft — retains invalid work while keeping LastValidSnapshot at rev 1.
	invalidDraft := sampleWorkflowDraftProto()
	invalidDraft.Nodes[2].Condition.UnknownTarget = ""
	invalidSave, err := srv.SaveWorkflowDraft(ctx, connect.NewRequest(&workflowsv1.SaveWorkflowDraftRequest{
		Namespace:        "default",
		Project:          "checkout",
		WorkflowId:       "canary-recovery",
		ExpectedRevision: 1,
		Draft:            invalidDraft,
	}))
	if err != nil {
		t.Fatalf("SaveWorkflowDraft invalid: %v", err)
	}
	if invalidSave.Msg.GetWorkflow().GetDraftValidation().GetValid() {
		t.Fatalf("expected invalid draft diagnostics")
	}
	if invalidSave.Msg.GetWorkflow().GetLastValidRevision() != 1 || invalidSave.Msg.GetWorkflow().GetLastValidSnapshot() == nil {
		t.Fatalf("expected last valid snapshot retained at rev 1")
	}

	// 4. Optimistic concurrency conflict returns structured conflict response for recovery.
	conflictRes, err := srv.SaveWorkflowDraft(ctx, connect.NewRequest(&workflowsv1.SaveWorkflowDraftRequest{
		Namespace:        "default",
		Project:          "checkout",
		WorkflowId:       "canary-recovery",
		ExpectedRevision: 1,
		Draft:            sampleWorkflowDraftProto(),
	}))
	if err != nil {
		t.Fatalf("SaveWorkflowDraft conflict: %v", err)
	}
	if !conflictRes.Msg.GetConflict() || conflictRes.Msg.GetServerRevision() != 2 {
		t.Fatalf("expected conflict at server_revision=2, got %+v", conflictRes.Msg)
	}
}

func TestWorkflowDefinitionsProposeAndTestPreviewHandler(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newTestWorkflowDefServer(t)

	invalidDraft := sampleWorkflowDraftProto()
	invalidDraft.Nodes[2].Condition.UnknownTarget = ""
	if _, err := srv.SaveWorkflowDraft(ctx, connect.NewRequest(&workflowsv1.SaveWorkflowDraftRequest{
		Namespace:  "default",
		Project:    "checkout",
		WorkflowId: "canary-recovery",
		Draft:      invalidDraft,
	})); err != nil {
		t.Fatalf("SaveWorkflowDraft seed: %v", err)
	}

	// AI proposal proposes inspectable changes without modifying the persisted draft.
	propRes, err := srv.ProposeWorkflowDiff(ctx, connect.NewRequest(&workflowsv1.ProposeWorkflowDiffRequest{
		Namespace:  "default",
		Project:    "checkout",
		WorkflowId: "canary-recovery",
		Prompt:     "Add missing evidence unknown path and approval review gate",
	}))
	if err != nil {
		t.Fatalf("ProposeWorkflowDiff: %v", err)
	}
	if len(propRes.Msg.GetChanges()) == 0 || propRes.Msg.GetBoundaryNotice() != workflows.AIProposalBoundaryNotice {
		t.Fatalf("unexpected AI proposal: %+v", propRes.Msg)
	}

	// TestWorkflowDraft blocks production calls and stubs mutating actions.
	testRes, err := srv.TestWorkflowDraft(ctx, connect.NewRequest(&workflowsv1.TestWorkflowDraftRequest{
		Namespace:      "default",
		Project:        "checkout",
		WorkflowId:     "canary-recovery",
		BranchScenario: "true",
		DraftOverride:  sampleWorkflowDraftProto(),
	}))
	if err != nil {
		t.Fatalf("TestWorkflowDraft: %v", err)
	}
	if !testRes.Msg.GetProductionBlocked() || !testRes.Msg.GetValid() {
		t.Fatalf("expected valid stubbed test preview, got %+v", testRes.Msg)
	}
}
