package sandboxes

import (
	"context"
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	sb "github.com/benebsworth/paprika/internal/sandboxes"
)

const (
	// SandboxFinalizer protects external provider instances from leaking on Sandbox deletion (#281).
	SandboxFinalizer = "sandboxes.paprika.io/finalizer"
	// DefaultHeartbeatStaleAfter marks a Ready sandbox Degraded if heartbeats stop arriving.
	DefaultHeartbeatStaleAfter = 5 * time.Minute
	defaultMaxLifetimeSeconds  = 7200
	defaultRequeuePoll         = 30 * time.Second
)

// BoundedBackoff computes deterministic capped exponential backoff for transient provider failures (#281).
func BoundedBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 9 {
		return 5 * time.Minute
	}
	d := time.Second << (attempt - 1)
	if d > 5*time.Minute {
		return 5 * time.Minute
	}
	return d
}

// SandboxReconciler reconciles sandboxes.paprika.io/v1alpha1 Sandbox resources (#281).
type SandboxReconciler struct {
	client.Client
	Scheme              *runtime.Scheme
	Registry            *sb.Registry
	Policy              *sb.PolicyEnforcer
	Telemetry           *sb.Telemetry
	ControlPlaneID      string
	HeartbeatStaleAfter time.Duration
	NowFn               func() time.Time
	retryAttempts       map[string]int
}

// Reconcile drives Sandbox provisioning, heartbeat monitoring, TTL expiration, and leak-free finalization (#281).
func (r *SandboxReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var sandbox sandboxv1alpha1.Sandbox
	if err := r.Get(ctx, req.NamespacedName, &sandbox); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, fmt.Errorf("getting sandbox: %w", err)
	}

	if !sandbox.DeletionTimestamp.IsZero() {
		return r.reconcileDeletion(ctx, &sandbox)
	}
	if !controllerutil.ContainsFinalizer(&sandbox, SandboxFinalizer) {
		controllerutil.AddFinalizer(&sandbox, SandboxFinalizer)
		if err := r.Update(ctx, &sandbox); err != nil {
			return ctrl.Result{}, fmt.Errorf("adding sandbox finalizer: %w", err)
		}
		return ctrl.Result{RequeueAfter: time.Millisecond}, nil
	}
	if r.isExpired(&sandbox) {
		return r.reconcileExpiry(ctx, &sandbox)
	}
	if sandbox.Status.ProviderRef == nil {
		return r.reconcileProvision(ctx, &sandbox)
	}
	return r.reconcileBound(ctx, &sandbox)
}

func (r *SandboxReconciler) reconcileDeletion(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(sandbox, SandboxFinalizer) {
		return ctrl.Result{}, nil
	}
	if sandbox.Status.Phase != sandboxv1alpha1.SandboxTerminating {
		sandbox.Status.Phase = sandboxv1alpha1.SandboxTerminating
		sandbox.Status.ObservedGeneration = sandbox.Generation
		setCondition(&sandbox.Status.Conditions, "Ready", metav1.ConditionFalse, "Terminating", "deleting provider sandbox instance", sandbox.Generation, r.now())
		if err := r.Status().Update(ctx, sandbox); err != nil {
			return ctrl.Result{}, fmt.Errorf("marking sandbox terminating: %w", err)
		}
	}

	if err := r.deleteProviderInstance(ctx, sandbox); err != nil {
		attempt := r.bumpRetry(string(sandbox.UID))
		adapter := "unknown"
		if sandbox.Status.ProviderRef != nil {
			adapter = sandbox.Status.ProviderRef.Adapter
		}
		r.Telemetry.RecordRetry(ctx, adapter, "delete")
		setCondition(&sandbox.Status.Conditions, "Degraded", metav1.ConditionTrue, "DeleteRetrying", sb.RedactSecrets(err.Error()), sandbox.Generation, r.now())
		if uerr := r.Status().Update(ctx, sandbox); uerr != nil {
			return ctrl.Result{}, fmt.Errorf("recording delete retry condition: %w", uerr)
		}
		return ctrl.Result{RequeueAfter: BoundedBackoff(attempt)}, nil
	}

	r.clearRetry(string(sandbox.UID))
	controllerutil.RemoveFinalizer(sandbox, SandboxFinalizer)
	if err := r.Update(ctx, sandbox); err != nil {
		return ctrl.Result{}, fmt.Errorf("removing sandbox finalizer: %w", err)
	}
	return ctrl.Result{}, nil
}

func (r *SandboxReconciler) reconcileExpiry(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox) (ctrl.Result, error) {
	if err := r.deleteProviderInstance(ctx, sandbox); err != nil {
		attempt := r.bumpRetry(string(sandbox.UID))
		r.Telemetry.RecordRetry(ctx, "ttl", "expire_delete")
		return ctrl.Result{RequeueAfter: BoundedBackoff(attempt)}, nil
	}
	sandbox.Status.Phase = sandboxv1alpha1.SandboxTerminating
	sandbox.Status.ObservedGeneration = sandbox.Generation
	setCondition(&sandbox.Status.Conditions, "Ready", metav1.ConditionFalse, "TTLExpired", "sandbox lifetime exceeded; provider instance terminated", sandbox.Generation, r.now())
	if err := r.Status().Update(ctx, sandbox); err != nil {
		return ctrl.Result{}, fmt.Errorf("updating expired sandbox status: %w", err)
	}
	if err := r.Delete(ctx, sandbox); err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf("deleting expired sandbox object: %w", err)
	}
	return ctrl.Result{}, nil
}

func (r *SandboxReconciler) reconcileProvision(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox) (ctrl.Result, error) {
	if recovered, ok := r.findExistingOwnedInstance(ctx, sandbox); ok {
		return r.bindProviderInstance(ctx, sandbox, &recovered)
	}

	provider, reason, err := r.Registry.Select(&sandbox.Spec)
	if err != nil {
		return r.failSandbox(ctx, sandbox, "NoEligibleProvider", reason)
	}
	if authErr := r.authorizePlacement(ctx, sandbox, provider); authErr != nil {
		return r.failSandbox(ctx, sandbox, "PolicyDenied", sb.RedactSecrets(authErr.Error()))
	}

	opKey := operationKeyForSandbox(sandbox)
	start := r.now()
	info, err := provider.EnsureSandbox(ctx, &sb.EnsureSandboxRequest{
		OperationKey: opKey,
		SandboxUID:   sandbox.UID,
		Namespace:    sandbox.Namespace,
		Name:         sandbox.Name,
		Project:      string(sandbox.Spec.ProjectRef),
		Spec:         sandbox.Spec,
		OwnerTags: map[string]string{
			"paprika.io/control-plane": r.controlPlaneID(),
			"paprika.io/sandbox-uid":   string(sandbox.UID),
			"paprika.io/namespace":     sandbox.Namespace,
			"paprika.io/name":          sandbox.Name,
			"paprika.io/project":       string(sandbox.Spec.ProjectRef),
		},
	})
	if err != nil {
		attempt := r.bumpRetry(string(sandbox.UID))
		r.Telemetry.RecordRetry(ctx, provider.Name(), "ensure")
		r.Telemetry.RecordProvision(ctx, provider.Name(), "retry", r.now().Sub(start))
		sandbox.Status.Phase = sandboxv1alpha1.SandboxProvisioning
		sandbox.Status.ObservedGeneration = sandbox.Generation
		setCondition(&sandbox.Status.Conditions, "Ready", metav1.ConditionFalse, "ProvisionRetrying", sb.RedactSecrets(err.Error()), sandbox.Generation, r.now())
		if uerr := r.Status().Update(ctx, sandbox); uerr != nil {
			return ctrl.Result{}, fmt.Errorf("updating provisioning retry status: %w", uerr)
		}
		return ctrl.Result{RequeueAfter: BoundedBackoff(attempt)}, nil
	}

	r.clearRetry(string(sandbox.UID))
	r.Telemetry.RecordProvision(ctx, provider.Name(), info.State, r.now().Sub(start))
	return r.bindProviderInstance(ctx, sandbox, &info)
}

func (r *SandboxReconciler) reconcileBound(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox) (ctrl.Result, error) {
	ref := sandbox.Status.ProviderRef
	provider, ok := r.Registry.Get(ref.Adapter)
	if !ok {
		return r.failSandbox(ctx, sandbox, "ProviderNotRegistered", fmt.Sprintf("provider %q is not registered", ref.Adapter))
	}
	info, err := provider.InspectSandbox(ctx, ref.ID)
	if errors.Is(err, sb.ErrInstanceNotFound) {
		return r.failSandbox(ctx, sandbox, "InstanceVanished", "provider instance no longer exists")
	}
	if err != nil {
		attempt := r.bumpRetry(string(sandbox.UID))
		r.Telemetry.RecordRetry(ctx, ref.Adapter, "inspect")
		return ctrl.Result{RequeueAfter: BoundedBackoff(attempt)}, nil
	}
	r.clearRetry(string(sandbox.UID))
	return r.applyObservedState(ctx, sandbox, &info)
}

func (r *SandboxReconciler) bindProviderInstance(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox, info *sb.InstanceInfo) (ctrl.Result, error) {
	if sandbox.Status.ProviderRef == nil {
		sandbox.Status.ProviderRef = &sandboxv1alpha1.ProviderReference{
			Adapter: info.Adapter,
			ID:      info.InstanceID,
			Region:  info.Region,
		}
	}
	expires := metav1.NewTime(r.computeExpiry(sandbox))
	sandbox.Status.ExpiresAt = &expires
	return r.applyObservedState(ctx, sandbox, info)
}

func (r *SandboxReconciler) applyObservedState(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox, info *sb.InstanceInfo) (ctrl.Result, error) {
	now := r.now()
	phase := r.observeHeartbeatAndPhase(ctx, sandbox, info, now)
	sandbox.Status.Phase = phase
	sandbox.Status.ObservedGeneration = sandbox.Generation
	sandbox.Status.Capabilities = info.Capabilities
	r.recordObservedUsage(ctx, sandbox, info, now)

	readyStatus := metav1.ConditionFalse
	if phase == sandboxv1alpha1.SandboxReady {
		readyStatus = metav1.ConditionTrue
	}
	setCondition(&sandbox.Status.Conditions, "Ready", readyStatus, string(phase), "observed provider state "+info.State, sandbox.Generation, now)
	if err := r.Status().Update(ctx, sandbox); err != nil {
		return ctrl.Result{}, fmt.Errorf("updating sandbox status: %w", err)
	}
	return ctrl.Result{RequeueAfter: defaultRequeuePoll}, nil
}

func (r *SandboxReconciler) observeHeartbeatAndPhase(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox, info *sb.InstanceInfo, now time.Time) sandboxv1alpha1.SandboxPhase {
	phase := mapProviderState(info.State)
	if info.LastHeartbeat.IsZero() {
		return phase
	}
	hb := metav1.NewTime(info.LastHeartbeat.UTC())
	sandbox.Status.LastHeartbeatTime = &hb
	age := now.Sub(info.LastHeartbeat)
	r.Telemetry.RecordHeartbeatAge(ctx, info.Adapter, string(sandbox.Spec.ProjectRef), age)
	if phase == sandboxv1alpha1.SandboxReady && age > r.heartbeatStaleAfter() {
		return sandboxv1alpha1.SandboxDegraded
	}
	return phase
}

func (r *SandboxReconciler) recordObservedUsage(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox, info *sb.InstanceInfo, now time.Time) {
	usage := buildSandboxUsage(info, now)
	if usage == nil {
		return
	}
	if info.AccruedMicros != nil {
		var prev int64
		if sandbox.Status.Usage != nil && sandbox.Status.Usage.AccruedCharge != nil {
			prev = sandbox.Status.Usage.AccruedCharge.AmountMicros
		}
		if delta := *info.AccruedMicros - prev; delta > 0 {
			r.Telemetry.RecordCostMicros(ctx, info.Adapter, string(sandbox.Spec.ProjectRef), info.Currency, delta)
		}
	}
	sandbox.Status.Usage = usage
}

func (r *SandboxReconciler) deleteProviderInstance(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox) error {
	opKey := "del-" + operationKeyForSandbox(sandbox)
	if sandbox.Status.ProviderRef != nil {
		provider, ok := r.Registry.Get(sandbox.Status.ProviderRef.Adapter)
		if !ok {
			return nil
		}
		err := provider.DeleteSandbox(ctx, sandbox.Status.ProviderRef.ID, opKey)
		if err != nil && !errors.Is(err, sb.ErrInstanceNotFound) {
			return fmt.Errorf("deleting provider instance %s: %w", sandbox.Status.ProviderRef.ID, err)
		}
		return nil
	}
	return r.deleteUnrecordedOwnedInstances(ctx, sandbox, opKey)
}

func (r *SandboxReconciler) deleteUnrecordedOwnedInstances(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox, opKey string) error {
	for _, provider := range r.Registry.All() {
		owned, err := provider.ListOwnedSandboxes(ctx, r.controlPlaneID())
		if err != nil {
			return fmt.Errorf("listing owned sandboxes on %s during delete: %w", provider.Name(), err)
		}
		for i := range owned {
			if owned[i].SandboxUID != sandbox.UID {
				continue
			}
			if derr := provider.DeleteSandbox(ctx, owned[i].InstanceID, opKey); derr != nil && !errors.Is(derr, sb.ErrInstanceNotFound) {
				return fmt.Errorf("deleting unrecorded instance %s: %w", owned[i].InstanceID, derr)
			}
		}
	}
	return nil
}

func (r *SandboxReconciler) findExistingOwnedInstance(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox) (sb.InstanceInfo, bool) {
	for _, provider := range r.Registry.All() {
		owned, err := provider.ListOwnedSandboxes(ctx, r.controlPlaneID())
		if err != nil {
			continue
		}
		for i := range owned {
			if owned[i].SandboxUID != sandbox.UID {
				continue
			}
			info, ierr := provider.InspectSandbox(ctx, owned[i].InstanceID)
			if ierr == nil {
				return info, true
			}
			return sb.InstanceInfo{
				Adapter:    provider.Name(),
				InstanceID: owned[i].InstanceID,
				State:      "provisioning",
			}, true
		}
	}
	return sb.InstanceInfo{}, false
}

func (r *SandboxReconciler) authorizePlacement(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox, provider sb.Provider) error {
	if r.Policy == nil {
		return nil
	}
	usage, err := r.computeProjectUsage(ctx, string(sandbox.Spec.ProjectRef), sandbox.UID)
	if err != nil {
		return err
	}
	offer := provider.Offer()
	if err := r.Policy.AuthorizeSandbox(sandbox, &offer, &usage, r.now()); err != nil {
		r.Telemetry.RecordQuotaDenial(ctx, string(sandbox.Spec.ProjectRef), "policy_or_quota")
		return fmt.Errorf("authorizing sandbox placement: %w", err)
	}
	return nil
}

func (r *SandboxReconciler) computeProjectUsage(ctx context.Context, project string, excludeUID interface{}) (sb.TenantUsageSnapshot, error) {
	var list sandboxv1alpha1.SandboxList
	if err := r.List(ctx, &list); err != nil {
		return sb.TenantUsageSnapshot{}, fmt.Errorf("listing sandboxes for quota calculation: %w", err)
	}
	var snap sb.TenantUsageSnapshot
	for i := range list.Items {
		item := &list.Items[i]
		if string(item.Spec.ProjectRef) != project || item.UID == excludeUID {
			continue
		}
		if item.Status.Phase == sandboxv1alpha1.SandboxFailed || item.Status.Phase == sandboxv1alpha1.SandboxTerminating {
			continue
		}
		snap.ActiveSandboxes++
		if item.Status.Usage != nil && item.Status.Usage.AccruedCharge != nil {
			snap.AccruedMicros += item.Status.Usage.AccruedCharge.AmountMicros
		}
	}
	return snap, nil
}

func (r *SandboxReconciler) failSandbox(ctx context.Context, sandbox *sandboxv1alpha1.Sandbox, reason, msg string) (ctrl.Result, error) {
	sandbox.Status.Phase = sandboxv1alpha1.SandboxFailed
	sandbox.Status.ObservedGeneration = sandbox.Generation
	setCondition(&sandbox.Status.Conditions, "Ready", metav1.ConditionFalse, reason, msg, sandbox.Generation, r.now())
	if err := r.Status().Update(ctx, sandbox); err != nil {
		return ctrl.Result{}, fmt.Errorf("updating failed sandbox status: %w", err)
	}
	return ctrl.Result{}, nil
}

func (r *SandboxReconciler) isExpired(sandbox *sandboxv1alpha1.Sandbox) bool {
	if sandbox.CreationTimestamp.IsZero() {
		return false
	}
	return !r.now().Before(r.computeExpiry(sandbox))
}

func (r *SandboxReconciler) computeExpiry(sandbox *sandboxv1alpha1.Sandbox) time.Time {
	maxSec := int32(defaultMaxLifetimeSeconds)
	if sandbox.Spec.Lifecycle != nil && sandbox.Spec.Lifecycle.MaxLifetimeSeconds > 0 {
		maxSec = sandbox.Spec.Lifecycle.MaxLifetimeSeconds
	}
	base := sandbox.CreationTimestamp.Time
	if base.IsZero() {
		base = r.now()
	}
	exp := base.Add(time.Duration(maxSec) * time.Second)
	if sandbox.Spec.Lifecycle != nil && sandbox.Spec.Lifecycle.IdleTTLSeconds != nil && *sandbox.Spec.Lifecycle.IdleTTLSeconds > 0 {
		idleExp := base.Add(time.Duration(*sandbox.Spec.Lifecycle.IdleTTLSeconds) * time.Second)
		if sandbox.Status.LastHeartbeatTime != nil {
			idleExp = sandbox.Status.LastHeartbeatTime.Add(time.Duration(*sandbox.Spec.Lifecycle.IdleTTLSeconds) * time.Second)
		}
		if idleExp.Before(exp) {
			exp = idleExp
		}
	}
	return exp.UTC()
}

func (r *SandboxReconciler) now() time.Time {
	if r.NowFn != nil {
		return r.NowFn().UTC()
	}
	return time.Now().UTC()
}

func (r *SandboxReconciler) heartbeatStaleAfter() time.Duration {
	if r.HeartbeatStaleAfter > 0 {
		return r.HeartbeatStaleAfter
	}
	return DefaultHeartbeatStaleAfter
}

func (r *SandboxReconciler) controlPlaneID() string {
	if r.ControlPlaneID != "" {
		return r.ControlPlaneID
	}
	return "paprika-default"
}

func (r *SandboxReconciler) bumpRetry(key string) int {
	if r.retryAttempts == nil {
		r.retryAttempts = map[string]int{}
	}
	r.retryAttempts[key]++
	return r.retryAttempts[key]
}

func (r *SandboxReconciler) clearRetry(key string) {
	delete(r.retryAttempts, key)
}

func operationKeyForSandbox(sandbox *sandboxv1alpha1.Sandbox) string {
	return "sb-" + string(sandbox.UID)
}

func mapProviderState(state string) sandboxv1alpha1.SandboxPhase {
	switch state {
	case "provisioning":
		return sandboxv1alpha1.SandboxProvisioning
	case "ready":
		return sandboxv1alpha1.SandboxReady
	case "degraded":
		return sandboxv1alpha1.SandboxDegraded
	case "failed":
		return sandboxv1alpha1.SandboxFailed
	case "terminating":
		return sandboxv1alpha1.SandboxTerminating
	default:
		return sandboxv1alpha1.SandboxPending
	}
}

func buildSandboxUsage(info *sb.InstanceInfo, now time.Time) *sandboxv1alpha1.SandboxUsage {
	if info.CPUMillicores == nil && info.MemoryBytes == nil && info.AccruedMicros == nil {
		return nil
	}
	u := &sandboxv1alpha1.SandboxUsage{
		ObservedAt:    metav1.NewTime(now),
		CPUMillicores: info.CPUMillicores,
		MemoryBytes:   info.MemoryBytes,
	}
	if info.AccruedMicros != nil {
		currency := info.Currency
		if len(currency) != 3 {
			currency = "USD"
		}
		u.AccruedCharge = &sandboxv1alpha1.SandboxCharge{
			AmountMicros: *info.AccruedMicros,
			Currency:     currency,
		}
	}
	return u
}

func setCondition(conditions *[]metav1.Condition, condType string, status metav1.ConditionStatus, reason, msg string, gen int64, now time.Time) {
	meta.SetStatusCondition(conditions, metav1.Condition{
		Type:               condType,
		Status:             status,
		Reason:             reason,
		Message:            msg,
		ObservedGeneration: gen,
		LastTransitionTime: metav1.NewTime(now),
	})
}
