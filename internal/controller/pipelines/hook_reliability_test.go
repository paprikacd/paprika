package pipelines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/engine/hooks"
)

func TestBeforeHookCreationPolicy(t *testing.T) {
	for _, value := range []string{"", "  ", "BeforeHookCreation", "BeforeHookCreation,HookSucceeded", "HookSucceeded, BeforeHookCreation "} {
		require.True(t, beforeHookCreation(value), value)
	}
	for _, value := range []string{"HookSucceeded", "HookFailed", "NotBeforeHookCreation"} {
		require.False(t, beforeHookCreation(value), value)
	}
}

func migrationHook(namespace string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "batch/v1", "kind": "Job",
		"metadata": map[string]interface{}{"name": "migrate", "namespace": namespace},
		"spec": map[string]interface{}{"template": map[string]interface{}{"spec": map[string]interface{}{
			"restartPolicy": "Never", "containers": []interface{}{map[string]interface{}{"name": "migrate", "image": "example:new"}},
		}}},
	}}
}

// Simulate finalizer/GC delay and real Job immutability. No replacement may be
// applied until the old Job is actually absent, even after DELETE succeeds.
func TestHookReplacementWaitsForDeletionAndDoesNotRepeatRunningJob(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	old := migrationHook("tenant")
	old.SetUID("old-job")
	old.Object["status"] = map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Complete", "status": "True"}}}
	gvr := schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), old)
	deletes, applies := 0, 0
	dyn.PrependReactor("delete", "jobs", func(action ktesting.Action) (bool, runtime.Object, error) {
		deletes++
		deleteAction, ok := action.(ktesting.DeleteAction)
		require.True(t, ok)
		opts := deleteAction.GetDeleteOptions()
		require.Equal(t, metav1.DeletePropagationForeground, *opts.PropagationPolicy)
		require.Equal(t, types.UID("old-job"), *opts.Preconditions.UID)
		require.Equal(t, "tenant", action.GetNamespace())
		old.SetDeletionTimestamp(&metav1.Time{Time: now})
		require.NoError(t, dyn.Tracker().Update(gvr, old, "tenant"))
		return true, nil, nil
	})
	dyn.PrependReactor("patch", "jobs", func(action ktesting.Action) (bool, runtime.Object, error) {
		applies++
		_, err := dyn.Tracker().Get(gvr, "tenant", "migrate")
		require.True(t, apierrors.IsNotFound(err), "never apply over an existing immutable Job")
		obj := migrationHook("tenant")
		obj.SetUID("new-job")
		require.NoError(t, dyn.Tracker().Create(gvr, obj, "tenant"))
		return true, obj, nil
	})
	r := &ReleaseReconciler{Clock: clock.NewFake(now)}
	release := &paprikav1.Release{ObjectMeta: metav1.ObjectMeta{Name: "release", Namespace: "tenant"}, Spec: paprikav1.ReleaseSpec{SyncOptions: &paprikav1.SyncOptions{HookTimeoutSeconds: 60}}}
	resources := []hooks.Resource{{Obj: migrationHook(""), DeletePolicy: "BeforeHookCreation,HookSucceeded", Phase: hooks.PhasePreSync}}
	require.ErrorIs(t, r.executeHooks(ctx, release, dyn, resources, hooks.PhasePreSync), errHookPhasePending)
	require.Equal(t, 1, deletes)
	require.Zero(t, applies)
	require.Empty(t, release.Status.HookStatuses)
	require.ErrorIs(t, r.executeHooks(ctx, release, dyn, resources, hooks.PhasePreSync), errHookPhasePending)
	require.Equal(t, 1, deletes, "do not repeatedly delete a terminating hook")
	require.Zero(t, applies)
	require.NoError(t, dyn.Tracker().Delete(gvr, "tenant", "migrate"))
	require.ErrorIs(t, r.executeHooks(ctx, release, dyn, resources, hooks.PhasePreSync), errHookPhasePending)
	require.Equal(t, 1, applies)
	require.Equal(t, hookStatusRunning, release.Status.HookStatuses[0].Status)
	require.ErrorIs(t, r.executeHooks(ctx, release, dyn, resources, hooks.PhasePreSync), errHookPhasePending)
	require.Equal(t, 1, deletes)
	require.Equal(t, 1, applies, "a running migration is polled, not recreated")
	live, err := dyn.Resource(gvr).Namespace("tenant").Get(ctx, "migrate", metav1.GetOptions{})
	require.NoError(t, err)
	live.Object["status"] = map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Complete", "status": "True"}}}
	require.NoError(t, dyn.Tracker().Update(gvr, live, "tenant"))
	require.NoError(t, r.executeHooks(ctx, release, dyn, resources, hooks.PhasePreSync))
	require.Equal(t, hookStatusSucceeded, release.Status.HookStatuses[0].Status)
	require.NoError(t, r.executeHooks(ctx, release, dyn, resources, hooks.PhasePreSync))
	require.Equal(t, 1, applies)
}

func TestHookDeletionTimeoutAndPermissionFailure(t *testing.T) {
	for _, mode := range []string{"timeout", "forbidden", "uid conflict"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Now()
			old := migrationHook("tenant")
			old.SetUID("old")
			if mode == "timeout" {
				old.SetDeletionTimestamp(&metav1.Time{Time: now.Add(-2 * time.Minute)})
			}
			dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), old)
			dyn.PrependReactor("delete", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
				if mode == "uid conflict" {
					return true, nil, apierrors.NewConflict(schema.GroupResource{Group: "batch", Resource: "jobs"}, "migrate", errors.New("UID changed"))
				}
				return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "batch", Resource: "jobs"}, "migrate", errors.New("denied"))
			})
			r := &ReleaseReconciler{Clock: clock.NewFake(now)}
			release := &paprikav1.Release{ObjectMeta: metav1.ObjectMeta{Name: "release", Namespace: "tenant"}}
			_, err := r.deleteExistingHook(context.Background(), dyn, old, release, time.Minute)
			switch mode {
			case "timeout":
				require.ErrorContains(t, err, "deletion timed out")
			case "forbidden":
				require.True(t, apierrors.IsForbidden(err))
			case "uid conflict":
				require.ErrorIs(t, err, errHookPhasePending)
			}
			for _, action := range dyn.Actions() {
				require.NotEqual(t, "patch", action.GetVerb())
			}
		})
	}
}

func TestResyncStartsFreshHookAttemptOnlyForTerminalRelease(t *testing.T) {
	for _, phase := range []paprikav1.ReleasePhase{paprikav1.ReleaseFailed, paprikav1.ReleaseComplete, paprikav1.ReleasePromoting} {
		t.Run(string(phase), func(t *testing.T) {
			scheme := runtime.NewScheme()
			require.NoError(t, paprikav1.AddToScheme(scheme))
			release := &paprikav1.Release{ObjectMeta: metav1.ObjectMeta{Name: "release", Namespace: "tenant", Annotations: map[string]string{resyncAnnotation: "retry"}}, Status: paprikav1.ReleaseStatus{
				Phase: phase, HookAttempt: 2, HookStatuses: []paprikav1.HookStatus{{Kind: "Job", Name: "migrate", Namespace: "tenant", Phase: "PreSync", Status: hookStatusFailed}},
				Conditions: []metav1.Condition{{Type: "Failed", Status: metav1.ConditionTrue, Reason: "PromotionFailed"}},
			}}
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(release).WithStatusSubresource(release).Build()
			r := &ReleaseReconciler{client: c, Scheme: scheme}
			var result string
			_, handled, err := r.handleResyncAnnotation(context.Background(), release, &result)
			require.NoError(t, err)
			require.True(t, handled)
			stored := &paprikav1.Release{}
			require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: release.Name, Namespace: release.Namespace}, stored))
			if phase == paprikav1.ReleasePromoting {
				require.Len(t, stored.Status.HookStatuses, 1)
				require.EqualValues(t, 2, stored.Status.HookAttempt, "a running release keeps its attempt")
			} else {
				require.Equal(t, paprikav1.ReleasePending, stored.Status.Phase)
				require.Empty(t, stored.Status.HookStatuses)
				// The failure conditions are gone; what remains is the watchdog's resync
				// marker, which restarts the progress clock for the new attempt.
				require.Len(t, stored.Status.Conditions, 1)
				require.Equal(t, releaseProgressingCondition, stored.Status.Conditions[0].Type)
				require.Equal(t, releaseResyncReason, stored.Status.Conditions[0].Reason)
				require.EqualValues(t, 3, stored.Status.HookAttempt, "a fresh hook run is a new attempt")
			}
		})
	}
}

// A reconcile that works from a stale Release status, without the Running
// entry an earlier reconcile stamped, must adopt the Job this attempt
// created. Before this guard the BeforeHookCreation path deleted that Job as
// a prior hook, and the next poll failed with NotFound.
func TestStaleStatusAdoptsCurrentAttemptHook(t *testing.T) {
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	created := now.Add(-5 * time.Second)
	gvr := schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	deletes, applies := 0, 0
	dyn.PrependReactor("delete", "jobs", func(action ktesting.Action) (bool, runtime.Object, error) {
		deletes++
		require.NoError(t, dyn.Tracker().Delete(gvr, "tenant", "migrate"))
		return true, nil, nil
	})
	dyn.PrependReactor("patch", "jobs", func(action ktesting.Action) (bool, runtime.Object, error) {
		applies++
		patchAction, ok := action.(ktesting.PatchAction)
		require.True(t, ok)
		// Server-side apply persists the labels and annotations the
		// controller stamped, which the adoption check reads back.
		applied := &unstructured.Unstructured{}
		require.NoError(t, json.Unmarshal(patchAction.GetPatch(), &applied.Object))
		applied.SetUID(types.UID(fmt.Sprintf("job-%d", applies)))
		applied.SetCreationTimestamp(metav1.Time{Time: created})
		require.NoError(t, dyn.Tracker().Create(gvr, applied, "tenant"))
		return true, applied, nil
	})
	r := &ReleaseReconciler{Clock: clock.NewFake(now)}
	release := &paprikav1.Release{
		ObjectMeta: metav1.ObjectMeta{Name: "release", Namespace: "tenant", UID: "release-uid"},
		Spec:       paprikav1.ReleaseSpec{SyncOptions: &paprikav1.SyncOptions{HookTimeoutSeconds: 60}},
	}
	resources := []hooks.Resource{{Obj: migrationHook(""), DeletePolicy: "BeforeHookCreation", Phase: hooks.PhasePreSync}}

	require.ErrorIs(t, r.executeHooks(ctx, release, dyn, resources, hooks.PhasePreSync), errHookPhasePending)
	require.Zero(t, deletes)
	require.Equal(t, 1, applies)
	require.Equal(t, hookStatusRunning, release.Status.HookStatuses[0].Status)
	live, err := dyn.Resource(gvr).Namespace("tenant").Get(ctx, "migrate", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, "release", live.GetLabels()[engine.ReleaseNameLabelKey])
	require.Equal(t, "release-uid/0", live.GetAnnotations()[hookAttemptAnnotation])

	// The next reconcile reads a status copy from before the Running stamp.
	stale := release.DeepCopy()
	stale.Status.HookStatuses = nil
	require.ErrorIs(t, r.executeHooks(ctx, stale, dyn, resources, hooks.PhasePreSync), errHookPhasePending)
	require.Zero(t, deletes, "the Job this attempt created must survive a stale status")
	require.Equal(t, 1, applies, "an adopted hook is not applied again")
	require.Equal(t, hookStatusRunning, stale.Status.HookStatuses[0].Status)
	require.True(t, stale.Status.HookStatuses[0].StartedAt.Time.Equal(created), "adoption keeps the real start time")

	// The adopted Job completes, and the stale reconcile records success.
	live.Object["status"] = map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Complete", "status": "True"}}}
	require.NoError(t, dyn.Tracker().Update(gvr, live, "tenant"))
	require.NoError(t, r.executeHooks(ctx, stale, dyn, resources, hooks.PhasePreSync))
	require.Equal(t, hookStatusSucceeded, stale.Status.HookStatuses[0].Status)
	require.Equal(t, 1, applies)

	// A completed Job of the current attempt is adopted as well, so a stale
	// reconcile never runs the migration twice.
	finished := release.DeepCopy()
	finished.Status.HookStatuses = nil
	require.NoError(t, r.executeHooks(ctx, finished, dyn, resources, hooks.PhasePreSync))
	require.Zero(t, deletes)
	require.Equal(t, 1, applies)
	require.Equal(t, hookStatusSucceeded, finished.Status.HookStatuses[0].Status)

	// An explicit retry is a new attempt. It replaces the previous Job.
	retry := release.DeepCopy()
	retry.Status.HookStatuses = nil
	retry.Status.HookAttempt = 1
	require.ErrorIs(t, r.executeHooks(ctx, retry, dyn, resources, hooks.PhasePreSync), errHookPhasePending)
	require.Equal(t, 1, deletes, "a new attempt replaces the previous attempt's Job")
	require.Equal(t, 1, applies)
	require.ErrorIs(t, r.executeHooks(ctx, retry, dyn, resources, hooks.PhasePreSync), errHookPhasePending)
	require.Equal(t, 2, applies)
	replacement, err := dyn.Resource(gvr).Namespace("tenant").Get(ctx, "migrate", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, "release-uid/1", replacement.GetAnnotations()[hookAttemptAnnotation])
}

func TestApplicationPhaseConditionsDoNotContradictRecovery(t *testing.T) {
	r := &ApplicationReconciler{}
	app := &paprikav1.Application{ObjectMeta: metav1.ObjectMeta{Name: "sfh", Generation: 7}}
	assertExclusivePhase := func(phase paprikav1.ApplicationPhase) {
		t.Helper()
		for _, condition := range app.Status.Conditions {
			require.Equal(t, app.Generation, condition.ObservedGeneration)
			if condition.Type == string(phase) {
				require.Equal(t, metav1.ConditionTrue, condition.Status)
			} else {
				require.Equal(t, metav1.ConditionFalse, condition.Status)
			}
		}
	}
	for _, phase := range []paprikav1.ApplicationPhase{paprikav1.ApplicationHealthy, paprikav1.ApplicationDegraded, paprikav1.ApplicationPromoting, paprikav1.ApplicationHealthy} {
		require.True(t, r.setApplicationPhase(context.Background(), app, phase, "Transition", "test"))
		assertExclusivePhase(phase)
	}
	// A same-phase write is a no-op for callers (nothing new to persist) but
	// must still leave exactly one phase condition at True.
	require.False(t, r.setApplicationPhase(context.Background(), app, paprikav1.ApplicationHealthy, "Transition", "test"))
	assertExclusivePhase(paprikav1.ApplicationHealthy)
}
