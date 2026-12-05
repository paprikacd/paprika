package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sync/errgroup"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/auth"
	pb "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

const (
	computeProviderLabel = "compute.paprika.io/provider"
	computeRuntimeLabel  = "compute.paprika.io/runtime"
	computeAgentLabel    = "compute.paprika.io/node-agent"
	computeNamespaceUID  = "compute.paprika.io/namespace-uid"
	computeTrace         = "compute.paprika.io/Trace"
	computeLogLimit      = 64 << 10
)

var (
	computeTraceID      = regexp.MustCompile(`^[0-9a-f]{32}$`)
	safeComputeID       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	computePodUID       = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
	computeBridgeClient = &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{MaxIdleConns: 8, IdleConnTimeout: 20 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

func (s *PaprikaServer) authorizeCompute(ctx context.Context, namespace string) error {
	if len(validation.IsDNS1123Label(namespace)) != 0 {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("a valid namespace is required"))
	}
	if err := s.authorizeProject(ctx, auth.ActionRead, auth.ResourceCompute, namespace, ""); err != nil {
		return connect.NewError(connect.CodePermissionDenied, errors.New("namespace compute access required"))
	}
	return nil
}

func (s *PaprikaServer) computeNamespaces(ctx context.Context, requested string) (map[string]string, error) {
	allowed := make(map[string]string)
	if requested != "" {
		if err := s.authorizeCompute(ctx, requested); err != nil {
			return nil, err
		}
		var namespace corev1.Namespace
		if err := s.client.Get(ctx, client.ObjectKey{Name: requested}, &namespace); err != nil {
			if apierrors.IsNotFound(err) {
				return allowed, nil
			}
			return nil, err
		}
		allowed[requested] = string(namespace.UID)
		return allowed, nil
	}
	var namespaces corev1.NamespaceList
	if err := s.client.List(ctx, &namespaces); err != nil {
		return nil, err
	}
	for i := range namespaces.Items {
		namespace := &namespaces.Items[i]
		if err := s.authorizeProject(ctx, auth.ActionRead, auth.ResourceCompute, namespace.Name, ""); err != nil {
			if workloadAccessDenied(err) {
				continue
			}
			return nil, err
		}
		allowed[namespace.Name] = string(namespace.UID)
	}
	return allowed, nil
}

func (s *PaprikaServer) ListCompute(ctx context.Context, req *connect.Request[pb.ListComputeRequest]) (*connect.Response[pb.ListComputeResponse], error) {
	ns := req.Msg.GetNamespace()
	namespaces, err := s.computeNamespaces(ctx, ns)
	if err != nil {
		return nil, err
	}
	out := &pb.ListComputeResponse{}
	if len(namespaces) == 0 {
		return connect.NewResponse(out), nil
	}
	var pods corev1.PodList
	if err := s.client.List(ctx, &pods, client.InNamespace(ns)); err != nil {
		return nil, err
	}
	var nodes corev1.NodeList
	if err := s.client.List(ctx, &nodes); err != nil {
		return nil, err
	}
	namespaceUIDs := make(map[string]bool, len(namespaces))
	for _, uid := range namespaces {
		namespaceUIDs[uid] = true
	}
	active := make(map[string]bool)
	type workerBinding struct{ node, namespaceUID string }
	assigned := make(map[workerBinding]int)
	for i := range pods.Items {
		pod := &pods.Items[i]
		if uid, allowed := namespaces[pod.Namespace]; allowed {
			active[pod.Spec.NodeName] = true
			if pod.Spec.NodeName != "" && pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed {
				assigned[workerBinding{pod.Spec.NodeName, uid}]++
			}
		}
	}
	placements := make(map[string]computePlacement)
	var nativeWorkers []*pb.ComputeWorker
	var summaries errgroup.Group
	summaries.SetLimit(8)
	statsCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for i := range nodes.Items {
		node := &nodes.Items[i]
		placement := nodeComputePlacement(node)
		if placement.bridged && !namespaceUIDs[placement.namespaceUID] {
			continue
		}
		placements[node.Name] = placement
		if !placement.bridged && !active[node.Name] {
			continue
		}
		item := projectComputeWorker(node, placement)
		if placement.bridged {
			assignedPods := safeInt32(assigned[workerBinding{node.Name, placement.namespaceUID}])
			item.AssignedPods = &assignedPods
			// Sample authorized workers concurrently within the same request deadline.
			summaries.Go(func() error {
				if summary := computeStats(statsCtx, item.Name); summary != nil {
					item.Usage = summary.Node.computeUsage()
					item.AgentUsage = summary.Agent.computeUsage()
					summary.populateVM(item.Vm)
				}
				return nil
			})
		} else {
			nativeWorkers = append(nativeWorkers, item)
		}
		out.Workers = append(out.Workers, item)
	}
	s.readNativeWorkerUsage(statsCtx, nativeWorkers)
	_ = summaries.Wait()
	for i := range pods.Items {
		pod := &pods.Items[i]
		if uid, allowed := namespaces[pod.Namespace]; allowed {
			placement := placements[pod.Spec.NodeName]
			if placement.bridged && placement.namespaceUID != uid {
				placement = computePlacement{}
			}
			out.Pods = append(out.Pods, projectComputePod(pod, placement))
		}
	}
	slices.SortFunc(out.Workers, func(a, b *pb.ComputeWorker) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(out.Pods, func(a, b *pb.ComputePod) int {
		if result := strings.Compare(a.Namespace, b.Namespace); result != 0 {
			return result
		}
		return strings.Compare(a.Name, b.Name)
	})
	return connect.NewResponse(out), nil
}

type computePlacement struct {
	runtime, provider, agent string
	namespaceUID             string
	bridged                  bool
}

func nodeComputePlacement(node *corev1.Node) computePlacement {
	provider := node.Labels[computeProviderLabel]
	// Bridge identity is carried on older Nodes by the provider label. Keep
	// the namespace fence even when an operator has not registered its UID.
	switch provider {
	case "agent37", "sail", "boat", "micropod-local":
		if provider == "micropod-local" || node.Annotations[computeNamespaceUID] != "" || node.Labels[computeRuntimeLabel] == "sandbox" || node.Labels["compute.paprika.io/worker"] != "" {
			runtime := "sandbox"
			if node.Labels[computeRuntimeLabel] == "instance" {
				runtime = "instance"
			}
			agent := node.Labels[computeAgentLabel]
			if provider == "micropod-local" {
				provider, agent = "local", "micropod"
			}
			return computePlacement{runtime: runtime, provider: provider, agent: agent,
				namespaceUID: node.Annotations[computeNamespaceUID], bridged: true}
		}
	}
	runtime := "kubernetes"
	if node.Labels[computeRuntimeLabel] == "instance" {
		runtime = "instance"
	}
	if provider == "" {
		provider, _, _ = strings.Cut(node.Spec.ProviderID, "://")
		if len(validation.IsDNS1123Label(provider)) != 0 {
			provider = ""
		}
	}
	return computePlacement{runtime: runtime, provider: provider, agent: "kubelet"}
}

func projectComputeWorker(node *corev1.Node, placement computePlacement) *pb.ComputeWorker {
	a := node.Status.Allocatable
	item := &pb.ComputeWorker{
		Name: node.Name, Provider: placement.provider, Runtime: placement.runtime, WorkerAgent: placement.agent, Health: "Unknown",
		AllocatableCpuMillicores: a.Cpu().MilliValue(),
		AllocatableMemoryBytes:   a.Memory().Value(),
		AllocatablePods:          safeInt32(int(a.Pods().Value())),
	}
	if placement.bridged {
		item.Vm = &pb.ComputeVM{ScratchEnabled: node.Annotations["compute.paprika.io/scratch"] == "true"}
		if id := node.Annotations["compute.paprika.io/instance"]; safeComputeID.MatchString(id) {
			item.Vm.InstanceId = id
		}
		switch profile := node.Annotations["compute.paprika.io/build-profile"]; profile {
		case "small", "default":
			item.Vm.BuildProfile = profile
		}
	}
	for _, condition := range node.Status.Conditions {
		if condition.Type == corev1.NodeReady {
			switch condition.Status {
			case corev1.ConditionTrue:
				item.Health = "Ready"
			case corev1.ConditionFalse:
				item.Health = "Not ready"
			}
			item.Reason = condition.Reason
			item.HeartbeatAt = workloadTimestamp(&condition.LastHeartbeatTime)
			if placement.bridged && item.Health == "Ready" &&
				(condition.LastHeartbeatTime.IsZero() || time.Since(condition.LastHeartbeatTime.Time) > 45*time.Second) {
				item.Health, item.Reason = "Unknown", "HeartbeatExpired"
			}
			break
		}
	}
	return item
}

func projectComputePod(pod *corev1.Pod, placement computePlacement) *pb.ComputePod {
	out := &pb.ComputePod{
		Namespace: pod.Namespace, Name: pod.Name, Uid: string(pod.UID), Worker: pod.Spec.NodeName,
		Provider: placement.provider, Runtime: placement.runtime, WorkerAgent: placement.agent, CreatedAt: workloadTimestamp(&pod.CreationTimestamp), Phase: string(pod.Status.Phase),
		Reason: pod.Status.Reason,
	}
	if pod.DeletionTimestamp != nil {
		out.Phase = "Terminating"
	} else if out.Phase == "" {
		out.Phase = "Pending"
	}
	for _, condition := range pod.Status.Conditions {
		switch condition.Type {
		case corev1.PodReady:
			out.Ready = condition.Status == corev1.ConditionTrue
		case computeTrace:
			if computeTraceID.MatchString(condition.Message) && condition.Message != strings.Repeat("0", 32) {
				out.TraceId = condition.Message
			}
		case corev1.PodScheduled:
			if out.Reason == "" && condition.Status == corev1.ConditionFalse {
				out.Reason = condition.Reason
			}
		}
	}
	status := make(map[string]corev1.ContainerStatus)
	for _, state := range pod.Status.ContainerStatuses {
		status[state.Name] = state
	}
	for _, c := range pod.Spec.Containers {
		state := status[c.Name]
		out.Containers = append(out.Containers, &pb.ComputeContainer{
			Name: c.Name, Image: c.Image, ContainerId: state.ContainerID,
			Ready: state.Ready, RestartCount: state.RestartCount,
		})
		if out.Reason == "" && state.State.Waiting != nil {
			out.Reason = state.State.Waiting.Reason
		}
	}
	return out
}

func (s *PaprikaServer) GetComputePod(ctx context.Context, req *connect.Request[pb.GetComputePodRequest]) (*connect.Response[pb.GetComputePodResponse], error) {
	msg := req.Msg
	if err := s.authorizeCompute(ctx, msg.Namespace); err != nil {
		return nil, err
	}
	if !validWorkloadAddress(msg.Namespace, msg.Name) || msg.Uid == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("pod name and UID are required"))
	}
	var pod corev1.Pod
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: msg.Namespace, Name: msg.Name}, &pod); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("pod not found"))
		}
		return nil, err
	}
	if string(pod.UID) != msg.Uid {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this Pod was replaced; refresh the inventory"))
	}
	placement := computePlacement{}
	if pod.Spec.NodeName != "" {
		var node corev1.Node
		err := s.client.Get(ctx, client.ObjectKey{Name: pod.Spec.NodeName}, &node)
		if err != nil && !apierrors.IsNotFound(err) {
			return nil, err
		}
		if err == nil {
			placement = nodeComputePlacement(&node)
			if placement.bridged {
				var namespace corev1.Namespace
				if err := s.client.Get(ctx, client.ObjectKey{Name: pod.Namespace}, &namespace); err != nil {
					return nil, err
				}
				if placement.namespaceUID != string(namespace.UID) {
					placement = computePlacement{}
				}
			}
		}
	}
	out := &pb.GetComputePodResponse{Pod: projectComputePod(&pod, placement)}
	if placement.runtime != "" && !placement.bridged {
		s.nativeComputeUsage(ctx, out.Pod)
	} else if placement.bridged {
		if summary := computeStats(ctx, pod.Spec.NodeName); summary != nil {
			for _, sample := range summary.Pods {
				if sample.PodRef.UID == msg.Uid && sample.PodRef.Namespace == msg.Namespace && sample.PodRef.Name == msg.Name {
					for _, observed := range sample.Containers {
						for _, c := range out.Pod.Containers {
							if c.Name == observed.Name {
								c.Usage = observed.computeUsage()
							}
						}
					}
				}
			}
		}
	}
	if name := msg.LogContainer; name != "" {
		if !slices.ContainsFunc(pod.Spec.Containers, func(c corev1.Container) bool { return c.Name == name }) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("container is outside the Pod"))
		}
		out.LogsState = "unavailable"
		if logs, ok := s.computeLogs(ctx, &pod, placement, name); ok {
			out.LogTail, out.LogsState = strings.ToValidUTF8(string(logs), "�"), "available"
		}
	}
	return connect.NewResponse(out), nil
}

func (s *PaprikaServer) readNativeWorkerUsage(ctx context.Context, workers []*pb.ComputeWorker) {
	if len(workers) == 0 || s.dynamicClient == nil {
		return
	}
	gvr := schema.GroupVersionResource{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "nodes"}
	list, err := s.dynamicClient.Resource(gvr).List(ctx, metav1.ListOptions{})
	if err != nil {
		return
	}
	byName := make(map[string]*pb.WorkloadUsage, len(list.Items))
	for i := range list.Items {
		item := &list.Items[i]
		if stamp := computeMetricTimestamp(item); stamp != "" {
			byName[item.GetName()] = computeMetricUsage(item.Object, stamp)
		}
	}
	for _, item := range workers {
		item.Usage = byName[item.Name]
	}
}

func (s *PaprikaServer) nativeComputeUsage(ctx context.Context, pod *pb.ComputePod) {
	if s.dynamicClient == nil {
		return
	}
	gvr := schema.GroupVersionResource{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "pods"}
	metrics, err := s.dynamicClient.Resource(gvr).Namespace(pod.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	if err != nil {
		return
	}
	stamp := computeMetricTimestamp(metrics)
	if stamp == "" {
		return
	}
	sample, _ := time.Parse(time.RFC3339Nano, stamp)
	if created, err := time.Parse(time.RFC3339, pod.CreatedAt); err == nil && sample.Before(created) {
		return
	}
	items, _, _ := unstructured.NestedSlice(metrics.Object, "containers")
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _, _ := unstructured.NestedString(entry, "name")
		for _, c := range pod.Containers {
			if c.Name == name {
				c.Usage = computeMetricUsage(entry, stamp)
			}
		}
	}
}

func computeMetricTimestamp(metrics *unstructured.Unstructured) string {
	stamp, _, _ := unstructured.NestedString(metrics.Object, "timestamp")
	sample, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || time.Since(sample) > time.Minute || time.Until(sample) > 5*time.Second {
		return ""
	}
	return stamp
}

func computeMetricUsage(entry map[string]any, stamp string) *pb.WorkloadUsage {
	usage := &pb.WorkloadUsage{ObservedAt: stamp}
	cpu, _, _ := unstructured.NestedString(entry, "usage", "cpu")
	if q, err := resource.ParseQuantity(cpu); err == nil && q.Sign() >= 0 {
		n := q.MilliValue()
		usage.CpuMillicores = &n
	}
	memory, _, _ := unstructured.NestedString(entry, "usage", "memory")
	if q, err := resource.ParseQuantity(memory); err == nil && q.Sign() >= 0 {
		n := q.Value()
		usage.MemoryBytes = &n
	}
	if usage.CpuMillicores == nil && usage.MemoryBytes == nil {
		return nil
	}
	return usage
}

func (s *PaprikaServer) computeLogs(ctx context.Context, pod *corev1.Pod, placement computePlacement, name string) ([]byte, bool) {
	if placement.bridged {
		if len(pod.Spec.Containers) != 1 || !computePodUID.MatchString(string(pod.UID)) {
			return nil, false
		}
		return readComputeBridge(ctx, pod.Spec.NodeName, "/logs/"+string(pod.UID), computeLogLimit)
	}
	if placement.runtime == "" || s.k8sClient == nil {
		return nil, false
	}
	count, limit := int64(100), int64(computeLogLimit)
	stream, err := s.k8sClient.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
		Container: name, TailLines: &count, LimitBytes: &limit,
	}).Stream(ctx)
	if err != nil {
		return nil, false
	}
	defer stream.Close()
	data, err := io.ReadAll(io.LimitReader(stream, computeLogLimit))
	if err != nil {
		return nil, false
	}
	// Kubernetes log requests identify Pods by name. Discard the result if a
	// replacement appeared while the kubelet was reading logs.
	current, err := s.k8sClient.CoreV1().Pods(pod.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	return data, err == nil && current.UID == pod.UID
}

type computeSample struct {
	Name string
	CPU  struct {
		Time      string
		NanoCores *int64 `json:"usageNanoCores"`
	}
	Memory struct {
		Time       string
		WorkingSet *int64 `json:"workingSetBytes"`
		Usage      *int64 `json:"usageBytes"`
		Available  *int64 `json:"availableBytes"`
	}
}

func (c computeSample) computeUsage() *pb.WorkloadUsage {
	item := &pb.WorkloadUsage{ObservedAt: c.Memory.Time, MemoryBytes: c.Memory.WorkingSet}
	if item.MemoryBytes == nil {
		item.MemoryBytes = c.Memory.Usage
	}
	if c.CPU.NanoCores != nil {
		value := *c.CPU.NanoCores / 1_000_000
		item.CpuMillicores = &value
	}
	if item.ObservedAt == "" {
		item.ObservedAt = c.CPU.Time
	}
	if item.CpuMillicores == nil && item.MemoryBytes == nil {
		return nil
	}
	return item
}

type computeSummary struct {
	Node struct {
		Name string `json:"nodeName"`
		computeSample
		StartTime string
		Capacity  struct {
			CPUCores    int64
			MemoryBytes int64
		}
		Disk struct {
			CapacityBytes  int64
			AvailableBytes *int64
		}
	}
	Agent      computeSample
	ProviderVM struct {
		State, Health, ObservedAt string
	}
	Pods []struct {
		PodRef     struct{ UID, Namespace, Name string }
		Containers []computeSample
	}
}

func (s *computeSummary) populateVM(vm *pb.ComputeVM) {
	if s.Node.Capacity.CPUCores > 0 && s.Node.Capacity.CPUCores <= 65536 {
		value := s.Node.Capacity.CPUCores * 1000
		vm.CpuCapacityMillicores = &value
	}
	if n := s.Node.Capacity.MemoryBytes; n > 0 {
		vm.MemoryCapacityBytes = &n
		if available := s.Node.Memory.Available; available != nil && *available >= 0 && *available <= n {
			vm.MemoryAvailableBytes = available
		}
	}
	if n := s.Node.Disk.CapacityBytes; n > 0 {
		vm.DiskCapacityBytes = &n
		if available := s.Node.Disk.AvailableBytes; available != nil && *available >= 0 && *available <= n {
			vm.DiskAvailableBytes = available
		}
	}
	if t, err := time.Parse(time.RFC3339Nano, s.Node.StartTime); err == nil && time.Until(t) <= 5*time.Second {
		vm.BootedAt = s.Node.StartTime
	}
	if t, err := time.Parse(time.RFC3339Nano, s.ProviderVM.ObservedAt); err == nil && time.Until(t) <= 5*time.Second {
		vm.ProviderObservedAt = s.ProviderVM.ObservedAt
		if time.Since(t) > 90*time.Second {
			return
		}
		switch s.ProviderVM.State {
		case "pending", "creating", "starting", "provisioning", "hydrating", "ready", "idle", "running", "stopping", "stopped", "resuming", "recovering", "deleting", "deleted", "terminated", "error", "failed", "not-found":
			vm.ProviderState = s.ProviderVM.State
		}
		switch s.ProviderVM.Health {
		case "ok", "degraded", "unhealthy", "unknown":
			vm.ProviderHealth = s.ProviderVM.Health
		}
	}
}

func computeStats(ctx context.Context, node string) *computeSummary {
	data, ok := readComputeBridge(ctx, node, "/stats/summary", 256<<10)
	if !ok {
		return nil
	}
	var summary computeSummary
	if json.Unmarshal(data, &summary) != nil || summary.Node.Name != node {
		return nil
	}
	return &summary
}

// Bridge addresses are operator configuration. The client accepts only TCP
// ports on IPv4 loopback, never an endpoint from a Pod, Node, or API caller.
func readComputeBridge(ctx context.Context, node, path string, limit int64) ([]byte, bool) {
	for _, entry := range strings.Split(os.Getenv("PAPRIKA_COMPUTE_BRIDGE_PORTS"), ",") {
		name, raw, found := strings.Cut(entry, "=")
		if !found || name != node {
			continue
		}
		port, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || port == 0 {
			return nil, false
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.FormatUint(port, 10)+path, nil)
		if err != nil {
			return nil, false
		}
		response, err := computeBridgeClient.Do(req)
		if err != nil {
			return nil, false
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, false
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
		return data, err == nil && int64(len(data)) <= limit
	}
	return nil, false
}
