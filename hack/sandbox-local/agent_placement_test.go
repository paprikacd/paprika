package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	nodev1 "k8s.io/api/node/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	agent "github.com/benebsworth/paprika/internal/agent/server"
	"github.com/benebsworth/paprika/internal/agentclient"
	"github.com/benebsworth/paprika/internal/sandbox/kubeagent"
	"github.com/benebsworth/paprika/internal/sandbox/placement"
)

// A real API server admits the Sandbox and the Pod submitted through the production agent.
// No scheduler or kubelet is running in envtest.
func TestAgentComputePoolPlacement(t *testing.T) {
	assets := os.Getenv("KUBEBUILDER_ASSETS")
	if assets == "" {
		t.Skip("make test supplies the envtest binaries")
	}
	ctx := t.Context()
	c, err := newCluster(ctx, &options{root: filepath.Join("..", ".."), assets: assets}, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, c.stop()) })
	cl, err := c.clientFor("")
	require.NoError(t, err)
	kube, err := kubernetes.NewForConfig(c.cfg)
	require.NoError(t, err)
	_, err = kube.CoreV1().ServiceAccounts(namespace).Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "default"}}, metav1.CreateOptions{})
	if !apierrors.IsAlreadyExists(err) {
		require.NoError(t, err)
	}
	_, err = kube.NodeV1().RuntimeClasses().Create(ctx, &nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: "isolated"}, Handler: "test-handler"}, metav1.CreateOptions{})
	require.NoError(t, err)
	server, err := agent.NewServer("compute-placement", c.cfg)
	require.NoError(t, err)
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	catalog, err := placement.Parse([]byte(`pools:
- name: local
- name: workers
  labels: {provider: hosted}
  target:
    nodeSelector: {example.com/capacity: worker}
    runtimeClassName: isolated
`))
	require.NoError(t, err)
	provider := func(pools placement.Catalog) *kubeagent.Provider {
		p, createErr := kubeagent.New(namespace, project, pools, cl, c.cfg, agentclient.NewControllerClient(httpServer.URL, httpServer.Client()))
		require.NoError(t, createErr)
		return p
	}
	first := provider(catalog)
	box := &api.Sandbox{ObjectMeta: metav1.ObjectMeta{Name: "placement", Namespace: namespace}, Spec: api.SandboxSpec{
		ProjectRef: project, ProviderSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"provider": "hosted"}},
		Runtime: api.SandboxRuntime{Image: "busybox:1.37", CPU: intstr.FromString("100m"), Memory: intstr.FromString("16Mi")},
		Network: &api.SandboxNetwork{EgressPolicy: "deny"},
	}}
	require.NoError(t, cl.Create(ctx, box))
	key := client.ObjectKeyFromObject(box)
	step := func(p *kubeagent.Provider) {
		t.Helper()
		require.NoError(t, cl.Get(ctx, key, box))
		require.NoError(t, p.Sandbox(ctx, box))
	}
	noPod := func() {
		t.Helper()
		require.True(t, apierrors.IsNotFound(cl.Get(ctx, client.ObjectKey{Namespace: namespace, Name: "sb-" + string(box.UID)}, &corev1.Pod{})))
	}
	reason := func(want string) {
		t.Helper()
		require.Len(t, box.Status.Conditions, 1)
		require.Equal(t, want, box.Status.Conditions[0].Reason)
	}
	step(provider(placement.Default()))
	reason("NoMatchingProvider")
	require.Nil(t, box.Status.Placement)
	noPod()
	step(first)
	reason("PoolSelected")
	pin := *box.Status.Placement
	require.Equal(t, "workers", pin.Pool)
	noPod()
	step(first) // finalizer only
	noPod()
	changed, err := placement.Parse([]byte(`pools: [{name: workers, target: {nodeSelector: {replacement: "true"}}}]`))
	require.NoError(t, err)
	step(first)
	reason("NetworkPolicyPending")
	noPod()
	_, err = kube.NetworkingV1().NetworkPolicies(namespace).Create(ctx, &netv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "isolate-workloads"},
		Spec:       netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress, netv1.PolicyTypeEgress}},
	}, metav1.CreateOptions{})
	require.NoError(t, err)
	step(provider(changed))
	reason("PoolUnavailable")
	require.Equal(t, pin, *box.Status.Placement)
	noPod()
	step(provider(catalog))
	var pod corev1.Pod
	require.NoError(t, cl.Get(ctx, client.ObjectKey{Namespace: namespace, Name: "sb-" + string(box.UID)}, &pod))
	require.Equal(t, "workers", pod.Labels["sandboxes.paprika.io/compute-pool"])
	require.Equal(t, "worker", pod.Spec.NodeSelector["example.com/capacity"])
	require.Equal(t, "isolated", *pod.Spec.RuntimeClassName)
	require.True(t, metav1.IsControlledBy(&pod, box))
	// Loss of the catalog after Pod creation cannot move its binding or strand cleanup.
	step(provider(placement.Default()))
	require.Equal(t, string(pod.UID), box.Status.ProviderRef.ID)
	require.Equal(t, pin, *box.Status.Placement)
	require.NoError(t, cl.Delete(ctx, box))
	step(provider(placement.Default()))
	step(provider(placement.Default()))
	noPod()
	require.True(t, apierrors.IsNotFound(cl.Get(ctx, key, &api.Sandbox{})))

	t.Run("namespace watches and lease with the installed controller role", func(t *testing.T) {
		_, err := kube.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "paprika-agent-system"}}, metav1.CreateOptions{})
		require.NoError(t, err)
		_, err = c.kube(ctx, "apply", "-f", filepath.Join("..", "..", "config", "samples", "sandbox-compute", "controller.yaml"))
		require.NoError(t, err)
		cfg := rest.CopyConfig(c.cfg)
		cfg.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:paprika-agent-system:paprika-sandbox-compute", Groups: []string{"system:authenticated", "system:serviceaccounts", "system:serviceaccounts:paprika-agent-system"}}
		mgr, err := ctrl.NewManager(cfg, ctrl.Options{Scheme: c.scheme, Cache: cache.Options{DefaultNamespaces: map[string]cache.Config{namespace: {}}}, LeaderElection: true, LeaderElectionID: "paprika-sandbox-compute", LeaderElectionNamespace: namespace, Metrics: metrics.Options{BindAddress: "0"}, HealthProbeBindAddress: "0"})
		require.NoError(t, err)
		direct, err := client.New(cfg, client.Options{Scheme: c.scheme})
		require.NoError(t, err)
		reconciler, err := kubeagent.New(namespace, project, catalog, direct, cfg, agentclient.NewControllerClient(httpServer.URL, httpServer.Client()))
		require.NoError(t, err)
		require.NoError(t, reconciler.SetupWithManager(mgr))
		managerCtx, cancel := context.WithCancel(ctx)
		stopped := make(chan error, 1)
		go func() { stopped <- mgr.Start(managerCtx) }()
		t.Cleanup(func() {
			cancel()
			select {
			case stopErr := <-stopped:
				require.NoError(t, stopErr)
			case <-time.After(20 * time.Second):
				t.Error("compute manager failed to stop")
			}
		})
		request := &api.Sandbox{ObjectMeta: metav1.ObjectMeta{Name: "watched", Namespace: namespace}, Spec: box.Spec}
		require.NoError(t, cl.Create(ctx, request))
		key := client.ObjectKeyFromObject(request)
		require.Eventually(t, func() bool { return cl.Get(ctx, key, request) == nil && request.Status.ProviderRef != nil }, 40*time.Second, 100*time.Millisecond)
		require.Equal(t, "workers", request.Status.Placement.Pool)
		lease, err := kube.CoordinationV1().Leases(namespace).Get(ctx, "paprika-sandbox-compute", metav1.GetOptions{})
		require.NoError(t, err)
		require.NotEmpty(t, *lease.Spec.HolderIdentity)
		var managed corev1.Pod
		require.NoError(t, cl.Get(ctx, client.ObjectKey{Namespace: namespace, Name: "sb-" + string(request.UID)}, &managed))
		require.Equal(t, string(managed.UID), request.Status.ProviderRef.ID)
		run := &api.SandboxRun{ObjectMeta: metav1.ObjectMeta{Name: "stale", Namespace: namespace}, Spec: api.SandboxRunSpec{
			SandboxRef: api.SandboxReference{Name: "watched", UID: "another-instance"}, Command: []string{"/bin/true"},
		}}
		require.NoError(t, cl.Create(ctx, run))
		require.Eventually(t, func() bool {
			return cl.Get(ctx, client.ObjectKeyFromObject(run), run) == nil && run.Status.Phase == api.RunFailed
		}, 10*time.Second, 100*time.Millisecond)
		require.Equal(t, "UIDMismatch", run.Status.Conditions[0].Reason)
		require.NoError(t, cl.Delete(ctx, request))
		require.Eventually(t, func() bool { return apierrors.IsNotFound(cl.Get(ctx, key, &api.Sandbox{})) }, 20*time.Second, 100*time.Millisecond)
		require.True(t, apierrors.IsNotFound(cl.Get(ctx, client.ObjectKeyFromObject(&managed), &corev1.Pod{})))
	})

}
