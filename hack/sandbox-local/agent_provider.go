package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	projectapi "github.com/benebsworth/paprika/api/core/v1alpha1"
	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	agentserver "github.com/benebsworth/paprika/internal/agent/server"
	"github.com/benebsworth/paprika/internal/agentclient"
)

const (
	agentAdapter      = "paprika-agent"
	agentFinalizer    = "sandboxes.paprika.io/local-agent-pod"
	workloadContainer = "workload"
)

// This bounded Kind test provider sends Pod manifests to the production agent.
// It never connects to the user's current cluster or starts a host command.
type agentProvider struct {
	controller client.Client
	agent      *agentclient.ControllerClient
	config     *rest.Config
	kube       kubernetes.Interface
}

func startAgentProvider(ctx context.Context, c *cluster, o options, controller client.Client) (*agentProvider, error) {
	if _, err := command(ctx, "kind", "load", "image-archive", o.agentArchive, "--name", filepath.Base(c.dir)); err != nil {
		return nil, fmt.Errorf("load the local Paprika agent image: %w", err)
	}
	if _, err := command(ctx, "kind", "load", "docker-image", "busybox:1.37", "--name", filepath.Base(c.dir)); err != nil {
		return nil, fmt.Errorf("load local BusyBox image: %w", err)
	}
	if _, err := c.kube(ctx, "apply", "-f", filepath.Join(o.root, "hack", "sandbox-local", "agent-fixture.yaml")); err != nil {
		return nil, err
	}
	if _, err := c.kube(ctx, "-n", "paprika-agent-system", "wait", "--for=condition=Ready", "pod/paprika-agent", "--timeout=90s"); err != nil {
		logs, _ := c.kube(ctx, "-n", "paprika-agent-system", "logs", "paprika-agent")
		return nil, fmt.Errorf("start in-cluster agent: %w (%s)", err, logs)
	}
	cfg := rest.CopyConfig(c.cfg)
	cfg.Impersonate = rest.ImpersonationConfig{UserName: controllerUser, Groups: []string{"system:authenticated"}}
	httpClient, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, fmt.Errorf("create agent proxy transport: %w", err)
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create workload exec client: %w", err)
	}
	endpoint := strings.TrimSuffix(cfg.Host, "/") + "/api/v1/namespaces/paprika-agent-system/pods/paprika-agent:8083/proxy"
	return &agentProvider{controller: controller, agent: agentclient.NewControllerClient(endpoint, httpClient), config: cfg, kube: kube}, nil
}

func (p *agentProvider) step(ctx context.Context) error {
	return stepWorkloads(ctx, p.controller, p.sandbox, p.run)
}

func podKey(box *api.Sandbox) client.ObjectKey {
	return client.ObjectKey{Namespace: box.Namespace, Name: "sb-" + string(box.UID)}
}

func (p *agentProvider) pod(ctx context.Context, box *api.Sandbox) (*corev1.Pod, error) {
	var pod corev1.Pod
	if err := p.controller.Get(ctx, podKey(box), &pod); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	if !metav1.IsControlledBy(&pod, box) || pod.Labels[instanceLabel] != agentAdapter || pod.Labels["app.paprika.io/managed-by"] != "paprika" {
		return nil, fmt.Errorf("pod %s ownership does not match sandbox %s", pod.Name, box.UID)
	}
	return &pod, nil
}

func agentRequestSupported(s *api.SandboxSpec) bool {
	selector, err := metav1.LabelSelectorAsSelector(s.ProviderSelector)
	return err == nil && (s.ProviderSelector == nil || selector.Matches(labels.Set{"provider": agentAdapter})) &&
		s.Runtime.Image == "busybox:1.37" && checkCapacity(&s.Runtime) == "" && s.Network != nil && s.Network.EgressPolicy == "deny" &&
		s.Lifecycle != nil && s.Lifecycle.IdleTTLSeconds == nil && (s.Execution == nil || s.Execution.AgentMode != "required")
}

func (p *agentProvider) sandbox(ctx context.Context, box *api.Sandbox) error {
	pod, err := p.pod(ctx, box)
	if err != nil {
		return err
	}
	if !box.DeletionTimestamp.IsZero() {
		if !controllerutil.ContainsFinalizer(box, agentFinalizer) {
			return nil
		}
		if pod != nil {
			if ref := box.Status.ProviderRef; ref != nil && ref.ID != string(pod.UID) {
				return fmt.Errorf("bound Pod UID changed during cleanup")
			}
			if !pod.DeletionTimestamp.IsZero() {
				return nil
			}
			return p.controller.Delete(ctx, pod, client.Preconditions{UID: &pod.UID})
		}
		controllerutil.RemoveFinalizer(box, agentFinalizer)
		return p.controller.Update(ctx, box)
	}
	original := box.DeepCopy()
	status := func(phase api.SandboxPhase, reason, msg string) error {
		return writeSandboxStatus(ctx, p.controller, box, original, phase, reason, msg)
	}
	if box.Spec.Lifecycle != nil {
		expires := metav1.NewTime(box.CreationTimestamp.Add(time.Duration(box.Spec.Lifecycle.MaxLifetimeSeconds) * time.Second))
		box.Status.ExpiresAt = &expires
		if !time.Now().Before(expires.Time) {
			return p.controller.Delete(ctx, box, client.Preconditions{UID: &box.UID})
		}
	}
	if box.Spec.ProjectRef != project {
		return status(api.SandboxFailed, "ProjectDenied", "The Kind lab serves research-team")
	}
	var tenant projectapi.AppProject
	if err := p.controller.Get(ctx, client.ObjectKey{Namespace: box.Namespace, Name: project}, &tenant); err != nil {
		if apierrors.IsNotFound(err) {
			return status(api.SandboxPending, "ProjectMissing", "Waiting for the lab AppProject")
		}
		return err
	}
	if !agentRequestSupported(&box.Spec) {
		return status(api.SandboxFailed, "UnsupportedRequest", "The agent lab accepts BusyBox 1.37, deny egress, a maximum lifetime, and up to 2 CPU and 1 GiB")
	}
	if controllerutil.AddFinalizer(box, agentFinalizer) {
		return p.controller.Update(ctx, box)
	}
	if ref := box.Status.ProviderRef; ref != nil && (pod == nil || ref.Adapter != agentAdapter || ref.ID != string(pod.UID)) {
		return status(api.SandboxDegraded, "InstanceLost", "The recorded Pod UID is unavailable")
	}
	if pod == nil {
		if box.Status.Phase != api.SandboxProvisioning {
			return status(api.SandboxProvisioning, "ApplyingPod", "Waiting for the Paprika agent to apply the workload Pod")
		}
		return p.applyPod(ctx, box)
	}
	box.Status.ProviderRef = &api.ProviderReference{Adapter: agentAdapter, ID: string(pod.UID)}
	if !pod.DeletionTimestamp.IsZero() || pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded {
		return status(api.SandboxDegraded, "ContainerStopped", "The bound Pod has stopped")
	}
	if runtimeID(pod) == "" {
		return status(api.SandboxProvisioning, "ContainerStarting", "Waiting for the kubelet to report a running container and image ID")
	}
	box.Status.Capabilities = []string{"exec"}
	return status(api.SandboxReady, "ContainerReady", "The kubelet reports the bound workload container is running")
}

func (p *agentProvider) applyPod(ctx context.Context, box *api.Sandbox) error {
	key := podKey(box)
	owner := metav1.NewControllerRef(box, api.GroupVersion.WithKind("Sandbox"))
	owner.BlockOwnerDeletion = nil
	reqs := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(box.Spec.Runtime.CPU.String()), corev1.ResourceMemory: resource.MustParse(box.Spec.Runtime.Memory.String())}
	pod := corev1.Pod{
		TypeMeta:   metav1.TypeMeta{Kind: "Pod", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Labels: map[string]string{instanceLabel: agentAdapter}, OwnerReferences: []metav1.OwnerReference{*owner}},
		Spec: corev1.PodSpec{
			AutomountServiceAccountToken: ptr.To(false), EnableServiceLinks: ptr.To(false), RestartPolicy: corev1.RestartPolicyNever, TerminationGracePeriodSeconds: ptr.To(int64(1)),
			SecurityContext: &corev1.PodSecurityContext{RunAsNonRoot: ptr.To(true), RunAsUser: ptr.To(int64(65532)), RunAsGroup: ptr.To(int64(65532)), SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}},
			Containers: []corev1.Container{{Name: workloadContainer, Image: box.Spec.Runtime.Image, ImagePullPolicy: corev1.PullIfNotPresent,
				Command:         []string{"/bin/sleep", strconv.FormatInt(int64(box.Spec.Lifecycle.MaxLifetimeSeconds), 10)},
				Resources:       corev1.ResourceRequirements{Requests: reqs, Limits: reqs},
				SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: ptr.To(false), ReadOnlyRootFilesystem: ptr.To(true), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}},
			}},
		},
	}
	raw, err := json.Marshal(&pod)
	if err != nil {
		return fmt.Errorf("encode agent Pod: %w", err)
	}
	reply, err := p.agent.Apply(ctx, &agentserver.ApplyRequest{Namespace: key.Namespace, AppName: box.Name, Manifests: raw})
	if err != nil {
		return err
	}
	if reply.Applied != 1 || len(reply.Errors) > 0 {
		return fmt.Errorf("agent applied %d Pods: %v", reply.Applied, reply.Errors)
	}
	return nil
}

func runtimeID(pod *corev1.Pod) string {
	if pod == nil || pod.Status.Phase != corev1.PodRunning {
		return ""
	}
	for _, c := range pod.Status.ContainerStatuses {
		if c.Name == workloadContainer && c.Ready && c.State.Running != nil && c.ImageID != "" {
			return c.ContainerID
		}
	}
	return ""
}

// Only the bounded acceptance commands reach pods/exec. A transport loss or
// interrupted claim has an unknown outcome and may never replay the command.
func (p *agentProvider) run(ctx context.Context, run *api.SandboxRun) error {
	switch run.Status.Phase {
	case api.RunSucceeded, api.RunFailed, api.RunUnknown:
		return nil
	case api.RunRunning:
		return finishRun(ctx, p.controller, run, api.RunUnknown, "Interrupted", "The previous dispatch ended without a verified receipt")
	}
	var box api.Sandbox
	err := p.controller.Get(ctx, client.ObjectKey{Namespace: run.Namespace, Name: string(run.Spec.SandboxRef.Name)}, &box)
	if err != nil {
		return client.IgnoreNotFound(err)
	}
	if pin := run.Spec.SandboxRef.UID; pin != "" && pin != box.UID {
		return finishRun(ctx, p.controller, run, api.RunFailed, "UIDMismatch", "The requested Sandbox UID differs")
	}
	if box.Status.Phase != api.SandboxReady || !box.DeletionTimestamp.IsZero() || box.Status.ExpiresAt == nil {
		return nil
	}
	argv := run.Spec.Command
	allowed := len(argv) == 1 && (argv[0] == "/bin/false" || argv[0] == "/bin/true" || argv[0] == "/bin/hostname") ||
		len(argv) == 2 && argv[0] == "/bin/echo" && len(argv[1]) < maxOutput && !strings.HasPrefix(argv[1], "-")
	if !allowed || len(run.Spec.ArtifactPaths) != 0 || (run.Spec.RetryPolicy != nil && run.Spec.RetryPolicy.MaxAttempts != 1) {
		return finishRun(ctx, p.controller, run, api.RunFailed, "UnsupportedRequest", "This lab supports a bounded echo, hostname, true or false and one execution attempt")
	}
	pod, err := p.pod(ctx, &box)
	if err != nil {
		return err
	}
	id := runtimeID(pod)
	if id == "" || box.Status.ProviderRef == nil || box.Status.ProviderRef.ID != string(pod.UID) {
		return nil
	}
	deadline := minTime(box.Status.ExpiresAt.Time, time.Now().Add(time.Duration(run.Spec.TimeoutSeconds)*time.Second))
	if !time.Now().Before(deadline) {
		return finishRun(ctx, p.controller, run, api.RunFailed, "DeadlineExceeded", "The workload expired before dispatch")
	}
	if err := claimRun(ctx, p.controller, run, &box); err != nil {
		return err
	}
	execCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	output, code, execErr := p.exec(execCtx, pod, argv)
	after, err := p.pod(ctx, &box)
	if err != nil {
		return err
	}
	if execErr != nil || after == nil || after.UID != pod.UID || runtimeID(after) != id {
		return finishRun(ctx, p.controller, run, api.RunUnknown, "UnconfirmedExecution", "The exec transport or container identity changed before the outcome was confirmed")
	}
	run.Status.ExitCode = &code
	if code != 0 {
		return finishRun(ctx, p.controller, run, api.RunFailed, "NonZeroExit", fmt.Sprintf("Container exited with code %d", code))
	}
	if output == "" {
		output = "Container exited successfully"
	}
	return finishRun(ctx, p.controller, run, api.RunSucceeded, "Completed", output)
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (p *agentProvider) exec(ctx context.Context, pod *corev1.Pod, argv []string) (string, int32, error) {
	req := p.kube.CoreV1().RESTClient().Post().Namespace(pod.Namespace).Resource("pods").Name(pod.Name).SubResource("exec")
	req.VersionedParams(&corev1.PodExecOptions{Container: workloadContainer, Command: argv, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(p.config, http.MethodPost, req.URL())
	if err != nil {
		return "", 0, fmt.Errorf("open pod exec: %w", err)
	}
	var out, stderr bytes.Buffer
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: &out, Stderr: &stderr})
	if err == nil {
		return out.String(), 0, nil
	}
	var exit utilexec.ExitError
	if errors.As(err, &exit) && exit.Exited() && exit.ExitStatus() >= 0 && exit.ExitStatus() <= 255 {
		return out.String(), int32(exit.ExitStatus()), nil
	}
	return "", 0, fmt.Errorf("stream pod exec: %w", err)
}
