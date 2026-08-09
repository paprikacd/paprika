package vkeprofile

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	clocktesting "k8s.io/utils/clock/testing"
)

func TestControllerInventoryProjectsControllersWithoutDoubleCounting(t *testing.T) {
	t.Parallel()
	one := int32(1)
	zero := int32(0)
	controller := true
	always := corev1.ContainerRestartPolicyAlways
	template := corev1.PodTemplateSpec{Spec: corev1.PodSpec{
		Containers:     []corev1.Container{{Name: "app", Resources: requests("100m", "128Mi")}},
		InitContainers: []corev1.Container{{Name: "sidecar", RestartPolicy: &always, Resources: requests("25m", "32Mi")}},
	}}
	deployment := appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api", UID: "dep"},
		Spec:       appsv1.DeploymentSpec{Replicas: &zero, Template: template}, Status: appsv1.DeploymentStatus{ReadyReplicas: 0},
	}
	ownedRS := appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-rs", UID: "rs", OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "api", UID: "dep", Controller: &controller}}},
		Spec:       appsv1.ReplicaSetSpec{Replicas: &one, Template: template}, Status: appsv1.ReplicaSetStatus{ReadyReplicas: 1},
	}
	orphanRS := appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "orphan", UID: "orphan-rs", OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "gone", UID: "gone", Controller: &controller}}},
		Spec:       appsv1.ReplicaSetSpec{Replicas: nil, Template: template}, Status: appsv1.ReplicaSetStatus{ReadyReplicas: 1},
	}
	stateful := appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "db"}, Spec: appsv1.StatefulSetSpec{Replicas: nil, Template: template}, Status: appsv1.StatefulSetStatus{ReadyReplicas: 1}}
	daemon := appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "agent"}, Spec: appsv1.DaemonSetSpec{Template: template}, Status: appsv1.DaemonSetStatus{DesiredNumberScheduled: 3, NumberReady: 2}}
	cron := batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "backup", UID: "cron"}, Spec: batchv1.CronJobSpec{Suspend: boolPtr(true), JobTemplate: batchv1.JobTemplateSpec{Spec: batchv1.JobSpec{Template: template}}}}
	ownedJob := batchv1.Job{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "backup-1", UID: "job", OwnerReferences: []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "CronJob", Name: "backup", UID: "cron", Controller: &controller}}}, Spec: batchv1.JobSpec{Template: template}}
	orphanJob := batchv1.Job{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "old-job", UID: "old", OwnerReferences: []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "CronJob", Name: "gone", UID: "gone", Controller: &controller}}}, Spec: batchv1.JobSpec{Parallelism: nil, Template: template}, Status: batchv1.JobStatus{Active: 1}}
	standalone := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "debug", UID: "pod-debug"}, Spec: template.Spec, Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	podFromRS := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-rs-1", UID: "pod-api", OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "api-rs", UID: "rs", Controller: &controller}}}, Spec: template.Spec}

	got := ProjectControllerInventory(
		[]corev1.Pod{standalone, podFromRS},
		[]appsv1.Deployment{deployment}, []appsv1.StatefulSet{stateful}, []appsv1.DaemonSet{daemon},
		[]appsv1.ReplicaSet{ownedRS, orphanRS}, []batchv1.Job{ownedJob, orphanJob}, []batchv1.CronJob{cron},
	)

	require.Equal(t, []string{"CronJob/backup", "DaemonSet/agent", "Deployment/api", "Job/old-job", "Pod/debug", "ReplicaSet/orphan", "StatefulSet/db"}, controllerKeys(got.Controllers))
	byKey := observationsByKey(got.Controllers)
	require.Equal(t, int32(0), byKey["Deployment/api"].Desired)
	require.Equal(t, int32(1), byKey["StatefulSet/db"].Desired)
	require.Equal(t, int32(3), byKey["DaemonSet/agent"].Desired)
	require.Equal(t, int32(2), byKey["DaemonSet/agent"].Ready)
	require.Equal(t, int32(0), byKey["CronJob/backup"].Desired)
	require.True(t, byKey["Job/old-job"].ShortLived)
	require.Equal(t, int32(1), byKey["Job/old-job"].Desired)
	require.Equal(t, int32(1), byKey["Pod/debug"].Ready)
	require.Len(t, byKey["Deployment/api"].Containers, 2)
	require.Equal(t, "restartable_init", byKey["Deployment/api"].Containers[1].Type)
	require.Equal(t, WorkloadRef{Namespace: "apps", ControllerKind: "Deployment", ControllerName: "api"}, got.PodWorkloads[types.NamespacedName{Namespace: "apps", Name: "api-rs-1"}])
	require.Equal(t, WorkloadRef{Namespace: "apps", ControllerKind: "Pod", ControllerName: "debug"}, got.PodWorkloads[types.NamespacedName{Namespace: "apps", Name: "debug"}])
}

func TestControllerInventoryUnknownOwnersAndCanonicalDigest(t *testing.T) {
	t.Parallel()
	controller := true
	base := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "widget-a", UID: "a", OwnerReferences: []metav1.OwnerReference{{APIVersion: "example/v1", Kind: "Widget", Name: "widget", UID: "widget-uid", Controller: &controller}}}, Spec: corev1.PodSpec{
		Containers:   []corev1.Container{{Name: "app", Image: "private/image:one", Resources: requests("100m", "64Mi")}},
		NodeSelector: map[string]string{"disk": "ssd", "region": "one"},
		Tolerations:  []corev1.Toleration{{Key: "dedicated", Operator: corev1.TolerationOpEqual, Value: "search", Effect: corev1.TaintEffectNoSchedule}},
	}}
	second := *base.DeepCopy()
	second.Name, second.UID = "widget-b", "b"
	second.Spec.Containers[0].Image = "private/image:two"
	second.Spec.NodeSelector = map[string]string{"region": "one", "disk": "ssd"}
	got := ProjectControllerInventory([]corev1.Pod{base, second}, nil, nil, nil, nil, nil, nil)
	require.Len(t, got.Controllers, 1)
	require.NotEmpty(t, got.Controllers[0].TemplateDigest)
	require.Contains(t, got.WarningCodes, "owner_resolution_incomplete")

	mixed := *second.DeepCopy()
	mixed.Spec.Containers[0].Resources.Requests[corev1.ResourceCPU] = resource.MustParse("200m")
	got = ProjectControllerInventory([]corev1.Pod{base, mixed}, nil, nil, nil, nil, nil, nil)
	require.Len(t, got.Controllers, 1)
	require.Empty(t, got.Controllers[0].TemplateDigest)
	require.Contains(t, got.WarningCodes, "owner_resolution_mixed_templates")
}

func TestTopologyProjectionRetainsOnlyReferencedKeys(t *testing.T) {
	t.Parallel()
	podSpec := corev1.PodSpec{
		NodeSelector: map[string]string{"disk": "ssd"},
		Affinity: &corev1.Affinity{
			NodeAffinity: &corev1.NodeAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution:  &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "zone", Operator: corev1.NodeSelectorOpIn, Values: []string{"a"}}}}}},
				PreferredDuringSchedulingIgnoredDuringExecution: []corev1.PreferredSchedulingTerm{{Preference: corev1.NodeSelectorTerm{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "gpu", Operator: corev1.NodeSelectorOpExists}}}}},
			},
			PodAffinity:     &corev1.PodAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{TopologyKey: "rack"}}, PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{{PodAffinityTerm: corev1.PodAffinityTerm{TopologyKey: "region"}}}},
			PodAntiAffinity: &corev1.PodAntiAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{TopologyKey: "kubernetes.io/hostname"}}, PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{{PodAffinityTerm: corev1.PodAffinityTerm{TopologyKey: "failure-domain"}}}},
		},
		TopologySpreadConstraints: []corev1.TopologySpreadConstraint{{TopologyKey: "topology.kubernetes.io/zone"}},
	}
	keys := ReferencedTopologyKeys([]corev1.PodSpec{podSpec})
	require.Equal(t, []string{"disk", "failure-domain", "gpu", "kubernetes.io/hostname", "rack", "region", "topology.kubernetes.io/zone", "zone"}, keys)
	node := corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-a", Labels: map[string]string{
		"vke.vultr.com/node-pool": "core", "kubernetes.io/hostname": "node-a", "zone": "a", "region": "mel", "secret": "nope",
	}}}
	observation := projectNode(&node, map[string]struct{}{"zone": {}, "region": {}})
	require.Equal(t, map[string]string{"kubernetes.io/hostname": "node-a", "region": "mel", "zone": "a"}, observation.Topology)
	require.Equal(t, "core", observation.Pool)
}

func controllerKeys(observations []ControllerObservation) []string {
	result := make([]string, 0, len(observations))
	for _, observation := range observations {
		result = append(result, observation.Workload.ControllerKind+"/"+observation.Workload.ControllerName)
	}
	return result
}

func observationsByKey(observations []ControllerObservation) map[string]ControllerObservation {
	result := make(map[string]ControllerObservation, len(observations))
	for _, observation := range observations {
		result[observation.Workload.ControllerKind+"/"+observation.Workload.ControllerName] = observation
	}
	return result
}

func boolPtr(value bool) *bool { return &value }

// Collector integration tests are below the fake reader so all Kubernetes API
// failure and metrics reconciliation behavior is exercised through Collect.
type fakeClusterReader struct {
	namespace    *corev1.Namespace
	pods         map[string]*corev1.PodList
	nodes        *corev1.NodeList
	deployments  map[string]*appsv1.DeploymentList
	statefulSets map[string]*appsv1.StatefulSetList
	daemonSets   map[string]*appsv1.DaemonSetList
	replicaSets  map[string]*appsv1.ReplicaSetList
	jobs         map[string]*batchv1.JobList
	cronJobs     map[string]*batchv1.CronJobList
	metrics      map[string]*metricsv1beta1.PodMetricsList
	fail         string
}

func (f *fakeClusterReader) GetNamespace(context.Context, string) (*corev1.Namespace, error) {
	if f.fail == "namespace" {
		return nil, errors.New("namespace failed")
	}
	return f.namespace.DeepCopy(), nil
}
func (f *fakeClusterReader) ListPods(_ context.Context, ns string, _ metav1.ListOptions) (*corev1.PodList, error) {
	if f.fail == "pods" {
		return nil, errors.New("pods failed")
	}
	return f.pods[ns].DeepCopy(), nil
}
func (f *fakeClusterReader) ListNodes(context.Context, metav1.ListOptions) (*corev1.NodeList, error) {
	if f.fail == "nodes" {
		return nil, errors.New("nodes failed")
	}
	return f.nodes.DeepCopy(), nil
}
func (f *fakeClusterReader) ListDeployments(_ context.Context, ns string, _ metav1.ListOptions) (*appsv1.DeploymentList, error) {
	if f.fail == "deployments" {
		return nil, errors.New("deployments failed")
	}
	return f.deployments[ns].DeepCopy(), nil
}
func (f *fakeClusterReader) ListStatefulSets(_ context.Context, ns string, _ metav1.ListOptions) (*appsv1.StatefulSetList, error) {
	if f.fail == "statefulsets" {
		return nil, errors.New("statefulsets failed")
	}
	return f.statefulSets[ns].DeepCopy(), nil
}
func (f *fakeClusterReader) ListDaemonSets(_ context.Context, ns string, _ metav1.ListOptions) (*appsv1.DaemonSetList, error) {
	if f.fail == "daemonsets" {
		return nil, errors.New("daemonsets failed")
	}
	return f.daemonSets[ns].DeepCopy(), nil
}
func (f *fakeClusterReader) ListReplicaSets(_ context.Context, ns string, _ metav1.ListOptions) (*appsv1.ReplicaSetList, error) {
	if f.fail == "replicasets" {
		return nil, errors.New("replicasets failed")
	}
	return f.replicaSets[ns].DeepCopy(), nil
}
func (f *fakeClusterReader) ListJobs(_ context.Context, ns string, _ metav1.ListOptions) (*batchv1.JobList, error) {
	if f.fail == "jobs" {
		return nil, errors.New("jobs failed")
	}
	return f.jobs[ns].DeepCopy(), nil
}
func (f *fakeClusterReader) ListCronJobs(_ context.Context, ns string, _ metav1.ListOptions) (*batchv1.CronJobList, error) {
	if f.fail == "cronjobs" {
		return nil, errors.New("cronjobs failed")
	}
	return f.cronJobs[ns].DeepCopy(), nil
}
func (f *fakeClusterReader) ListPodMetrics(_ context.Context, ns string, _ metav1.ListOptions) (*metricsv1beta1.PodMetricsList, error) {
	if f.fail == "metrics" {
		return nil, errors.New("metrics failed")
	}
	return f.metrics[ns].DeepCopy(), nil
}

func TestMetricsReconciliationAndCollector(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 2, 3, 4, 0, time.UTC)
	reader := completeFakeReader()
	collector := Collector{Reader: reader, Clock: clocktesting.NewFakeClock(now), Header: SampleHeader{IntervalSeconds: 60}}
	sample, err := collector.Collect(context.Background(), []string{"apps"})
	require.NoError(t, err)
	require.Equal(t, SampleSchemaVersion, sample.SchemaVersion)
	require.Equal(t, now, sample.ObservedAt)
	require.Equal(t, "cluster", sample.Header.ClusterUID)
	require.Regexp(t, `^sha256:[0-9a-f]{64}$`, sample.CollectionGeneration)
	require.Len(t, sample.Containers, 2)
	require.Equal(t, int64(20), *sample.Containers[0].Usage.MilliCPU)
	require.Contains(t, sample.WarningCodes, "container_metrics_unmatched")
	require.Contains(t, sample.WarningCodes, "container_metrics_missing")
	require.NotContains(t, sample.WarningCodes, "pod_metrics_missing")
	require.Regexp(t, `^sha256:[0-9a-f]{64}$`, sample.Containers[0].ReplicaKey)
	require.NotContains(t, sample.Containers[0].ReplicaKey, "pod-uid")
}

func TestMetricsReconciliationHandlesMissingDeletedTerminalAndInitContainers(t *testing.T) {
	t.Parallel()

	t.Run("missing Pod metrics keeps observations without usage", func(t *testing.T) {
		t.Parallel()
		reader := completeFakeReader()
		reader.metrics["apps"].Items = nil
		sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
		require.NoError(t, err)
		require.Len(t, sample.Containers, 2)
		require.Nil(t, sample.Containers[0].Usage.MilliCPU)
		require.Contains(t, sample.WarningCodes, "pod_metrics_missing")
	})

	t.Run("metrics for deleted Pod are unmatched", func(t *testing.T) {
		t.Parallel()
		reader := completeFakeReader()
		reader.metrics["apps"].Items[0].Name = "deleted-pod"
		sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
		require.NoError(t, err)
		require.Contains(t, sample.WarningCodes, "pod_metrics_missing")
		require.Contains(t, sample.WarningCodes, "pod_metrics_unmatched")
	})

	t.Run("terminal Pods do not create live observations", func(t *testing.T) {
		t.Parallel()
		reader := completeFakeReader()
		reader.pods["apps"].Items[0].Status.Phase = corev1.PodSucceeded
		sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
		require.NoError(t, err)
		require.Empty(t, sample.Containers)
		require.Empty(t, sample.PodSchedulerRequests)
		require.Contains(t, sample.WarningCodes, "pod_metrics_unmatched")
	})

	t.Run("unscheduled and nonready Pod retains scheduler evidence", func(t *testing.T) {
		t.Parallel()
		reader := completeFakeReader()
		pod := &reader.pods["apps"].Items[0]
		pod.Spec.NodeName = ""
		pod.Status.Conditions[0].Status = corev1.ConditionFalse
		for index := range pod.Status.ContainerStatuses {
			pod.Status.ContainerStatuses[index].Ready = false
		}
		reader.metrics["apps"].Items = nil
		sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
		require.NoError(t, err)
		require.Len(t, sample.PodSchedulerRequests, 1)
		require.Empty(t, sample.Containers[0].NodeName)
		require.NotContains(t, sample.WarningCodes, "container_metrics_missing")
	})

	t.Run("classic completed init usage is ignored while restartable init is live", func(t *testing.T) {
		t.Parallel()
		reader := completeFakeReader()
		always := corev1.ContainerRestartPolicyAlways
		pod := &reader.pods["apps"].Items[0]
		pod.Spec.InitContainers = []corev1.Container{
			{Name: "migrate", Resources: requests("10m", "8Mi")},
			{Name: "sidecar", RestartPolicy: &always, Resources: requests("15m", "16Mi")},
		}
		pod.Status.InitContainerStatuses = []corev1.ContainerStatus{
			{Name: "migrate", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Completed"}}},
			{Name: "sidecar", Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
		}
		reader.metrics["apps"].Items[0].Containers = append(reader.metrics["apps"].Items[0].Containers,
			metricsv1beta1.ContainerMetrics{Name: "migrate", Usage: list("9m", "7Mi")},
		)
		sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
		require.NoError(t, err)
		byName := make(map[string]ContainerObservation)
		for _, observation := range sample.Containers {
			byName[observation.ContainerName] = observation
		}
		require.Nil(t, byName["migrate"].Usage.MilliCPU)
		require.Contains(t, sample.WarningCodes, "container_metrics_missing")
	})
}

func TestCollectorRejectsWholeListAndDuplicateMetrics(t *testing.T) {
	t.Parallel()
	for _, fail := range []string{"namespace", "pods", "nodes", "deployments", "statefulsets", "daemonsets", "replicasets", "jobs", "cronjobs", "metrics"} {
		t.Run(fail, func(t *testing.T) {
			reader := completeFakeReader()
			reader.fail = fail
			_, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
			require.Error(t, err)
		})
	}
	t.Run("duplicate pod metrics", func(t *testing.T) {
		reader := completeFakeReader()
		reader.metrics["apps"].Items = append(reader.metrics["apps"].Items, reader.metrics["apps"].Items[0])
		_, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
		require.ErrorContains(t, err, "duplicate PodMetrics")
	})
	t.Run("duplicate container metrics", func(t *testing.T) {
		reader := completeFakeReader()
		reader.metrics["apps"].Items[0].Containers = append(reader.metrics["apps"].Items[0].Containers, reader.metrics["apps"].Items[0].Containers[0])
		_, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
		require.ErrorContains(t, err, "duplicate ContainerMetrics")
	})
}

func completeFakeReader() *fakeClusterReader {
	ready := true
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-0", UID: "pod-uid"}, Spec: corev1.PodSpec{
		NodeName: "node-a", Containers: []corev1.Container{{Name: "api", Resources: requests("100m", "128Mi")}, {Name: "missing", Resources: requests("50m", "64Mi")}},
	}, Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}, ContainerStatuses: []corev1.ContainerStatus{{Name: "api", Ready: ready, RestartCount: 2}, {Name: "missing", Ready: ready}}}}
	metrics := metricsv1beta1.PodMetrics{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-0"}, Containers: []metricsv1beta1.ContainerMetrics{
		{Name: "api", Usage: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("20m"), corev1.ResourceMemory: resource.MustParse("32Mi")}},
		{Name: "unmatched", Usage: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1m")}},
	}}
	rv := func() metav1.ListMeta { return metav1.ListMeta{ResourceVersion: "rv"} }
	return &fakeClusterReader{
		namespace: &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kube-system", UID: "cluster", ResourceVersion: "rv"}},
		pods:      map[string]*corev1.PodList{"apps": {ListMeta: rv(), Items: []corev1.Pod{pod}}},
		nodes: &corev1.NodeList{ListMeta: rv(), Items: []corev1.Node{{
			ObjectMeta: metav1.ObjectMeta{Name: "node-a", Labels: map[string]string{"vke.vultr.com/node-pool": "core", "kubernetes.io/hostname": "node-a", "secret": "hidden"}},
			Status:     corev1.NodeStatus{Allocatable: list("2", "4Gi"), Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}},
		}}},
		deployments: map[string]*appsv1.DeploymentList{"apps": {ListMeta: rv()}}, statefulSets: map[string]*appsv1.StatefulSetList{"apps": {ListMeta: rv()}}, daemonSets: map[string]*appsv1.DaemonSetList{"apps": {ListMeta: rv()}}, replicaSets: map[string]*appsv1.ReplicaSetList{"apps": {ListMeta: rv()}},
		jobs: map[string]*batchv1.JobList{"apps": {ListMeta: rv()}}, cronJobs: map[string]*batchv1.CronJobList{"apps": {ListMeta: rv()}}, metrics: map[string]*metricsv1beta1.PodMetricsList{"apps": {ListMeta: rv(), Items: []metricsv1beta1.PodMetrics{metrics}}},
	}
}
