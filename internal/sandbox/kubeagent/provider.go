// Package kubeagent reconciles Sandboxes and SandboxRuns against a Kubernetes-backed Paprika agent.
package kubeagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"
	"k8s.io/client-go/util/flowcontrol"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	projectapi "github.com/benebsworth/paprika/api/core/v1alpha1"
	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	agentserver "github.com/benebsworth/paprika/internal/agent/server"
	"github.com/benebsworth/paprika/internal/agentclient"
	"github.com/benebsworth/paprika/internal/sandbox/lifecycle"
	"github.com/benebsworth/paprika/internal/sandbox/placement"
)

const (
	agentAdapter      = placement.Agent
	poolLabel         = "sandboxes.paprika.io/compute-pool"
	agentFinalizer    = "sandboxes.paprika.io/local-agent-pod"
	workloadContainer = "workload"
	instanceLabel     = "sandboxes.paprika.io/local-instance" // Existing agent-managed Pods use this label.
	maxOutput         = 4096
	// Kubelet resolves the BusyBox 1.37 index to the node platform.
	busyboxImage = "docker.io/library/busybox:1.37@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"
)

var errPodOwnership = errors.New("workload Pod ownership does not match")

// Provider submits a bounded workload Pod and observes it through the Kubernetes API.
type Provider struct {
	namespace, project string
	controller         client.Client
	pools              placement.Catalog
	agent              *agentclient.ControllerClient
	config             *rest.Config
	kube               kubernetes.Interface
	applyRetry         *flowcontrol.Backoff
}

// New constructs the reconciler for a dedicated workload namespace and AppProject.
// The caller supplies a client authenticated to the same cluster as the agent.
func New(namespace, project string, catalog placement.Catalog, cl client.Client, cfg *rest.Config, agent *agentclient.ControllerClient) (*Provider, error) {
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes exec client: %w", err)
	}
	return &Provider{namespace: namespace, project: project, pools: catalog, controller: cl, config: cfg, kube: kube, agent: agent, applyRetry: flowcontrol.NewBackOff(time.Second, 30*time.Second)}, nil
}

// ThroughPod authenticates to a Paprika agent via the Kubernetes API server's Pod proxy.
func ThroughPod(cfg *rest.Config, namespace, pod string) (*agentclient.ControllerClient, error) {
	httpClient, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, fmt.Errorf("create agent proxy client: %w", err)
	}
	endpoint := strings.TrimSuffix(cfg.Host, "/") + "/api/v1/namespaces/" + namespace + "/pods/" + pod + ":8083/proxy"
	return agentclient.NewControllerClient(endpoint, httpClient), nil
}

func workloadLabel(box *api.Sandbox) string {
	if len(box.Name) > 63 {
		return podKey(box).Name
	}
	return box.Name
}

func podKey(box *api.Sandbox) client.ObjectKey {
	return client.ObjectKey{Namespace: box.Namespace, Name: "sb-" + string(box.UID)}
}

func (p *Provider) pod(ctx context.Context, box *api.Sandbox) (*corev1.Pod, error) {
	var pod corev1.Pod
	if err := p.controller.Get(ctx, podKey(box), &pod); err != nil {
		return nil, operationError("read workload Pod", client.IgnoreNotFound(err))
	}
	if !metav1.IsControlledBy(&pod, box) || pod.Labels[instanceLabel] != agentAdapter || pod.Labels["app.paprika.io/managed-by"] != "paprika" {
		return &pod, fmt.Errorf("%w: %s", errPodOwnership, pod.Name)
	}
	return &pod, nil
}

func agentRequestSupported(s *api.SandboxSpec) bool {
	return s.Runtime.Image == "busybox:1.37" && lifecycle.CheckCapacity(&s.Runtime) == "" && agentPoliciesSupported(s)
}

func agentPoliciesSupported(s *api.SandboxSpec) bool {
	return s.Network != nil && s.Network.EgressPolicy == "deny" && s.Lifecycle != nil && s.Lifecycle.IdleTTLSeconds == nil &&
		(s.Execution == nil || s.Execution.AgentMode != "required")
}

func (p *Provider) cleanup(ctx context.Context, box *api.Sandbox, pod *corev1.Pod) error {
	if p.applyRetry != nil {
		p.applyRetry.Reset(string(box.UID))
	}
	if !controllerutil.ContainsFinalizer(box, agentFinalizer) {
		return nil
	}
	if pod == nil {
		controllerutil.RemoveFinalizer(box, agentFinalizer)
		return operationError("release agent finalizer", p.controller.Update(ctx, box))
	}
	if box.Status.ProviderRef != nil && !matchesBinding(box, pod) {
		return errors.New("bound Pod UID changed during cleanup")
	}
	if !pod.DeletionTimestamp.IsZero() {
		return nil
	}
	return operationError("delete bound Pod", p.controller.Delete(ctx, pod, client.Preconditions{UID: &pod.UID}))
}

func (p *Provider) handles(box *api.Sandbox) bool {
	ref, pin := box.Status.ProviderRef, box.Status.Placement
	return box.Namespace == p.namespace && string(box.Spec.ProjectRef) == p.project &&
		(ref == nil || ref.Adapter == agentAdapter) && (pin == nil || pin.Adapter == agentAdapter)
}

func (p *Provider) Sandbox(ctx context.Context, box *api.Sandbox) error {
	if !p.handles(box) {
		return nil
	}
	original := box.DeepCopy()
	status := func(phase api.SandboxPhase, reason, msg string) error {
		if phase != api.SandboxReady {
			box.Status.Capabilities = nil
		}
		return lifecycle.WriteSandboxStatus(ctx, p.controller, box, original, phase, reason, msg)
	}
	if sandboxExpired(box, time.Now()) {
		return operationError("expire sandbox", p.controller.Delete(ctx, box, client.Preconditions{UID: &box.UID, ResourceVersion: &box.ResourceVersion}))
	}
	pod, err := p.pod(ctx, box)
	if errors.Is(err, errPodOwnership) {
		return p.ownershipConflict(ctx, box, pod, status)
	}
	if err != nil {
		return err
	}
	if !box.DeletionTimestamp.IsZero() {
		if pod != nil && box.Status.ProviderRef != nil && !matchesBinding(box, pod) {
			return status(api.SandboxDegraded, "InstanceLost", "The Pod at the bound name has a different UID")
		}
		return p.cleanup(ctx, box, pod)
	}
	return p.reconcileSandbox(ctx, box, pod, status)
}

type sandboxStatusWriter func(api.SandboxPhase, string, string) error

func sandboxExpired(box *api.Sandbox, now time.Time) bool {
	if box.Spec.Lifecycle == nil || !box.DeletionTimestamp.IsZero() {
		return false
	}
	expires := metav1.NewTime(box.CreationTimestamp.Add(time.Duration(box.Spec.Lifecycle.MaxLifetimeSeconds) * time.Second))
	box.Status.ExpiresAt = &expires
	return !now.Before(expires.Time)
}

func (p *Provider) ownershipConflict(ctx context.Context, box *api.Sandbox, occupant *corev1.Pod, status sandboxStatusWriter) error {
	// A foreign UID at the immutable Pod name proves the bound Pod is gone.
	// Ownership drift on the original UID still requires an operator to resolve it.
	if !box.DeletionTimestamp.IsZero() && !metav1.IsControlledBy(occupant, box) && !matchesBinding(box, occupant) {
		return p.cleanup(ctx, box, nil)
	}
	return status(api.SandboxDegraded, "PodOwnershipConflict", "The workload Pod no longer matches the sandbox ownership")
}

func (p *Provider) reconcileSandbox(ctx context.Context, box *api.Sandbox, pod *corev1.Pod, status sandboxStatusWriter) error {
	var tenant projectapi.AppProject
	if err := p.controller.Get(ctx, client.ObjectKey{Namespace: box.Namespace, Name: p.project}, &tenant); err != nil {
		if apierrors.IsNotFound(err) {
			return status(api.SandboxPending, "ProjectMissing", "Waiting for the configured AppProject")
		}
		return fmt.Errorf("read AppProject: %w", err)
	}
	if !agentRequestSupported(&box.Spec) {
		return status(api.SandboxFailed, "UnsupportedRequest", "The Kubernetes agent accepts BusyBox 1.37, deny egress, a maximum lifetime, and up to 2 CPU and 1 GiB")
	}
	if box.Status.Placement == nil && box.Status.ProviderRef == nil {
		return p.pinPlacement(box, pod, status)
	}
	if controllerutil.AddFinalizer(box, agentFinalizer) {
		return operationError("add agent finalizer", p.controller.Update(ctx, box))
	}
	return p.observePod(ctx, box, pod, status)
}

// Commit the target before adding a finalizer or sending a Pod to the agent.
// The resourceVersion on the status write fences controllers with different catalogs.
func (p *Provider) pinPlacement(box *api.Sandbox, pod *corev1.Pod, status sandboxStatusWriter) error {
	var pool *placement.Pool
	if pod != nil || controllerutil.ContainsFinalizer(box, agentFinalizer) {
		// Earlier versions submitted unrestricted Pods before recording a binding.
		legacy := placement.Default()
		pool = &legacy.Pools[0]
	} else {
		var err error
		pool, err = p.pools.Select(box.Spec.ProviderSelector)
		if err != nil {
			return status(api.SandboxFailed, "InvalidProviderSelector", "The provider selector is invalid")
		}
		if pool == nil {
			return status(api.SandboxPending, "NoMatchingProvider", "No configured compute pool matches the provider selector")
		}
	}
	box.Status.Placement = &api.SandboxPlacement{Adapter: agentAdapter, Pool: pool.Name, ConfigurationDigest: pool.Target.Digest()}
	return status(api.SandboxProvisioning, "PoolSelected", "Selected compute pool "+pool.Name)
}

func (p *Provider) observePod(ctx context.Context, box *api.Sandbox, pod *corev1.Pod, status sandboxStatusWriter) error {
	if box.Status.ProviderRef != nil && !matchesBinding(box, pod) {
		return status(api.SandboxDegraded, "InstanceLost", "The recorded Pod UID is unavailable")
	}
	podLabels := map[string]string{instanceLabel: agentAdapter, "app.paprika.io/name": workloadLabel(box), "app.paprika.io/managed-by": "paprika"}
	if pinned := box.Status.Placement; pinned != nil {
		podLabels[poolLabel] = pinned.Pool
	}
	if pod != nil {
		podLabels = pod.Labels
	}
	isolated, err := p.isolated(ctx, podLabels)
	if err != nil {
		return err
	}
	if !isolated {
		return status(api.SandboxDegraded, "NetworkPolicyPending", "Waiting for Kubernetes policies that deny workload ingress and egress")
	}
	if pod == nil || agentserver.PodApplyPending(pod) {
		return p.ensurePod(ctx, box, status)
	}
	p.applyRetry.Reset(string(box.UID))
	box.Status.ProviderRef = &api.ProviderReference{Adapter: agentAdapter, ID: string(pod.UID)}
	phase, reason, message := workloadPodState(pod)
	if phase == api.SandboxReady {
		box.Status.Capabilities = []string{"exec"}
	}
	return status(phase, reason, message)
}

func (p *Provider) ensurePod(ctx context.Context, box *api.Sandbox, status sandboxStatusWriter) error {
	pinned := box.Status.Placement
	if pinned == nil {
		// Pre-placement bindings came from the original unrestricted target.
		legacy := placement.Default()
		return p.submitPod(ctx, box, &legacy.Pools[0], status)
	}
	pool := p.pools.Pinned(pinned.Pool, pinned.ConfigurationDigest)
	if pool == nil {
		return status(api.SandboxProvisioning, "PoolUnavailable", "The pinned compute pool or its original scheduling settings are unavailable")
	}
	return p.submitPod(ctx, box, pool, status)
}

func (p *Provider) submitPod(ctx context.Context, box *api.Sandbox, pool *placement.Pool, status sandboxStatusWriter) error {
	if box.Status.Phase != api.SandboxProvisioning {
		return status(api.SandboxProvisioning, "ApplyingPod", "Waiting for the Paprika agent to apply the workload Pod")
	}
	id := string(box.UID)
	if p.applyRetry.IsInBackOffSinceUpdate(id, p.applyRetry.Clock.Now()) {
		return nil
	}
	if err := p.applyPod(ctx, box, pool); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("submit workload Pod: %w", ctx.Err())
		}
		log.FromContext(ctx).Error(err, "Pod submission failed", "sandbox", box.Name)
		p.applyRetry.Next(id, p.applyRetry.Clock.Now())
		return status(api.SandboxProvisioning, "AgentApplyPending", "Waiting to retry workload Pod submission")
	}
	return nil
}

func workloadPodState(pod *corev1.Pod) (phase api.SandboxPhase, reason, message string) {
	if !pod.DeletionTimestamp.IsZero() || pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded {
		return api.SandboxDegraded, "ContainerStopped", "The bound Pod has stopped"
	}
	if pod.Status.Phase == corev1.PodUnknown {
		return api.SandboxDegraded, "PodUnknown", "Kubernetes cannot determine the state of the bound Pod"
	}
	if pod.Spec.NodeName == "" {
		return unassignedPodState(pod)
	}
	if runtimeID(pod) == "" {
		return api.SandboxProvisioning, "ContainerStarting", "Waiting for the kubelet to report a ready Pod and running workload container"
	}
	return api.SandboxReady, "ContainerReady", "The kubelet reports the bound workload container is running"
}

func unassignedPodState(pod *corev1.Pod) (phase api.SandboxPhase, reason, message string) {
	for _, c := range pod.Status.Conditions {
		if c.Type != corev1.PodScheduled || c.Status != corev1.ConditionFalse {
			continue
		}
		switch c.Reason {
		case corev1.PodReasonUnschedulable:
			return api.SandboxProvisioning, "Unschedulable", "The scheduler found no eligible node for the workload Pod"
		case corev1.PodReasonSchedulingGated:
			return api.SandboxProvisioning, "SchedulingGated", "The workload Pod is waiting for its scheduling gates to clear"
		}
	}
	return api.SandboxProvisioning, "AwaitingScheduling", "Waiting for Kubernetes to assign the workload Pod to a node"
}

func (p *Provider) applyPod(ctx context.Context, box *api.Sandbox, pool *placement.Pool) error {
	key := podKey(box)
	owner := metav1.NewControllerRef(box, api.GroupVersion.WithKind("Sandbox"))
	owner.BlockOwnerDeletion = nil
	reqs := corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse(box.Spec.Runtime.CPU.String()),
		corev1.ResourceMemory: resource.MustParse(box.Spec.Runtime.Memory.String()),
	}
	container := corev1.Container{
		Name:            workloadContainer,
		Image:           busyboxImage,
		ImagePullPolicy: corev1.PullIfNotPresent,
		Command:         []string{"/bin/sleep", strconv.FormatInt(int64(box.Spec.Lifecycle.MaxLifetimeSeconds), 10)},
		Resources:       corev1.ResourceRequirements{Requests: reqs, Limits: reqs},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: ptr.To(false),
			ReadOnlyRootFilesystem:   ptr.To(true),
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		},
	}
	pod := corev1.Pod{
		TypeMeta: metav1.TypeMeta{Kind: "Pod", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{
			Name: key.Name, Namespace: key.Namespace,
			Labels:          map[string]string{instanceLabel: agentAdapter, poolLabel: pool.Name},
			OwnerReferences: []metav1.OwnerReference{*owner},
		},
		Spec: corev1.PodSpec{
			AutomountServiceAccountToken:  ptr.To(false),
			NodeSelector:                  pool.Target.NodeSelector,
			EnableServiceLinks:            ptr.To(false),
			RestartPolicy:                 corev1.RestartPolicyNever,
			TerminationGracePeriodSeconds: ptr.To(int64(1)),
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot:   ptr.To(true),
				RunAsUser:      ptr.To(int64(65532)),
				RunAsGroup:     ptr.To(int64(65532)),
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{container},
		},
	}
	if pool.Target.RuntimeClassName != "" {
		pod.Spec.RuntimeClassName = &pool.Target.RuntimeClassName
	}
	raw, err := json.Marshal(&pod)
	if err != nil {
		return fmt.Errorf("encode agent Pod: %w", err)
	}
	applyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	reply, err := p.agent.Apply(applyCtx, &agentserver.ApplyRequest{Namespace: key.Namespace, AppName: workloadLabel(box), Manifests: raw})
	if err != nil {
		return fmt.Errorf("send workload Pod to the agent: %w", err)
	}
	if reply.Applied != 1 || len(reply.Errors) > 0 {
		return fmt.Errorf("agent applied %d Pods: %v", reply.Applied, reply.Errors)
	}
	return nil
}

func matchesBinding(box *api.Sandbox, pod *corev1.Pod) bool {
	ref := box.Status.ProviderRef
	return pod != nil && ref != nil && ref.Adapter == agentAdapter && ref.ID == string(pod.UID)
}

func podReady(pod *corev1.Pod) bool {
	return pod != nil && pod.Spec.NodeName != "" && pod.DeletionTimestamp.IsZero() && pod.Status.Phase == corev1.PodRunning &&
		slices.ContainsFunc(pod.Status.Conditions, func(c corev1.PodCondition) bool { return c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue })
}

func runtimeID(pod *corev1.Pod) string {
	if !podReady(pod) {
		return ""
	}
	for i := range pod.Status.ContainerStatuses {
		c := &pod.Status.ContainerStatuses[i]
		if c.Name == workloadContainer && c.Ready && c.State.Running != nil && c.ImageID != "" {
			return c.ContainerID
		}
	}
	return ""
}

// Only the bounded acceptance commands reach pods/exec. A transport loss or
// interrupted claim has an unknown outcome and may never replay the command.
func (p *Provider) Run(ctx context.Context, run *api.SandboxRun) error {
	if run.Namespace != p.namespace {
		return nil
	}
	switch run.Status.Phase {
	case api.RunSucceeded, api.RunFailed, api.RunUnknown:
		return nil
	case api.RunRunning:
		return p.recoverRun(ctx, run)
	case "", api.RunPending:
		return p.startRun(ctx, run)
	default:
		return fmt.Errorf("unexpected run phase %q", run.Status.Phase)
	}
}

func (p *Provider) recoverRun(ctx context.Context, run *api.SandboxRun) error {
	if run.Status.ExecutionID != p.executionID(run) {
		var box api.Sandbox
		err := p.controller.Get(ctx, client.ObjectKey{Namespace: run.Namespace, Name: string(run.Spec.SandboxRef.Name)}, &box)
		if err != nil {
			return operationError("read interrupted run target", client.IgnoreNotFound(err))
		}
		if !p.handles(&box) || box.Status.ProviderRef == nil || run.Status.SandboxUID != box.UID || run.Status.ExecutionID != lifecycle.ExecutionID(run) {
			return nil
		}
	}
	return p.finishRun(ctx, run, api.RunUnknown, "Interrupted", "The previous dispatch ended without a verified receipt")
}

func (p *Provider) executionID(run *api.SandboxRun) string {
	return agentAdapter + "." + p.project + "." + string(run.UID)
}

func (p *Provider) startRun(ctx context.Context, run *api.SandboxRun) error {
	var box api.Sandbox
	err := p.controller.Get(ctx, client.ObjectKey{Namespace: run.Namespace, Name: string(run.Spec.SandboxRef.Name)}, &box)
	if err != nil {
		return operationError("read run target", client.IgnoreNotFound(err))
	}
	if !p.handles(&box) {
		return nil
	}
	if pin := run.Spec.SandboxRef.UID; pin != "" && pin != box.UID {
		return p.finishRun(ctx, run, api.RunFailed, "UIDMismatch", "The requested Sandbox UID differs")
	}
	if box.Status.ProviderRef == nil || box.Status.Phase != api.SandboxReady || !box.DeletionTimestamp.IsZero() || box.Status.ExpiresAt == nil {
		return nil
	}
	if !agentRunSupported(&run.Spec) {
		return p.finishRun(ctx, run, api.RunFailed, "UnsupportedRequest", "The Kubernetes agent supports a bounded echo, hostname, true or false and one execution attempt")
	}
	return p.dispatch(ctx, run, &box)
}

func agentRunSupported(spec *api.SandboxRunSpec) bool {
	if len(spec.ArtifactPaths) != 0 || (spec.RetryPolicy != nil && spec.RetryPolicy.MaxAttempts != 1) {
		return false
	}
	argv := spec.Command
	switch len(argv) {
	case 1:
		return slices.Contains([]string{"/bin/false", "/bin/true", "/bin/hostname"}, argv[0])
	case 2:
		return argv[0] == "/bin/echo" && len(argv[1]) < maxOutput && !strings.HasPrefix(argv[1], "-")
	default:
		return false
	}
}

func (p *Provider) dispatch(ctx context.Context, run *api.SandboxRun, box *api.Sandbox) error {
	pod, err := p.pod(ctx, box)
	if errors.Is(err, errPodOwnership) {
		return p.finishRun(ctx, run, api.RunFailed, "PodOwnershipConflict", "The bound Pod belongs to a different owner")
	}
	if err != nil {
		return err
	}
	if runtimeID(pod) == "" || !matchesBinding(box, pod) {
		return nil
	}
	var project projectapi.AppProject
	if err = p.controller.Get(ctx, client.ObjectKey{Namespace: box.Namespace, Name: p.project}, &project); err != nil {
		return operationError("check run project", client.IgnoreNotFound(err))
	}
	isolated, err := p.isolated(ctx, pod.Labels)
	if err != nil || !isolated {
		return err
	}
	deadline := minTime(box.Status.ExpiresAt.Time, time.Now().Add(time.Duration(run.Spec.TimeoutSeconds)*time.Second))
	if !time.Now().Before(deadline) {
		return p.finishRun(ctx, run, api.RunFailed, "DeadlineExceeded", "The workload expired before dispatch")
	}
	if err = lifecycle.ClaimRun(ctx, p.controller, run, box, p.executionID(run)); err != nil {
		return fmt.Errorf("claim run %s: %w", run.Name, err)
	}
	return p.collectRun(ctx, run, box, pod, deadline)
}

func (p *Provider) collectRun(ctx context.Context, run *api.SandboxRun, box *api.Sandbox, pod *corev1.Pod, deadline time.Time) error {
	execCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	output, code, execErr := p.exec(execCtx, pod, run.Spec.Command)
	after, err := p.pod(ctx, box)
	if err != nil && !errors.Is(err, errPodOwnership) {
		return err
	}
	if execErr != nil || err != nil || after == nil || after.UID != pod.UID || runtimeID(after) != runtimeID(pod) {
		return p.finishRun(ctx, run, api.RunUnknown, "UnconfirmedExecution", "The exec transport or container identity changed before the outcome was confirmed")
	}
	run.Status.ExitCode = &code
	if code != 0 {
		return p.finishRun(ctx, run, api.RunFailed, "NonZeroExit", fmt.Sprintf("Container exited with code %d", code))
	}
	if output == "" {
		output = "Container exited successfully"
	}
	return p.finishRun(ctx, run, api.RunSucceeded, "Completed", output)
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (p *Provider) exec(ctx context.Context, pod *corev1.Pod, argv []string) (stdout string, exitCode int32, streamErr error) {
	req := p.kube.CoreV1().RESTClient().Post().Namespace(pod.Namespace).Resource("pods").Name(pod.Name).SubResource("exec")
	req.VersionedParams(&corev1.PodExecOptions{Container: workloadContainer, Command: argv, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(p.config, http.MethodPost, req.URL())
	if err != nil {
		return "", 0, fmt.Errorf("open pod exec: %w", err)
	}
	var out bytes.Buffer
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: &out, Stderr: io.Discard})
	if err == nil {
		return out.String(), 0, nil
	}
	var exit utilexec.ExitError
	if errors.As(err, &exit) && exit.Exited() {
		status := exit.ExitStatus()
		if status >= 0 && status <= 255 {
			return out.String(), int32(status), nil
		}
	}
	return "", 0, fmt.Errorf("stream pod exec: %w", err)
}

func operationError(operation string, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return nil
}

func (p *Provider) finishRun(ctx context.Context, run *api.SandboxRun, phase api.SandboxRunPhase, reason, message string) error {
	return operationError("record run "+run.Name, lifecycle.FinishRun(ctx, p.controller, run, phase, reason, message))
}
