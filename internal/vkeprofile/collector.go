package vkeprofile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	"k8s.io/utils/clock"
)

const (
	warningContainerMetricsMissing       = "container_metrics_missing"
	warningContainerMetricsUnmatched     = "container_metrics_unmatched"
	warningPodMetricsMissing             = "pod_metrics_missing"
	warningPodMetricsUnmatched           = "pod_metrics_unmatched"
	warningOwnerResolutionMixedTemplates = "owner_resolution_mixed_templates"
	nodePoolLabel                        = "vke.vultr.com/node-pool"
	hostnameLabel                        = "kubernetes.io/hostname"
)

type ControllerInventory struct {
	Controllers  []ControllerObservation
	PodWorkloads map[types.NamespacedName]WorkloadRef
	WarningCodes []string
}

// ProjectControllerInventory creates the desired-state workload inventory and
// the exact Pod-to-workload join used for runtime observations.
//
//nolint:cyclop,funlen // The branches deliberately mirror the seven Kubernetes controller kinds.
func ProjectControllerInventory(
	pods []corev1.Pod,
	deployments []appsv1.Deployment,
	statefulSets []appsv1.StatefulSet,
	daemonSets []appsv1.DaemonSet,
	replicaSets []appsv1.ReplicaSet,
	jobs []batchv1.Job,
	cronJobs []batchv1.CronJob,
) ControllerInventory {
	ownerIndex, warnings := NewOwnerIndex(deployments, replicaSets, cronJobs, jobs)
	result := ControllerInventory{
		Controllers:  make([]ControllerObservation, 0, len(deployments)+len(statefulSets)+len(daemonSets)+len(replicaSets)+len(jobs)+len(cronJobs)+len(pods)),
		PodWorkloads: make(map[types.NamespacedName]WorkloadRef, len(pods)),
		WarningCodes: warnings,
	}

	for index := range deployments {
		object := &deployments[index]
		result.Controllers = append(result.Controllers, observationFromTemplate(
			workloadRef(object.Namespace, "Deployment", object.Name), replicasOrOne(object.Spec.Replicas), object.Status.ReadyReplicas, &object.Spec.Template, false,
		))
	}
	for index := range statefulSets {
		object := &statefulSets[index]
		result.Controllers = append(result.Controllers, observationFromTemplate(
			workloadRef(object.Namespace, "StatefulSet", object.Name), replicasOrOne(object.Spec.Replicas), object.Status.ReadyReplicas, &object.Spec.Template, false,
		))
	}
	for index := range daemonSets {
		object := &daemonSets[index]
		result.Controllers = append(result.Controllers, observationFromTemplate(
			workloadRef(object.Namespace, "DaemonSet", object.Name), object.Status.DesiredNumberScheduled, object.Status.NumberReady, &object.Spec.Template, false,
		))
	}
	for index := range replicaSets {
		object := &replicaSets[index]
		if exactTopLevelOwner(object.OwnerReferences, "Deployment", object.Namespace, ownerIndex.Deployments) {
			continue
		}
		result.Controllers = append(result.Controllers, observationFromTemplate(
			workloadRef(object.Namespace, "ReplicaSet", object.Name), replicasOrOne(object.Spec.Replicas), object.Status.ReadyReplicas, &object.Spec.Template, false,
		))
	}
	for index := range jobs {
		object := &jobs[index]
		if exactTopLevelOwner(object.OwnerReferences, "CronJob", object.Namespace, ownerIndex.CronJobs) {
			continue
		}
		template := corev1.PodTemplateSpec{Spec: *object.Spec.Template.Spec.DeepCopy()}
		result.Controllers = append(result.Controllers, observationFromTemplate(
			workloadRef(object.Namespace, "Job", object.Name), replicasOrOne(object.Spec.Parallelism), object.Status.Active, &template, true,
		))
	}
	for index := range cronJobs {
		object := &cronJobs[index]
		template := corev1.PodTemplateSpec{Spec: *object.Spec.JobTemplate.Spec.Template.Spec.DeepCopy()}
		result.Controllers = append(result.Controllers, observationFromTemplate(
			workloadRef(object.Namespace, "CronJob", object.Name), 0, 0, &template, true,
		))
	}

	type unknownProjection struct {
		position int
		digests  map[string]struct{}
	}
	unknown := make(map[WorkloadRef]*unknownProjection)
	for podIndex := range pods {
		pod := &pods[podIndex]
		workload, podWarnings := ownerIndex.Resolve(*pod)
		result.WarningCodes = append(result.WarningCodes, podWarnings...)
		key := types.NamespacedName{Namespace: pod.Namespace, Name: pod.Name}
		result.PodWorkloads[key] = workload
		if len(controllerOwners(pod.OwnerReferences)) == 0 {
			ready := int32(0)
			if podReady(pod) {
				ready = 1
			}
			template := sanitizedPodTemplate(pod)
			result.Controllers = append(result.Controllers, observationFromTemplate(workload, 1, ready, &template, false))
			continue
		}
		if isKnownInventoryKind(workload.ControllerKind) {
			continue
		}

		projection, found := unknown[workload]
		if !found {
			ready := int32(0)
			if podReady(pod) {
				ready = 1
			}
			template := sanitizedPodTemplate(pod)
			result.Controllers = append(result.Controllers, observationFromTemplate(workload, 1, ready, &template, false))
			projection = &unknownProjection{position: len(result.Controllers) - 1, digests: map[string]struct{}{}}
			unknown[workload] = projection
			result.WarningCodes = append(result.WarningCodes, warningOwnerResolutionIncomplete)
		} else {
			result.Controllers[projection.position].Desired++
			if podReady(pod) {
				result.Controllers[projection.position].Ready++
			}
		}
		projection.digests[templateDigest(&pod.Spec)] = struct{}{}
	}
	for _, projection := range unknown {
		if len(projection.digests) > 1 {
			result.Controllers[projection.position].TemplateDigest = ""
			result.WarningCodes = append(result.WarningCodes, warningOwnerResolutionMixedTemplates)
		}
	}

	sort.Slice(result.Controllers, func(left, right int) bool {
		return workloadRefLess(result.Controllers[left].Workload, result.Controllers[right].Workload)
	})
	result.WarningCodes = sortedUnique(result.WarningCodes)
	return result
}

func exactTopLevelOwner(references []metav1.OwnerReference, kind, namespace string, objects map[types.NamespacedName]types.UID) bool {
	owners := controllerOwners(references)
	if len(owners) != 1 || owners[0].Kind != kind || !validOwnerReference(&owners[0]) {
		return false
	}
	uid, found := objects[types.NamespacedName{Namespace: namespace, Name: owners[0].Name}]
	return found && owners[0].UID != "" && uid == owners[0].UID
}

func isKnownInventoryKind(kind string) bool {
	switch kind {
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob", "Pod":
		return true
	default:
		return false
	}
}

func replicasOrOne(replicas *int32) int32 {
	if replicas == nil {
		return 1
	}
	return *replicas
}

func observationFromTemplate(workload WorkloadRef, desired, ready int32, template *corev1.PodTemplateSpec, shortLived bool) ControllerObservation {
	pod := corev1.Pod{Spec: *template.Spec.DeepCopy()}
	containers, _, warnings := ProjectPodResources(pod)
	_ = warnings // Ephemeral-container warnings are aggregated while collecting live Pods.
	return ControllerObservation{
		Workload:         workload,
		TemplateDigest:   templateDigest(&template.Spec),
		Desired:          desired,
		Ready:            ready,
		Containers:       containers,
		PodLevelRequests: podLevelRequests(template.Spec.Resources),
		Overhead:         projectQuantity(template.Spec.Overhead),
		Scheduling:       projectScheduling(&template.Spec),
		ShortLived:       shortLived,
	}
}

func sanitizedPodTemplate(pod *corev1.Pod) corev1.PodTemplateSpec {
	return corev1.PodTemplateSpec{Spec: *pod.Spec.DeepCopy()}
}

func podLevelRequests(resources *corev1.ResourceRequirements) Quantity {
	if resources == nil {
		return Quantity{}
	}
	return projectQuantity(resources.Requests)
}

type digestContainer struct {
	Name          string                         `json:"name"`
	Resources     corev1.ResourceRequirements    `json:"resources"`
	RestartPolicy *corev1.ContainerRestartPolicy `json:"restartPolicy,omitempty"`
}

type digestVolume struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Reference string `json:"reference,omitempty"`
}

type digestPodSpec struct {
	Containers                []digestContainer                 `json:"containers"`
	InitContainers            []digestContainer                 `json:"initContainers"`
	Resources                 *corev1.ResourceRequirements      `json:"resources,omitempty"`
	NodeSelector              map[string]string                 `json:"nodeSelector,omitempty"`
	Affinity                  *corev1.Affinity                  `json:"affinity,omitempty"`
	TopologySpreadConstraints []corev1.TopologySpreadConstraint `json:"topologySpreadConstraints,omitempty"`
	Tolerations               []corev1.Toleration               `json:"tolerations,omitempty"`
	Volumes                   []digestVolume                    `json:"volumes,omitempty"`
}

func templateDigest(spec *corev1.PodSpec) string {
	projection := digestPodSpec{
		Resources: spec.Resources, NodeSelector: spec.NodeSelector, Affinity: spec.Affinity,
		TopologySpreadConstraints: slices.Clone(spec.TopologySpreadConstraints), Tolerations: slices.Clone(spec.Tolerations),
	}
	for index := range spec.Containers {
		projection.Containers = append(projection.Containers, digestContainer{Name: spec.Containers[index].Name, Resources: spec.Containers[index].Resources})
	}
	for index := range spec.InitContainers {
		container := &spec.InitContainers[index]
		projection.InitContainers = append(projection.InitContainers, digestContainer{Name: container.Name, Resources: container.Resources, RestartPolicy: container.RestartPolicy})
	}
	for index := range spec.Volumes {
		if volume, ok := schedulingVolume(&spec.Volumes[index]); ok {
			projection.Volumes = append(projection.Volumes, volume)
		}
	}
	raw, err := json.Marshal(projection)
	if err != nil {
		panic(fmt.Sprintf("marshal Pod digest projection: %v", err))
	}
	var generic any
	if unmarshalErr := json.Unmarshal(raw, &generic); unmarshalErr != nil {
		panic(fmt.Sprintf("decode Pod digest projection: %v", unmarshalErr))
	}
	canonicalizeJSON(generic)
	canonical, err := json.Marshal(generic)
	if err != nil {
		panic(fmt.Sprintf("marshal canonical Pod digest projection: %v", err))
	}
	digest := sha256.Sum256(canonical)
	return "sha256:" + hex.EncodeToString(digest[:])
}

func schedulingVolume(volume *corev1.Volume) (digestVolume, bool) {
	switch {
	case volume.PersistentVolumeClaim != nil:
		return digestVolume{Name: volume.Name, Kind: "pvc", Reference: volume.PersistentVolumeClaim.ClaimName}, true
	case volume.Ephemeral != nil:
		return digestVolume{Name: volume.Name, Kind: "ephemeral"}, true
	case volume.CSI != nil:
		return digestVolume{Name: volume.Name, Kind: "csi", Reference: volume.CSI.Driver}, true
	case volume.HostPath != nil:
		return digestVolume{Name: volume.Name, Kind: "hostPath", Reference: volume.HostPath.Path}, true
	default:
		return digestVolume{}, false
	}
}

func canonicalizeJSON(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for _, child := range typed {
			canonicalizeJSON(child)
		}
	case []any:
		for _, child := range typed {
			canonicalizeJSON(child)
		}
		sort.Slice(typed, func(left, right int) bool {
			return mustMarshalJSON(typed[left]) < mustMarshalJSON(typed[right])
		})
	}
}

func mustMarshalJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("marshal canonical JSON value: %v", err))
	}
	return string(encoded)
}

//nolint:cyclop,gocognit,gocyclo // This is an explicit projection of Kubernetes scheduling semantics.
func projectScheduling(spec *corev1.PodSpec) SchedulingProjection {
	projection := SchedulingProjection{ReferencedTopologyKeys: ReferencedTopologyKeys([]corev1.PodSpec{*spec})}
	selectorKeys := make([]string, 0, len(spec.NodeSelector))
	for key := range spec.NodeSelector {
		selectorKeys = append(selectorKeys, key)
	}
	sort.Strings(selectorKeys)
	baseTerm := make([]NodeRequirement, 0, len(selectorKeys))
	for _, key := range selectorKeys {
		baseTerm = append(baseTerm, NodeRequirement{Key: key, Operator: string(corev1.NodeSelectorOpIn), Values: []string{spec.NodeSelector[key]}})
	}
	hasRequiredNodeAffinity := false
	if spec.Affinity != nil && spec.Affinity.NodeAffinity != nil {
		required := spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution
		if required != nil {
			hasRequiredNodeAffinity = true
			for _, selectorTerm := range required.NodeSelectorTerms {
				term := slices.Clone(baseTerm)
				for _, expression := range selectorTerm.MatchExpressions {
					values := slices.Clone(expression.Values)
					sort.Strings(values)
					term = append(term, NodeRequirement{Key: expression.Key, Operator: string(expression.Operator), Values: values})
				}
				if len(selectorTerm.MatchFields) > 0 {
					projection.UnsupportedRequired = append(projection.UnsupportedRequired, "node_match_fields")
				}
				sort.Slice(term, func(i, j int) bool { return term[i].Key < term[j].Key })
				projection.RequiredNodeTerms = append(projection.RequiredNodeTerms, term)
			}
		}
		if len(spec.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution) > 0 {
			projection.SoftConstraintWarnings = append(projection.SoftConstraintWarnings, "preferred_node_affinity")
		}
	}
	if !hasRequiredNodeAffinity && len(baseTerm) > 0 {
		projection.RequiredNodeTerms = append(projection.RequiredNodeTerms, baseTerm)
	}
	for _, toleration := range spec.Tolerations {
		effectMatches := toleration.Effect == "" || toleration.Effect == corev1.TaintEffectNoSchedule
		valueMatches := (toleration.Operator == corev1.TolerationOpExists) ||
			((toleration.Operator == "" || toleration.Operator == corev1.TolerationOpEqual) && toleration.Value == "search")
		if toleration.Key == "dedicated" && effectMatches && valueMatches {
			projection.ToleratesSearch = true
		}
	}
	if spec.Affinity != nil && spec.Affinity.PodAffinity != nil && len(spec.Affinity.PodAffinity.PreferredDuringSchedulingIgnoredDuringExecution) > 0 {
		projection.SoftConstraintWarnings = append(projection.SoftConstraintWarnings, "preferred_pod_affinity")
	}
	if spec.Affinity != nil && spec.Affinity.PodAntiAffinity != nil {
		for _, term := range spec.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution {
			if term.TopologyKey == hostnameLabel {
				projection.RequiresDistinctHost = true
			}
		}
		if len(spec.Affinity.PodAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution) > 0 {
			projection.SoftConstraintWarnings = append(projection.SoftConstraintWarnings, "preferred_pod_anti_affinity")
		}
	}
	for _, constraint := range spec.TopologySpreadConstraints {
		if constraint.TopologyKey == hostnameLabel && constraint.WhenUnsatisfiable == corev1.DoNotSchedule && constraint.MaxSkew == 1 {
			projection.RequiresDistinctHost = true
		}
	}
	for index := range spec.Volumes {
		if _, ok := schedulingVolume(&spec.Volumes[index]); ok && (spec.Volumes[index].PersistentVolumeClaim != nil || spec.Volumes[index].CSI != nil) {
			projection.HasPersistentVolume = true
		}
	}
	projection.UnsupportedRequired = sortedUnique(projection.UnsupportedRequired)
	projection.SoftConstraintWarnings = sortedUnique(projection.SoftConstraintWarnings)
	return projection
}

//nolint:cyclop,gocognit,nestif // Keeping all affinity variants together makes omissions auditable.
func ReferencedTopologyKeys(specs []corev1.PodSpec) []string {
	keys := make([]string, 0)
	for specIndex := range specs {
		spec := &specs[specIndex]
		for key := range spec.NodeSelector {
			keys = append(keys, key)
		}
		if spec.Affinity != nil {
			if spec.Affinity.NodeAffinity != nil {
				if required := spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution; required != nil {
					for _, term := range required.NodeSelectorTerms {
						for _, expression := range term.MatchExpressions {
							keys = append(keys, expression.Key)
						}
					}
				}
				for _, preferred := range spec.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution {
					for _, expression := range preferred.Preference.MatchExpressions {
						keys = append(keys, expression.Key)
					}
				}
			}
			if spec.Affinity.PodAffinity != nil {
				for _, term := range spec.Affinity.PodAffinity.RequiredDuringSchedulingIgnoredDuringExecution {
					keys = append(keys, term.TopologyKey)
				}
				for _, term := range spec.Affinity.PodAffinity.PreferredDuringSchedulingIgnoredDuringExecution {
					keys = append(keys, term.PodAffinityTerm.TopologyKey)
				}
			}
			if spec.Affinity.PodAntiAffinity != nil {
				for _, term := range spec.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution {
					keys = append(keys, term.TopologyKey)
				}
				for _, term := range spec.Affinity.PodAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution {
					keys = append(keys, term.PodAffinityTerm.TopologyKey)
				}
			}
		}
		for _, constraint := range spec.TopologySpreadConstraints {
			keys = append(keys, constraint.TopologyKey)
		}
	}
	return sortedUnique(keys)
}

type Collector struct {
	Reader ClusterReader
	Clock  clock.Clock
	Header SampleHeader
}

//nolint:cyclop,funlen,gocognit,gocritic,gocyclo // Exact value receiver contract; collection fails closed at each API boundary.
func (c Collector) Collect(ctx context.Context, namespaces []string) (Sample, error) {
	if c.Reader == nil {
		return Sample{}, errors.New("collector reader is nil")
	}
	if c.Clock == nil {
		return Sample{}, errors.New("collector clock is nil")
	}
	started := c.Clock.Now().UTC()
	namespaces = sortedUnique(namespaces)
	if len(namespaces) == 0 {
		return Sample{}, errors.New("collector namespace scope is empty")
	}

	namespace, err := c.Reader.GetNamespace(ctx, "kube-system")
	if err != nil {
		return Sample{}, fmt.Errorf("read kube-system namespace: %w", err)
	}
	if namespace.UID == "" {
		return Sample{}, errors.New("kube-system namespace UID is empty")
	}
	nodes, err := c.Reader.ListNodes(ctx, metav1.ListOptions{})
	if err != nil {
		return Sample{}, fmt.Errorf("list nodes: %w", err)
	}
	versions := []resourceVersion{
		{path: "/api/v1/namespaces/kube-system", version: namespace.ResourceVersion},
		{path: "/api/v1/nodes", version: nodes.ResourceVersion},
	}
	allPods := make([]corev1.Pod, 0)
	allDeployments := make([]appsv1.Deployment, 0)
	allStatefulSets := make([]appsv1.StatefulSet, 0)
	allDaemonSets := make([]appsv1.DaemonSet, 0)
	allReplicaSets := make([]appsv1.ReplicaSet, 0)
	allJobs := make([]batchv1.Job, 0)
	allCronJobs := make([]batchv1.CronJob, 0)
	allMetrics := make([]metricsv1beta1.PodMetrics, 0)
	for _, namespaceName := range namespaces {
		pods, listErr := c.Reader.ListPods(ctx, namespaceName, metav1.ListOptions{})
		if listErr != nil {
			return Sample{}, fmt.Errorf("list pods in %q: %w", namespaceName, listErr)
		}
		deployments, listErr := c.Reader.ListDeployments(ctx, namespaceName, metav1.ListOptions{})
		if listErr != nil {
			return Sample{}, fmt.Errorf("list deployments in %q: %w", namespaceName, listErr)
		}
		statefulSets, listErr := c.Reader.ListStatefulSets(ctx, namespaceName, metav1.ListOptions{})
		if listErr != nil {
			return Sample{}, fmt.Errorf("list statefulsets in %q: %w", namespaceName, listErr)
		}
		daemonSets, listErr := c.Reader.ListDaemonSets(ctx, namespaceName, metav1.ListOptions{})
		if listErr != nil {
			return Sample{}, fmt.Errorf("list daemonsets in %q: %w", namespaceName, listErr)
		}
		replicaSets, listErr := c.Reader.ListReplicaSets(ctx, namespaceName, metav1.ListOptions{})
		if listErr != nil {
			return Sample{}, fmt.Errorf("list replicasets in %q: %w", namespaceName, listErr)
		}
		jobs, listErr := c.Reader.ListJobs(ctx, namespaceName, metav1.ListOptions{})
		if listErr != nil {
			return Sample{}, fmt.Errorf("list jobs in %q: %w", namespaceName, listErr)
		}
		cronJobs, listErr := c.Reader.ListCronJobs(ctx, namespaceName, metav1.ListOptions{})
		if listErr != nil {
			return Sample{}, fmt.Errorf("list cronjobs in %q: %w", namespaceName, listErr)
		}
		metrics, listErr := c.Reader.ListPodMetrics(ctx, namespaceName, metav1.ListOptions{})
		if listErr != nil {
			return Sample{}, fmt.Errorf("list pod metrics in %q: %w", namespaceName, listErr)
		}

		versions = append(versions,
			resourceVersion{"/api/v1/namespaces/" + namespaceName + "/pods", pods.ResourceVersion},
			resourceVersion{"/apis/apps/v1/namespaces/" + namespaceName + "/deployments", deployments.ResourceVersion},
			resourceVersion{"/apis/apps/v1/namespaces/" + namespaceName + "/statefulsets", statefulSets.ResourceVersion},
			resourceVersion{"/apis/apps/v1/namespaces/" + namespaceName + "/daemonsets", daemonSets.ResourceVersion},
			resourceVersion{"/apis/apps/v1/namespaces/" + namespaceName + "/replicasets", replicaSets.ResourceVersion},
			resourceVersion{"/apis/batch/v1/namespaces/" + namespaceName + "/jobs", jobs.ResourceVersion},
			resourceVersion{"/apis/batch/v1/namespaces/" + namespaceName + "/cronjobs", cronJobs.ResourceVersion},
			resourceVersion{"/apis/metrics.k8s.io/v1beta1/namespaces/" + namespaceName + "/pods", metrics.ResourceVersion},
		)
		allPods = append(allPods, pods.Items...)
		allDeployments = append(allDeployments, deployments.Items...)
		allStatefulSets = append(allStatefulSets, statefulSets.Items...)
		allDaemonSets = append(allDaemonSets, daemonSets.Items...)
		allReplicaSets = append(allReplicaSets, replicaSets.Items...)
		allJobs = append(allJobs, jobs.Items...)
		allCronJobs = append(allCronJobs, cronJobs.Items...)
		for metricIndex := range metrics.Items {
			metric := metrics.Items[metricIndex].DeepCopy()
			if metric.Namespace == "" {
				metric.Namespace = namespaceName
			}
			if metric.Namespace != namespaceName {
				return Sample{}, fmt.Errorf("PodMetrics %q returned outside requested namespace %q", metric.Name, namespaceName)
			}
			allMetrics = append(allMetrics, *metric)
		}
	}
	generation, err := collectionGeneration(versions)
	if err != nil {
		return Sample{}, err
	}
	inventory := ProjectControllerInventory(allPods, allDeployments, allStatefulSets, allDaemonSets, allReplicaSets, allJobs, allCronJobs)
	metricIndex, err := indexMetrics(allMetrics)
	if err != nil {
		return Sample{}, err
	}
	warnings := slices.Clone(inventory.WarningCodes)
	containers := make([]ContainerObservation, 0)
	schedulerRequests := make([]PodSchedulerRequest, 0)
	podSpecs := make([]corev1.PodSpec, 0, len(allPods)+len(inventory.Controllers))
	for index := range allPods {
		podSpecs = append(podSpecs, *allPods[index].Spec.DeepCopy())
	}
	for podIndex := range allPods {
		pod := &allPods[podIndex]
		if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
			continue
		}
		workload := inventory.PodWorkloads[types.NamespacedName{Namespace: pod.Namespace, Name: pod.Name}]
		declared, effective, resourceWarnings := ProjectPodResources(*pod)
		warnings = append(warnings, resourceWarnings...)
		if pod.UID == "" {
			return Sample{}, fmt.Errorf("pod %s/%s has empty UID", pod.Namespace, pod.Name)
		}
		replicaKey := hashReplicaKey(pod.UID)
		schedulerRequests = append(schedulerRequests, PodSchedulerRequest{Namespace: pod.Namespace, ReplicaKey: replicaKey, Workload: workload, Effective: effective})
		metrics, hasMetrics := metricIndex[types.NamespacedName{Namespace: pod.Namespace, Name: pod.Name}]
		if !hasMetrics {
			warnings = append(warnings, warningPodMetricsMissing)
		}
		statusIndex := liveContainerStatuses(pod)
		declaredNames := make(map[string]struct{}, len(declared))
		for _, declaration := range declared {
			declaredNames[declaration.Name] = struct{}{}
			status, hasStatus := statusIndex[containerIdentity{declaration.Name, declaration.Type}]
			usage, hasUsage := metrics[declaration.Name]
			if declaration.Type == "init" && (!hasStatus || status.State.Terminated != nil) {
				hasUsage = false
			}
			if (declaration.Type == "regular" || declaration.Type == "restartable_init") && hasStatus && status.Ready && !hasUsage {
				warnings = append(warnings, warningContainerMetricsMissing)
			}
			observation := ContainerObservation{
				Workload: workload, ReplicaKey: replicaKey, ContainerName: declaration.Name, ContainerType: declaration.Type,
				TemplateDigest: templateDigest(&pod.Spec), Ready: hasStatus && status.Ready, Requests: declaration.Requests, Limits: declaration.Limits,
				NodeName: pod.Spec.NodeName, NodePool: nodePoolFor(nodes.Items, pod.Spec.NodeName),
			}
			if hasUsage {
				observation.Usage = projectQuantity(usage)
			}
			if hasStatus {
				observation.RestartCount = status.RestartCount
				observation.LastReason = statusReason(&status)
			}
			containers = append(containers, observation)
		}
		if hasMetrics {
			for name := range metrics {
				if _, found := declaredNames[name]; !found {
					warnings = append(warnings, warningContainerMetricsUnmatched)
				}
			}
		}
		delete(metricIndex, types.NamespacedName{Namespace: pod.Namespace, Name: pod.Name})
	}
	if len(metricIndex) > 0 {
		warnings = append(warnings, warningPodMetricsUnmatched)
	}
	topologyKeys := ReferencedTopologyKeys(podSpecs)
	topologySet := make(map[string]struct{}, len(topologyKeys))
	for _, key := range topologyKeys {
		topologySet[key] = struct{}{}
	}
	nodeObservations := make([]NodeObservation, 0, len(nodes.Items))
	for nodeIndex := range nodes.Items {
		nodeObservations = append(nodeObservations, projectNode(&nodes.Items[nodeIndex], topologySet))
	}

	sortContainerObservations(containers)
	sort.Slice(schedulerRequests, func(i, j int) bool {
		if workloadRefLess(schedulerRequests[i].Workload, schedulerRequests[j].Workload) {
			return true
		}
		if workloadRefLess(schedulerRequests[j].Workload, schedulerRequests[i].Workload) {
			return false
		}
		return schedulerRequests[i].ReplicaKey < schedulerRequests[j].ReplicaKey
	})
	sort.Slice(nodeObservations, func(i, j int) bool { return nodeObservations[i].Name < nodeObservations[j].Name })
	ended := c.Clock.Now().UTC()
	header := c.Header
	header.ClusterUID = string(namespace.UID)
	header.NamespaceScope = slices.Clone(namespaces)
	header.CollectionStartedAt = started
	header.CollectionEndsAt = ended
	return Sample{
		SchemaVersion: SampleSchemaVersion, Header: header, ObservedAt: ended, CollectionGeneration: generation,
		CollectionDurationMillis: max(0, ended.Sub(started).Milliseconds()), Containers: containers,
		Controllers: inventory.Controllers, PodSchedulerRequests: schedulerRequests, Nodes: nodeObservations,
		WarningCodes: sortedUnique(warnings),
	}, nil
}

type resourceVersion struct{ path, version string }

func collectionGeneration(versions []resourceVersion) (string, error) {
	sort.Slice(versions, func(i, j int) bool { return versions[i].path < versions[j].path })
	hash := sha256.New()
	for _, item := range versions {
		if item.version == "" {
			return "", fmt.Errorf("resource %q has empty ResourceVersion", item.path)
		}
		if _, err := fmt.Fprintf(hash, "%s\x00%s\n", item.path, item.version); err != nil {
			return "", fmt.Errorf("hash resource generation: %w", err)
		}
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

func indexMetrics(items []metricsv1beta1.PodMetrics) (map[types.NamespacedName]map[string]corev1.ResourceList, error) {
	result := make(map[types.NamespacedName]map[string]corev1.ResourceList, len(items))
	for itemIndex := range items {
		item := &items[itemIndex]
		key := types.NamespacedName{Namespace: item.Namespace, Name: item.Name}
		if _, duplicate := result[key]; duplicate {
			return nil, fmt.Errorf("duplicate PodMetrics identity %s/%s", key.Namespace, key.Name)
		}
		containers := make(map[string]corev1.ResourceList, len(item.Containers))
		for containerIndex := range item.Containers {
			container := &item.Containers[containerIndex]
			if _, duplicate := containers[container.Name]; duplicate {
				return nil, fmt.Errorf("duplicate ContainerMetrics name %q in %s/%s", container.Name, key.Namespace, key.Name)
			}
			containers[container.Name] = container.Usage.DeepCopy()
		}
		result[key] = containers
	}
	return result, nil
}

type containerIdentity struct{ name, containerType string }

func liveContainerStatuses(pod *corev1.Pod) map[containerIdentity]corev1.ContainerStatus {
	result := make(map[containerIdentity]corev1.ContainerStatus, len(pod.Status.ContainerStatuses)+len(pod.Status.InitContainerStatuses))
	for index := range pod.Status.ContainerStatuses {
		status := &pod.Status.ContainerStatuses[index]
		result[containerIdentity{status.Name, "regular"}] = *status
	}
	restartable := make(map[string]bool)
	for index := range pod.Spec.InitContainers {
		container := &pod.Spec.InitContainers[index]
		restartable[container.Name] = container.RestartPolicy != nil && *container.RestartPolicy == corev1.ContainerRestartPolicyAlways
	}
	for index := range pod.Status.InitContainerStatuses {
		status := &pod.Status.InitContainerStatuses[index]
		containerType := "init"
		if restartable[status.Name] {
			containerType = "restartable_init"
		}
		result[containerIdentity{status.Name, containerType}] = *status
	}
	return result
}

func statusReason(status *corev1.ContainerStatus) string {
	switch {
	case status.State.Waiting != nil:
		return status.State.Waiting.Reason
	case status.State.Terminated != nil:
		return status.State.Terminated.Reason
	case status.LastTerminationState.Terminated != nil:
		return status.LastTerminationState.Terminated.Reason
	default:
		return ""
	}
}

func hashReplicaKey(uid types.UID) string {
	digest := sha256.Sum256([]byte(uid))
	return "sha256:" + hex.EncodeToString(digest[:])
}

func nodePoolFor(nodes []corev1.Node, name string) string {
	for index := range nodes {
		if nodes[index].Name == name {
			return nodes[index].Labels[nodePoolLabel]
		}
	}
	return ""
}

func projectNode(node *corev1.Node, referenced map[string]struct{}) NodeObservation {
	topology := make(map[string]string)
	for key := range referenced {
		if value, ok := node.Labels[key]; ok {
			topology[key] = value
		}
	}
	if value, ok := node.Labels[hostnameLabel]; ok {
		topology[hostnameLabel] = value
	}
	ready := false
	for _, condition := range node.Status.Conditions {
		if condition.Type == corev1.NodeReady && condition.Status == corev1.ConditionTrue {
			ready = true
		}
	}
	return NodeObservation{Name: node.Name, Pool: node.Labels[nodePoolLabel], Allocatable: projectQuantity(node.Status.Allocatable), Topology: topology, Ready: ready}
}

func podReady(pod *corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

func sortContainerObservations(observations []ContainerObservation) {
	sort.Slice(observations, func(i, j int) bool {
		left, right := observations[i], observations[j]
		if workloadRefLess(left.Workload, right.Workload) {
			return true
		}
		if workloadRefLess(right.Workload, left.Workload) {
			return false
		}
		if left.ContainerName != right.ContainerName {
			return left.ContainerName < right.ContainerName
		}
		if left.ReplicaKey != right.ReplicaKey {
			return left.ReplicaKey < right.ReplicaKey
		}
		return left.NodeName < right.NodeName
	})
}

func workloadRefLess(left, right WorkloadRef) bool {
	return strings.Join([]string{left.Namespace, left.ControllerKind, left.ControllerName}, "\x00") < strings.Join([]string{right.Namespace, right.ControllerKind, right.ControllerName}, "\x00")
}
