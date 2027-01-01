package workflows

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/benebsworth/paprika/internal/journal"
)

const defaultWorkerLeaseTTL = 2 * time.Minute

// RunStore persists durable workflow scheduling state and projects causal transitions into #246's journal.
type RunStore struct {
	mu      sync.Mutex
	dir     string
	nowFn   func() time.Time
	journal *journal.Store
	runs    map[string]*WorkflowRun
	// triggerDedup maps "sourceEventId::triggerId" -> runID.
	triggerDedup map[string]string
}

// RunStoreOptions configures durable workflow run persistence and journal integration.
type RunStoreOptions struct {
	Dir     string
	Now     func() time.Time
	Journal *journal.Store
}

// OpenRunStore initializes a durable (Dir != "") or in-memory workflow run store.
func OpenRunStore(opts RunStoreOptions) (*RunStore, error) {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	s := &RunStore{
		dir:          strings.TrimSpace(opts.Dir),
		nowFn:        nowFn,
		journal:      opts.Journal,
		runs:         make(map[string]*WorkflowRun),
		triggerDedup: make(map[string]string),
	}
	if s.dir != "" {
		if err := s.loadAllFromDisk(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// SubmitTrigger creates a new pinned durable run, deduplicates repeated source-event deliveries,
// coalesces incidents according to TriggerPolicy, and enforces resource concurrency locks.
func (s *RunStore) SubmitTrigger(req *SubmitTriggerRequest) (*SubmitTriggerResult, error) {
	if err := validateSubmitTriggerRequest(req); err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn().UTC()
	dedupKey := triggerDedupKey(req.Namespace, req.Project, req.Trigger.SourceEventID, req.Trigger.TriggerID)
	if dupRes := s.tryDeduplicateTriggerLocked(req, dedupKey, now); dupRes != nil {
		return dupRes, nil
	}
	if coalesced := s.tryCoalesceIncidentLocked(req, dedupKey, now); coalesced != nil {
		return coalesced, nil
	}
	if err := s.checkResourceConcurrencyLocked(req); err != nil {
		return nil, err
	}

	run := buildInitialWorkflowRun(req, now)
	s.runs[run.RunID] = run
	s.triggerDedup[dedupKey] = run.RunID
	s.appendJournalEventLocked(run, "trigger_accepted", "Workflow trigger accepted", journal.StatusStarted,
		fmt.Sprintf("Pinned workflow %s v%d (%d actions)", run.PinnedWorkflow.WorkflowID, run.PinnedWorkflow.Version, len(run.PinnedActions)),
		req.Trigger.Actor, "", now)
	if err := s.persistRunLocked(run); err != nil {
		return nil, err
	}
	return &SubmitTriggerResult{Run: mustCloneRun(run), Reason: "accepted"}, nil
}

func validateSubmitTriggerRequest(req *SubmitTriggerRequest) error {
	if req == nil {
		return errors.New("submit trigger request is required")
	}
	if strings.TrimSpace(req.Trigger.SourceEventID) == "" || strings.TrimSpace(req.Trigger.TriggerID) == "" {
		return errors.New("trigger sourceEventId and triggerId are required")
	}
	if len(req.Steps) == 0 {
		return errors.New("workflow run requires at least one pinned step")
	}
	return validateStepDefs(req.Steps)
}

func (s *RunStore) tryDeduplicateTriggerLocked(req *SubmitTriggerRequest, dedupKey string, now time.Time) *SubmitTriggerResult {
	existingID, dup := s.triggerDedup[dedupKey]
	if !dup {
		return nil
	}
	existing := s.runs[existingID]
	if existing == nil {
		return nil
	}
	s.appendJournalEventLocked(existing, "trigger_deduplicated", "Duplicate trigger delivery ignored", journal.StatusPassed,
		fmt.Sprintf("Deduplicated %s/%s onto %s", req.Trigger.SourceEventID, req.Trigger.TriggerID, existing.RunID), req.Trigger.Actor, "", now)
	return &SubmitTriggerResult{
		Run:          mustCloneRun(existing),
		Deduplicated: true,
		Reason:       fmt.Sprintf("duplicate trigger delivery (%s, %s) deduplicated to %s", req.Trigger.SourceEventID, req.Trigger.TriggerID, existing.RunID),
	}
}

// AcquireWorkerLease grants or hands over the controller lease, advancing the monotonic fence epoch.
func (s *RunStore) AcquireWorkerLease(runID, workerID string, ttl time.Duration, forceHandover bool) (WorkerLease, error) {
	if strings.TrimSpace(workerID) == "" {
		return WorkerLease{}, errors.New("workerID is required")
	}
	if ttl <= 0 {
		ttl = defaultWorkerLeaseTTL
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	run, ok := s.runs[runID]
	if !ok {
		return WorkerLease{}, ErrRunNotFound
	}
	now := s.nowFn().UTC()
	if !forceHandover && run.Lease.WorkerID != "" && run.Lease.WorkerID != workerID && now.Before(run.Lease.ExpiresAt) {
		return WorkerLease{}, fmt.Errorf("%w: active lease held by %q until %s", ErrStaleWorkerFence, run.Lease.WorkerID, run.Lease.ExpiresAt.Format(time.RFC3339))
	}
	prevWorker := run.Lease.WorkerID
	run.Lease = WorkerLease{
		FenceEpoch: run.Lease.FenceEpoch + 1,
		WorkerID:   workerID,
		AcquiredAt: now,
		ExpiresAt:  now.Add(ttl),
	}
	run.StateVersion++
	run.UpdatedAt = now
	s.appendJournalEventLocked(run, "worker_handover", "Controller worker lease acquired", journal.StatusStarted,
		fmt.Sprintf("Worker %s acquired fence epoch %d (previous: %s)", workerID, run.Lease.FenceEpoch, prevWorker), workerID, "", now)
	if err := s.persistRunLocked(run); err != nil {
		return WorkerLease{}, err
	}
	return run.Lease, nil
}

// StartStepAttempt opens a new concrete attempt for a step under the current worker fence epoch.
func (s *RunStore) StartStepAttempt(runID, stepName, workerID string, fenceEpoch int64) (*StepAttempt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	run, err := s.requireFencedMutableRunLocked(runID, fenceEpoch)
	if err != nil {
		return nil, err
	}
	if run.Paused {
		return nil, fmt.Errorf("workflow run %q is paused; new attempts cannot be scheduled", runID)
	}
	inv := findInvocation(run, stepName)
	if inv == nil {
		return nil, fmt.Errorf("%w: %s", ErrStepNotFound, stepName)
	}
	if inv.Status == StepExecCompleted {
		return nil, fmt.Errorf("step %q already completed; replay must use recorded result instead of starting a new attempt", stepName)
	}
	now := s.nowFn().UTC()
	attNum := safeAttemptNum(len(inv.Attempts) + 1)
	att := StepAttempt{
		AttemptID:       fmt.Sprintf("att-%s-%d", inv.InvocationID, attNum),
		AttemptNumber:   attNum,
		InvocationID:    inv.InvocationID,
		LogicalEffectID: inv.LogicalEffectID,
		WorkerID:        workerID,
		FenceEpoch:      fenceEpoch,
		Status:          AttemptRunning,
		StartedAt:       now,
	}
	inv.Attempts = append(inv.Attempts, att)
	inv.Status = StepExecRunning
	inv.UpdatedAt = now
	run.Phase = RunRunning
	run.StateVersion++
	run.UpdatedAt = now
	s.appendJournalEventLocked(run, "attempt_started", fmt.Sprintf("Step %s attempt %d started", stepName, attNum), journal.StatusStarted,
		fmt.Sprintf("invocation=%s logicalEffect=%s fence=%d", inv.InvocationID, inv.LogicalEffectID, fenceEpoch), workerID, att.AttemptID, now)
	if err := s.persistRunLocked(run); err != nil {
		return nil, err
	}
	return &att, nil
}

// CompleteStepAttempt records completion or failure of an attempt, fencing stale epochs strictly.
func (s *RunStore) CompleteStepAttempt(runID, stepName, attemptID string, fenceEpoch int64, succeeded bool, resultJSON, errMsg string) (*WorkflowRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	run, ok := s.runs[runID]
	if !ok {
		return nil, ErrRunNotFound
	}
	now := s.nowFn().UTC()
	if fenceEpoch != run.Lease.FenceEpoch {
		return nil, s.rejectStaleAttemptLocked(run, stepName, attemptID, fenceEpoch, now)
	}
	inv, att, err := lookupRunningAttempt(run, stepName, attemptID)
	if err != nil {
		return nil, err
	}
	if att.Status != AttemptRunning {
		return mustCloneRun(run), nil
	}
	applyAttemptOutcomeLocked(inv, att, succeeded, resultJSON, errMsg, now)
	run.StateVersion++
	run.UpdatedAt = now
	evaluateAllFanInsLocked(run, now)
	refreshRunPhaseLocked(run)

	status := journal.StatusPassed
	if !succeeded {
		status = journal.StatusFailed
	}
	s.appendJournalEventLocked(run, "attempt_completed", fmt.Sprintf("Step %s attempt %d %s", stepName, att.AttemptNumber, att.Status), status,
		firstDetail(errMsg, fmt.Sprintf("invocation=%s logicalEffect=%s", inv.InvocationID, inv.LogicalEffectID)), att.WorkerID, att.AttemptID, now)
	if err := s.persistRunLocked(run); err != nil {
		return nil, err
	}
	return mustCloneRun(run), nil
}

func (s *RunStore) rejectStaleAttemptLocked(run *WorkflowRun, stepName, attemptID string, fenceEpoch int64, now time.Time) error {
	s.markAttemptFencedLocked(run, stepName, attemptID, fenceEpoch, now)
	if err := s.persistRunLocked(run); err != nil {
		return fmt.Errorf("%w (persist failed: %w)", ErrStaleWorkerFence, err)
	}
	return fmt.Errorf("%w: attempt %s presented epoch %d, active epoch is %d", ErrStaleWorkerFence, attemptID, fenceEpoch, run.Lease.FenceEpoch)
}

func lookupRunningAttempt(run *WorkflowRun, stepName, attemptID string) (*StepInvocationState, *StepAttempt, error) {
	if isTerminalPhase(run.Phase) {
		return nil, nil, ErrRunAlreadyTerminal
	}
	inv := findInvocation(run, stepName)
	if inv == nil {
		return nil, nil, fmt.Errorf("%w: %s", ErrStepNotFound, stepName)
	}
	att := findAttempt(inv, attemptID)
	if att == nil {
		return nil, nil, fmt.Errorf("%w: %s", ErrAttemptNotFound, attemptID)
	}
	return inv, att, nil
}

func applyAttemptOutcomeLocked(inv *StepInvocationState, att *StepAttempt, succeeded bool, resultJSON, errMsg string, now time.Time) {
	att.CompletedAt = &now
	if succeeded {
		att.Status = AttemptSucceeded
		att.ResultJSON = resultJSON
		inv.Status = StepExecCompleted
		inv.CompletedResult = resultJSON
		inv.CompletedByAtt = att.AttemptID
	} else {
		att.Status = AttemptFailed
		att.ErrorMessage = errMsg
		inv.Status = StepExecFailed
	}
	inv.UpdatedAt = now
}

// RecordConditionDecision persists an explicit true, false, or unknown branch outcome.
func (s *RunStore) RecordConditionDecision(runID, stepName, attemptID string, fenceEpoch int64, expr string, outcome BranchOutcome, evaluatedPath string, missingInputs []string) (*WorkflowRun, error) {
	if outcome != BranchTrue && outcome != BranchFalse && outcome != BranchUnknown {
		return nil, fmt.Errorf("invalid branch outcome %q: must be true, false, or unknown", outcome)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	run, err := s.requireFencedMutableRunLocked(runID, fenceEpoch)
	if err != nil {
		return nil, err
	}
	inv := findInvocation(run, stepName)
	if inv == nil {
		return nil, fmt.Errorf("%w: %s", ErrStepNotFound, stepName)
	}
	now := s.nowFn().UTC()
	decision := ConditionDecision{
		StepName:      stepName,
		InvocationID:  inv.InvocationID,
		Expression:    expr,
		Outcome:       outcome,
		EvaluatedPath: evaluatedPath,
		MissingInputs: append([]string(nil), missingInputs...),
		DecidedAt:     now,
		AttemptID:     attemptID,
	}
	upsertConditionDecision(run, &decision)
	inv.Status = StepExecCompleted
	inv.CompletedResult = fmt.Sprintf(`{"outcome":%q,"evaluatedPath":%q}`, outcome, evaluatedPath)
	inv.CompletedByAtt = attemptID
	inv.UpdatedAt = now
	run.StateVersion++
	run.UpdatedAt = now
	evaluateAllFanInsLocked(run, now)
	refreshRunPhaseLocked(run)

	jStatus := journal.StatusPassed
	if outcome == BranchUnknown {
		jStatus = journal.StatusUnknown
	}
	s.appendJournalEventLocked(run, "condition_decided", fmt.Sprintf("Condition %s evaluated to %s", stepName, outcome), jStatus,
		fmt.Sprintf("path=%s missing=%v", evaluatedPath, missingInputs), run.Lease.WorkerID, attemptID, now)
	if err := s.persistRunLocked(run); err != nil {
		return nil, err
	}
	return mustCloneRun(run), nil
}

// OpenWait persists a resumable timer, external-event, or human-review wait with a single-use resume token.
func (s *RunStore) OpenWait(runID, stepName string, fenceEpoch int64, kind WaitKind, deadline *time.Time, correlationKey, payloadJSON string) (*WaitRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	run, err := s.requireFencedMutableRunLocked(runID, fenceEpoch)
	if err != nil {
		return nil, err
	}
	inv := findInvocation(run, stepName)
	if inv == nil {
		return nil, fmt.Errorf("%w: %s", ErrStepNotFound, stepName)
	}
	now := s.nowFn().UTC()
	waitSeq := len(run.Waits) + 1
	waitID := fmt.Sprintf("wait-%s-%d", stepName, waitSeq)
	token := deriveResumeToken(run.RunID, inv.InvocationID, waitID, now)
	wait := WaitRecord{
		WaitID:         waitID,
		StepName:       stepName,
		InvocationID:   inv.InvocationID,
		Kind:           kind,
		Status:         WaitActive,
		ResumeToken:    token,
		TimerDeadline:  deadline,
		CorrelationKey: strings.TrimSpace(correlationKey),
		PayloadJSON:    payloadJSON,
		OpenedAt:       now,
	}
	run.Waits = append(run.Waits, wait)
	inv.Status = StepExecWaiting
	inv.UpdatedAt = now
	if !run.Paused {
		run.Phase = RunWaiting
	}
	run.StateVersion++
	run.UpdatedAt = now

	s.appendJournalEventLocked(run, "wait_opened", fmt.Sprintf("Step %s waiting (%s)", stepName, kind), journal.StatusPending,
		fmt.Sprintf("waitId=%s correlation=%s", waitID, wait.CorrelationKey), run.Lease.WorkerID, "", now)
	if err := s.persistRunLocked(run); err != nil {
		return nil, err
	}
	return &wait, nil
}

// ResumeWait consumes a single-use resume token atomically under the active worker fence epoch.
// Reusing a token fails with ErrResumeTokenConsumed so concurrent controllers cannot advance twice.
func (s *RunStore) ResumeWait(runID, waitID, resumeToken, actor, resolutionJSON, decisionReceiptRef string, fenceEpoch int64) (*WorkflowRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	run, err := s.requireFencedMutableRunLocked(runID, fenceEpoch)
	if err != nil {
		return nil, err
	}
	if _, used := run.ConsumedTokens[resumeToken]; used {
		return nil, fmt.Errorf("%w: token for wait %q already consumed", ErrResumeTokenConsumed, waitID)
	}
	wait := findWait(run, waitID)
	if wait == nil {
		return nil, fmt.Errorf("%w: %s", ErrWaitNotFound, waitID)
	}
	if wait.Status != WaitActive {
		return nil, fmt.Errorf("%w: wait %s is %s", ErrWaitNotActive, waitID, wait.Status)
	}
	if subtle.ConstantTimeCompare([]byte(wait.ResumeToken), []byte(resumeToken)) != 1 {
		return nil, ErrResumeTokenInvalid
	}

	now := s.nowFn().UTC()
	if run.ConsumedTokens == nil {
		run.ConsumedTokens = make(map[string]time.Time)
	}
	run.ConsumedTokens[resumeToken] = now
	wait.Status = WaitResumed
	wait.ConsumedAt = &now
	wait.ConsumedBy = defaultActor(actor)
	wait.ResolutionJSON = resolutionJSON
	wait.DecisionReceiptRef = strings.TrimSpace(decisionReceiptRef)

	if inv := findInvocation(run, wait.StepName); inv != nil {
		inv.Status = StepExecCompleted
		inv.CompletedResult = resolutionJSON
		inv.UpdatedAt = now
	}
	run.StateVersion++
	run.UpdatedAt = now
	evaluateAllFanInsLocked(run, now)
	refreshRunPhaseLocked(run)

	s.appendJournalEventLocked(run, "wait_resumed", fmt.Sprintf("Wait %s resumed by %s", waitID, wait.ConsumedBy), journal.StatusPassed,
		fmt.Sprintf("step=%s receipt=%s", wait.StepName, wait.DecisionReceiptRef), wait.ConsumedBy, "", now)
	if err := s.persistRunLocked(run); err != nil {
		return nil, err
	}
	return mustCloneRun(run), nil
}

// ResumeByCorrelation matches an external event correlation key to its active wait and consumes its token once.
func (s *RunStore) ResumeByCorrelation(runID, correlationKey, actor, payloadJSON string, fenceEpoch int64) (*WorkflowRun, error) {
	s.mu.Lock()
	run, ok := s.runs[runID]
	if !ok {
		s.mu.Unlock()
		return nil, ErrRunNotFound
	}
	var waitID, token string
	for i := range run.Waits {
		w := &run.Waits[i]
		if w.Status == WaitActive && w.CorrelationKey != "" && w.CorrelationKey == correlationKey {
			waitID = w.WaitID
			token = w.ResumeToken
			break
		}
	}
	s.mu.Unlock()
	if waitID == "" {
		return nil, fmt.Errorf("%w: no active wait for correlation key %q", ErrWaitNotFound, correlationKey)
	}
	return s.ResumeWait(runID, waitID, token, actor, payloadJSON, "", fenceEpoch)
}

// ExpireElapsedTimers marks any active timer waits whose deadline has passed.
func (s *RunStore) ExpireElapsedTimers(runID string, fenceEpoch int64) (*WorkflowRun, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	run, err := s.requireFencedMutableRunLocked(runID, fenceEpoch)
	if err != nil {
		return nil, 0, err
	}
	now := s.nowFn().UTC()
	expired := s.expireDueTimersLocked(run, now)
	if expired > 0 {
		run.StateVersion++
		run.UpdatedAt = now
		evaluateAllFanInsLocked(run, now)
		refreshRunPhaseLocked(run)
		if err := s.persistRunLocked(run); err != nil {
			return nil, 0, err
		}
	}
	return mustCloneRun(run), expired, nil
}

func (s *RunStore) expireDueTimersLocked(run *WorkflowRun, now time.Time) int {
	expired := 0
	for i := range run.Waits {
		w := &run.Waits[i]
		if !isTimerWaitDue(w, now) {
			continue
		}
		w.Status = WaitExpired
		w.ConsumedAt = &now
		w.ConsumedBy = "timer-scheduler"
		if run.ConsumedTokens == nil {
			run.ConsumedTokens = make(map[string]time.Time)
		}
		run.ConsumedTokens[w.ResumeToken] = now
		if inv := findInvocation(run, w.StepName); inv != nil {
			inv.Status = StepExecCompleted
			inv.CompletedResult = `{"timerExpired":true}`
			inv.UpdatedAt = now
		}
		s.appendJournalEventLocked(run, "timer_expired", fmt.Sprintf("Timer wait %s deadline elapsed", w.WaitID), journal.StatusPassed,
			fmt.Sprintf("step=%s deadline=%s", w.StepName, w.TimerDeadline.Format(time.RFC3339)), "timer-scheduler", "", now)
		expired++
	}
	return expired
}

func isTimerWaitDue(w *WaitRecord, now time.Time) bool {
	return w.Status == WaitActive && w.Kind == WaitTimer && w.TimerDeadline != nil && !now.Before(*w.TimerDeadline)
}

// PauseRun stops new step scheduling without erasing active waits or in-flight attempt records.
func (s *RunStore) PauseRun(runID, actor, reason string) (*WorkflowRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	run, ok := s.runs[runID]
	if !ok {
		return nil, ErrRunNotFound
	}
	if isTerminalPhase(run.Phase) {
		return nil, ErrRunAlreadyTerminal
	}
	now := s.nowFn().UTC()
	run.Paused = true
	run.Phase = RunPaused
	run.PauseReason = strings.TrimSpace(reason)
	run.PausedBy = defaultActor(actor)
	run.PausedAt = &now
	run.StateVersion++
	run.UpdatedAt = now

	s.appendJournalEventLocked(run, "run_paused", "Workflow scheduling paused", journal.StatusPending,
		run.PauseReason, run.PausedBy, "", now)
	if err := s.persistRunLocked(run); err != nil {
		return nil, err
	}
	return mustCloneRun(run), nil
}

// ResumeScheduling lifts a pause and restores the run's scheduling phase from authoritative wait/step state.
func (s *RunStore) ResumeScheduling(runID, actor string) (*WorkflowRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	run, ok := s.runs[runID]
	if !ok {
		return nil, ErrRunNotFound
	}
	if isTerminalPhase(run.Phase) {
		return nil, ErrRunAlreadyTerminal
	}
	now := s.nowFn().UTC()
	run.Paused = false
	refreshRunPhaseLocked(run)
	run.StateVersion++
	run.UpdatedAt = now

	s.appendJournalEventLocked(run, "run_scheduling_resumed", "Workflow scheduling resumed", journal.StatusStarted,
		fmt.Sprintf("phase=%s", run.Phase), defaultActor(actor), "", now)
	if err := s.persistRunLocked(run); err != nil {
		return nil, err
	}
	return mustCloneRun(run), nil
}

// CancelRun transitions a run to cancelled and records in-flight operations and uncertain external
// outcomes separately from rollback or compensation.
func (s *RunStore) CancelRun(runID, actor, reason string) (*WorkflowRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	run, ok := s.runs[runID]
	if !ok {
		return nil, ErrRunNotFound
	}
	if isTerminalPhase(run.Phase) {
		return nil, ErrRunAlreadyTerminal
	}
	now := s.nowFn().UTC()
	inFlight, uncertain := collectCancellationEffectsLocked(run, now)
	for i := range run.Waits {
		if run.Waits[i].Status == WaitActive {
			run.Waits[i].Status = WaitCancelled
			run.Waits[i].ConsumedAt = &now
			run.Waits[i].ConsumedBy = defaultActor(actor)
		}
	}

	run.Paused = false
	run.Phase = RunCancelled
	run.Cancellation = &CancellationRecord{
		CancelledAt:            now,
		CancelledBy:            defaultActor(actor),
		Reason:                 strings.TrimSpace(reason),
		InFlightSteps:          inFlight,
		UncertainOutcomes:      uncertain,
		RollbackCompensation:   "not_started",
		RollbackBoundaryNotice: RunCancellationBoundaryNotice,
	}
	run.StateVersion++
	run.UpdatedAt = now

	s.appendJournalEventLocked(run, "run_cancelled", "Workflow run cancelled", journal.StatusAborted,
		fmt.Sprintf("inFlight=%d uncertain=%d rollback=not_started (%s)", len(inFlight), len(uncertain), run.Cancellation.Reason),
		run.Cancellation.CancelledBy, "", now)
	if err := s.persistRunLocked(run); err != nil {
		return nil, err
	}
	return mustCloneRun(run), nil
}

// ReplayAndPlanNext computes the next schedulable steps purely from persisted decisions and results.
// Completed steps are NEVER reissued.
func ReplayAndPlanNext(run *WorkflowRun) ReplayPlan {
	plan := ReplayPlan{
		RunID:                run.RunID,
		Phase:                run.Phase,
		ReissuedCallCount:    0,
		ReplayBoundaryNotice: RunReplayBoundaryNotice,
	}
	invByStep := indexRunInvocations(run, &plan)
	if run.Paused || isTerminalPhase(run.Phase) {
		return plan
	}
	condByStep := indexConditionDecisions(run)
	classifyPendingSteps(run, invByStep, condByStep, &plan)
	return plan
}

func indexRunInvocations(run *WorkflowRun, plan *ReplayPlan) map[string]*StepInvocationState {
	invByStep := make(map[string]*StepInvocationState, len(run.Invocations))
	for i := range run.Invocations {
		inv := &run.Invocations[i]
		invByStep[inv.StepName] = inv
		switch inv.Status {
		case StepExecCompleted:
			plan.AlreadyCompletedSteps = append(plan.AlreadyCompletedSteps, inv.StepName)
		case StepExecWaiting:
			plan.WaitingSteps = append(plan.WaitingSteps, inv.StepName)
		case StepExecPending, StepExecRunning, StepExecFailed, StepExecSkipped, StepExecCancelled, StepExecUncertain:
		}
	}
	return invByStep
}

func indexConditionDecisions(run *WorkflowRun) map[string]*ConditionDecision {
	condByStep := make(map[string]*ConditionDecision, len(run.Conditions))
	for i := range run.Conditions {
		condByStep[run.Conditions[i].StepName] = &run.Conditions[i]
	}
	return condByStep
}

func classifyPendingSteps(run *WorkflowRun, invByStep map[string]*StepInvocationState, condByStep map[string]*ConditionDecision, plan *ReplayPlan) {
	for i := range run.Steps {
		step := &run.Steps[i]
		inv := invByStep[step.Name]
		if inv == nil || inv.Status != StepExecPending {
			continue
		}
		if branchMismatch(step, condByStep) {
			plan.SkippedBranchSteps = append(plan.SkippedBranchSteps, step.Name)
			continue
		}
		if stepDependenciesSatisfied(step, invByStep, condByStep) {
			plan.NextSchedulableSteps = append(plan.NextSchedulableSteps, step.Name)
		}
	}
}

// ReconcileJournalProjection replays any unprojected scheduling events into #246's durable journal
// so partial writes between scheduling state and the journal stay recoverable.
func (s *RunStore) ReconcileJournalProjection(runID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	run, ok := s.runs[runID]
	if !ok {
		return 0, ErrRunNotFound
	}
	if s.journal == nil {
		return 0, nil
	}
	replayed := 0
	for i := range run.PendingProjections {
		entry := &run.PendingProjections[i]
		if entry.Projected {
			continue
		}
		if err := s.projectOneEntryLocked(run, entry); err != nil {
			return replayed, err
		}
		replayed++
	}
	if replayed > 0 {
		if err := s.persistRunLocked(run); err != nil {
			return replayed, err
		}
	}
	return replayed, nil
}

// GetRun returns a deep clone of one durable workflow run.
func (s *RunStore) GetRun(runID string) (*WorkflowRun, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, ok := s.runs[runID]
	if !ok {
		return nil, false
	}
	return mustCloneRun(run), true
}

// ListRuns returns clones of runs filtered by namespace and project, newest first.
func (s *RunStore) ListRuns(namespace, project string) []*WorkflowRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*WorkflowRun, 0, len(s.runs))
	for _, run := range s.runs {
		if namespace != "" && run.Namespace != namespace {
			continue
		}
		if project != "" && run.Project != project {
			continue
		}
		out = append(out, mustCloneRun(run))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].RunID < out[j].RunID
	})
	return out
}

// UpsertRun inserts or replaces a run snapshot in the store (used when hydrating from ConfigMap).
func (s *RunStore) UpsertRun(run *WorkflowRun) {
	if run == nil || run.RunID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cloned := mustCloneRun(run)
	s.runs[cloned.RunID] = cloned
	if cloned.Trigger.SourceEventID != "" && cloned.Trigger.TriggerID != "" {
		s.triggerDedup[triggerDedupKey(cloned.Namespace, cloned.Project, cloned.Trigger.SourceEventID, cloned.Trigger.TriggerID)] = cloned.RunID
	}
	for _, ct := range cloned.CoalescedTriggers {
		if ct.SourceEventID != "" && ct.TriggerID != "" {
			s.triggerDedup[triggerDedupKey(cloned.Namespace, cloned.Project, ct.SourceEventID, ct.TriggerID)] = cloned.RunID
		}
	}
}

func (s *RunStore) tryCoalesceIncidentLocked(req *SubmitTriggerRequest, dedupKey string, now time.Time) *SubmitTriggerResult {
	if req.TriggerPolicy.IncidentCoalescing != CoalesceOpen || strings.TrimSpace(req.Trigger.IncidentID) == "" {
		return nil
	}
	for _, existing := range s.runs {
		if isTerminalPhase(existing.Phase) {
			continue
		}
		if existing.Namespace == req.Namespace && existing.Project == req.Project && existing.Trigger.IncidentID == req.Trigger.IncidentID {
			delivery := req.Trigger
			delivery.ReceivedAt = now
			existing.CoalescedTriggers = append(existing.CoalescedTriggers, delivery)
			existing.StateVersion++
			existing.UpdatedAt = now
			s.triggerDedup[dedupKey] = existing.RunID
			s.appendJournalEventLocked(existing, "trigger_coalesced", "Incident trigger coalesced onto active run", journal.StatusPassed,
				fmt.Sprintf("incident=%s sourceEvent=%s", delivery.IncidentID, delivery.SourceEventID), delivery.Actor, "", now)
			if persistErr := s.persistRunLocked(existing); persistErr != nil {
				return &SubmitTriggerResult{
					Run:       mustCloneRun(existing),
					Coalesced: true,
					Reason:    fmt.Sprintf("incident %q coalesced onto active run %s (persist warning: %v)", delivery.IncidentID, existing.RunID, persistErr),
				}
			}
			return &SubmitTriggerResult{
				Run:       mustCloneRun(existing),
				Coalesced: true,
				Reason:    fmt.Sprintf("incident %q coalesced onto active run %s", delivery.IncidentID, existing.RunID),
			}
		}
	}
	return nil
}

func (s *RunStore) checkResourceConcurrencyLocked(req *SubmitTriggerRequest) error {
	if req.TriggerPolicy.ResourceConcurrency != ConcurrencyForbidOverlap {
		return nil
	}
	lockKey := strings.TrimSpace(req.TriggerPolicy.ResourceLockKey)
	if lockKey == "" {
		lockKey = strings.TrimSpace(req.Trigger.ResourceKey)
	}
	if lockKey == "" {
		return nil
	}
	for _, existing := range s.runs {
		if isTerminalPhase(existing.Phase) {
			continue
		}
		existingKey := strings.TrimSpace(existing.TriggerPolicy.ResourceLockKey)
		if existingKey == "" {
			existingKey = strings.TrimSpace(existing.Trigger.ResourceKey)
		}
		if existing.Namespace == req.Namespace && existing.Project == req.Project && existingKey == lockKey {
			return fmt.Errorf("%w: resource %q is already locked by active run %s", ErrResourceConcurrency, lockKey, existing.RunID)
		}
	}
	return nil
}

func (s *RunStore) requireFencedMutableRunLocked(runID string, fenceEpoch int64) (*WorkflowRun, error) {
	run, ok := s.runs[runID]
	if !ok {
		return nil, ErrRunNotFound
	}
	if isTerminalPhase(run.Phase) {
		return nil, ErrRunAlreadyTerminal
	}
	if fenceEpoch != run.Lease.FenceEpoch {
		return nil, fmt.Errorf("%w: caller epoch %d does not match active fence epoch %d", ErrStaleWorkerFence, fenceEpoch, run.Lease.FenceEpoch)
	}
	return run, nil
}

func (s *RunStore) markAttemptFencedLocked(run *WorkflowRun, stepName, attemptID string, staleEpoch int64, now time.Time) {
	inv := findInvocation(run, stepName)
	if inv != nil {
		if att := findAttempt(inv, attemptID); att != nil && att.Status == AttemptRunning {
			att.Status = AttemptFenced
			att.CompletedAt = &now
			att.ErrorMessage = fmt.Sprintf("fenced stale worker epoch %d (active %d)", staleEpoch, run.Lease.FenceEpoch)
		}
	}
	s.appendJournalEventLocked(run, "attempt_fenced", fmt.Sprintf("Stale attempt %s fenced", attemptID), journal.StatusAborted,
		fmt.Sprintf("step=%s staleEpoch=%d activeEpoch=%d", stepName, staleEpoch, run.Lease.FenceEpoch), "", attemptID, now)
}

func (s *RunStore) appendJournalEventLocked(run *WorkflowRun, op, title string, status journal.EventStatus, detail, actor, attemptID string, now time.Time) {
	seq := len(run.PendingProjections) + 1
	eventID := fmt.Sprintf("wf-%s-%04d-%s", run.RunID, seq, op)
	entry := RunJournalProjectionEntry{
		EventID:        eventID,
		OccurredAt:     now,
		Operation:      op,
		Title:          title,
		Status:         string(status),
		Detail:         detail,
		Actor:          actor,
		AttemptID:      attemptID,
		CausalParentID: run.LastCausalEventID,
		Projected:      false,
	}
	run.LastCausalEventID = eventID
	if s.journal != nil {
		if err := s.projectOneEntryLocked(run, &entry); err != nil {
			entry.Projected = false
		}
	}
	run.PendingProjections = append(run.PendingProjections, entry)
}

func (s *RunStore) projectOneEntryLocked(run *WorkflowRun, entry *RunJournalProjectionEntry) error {
	_, err := s.journal.Record(&journal.EventRecord{
		EventID:        entry.EventID,
		OccurredAt:     entry.OccurredAt,
		Namespace:      run.Namespace,
		Project:        run.Project,
		Application:    firstDetail(run.Application, run.PinnedWorkflow.WorkflowID),
		ReleaseName:    run.RunID,
		AttemptID:      entry.AttemptID,
		Revision:       fmt.Sprintf("v%d", run.PinnedWorkflow.Version),
		ClusterLabel:   run.ScopeLabel,
		Category:       journal.CategoryWorkflowRun,
		Operation:      entry.Operation,
		Title:          entry.Title,
		Status:         journal.EventStatus(entry.Status),
		Detail:         entry.Detail,
		Actor:          entry.Actor,
		CausalParentID: entry.CausalParentID,
		ResourceRef: &journal.ExecutionResourceRef{
			Kind:      "WorkflowRun",
			Namespace: run.Namespace,
			Name:      run.RunID,
		},
	})
	if err != nil {
		return fmt.Errorf("project workflow journal event %s: %w", entry.EventID, err)
	}
	entry.Projected = true
	return nil
}

func (s *RunStore) persistRunLocked(run *WorkflowRun) error {
	if s.dir == "" {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return fmt.Errorf("mkdir workflow run dir: %w", err)
	}
	raw, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workflow run: %w", err)
	}
	target := filepath.Join(s.dir, sanitizeRunFilename(run.RunID)+".json")
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("write workflow run temp file: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		return fmt.Errorf("atomic rename workflow run file: %w", err)
	}
	return nil
}

func (s *RunStore) loadAllFromDisk() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read workflow run dir: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		s.loadOneRunFile(filepath.Join(s.dir, entry.Name()))
	}
	return nil
}

func (s *RunStore) loadOneRunFile(fullPath string) {
	raw, err := os.ReadFile(fullPath) //nolint:gosec // Reads persisted run state inside store directory.
	if err != nil {
		return
	}
	var run WorkflowRun
	if err := json.Unmarshal(raw, &run); err != nil || run.RunID == "" {
		return
	}
	s.runs[run.RunID] = &run
	s.indexRunTriggersLocked(&run)
}

func (s *RunStore) indexRunTriggersLocked(run *WorkflowRun) {
	if run.Trigger.SourceEventID != "" && run.Trigger.TriggerID != "" {
		s.triggerDedup[triggerDedupKey(run.Namespace, run.Project, run.Trigger.SourceEventID, run.Trigger.TriggerID)] = run.RunID
	}
	for _, ct := range run.CoalescedTriggers {
		if ct.SourceEventID != "" && ct.TriggerID != "" {
			s.triggerDedup[triggerDedupKey(run.Namespace, run.Project, ct.SourceEventID, ct.TriggerID)] = run.RunID
		}
	}
}

func buildInitialWorkflowRun(req *SubmitTriggerRequest, now time.Time) *WorkflowRun {
	runID := deriveRunID(req.Namespace, req.Project, req.PinnedWorkflow.WorkflowID, req.Trigger.SourceEventID, req.Trigger.TriggerID)
	ttl := req.LeaseTTL
	if ttl <= 0 {
		ttl = defaultWorkerLeaseTTL
	}
	workerID := strings.TrimSpace(req.WorkerID)
	if workerID == "" {
		workerID = "controller-primary"
	}
	invs := make([]StepInvocationState, 0, len(req.Steps))
	for i := range req.Steps {
		st := &req.Steps[i]
		invID := fmt.Sprintf("inv-%s-1", st.Name)
		invs = append(invs, StepInvocationState{
			StepName:        st.Name,
			Kind:            st.Kind,
			ActionID:        st.ActionID,
			InvocationID:    invID,
			LogicalEffectID: fmt.Sprintf("eff-%s-%s-%s", runID, st.Name, invID),
			Status:          StepExecPending,
			HasExternalSide: st.HasExternalSide,
			UpdatedAt:       now,
		})
	}
	trig := req.Trigger
	if trig.ReceivedAt.IsZero() {
		trig.ReceivedAt = now
	}
	run := &WorkflowRun{
		SchemaVersion:  WorkflowRunSchemaVersion,
		RunID:          runID,
		Namespace:      defaultString(req.Namespace, "paprika-system"),
		Project:        defaultString(req.Project, "default"),
		Application:    req.Application,
		ScopeLabel:     req.ScopeLabel,
		StateVersion:   1,
		Phase:          RunRunning,
		PinnedWorkflow: req.PinnedWorkflow,
		PinnedActions:  append([]PinnedActionRef(nil), req.PinnedActions...),
		PinnedAgent:    req.PinnedAgent,
		TriggerPolicy:  req.TriggerPolicy,
		Trigger:        trig,
		Lease: WorkerLease{
			FenceEpoch: 1,
			WorkerID:   workerID,
			AcquiredAt: now,
			ExpiresAt:  now.Add(ttl),
		},
		Steps:          append([]WorkflowStepDef(nil), req.Steps...),
		Invocations:    invs,
		ConsumedTokens: make(map[string]time.Time),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	evaluateAllFanInsLocked(run, now)
	return run
}

func validateStepDefs(steps []WorkflowStepDef) error {
	seen := make(map[string]bool, len(steps))
	for i := range steps {
		name := strings.TrimSpace(steps[i].Name)
		if name == "" {
			return errors.New("workflow step name is required")
		}
		if seen[name] {
			return fmt.Errorf("%w: %s", ErrDuplicateLogicalStep, name)
		}
		seen[name] = true
	}
	return nil
}

func collectCancellationEffectsLocked(run *WorkflowRun, now time.Time) (inFlight []string, uncertain []UncertainOutcome) {
	for i := range run.Invocations {
		inv := &run.Invocations[i]
		if inv.Status != StepExecRunning {
			continue
		}
		inFlight = append(inFlight, inv.StepName)
		latestAtt := latestRunningAttempt(inv)
		if inv.HasExternalSide {
			inv.Status = StepExecUncertain
			if latestAtt != nil {
				latestAtt.Status = AttemptUncertain
				latestAtt.CompletedAt = &now
				latestAtt.EffectUncertain = true
			}
			uncertain = append(uncertain, UncertainOutcome{
				StepName:               inv.StepName,
				InvocationID:           inv.InvocationID,
				AttemptID:              attemptIDOrEmpty(latestAtt),
				LogicalEffectID:        inv.LogicalEffectID,
				ReconciliationRequired: true,
				Reason:                 "external side-effect step was in-flight during cancellation; reconcile target before any rollback or compensation",
			})
		} else {
			inv.Status = StepExecCancelled
			if latestAtt != nil {
				latestAtt.Status = AttemptCancelled
				latestAtt.CompletedAt = &now
			}
		}
		inv.UpdatedAt = now
	}
	return inFlight, uncertain
}

func evaluateAllFanInsLocked(run *WorkflowRun, now time.Time) {
	invByStep := make(map[string]*StepInvocationState, len(run.Invocations))
	for i := range run.Invocations {
		invByStep[run.Invocations[i].StepName] = &run.Invocations[i]
	}
	var nextFanIns []FanInState
	for i := range run.Steps {
		step := &run.Steps[i]
		if len(step.DependsOn)+len(step.OptionalDepends) < 2 && step.Kind != "fan_in" {
			continue
		}
		fi := computeFanInState(step, invByStep, now)
		nextFanIns = append(nextFanIns, fi)
	}
	run.FanIns = nextFanIns
}

func computeFanInState(step *WorkflowStepDef, invByStep map[string]*StepInvocationState, now time.Time) FanInState {
	fi := FanInState{
		StepName:          step.Name,
		RequiredInputs:    append([]string(nil), step.DependsOn...),
		OptionalInputs:    append([]string(nil), step.OptionalDepends...),
		CompletedRequired: make(map[string]string),
		CompletedOptional: make(map[string]string),
		UpdatedAt:         now,
	}
	collectFanInInputs(step.DependsOn, invByStep, fi.CompletedRequired, &fi.FailedRequired)
	collectFanInInputs(step.OptionalDepends, invByStep, fi.CompletedOptional, &fi.FailedOptional)
	if len(fi.FailedRequired) > 0 {
		fi.Satisfied = false
		fi.BlockedReason = "required upstream step(s) failed: " + strings.Join(fi.FailedRequired, ", ")
		return fi
	}
	if len(fi.CompletedRequired) == len(fi.RequiredInputs) && allOptionalSettled(step.OptionalDepends, invByStep) {
		fi.Satisfied = true
		return fi
	}
	fi.Satisfied = false
	fi.BlockedReason = fmt.Sprintf("waiting for %d/%d required inputs", len(fi.CompletedRequired), len(fi.RequiredInputs))
	return fi
}

func collectFanInInputs(names []string, invByStep map[string]*StepInvocationState, completed map[string]string, failed *[]string) {
	for _, dep := range names {
		inv := invByStep[dep]
		if inv == nil {
			continue
		}
		switch inv.Status {
		case StepExecCompleted:
			completed[dep] = inv.InvocationID
		case StepExecFailed, StepExecCancelled, StepExecUncertain:
			*failed = append(*failed, dep)
		case StepExecPending, StepExecRunning, StepExecWaiting, StepExecSkipped:
		}
	}
}

func allOptionalSettled(optional []string, invByStep map[string]*StepInvocationState) bool {
	for _, opt := range optional {
		inv := invByStep[opt]
		if inv == nil {
			continue
		}
		if inv.Status == StepExecPending || inv.Status == StepExecRunning || inv.Status == StepExecWaiting {
			return false
		}
	}
	return true
}

func refreshRunPhaseLocked(run *WorkflowRun) {
	if run.Paused {
		run.Phase = RunPaused
		return
	}
	if run.Phase == RunCancelled {
		return
	}
	for i := range run.Waits {
		if run.Waits[i].Status == WaitActive {
			run.Phase = RunWaiting
			return
		}
	}
	if hasFailedRequiredStep(run) {
		run.Phase = RunFailed
		return
	}
	plan := ReplayAndPlanNext(run)
	if len(plan.NextSchedulableSteps) == 0 && !hasRunningStep(run) {
		run.Phase = RunSucceeded
		return
	}
	run.Phase = RunRunning
}

func hasFailedRequiredStep(run *WorkflowRun) bool {
	optionalSet := make(map[string]bool)
	for i := range run.Steps {
		for _, opt := range run.Steps[i].OptionalDepends {
			optionalSet[opt] = true
		}
	}
	for i := range run.Invocations {
		inv := &run.Invocations[i]
		if inv.Status == StepExecFailed && !optionalSet[inv.StepName] {
			return true
		}
	}
	return false
}

func hasRunningStep(run *WorkflowRun) bool {
	for i := range run.Invocations {
		if run.Invocations[i].Status == StepExecRunning {
			return true
		}
	}
	return false
}

func branchMismatch(step *WorkflowStepDef, condByStep map[string]*ConditionDecision) bool {
	if strings.TrimSpace(step.BranchCondition) == "" {
		return false
	}
	dec := condByStep[step.BranchCondition]
	if dec == nil {
		return false
	}
	return string(dec.Outcome) != strings.TrimSpace(step.RequiredOutcome)
}

func stepDependenciesSatisfied(step *WorkflowStepDef, invByStep map[string]*StepInvocationState, condByStep map[string]*ConditionDecision) bool {
	if strings.TrimSpace(step.BranchCondition) != "" {
		dec := condByStep[step.BranchCondition]
		if dec == nil || string(dec.Outcome) != strings.TrimSpace(step.RequiredOutcome) {
			return false
		}
	}
	for _, dep := range step.DependsOn {
		inv := invByStep[dep]
		if inv == nil || inv.Status != StepExecCompleted {
			return false
		}
	}
	return allOptionalSettled(step.OptionalDepends, invByStep)
}

func upsertConditionDecision(run *WorkflowRun, dec *ConditionDecision) {
	for i := range run.Conditions {
		if run.Conditions[i].StepName == dec.StepName {
			run.Conditions[i] = *dec
			return
		}
	}
	run.Conditions = append(run.Conditions, *dec)
}

func findInvocation(run *WorkflowRun, stepName string) *StepInvocationState {
	for i := range run.Invocations {
		if run.Invocations[i].StepName == stepName {
			return &run.Invocations[i]
		}
	}
	return nil
}

func findAttempt(inv *StepInvocationState, attemptID string) *StepAttempt {
	for i := range inv.Attempts {
		if inv.Attempts[i].AttemptID == attemptID {
			return &inv.Attempts[i]
		}
	}
	return nil
}

func latestRunningAttempt(inv *StepInvocationState) *StepAttempt {
	for i := len(inv.Attempts) - 1; i >= 0; i-- {
		if inv.Attempts[i].Status == AttemptRunning {
			return &inv.Attempts[i]
		}
	}
	return nil
}

func findWait(run *WorkflowRun, waitID string) *WaitRecord {
	for i := range run.Waits {
		if run.Waits[i].WaitID == waitID {
			return &run.Waits[i]
		}
	}
	return nil
}

func isTerminalPhase(phase RunPhase) bool {
	return phase == RunSucceeded || phase == RunFailed || phase == RunCancelled
}

func triggerDedupKey(ns, project, sourceEventID, triggerID string) string {
	return strings.TrimSpace(ns) + "|" + strings.TrimSpace(project) + "|" + strings.TrimSpace(sourceEventID) + "::" + strings.TrimSpace(triggerID)
}

func deriveRunID(ns, project, workflowID, sourceEventID, triggerID string) string {
	sum := sha256.Sum256([]byte(ns + "|" + project + "|" + workflowID + "|" + sourceEventID + "|" + triggerID))
	return "run-" + hex.EncodeToString(sum[:6])
}

func deriveResumeToken(runID, invocationID, waitID string, openedAt time.Time) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d", runID, invocationID, waitID, openedAt.UnixNano())))
	return "rtok-" + hex.EncodeToString(sum[:12])
}

func sanitizeRunFilename(runID string) string {
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, runID)
	if clean == "" {
		return "run"
	}
	return clean
}

func mustCloneRun(src *WorkflowRun) *WorkflowRun {
	raw, err := json.Marshal(src)
	if err != nil {
		cp := *src
		return &cp
	}
	var out WorkflowRun
	if err := json.Unmarshal(raw, &out); err != nil {
		cp := *src
		return &cp
	}
	return &out
}

func attemptIDOrEmpty(att *StepAttempt) string {
	if att == nil {
		return ""
	}
	return att.AttemptID
}

func defaultString(v, fallback string) string {
	if trimmed := strings.TrimSpace(v); trimmed != "" {
		return trimmed
	}
	return fallback
}

func firstDetail(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func safeAttemptNum(n int) int32 {
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	if n < 0 {
		return 0
	}
	return int32(n)
}

// BuiltinSampleWorkflowRun creates a realistic deterministic canary-recovery durable run
// demonstrating pinned versions, completed steps, a 3-valued branch, fan-in, and active human-review wait.
func BuiltinSampleWorkflowRun(namespace, project string) *WorkflowRun {
	ns := defaultString(namespace, "commerce")
	proj := defaultString(project, "payments")
	t0 := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	deadline := t0.Add(30 * time.Minute)
	store, err := OpenRunStore(RunStoreOptions{Now: func() time.Time { return t0 }})
	if err != nil {
		return nil
	}

	res, err := store.SubmitTrigger(&SubmitTriggerRequest{
		Namespace:   ns,
		Project:     proj,
		Application: "checkout-api",
		ScopeLabel:  "checkout-api · Production / omega",
		PinnedWorkflow: PinnedWorkflowVersion{
			WorkflowID: "canary-recovery",
			Version:    7,
			Digest:     "sha256:77770000111122223333444455556666777788889999aaaabbbbccccddddeeee",
			Title:      "Canary recovery",
		},
		PinnedActions: []PinnedActionRef{
			{
				ActionID:               "kubernetes.patch-env",
				Version:                2,
				Digest:                 "sha256:22220000111122223333444455556666777788889999aaaabbbbccccddddeeee",
				ImplementationIdentity: "native://paprika.io/actions/kubernetes.patch-env@1.2.0",
				EffectType:             "mutate_config",
			},
			{
				ActionID:               "paprika.rollout-verify",
				Version:                1,
				Digest:                 "sha256:11110000111122223333444455556666777788889999aaaabbbbccccddddeeee",
				ImplementationIdentity: "native://paprika.io/actions/paprika.rollout-verify@1.0.0",
				EffectType:             "read",
			},
		},
		PinnedAgent: &PinnedAgentConfig{
			AgentID:           "incident-investigator",
			ModelID:           "gemini-2.5-pro",
			PromptDigest:      "sha256:aaaa0000111122223333444455556666",
			ToolPolicyVersion: "policy-v4",
			MaxCalls:          12,
		},
		TriggerPolicy: TriggerPolicy{
			IncidentCoalescing:  CoalesceOpen,
			ResourceConcurrency: ConcurrencyForbidOverlap,
			ResourceLockKey:     "Deployment/commerce/checkout-api-canary",
		},
		Trigger: TriggerDelivery{
			SourceEventID: "inc-284-alert-001",
			TriggerID:     "canary-latency-spike",
			IncidentID:    "INC-284",
			ResourceKey:   "Deployment/commerce/checkout-api-canary",
			Actor:         "alert-router",
			ReceivedAt:    t0,
		},
		Steps: []WorkflowStepDef{
			{Name: "collect_release_diff", Kind: "action", ActionID: "paprika.rollout-verify"},
			{Name: "collect_cohort_metrics", Kind: "action", ActionID: "paprika.rollout-verify"},
			{Name: "collect_trace_waits", Kind: "action", ActionID: "paprika.rollout-verify"},
			{Name: "investigate_cause", Kind: "agent", DependsOn: []string{"collect_release_diff", "collect_cohort_metrics"}, OptionalDepends: []string{"collect_trace_waits"}},
			{Name: "plan_ready", Kind: "condition", DependsOn: []string{"investigate_cause"}},
			{Name: "capture_investigation", Kind: "action", BranchCondition: "plan_ready", RequiredOutcome: "unknown"},
			{Name: "review_change", Kind: "wait", BranchCondition: "plan_ready", RequiredOutcome: "true", RequiresApproval: true},
			{Name: "apply_configuration", Kind: "action", ActionID: "kubernetes.patch-env", DependsOn: []string{"review_change"}, HasExternalSide: true},
			{Name: "verify_outcome", Kind: "action", ActionID: "paprika.rollout-verify", DependsOn: []string{"apply_configuration"}},
		},
		WorkerID: "controller-omega-0",
	})
	if err != nil || res == nil || res.Run == nil {
		return nil
	}
	runID := res.Run.RunID
	epoch := res.Run.Lease.FenceEpoch
	for _, st := range []struct {
		name string
		out  string
	}{
		{"collect_release_diff", `{"diff":"DB_POOL_MAX 50 -> 5","revision":"v2.8.1"}`},
		{"collect_cohort_metrics", `{"canaryP95Ms":1240,"stableP95Ms":210}`},
		{"collect_trace_waits", `{"dbWaitMs":730}`},
		{"investigate_cause", `{"finding":"Pool cap regressed from 50 to 5 in v2.8.1","planId":"plan-42"}`},
	} {
		att, aErr := store.StartStepAttempt(runID, st.name, "controller-omega-0", epoch)
		if aErr != nil {
			continue
		}
		if _, cErr := store.CompleteStepAttempt(runID, st.name, att.AttemptID, epoch, true, st.out, ""); cErr != nil {
			return nil
		}
	}
	if _, err := store.RecordConditionDecision(runID, "plan_ready", "att-cond-1", epoch, "plan.confidence >= 0.8 && target.preflight == ok", BranchTrue, "review_change", nil); err != nil {
		return nil
	}
	if _, err := store.OpenWait(runID, "review_change", epoch, WaitHumanReview, &deadline, "plan-42", `{"planId":"plan-42","target":"Deployment/checkout-api-canary","revision":"v2.8.1","proposedDiff":{"DB_POOL_MAX":{"from":5,"to":50}}}`); err != nil {
		return nil
	}

	run, _ := store.GetRun(runID)
	return run
}
