package main

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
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
		ObjectMeta: metav1.ObjectMeta{Name: "claimed", Namespace: namespace},
		Status:     api.SandboxRunStatus{Phase: api.RunRunning, SandboxUID: "box-1", Attempt: 1, LeaseEpoch: 1, ExecutionID: "run-1"},
	}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&api.SandboxRun{}).WithObjects(claimed).Build()
	provider := agentProvider{controller: cl}
	var run api.SandboxRun
	for range 2 {
		require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(claimed), &run))
		require.NoError(t, provider.run(t.Context(), &run))
	}
	require.Equal(t, api.RunUnknown, run.Status.Phase)
	require.Equal(t, "run-1", run.Status.ExecutionID)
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
	provider := agentProvider{controller: cl}
	require.ErrorContains(t, provider.cleanup(t.Context(), box, pod), "bound Pod UID changed")
	var surviving corev1.Pod
	require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(pod), &surviving))
	require.Equal(t, pod.UID, surviving.UID)
	require.Contains(t, box.Finalizers, agentFinalizer)
}
