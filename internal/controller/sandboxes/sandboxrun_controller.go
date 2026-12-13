package sandboxes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	sb "github.com/benebsworth/paprika/internal/sandboxes"
)

// SandboxRunReconciler reconciles sandboxes.paprika.io/v1alpha1 SandboxRun executions (#283).
type SandboxRunReconciler struct {
	client.Client
	Scheme    *runtime.Scheme
	Registry  *sb.Registry
	Telemetry *sb.Telemetry
	NowFn     func() time.Time
}

// Reconcile resolves target Sandbox in the same namespace, fences attempts by UID & lease epoch,
// never replays unknown outcomes, and exports validated guest artifacts (#283).
func (r *SandboxRunReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var run sandboxv1alpha1.SandboxRun
	if err := r.Get(ctx, req.NamespacedName, &run); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, fmt.Errorf("getting sandboxrun: %w", err)
	}
	if isTerminalRunPhase(run.Status.Phase) {
		return ctrl.Result{}, nil
	}

	sandbox, res, done, err := r.resolveTargetSandbox(ctx, &run)
	if err != nil || done {
		return res, err
	}
	if err := r.validateArtifactPaths(&run); err != nil {
		return r.finishFailed(ctx, &run, "InvalidArtifactPath", err.Error())
	}

	if run.Status.ExecutionID == "" {
		return r.pinRunLease(ctx, &run, sandbox)
	}
	return r.reconcilePinnedExecution(ctx, &run, sandbox)
}

func (r *SandboxRunReconciler) resolveTargetSandbox(
	ctx context.Context,
	run *sandboxv1alpha1.SandboxRun,
) (target *sandboxv1alpha1.Sandbox, res ctrl.Result, done bool, err error) {
	var sandbox sandboxv1alpha1.Sandbox
	key := types.NamespacedName{Namespace: run.Namespace, Name: string(run.Spec.SandboxRef.Name)}
	if getErr := r.Get(ctx, key, &sandbox); getErr != nil {
		if apierrors.IsNotFound(getErr) {
			fres, ferr := r.finishFailed(ctx, run, "SandboxNotFound", "referenced sandbox does not exist in namespace")
			return nil, fres, true, ferr
		}
		return nil, ctrl.Result{}, true, fmt.Errorf("getting target sandbox: %w", getErr)
	}
	if reason, msg := checkSandboxUIDMatch(run, &sandbox); reason != "" {
		fres, ferr := r.finishFailed(ctx, run, reason, msg)
		return nil, fres, true, ferr
	}
	return r.checkSandboxReadiness(ctx, run, &sandbox)
}

func checkSandboxUIDMatch(run *sandboxv1alpha1.SandboxRun, sandbox *sandboxv1alpha1.Sandbox) (reason, msg string) {
	if run.Spec.SandboxRef.UID != "" && sandbox.UID != run.Spec.SandboxRef.UID {
		return "SandboxUIDMismatch", "target sandbox UID does not match spec.sandboxRef.uid"
	}
	if run.Status.SandboxUID != "" && sandbox.UID != run.Status.SandboxUID {
		return "SandboxRecreated", "sandbox was recreated with a new UID; refusing to inherit active run"
	}
	return "", ""
}

func (r *SandboxRunReconciler) checkSandboxReadiness(
	ctx context.Context,
	run *sandboxv1alpha1.SandboxRun,
	sandbox *sandboxv1alpha1.Sandbox,
) (target *sandboxv1alpha1.Sandbox, res ctrl.Result, done bool, err error) {
	switch sandbox.Status.Phase {
	case sandboxv1alpha1.SandboxReady:
		if sandbox.Status.ProviderRef == nil {
			return nil, ctrl.Result{RequeueAfter: 2 * time.Second}, true, nil
		}
		return sandbox, ctrl.Result{}, false, nil
	case sandboxv1alpha1.SandboxFailed, sandboxv1alpha1.SandboxTerminating:
		fres, ferr := r.finishFailed(ctx, run, "SandboxUnavailable", "target sandbox is "+string(sandbox.Status.Phase))
		return nil, fres, true, ferr
	case sandboxv1alpha1.SandboxPending, sandboxv1alpha1.SandboxProvisioning, sandboxv1alpha1.SandboxDegraded:
		return r.markRunPending(ctx, run)
	default:
		return r.markRunPending(ctx, run)
	}
}

func (r *SandboxRunReconciler) markRunPending(
	ctx context.Context,
	run *sandboxv1alpha1.SandboxRun,
) (target *sandboxv1alpha1.Sandbox, res ctrl.Result, done bool, err error) {
	if run.Status.Phase == "" {
		run.Status.Phase = sandboxv1alpha1.RunPending
		run.Status.ObservedGeneration = run.Generation
		if uerr := r.Status().Update(ctx, run); uerr != nil {
			return nil, ctrl.Result{}, true, fmt.Errorf("marking run pending: %w", uerr)
		}
	}
	return nil, ctrl.Result{RequeueAfter: 2 * time.Second}, true, nil
}

func (r *SandboxRunReconciler) pinRunLease(
	ctx context.Context,
	run *sandboxv1alpha1.SandboxRun,
	sandbox *sandboxv1alpha1.Sandbox,
) (ctrl.Result, error) {
	now := r.now()
	started := metav1.NewTime(now)
	run.Status.SandboxUID = sandbox.UID
	run.Status.Attempt = 1
	run.Status.LeaseEpoch = 1
	run.Status.ExecutionID = fmt.Sprintf("run-%s-a%d", run.UID, run.Status.Attempt)
	run.Status.Phase = sandboxv1alpha1.RunRunning
	run.Status.StartedAt = &started
	run.Status.ObservedGeneration = run.Generation
	setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "Dispatched", "lease pinned before provider dispatch", run.Generation, now)
	if err := r.Status().Update(ctx, run); err != nil {
		return ctrl.Result{}, fmt.Errorf("pinning sandboxrun lease status: %w", err)
	}
	return r.reconcilePinnedExecution(ctx, run, sandbox)
}

func (r *SandboxRunReconciler) reconcilePinnedExecution(
	ctx context.Context,
	run *sandboxv1alpha1.SandboxRun,
	sandbox *sandboxv1alpha1.Sandbox,
) (ctrl.Result, error) {
	ref := sandbox.Status.ProviderRef
	provider, ok := r.Registry.Get(ref.Adapter)
	if !ok {
		return r.finishFailed(ctx, run, "ProviderNotRegistered", fmt.Sprintf("provider %q not registered", ref.Adapter))
	}

	// Always inspect existing ExecutionID first so controller restarts or lost responses never duplicate execution (#283).
	execRes, err := provider.InspectExec(ctx, ref.ID, run.Status.ExecutionID)
	if err == nil {
		return r.applyExecResult(ctx, run, ref.Adapter, &execRes)
	}
	if !errors.Is(err, sb.ErrExecNotFound) {
		r.Telemetry.RecordRetry(ctx, ref.Adapter, "inspect_exec")
		return ctrl.Result{RequeueAfter: BoundedBackoff(int(run.Status.Attempt))}, nil
	}

	execReq := r.buildExecRequest(run, sandbox)
	execRes, err = r.dispatchExec(ctx, provider, sandbox, &execReq)
	if errors.Is(err, sb.ErrOutcomeUncertain) {
		// Uncertain dispatch: check provider state on next reconcile rather than blindly re-executing (#283).
		r.Telemetry.RecordRetry(ctx, ref.Adapter, "exec_uncertain")
		setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "OutcomeUncertain", "inspecting provider before any retry", run.Generation, r.now())
		if uerr := r.Status().Update(ctx, run); uerr != nil {
			return ctrl.Result{}, fmt.Errorf("recording uncertain outcome condition: %w", uerr)
		}
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}
	if err != nil {
		return r.finishFailed(ctx, run, "DispatchFailed", sb.RedactSecrets(err.Error()))
	}
	return r.applyExecResult(ctx, run, ref.Adapter, &execRes)
}

func (r *SandboxRunReconciler) dispatchExec(
	ctx context.Context,
	provider sb.Provider,
	sandbox *sandboxv1alpha1.Sandbox,
	req *sb.ExecRequest,
) (sb.ExecResult, error) {
	mode := "preferred"
	if sandbox.Spec.Execution != nil && sandbox.Spec.Execution.AgentMode != "" {
		mode = sandbox.Spec.Execution.AgentMode
	}
	agentExec, hasAgent := provider.(sb.GuestAgentExecutor)
	if mode == "required" && !hasAgent {
		return sb.ExecResult{}, errors.New("guest agent execution required but provider does not support guest agent")
	}
	if (mode == "required" || mode == "preferred") && hasAgent {
		req.UseGuestAgent = true
		res, err := agentExec.ExecuteViaAgent(ctx, req)
		if err != nil {
			return sb.ExecResult{}, fmt.Errorf("executing via guest agent: %w", err)
		}
		return res, nil
	}
	res, err := provider.Exec(ctx, req)
	if err != nil {
		return sb.ExecResult{}, fmt.Errorf("executing via provider: %w", err)
	}
	return res, nil
}

func (r *SandboxRunReconciler) applyExecResult(
	ctx context.Context,
	run *sandboxv1alpha1.SandboxRun,
	adapter string,
	res *sb.ExecResult,
) (ctrl.Result, error) {
	now := r.now()
	switch res.State {
	case "running":
		return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
	case "unknown":
		return r.finishUnknownExec(ctx, run, adapter, now)
	case "succeeded", "failed":
		return r.finishTerminalExec(ctx, run, adapter, res, now)
	default:
		return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
	}
}

func (r *SandboxRunReconciler) finishUnknownExec(ctx context.Context, run *sandboxv1alpha1.SandboxRun, adapter string, now time.Time) (ctrl.Result, error) {
	// Never replay an unknown outcome; exitCode remains nil (#283).
	finished := metav1.NewTime(now)
	run.Status.Phase = sandboxv1alpha1.RunUnknown
	run.Status.ExitCode = nil
	run.Status.FinishedAt = &finished
	run.Status.ObservedGeneration = run.Generation
	setCondition(&run.Status.Conditions, "Ready", metav1.ConditionUnknown, "OutcomeUnknown", "provider reported unknown execution outcome; replay blocked", run.Generation, now)
	if err := r.Status().Update(ctx, run); err != nil {
		return ctrl.Result{}, fmt.Errorf("marking run unknown: %w", err)
	}
	r.recordExecDuration(ctx, run, adapter, string(sandboxv1alpha1.RunUnknown), now)
	return ctrl.Result{}, nil
}

func (r *SandboxRunReconciler) finishTerminalExec(ctx context.Context, run *sandboxv1alpha1.SandboxRun, adapter string, res *sb.ExecResult, now time.Time) (ctrl.Result, error) {
	artifactRefs, err := r.exportArtifacts(ctx, run, res.ExportedPaths)
	if err != nil {
		return r.finishFailed(ctx, run, "ArtifactExportFailed", err.Error())
	}
	finished := metav1.NewTime(now)
	if !res.FinishedAt.IsZero() {
		finished = metav1.NewTime(res.FinishedAt.UTC())
	}
	run.Status.FinishedAt = &finished
	run.Status.ArtifactRefs = artifactRefs
	run.Status.ObservedGeneration = run.Generation
	if res.ExitCode != nil {
		code := *res.ExitCode
		run.Status.ExitCode = &code
	}
	if res.State == "succeeded" {
		run.Status.Phase = sandboxv1alpha1.RunSucceeded
		setCondition(&run.Status.Conditions, "Ready", metav1.ConditionTrue, "Succeeded", "execution completed with exit code 0", run.Generation, now)
	} else {
		run.Status.Phase = sandboxv1alpha1.RunFailed
		setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "NonZeroExit", "execution exited non-zero", run.Generation, now)
	}
	if err := r.Status().Update(ctx, run); err != nil {
		return ctrl.Result{}, fmt.Errorf("updating terminal run status: %w", err)
	}
	r.recordExecDuration(ctx, run, adapter, string(run.Status.Phase), now)
	return ctrl.Result{}, nil
}

func (r *SandboxRunReconciler) exportArtifacts(ctx context.Context, run *sandboxv1alpha1.SandboxRun, paths []string) ([]sandboxv1alpha1.LocalResourceName, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	refs := make([]sandboxv1alpha1.LocalResourceName, 0, len(paths))
	for i, guestPath := range paths {
		if err := validateGuestArtifactPath(guestPath); err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(run.Namespace + "/" + run.Name + ":" + guestPath))
		artName := fmt.Sprintf("%s-art-%d-%s", run.Name, i, hex.EncodeToString(sum[:4]))
		art := &pipelinesv1alpha1.Artifact{
			ObjectMeta: metav1.ObjectMeta{
				Name:      artName,
				Namespace: run.Namespace,
				Labels: map[string]string{
					"sandboxes.paprika.io/sandbox-run": run.Name,
					"sandboxes.paprika.io/sandbox":     string(run.Spec.SandboxRef.Name),
				},
			},
			Spec: pipelinesv1alpha1.ArtifactSpec{
				Type:      "configmap",
				Reference: guestPath,
				Digest:    "sha256:" + hex.EncodeToString(sum[:]),
				Provenance: pipelinesv1alpha1.ArtifactProvenance{
					Pipeline: string(run.Spec.SandboxRef.Name),
					Build:    run.Status.ExecutionID,
					Step:     run.Name,
				},
			},
		}
		if err := r.Create(ctx, art); err != nil && !apierrors.IsAlreadyExists(err) {
			return nil, fmt.Errorf("creating artifact %s: %w", artName, err)
		}
		refs = append(refs, sandboxv1alpha1.LocalResourceName(artName))
	}
	return refs, nil
}

func (r *SandboxRunReconciler) validateArtifactPaths(run *sandboxv1alpha1.SandboxRun) error {
	for _, p := range run.Spec.ArtifactPaths {
		if err := validateGuestArtifactPath(p); err != nil {
			return err
		}
	}
	return nil
}

func validateGuestArtifactPath(guestPath string) error {
	if !strings.HasPrefix(guestPath, "/") {
		return fmt.Errorf("artifact path %q must be absolute", guestPath)
	}
	if strings.Contains(guestPath, "..") || path.Clean(guestPath) != strings.TrimRight(guestPath, "/") && guestPath != "/" {
		return fmt.Errorf("artifact path %q contains disallowed traversal or uncleaned segments", guestPath)
	}
	return nil
}

func (r *SandboxRunReconciler) buildExecRequest(run *sandboxv1alpha1.SandboxRun, sandbox *sandboxv1alpha1.Sandbox) sb.ExecRequest {
	timeoutSec := run.Spec.TimeoutSeconds
	if timeoutSec <= 0 {
		timeoutSec = 600
	}
	return sb.ExecRequest{
		InstanceID:    sandbox.Status.ProviderRef.ID,
		ExecutionID:   run.Status.ExecutionID,
		LeaseEpoch:    run.Status.LeaseEpoch,
		Attempt:       run.Status.Attempt,
		Command:       run.Spec.Command,
		Timeout:       time.Duration(timeoutSec) * time.Second,
		ArtifactPaths: run.Spec.ArtifactPaths,
	}
}

func (r *SandboxRunReconciler) finishFailed(ctx context.Context, run *sandboxv1alpha1.SandboxRun, reason, msg string) (ctrl.Result, error) {
	now := r.now()
	finished := metav1.NewTime(now)
	run.Status.Phase = sandboxv1alpha1.RunFailed
	run.Status.FinishedAt = &finished
	run.Status.ObservedGeneration = run.Generation
	setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, reason, msg, run.Generation, now)
	if err := r.Status().Update(ctx, run); err != nil {
		return ctrl.Result{}, fmt.Errorf("updating failed sandboxrun status: %w", err)
	}
	return ctrl.Result{}, nil
}

func (r *SandboxRunReconciler) recordExecDuration(ctx context.Context, run *sandboxv1alpha1.SandboxRun, adapter, phase string, now time.Time) {
	if run.Status.StartedAt == nil {
		return
	}
	r.Telemetry.RecordExec(ctx, adapter, phase, now.Sub(run.Status.StartedAt.Time))
}

func (r *SandboxRunReconciler) now() time.Time {
	if r.NowFn != nil {
		return r.NowFn().UTC()
	}
	return time.Now().UTC()
}

func isTerminalRunPhase(p sandboxv1alpha1.SandboxRunPhase) bool {
	return p == sandboxv1alpha1.RunSucceeded || p == sandboxv1alpha1.RunFailed || p == sandboxv1alpha1.RunUnknown
}
