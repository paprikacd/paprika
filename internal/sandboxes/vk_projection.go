package sandboxes

import (
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

// ErrVirtualKubeletDisabled indicates the experimental Virtual Kubelet pool-node projection is turned off (#287).
var ErrVirtualKubeletDisabled = errors.New("virtual kubelet sandbox projection is disabled by feature flag")

// ErrPodSubsetUnsupported indicates a Pod requests Kubernetes features outside the restricted sandbox subset (#287).
var ErrPodSubsetUnsupported = errors.New("pod requests Kubernetes features outside restricted sandbox subset")

// VirtualKubeletConfig configures the feature-flagged pool-node prototype (#287).
type VirtualKubeletConfig struct {
	Enabled       bool
	NodeName      string
	ProjectRef    sandboxv1alpha1.LocalResourceName
	EgressPolicy  string
	DefaultCPU    string
	DefaultMemory string
}

// VirtualKubeletProjector projects eligible single-container batch Pods onto Sandbox + SandboxRun (#287).
// It explicitly rejects unsupported Kubernetes Pod primitives and does NOT claim Kubernetes node conformance.
type VirtualKubeletProjector struct {
	cfg VirtualKubeletConfig
}

// NewVirtualKubeletProjector creates a feature-flagged Virtual Kubelet pool-node projector (#287).
func NewVirtualKubeletProjector(cfg *VirtualKubeletConfig) *VirtualKubeletProjector {
	c := VirtualKubeletConfig{}
	if cfg != nil {
		c = *cfg
	}
	if c.NodeName == "" {
		c.NodeName = "paprika-sandbox-pool"
	}
	if c.EgressPolicy == "" {
		c.EgressPolicy = "restricted"
	}
	if c.DefaultCPU == "" {
		c.DefaultCPU = "500m"
	}
	if c.DefaultMemory == "" {
		c.DefaultMemory = "512Mi"
	}
	return &VirtualKubeletProjector{cfg: c}
}

// ValidatePodSubset verifies a Pod stays strictly inside the documented non-conformant sandbox subset (#287).
func ValidatePodSubset(pod *corev1.Pod) []string {
	if pod == nil {
		return []string{"pod is nil"}
	}
	reasons := validatePodHostNamespaces(&pod.Spec)
	reasons = append(reasons, validatePodTopology(pod)...)
	reasons = append(reasons, validatePodVolumes(pod.Spec.Volumes)...)
	for i := range pod.Spec.Containers {
		reasons = append(reasons, validatePodContainer(&pod.Spec.Containers[i])...)
	}
	return reasons
}

func validatePodHostNamespaces(spec *corev1.PodSpec) []string {
	var reasons []string
	if spec.HostNetwork {
		reasons = append(reasons, "hostNetwork is not supported on sandbox pool nodes")
	}
	if spec.HostPID {
		reasons = append(reasons, "hostPID is not supported on sandbox pool nodes")
	}
	if spec.HostIPC {
		reasons = append(reasons, "hostIPC is not supported on sandbox pool nodes")
	}
	return reasons
}

func validatePodTopology(pod *corev1.Pod) []string {
	var reasons []string
	if len(pod.Spec.InitContainers) > 0 {
		reasons = append(reasons, "initContainers are not supported in restricted sandbox Pod subset")
	}
	if len(pod.Spec.EphemeralContainers) > 0 {
		reasons = append(reasons, "ephemeralContainers are not supported in restricted sandbox Pod subset")
	}
	if len(pod.Spec.Containers) != 1 {
		reasons = append(reasons, fmt.Sprintf("exactly 1 container required, got %d", len(pod.Spec.Containers)))
	}
	for _, owner := range pod.OwnerReferences {
		if owner.Kind == "DaemonSet" {
			reasons = append(reasons, "DaemonSet pods cannot be scheduled onto sandbox pool nodes")
		}
	}
	return reasons
}

func validatePodVolumes(volumes []corev1.Volume) []string {
	var reasons []string
	for i := range volumes {
		v := &volumes[i]
		switch {
		case v.PersistentVolumeClaim != nil:
			reasons = append(reasons, fmt.Sprintf("volume %q: PersistentVolumeClaim/CSI is not supported", v.Name))
		case v.CSI != nil:
			reasons = append(reasons, fmt.Sprintf("volume %q: CSI volume is not supported", v.Name))
		case v.HostPath != nil:
			reasons = append(reasons, fmt.Sprintf("volume %q: hostPath is not supported", v.Name))
		}
	}
	return reasons
}

func validatePodContainer(c *corev1.Container) []string {
	reasons := validateContainerSecurity(c.Name, c.SecurityContext)
	if c.LivenessProbe != nil || c.ReadinessProbe != nil || c.StartupProbe != nil {
		reasons = append(reasons, fmt.Sprintf("container %q: kubelet probes are not supported on sandbox pool nodes", c.Name))
	}
	if len(c.Command) == 0 && len(c.Args) == 0 {
		reasons = append(reasons, fmt.Sprintf("container %q: explicit command or args required for SandboxRun", c.Name))
	}
	return reasons
}

func validateContainerSecurity(name string, sc *corev1.SecurityContext) []string {
	if sc == nil {
		return nil
	}
	var reasons []string
	if sc.Privileged != nil && *sc.Privileged {
		reasons = append(reasons, fmt.Sprintf("container %q: privileged securityContext is forbidden", name))
	}
	if sc.Capabilities != nil && len(sc.Capabilities.Add) > 0 {
		reasons = append(reasons, fmt.Sprintf("container %q: adding Linux capabilities is not supported", name))
	}
	return reasons
}

// ProjectPod translates an eligible Pod into a same-namespace Sandbox + SandboxRun pair (#287).
func (p *VirtualKubeletProjector) ProjectPod(pod *corev1.Pod) (*sandboxv1alpha1.Sandbox, *sandboxv1alpha1.SandboxRun, error) {
	if !p.cfg.Enabled {
		return nil, nil, ErrVirtualKubeletDisabled
	}
	if reasons := ValidatePodSubset(pod); len(reasons) > 0 {
		return nil, nil, fmt.Errorf("%w: %s", ErrPodSubsetUnsupported, strings.Join(reasons, "; "))
	}
	c := &pod.Spec.Containers[0]
	cpu := p.cfg.DefaultCPU
	if q, ok := c.Resources.Requests[corev1.ResourceCPU]; ok && q.Sign() > 0 {
		cpu = q.String()
	}
	mem := p.cfg.DefaultMemory
	if q, ok := c.Resources.Requests[corev1.ResourceMemory]; ok && q.Sign() > 0 {
		mem = q.String()
	}
	argv := append([]string(nil), c.Command...)
	argv = append(argv, c.Args...)

	sbName := "vk-" + pod.Name
	runName := sbName + "-run"
	labels := map[string]string{
		"sandboxes.paprika.io/vk-node": p.cfg.NodeName,
		"sandboxes.paprika.io/vk-pod":  pod.Name,
	}

	sbObj := &sandboxv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      sbName,
			Namespace: pod.Namespace,
			Labels:    labels,
		},
		Spec: sandboxv1alpha1.SandboxSpec{
			ProjectRef: p.cfg.ProjectRef,
			Runtime: sandboxv1alpha1.SandboxRuntime{
				Image:  c.Image,
				CPU:    intstr.FromString(cpu),
				Memory: intstr.FromString(mem),
			},
			Lifecycle: &sandboxv1alpha1.SandboxLifecycle{MaxLifetimeSeconds: 3600},
			Network:   &sandboxv1alpha1.SandboxNetwork{EgressPolicy: p.cfg.EgressPolicy},
			Execution: &sandboxv1alpha1.SandboxExecution{AgentMode: "preferred"},
		},
	}
	runObj := &sandboxv1alpha1.SandboxRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:      runName,
			Namespace: pod.Namespace,
			Labels:    labels,
		},
		Spec: sandboxv1alpha1.SandboxRunSpec{
			SandboxRef:     sandboxv1alpha1.SandboxReference{Name: sandboxv1alpha1.LocalResourceName(sbName)},
			Command:        argv,
			TimeoutSeconds: 1800,
		},
	}
	return sbObj, runObj, nil
}

var runPhaseToPodStatus = map[sandboxv1alpha1.SandboxRunPhase]corev1.PodStatus{
	sandboxv1alpha1.RunPending:   {Phase: corev1.PodPending},
	sandboxv1alpha1.RunRunning:   {Phase: corev1.PodRunning, Reason: "SandboxRunning"},
	sandboxv1alpha1.RunSucceeded: {Phase: corev1.PodSucceeded, Reason: "Completed"},
	sandboxv1alpha1.RunFailed:    {Phase: corev1.PodFailed, Reason: "SandboxRunFailed"},
	sandboxv1alpha1.RunUnknown:   {Phase: corev1.PodUnknown, Reason: "OutcomeUnknownReplayBlocked"},
}

// ProjectPodStatus projects Sandbox + SandboxRun lifecycle state onto corev1.PodStatus (#287).
func ProjectPodStatus(sb *sandboxv1alpha1.Sandbox, run *sandboxv1alpha1.SandboxRun) corev1.PodStatus {
	if sb != nil && (sb.Status.Phase == sandboxv1alpha1.SandboxFailed || sb.Status.Phase == sandboxv1alpha1.SandboxTerminating) {
		return corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Sandbox" + string(sb.Status.Phase)}
	}
	if run == nil {
		return corev1.PodStatus{Phase: corev1.PodPending}
	}
	if st, ok := runPhaseToPodStatus[run.Status.Phase]; ok {
		return st
	}
	return corev1.PodStatus{Phase: corev1.PodPending}
}
