package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"sigs.k8s.io/controller-runtime/pkg/log"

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
			return nil, fmt.Errorf("get compute namespace: %w", err)
		}
		allowed[requested] = string(namespace.UID)
		return allowed, nil
	}
	var namespaces corev1.NamespaceList
	if err := s.client.List(ctx, &namespaces); err != nil {
		return nil, fmt.Errorf("list compute namespaces: %w", err)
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
	pods, nodes, err := s.listComputeObjects(ctx, ns)
	if err != nil {
		return nil, err
	}
	active, assigned := computePodAssignments(pods.Items, namespaces)
	var placements map[string]computePlacement
	out.Workers, placements, err = s.collectComputeWorkers(ctx, nodes.Items, namespaces, active, assigned)
	if err != nil {
		return nil, err
	}
	out.Pods = projectComputePods(pods.Items, namespaces, placements)
	slices.SortFunc(out.Workers, func(a, b *pb.ComputeWorker) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(out.Pods, func(a, b *pb.ComputePod) int {
		if result := strings.Compare(a.Namespace, b.Namespace); result != 0 {
			return result
		}
		return strings.Compare(a.Name, b.Name)
	})
	return connect.NewResponse(out), nil
}

// listComputeObjects lists the Pods of the requested namespace (all namespaces when it is empty) and every Node.
func (s *PaprikaServer) listComputeObjects(ctx context.Context, namespace string) (*corev1.PodList, *corev1.NodeList, error) {
	var pods corev1.PodList
	if err := s.client.List(ctx, &pods, client.InNamespace(namespace)); err != nil {
		return nil, nil, fmt.Errorf("list compute pods: %w", err)
	}
	var nodes corev1.NodeList
	if err := s.client.List(ctx, &nodes); err != nil {
		return nil, nil, fmt.Errorf("list compute nodes: %w", err)
	}
	return &pods, &nodes, nil
}

// projectComputePods projects the Pods of authorized namespaces. A Pod on a bridged worker registered for another
// namespace gets no placement.
func projectComputePods(pods []corev1.Pod, namespaces map[string]string, placements map[string]computePlacement) []*pb.ComputePod {
	var out []*pb.ComputePod
	for i := range pods {
		pod := &pods[i]
		uid, allowed := namespaces[pod.Namespace]
		if !allowed {
			continue
		}
		placement := placements[pod.Spec.NodeName]
		if placement.bridged && placement.namespaceUID != uid {
			placement = computePlacement{}
		}
		out = append(out, projectComputePod(pod, placement))
	}
	return out
}

// computeWorkerBinding is a worker Node and the namespace UID a Pod on it belongs to.
type computeWorkerBinding struct{ node, namespaceUID string }

// computePodAssignments returns the Nodes that run a Pod of an authorized namespace, and how many unfinished Pods of
// each authorized namespace each Node runs.
func computePodAssignments(pods []corev1.Pod, namespaces map[string]string) (active map[string]bool, assigned map[computeWorkerBinding]int) {
	active = make(map[string]bool)
	assigned = make(map[computeWorkerBinding]int)
	for i := range pods {
		pod := &pods[i]
		uid, allowed := namespaces[pod.Namespace]
		if !allowed {
			continue
		}
		active[pod.Spec.NodeName] = true
		if pod.Spec.NodeName != "" && pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed {
			assigned[computeWorkerBinding{pod.Spec.NodeName, uid}]++
		}
	}
	return active, assigned
}

// collectComputeWorkers projects the workers the caller may see and samples their usage within one request deadline.
// It returns the workers and the placement of every Node a visible Pod may sit on.
func (s *PaprikaServer) collectComputeWorkers(
	ctx context.Context, nodes []corev1.Node, namespaces map[string]string,
	active map[string]bool, assigned map[computeWorkerBinding]int,
) ([]*pb.ComputeWorker, map[string]computePlacement, error) {
	namespaceUIDs := make(map[string]bool, len(namespaces))
	for _, uid := range namespaces {
		namespaceUIDs[uid] = true
	}
	placements := make(map[string]computePlacement)
	var workers, nativeWorkers []*pb.ComputeWorker
	var summaries errgroup.Group
	summaries.SetLimit(8)
	statsCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for i := range nodes {
		node := &nodes[i]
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
			assignedPods := safeInt32(assigned[computeWorkerBinding{node.Name, placement.namespaceUID}])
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
		workers = append(workers, item)
	}
	s.readNativeWorkerUsage(statsCtx, nativeWorkers)
	// The samplers report a missing sample as no usage, never as an error.
	if err := summaries.Wait(); err != nil {
		return nil, nil, fmt.Errorf("sample compute workers: %w", err)
	}
	return workers, placements, nil
}

type computePlacement struct {
	runtime, provider, agent string
	namespaceUID             string
	bridged                  bool
}

func nodeComputePlacement(node *corev1.Node) computePlacement {
	provider := node.Labels[computeProviderLabel]
	if placement, bridged := bridgedComputePlacement(node, provider); bridged {
		return placement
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

// bridgedComputePlacement reports the placement of a Node that a compute bridge registered.
func bridgedComputePlacement(node *corev1.Node, provider string) (computePlacement, bool) {
	// Bridge identity is carried on older Nodes by the provider label. Keep
	// the namespace fence even when an operator has not registered its UID.
	switch provider {
	case "agent37", "sail", "boat", "micropod-local":
	default:
		return computePlacement{}, false
	}
	if provider != "micropod-local" && node.Annotations[computeNamespaceUID] == "" &&
		node.Labels[computeRuntimeLabel] != "sandbox" && node.Labels["compute.paprika.io/worker"] == "" {
		return computePlacement{}, false
	}
	runtime := "sandbox"
	if node.Labels[computeRuntimeLabel] == "instance" {
		runtime = "instance"
	}
	agent := node.Labels[computeAgentLabel]
	if provider == "micropod-local" {
		provider, agent = "local", "micropod"
	}
	return computePlacement{runtime: runtime, provider: provider, agent: agent,
		namespaceUID: node.Annotations[computeNamespaceUID], bridged: true}, true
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
		item.Vm = projectComputeVM(node)
	}
	if condition := nodeReadyCondition(node); condition != nil {
		applyNodeReadiness(item, condition, placement.bridged)
	}
	return item
}

// projectComputeVM reads the VM details a compute bridge annotates its Node with.
func projectComputeVM(node *corev1.Node) *pb.ComputeVM {
	vm := &pb.ComputeVM{ScratchEnabled: node.Annotations["compute.paprika.io/scratch"] == "true"}
	if id := node.Annotations["compute.paprika.io/instance"]; safeComputeID.MatchString(id) {
		vm.InstanceId = id
	}
	switch profile := node.Annotations["compute.paprika.io/build-profile"]; profile {
	case "small", "default":
		vm.BuildProfile = profile
	}
	return vm
}

// nodeReadyCondition returns the Node's first Ready condition, or nil.
func nodeReadyCondition(node *corev1.Node) *corev1.NodeCondition {
	for i := range node.Status.Conditions {
		if node.Status.Conditions[i].Type == corev1.NodeReady {
			return &node.Status.Conditions[i]
		}
	}
	return nil
}

// applyNodeReadiness sets a worker's health from its Ready condition. A bridged worker whose heartbeat is missing or
// older than 45 seconds is Unknown even when the condition still reads Ready.
func applyNodeReadiness(item *pb.ComputeWorker, condition *corev1.NodeCondition, bridged bool) {
	switch condition.Status {
	case corev1.ConditionTrue:
		item.Health = "Ready"
	case corev1.ConditionFalse:
		item.Health = "Not ready"
	case corev1.ConditionUnknown:
		item.Health = "Unknown"
	}
	item.Reason = condition.Reason
	item.HeartbeatAt = workloadTimestamp(&condition.LastHeartbeatTime)
	if bridged && item.Health == "Ready" &&
		(condition.LastHeartbeatTime.IsZero() || time.Since(condition.LastHeartbeatTime.Time) > 45*time.Second) {
		item.Health, item.Reason = "Unknown", "HeartbeatExpired"
	}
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
	applyComputePodConditions(out, pod.Status.Conditions)
	projectComputeContainers(out, pod)
	return out
}

// applyComputePodConditions reads readiness, the recorded trace and the scheduling reason from a Pod's conditions.
func applyComputePodConditions(out *pb.ComputePod, conditions []corev1.PodCondition) {
	for i := range conditions {
		condition := &conditions[i]
		// An if chain, not a switch: the trace condition is Paprika's own type, and the remaining Kubernetes
		// condition types carry nothing the inventory shows.
		if condition.Type == corev1.PodReady {
			out.Ready = condition.Status == corev1.ConditionTrue
		} else if condition.Type == computeTrace {
			if computeTraceID.MatchString(condition.Message) && condition.Message != strings.Repeat("0", 32) {
				out.TraceId = condition.Message
			}
		} else if condition.Type == corev1.PodScheduled && out.Reason == "" && condition.Status == corev1.ConditionFalse {
			out.Reason = condition.Reason
		}
	}
}

// projectComputeContainers lists the Pod's containers with their reported status. A container without a status
// reads as not ready, with no ID and no restarts.
func projectComputeContainers(out *pb.ComputePod, pod *corev1.Pod) {
	status := make(map[string]*corev1.ContainerStatus, len(pod.Status.ContainerStatuses))
	for i := range pod.Status.ContainerStatuses {
		status[pod.Status.ContainerStatuses[i].Name] = &pod.Status.ContainerStatuses[i]
	}
	for i := range pod.Spec.Containers {
		c := &pod.Spec.Containers[i]
		entry := &pb.ComputeContainer{Name: c.Name, Image: c.Image}
		if state := status[c.Name]; state != nil {
			entry.ContainerId, entry.Ready, entry.RestartCount = state.ContainerID, state.Ready, state.RestartCount
			if out.Reason == "" && state.State.Waiting != nil {
				out.Reason = state.State.Waiting.Reason
			}
		}
		out.Containers = append(out.Containers, entry)
	}
}

func (s *PaprikaServer) GetComputePod(ctx context.Context, req *connect.Request[pb.GetComputePodRequest]) (*connect.Response[pb.GetComputePodResponse], error) {
	msg := req.Msg
	if err := s.authorizeCompute(ctx, msg.Namespace); err != nil {
		return nil, err
	}
	if !validWorkloadAddress(msg.Namespace, msg.Name) || msg.Uid == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("pod name and UID are required"))
	}
	pod, err := s.getComputePod(ctx, msg)
	if err != nil {
		return nil, err
	}
	placement, err := s.computePodPlacement(ctx, pod)
	if err != nil {
		return nil, err
	}
	out := &pb.GetComputePodResponse{Pod: projectComputePod(pod, placement)}
	s.attachComputePodUsage(ctx, out.Pod, pod.Spec.NodeName, placement)
	if err := s.attachComputePodLogs(ctx, out, pod, placement, msg.LogContainer); err != nil {
		return nil, err
	}
	return connect.NewResponse(out), nil
}

// attachComputePodUsage adds container usage from metrics.k8s.io for a native worker, or from the bridge's summary for
// a bridged one.
func (s *PaprikaServer) attachComputePodUsage(ctx context.Context, out *pb.ComputePod, node string, placement computePlacement) {
	if placement.runtime != "" && !placement.bridged {
		s.nativeComputeUsage(ctx, out)
	} else if placement.bridged {
		if summary := computeStats(ctx, node); summary != nil {
			summary.applyContainerUsage(out)
		}
	}
}

// attachComputePodLogs adds the requested container's log tail, when one was requested. A container outside the Pod
// is refused; logs that cannot be read are reported as unavailable.
func (s *PaprikaServer) attachComputePodLogs(ctx context.Context, out *pb.GetComputePodResponse, pod *corev1.Pod, placement computePlacement, name string) error {
	if name == "" {
		return nil
	}
	if !slices.ContainsFunc(pod.Spec.Containers, func(c corev1.Container) bool { return c.Name == name }) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("container is outside the Pod"))
	}
	out.LogsState = "unavailable"
	if logs, ok := s.computeLogs(ctx, pod, placement, name); ok {
		out.LogTail, out.LogsState = strings.ToValidUTF8(string(logs), "�"), "available"
	}
	return nil
}

// getComputePod reads the requested Pod and checks that it is still the one the caller identified by UID.
func (s *PaprikaServer) getComputePod(ctx context.Context, msg *pb.GetComputePodRequest) (*corev1.Pod, error) {
	var pod corev1.Pod
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: msg.Namespace, Name: msg.Name}, &pod); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("pod not found"))
		}
		return nil, fmt.Errorf("get compute pod: %w", err)
	}
	if string(pod.UID) != msg.Uid {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this Pod was replaced; refresh the inventory"))
	}
	return &pod, nil
}

// computePodPlacement returns the placement of the Node a Pod runs on. A bridged Node registered for another
// namespace gives no placement, so its telemetry never reaches this Pod's caller.
func (s *PaprikaServer) computePodPlacement(ctx context.Context, pod *corev1.Pod) (computePlacement, error) {
	if pod.Spec.NodeName == "" {
		return computePlacement{}, nil
	}
	var node corev1.Node
	if err := s.client.Get(ctx, client.ObjectKey{Name: pod.Spec.NodeName}, &node); err != nil {
		if apierrors.IsNotFound(err) {
			return computePlacement{}, nil
		}
		return computePlacement{}, fmt.Errorf("get compute node: %w", err)
	}
	placement := nodeComputePlacement(&node)
	if !placement.bridged {
		return placement, nil
	}
	var namespace corev1.Namespace
	if err := s.client.Get(ctx, client.ObjectKey{Name: pod.Namespace}, &namespace); err != nil {
		return computePlacement{}, fmt.Errorf("get compute namespace: %w", err)
	}
	if placement.namespaceUID != string(namespace.UID) {
		return computePlacement{}, nil
	}
	return placement, nil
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
	metrics, stamp, ok := s.nativePodMetrics(ctx, pod)
	if !ok {
		return
	}
	items, _, err := unstructured.NestedSlice(metrics.Object, "containers")
	if err != nil {
		return
	}
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _, err := unstructured.NestedString(entry, "name")
		if err != nil {
			continue
		}
		for _, c := range pod.Containers {
			if c.Name == name {
				c.Usage = computeMetricUsage(entry, stamp)
			}
		}
	}
}

// nativePodMetrics reads the Pod's metrics.k8s.io sample with its timestamp. A stale sample, or one taken before this
// Pod was created (so of a Pod it replaced), is not returned.
func (s *PaprikaServer) nativePodMetrics(ctx context.Context, pod *pb.ComputePod) (metrics *unstructured.Unstructured, stamp string, ok bool) {
	if s.dynamicClient == nil {
		return nil, "", false
	}
	gvr := schema.GroupVersionResource{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "pods"}
	metrics, err := s.dynamicClient.Resource(gvr).Namespace(pod.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	if err != nil {
		return nil, "", false
	}
	stamp = computeMetricTimestamp(metrics)
	if stamp == "" {
		return nil, "", false
	}
	// computeMetricTimestamp returns only a stamp that parses.
	sample, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return nil, "", false
	}
	if created, parseErr := time.Parse(time.RFC3339, pod.CreatedAt); parseErr == nil && sample.Before(created) {
		return nil, "", false
	}
	return metrics, stamp, true
}

func computeMetricTimestamp(metrics *unstructured.Unstructured) string {
	stamp, _, err := unstructured.NestedString(metrics.Object, "timestamp")
	if err != nil {
		return ""
	}
	sample, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || time.Since(sample) > time.Minute || time.Until(sample) > 5*time.Second {
		return ""
	}
	return stamp
}

func computeMetricUsage(entry map[string]any, stamp string) *pb.WorkloadUsage {
	usage := &pb.WorkloadUsage{ObservedAt: stamp}
	if q, ok := computeMetricQuantity(entry, "cpu"); ok {
		n := q.MilliValue()
		usage.CpuMillicores = &n
	}
	if q, ok := computeMetricQuantity(entry, "memory"); ok {
		n := q.Value()
		usage.MemoryBytes = &n
	}
	if usage.CpuMillicores == nil && usage.MemoryBytes == nil {
		return nil
	}
	return usage
}

// computeMetricQuantity reads a non-negative usage quantity from a metrics.k8s.io entry.
func computeMetricQuantity(entry map[string]any, name string) (resource.Quantity, bool) {
	raw, _, err := unstructured.NestedString(entry, "usage", name)
	if err != nil {
		return resource.Quantity{}, false
	}
	q, err := resource.ParseQuantity(raw)
	if err != nil || q.Sign() < 0 {
		return resource.Quantity{}, false
	}
	return q, true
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
	defer closeComputeStream(ctx, stream)
	data, err := io.ReadAll(io.LimitReader(stream, computeLogLimit))
	if err != nil {
		return nil, false
	}
	// Kubernetes log requests identify Pods by name. Discard the result if a
	// replacement appeared while the kubelet was reading logs.
	current, err := s.k8sClient.CoreV1().Pods(pod.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	return data, err == nil && current.UID == pod.UID
}

// closeComputeStream closes a log or bridge response body. The data was already read, so a failed close only
// leaks nothing worth reporting to the caller.
func closeComputeStream(ctx context.Context, stream io.Closer) {
	if err := stream.Close(); err != nil {
		log.FromContext(ctx).V(1).Info("could not close a compute telemetry stream", "error", err.Error())
	}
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

func (c *computeSample) computeUsage() *pb.WorkloadUsage {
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
	Pods []computePodSample
}

type computePodSample struct {
	PodRef     struct{ UID, Namespace, Name string }
	Containers []computeSample
}

// applyContainerUsage copies the bridge's container samples for exactly this Pod (namespace, name and UID) onto its
// containers.
func (s *computeSummary) applyContainerUsage(pod *pb.ComputePod) {
	for i := range s.Pods {
		sample := &s.Pods[i]
		if sample.PodRef.UID != pod.Uid || sample.PodRef.Namespace != pod.Namespace || sample.PodRef.Name != pod.Name {
			continue
		}
		for j := range sample.Containers {
			observed := &sample.Containers[j]
			for _, c := range pod.Containers {
				if c.Name == observed.Name {
					c.Usage = observed.computeUsage()
				}
			}
		}
	}
}

func (s *computeSummary) populateVM(vm *pb.ComputeVM) {
	s.populateVMCapacity(vm)
	if t, err := time.Parse(time.RFC3339Nano, s.Node.StartTime); err == nil && time.Until(t) <= 5*time.Second {
		vm.BootedAt = s.Node.StartTime
	}
	s.populateVMProvider(vm)
}

// populateVMCapacity copies the VM's CPU, memory and disk capacity, and the free memory and disk when they lie within
// that capacity.
func (s *computeSummary) populateVMCapacity(vm *pb.ComputeVM) {
	if s.Node.Capacity.CPUCores > 0 && s.Node.Capacity.CPUCores <= 65536 {
		value := s.Node.Capacity.CPUCores * 1000
		vm.CpuCapacityMillicores = &value
	}
	if n := s.Node.Capacity.MemoryBytes; n > 0 {
		vm.MemoryCapacityBytes = &n
		if available := boundedComputeAvailable(s.Node.Memory.Available, n); available != nil {
			vm.MemoryAvailableBytes = available
		}
	}
	if n := s.Node.Disk.CapacityBytes; n > 0 {
		vm.DiskCapacityBytes = &n
		if available := boundedComputeAvailable(s.Node.Disk.AvailableBytes, n); available != nil {
			vm.DiskAvailableBytes = available
		}
	}
}

// boundedComputeAvailable returns available when it is reported and lies from zero through capacity, or nil.
func boundedComputeAvailable(available *int64, capacity int64) *int64 {
	if available == nil || *available < 0 || *available > capacity {
		return nil
	}
	return available
}

// populateVMProvider copies the provider's view of the VM. The state and health are shown only from an observation
// that is not in the future and at most 90 seconds old, and only when they are values the console knows.
func (s *computeSummary) populateVMProvider(vm *pb.ComputeVM) {
	t, err := time.Parse(time.RFC3339Nano, s.ProviderVM.ObservedAt)
	if err != nil || time.Until(t) > 5*time.Second {
		return
	}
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
		// #nosec G704 -- the host is fixed IPv4 loopback, the port is operator configuration parsed as a TCP port, and the
		// path is a fixed route or a validated Pod UID.
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.FormatUint(port, 10)+path, http.NoBody)
		if err != nil {
			return nil, false
		}
		response, err := computeBridgeClient.Do(req) // #nosec G704 -- the loopback request built above; redirects are refused.
		if err != nil {
			return nil, false
		}
		defer closeComputeStream(ctx, response.Body)
		if response.StatusCode != http.StatusOK {
			return nil, false
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
		return data, err == nil && int64(len(data)) <= limit
	}
	return nil, false
}
