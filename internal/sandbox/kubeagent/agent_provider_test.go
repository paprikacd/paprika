package kubeagent

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

// A previous process might have executed a command before losing its reply.
// A new provider must preserve the claim without sending another exec request.
func TestAgentInterruptedDispatch(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, api.AddToScheme(scheme))
	claimed := &api.SandboxRun{
		ObjectMeta: metav1.ObjectMeta{Name: "claimed", Namespace: namespace, UID: "uid-1"},
		Status:     api.SandboxRunStatus{Phase: api.RunRunning, SandboxUID: "box-1", Attempt: 1, LeaseEpoch: 1, ExecutionID: "paprika-agent.research-team.uid-1"},
	}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&api.SandboxRun{}).WithObjects(claimed).Build()
	provider := Provider{namespace: namespace, project: "research-team", controller: cl}
	var run api.SandboxRun
	for range 2 {
		require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(claimed), &run))
		require.NoError(t, provider.Run(t.Context(), &run))
	}
	require.Equal(t, api.RunUnknown, run.Status.Phase)
	require.Equal(t, "paprika-agent.research-team.uid-1", run.Status.ExecutionID)
	require.EqualValues(t, 1, run.Status.Attempt)
	require.Nil(t, run.Status.ExitCode)
}

func TestAgentCleanupProtectsReplacement(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	box := &api.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: namespace, UID: "box-1", Finalizers: []string{agentFinalizer}},
		Status:     api.SandboxStatus{ProviderRef: &api.ProviderReference{Adapter: agentAdapter, ID: "first-pod"}},
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: podKey(box).Name, Namespace: namespace, UID: "replacement"}}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pod).Build()
	provider := Provider{namespace: namespace, controller: cl}
	require.ErrorContains(t, provider.cleanup(t.Context(), box, pod), "bound Pod UID changed")
	var surviving corev1.Pod
	require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(pod), &surviving))
	require.Equal(t, pod.UID, surviving.UID)
	require.Contains(t, box.Finalizers, agentFinalizer)
}

func TestAgentForeignPodDoesNotPreventExpiry(t *testing.T) {
	for _, id := range []string{"original", "replacement"} {
		t.Run(id, func(t *testing.T) {
			scheme := runtime.NewScheme()
			require.NoError(t, api.AddToScheme(scheme))
			require.NoError(t, corev1.AddToScheme(scheme))
			box := &api.Sandbox{
				ObjectMeta: metav1.ObjectMeta{Name: "expired", UID: "box", Namespace: namespace, Finalizers: []string{agentFinalizer},
					CreationTimestamp: metav1.NewTime(time.Now().Add(-time.Hour))},
				Spec:   api.SandboxSpec{Lifecycle: &api.SandboxLifecycle{MaxLifetimeSeconds: 30}},
				Status: api.SandboxStatus{ProviderRef: &api.ProviderReference{Adapter: agentAdapter, ID: "original"}},
			}
			occupant := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: podKey(box).Name, UID: types.UID(id)}}
			cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&api.Sandbox{}).WithObjects(box, occupant).Build()
			provider := Provider{namespace: namespace, controller: cl}
			key := client.ObjectKeyFromObject(box)
			for range 2 {
				require.NoError(t, cl.Get(t.Context(), key, box))
				require.NoError(t, provider.Sandbox(t.Context(), box))
			}
			err := cl.Get(t.Context(), key, box)
			if id == "replacement" {
				require.True(t, apierrors.IsNotFound(err))
			} else {
				require.NoError(t, err)
				require.NotNil(t, box.DeletionTimestamp)
				require.Contains(t, box.Finalizers, agentFinalizer)
				require.Equal(t, api.SandboxDegraded, box.Status.Phase)
			}
			var unchanged corev1.Pod
			require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(occupant), &unchanged))
			require.Equal(t, occupant.UID, unchanged.UID)
			require.Empty(t, unchanged.OwnerReferences)
		})
	}
}
