package apiserver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/benebsworth/paprika/internal/api/auth"
	pb "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

func TestComputeInventoryAndTelemetryAreNamespaceAndUIDBound(t *testing.T) {
	const uid = "bb57d593-c0a5-4d69-b693-66cd9227b507"
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	node := corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: "worker", Labels: map[string]string{computeProviderLabel: "agent37", computeAgentLabel: "micropod"},
			Annotations: map[string]string{computeNamespaceUID: "namespace-uid", "compute.paprika.io/instance": "vm-demo", "compute.paprika.io/scratch": "true"},
		},
		Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue, LastHeartbeatTime: metav1.Now()}}},
	}
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "demo", UID: uid},
		Spec:       corev1.PodSpec{NodeName: node.Name, Containers: []corev1.Container{{Name: "web"}}},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{
			{Type: corev1.PodReady, Status: corev1.ConditionTrue},
			{Type: computeTrace, Status: corev1.ConditionTrue, Message: "0123456789abcdef0123456789abcdef"},
		}},
	}
	var called []string
	var callsMu sync.Mutex
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callsMu.Lock()
		called = append(called, r.URL.Path)
		callsMu.Unlock()
		switch r.URL.Path {
		case "/stats/summary":
			_, _ = fmt.Fprintf(w, `{"node":{"nodeName":"worker","startTime":%q,"capacity":{"cpuCores":4,"memoryBytes":8192},"disk":{"capacityBytes":32768,"availableBytes":24576},"memory":{"usageBytes":4096,"availableBytes":6000}},"providerVM":{"state":"running","observedAt":%q},"agent":{"memory":{"usageBytes":1024},"cpu":{"usageNanoCores":2000000}},"pods":[
{"podRef":{"uid":"old","namespace":"demo","name":"web"},"containers":[{"name":"web","memory":{"workingSetBytes":12345}}]},
{"podRef":{"uid":"bb57d593-c0a5-4d69-b693-66cd9227b507","namespace":"demo","name":"web"},"containers":[{"name":"web","cpu":{"usageNanoCores":23000000},"memory":{"workingSetBytes":2048}}]}]}`, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339))
		case "/logs/" + uid:
			_, _ = w.Write([]byte("ready\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer bridge.Close()
	endpoint, err := url.Parse(bridge.URL)
	require.NoError(t, err)
	t.Setenv("PAPRIKA_COMPUTE_BRIDGE_PORTS", "worker="+endpoint.Port())
	foreign := pod.DeepCopy()
	foreign.Namespace = "other"
	foreign.UID = "cc57d593-c0a5-4d69-b693-66cd9227b507"
	foreign.Status = corev1.PodStatus{}
	s := NewPaprikaServer(fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&pod, foreign, &node, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "demo", UID: "namespace-uid"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "other", UID: "other-uid"}},
	).Build(), nil)
	ctx := context.Background()
	for _, namespace := range []string{"demo", "other"} {
		list, listErr := s.ListCompute(ctx, connect.NewRequest(&pb.ListComputeRequest{Namespace: namespace}))
		require.NoError(t, listErr)
		if namespace == "other" {
			require.Empty(t, list.Msg.Workers)
			require.Len(t, list.Msg.Pods, 1)
			require.Empty(t, list.Msg.Pods[0].Provider)
		} else {
			require.Equal(t, "agent37", list.Msg.Pods[0].Provider)
			require.Equal(t, "sandbox", list.Msg.Pods[0].Runtime)
			require.Equal(t, "micropod", list.Msg.Pods[0].WorkerAgent)
			require.Equal(t, "sandbox", list.Msg.Workers[0].Runtime)
			require.Equal(t, "Ready", list.Msg.Workers[0].Health)
			require.EqualValues(t, 4096, list.Msg.Workers[0].Usage.GetMemoryBytes())
			require.EqualValues(t, 1024, list.Msg.Workers[0].AgentUsage.GetMemoryBytes())
			require.EqualValues(t, 2, list.Msg.Workers[0].AgentUsage.GetCpuMillicores())
			require.EqualValues(t, 1, list.Msg.Workers[0].GetAssignedPods())
			vm := list.Msg.Workers[0].GetVm()
			require.Equal(t, "vm-demo", vm.GetInstanceId())
			require.True(t, vm.GetScratchEnabled())
			require.EqualValues(t, 4000, vm.GetCpuCapacityMillicores())
			require.EqualValues(t, 6000, vm.GetMemoryAvailableBytes())
			require.EqualValues(t, 24576, vm.GetDiskAvailableBytes())
			require.Equal(t, "running", vm.GetProviderState())
			require.NotEmpty(t, vm.GetBootedAt())
		}
	}
	other, err := s.GetComputePod(ctx, connect.NewRequest(&pb.GetComputePodRequest{
		Namespace: "other", Name: "web", Uid: string(foreign.UID), LogContainer: "web",
	}))
	require.NoError(t, err)
	require.Equal(t, "unavailable", other.Msg.LogsState)
	stale := &pb.GetComputePodRequest{Namespace: "demo", Name: "web", Uid: "old", LogContainer: "web"}
	_, err = s.GetComputePod(ctx, connect.NewRequest(stale))
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	callsMu.Lock()
	paths := append([]string(nil), called...)
	callsMu.Unlock()
	require.Equal(t, []string{"/stats/summary"}, paths)
	detail, err := s.GetComputePod(ctx, connect.NewRequest(&pb.GetComputePodRequest{Namespace: "demo", Name: "web", Uid: uid, LogContainer: "web"}))
	require.NoError(t, err)
	require.Equal(t, "ready\n", detail.Msg.LogTail)
	require.Equal(t, "0123456789abcdef0123456789abcdef", detail.Msg.Pod.TraceId)
	require.EqualValues(t, 23, detail.Msg.Pod.Containers[0].Usage.GetCpuMillicores())
	require.EqualValues(t, 2048, detail.Msg.Pod.Containers[0].Usage.GetMemoryBytes())
	s.authorizer = auth.NewRBACAuthorizer([]auth.RBACRule{{
		Subjects: []string{"reader"}, Actions: []string{"read"},
		Resources: []string{"compute"}, Namespaces: []string{"demo"},
	}})
	ctx = auth.WithPrincipal(ctx, &auth.Principal{Subject: "reader"})
	inventory, err := s.ListCompute(ctx, connect.NewRequest(&pb.ListComputeRequest{}))
	require.NoError(t, err)
	require.Len(t, inventory.Msg.Workers, 1)
	require.Len(t, inventory.Msg.Pods, 1)
	require.Equal(t, "demo", inventory.Msg.Pods[0].Namespace)
	_, err = s.ListCompute(ctx, connect.NewRequest(&pb.ListComputeRequest{Namespace: "other"}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestComputeExpiredBridgeHeartbeat(t *testing.T) {
	node := &corev1.Node{Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{
		Type: corev1.NodeReady, Status: corev1.ConditionTrue,
		LastHeartbeatTime: metav1.NewTime(time.Now().Add(-time.Minute)),
	}}}}
	worker := projectComputeWorker(node, computePlacement{bridged: true})
	require.Equal(t, "Unknown", worker.Health)
	require.Equal(t, "HeartbeatExpired", worker.Reason)
	require.Nil(t, worker.Vm.DiskAvailableBytes)
}

func TestComputeRuntimeProviderAndAgentAreIndependent(t *testing.T) {
	for _, tc := range []struct {
		name, providerID string
		labels           map[string]string
		want             computePlacement
	}{
		{"kind", "kind://docker/node", nil, computePlacement{runtime: "kubernetes", provider: "kind", agent: "kubelet"}},
		{"local demo", "", map[string]string{computeProviderLabel: "micropod-local"}, computePlacement{runtime: "sandbox", provider: "local", agent: "micropod", bridged: true}},
		{"boat", "", map[string]string{computeProviderLabel: "boat", computeRuntimeLabel: "sandbox", computeAgentLabel: "micropod"}, computePlacement{runtime: "sandbox", provider: "boat", agent: "micropod", bridged: true}},
		{"instance", "", map[string]string{computeProviderLabel: "agent37", computeRuntimeLabel: "instance"}, computePlacement{runtime: "instance", provider: "agent37", agent: "kubelet"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: tc.labels}, Spec: corev1.NodeSpec{ProviderID: tc.providerID}}
			require.Equal(t, tc.want, nodeComputePlacement(node))
		})
	}
}

func TestComputeDoesNotExtendProjectOnlyReadGrants(t *testing.T) {
	rules := []auth.RBACRule{{Subjects: []string{"reader"}, Actions: []string{"read"}, Resources: []string{"*"},
		Namespaces: []string{"demo"}, Projects: []string{"one"}}}
	authz := auth.NewRBACAuthorizer(rules)
	p := &auth.Principal{Subject: "reader"}
	require.NoError(t, authz.Authorize(context.Background(), p, auth.ActionRead, auth.ResourceWorkloads, "demo", "one"))
	require.ErrorIs(t, authz.Authorize(context.Background(), p, auth.ActionRead, auth.ResourceCompute, "demo", ""), auth.ErrUnauthorized)
}
