package compute

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestDedicatedProviderBinding(t *testing.T) {
	for _, name := range []string{"agent37", "boat", "sail", "partner-x", ""} {
		t.Run("provider-"+name, func(t *testing.T) {
			node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{ProviderLabel: name, RuntimeLabel: "sandbox", AgentLabel: "micropod"}}}
			p := Identify(node)
			require.True(t, p.Bridged)
			require.False(t, p.AllowsNamespace(""))
			require.False(t, p.AllowsNamespace("other"))
			node.Annotations = map[string]string{NamespaceUID: "tenant"}
			p = Identify(node)
			require.True(t, p.AllowsNamespace("tenant"))
			require.False(t, p.AllowsNamespace("tenant-recreated"))
			require.Equal(t, name, p.Provider)
		})
	}
	require.Empty(t, Identify(&corev1.Node{Spec: corev1.NodeSpec{ProviderID: "unqualified-instance-name"}}).Provider)
}

func TestWorkerRateEvidence(t *testing.T) {
	for _, tc := range []struct {
		currency, amount string
		valid            bool
	}{
		{"USD", "0", true}, {"AUD", "124000", true}, {"usd", "5", false}, {"USD", "1.1", false}, {"USD", "-1", false}, {"", "", false}, {"USD", "9223372036854775808", false},
	} {
		n := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{RateMicros: tc.amount, RateCurrency: tc.currency}}}
		_, currency, ok := HourlyRate(n)
		require.Equal(t, tc.valid, ok)
		if ok {
			require.Equal(t, tc.currency, currency)
		}
	}
}

func TestFirstStartAcrossAppContainers(t *testing.T) {
	created := metav1.NewTime(time.Unix(1770000000, 0))
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{CreationTimestamp: created}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "api"}, {Name: "sidecar"}}}}
	run := &corev1.ContainerStateRunning{StartedAt: created}
	done := &corev1.ContainerStateTerminated{StartedAt: metav1.NewTime(created.Add(3 * time.Second))}
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "api", State: corev1.ContainerState{Running: run}}}
	_, ok := Startup(pod)
	require.False(t, ok)
	pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{Name: "sidecar", State: corev1.ContainerState{Terminated: done}})
	d, ok := Startup(pod)
	require.True(t, ok)
	require.Equal(t, 3*time.Second, d)
	done.StartedAt = created
	d, ok = Startup(pod)
	require.True(t, ok)
	require.Zero(t, d)
	pod.Status.ContainerStatuses[0].RestartCount = 1
	_, ok = Startup(pod)
	require.False(t, ok)
	pod.Status.ContainerStatuses[0].RestartCount = 0
	run.StartedAt = metav1.NewTime(created.Add(-time.Second))
	_, ok = Startup(pod)
	require.False(t, ok)
}
