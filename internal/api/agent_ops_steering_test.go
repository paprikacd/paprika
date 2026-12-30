package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/workflows"
)

type steeringFixture struct {
	srv *IntelligenceServer
	now time.Time
}

func newSteeringFixture(t *testing.T) *steeringFixture {
	t.Helper()
	f := &steeringFixture{srv: newLiveIntelligenceTestServer(t), now: time.Now().UTC()}
	f.srv.Clock = f
	return f
}

// Now lets the fixture be the server's clock.
func (f *steeringFixture) Now() time.Time { return f.now }

func (f *steeringFixture) addRun(t *testing.T, ns, proj, workflow string) *workflows.WorkflowRun {
	t.Helper()
	store, err := workflows.OpenRunStore(workflows.RunStoreOptions{Now: f.srv.now})
	require.NoError(t, err)
	res, err := store.SubmitTrigger(&workflows.SubmitTriggerRequest{
		Namespace: ns, Project: proj, Application: "checkout-api",
		PinnedWorkflow: workflows.PinnedWorkflowVersion{WorkflowID: workflow, Version: 1, Digest: "sha256:abc"},
		Trigger:        workflows.TriggerDelivery{SourceEventID: "evt-" + workflow, TriggerID: "trig", Actor: "ops", ReceivedAt: f.now},
		Steps:          []workflows.WorkflowStepDef{{Name: "look", Kind: "action", ActionID: "read.summary"}},
	})
	require.NoError(t, err)
	require.NoError(t, f.srv.persistWorkflowRunConfigMap(context.Background(), res.Run, nil))
	return res.Run
}

func (f *steeringFixture) addTask(t *testing.T, ns, proj, id string) {
	t.Helper()
	task, err := workflows.NewAgentTask(&workflows.AgentTaskSpec{
		TaskID: id, Namespace: ns, Project: proj, Objective: "Why is checkout slow",
		EvidenceScope:  workflows.AgentEvidenceScope{Namespace: ns, AllowedNamespaces: []string{ns}},
		AllowedActions: []workflows.PinnedActionRef{{ActionID: "read.metrics", Version: 1, Digest: "sha256:abc", EffectType: "read"}},
		ModelConfig:    workflows.PinnedAgentConfig{AgentID: "investigator", ModelID: "model", PromptDigest: "sha256:p", ToolPolicyVersion: "v1", MaxCalls: 4},
		Budgets:        workflows.AgentTaskBudgets{MaxDurationSeconds: 600, MaxToolQueries: 1, MaxModelCalls: 4, MaxIterations: 1},
	}, f.now)
	require.NoError(t, err)
	require.NoError(t, NewWorkflowPlatformServer(f.srv.PaprikaServer).persistAgentTaskConfigMap(context.Background(), task, nil))
}

func (f *steeringFixture) run(t *testing.T, ns, id string) *workflows.WorkflowRun {
	t.Helper()
	run, _, err := f.srv.loadWorkflowRunConfigMap(context.Background(), ns, id)
	require.NoError(t, err)
	return run
}

func (f *steeringFixture) task(t *testing.T, ns, id string) *workflows.AgentTaskRecord {
	t.Helper()
	task, _, err := NewWorkflowPlatformServer(f.srv.PaprikaServer).loadAgentTaskConfigMap(context.Background(), ns, id)
	require.NoError(t, err)
	return task
}

func (f *steeringFixture) steer(ctx context.Context, req *intelligencev1.SteerAgentOpsRequest) (*intelligencev1.SteerAgentOpsResponse, error) {
	res, err := f.srv.SteerAgentOps(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// ask spends one question the way an agent does, against the task as it was saved.
func ask(task *workflows.AgentTaskRecord, now time.Time) error {
	_, err := workflows.DispatchAgentTool(context.Background(), task,
		&workflows.AgentToolDispatchRequest{ActionID: "read.metrics", ActionVersion: 1, TargetNamespace: task.Spec.Namespace}, nil,
		func(context.Context, *workflows.AgentToolDispatchRequest) (resultJSON, provenance string, err error) {
			return "{}", "test", nil
		}, now)
	return err
}

func TestPauseHoldsTheRunItselfWithEveryProjectInView(t *testing.T) {
	f := newSteeringFixture(t)
	run := f.addRun(t, "commerce", "shop", "wf-triage")
	f.addTask(t, "commerce", "shop", "agent-1")
	worker, err := workflows.NewRunWorker(&workflows.WorkerConfig{Client: f.srv.client, Now: f.srv.now})
	require.NoError(t, err)

	res, err := f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{Action: "pause_run"})
	require.NoError(t, err)

	require.True(t, f.run(t, "commerce", run.RunID).Paused)
	require.Zero(t, worker.Tick(context.Background()), "the worker must leave a paused run alone")
	require.Equal(t, workflows.AgentStatusRunning, f.task(t, "commerce", "agent-1").Status, "a task has no pause")
	require.Len(t, res.GetOutcomes(), 1, "only what can be paused is answered for")
	require.True(t, res.GetOutcomes()[0].GetChanged())

	// What the page shows comes from the run, so it is the same after a reload.
	again, err := f.srv.GetAgentOpsBoard(context.Background(), connect.NewRequest(&intelligencev1.GetAgentOpsBoardRequest{}))
	require.NoError(t, err)
	for _, board := range []*intelligencev1.AgentOpsSupervisionBoard{res.GetBoard(), again.Msg.GetBoard()} {
		require.Len(t, board.GetStreams(), 2)
		require.Equal(t, "running", board.GetStreams()[0].GetState())
		require.NotContains(t, board.GetStreams()[0].GetAvailableActions(), "pause_run")
		require.Equal(t, "paused", board.GetStreams()[1].GetState())
		require.Equal(t, []string{"inspect_receipt", "cancel_branch"}, board.GetStreams()[1].GetAvailableActions())
	}

	_, err = f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{Action: "pause_run"})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err), "a second pause changes nothing and says so")

	_, err = f.srv.ResumeWorkflowRun(context.Background(), connect.NewRequest(&paprikav1.ResumeWorkflowRunRequest{Namespace: "commerce", RunId: run.RunID}))
	require.NoError(t, err)
	require.Equal(t, 1, worker.Tick(context.Background()), "the run goes on once it is resumed")
}

func TestStopEndsTheRunOrTheTaskItself(t *testing.T) {
	f := newSteeringFixture(t)
	run := f.addRun(t, "commerce", "shop", "wf-triage")
	other := f.addRun(t, "commerce", "shop", "wf-other")
	f.addTask(t, "commerce", "shop", "agent-1")

	for _, stream := range []string{"run-" + run.RunID, "task-agent-1"} {
		res, err := f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{Namespace: "commerce", Action: "cancel_branch", StreamId: stream})
		require.NoError(t, err)
		require.Len(t, res.GetOutcomes(), 1)
		require.Equal(t, stream, res.GetOutcomes()[0].GetStreamId())
	}
	require.Equal(t, workflows.RunCancelled, f.run(t, "commerce", run.RunID).Phase)
	require.NotEqual(t, workflows.RunCancelled, f.run(t, "commerce", other.RunID).Phase, "only the one that was named")
	task := f.task(t, "commerce", "agent-1")
	require.ErrorIs(t, ask(task, f.now), workflows.ErrAgentTaskCancelled)

	_, err := f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{Action: "cancel_branch", StreamId: "run-" + run.RunID})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	require.ErrorContains(t, err, "already ended")
	_, err = f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{Action: "cancel_branch", StreamId: "run-gone"})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{Action: "cancel_branch"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "stopping everything has to be asked for one at a time")
}

func TestMoreQuestionsReachTheTask(t *testing.T) {
	f := newSteeringFixture(t)
	f.addTask(t, "commerce", "shop", "agent-1")
	f.addRun(t, "commerce", "shop", "wf-triage")
	task := f.task(t, "commerce", "agent-1")
	require.NoError(t, ask(task, f.now))
	require.ErrorIs(t, ask(task, f.now), workflows.ErrBudgetExhausted)
	platform := NewWorkflowPlatformServer(f.srv.PaprikaServer)
	_, cm, err := platform.loadAgentTaskConfigMap(context.Background(), "commerce", "agent-1")
	require.NoError(t, err)
	require.NoError(t, platform.persistAgentTaskConfigMap(context.Background(), task, cm))

	res, err := f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{Action: "redirect_scope", ExtraBudget: 4})
	require.NoError(t, err)
	require.Len(t, res.GetOutcomes(), 1, "a workflow run has no questions to add to")
	require.Equal(t, "Given 4 more. 1 of 5 questions spent.", res.GetOutcomes()[0].GetMessage())
	require.EqualValues(t, 5, res.GetBoard().GetQueryBudgetLimit())
	require.EqualValues(t, 1, res.GetBoard().GetContinuationCount())

	task = f.task(t, "commerce", "agent-1")
	require.Equal(t, "Why is checkout slow", task.Spec.Objective)
	for range 4 {
		require.NoError(t, ask(task, f.now))
	}
	require.ErrorIs(t, ask(task, f.now), workflows.ErrBudgetExhausted)

	_, err = f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{Action: "redirect_scope", Note: "Look at the pool"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "a new question goes to one agent, by name")
	_, err = f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{Action: "redirect_scope", StreamId: "task-agent-1", Note: "Look at the pool"})
	require.NoError(t, err)
	require.Equal(t, "Look at the pool", f.task(t, "commerce", "agent-1").Spec.Objective)

	f.now = f.now.Add(time.Hour)
	_, err = f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{Action: "redirect_scope", StreamId: "task-agent-1", ExtraBudget: 4})
	require.ErrorContains(t, err, "time is used up")
}

func TestSteeringChecksEachProjectBeforeItChangesAnything(t *testing.T) {
	f := newSteeringFixture(t)
	mine := f.addRun(t, "commerce", "shop", "wf-mine")
	theirs := f.addRun(t, "payments", "ledger", "wf-theirs")
	secret := f.addRun(t, "vault", "keys", "wf-secret")
	pipelines := []string{string(auth.ResourcePipelines)}
	f.srv.authorizer = auth.NewRBACAuthorizer([]auth.RBACRule{
		{Subjects: []string{"alice"}, Actions: []string{string(auth.ActionRead), string(auth.ActionWrite)}, Resources: pipelines, Namespaces: []string{"commerce"}, Projects: []string{"shop"}},
		{Subjects: []string{"alice"}, Actions: []string{string(auth.ActionRead)}, Resources: pipelines, Namespaces: []string{"payments"}, Projects: []string{"ledger"}},
	})
	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "alice"})

	res, err := f.steer(ctx, &intelligencev1.SteerAgentOpsRequest{Action: "pause_run"})
	require.NoError(t, err)
	changed := map[string]bool{}
	for _, outcome := range res.GetOutcomes() {
		changed[outcome.GetStreamId()] = outcome.GetChanged()
	}
	require.Equal(t, map[string]bool{"run-" + mine.RunID: true, "run-" + theirs.RunID: false}, changed)
	require.True(t, f.run(t, "commerce", mine.RunID).Paused)
	require.Equal(t, "alice", f.run(t, "commerce", mine.RunID).PausedBy)
	require.False(t, f.run(t, "payments", theirs.RunID).Paused)
	require.False(t, f.run(t, "vault", secret.RunID).Paused)

	_, err = f.steer(ctx, &intelligencev1.SteerAgentOpsRequest{Action: "cancel_branch", StreamId: "run-" + theirs.RunID})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	_, err = f.steer(ctx, &intelligencev1.SteerAgentOpsRequest{Action: "cancel_branch", StreamId: "run-" + secret.RunID})
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err), "a run that alice may not see is not named")
	_, err = f.steer(ctx, &intelligencev1.SteerAgentOpsRequest{Namespace: "payments", Project: "ledger", Action: "pause_run"})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestSteeringTakesOnlyTheRunsThatWereNamed(t *testing.T) {
	f := newSteeringFixture(t)
	one := f.addRun(t, "commerce", "shop", "wf-one")
	two := f.addRun(t, "payments", "ledger", "wf-two")
	board, err := f.srv.GetAgentOpsBoard(context.Background(), connect.NewRequest(&intelligencev1.GetAgentOpsBoardRequest{}))
	require.NoError(t, err)
	where := map[string]string{}
	for _, stream := range board.Msg.GetBoard().GetStreams() {
		where[stream.GetStreamId()] = stream.GetNamespace() + "/" + stream.GetProject()
	}
	require.Equal(t, map[string]string{"run-" + one.RunID: "commerce/shop", "run-" + two.RunID: "payments/ledger"}, where)

	// This one starts while a person is still being asked about the other two.
	late := f.addRun(t, "commerce", "shop", "wf-late")
	res, err := f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{
		Action: "pause_run", StreamIds: []string{"run-" + one.RunID, "run-" + two.RunID, "run-gone"},
	})
	require.NoError(t, err)
	require.Len(t, res.GetOutcomes(), 3)
	require.Equal(t, "run-gone", res.GetOutcomes()[2].GetStreamId())
	require.False(t, res.GetOutcomes()[2].GetChanged())
	require.True(t, f.run(t, "commerce", one.RunID).Paused)
	require.True(t, f.run(t, "payments", two.RunID).Paused)
	require.False(t, f.run(t, "commerce", late.RunID).Paused)

	_, err = f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{Action: "pause_run", StreamIds: []string{" "}})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "a blank name must not mean every run")
	_, err = f.steer(context.Background(), &intelligencev1.SteerAgentOpsRequest{
		Action: "cancel_branch", StreamIds: []string{"run-" + one.RunID, "run-" + two.RunID},
	})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.True(t, f.run(t, "commerce", one.RunID).Paused, "neither was stopped")
}
