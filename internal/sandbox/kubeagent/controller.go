package kubeagent

import (
	"context"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

func (p *Provider) SetupWithManager(mgr ctrl.Manager) error {
	if err := ctrl.NewControllerManagedBy(mgr).For(&api.Sandbox{}).Complete(reconcile.Func(p.reconcileInstance)); err != nil {
		return operationError("register Sandbox watch", err)
	}
	return operationError("register SandboxRun watch", ctrl.NewControllerManagedBy(mgr).For(&api.SandboxRun{}).Complete(reconcile.Func(p.reconcileRun)))
}

func (p *Provider) reconcileInstance(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var box api.Sandbox
	if err := p.controller.Get(ctx, req.NamespacedName, &box); err != nil {
		return ctrl.Result{}, operationError("read watched object", client.IgnoreNotFound(err))
	}
	if !p.handles(&box) {
		return ctrl.Result{}, nil
	}
	if err := p.Sandbox(ctx, &box); err != nil {
		return ctrl.Result{}, err
	}
	// Observe Pod transitions and TTL changes even when only the provider changes.
	interval := 3 * time.Second
	if box.Status.Phase == api.SandboxReady {
		interval = 15 * time.Second
	}
	if expires := box.Status.ExpiresAt; expires != nil && box.DeletionTimestamp.IsZero() {
		interval = min(interval, max(time.Millisecond, time.Until(expires.Time)))
	}
	return ctrl.Result{RequeueAfter: interval}, nil
}

func (p *Provider) reconcileRun(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var run api.SandboxRun
	if err := p.controller.Get(ctx, req.NamespacedName, &run); err != nil {
		return ctrl.Result{}, operationError("read watched object", client.IgnoreNotFound(err))
	}
	if err := p.Run(ctx, &run); err != nil {
		return ctrl.Result{}, err
	}
	if run.Status.Phase == api.RunSucceeded || run.Status.Phase == api.RunFailed || run.Status.Phase == api.RunUnknown {
		return ctrl.Result{}, nil
	}
	return ctrl.Result{RequeueAfter: 3 * time.Second}, nil
}
