package workflows

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/journal"
)

func sampleTriggerRequest(sourceEventID, triggerID, incidentID string) *SubmitTriggerRequest {
	return &SubmitTriggerRequest{
		Namespace:   "commerce",
		Project:     "payments",
		Application: "checkout-api",
		ScopeLabel:  "checkout-api · Production / omega",
		PinnedWorkflow: PinnedWorkflowVersion{
			WorkflowID: "canary-recovery",
			Version:    7,
			Digest:     "sha256:wf7digest",
			Title:      "Canary recovery",
		},
		PinnedActions: []PinnedActionRef{{
			ActionID:               "kubernetes.patch-env",
			Version:                2,
			Digest:                 "sha256:action2digest",
			ImplementationIdentity: "native://paprika.io/actions/kubernetes.patch-env@1.2.0",
			EffectType:             "mutate_config",
		}},
		PinnedAgent: &PinnedAgentConfig{
			AgentID:           "incident-agent",
			ModelID:           "gemini-2.5-pro",
			PromptDigest:      "sha256:promptv1",
			ToolPolicyVersion: "tp-2",
			MaxCalls:          12,
		},
		TriggerPolicy: TriggerPolicy{
			IncidentCoalescing:  CoalesceOpen,
			ResourceConcurrency: ConcurrencyForbidOverlap,
			ResourceLockKey:     "Deployment/commerce/checkout-api-canary",
		},
		Trigger: TriggerDelivery{
			SourceEventID: sourceEventID,
			TriggerID:     triggerID,
			IncidentID:    incidentID,
			ResourceKey:   "Deployment/commerce/checkout-api-canary",
			Actor:         "alert-router",
		},
		Steps: []WorkflowStepDef{
			{Name: "collect_metrics", Kind: "action", ActionID: "paprika.rollout-verify"},
			{Name: "collect_traces", Kind: "action", ActionID: "paprika.rollout-verify"},
			{Name: "analyze", Kind: "agent", DependsOn: []string{"collect_metrics"}, OptionalDepends: []string{"collect_traces"}},
			{Name: "decide_plan", Kind: "condition", DependsOn: []string{"analyze"}},
			{Name: "needs_more_evidence", Kind: "action", BranchCondition: "decide_plan", RequiredOutcome: "unknown"},
			{Name: "review_change", Kind: "wait", BranchCondition: "decide_plan", RequiredOutcome: "true"},
			{Name: "apply_patch", Kind: "action", ActionID: "kubernetes.patch-env", DependsOn: []string{"review_change"}, HasExternalSide: true},
		},
		WorkerID: "worker-a",
	}
}

func TestTriggerDeduplicationIncidentCoalescingAndResourceConcurrency(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	jStore, err := journal.Open(journal.StoreOptions{Now: func() time.Time { return now }})
	require.NoError(t, err)
	store, err := OpenRunStore(RunStoreOptions{Now: func() time.Time { return now }, Journal: jStore})
	require.NoError(t, err)

	// 1. First trigger creates pinned run with distinct 4-tier identities.
	res1, err := store.SubmitTrigger(sampleTriggerRequest("evt-1", "trig-canary", "INC-284"))
	require.NoError(t, err)
	assert.False(t, res1.Deduplicated)
	assert.False(t, res1.Coalesced)
	require.Equal(t, int32(7), res1.Run.PinnedWorkflow.Version)
	require.Len(t, res1.Run.PinnedActions, 1)
	assert.Equal(t, int32(2), res1.Run.PinnedActions[0].Version)
	require.NotNil(t, res1.Run.PinnedAgent)

	// Separate run, invocation, attempt, logical effect identities.
	inv := res1.Run.Invocations[0]
	assert.NotEqual(t, res1.Run.RunID, inv.InvocationID)
	assert.NotEqual(t, inv.InvocationID, inv.LogicalEffectID)
	att, err := store.StartStepAttempt(res1.Run.RunID, "collect_metrics", "worker-a", res1.Run.Lease.FenceEpoch)
	require.NoError(t, err)
	assert.NotEqual(t, inv.InvocationID, att.AttemptID)
	assert.Equal(t, inv.LogicalEffectID, att.LogicalEffectID)

	// 2. Duplicate delivery of same (sourceEventId, triggerId) deduplicates strictly.
	resDup, err := store.SubmitTrigger(sampleTriggerRequest("evt-1", "trig-canary", "INC-284"))
	require.NoError(t, err)
	assert.True(t, resDup.Deduplicated)
	assert.Equal(t, res1.Run.RunID, resDup.Run.RunID)

	// 3. New source event for same incident coalesces onto open run.
	resCoal, err := store.SubmitTrigger(sampleTriggerRequest("evt-2", "trig-canary", "INC-284"))
	require.NoError(t, err)
	assert.True(t, resCoal.Coalesced)
	assert.Equal(t, res1.Run.RunID, resCoal.Run.RunID)
	assert.Len(t, resCoal.Run.CoalescedTriggers, 1)

	// 4. Different incident targeting same locked resource is blocked by forbid_overlap.
	_, err = store.SubmitTrigger(sampleTriggerRequest("evt-3", "trig-other", "INC-299"))
	require.ErrorIs(t, err, ErrResourceConcurrency)
}

func TestRestartDuringWaitSingleUseResumeAndNoReissuedCalls(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC)
	jStore, err := journal.Open(journal.StoreOptions{Dir: t.TempDir(), Now: func() time.Time { return now }})
	require.NoError(t, err)

	store1, err := OpenRunStore(RunStoreOptions{Dir: dir, Now: func() time.Time { return now }, Journal: jStore})
	require.NoError(t, err)

	res, err := store1.SubmitTrigger(sampleTriggerRequest("evt-restart", "trig-1", "INC-300"))
	require.NoError(t, err)
	runID := res.Run.RunID
	epoch1 := res.Run.Lease.FenceEpoch

	// Partial parallel failure: required collect_metrics succeeds, optional collect_traces fails -> fan-in still satisfied!
	attM, err := store1.StartStepAttempt(runID, "collect_metrics", "worker-a", epoch1)
	require.NoError(t, err)
	_, err = store1.CompleteStepAttempt(runID, "collect_metrics", attM.AttemptID, epoch1, true, `{"p95Ms":1240}`, "")
	require.NoError(t, err)

	attT, err := store1.StartStepAttempt(runID, "collect_traces", "worker-a", epoch1)
	require.NoError(t, err)
	runAfterPartial, err := store1.CompleteStepAttempt(runID, "collect_traces", attT.AttemptID, epoch1, false, "", "trace backend 503")
	require.NoError(t, err)
	assert.Equal(t, RunRunning, runAfterPartial.Phase, "optional parallel step failure must not fail the run")
	require.NotEmpty(t, runAfterPartial.FanIns)
	assert.True(t, runAfterPartial.FanIns[0].Satisfied)
	assert.Equal(t, []string{"collect_traces"}, runAfterPartial.FanIns[0].FailedOptional)

	// Complete analyze, decide_plan = true, open human-review wait.
	attA, err := store1.StartStepAttempt(runID, "analyze", "worker-a", epoch1)
	require.NoError(t, err)
	_, err = store1.CompleteStepAttempt(runID, "analyze", attA.AttemptID, epoch1, true, `{"planId":"plan-42"}`, "")
	require.NoError(t, err)

	_, err = store1.RecordConditionDecision(runID, "decide_plan", "att-cond", epoch1, "planReady == true", BranchTrue, "review_change", nil)
	require.NoError(t, err)

	deadline := now.Add(15 * time.Minute)
	waitRec, err := store1.OpenWait(runID, "review_change", epoch1, WaitHumanReview, &deadline, "plan-42", `{"planId":"plan-42"}`)
	require.NoError(t, err)
	assert.Equal(t, WaitActive, waitRec.Status)

	// Simulate controller crash + restart + worker handover (worker-b takes over after lease expires).
	now = now.Add(5 * time.Minute)
	store2, err := OpenRunStore(RunStoreOptions{Dir: dir, Now: func() time.Time { return now }, Journal: jStore})
	require.NoError(t, err)

	reloaded, ok := store2.GetRun(runID)
	require.True(t, ok)
	assert.Equal(t, RunWaiting, reloaded.Phase)

	// History replay MUST NOT reissue completed tool/model steps.
	plan := ReplayAndPlanNext(reloaded)
	assert.Equal(t, 0, plan.ReissuedCallCount)
	assert.Contains(t, plan.AlreadyCompletedSteps, "collect_metrics")
	assert.Contains(t, plan.AlreadyCompletedSteps, "analyze")
	assert.Contains(t, plan.WaitingSteps, "review_change")
	assert.Empty(t, plan.NextSchedulableSteps)

	// Worker handover advances fence epoch; stale worker-a is fenced!
	lease2, err := store2.AcquireWorkerLease(runID, "worker-b", 2*time.Minute, false)
	require.NoError(t, err)
	assert.Equal(t, epoch1+1, lease2.FenceEpoch)

	// Stale attempt/resume from worker-a is rejected.
	_, err = store2.ResumeWait(runID, waitRec.WaitID, waitRec.ResumeToken, "operator", `{"approved":true}`, "rcpt-9", epoch1)
	require.ErrorIs(t, err, ErrStaleWorkerFence)

	// Active worker-b consumes single-use resume token cleanly once.
	resumed, err := store2.ResumeWait(runID, waitRec.WaitID, waitRec.ResumeToken, "operator", `{"approved":true}`, "rcpt-9", lease2.FenceEpoch)
	require.NoError(t, err)
	assert.Equal(t, RunRunning, resumed.Phase)
	planAfterResume := ReplayAndPlanNext(resumed)
	assert.Equal(t, []string{"apply_patch"}, planAfterResume.NextSchedulableSteps)
	assert.Equal(t, 0, planAfterResume.ReissuedCallCount)

	// Second attempt to consume the same resume token is rejected even with valid fence epoch.
	_, err = store2.ResumeWait(runID, waitRec.WaitID, waitRec.ResumeToken, "operator", `{"approved":true}`, "rcpt-9", lease2.FenceEpoch)
	require.ErrorIs(t, err, ErrResumeTokenConsumed)
}

func TestUnknownBranchStaleAttemptPauseCancelAndJournalRecovery(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	// Start store WITHOUT journal to simulate partial write where scheduling state persisted before journal projection.
	store, err := OpenRunStore(RunStoreOptions{Now: func() time.Time { return now }})
	require.NoError(t, err)

	res, err := store.SubmitTrigger(sampleTriggerRequest("evt-unknown", "trig-u", "INC-401"))
	require.NoError(t, err)
	runID := res.Run.RunID
	epoch1 := res.Run.Lease.FenceEpoch

	// Unknown branch outcome routes explicitly to needs_more_evidence (never collapses to false).
	runUnknown, err := store.RecordConditionDecision(runID, "decide_plan", "att-c1", epoch1, "traceData.ready", BranchUnknown, "needs_more_evidence", []string{"trace_waits"})
	require.NoError(t, err)
	planUnknown := ReplayAndPlanNext(runUnknown)
	assert.Contains(t, planUnknown.NextSchedulableSteps, "needs_more_evidence")
	assert.Contains(t, planUnknown.SkippedBranchSteps, "review_change")

	// Start in-flight external side-effect step, then fence worker-a via handover and test stale completion rejection.
	attPatch, err := store.StartStepAttempt(runID, "apply_patch", "worker-a", epoch1)
	require.NoError(t, err)
	lease2, err := store.AcquireWorkerLease(runID, "worker-b", 2*time.Minute, true)
	require.NoError(t, err)
	_, err = store.CompleteStepAttempt(runID, "apply_patch", attPatch.AttemptID, epoch1, true, `{"ok":true}`, "")
	require.ErrorIs(t, err, ErrStaleWorkerFence)

	// Pause stops new scheduling.
	paused, err := store.PauseRun(runID, "alice", "Freeze during maintenance")
	require.NoError(t, err)
	assert.True(t, paused.Paused)
	assert.Empty(t, ReplayAndPlanNext(paused).NextSchedulableSteps)
	_, err = store.StartStepAttempt(runID, "needs_more_evidence", "worker-b", lease2.FenceEpoch)
	require.Error(t, err)

	// Resume scheduling, start external side-effect attempt, and cancel -> records in-flight & uncertain outcomes separately from rollback.
	_, err = store.ResumeScheduling(runID, "alice")
	require.NoError(t, err)
	_, err = store.StartStepAttempt(runID, "apply_patch", "worker-b", lease2.FenceEpoch)
	require.NoError(t, err)
	cancelled, err := store.CancelRun(runID, "alice", "Abort rollout")
	require.NoError(t, err)
	assert.Equal(t, RunCancelled, cancelled.Phase)
	require.NotNil(t, cancelled.Cancellation)
	assert.Equal(t, "not_started", cancelled.Cancellation.RollbackCompensation)
	require.Len(t, cancelled.Cancellation.UncertainOutcomes, 1)
	assert.True(t, cancelled.Cancellation.UncertainOutcomes[0].ReconciliationRequired)

	// Attach #246 journal after partial write and reconcile missing journal projections cleanly!
	jStore, err := journal.Open(journal.StoreOptions{Now: func() time.Time { return now }})
	require.NoError(t, err)
	store.journal = jStore
	replayed, err := store.ReconcileJournalProjection(runID)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, replayed, 5)
	qr := jStore.Query(&journal.QueryOptions{Namespace: "commerce", Application: "checkout-api", Categories: []journal.EventCategory{journal.CategoryWorkflowRun}})
	assert.Equal(t, replayed, len(qr.Events))
}
