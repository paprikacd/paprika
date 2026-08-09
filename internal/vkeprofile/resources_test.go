package vkeprofile

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestProjectPodResources(t *testing.T) {
	t.Parallel()

	always := corev1.ContainerRestartPolicyAlways
	tests := []struct {
		name             string
		pod              corev1.Pod
		wantContainers   []DeclaredContainer
		wantEffective    Quantity
		wantWarningCodes []string
	}{
		{
			name: "regular containers",
			pod: podWith(
				[]corev1.Container{
					container("api", resources("100m", "128Mi", "500m", "256Mi")),
					container("worker", resources("250m", "64Mi", "1", "512Mi")),
				},
				nil,
			),
			wantContainers: []DeclaredContainer{
				declared("api", "regular", quantity(100, 128*mebibyte), quantity(500, 256*mebibyte)),
				declared("worker", "regular", quantity(250, 64*mebibyte), quantity(1000, 512*mebibyte)),
			},
			wantEffective: quantity(350, 192*mebibyte),
		},
		{
			name: "classic init maxima",
			pod: podWith(
				[]corev1.Container{
					container("api", requests("200m", "200Mi")),
					container("worker", requests("100m", "100Mi")),
				},
				[]corev1.Container{
					container("migrate", resources("600m", "50Mi", "1", "1Gi")),
					container("warm-cache", requests("50m", "500Mi")),
				},
			),
			wantContainers: []DeclaredContainer{
				declared("api", "regular", quantity(200, 200*mebibyte), Quantity{}),
				declared("worker", "regular", quantity(100, 100*mebibyte), Quantity{}),
				declared("migrate", "init", quantity(600, 50*mebibyte), quantity(1000, gibibyte)),
				declared("warm-cache", "init", quantity(50, 500*mebibyte), Quantity{}),
			},
			wantEffective: quantity(600, 500*mebibyte),
		},
		{
			name: "restartable init sidecars",
			pod: podWith(
				[]corev1.Container{container("api", requests("200m", "200Mi"))},
				[]corev1.Container{
					initContainer("log-agent", requests("100m", "100Mi"), &always),
					container("migrate", requests("400m", "50Mi")),
					initContainer("proxy", requests("50m", "200Mi"), &always),
				},
			),
			wantContainers: []DeclaredContainer{
				declared("api", "regular", quantity(200, 200*mebibyte), Quantity{}),
				declared("log-agent", "restartable_init", quantity(100, 100*mebibyte), Quantity{}),
				declared("migrate", "init", quantity(400, 50*mebibyte), Quantity{}),
				declared("proxy", "restartable_init", quantity(50, 200*mebibyte), Quantity{}),
			},
			wantEffective: quantity(500, 500*mebibyte),
		},
		{
			name: "pod overhead",
			pod: func() corev1.Pod {
				pod := podWith([]corev1.Container{container("api", requests("100m", "128Mi"))}, nil)
				pod.Spec.Overhead = list("25m", "32Mi")
				return pod
			}(),
			wantContainers: []DeclaredContainer{
				declared("api", "regular", quantity(100, 128*mebibyte), Quantity{}),
			},
			wantEffective: quantity(125, 160*mebibyte),
		},
		{
			name: "pod level resources",
			pod: func() corev1.Pod {
				pod := podWith([]corev1.Container{
					container("api", requests("100m", "128Mi")),
					container("worker", requests("150m", "64Mi")),
				}, nil)
				pod.Spec.Resources = &corev1.ResourceRequirements{
					Requests: list("500m", "512Mi"),
					Limits:   list("1", "1Gi"),
				}
				return pod
			}(),
			wantContainers: []DeclaredContainer{
				declared("api", "regular", quantity(100, 128*mebibyte), Quantity{}),
				declared("worker", "regular", quantity(150, 64*mebibyte), Quantity{}),
			},
			wantEffective: quantity(500, 512*mebibyte),
		},
		{
			name: "missing cpu and memory",
			pod: podWith([]corev1.Container{
				container("cpu-only", corev1.ResourceRequirements{Requests: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("75m"),
				}}),
				container("memory-only", corev1.ResourceRequirements{Requests: corev1.ResourceList{
					corev1.ResourceMemory: resource.MustParse("48Mi"),
				}}),
				container("limits-only", corev1.ResourceRequirements{Limits: list("2", "2Gi")}),
			}, nil),
			wantContainers: []DeclaredContainer{
				declared("cpu-only", "regular", quantityCPU(75), Quantity{}),
				declared("memory-only", "regular", quantityMemory(48*mebibyte), Quantity{}),
				declared("limits-only", "regular", Quantity{}, quantity(2000, 2*gibibyte)),
			},
			wantEffective: quantity(75, 48*mebibyte),
		},
		{
			name: "explicit zero",
			pod: podWith([]corev1.Container{
				container("api", corev1.ResourceRequirements{
					Requests: list("0", "0"),
					Limits:   list("0", "0"),
				}),
			}, nil),
			wantContainers: []DeclaredContainer{
				declared("api", "regular", quantity(0, 0), quantity(0, 0)),
			},
			wantEffective: quantity(0, 0),
		},
		{
			name: "status allocated resources do not replace desired spec",
			pod: func() corev1.Pod {
				pod := podWith([]corev1.Container{container("api", requests("100m", "128Mi"))}, nil)
				pod.Spec.Resources = &corev1.ResourceRequirements{Requests: list("300m", "300Mi")}
				pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
					Name:               "api",
					AllocatedResources: list("900m", "900Mi"),
				}}
				pod.Status.Resources = &corev1.ResourceRequirements{Requests: list("700m", "700Mi")}
				pod.Status.AllocatedResources = list("800m", "800Mi")
				return pod
			}(),
			wantContainers: []DeclaredContainer{
				declared("api", "regular", quantity(100, 128*mebibyte), Quantity{}),
			},
			wantEffective: quantity(300, 300*mebibyte),
		},
		{
			name: "ephemeral containers are warned and excluded",
			pod: func() corev1.Pod {
				pod := podWith([]corev1.Container{container("api", requests("100m", "128Mi"))}, nil)
				pod.Spec.EphemeralContainers = []corev1.EphemeralContainer{{
					EphemeralContainerCommon: corev1.EphemeralContainerCommon{
						Name:      "debugger",
						Resources: resources("4", "8Gi", "8", "16Gi"),
					},
				}}
				return pod
			}(),
			wantContainers: []DeclaredContainer{
				declared("api", "regular", quantity(100, 128*mebibyte), Quantity{}),
			},
			wantEffective:    quantity(100, 128*mebibyte),
			wantWarningCodes: []string{"ephemeral_containers_excluded"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gotContainers, gotEffective, gotWarnings := ProjectPodResources(tt.pod)

			require.Equal(t, tt.wantContainers, gotContainers)
			require.Equal(t, tt.wantEffective, gotEffective)
			require.Equal(t, tt.wantWarningCodes, gotWarnings)
		})
	}
}

const (
	mebibyte int64 = 1024 * 1024
	gibibyte int64 = 1024 * mebibyte
)

func podWith(containers, initContainers []corev1.Container) corev1.Pod {
	return corev1.Pod{Spec: corev1.PodSpec{Containers: containers, InitContainers: initContainers}}
}

func container(name string, resourceRequirements corev1.ResourceRequirements) corev1.Container {
	return corev1.Container{Name: name, Resources: resourceRequirements}
}

func initContainer(name string, resourceRequirements corev1.ResourceRequirements, restartPolicy *corev1.ContainerRestartPolicy) corev1.Container {
	result := container(name, resourceRequirements)
	result.RestartPolicy = restartPolicy
	return result
}

func resources(requestCPU, requestMemory, limitCPU, limitMemory string) corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: list(requestCPU, requestMemory),
		Limits:   list(limitCPU, limitMemory),
	}
}

func requests(cpu, memory string) corev1.ResourceRequirements {
	return corev1.ResourceRequirements{Requests: list(cpu, memory)}
}

func list(cpu, memory string) corev1.ResourceList {
	return corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse(cpu),
		corev1.ResourceMemory: resource.MustParse(memory),
	}
}

func declared(name, containerType string, request, limit Quantity) DeclaredContainer {
	return DeclaredContainer{Name: name, Type: containerType, Requests: request, Limits: limit}
}

func quantity(cpu, memory int64) Quantity {
	return Quantity{MilliCPU: pointer(cpu), MemoryBytes: pointer(memory)}
}

func quantityCPU(cpu int64) Quantity {
	return Quantity{MilliCPU: pointer(cpu)}
}

func quantityMemory(memory int64) Quantity {
	return Quantity{MemoryBytes: pointer(memory)}
}

func pointer(value int64) *int64 {
	return &value
}
