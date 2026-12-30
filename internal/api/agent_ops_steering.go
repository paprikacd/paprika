package apiserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/util/retry"

	"github.com/benebsworth/paprika/internal/intelligence"
	"github.com/benebsworth/paprika/internal/workflows"
)

const (
	steerPauseRun      = "pause_run"
	steerRedirectScope = "redirect_scope"
	steerCancelBranch  = "cancel_branch"
	steerInspect       = "inspect_receipt"

	agentTaskStreamPrefix   = "task-"
	workflowRunStreamPrefix = "run-"
)

// workflowRunSteering lists what an operator can do to a run from the supervision board. A run asks no
// questions, so there is no budget to raise.
func workflowRunSteering(run *workflows.WorkflowRun) []string {
	can := workflows.DeriveRuntimeActions(run)
	out := []string{steerInspect}
	if can.CanPause {
		out = append(out, steerPauseRun)
	}
	if can.CanCancel {
		out = append(out, steerCancelBranch)
	}
	return out
}

// agentTaskSteering lists what an operator can do to a bounded agent task. A task cannot be paused: it has no
// such state, only an end and a budget.
func agentTaskSteering(task *workflows.AgentTaskRecord, now time.Time) []string {
	out := []string{steerInspect}
	if moreQuestionsRefusal(task, now) == "" {
		out = append(out, steerRedirectScope)
	}
	if agentTaskStoppable(task) {
		out = append(out, steerCancelBranch)
	}
	return out
}

func agentTaskStoppable(task *workflows.AgentTaskRecord) bool {
	return task.Status == workflows.AgentStatusRunning || task.Status == workflows.AgentStatusBudgetExhausted
}

// moreQuestionsRefusal says why more questions would not help a task, or nothing when they would.
func moreQuestionsRefusal(task *workflows.AgentTaskRecord, now time.Time) string {
	switch task.Status {
	case workflows.AgentStatusRunning, workflows.AgentStatusBudgetExhausted, workflows.AgentStatusInconclusive:
	case workflows.AgentStatusCompleted, workflows.AgentStatusCancelled, workflows.AgentStatusFailed:
		return "It has already ended."
	default:
		return "It has already ended."
	}
	spent := task.Accounting
	if elapsed := int(now.UTC().Sub(task.CreatedAt).Seconds()); max(elapsed, spent.SpentDurationSeconds) >= spent.TotalDurationSeconds {
		return "Its time is used up, so it could not ask them."
	}
	if spent.SpentModelCalls >= spent.TotalModelCalls {
		return "It has no model calls left, so it could not ask them."
	}
	return ""
}

type steeringRequest struct {
	action      string
	streamIDs   []string
	extraBudget int
	note        string
	actor       string
}

func (r *steeringRequest) validate() error {
	named := len(r.streamIDs) == 1
	switch r.action {
	case steerPauseRun:
		return nil
	case steerCancelBranch:
		if !named {
			return errors.New("one stream_id is required, as only one can be stopped at a time")
		}
		return nil
	case steerRedirectScope:
		return r.validateMoreQuestions(named)
	default:
		return fmt.Errorf("%w: %q", intelligence.ErrInvalidSteeringAction, r.action)
	}
}

func (r *steeringRequest) validateMoreQuestions(named bool) error {
	if r.note != "" && !named {
		return errors.New("one stream_id is required to change what an agent looks for")
	}
	if r.extraBudget < 0 || (r.extraBudget == 0 && r.note == "") {
		return errors.New("extra_budget must be above zero")
	}
	return nil
}

// namedStreams puts the one stream and the list of them together, each once.
func namedStreams(one string, several []string) []string {
	var out []string
	for _, id := range append([]string{one}, several...) {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// steeringOutcome is what became of one task or run.
type steeringOutcome struct {
	streamID string
	title    string
	changed  bool
	denied   bool
	message  string
}

// steerSnapshot acts on the tasks and runs behind the board, never on the board alone, and leaves the snapshot
// holding what was saved. Without named streams it takes everything the action fits.
func (s *IntelligenceServer) steerSnapshot(ctx context.Context, snap *intelligenceFleetSnapshot, req *steeringRequest) []steeringOutcome {
	var out []steeringOutcome
	now := s.now().UTC()
	for i, task := range snap.AgentTasks {
		id := agentTaskStreamPrefix + task.TaskID
		if !steers(req, id, agentTaskSteering(task, now)) {
			continue
		}
		updated, message, err := s.steerAgentTask(ctx, task, req)
		if err == nil && updated != nil {
			snap.AgentTasks[i] = updated
		}
		out = append(out, newSteeringOutcome(id, firstNonEmpty(task.Spec.Objective, task.TaskID), message, updated != nil, err))
	}
	for i, run := range snap.WorkflowRuns {
		id := workflowRunStreamPrefix + run.RunID
		if !steers(req, id, workflowRunSteering(run)) {
			continue
		}
		updated, message, err := s.steerWorkflowRun(ctx, run, req)
		if err == nil && updated != nil {
			snap.WorkflowRuns[i] = updated
		}
		out = append(out, newSteeringOutcome(id, firstNonEmpty(run.PinnedWorkflow.WorkflowID, run.RunID), message, updated != nil, err))
	}
	return append(out, missingOutcomes(req, out)...)
}

// missingOutcomes answers for streams that were named beside others and have gone since. When all of them have,
// there is nothing to answer for and steeringError says so.
func missingOutcomes(req *steeringRequest, found []steeringOutcome) []steeringOutcome {
	if len(found) == 0 {
		return nil
	}
	var out []steeringOutcome
	for _, id := range req.streamIDs {
		if !slices.ContainsFunc(found, func(outcome steeringOutcome) bool { return outcome.streamID == id }) {
			out = append(out, steeringOutcome{streamID: id, title: id, message: "It is no longer there."})
		}
	}
	return out
}

// steers is true for a stream that was named, whatever it can do, so its refusal gets a reason.
func steers(req *steeringRequest, streamID string, actions []string) bool {
	if len(req.streamIDs) > 0 {
		return slices.Contains(req.streamIDs, streamID)
	}
	return slices.Contains(actions, req.action)
}

func newSteeringOutcome(streamID, title, message string, changed bool, err error) steeringOutcome {
	out := steeringOutcome{streamID: streamID, title: title, message: message, changed: changed && err == nil}
	switch {
	case err == nil:
	case connect.CodeOf(err) == connect.CodePermissionDenied:
		out.denied = true
		out.message = "You may not change this one."
	case errors.Is(err, workflows.ErrRunAlreadyTerminal):
		out.message = "It has already ended."
	case connect.CodeOf(err) == connect.CodeNotFound:
		out.message = "It is no longer there."
	case apierrors.IsConflict(err):
		out.message = "It changed while this was being saved. Try again."
	default:
		slog.Warn("agent steering was not saved", "stream", streamID, "error", err)
		out.message = "It could not be saved."
	}
	return out
}

// steerWorkflowRun changes the saved run that the worker reads before each step. A nil run means that nothing
// was changed, and the message says why.
func (s *IntelligenceServer) steerWorkflowRun(ctx context.Context, listed *workflows.WorkflowRun, req *steeringRequest) (*workflows.WorkflowRun, string, error) {
	if req.action == steerRedirectScope {
		return nil, "A workflow run has no questions to add to.", nil
	}
	var saved *workflows.WorkflowRun
	message := ""
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		saved = nil
		run, cm, err := s.loadAuthorizedMutableWorkflowRun(ctx, listed.Namespace, listed.RunID)
		if err != nil {
			return err
		}
		if req.action == steerPauseRun && run.Paused {
			message = "It was paused already."
			return nil
		}
		store, err := s.singleRunStore(run)
		if err != nil {
			return err
		}
		var updated *workflows.WorkflowRun
		if req.action == steerPauseRun {
			updated, err = store.PauseRun(run.RunID, req.actor, "Paused from the agents board")
			message = "Paused. A step that is running finishes, and no new one starts."
		} else {
			updated, err = store.CancelRun(run.RunID, req.actor, "Stopped from the agents board")
			message = "Stopped for good. Undoing what it did is a separate step."
		}
		if err != nil {
			return fmt.Errorf("steer workflow run %s: %w", run.RunID, err)
		}
		if err := s.persistWorkflowRunConfigMap(ctx, updated, cm); err != nil {
			return err
		}
		saved = updated
		return nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("steer workflow run: %w", err)
	}
	return saved, message, nil
}

// steerAgentTask changes the saved task that a tool call or a model call checks first.
func (s *IntelligenceServer) steerAgentTask(ctx context.Context, listed *workflows.AgentTaskRecord, req *steeringRequest) (*workflows.AgentTaskRecord, string, error) {
	if req.action == steerPauseRun {
		return nil, "An agent task cannot be paused, only stopped.", nil
	}
	tasks := NewWorkflowPlatformServer(s.PaprikaServer)
	var saved *workflows.AgentTaskRecord
	message := ""
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		saved = nil
		task, cm, err := tasks.loadAuthorizedMutableAgentTask(ctx, listed.Spec.Namespace, listed.TaskID)
		if err != nil {
			return err
		}
		updated, said, err := applyAgentTaskSteering(task, req, s.now().UTC())
		message = said
		if err != nil || updated == nil {
			return err
		}
		if err := tasks.persistAgentTaskConfigMap(ctx, updated, cm); err != nil {
			return err
		}
		saved = updated
		return nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("steer agent task: %w", err)
	}
	return saved, message, nil
}

func applyAgentTaskSteering(task *workflows.AgentTaskRecord, req *steeringRequest, now time.Time) (*workflows.AgentTaskRecord, string, error) {
	if req.action == steerCancelBranch {
		if !agentTaskStoppable(task) {
			return nil, "It has already ended.", nil
		}
		workflows.CancelAgentTask(task, req.actor, "stopped from the agents board", now)
		return task, "Stopped for good. What it found so far is kept.", nil
	}
	if refusal := moreQuestionsRefusal(task, now); refusal != "" {
		return nil, refusal, nil
	}
	// Each question also spends one iteration, so one without the other would change nothing.
	next, err := workflows.ContinueAgentTask(task, &workflows.AgentContinuationRequest{
		Actor:             req.actor,
		NewObjective:      req.note,
		AdditionalBudgets: workflows.AgentTaskBudgets{MaxToolQueries: req.extraBudget, MaxIterations: req.extraBudget},
	}, now)
	if err != nil {
		return nil, "", fmt.Errorf("continue agent task %s: %w", task.TaskID, err)
	}
	return next, fmt.Sprintf("Given %d more. %d of %d questions spent.", req.extraBudget, next.Accounting.SpentToolQueries, next.Accounting.TotalToolQueries), nil
}

// followLiveStreams gives a kept board what its tasks and runs say now. A stream with nothing behind it any more
// stays as a record that nobody can act on.
func followLiveStreams(board, live *intelligence.AgentOpsSupervisionBoard) {
	now := make(map[string]intelligence.SpecialistWorkStream, len(live.Streams))
	for i := range live.Streams {
		now[live.Streams[i].StreamID] = live.Streams[i]
	}
	followed := false
	for i := range board.Streams {
		kept := &board.Streams[i]
		current, ok := now[kept.StreamID]
		if !ok {
			kept.AvailableActions = nil
			continue
		}
		followed = true
		current.X, current.Y = kept.X, kept.Y
		*kept = current
	}
	if followed {
		board.RunState = live.RunState
	}
}

// steeringError turns an action that changed nothing at all into an error, so no caller takes it for done.
func steeringError(req *steeringRequest, outcomes []steeringOutcome) error {
	if len(outcomes) == 0 {
		if len(req.streamIDs) > 0 {
			return connect.NewError(connect.CodeNotFound, fmt.Errorf("no agent task or workflow run is behind %q", strings.Join(req.streamIDs, ", ")))
		}
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("no agent task or workflow run here can take %s", req.action))
	}
	code := connect.CodePermissionDenied
	reasons := make([]string, 0, len(outcomes))
	for _, outcome := range outcomes {
		if outcome.changed {
			return nil
		}
		if !outcome.denied {
			code = connect.CodeFailedPrecondition
		}
		reasons = append(reasons, outcome.title+": "+outcome.message)
	}
	return connect.NewError(code, errors.New(strings.Join(reasons, " ")))
}
