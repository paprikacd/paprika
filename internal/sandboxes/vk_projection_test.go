package sandboxes

import (
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

func TestVirtualKubeletProjectorGateSubsetAndStatusProjection(t *testing.T) {
	eligiblePod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "batch-eval", Namespace: "alpha-ns"},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{
				Name:    "runner",
				Image:   "alpine:3.20",
				Command: []string{"/bin/sh", "-c", "echo ok"},
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("750m"),
						corev1.ResourceMemory: resource.MustParse("1Gi"),
					},
				},
			}},
		},
	}

	// Feature gate disabled -> fail closed.
	disabled := NewVirtualKubeletProjector(&VirtualKubeletConfig{Enabled: false, ProjectRef: "team-alpha"})
	if _, _, err := disabled.ProjectPod(eligiblePod); !errors.Is(err, ErrVirtualKubeletDisabled) {
		t.Fatalf("expected ErrVirtualKubeletDisabled, got %v", err)
	}

	// Enabled -> projects eligible single-container Pod into Sandbox + SandboxRun.
	proj := NewVirtualKubeletProjector(&VirtualKubeletConfig{
		Enabled:      true,
		NodeName:     "vk-pool-1",
		ProjectRef:   "team-alpha",
		EgressPolicy: "deny",
	})
	sbObj, runObj, err := proj.ProjectPod(eligiblePod)
	if err != nil {
		t.Fatalf("project eligible pod: %v", err)
	}
	if sbObj.Spec.Runtime.CPU.String() != "750m" || sbObj.Spec.Runtime.Memory.String() != "1Gi" {
		t.Fatalf("unexpected projected resources: %+v", sbObj.Spec.Runtime)
	}
	if runObj.Spec.SandboxRef.Name != sandboxv1alpha1.LocalResourceName(sbObj.Name) {
		t.Fatalf("run does not reference projected sandbox: %+v", runObj.Spec.SandboxRef)
	}

	// Unsupported Kubernetes primitives rejected explicitly with clear reasons.
	priv := true
	badPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "unsupported-pod",
			Namespace:       "alpha-ns",
			OwnerReferences: []metav1.OwnerReference{{Kind: "DaemonSet", Name: "ds"}},
		},
		Spec: corev1.PodSpec{
			HostNetwork:    true,
			HostPID:        true,
			InitContainers: []corev1.Container{{Name: "init", Image: "alpine:3.20"}},
			Volumes: []corev1.Volume{{
				Name:         "data",
				VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "pvc-1"}},
			}},
			Containers: []corev1.Container{{
				Name:            "app",
				Image:           "alpine:3.20",
				SecurityContext: &corev1.SecurityContext{Privileged: &priv},
				LivenessProbe:   &corev1.Probe{},
			}},
		},
	}
	_, _, err = proj.ProjectPod(badPod)
	if !errors.Is(err, ErrPodSubsetUnsupported) {
		t.Fatalf("expected ErrPodSubsetUnsupported, got %v", err)
	}
	for _, want := range []string{"hostNetwork", "hostPID", "initContainers", "DaemonSet", "PersistentVolumeClaim", "privileged", "probes"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected rejection to mention %q, got %q", want, err.Error())
		}
	}

	// Status projection covers Running, Succeeded, and Unknown.
	runObj.Status.Phase = sandboxv1alpha1.RunRunning
	if st := ProjectPodStatus(sbObj, runObj); st.Phase != corev1.PodRunning {
		t.Fatalf("expected PodRunning, got %+v", st)
	}
	runObj.Status.Phase = sandboxv1alpha1.RunSucceeded
	if st := ProjectPodStatus(sbObj, runObj); st.Phase != corev1.PodSucceeded {
		t.Fatalf("expected PodSucceeded, got %+v", st)
	}
	runObj.Status.Phase = sandboxv1alpha1.RunUnknown
	if st := ProjectPodStatus(sbObj, runObj); st.Phase != corev1.PodUnknown {
		t.Fatalf("expected PodUnknown, got %+v", st)
	}
}
