package kubeagent

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/util/flowcontrol"
	clocktesting "k8s.io/utils/clock/testing"

	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	"github.com/benebsworth/paprika/internal/agentclient"
	"github.com/benebsworth/paprika/internal/sandbox/placement"
)

const namespace = "test-workloads"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAgentSchedulingConditions(t *testing.T) {
	pod := &corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodPending}}
	verify := func(wantPhase api.SandboxPhase, wantReason, wantID string) {
		t.Helper()
		phase, reason, _ := workloadPodState(pod)
		require.Equal(t, wantPhase, phase)
		require.Equal(t, wantReason, reason)
		require.Equal(t, wantID, runtimeID(pod))
	}
	verify(api.SandboxProvisioning, "AwaitingScheduling", "")
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonSchedulingGated}}
	verify(api.SandboxProvisioning, "SchedulingGated", "")
	pod.Status.Conditions[0].Reason = corev1.PodReasonUnschedulable
	verify(api.SandboxProvisioning, "Unschedulable", "")
	pod.Spec.NodeName = "node"
	pod.Status.Conditions[0] = corev1.PodCondition{Type: corev1.PodScheduled, Status: corev1.ConditionTrue}
	verify(api.SandboxProvisioning, "ContainerStarting", "")
	pod.Status.Phase = corev1.PodRunning
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: workloadContainer, Ready: true,
		State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}, ImageID: "image", ContainerID: "container"}}
	verify(api.SandboxProvisioning, "ContainerStarting", "")
	pod.Status.Conditions = append(pod.Status.Conditions, corev1.PodCondition{Type: corev1.PodReady, Status: corev1.ConditionTrue})
	verify(api.SandboxReady, "ContainerReady", "container")
	pod.Status.Phase = corev1.PodUnknown
	verify(api.SandboxDegraded, "PodUnknown", "")
	pod.Status.Phase = corev1.PodRunning
	now := metav1.Now()
	pod.DeletionTimestamp = &now
	verify(api.SandboxDegraded, "ContainerStopped", "")
}

func TestAgentSubmissionBacksOffPerWorkload(t *testing.T) {
	clock := clocktesting.NewFakeClock(time.Now())
	attempts := 0
	agent := agentclient.NewControllerClient("http://agent", &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		attempts++
		_, deadline := r.Context().Deadline()
		require.True(t, deadline)
		if attempts == 1 {
			return nil, errors.New("agent unavailable")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"applied":1}`))}, nil
	})})
	p := Provider{namespace: namespace, agent: agent, applyRetry: flowcontrol.NewFakeBackOff(time.Second, 30*time.Second, clock)}
	box := &api.Sandbox{
		ObjectMeta: metav1.ObjectMeta{UID: "box-1", Name: "first", Namespace: namespace},
		Spec: api.SandboxSpec{Runtime: api.SandboxRuntime{CPU: intstr.FromString("10m"), Memory: intstr.FromString("8Mi")},
			Lifecycle: &api.SandboxLifecycle{MaxLifetimeSeconds: 300}},
		Status: api.SandboxStatus{Phase: api.SandboxProvisioning},
	}
	pool := &placement.Pool{Name: "default"}
	var reason string
	status := func(_ api.SandboxPhase, newReason, _ string) error { reason = newReason; return nil }
	require.NoError(t, p.submitPod(t.Context(), box, pool, status))
	require.Equal(t, "AgentApplyPending", reason)
	require.NoError(t, p.submitPod(t.Context(), box, pool, status))
	require.Equal(t, 1, attempts)
	other := box.DeepCopy()
	other.UID, other.Name = "box-2", "second"
	require.NoError(t, p.submitPod(t.Context(), other, pool, status))
	require.Equal(t, 2, attempts)
	clock.Step(time.Second)
	require.NoError(t, p.submitPod(t.Context(), box, pool, status))
	require.Equal(t, 3, attempts)
}
