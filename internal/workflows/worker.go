package workflows

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/journal"
)

const (
	workflowRunConfigMapKindLabel = "paprika.io/kind"
	workflowRunConfigMapKindValue = "workflow-run"
	workflowRunConfigMapDataKey   = "run.json"

	defaultWorkerPollInterval = 5 * time.Second
	defaultWorkerStepTimeout  = 15 * time.Second
)

// StepExecutionFunc executes one policy-approved read-only workflow step and returns
// a structured JSON receipt string.
type StepExecutionFunc func(ctx context.Context, run *WorkflowRun, step *WorkflowStepDef) (resultJSON string, err error)

// WorkerConfig configures the bounded background WorkflowPlatform run worker.
type WorkerConfig struct {
	Client       client.Client
	Namespace    string
	WorkerID     string
	PollInterval time.Duration
	LeaseTTL     time.Duration
	Journal      *journal.Store
	Runner       StepExecutionFunc
	Now          func() time.Time
}

// RunWorker polls persisted workflow-run ConfigMaps, acquires monotonic fenced worker
// leases, expires due timer waits, opens human-review waits for approval-gated or
// side-effect steps, executes safe read-only diagnostic steps, and persists receipts.
type RunWorker struct {
	client       client.Client
	namespace    string
	workerID     string
	pollInterval time.Duration
	leaseTTL     time.Duration
	journal      *journal.Store
	runner       StepExecutionFunc
	nowFn        func() time.Time
}

// NewRunWorker constructs a bounded WorkflowPlatform execution worker.
func NewRunWorker(cfg *WorkerConfig) (*RunWorker, error) {
	if cfg == nil || cfg.Client == nil {
		return nil, errors.New("workflow run worker requires a kubernetes client")
	}
	workerID := strings.TrimSpace(cfg.WorkerID)
	if workerID == "" {
		host, err := os.Hostname()
		if err != nil || host == "" {
			host = "paprika-worker"
		}
		workerID = fmt.Sprintf("%s-%d", host, os.Getpid())
	}
	poll := cfg.PollInterval
	if poll <= 0 {
		poll = defaultWorkerPollInterval
	}
	ttl := cfg.LeaseTTL
	if ttl <= 0 {
		ttl = defaultWorkerLeaseTTL
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	runner := cfg.Runner
	if runner == nil {
		runner = ClusterDiagnosticStepRunner(cfg.Client)
	}
	return &RunWorker{
		client:       cfg.Client,
		namespace:    strings.TrimSpace(cfg.Namespace),
		workerID:     workerID,
		pollInterval: poll,
		leaseTTL:     ttl,
		journal:      cfg.Journal,
		runner:       runner,
		nowFn:        nowFn,
	}, nil
}

// Run polls and advances eligible workflow runs until ctx is cancelled.
func (w *RunWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.Tick(ctx)
		}
	}
}

// Tick executes one bounded scheduling sweep over persisted workflow-run ConfigMaps
// and returns the count of runs whose state advanced and persisted cleanly.
func (w *RunWorker) Tick(ctx context.Context) int {
	var cms corev1.ConfigMapList
	listOpts := []client.ListOption{
		client.MatchingLabels{workflowRunConfigMapKindLabel: workflowRunConfigMapKindValue},
	}
	if w.namespace != "" {
		listOpts = append(listOpts, client.InNamespace(w.namespace))
	}
	if err := w.client.List(ctx, &cms, listOpts...); err != nil {
		slog.Warn("workflow worker failed to list workflow-run ConfigMaps", "error", err)
		return 0
	}
	advanced := 0
	for i := range cms.Items {
		if ctx.Err() != nil {
			return advanced
		}
		if w.processConfigMap(ctx, &cms.Items[i]) {
			advanced++
		}
	}
	return advanced
}

func (w *RunWorker) processConfigMap(ctx context.Context, cm *corev1.ConfigMap) bool {
	run, ok := decodeRunConfigMap(cm)
	if !ok || !isWorkerEligibleRun(run) {
		return false
	}
	store, err := OpenRunStore(RunStoreOptions{Now: w.nowFn, Journal: w.journal})
	if err != nil {
		return false
	}
	store.UpsertRun(run)

	if !w.reconcileRunState(ctx, store, run) {
		return false
	}
	latest, exists := store.GetRun(run.RunID)
	if !exists {
		return false
	}
	if err := w.persistConfigMap(ctx, cm, latest); err != nil {
		slog.Warn("workflow worker failed to persist advanced run", "runId", run.RunID, "error", err)
		return false
	}
	return true
}

func (w *RunWorker) reconcileRunState(ctx context.Context, store *RunStore, run *WorkflowRun) bool {
	lease, err := store.AcquireWorkerLease(run.RunID, w.workerID, w.leaseTTL, hasUnclaimedInitialLease(run))
	if err != nil {
		// Another worker owns an active lease or the run became terminal.
		return false
	}
	changed := false
	if _, expired, expErr := store.ExpireElapsedTimers(run.RunID, lease.FenceEpoch); expErr == nil && expired > 0 {
		changed = true
	}
	if w.advanceReadySteps(ctx, store, run.RunID, lease.FenceEpoch) {
		changed = true
	}
	if !changed {
		return false
	}
	if _, recErr := store.ReconcileJournalProjection(run.RunID); recErr != nil {
		slog.Warn("workflow worker failed to reconcile journal projection", "runId", run.RunID, "error", recErr)
	}
	return true
}

// hasUnclaimedInitialLease reports whether a run still carries only the initial
// SubmitTrigger placeholder lease and has not yet been claimed by a concrete worker.
func hasUnclaimedInitialLease(run *WorkflowRun) bool {
	return run != nil && run.Lease.FenceEpoch == 1 && run.Lease.WorkerID == "controller-primary"
}

func (w *RunWorker) advanceReadySteps(ctx context.Context, store *RunStore, runID string, fenceEpoch int64) bool {
	changed := false
	for {
		run, ok := store.GetRun(runID)
		if !ok || !isWorkerEligibleRun(run) {
			return changed
		}
		step := nextReadyStep(run)
		if step == nil {
			return changed
		}
		if step.RequiresApproval || step.HasExternalSide || step.Kind == "wait" {
			if _, err := store.OpenWait(
				runID,
				step.Name,
				fenceEpoch,
				WaitHumanReview,
				nil,
				fmt.Sprintf("%s:%s", runID, step.Name),
				`{"policy":"requires_explicit_approval"}`,
			); err == nil {
				changed = true
			}
			return changed
		}
		if !w.executeSafeStep(ctx, store, run, step, fenceEpoch) {
			return changed
		}
		changed = true
	}
}

func (w *RunWorker) executeSafeStep(
	ctx context.Context,
	store *RunStore,
	run *WorkflowRun,
	step *WorkflowStepDef,
	fenceEpoch int64,
) bool {
	attempt, err := store.StartStepAttempt(run.RunID, step.Name, w.workerID, fenceEpoch)
	if err != nil {
		return false
	}
	stepCtx, cancel := context.WithTimeout(ctx, defaultWorkerStepTimeout)
	defer cancel()

	resultJSON, runErr := w.runner(stepCtx, run, step)
	succeeded := runErr == nil
	errMsg := ""
	if runErr != nil {
		errMsg = runErr.Error()
	}
	if _, compErr := store.CompleteStepAttempt(run.RunID, step.Name, attempt.AttemptID, fenceEpoch, succeeded, resultJSON, errMsg); compErr != nil {
		return false
	}
	return true
}

func (w *RunWorker) persistConfigMap(ctx context.Context, cm *corev1.ConfigMap, run *WorkflowRun) error {
	payload, err := json.Marshal(run)
	if err != nil {
		return fmt.Errorf("marshal workflow run: %w", err)
	}
	updated := cm.DeepCopy()
	if updated.Data == nil {
		updated.Data = make(map[string]string)
	}
	updated.Data[workflowRunConfigMapDataKey] = string(payload)
	if err := w.client.Update(ctx, updated); err != nil {
		return fmt.Errorf("update workflow run ConfigMap %s/%s: %w", updated.Namespace, updated.Name, err)
	}
	return nil
}

// RunConfigMapName is the name that a saved run is found by.
func RunConfigMapName(runID string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(runID))))
	return "paprika-wfrun-" + hex.EncodeToString(sum[:8])
}

func decodeRunConfigMap(cm *corev1.ConfigMap) (*WorkflowRun, bool) {
	if cm == nil || cm.Data == nil {
		return nil, false
	}
	raw := strings.TrimSpace(cm.Data[workflowRunConfigMapDataKey])
	if raw == "" {
		return nil, false
	}
	var run WorkflowRun
	if json.Unmarshal([]byte(raw), &run) != nil || run.RunID == "" {
		return nil, false
	}
	return &run, true
}

func isWorkerEligibleRun(run *WorkflowRun) bool {
	if run == nil || run.Paused {
		return false
	}
	switch run.Phase {
	case RunPending, RunRunning, RunWaiting:
		return true
	case RunPaused, RunSucceeded, RunFailed, RunCancelled:
		return false
	default:
		return false
	}
}

func nextReadyStep(run *WorkflowRun) *WorkflowStepDef {
	statusByStep := make(map[string]StepExecStatus, len(run.Invocations))
	for i := range run.Invocations {
		statusByStep[run.Invocations[i].StepName] = run.Invocations[i].Status
	}
	for i := range run.Steps {
		step := &run.Steps[i]
		if statusByStep[step.Name] != StepExecPending {
			continue
		}
		if stepDependenciesCompleted(step.DependsOn, statusByStep) {
			return step
		}
	}
	return nil
}

func stepDependenciesCompleted(deps []string, statusByStep map[string]StepExecStatus) bool {
	for _, dep := range deps {
		if statusByStep[dep] != StepExecCompleted {
			return false
		}
	}
	return true
}

// ClusterDiagnosticStepRunner builds a strictly read-only step executor that inspects
// the target Paprika Application status in Kubernetes and emits a durable JSON receipt.
func ClusterDiagnosticStepRunner(k8sClient client.Client) StepExecutionFunc {
	return func(ctx context.Context, run *WorkflowRun, step *WorkflowStepDef) (string, error) {
		receipt := map[string]any{
			"kind":        "diagnostic_read",
			"step":        step.Name,
			"stepKind":    step.Kind,
			"actionId":    step.ActionID,
			"namespace":   run.Namespace,
			"project":     run.Project,
			"application": run.Application,
			"observedAt":  time.Now().UTC().Format(time.RFC3339),
		}
		if k8sClient != nil && run.Application != "" && run.Namespace != "" {
			var app pipelinesv1alpha1.Application
			if err := k8sClient.Get(ctx, client.ObjectKey{Namespace: run.Namespace, Name: run.Application}, &app); err == nil {
				receipt["applicationPhase"] = string(app.Status.Phase)
				receipt["applicationGeneration"] = app.Generation
				receipt["observedGeneration"] = app.Status.ObservedGeneration
			} else {
				receipt["applicationLookup"] = "not_found"
			}
		}
		encoded, err := json.Marshal(receipt)
		if err != nil {
			return "", fmt.Errorf("encode diagnostic receipt: %w", err)
		}
		return string(encoded), nil
	}
}
