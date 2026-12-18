package vkeprofile

import (
	corev1 "k8s.io/api/core/v1"
	resourcehelper "k8s.io/component-helpers/resource"
)

const warningEphemeralContainersExcluded = "ephemeral_containers_excluded"

// ProjectPodResources returns the declared container resources and the effective
// scheduler request for a desired Pod spec. Runtime allocations are deliberately
// ignored so the result remains suitable for forecasting future replicas.
//
//nolint:gocritic // The public projection contract intentionally accepts a Pod value.
func ProjectPodResources(pod corev1.Pod) ([]DeclaredContainer, Quantity, []string) {
	containers := make([]DeclaredContainer, 0, len(pod.Spec.Containers)+len(pod.Spec.InitContainers))
	for index := range pod.Spec.Containers {
		containers = append(containers, projectDeclaredContainer(&pod.Spec.Containers[index], "regular"))
	}
	for index := range pod.Spec.InitContainers {
		container := &pod.Spec.InitContainers[index]
		containerType := "init"
		if container.RestartPolicy != nil && *container.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			containerType = "restartable_init"
		}
		containers = append(containers, projectDeclaredContainer(container, containerType))
	}

	warnings := []string(nil)
	if len(pod.Spec.EphemeralContainers) > 0 {
		warnings = append(warnings, warningEphemeralContainersExcluded)
	}

	effective := resourcehelper.PodRequests(&pod, resourcehelper.PodResourcesOptions{
		UseStatusResources: false,
		InPlacePodLevelResourcesVerticalScalingEnabled: false,
		ExcludeOverhead:                          false,
		SkipPodLevelResources:                    false,
		SkipContainerLevelResources:              false,
		UseDRANodeAllocatableResourceClaimStatus: false,
	})
	return containers, projectQuantity(effective), warnings
}

func projectDeclaredContainer(container *corev1.Container, containerType string) DeclaredContainer {
	return DeclaredContainer{
		Name:     container.Name,
		Type:     containerType,
		Requests: projectQuantity(container.Resources.Requests),
		Limits:   projectQuantity(container.Resources.Limits),
	}
}

func projectQuantity(resources corev1.ResourceList) Quantity {
	var result Quantity
	if cpu, ok := resources[corev1.ResourceCPU]; ok {
		milliCPU := cpu.MilliValue()
		result.MilliCPU = &milliCPU
	}
	if memory, ok := resources[corev1.ResourceMemory]; ok {
		memoryBytes := memory.Value()
		result.MemoryBytes = &memoryBytes
	}
	return result
}
