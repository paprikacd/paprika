// Package lifecycle implements the status transitions shared by Sandbox compute adapters.
package lifecycle

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

func WriteSandboxStatus(ctx context.Context, cl client.Client, box, original *api.Sandbox, phase api.SandboxPhase, reason, message string) error {
	box.Status.Phase = phase
	box.Status.ObservedGeneration = box.Generation
	status := metav1.ConditionFalse
	if phase == api.SandboxReady {
		status = metav1.ConditionTrue
	}
	meta.SetStatusCondition(&box.Status.Conditions, metav1.Condition{Type: "Ready", Status: status, Reason: reason, Message: message, ObservedGeneration: box.Generation})
	if equality.Semantic.DeepEqual(original.Status, box.Status) {
		return nil
	}
	if err := cl.Status().Update(ctx, box); err != nil {
		return fmt.Errorf("update %s status: %w", box.Name, err)
	}
	return nil
}

func ClaimRun(ctx context.Context, cl client.Client, run *api.SandboxRun, box *api.Sandbox, executionID string) error {
	if box.Status.Phase != api.SandboxReady || !box.DeletionTimestamp.IsZero() {
		return nil
	}
	run.Status.SandboxUID = box.UID
	run.Status.Phase = api.RunRunning
	run.Status.Attempt, run.Status.LeaseEpoch = 1, 1
	run.Status.ObservedGeneration = run.Generation
	run.Status.ExecutionID = executionID
	now := metav1.Now()
	run.Status.StartedAt = &now
	if err := cl.Status().Update(ctx, run); err != nil {
		return fmt.Errorf("update %s status: %w", run.Name, err)
	}
	return nil
}

func FinishRun(ctx context.Context, cl client.Client, run *api.SandboxRun, phase api.SandboxRunPhase, reason, message string) error {
	run.Status.Phase, run.Status.ObservedGeneration = phase, run.Generation
	if run.Status.FinishedAt == nil && phase != api.RunUnknown {
		now := metav1.Now()
		run.Status.FinishedAt = &now
	}
	status := metav1.ConditionTrue
	if phase != api.RunSucceeded {
		status = metav1.ConditionFalse
	}
	if phase == api.RunUnknown {
		status = metav1.ConditionUnknown
	}
	meta.SetStatusCondition(&run.Status.Conditions, metav1.Condition{Type: "Succeeded", Status: status, Reason: reason, Message: message, ObservedGeneration: run.Generation})
	if err := cl.Status().Update(ctx, run); err != nil {
		return fmt.Errorf("update %s status: %w", run.Name, err)
	}
	return nil
}

func CheckCapacity(runtime *api.SandboxRuntime) string {
	cpu, err := resource.ParseQuantity(runtime.CPU.String())
	if err != nil || cpu.Sign() <= 0 || cpu.Cmp(resource.MustParse("2")) > 0 {
		return "local CPU capacity is 2"
	}
	mem, err := resource.ParseQuantity(runtime.Memory.String())
	if err != nil || mem.Sign() <= 0 || mem.Cmp(resource.MustParse("1Gi")) > 0 {
		return "local memory capacity is 1Gi"
	}
	return ""
}

func ExecutionID(run *api.SandboxRun) string { return "run." + string(run.UID) }
