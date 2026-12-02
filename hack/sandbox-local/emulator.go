// Package main runs a disposable development control plane and a compute emulator.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	projectapi "github.com/benebsworth/paprika/api/core/v1alpha1"
	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	"github.com/benebsworth/paprika/internal/sandbox/lifecycle"
)

const (
	namespace     = "paprika-sandbox-local"
	project       = "research-team"
	adapter       = "local-emulator"
	finalizer     = "sandboxes.paprika.io/local-instance"
	instanceLabel = "sandboxes.paprika.io/local-instance"
	lastActivity  = "lastActivity"
	// The ConfigMap is a bounded ledger for this single-instance fixture.
	maxReceipts = 32
	maxOutput   = 4096
)

type emulator struct{ api client.Client }

type receipt struct {
	ExitCode   int32       `json:"exitCode"`
	Stdout     string      `json:"stdout"`
	FinishedAt metav1.Time `json:"finishedAt"`
}

func instanceKey(box *api.Sandbox) client.ObjectKey {
	return client.ObjectKey{Namespace: box.Namespace, Name: "instance-" + string(box.UID)}
}

// These writes will be observed again from the API on the next step.
func needsRetry(err error) bool {
	return apierrors.IsConflict(err) || apierrors.IsNotFound(err) || apierrors.IsAlreadyExists(err)
}

func operationError(operation string, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return nil
}

func (e emulator) step(ctx context.Context) error {
	return stepWorkloads(ctx, e.api, e.sandbox, e.run)
}

func stepWorkloads(ctx context.Context, cl client.Client, sandbox func(context.Context, *api.Sandbox) error, run func(context.Context, *api.SandboxRun) error) error {
	var boxes api.SandboxList
	if err := cl.List(ctx, &boxes, client.InNamespace(namespace)); err != nil {
		return fmt.Errorf("list sandboxes: %w", err)
	}
	for i := range boxes.Items {
		if err := sandbox(ctx, &boxes.Items[i]); err != nil && !needsRetry(err) {
			return fmt.Errorf("sandbox %s: %w", boxes.Items[i].Name, err)
		}
	}
	var runs api.SandboxRunList
	if err := cl.List(ctx, &runs, client.InNamespace(namespace)); err != nil {
		return fmt.Errorf("list runs: %w", err)
	}
	for i := range runs.Items {
		if err := run(ctx, &runs.Items[i]); err != nil && !needsRetry(err) {
			return fmt.Errorf("run %s: %w", runs.Items[i].Name, err)
		}
	}
	return nil
}

func (e emulator) instance(ctx context.Context, box *api.Sandbox) (*corev1.ConfigMap, error) {
	var cm corev1.ConfigMap
	err := e.api.Get(ctx, instanceKey(box), &cm)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read instance: %w", err)
	}
	if !metav1.IsControlledBy(&cm, box) || cm.Labels[instanceLabel] != adapter {
		return nil, fmt.Errorf("instance record %s has a different owner", cm.Name)
	}
	return &cm, nil
}

func expiry(box *api.Sandbox, cm *corev1.ConfigMap) (time.Time, error) {
	start := box.CreationTimestamp.Time
	life := box.Spec.Lifecycle
	end := start.Add(time.Duration(life.MaxLifetimeSeconds) * time.Second)
	if life.IdleTTLSeconds == nil {
		return end, nil
	}
	if cm != nil {
		activity, err := time.Parse(time.RFC3339Nano, cm.Data[lastActivity])
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid instance activity: %w", err)
		}
		start = activity
	}
	idle := start.Add(time.Duration(*life.IdleTTLSeconds) * time.Second)
	if idle.Before(end) {
		return idle, nil
	}
	return end, nil
}

func unsupported(spec *api.SandboxSpec) string {
	selector, err := metav1.LabelSelectorAsSelector(spec.ProviderSelector)
	if err != nil || !selector.Matches(labels.Set{"provider": adapter}) {
		return "no matching local provider"
	}
	if spec.Runtime.Image != "busybox:1.37" {
		return "the local fixture models busybox:1.37"
	}
	if spec.Network == nil || spec.Network.EgressPolicy != "deny" {
		return "the local fixture supports deny egress"
	}
	if spec.Execution != nil && spec.Execution.AgentMode == "required" {
		return "the local fixture has no guest agent"
	}
	return lifecycle.CheckCapacity(&spec.Runtime)
}

func (e emulator) sandbox(ctx context.Context, box *api.Sandbox) error {
	cm, err := e.instance(ctx, box)
	if err != nil {
		return err
	}
	if !box.DeletionTimestamp.IsZero() {
		return e.terminate(ctx, box, cm)
	}
	original := box.DeepCopy()
	end, err := expiry(box, cm)
	if err != nil {
		return err
	}
	box.Status.ExpiresAt = &metav1.Time{Time: end.UTC().Truncate(time.Second)}
	if !time.Now().Before(end) {
		return operationError("delete expired sandbox", e.api.Delete(ctx, box, client.Preconditions{UID: &box.UID, ResourceVersion: &box.ResourceVersion}))
	}
	if box.Spec.ProjectRef != project {
		return e.writeStatus(ctx, box, original, api.SandboxFailed, "ProjectDenied", "This lab is scoped to research-team")
	}
	var tenant projectapi.AppProject
	err = e.api.Get(ctx, client.ObjectKey{Namespace: box.Namespace, Name: project}, &tenant)
	if apierrors.IsNotFound(err) {
		return e.writeStatus(ctx, box, original, api.SandboxPending, "ProjectMissing", "Waiting for the local AppProject")
	}
	if err != nil {
		return fmt.Errorf("get project: %w", err)
	}
	if why := unsupported(&box.Spec); why != "" {
		return e.writeStatus(ctx, box, original, api.SandboxFailed, "UnsupportedRequest", why)
	}
	return e.provision(ctx, box, original, cm)
}

func (e emulator) provision(ctx context.Context, box, original *api.Sandbox, cm *corev1.ConfigMap) error {
	if controllerutil.AddFinalizer(box, finalizer) {
		return operationError("persist sandbox finalizer", e.api.Update(ctx, box))
	}
	if ref := box.Status.ProviderRef; ref != nil && (cm == nil || string(cm.UID) != ref.ID || ref.Adapter != adapter) {
		return e.writeStatus(ctx, box, original, api.SandboxDegraded, "InstanceLost", "The recorded local instance is absent")
	}
	if cm == nil {
		if box.Status.Phase != api.SandboxProvisioning {
			return e.writeStatus(ctx, box, original, api.SandboxProvisioning, "CreatingInstance", "Provisioning a local instance")
		}
		return e.createInstance(ctx, box)
	}
	if !cm.DeletionTimestamp.IsZero() {
		return e.writeStatus(ctx, box, original, api.SandboxDegraded, "InstanceDeleting", "The local instance is being deleted")
	}
	box.Status.ProviderRef = &api.ProviderReference{Adapter: adapter, ID: string(cm.UID)}
	return e.writeStatus(ctx, box, original, api.SandboxReady, "InstanceAvailable", "The local emulated instance is available")
}

func (e emulator) createInstance(ctx context.Context, box *api.Sandbox) error {
	key := instanceKey(box)
	owner := metav1.NewControllerRef(box, api.GroupVersion.WithKind("Sandbox"))
	owner.BlockOwnerDeletion = nil // Cleanup is explicitly confirmed by the sandbox finalizer.
	return operationError("provision local instance", e.api.Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Labels: map[string]string{instanceLabel: adapter}, OwnerReferences: []metav1.OwnerReference{*owner}},
		Data:       map[string]string{"image": box.Spec.Runtime.Image, "cpu": box.Spec.Runtime.CPU.String(), "memory": box.Spec.Runtime.Memory.String(), lastActivity: time.Now().UTC().Format(time.RFC3339Nano)},
	}))
}

func (e emulator) terminate(ctx context.Context, box *api.Sandbox, cm *corev1.ConfigMap) error {
	if !controllerutil.ContainsFinalizer(box, finalizer) {
		return nil
	}
	if cm == nil {
		controllerutil.RemoveFinalizer(box, finalizer)
		return operationError("release sandbox finalizer", e.api.Update(ctx, box))
	}
	if box.Status.Phase != api.SandboxTerminating {
		return e.writeStatus(ctx, box, box.DeepCopy(), api.SandboxTerminating, "DeletingInstance", "Waiting for confirmed instance deletion")
	}
	if !cm.DeletionTimestamp.IsZero() {
		return nil
	}
	return operationError("delete local instance", e.api.Delete(ctx, cm, client.Preconditions{UID: &cm.UID}))
}

func (e emulator) run(ctx context.Context, run *api.SandboxRun) error {
	switch run.Status.Phase {
	case api.RunSucceeded, api.RunFailed, api.RunUnknown:
		return nil
	case "", api.RunPending, api.RunRunning:
		// Resolve the same-namespace target on every observation.
	default:
		return fmt.Errorf("unrecognized run phase %q", run.Status.Phase)
	}
	return e.resolveTarget(ctx, run)
}

func (e emulator) resolveTarget(ctx context.Context, run *api.SandboxRun) error {
	var box api.Sandbox
	err := e.api.Get(ctx, client.ObjectKey{Namespace: run.Namespace, Name: string(run.Spec.SandboxRef.Name)}, &box)
	if apierrors.IsNotFound(err) {
		if run.Status.SandboxUID != "" {
			return e.finishRun(ctx, run, api.RunUnknown, "InstanceLost", "The claimed target is absent")
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("resolve sandbox: %w", err)
	}
	if run.Status.SandboxUID != "" && run.Status.SandboxUID != box.UID {
		return e.finishRun(ctx, run, api.RunUnknown, "InstanceLost", "The claimed sandbox was replaced")
	}
	if pin := run.Spec.SandboxRef.UID; pin != "" && pin != box.UID {
		return e.finishRun(ctx, run, api.RunFailed, "UIDMismatch", "The requested sandbox UID differs")
	}
	if run.Status.SandboxUID == "" {
		return operationError("claim emulated run "+run.Name, lifecycle.ClaimRun(ctx, e.api, run, &box, lifecycle.ExecutionID(run)))
	}
	return e.observeRun(ctx, run, &box)
}

func (e emulator) observeRun(ctx context.Context, run *api.SandboxRun, box *api.Sandbox) error {
	cm, err := e.instance(ctx, box)
	if err != nil {
		return err
	}
	if cm == nil || box.Status.ProviderRef == nil || box.Status.ProviderRef.ID != string(cm.UID) {
		return e.finishRun(ctx, run, api.RunUnknown, "InstanceLost", "The claimed instance is unavailable")
	}
	if raw, ok := cm.Data[lifecycle.ExecutionID(run)]; ok {
		return e.publishReceipt(ctx, run, raw)
	}
	end, err := expiry(box, cm)
	if err != nil {
		return err
	}
	instanceGone := !box.DeletionTimestamp.IsZero() || !cm.DeletionTimestamp.IsZero()
	if instanceGone || runExpired(run, end, time.Now()) {
		return e.finishRun(ctx, run, api.RunFailed, "DeadlineExceeded", "The command was not dispatched before the instance or run expired")
	}
	return e.execute(ctx, run, cm)
}

func runExpired(run *api.SandboxRun, instanceDeadline, now time.Time) bool {
	if run.Status.StartedAt == nil || !now.Before(instanceDeadline) {
		return true
	}
	return !now.Before(run.Status.StartedAt.Add(time.Duration(run.Spec.TimeoutSeconds) * time.Second))
}

func (e emulator) publishReceipt(ctx context.Context, run *api.SandboxRun, raw string) error {
	var r receipt
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return fmt.Errorf("decode execution receipt: %w", err)
	}
	run.Status.ExitCode, run.Status.FinishedAt = &r.ExitCode, &r.FinishedAt
	if r.ExitCode != 0 {
		return e.finishRun(ctx, run, api.RunFailed, "NonZeroExit", "The emulated command returned a nonzero exit code")
	}
	return e.finishRun(ctx, run, api.RunSucceeded, "Completed", "The emulated command completed")
}

// The ledger uses the ConfigMap resourceVersion as its compare-and-swap. A retry
// finds the receipt before computing a result, even after a new client starts.
func (e emulator) execute(ctx context.Context, run *api.SandboxRun, cm *corev1.ConfigMap) error {
	if len(run.Spec.ArtifactPaths) != 0 || run.Spec.RetryPolicy == nil || run.Spec.RetryPolicy.MaxAttempts != 1 {
		return e.finishRun(ctx, run, api.RunFailed, "UnsupportedRequest", "The lab supports one attempt and no artifact exports")
	}
	if receiptCount(cm) >= maxReceipts {
		return e.finishRun(ctx, run, api.RunFailed, "LedgerFull", "Local instance receipt capacity reached")
	}
	result, reason, message := emulateCommand(run.Spec.Command)
	if reason != "" {
		return e.finishRun(ctx, run, api.RunFailed, reason, message)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encode receipt: %w", err)
	}
	cm.Data[lifecycle.ExecutionID(run)] = string(raw)
	cm.Data[lastActivity] = result.FinishedAt.UTC().Format(time.RFC3339Nano)
	return operationError("record emulated execution", e.api.Update(ctx, cm))
}

func emulateCommand(argv []string) (result receipt, reason, message string) {
	result = receipt{FinishedAt: metav1.Now()}
	switch argv[0] {
	case "/bin/echo":
		result.Stdout = strings.Join(argv[1:], " ") + "\n"
	case "/bin/true":
	case "/bin/false":
		result.ExitCode = 1
	default:
		return receipt{}, "UnsupportedCommand", "The local fixture supports /bin/echo, /bin/true and /bin/false"
	}
	if len(result.Stdout) > maxOutput {
		return receipt{}, "OutputLimit", "Local output exceeds 4096 bytes"
	}
	return result, "", ""
}

func receiptCount(cm *corev1.ConfigMap) int {
	count := 0
	for key := range cm.Data {
		if strings.HasPrefix(key, "run.") {
			count++
		}
	}
	return count
}

func (e emulator) finishRun(ctx context.Context, run *api.SandboxRun, phase api.SandboxRunPhase, reason, message string) error {
	return operationError("record emulated run "+run.Name, lifecycle.FinishRun(ctx, e.api, run, phase, reason, message))
}

func (e emulator) writeStatus(ctx context.Context, box, original *api.Sandbox, phase api.SandboxPhase, reason, message string) error {
	return operationError("record emulated sandbox "+box.Name, lifecycle.WriteSandboxStatus(ctx, e.api, box, original, phase, reason, message))
}
