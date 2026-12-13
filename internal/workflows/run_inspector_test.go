package workflows

import (
	"testing"
	"time"
)

func seedPinnedRunFixture(t *testing.T, now time.Time) (*RunStore, *WorkflowRun, *WorkflowDefinitionRecord) {
	t.Helper()
	spec := sampleValidWorkflowSpec()
	defRec, err := NewWorkflowDefinition("canary-recovery", "commerce", "checkout", "alice", &spec, nil, now)
	if err != nil {
		t.Fatalf("NewWorkflowDefinition: %v", err)
	}
	v1, err := PublishWorkflowVersion(defRec, 1, "v1", "alice", nil, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("PublishWorkflowVersion: %v", err)
	}
	draft2 := CloneWorkflowGraphSpec(&defRec.Draft)
	draft2.Title = "Canary recovery v2 draft (should not mutate v1 runs)"
	if saveErr := SaveWorkflowDraft(defRec, 1, &draft2, "bob", nil, now.Add(2*time.Minute)); saveErr != nil {
		t.Fatalf("SaveWorkflowDraft: %v", saveErr)
	}

	pinned, steps, actions := ToPinnedRunContract(defRec.WorkflowID, v1)
	store, err := OpenRunStore(RunStoreOptions{Now: func() time.Time { return now.Add(3 * time.Minute) }})
	if err != nil {
		t.Fatalf("OpenRunStore: %v", err)
	}
	sub, err := store.SubmitTrigger(&SubmitTriggerRequest{
		Namespace:      "commerce",
		Project:        "checkout",
		Application:    "checkout-api",
		PinnedWorkflow: pinned,
		PinnedActions:  actions,
		TriggerPolicy:  TriggerPolicy{IncidentCoalescing: CoalesceOpen, ResourceConcurrency: ConcurrencyForbidOverlap},
		Trigger:        TriggerDelivery{SourceEventID: "evt-1", TriggerID: "inc-284", ReceivedAt: now.Add(3 * time.Minute)},
		Steps:          steps,
		WorkerID:       "worker-1",
	})
	if err != nil {
		t.Fatalf("SubmitTrigger: %v", err)
	}
	if _, waitErr := store.OpenWait(sub.Run.RunID, "prepare-recovery", sub.Run.Lease.FenceEpoch, WaitHumanReview, nil, "review-plan-42", `{"plan":"plan-42"}`); waitErr != nil {
		t.Fatalf("OpenWait: %v", waitErr)
	}
	run, _ := store.GetRun(sub.Run.RunID)
	return store, run, defRec
}

func TestRunInspectorViewPreservesPinnedPositionsAndCompleteness(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC)
	_, run, defRec := seedPinnedRunFixture(t, now)

	linked := []LinkedArtifactState{
		{Kind: "casebook_capture", ID: "cb-284", Title: "INC-284 capture", AttestationState: "captured", ExecutionState: string(run.Phase), RecoveryState: "not_evaluated"},
		{Kind: "evidence_checklist", ID: "chk-284", Title: "Canary checklist", AttestationState: "attested_4_of_4", ExecutionState: string(run.Phase), RecoveryState: "not_evaluated"},
	}
	view, err := BuildRunInspectorView(run, defRec, nil, linked, 1, "", true)
	if err != nil {
		t.Fatalf("BuildRunInspectorView: %v", err)
	}
	if view.DispatchedLiveCalls != 0 || view.NewerDraftRevision != 2 || view.PinnedWorkflow.Version != 1 {
		t.Fatalf("unexpected inspector isolation: %+v", view)
	}
	if !view.AvailableActions.CanResumeWait || !view.AvailableActions.CanPause {
		t.Fatalf("expected runtime-derived CanResumeWait and CanPause, got %+v", view.AvailableActions)
	}
	if view.JournalPage.Completeness != "partial" || view.JournalPage.NextPageToken == "" {
		t.Fatalf("expected paged journal with completeness=partial, got %+v", view.JournalPage)
	}

	foundReleaseDiff := false
	for i := range view.Nodes {
		if view.Nodes[i].StepName == "release-diff" {
			foundReleaseDiff = true
			if !view.Nodes[i].Position.Manual || view.Nodes[i].Position.X != 120 || view.Nodes[i].Position.Y != 164 {
				t.Fatalf("expected authored coordinates (120,164), got %+v", view.Nodes[i].Position)
			}
		}
	}
	if !foundReleaseDiff {
		t.Fatalf("release-diff node missing from inspector view")
	}
}

func TestRunInspectorTestForkAndTemplatePromotionSeparation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC)
	store, run, defRec := seedPinnedRunFixture(t, now)

	testRes, err := TestRecordedRunInputs(run)
	if err != nil || !testRes.ProductionBlocked || testRes.DispatchedLive != 0 {
		t.Fatalf("expected stubbed recorded-input test, got %+v err=%v", testRes, err)
	}

	forked, err := ForkWorkflowRunFromHistory(store, run, "run-1843-fork-1", "alice", now.Add(4*time.Minute))
	if err != nil {
		t.Fatalf("ForkWorkflowRunFromHistory: %v", err)
	}
	if forked.RunID == run.RunID || forked.Invocations[0].InvocationID == run.Invocations[0].InvocationID {
		t.Fatalf("fork must assign fresh run and invocation identities")
	}

	promo, err := PromoteRunToTemplateDraft(run, defRec, "canary-recovery-template", "", "alice", now.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("PromoteRunToTemplateDraft: %v", err)
	}
	if promo.Published || promo.AutoEnabled || promo.DraftRevision != 1 || len(promo.Definition.PublishedVersions) != 0 {
		t.Fatalf("template promotion must create unpublished disabled draft, got %+v", promo)
	}
}
