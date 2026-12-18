package vkeprofile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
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
	"k8s.io/utils/clock"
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

func TestControllerInventoryCanonicalizesSynthesizedRuntimeAssignments(t *testing.T) {
	t.Parallel()
	controller := true
	base := corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Namespace: "apps", Name: "database-1", UID: "pod-1",
		OwnerReferences: []metav1.OwnerReference{{APIVersion: "postgresql.cnpg.io/v1", Kind: "Cluster", Name: "database", UID: "cluster-uid", Controller: &controller}},
	}, Spec: corev1.PodSpec{
		NodeName:   "node-a",
		Containers: []corev1.Container{{Name: "postgres", Resources: requests("500m", "1Gi")}},
		Volumes: []corev1.Volume{{Name: "pgdata", VolumeSource: corev1.VolumeSource{
			PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "database-1"},
		}}},
	}}
	second := *base.DeepCopy()
	second.Name, second.UID, second.Spec.NodeName = "database-2", "pod-2", "node-b"
	second.Spec.Volumes[0].PersistentVolumeClaim.ClaimName = "database-2"

	inventory := ProjectControllerInventory([]corev1.Pod{base, second}, nil, nil, nil, nil, nil, nil)
	require.Len(t, inventory.Controllers, 1)
	require.NotEmpty(t, inventory.Controllers[0].TemplateDigest)
	require.True(t, inventory.Controllers[0].Scheduling.HasPersistentVolume)
	require.NotContains(t, inventory.Controllers[0].Scheduling.UnsupportedRequired, "node_name")
	require.NotContains(t, inventory.WarningCodes, "owner_resolution_mixed_templates")

	changed := *second.DeepCopy()
	changed.Spec.Containers[0].Resources.Requests[corev1.ResourceCPU] = resource.MustParse("750m")
	inventory = ProjectControllerInventory([]corev1.Pod{base, changed}, nil, nil, nil, nil, nil, nil)
	require.Empty(t, inventory.Controllers[0].TemplateDigest)
	require.Contains(t, inventory.WarningCodes, "owner_resolution_mixed_templates")
}

func TestControllerInventoryEveryPodJoinsExactlyOneObservation(t *testing.T) {
	t.Parallel()
	controller := true
	owner := func(apiVersion, kind, name, uid string) metav1.OwnerReference {
		return metav1.OwnerReference{APIVersion: apiVersion, Kind: kind, Name: name, UID: types.UID(uid), Controller: &controller}
	}
	template := func(cpu string) corev1.PodTemplateSpec {
		return corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Resources: requests(cpu, "64Mi")}}}}
	}
	pod := func(name, uid string, ready bool, owners ...metav1.OwnerReference) corev1.Pod {
		status := corev1.ConditionFalse
		if ready {
			status = corev1.ConditionTrue
		}
		return corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: name, UID: types.UID(uid), OwnerReferences: owners}, Spec: template("999m").Spec, Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: status}}}}
	}
	one := int32(1)
	tests := []struct {
		name        string
		pods        []corev1.Pod
		deployments []appsv1.Deployment
		replicaSets []appsv1.ReplicaSet
		jobs        []batchv1.Job
		want        WorkloadRef
		wantDesired int32
		wantReady   int32
		wantCPU     int64
	}{
		{name: "missing immediate ReplicaSet", pods: []corev1.Pod{pod("api-old", "p1", true, owner("apps/v1", "ReplicaSet", "missing", "missing"))}, want: workloadRef("apps", "ReplicaSet", "missing"), wantDesired: 1, wantReady: 1, wantCPU: 999},
		{name: "missing immediate Job", pods: []corev1.Pod{pod("job-old", "p1", false, owner("batch/v1", "Job", "missing", "missing"))}, want: workloadRef("apps", "Job", "missing"), wantDesired: 1, wantReady: 0, wantCPU: 999},
		{name: "ambiguous owners fall back to Pod", pods: []corev1.Pod{pod("ambiguous", "p1", true, owner("apps/v1", "ReplicaSet", "a", "a"), owner("batch/v1", "Job", "b", "b"))}, want: workloadRef("apps", "Pod", "ambiguous"), wantDesired: 1, wantReady: 1, wantCPU: 999},
		{name: "unsupported reference falls back to Pod", pods: []corev1.Pod{pod("spoofed", "p1", true, owner("evil/v1", "ReplicaSet", "a", "a"))}, want: workloadRef("apps", "Pod", "spoofed"), wantDesired: 1, wantReady: 1, wantCPU: 999},
		{name: "stale direct owner falls back to Pod", pods: []corev1.Pod{pod("stale", "p1", true, owner("apps/v1", "Deployment", "api", "old"))}, deployments: []appsv1.Deployment{{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api", UID: "new"}, Spec: appsv1.DeploymentSpec{Template: template("100m")}}}, want: workloadRef("apps", "Pod", "stale"), wantDesired: 1, wantReady: 1, wantCPU: 999},
		{name: "missing top parent uses intermediate template", pods: []corev1.Pod{pod("api-rs-1", "p1", true, owner("apps/v1", "ReplicaSet", "api-rs", "rs"))}, replicaSets: []appsv1.ReplicaSet{{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-rs", UID: "rs", OwnerReferences: []metav1.OwnerReference{owner("apps/v1", "Deployment", "gone", "gone")}}, Spec: appsv1.ReplicaSetSpec{Replicas: &one, Template: template("100m")}}}, want: workloadRef("apps", "ReplicaSet", "api-rs"), wantDesired: 1, wantReady: 0, wantCPU: 100},
		{name: "missing CronJob parent uses Job template", pods: []corev1.Pod{pod("backup-1", "p1", true, owner("batch/v1", "Job", "backup", "job"))}, jobs: []batchv1.Job{{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "backup", UID: "job", OwnerReferences: []metav1.OwnerReference{owner("batch/v1", "CronJob", "gone", "gone")}}, Spec: batchv1.JobSpec{Parallelism: &one, Template: template("100m")}}}, want: workloadRef("apps", "Job", "backup"), wantDesired: 1, wantReady: 0, wantCPU: 100},
		{name: "unknown owner aggregates desired and ready", pods: []corev1.Pod{pod("widget-a", "p1", true, owner("example/v1", "Widget", "widget", "widget")), pod("widget-b", "p2", false, owner("example/v1", "Widget", "widget", "widget"))}, want: workloadRef("apps", "Widget", "widget"), wantDesired: 2, wantReady: 1, wantCPU: 999},
		{name: "exact Deployment join does not duplicate observation", pods: []corev1.Pod{pod("api-rs-1", "p1", true, owner("apps/v1", "ReplicaSet", "api-rs", "rs"))}, deployments: []appsv1.Deployment{{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api", UID: "dep"}, Spec: appsv1.DeploymentSpec{Replicas: &one, Template: template("100m")}}}, replicaSets: []appsv1.ReplicaSet{{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-rs", UID: "rs", OwnerReferences: []metav1.OwnerReference{owner("apps/v1", "Deployment", "api", "dep")}}, Spec: appsv1.ReplicaSetSpec{Replicas: &one, Template: template("100m")}}}, want: workloadRef("apps", "Deployment", "api"), wantDesired: 1, wantReady: 0, wantCPU: 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inventory := ProjectControllerInventory(tt.pods, tt.deployments, nil, nil, tt.replicaSets, tt.jobs, nil)
			counts := make(map[WorkloadRef]int)
			var joined ControllerObservation
			for _, observation := range inventory.Controllers {
				counts[observation.Workload]++
				if observation.Workload == tt.want {
					joined = observation
				}
			}
			for _, candidate := range tt.pods {
				ref, found := inventory.PodWorkloads[types.NamespacedName{Namespace: candidate.Namespace, Name: candidate.Name}]
				require.True(t, found)
				require.Equal(t, 1, counts[ref], "Pod %s must join exactly one controller observation", candidate.Name)
			}
			require.Equal(t, tt.wantDesired, joined.Desired)
			require.Equal(t, tt.wantReady, joined.Ready)
			require.Equal(t, tt.wantCPU, *joined.Containers[0].Requests.MilliCPU)
		})
	}
}

func TestControllerInventoryDeploymentDefaultsToOneReplica(t *testing.T) {
	t.Parallel()
	inventory := ProjectControllerInventory(nil, []appsv1.Deployment{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "defaulted"},
		Spec:       appsv1.DeploymentSpec{Replicas: nil, Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}}},
	}}, nil, nil, nil, nil, nil)
	require.Len(t, inventory.Controllers, 1)
	require.Equal(t, int32(1), inventory.Controllers[0].Desired)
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

func TestCollectorTopologyIncludesControllerTemplatesWithoutPods(t *testing.T) {
	t.Parallel()
	reader := completeFakeReader()
	reader.pods["apps"].Items = nil
	reader.metrics["apps"].Items = nil
	zero := int32(0)
	reader.deployments["apps"].Items = []appsv1.Deployment{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "scaled-zero"},
		Spec:       appsv1.DeploymentSpec{Replicas: &zero, Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}, NodeSelector: map[string]string{"deployment-zone": "a"}}}},
	}}
	reader.cronJobs["apps"].Items = []batchv1.CronJob{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "inactive"},
		Spec:       batchv1.CronJobSpec{Suspend: boolPtr(true), JobTemplate: batchv1.JobTemplateSpec{Spec: batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "job"}}, NodeSelector: map[string]string{"cron-rack": "r1"}}}}}},
	}}
	reader.jobs["apps"].Items = []batchv1.Job{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "retained-without-pods"},
		Spec:       batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "job"}}, NodeSelector: map[string]string{"job-region": "mel"}}}},
	}}
	reader.statefulSets["apps"].Items = []appsv1.StatefulSet{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "controller-only"},
		Spec:       appsv1.StatefulSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "db"}}, TopologySpreadConstraints: []corev1.TopologySpreadConstraint{{TopologyKey: "stateful-host"}}}}},
	}}
	reader.nodes.Items[0].Labels = map[string]string{
		nodePoolLabel: "core", hostnameLabel: "node-a", "deployment-zone": "a", "cron-rack": "r1", "job-region": "mel", "stateful-host": "h1", "unrelated": "must-not-leak",
	}

	sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{
		hostnameLabel: "node-a", "deployment-zone": "a", "cron-rack": "r1", "job-region": "mel", "stateful-host": "h1",
	}, sample.Nodes[0].Topology)
	require.NotContains(t, sample.Nodes[0].Topology, "unrelated")
}

func TestSchedulingVolumesAreCanonicalAndConservative(t *testing.T) {
	t.Parallel()
	persistent := []struct {
		name   string
		source corev1.VolumeSource
	}{
		{"pvc", corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data"}}},
		{"ephemeral", corev1.VolumeSource{Ephemeral: &corev1.EphemeralVolumeSource{}}},
		{"csi", corev1.VolumeSource{CSI: &corev1.CSIVolumeSource{Driver: "disk.csi.example"}}},
		{"hostPath", corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/var/lib/data"}}},
		{"gcePersistentDisk", corev1.VolumeSource{GCEPersistentDisk: &corev1.GCEPersistentDiskVolumeSource{PDName: "disk"}}},
		{"awsElasticBlockStore", corev1.VolumeSource{AWSElasticBlockStore: &corev1.AWSElasticBlockStoreVolumeSource{VolumeID: "vol"}}},
		{"nfs", corev1.VolumeSource{NFS: &corev1.NFSVolumeSource{Server: "nfs", Path: "/data"}}},
		{"iscsi", corev1.VolumeSource{ISCSI: &corev1.ISCSIVolumeSource{TargetPortal: "portal", IQN: "iqn", Lun: 1}}},
		{"glusterfs", corev1.VolumeSource{Glusterfs: &corev1.GlusterfsVolumeSource{EndpointsName: "gluster", Path: "data"}}},
		{"rbd", corev1.VolumeSource{RBD: &corev1.RBDVolumeSource{RBDImage: "image"}}},
		{"flexVolume", corev1.VolumeSource{FlexVolume: &corev1.FlexVolumeSource{Driver: "driver"}}},
		{"cinder", corev1.VolumeSource{Cinder: &corev1.CinderVolumeSource{VolumeID: "volume"}}},
		{"cephfs", corev1.VolumeSource{CephFS: &corev1.CephFSVolumeSource{Path: "/ceph"}}},
		{"flocker", corev1.VolumeSource{Flocker: &corev1.FlockerVolumeSource{DatasetName: "dataset"}}},
		{"fc", corev1.VolumeSource{FC: &corev1.FCVolumeSource{WWIDs: []string{"b", "a"}}}},
		{"azureFile", corev1.VolumeSource{AzureFile: &corev1.AzureFileVolumeSource{ShareName: "share", SecretName: "must-not-be-canonicalized"}}},
		{"vsphere", corev1.VolumeSource{VsphereVolume: &corev1.VsphereVirtualDiskVolumeSource{VolumePath: "disk.vmdk"}}},
		{"quobyte", corev1.VolumeSource{Quobyte: &corev1.QuobyteVolumeSource{Registry: "registry", Volume: "volume"}}},
		{"azureDisk", corev1.VolumeSource{AzureDisk: &corev1.AzureDiskVolumeSource{DataDiskURI: "uri", DiskName: "disk"}}},
		{"photon", corev1.VolumeSource{PhotonPersistentDisk: &corev1.PhotonPersistentDiskVolumeSource{PdID: "pd"}}},
		{"portworx", corev1.VolumeSource{PortworxVolume: &corev1.PortworxVolumeSource{VolumeID: "volume"}}},
		{"scaleio", corev1.VolumeSource{ScaleIO: &corev1.ScaleIOVolumeSource{VolumeName: "volume"}}},
		{"storageos", corev1.VolumeSource{StorageOS: &corev1.StorageOSVolumeSource{VolumeName: "volume", VolumeNamespace: "storage"}}},
	}
	base := corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}
	baseDigest := templateDigest(&base)
	for _, tt := range persistent {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			spec := *base.DeepCopy()
			spec.Volumes = []corev1.Volume{{Name: "data", VolumeSource: tt.source}}
			digest := templateDigest(&spec)
			require.NotEqual(t, baseDigest, digest)
			require.True(t, projectScheduling(&spec).HasPersistentVolume)
		})
	}
	irrelevant := []corev1.VolumeSource{
		{EmptyDir: &corev1.EmptyDirVolumeSource{}}, {ConfigMap: &corev1.ConfigMapVolumeSource{}},
		{Secret: &corev1.SecretVolumeSource{SecretName: "secret"}}, {Projected: &corev1.ProjectedVolumeSource{}},
		{DownwardAPI: &corev1.DownwardAPIVolumeSource{}},
	}
	for index, source := range irrelevant {
		spec := *base.DeepCopy()
		spec.Volumes = []corev1.Volume{{Name: "irrelevant", VolumeSource: source}}
		require.Equal(t, baseDigest, templateDigest(&spec), "irrelevant volume %d", index)
		require.False(t, projectScheduling(&spec).HasPersistentVolume)
	}
	first := *base.DeepCopy()
	first.Volumes = []corev1.Volume{{Name: "data", VolumeSource: persistent[0].source}, {Name: "disk", VolumeSource: persistent[2].source}}
	second := *base.DeepCopy()
	second.Volumes = []corev1.Volume{{Name: "disk", VolumeSource: persistent[2].source}, {Name: "data", VolumeSource: persistent[0].source}}
	require.Equal(t, templateDigest(&first), templateDigest(&second), "volume declaration order is not semantically relevant")
}

func TestTemplateDigestSchedulingSensitivityAndCanonicalInvariance(t *testing.T) {
	t.Parallel()
	always := corev1.ContainerRestartPolicyAlways
	base := corev1.PodSpec{
		Containers:                []corev1.Container{{Name: "b", Resources: requests("20m", "20Mi")}, {Name: "a", Resources: requests("10m", "10Mi")}},
		InitContainers:            []corev1.Container{{Name: "first", Resources: requests("1m", "1Mi")}, {Name: "sidecar", RestartPolicy: &always, Resources: requests("2m", "2Mi")}},
		Resources:                 &corev1.ResourceRequirements{Requests: list("100m", "100Mi")},
		NodeSelector:              map[string]string{"zone": "a", "disk": "ssd"},
		Tolerations:               []corev1.Toleration{{Key: "b", Operator: corev1.TolerationOpExists}, {Key: "a", Value: "one"}},
		TopologySpreadConstraints: []corev1.TopologySpreadConstraint{{TopologyKey: "zone", MaxSkew: 1, WhenUnsatisfiable: corev1.DoNotSchedule}, {TopologyKey: hostnameLabel, MaxSkew: 2, WhenUnsatisfiable: corev1.ScheduleAnyway}},
		Affinity: &corev1.Affinity{
			NodeAffinity: &corev1.NodeAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{
					{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "zone", Operator: corev1.NodeSelectorOpIn, Values: []string{"b", "a"}}, {Key: "disk", Operator: corev1.NodeSelectorOpExists}}},
					{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "gpu", Operator: corev1.NodeSelectorOpDoesNotExist}}},
				}},
				PreferredDuringSchedulingIgnoredDuringExecution: []corev1.PreferredSchedulingTerm{{Weight: 2, Preference: corev1.NodeSelectorTerm{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "preferred-b", Operator: corev1.NodeSelectorOpExists}}}}, {Weight: 1, Preference: corev1.NodeSelectorTerm{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "preferred-a", Operator: corev1.NodeSelectorOpExists}}}}},
			},
			PodAffinity:     &corev1.PodAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{TopologyKey: "rack"}, {TopologyKey: "building"}}, PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{{Weight: 1, PodAffinityTerm: corev1.PodAffinityTerm{TopologyKey: "region"}}, {Weight: 2, PodAffinityTerm: corev1.PodAffinityTerm{TopologyKey: "campus"}}}},
			PodAntiAffinity: &corev1.PodAntiAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{TopologyKey: hostnameLabel}, {TopologyKey: "failure-domain"}}, PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{{Weight: 2, PodAffinityTerm: corev1.PodAffinityTerm{TopologyKey: "zone"}}, {Weight: 1, PodAffinityTerm: corev1.PodAffinityTerm{TopologyKey: "region"}}}},
		},
		Volumes: []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data"}}}},
	}
	digest := templateDigest(&base)

	reordered := *base.DeepCopy()
	reordered.Containers[0], reordered.Containers[1] = reordered.Containers[1], reordered.Containers[0]
	reordered.Tolerations[0], reordered.Tolerations[1] = reordered.Tolerations[1], reordered.Tolerations[0]
	reordered.TopologySpreadConstraints[0], reordered.TopologySpreadConstraints[1] = reordered.TopologySpreadConstraints[1], reordered.TopologySpreadConstraints[0]
	reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0], reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[1] = reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[1], reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0]
	reordered.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution[0], reordered.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution[1] = reordered.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution[1], reordered.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution[0]
	reordered.Affinity.PodAffinity.RequiredDuringSchedulingIgnoredDuringExecution[0], reordered.Affinity.PodAffinity.RequiredDuringSchedulingIgnoredDuringExecution[1] = reordered.Affinity.PodAffinity.RequiredDuringSchedulingIgnoredDuringExecution[1], reordered.Affinity.PodAffinity.RequiredDuringSchedulingIgnoredDuringExecution[0]
	reordered.Affinity.PodAffinity.PreferredDuringSchedulingIgnoredDuringExecution[0], reordered.Affinity.PodAffinity.PreferredDuringSchedulingIgnoredDuringExecution[1] = reordered.Affinity.PodAffinity.PreferredDuringSchedulingIgnoredDuringExecution[1], reordered.Affinity.PodAffinity.PreferredDuringSchedulingIgnoredDuringExecution[0]
	reordered.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution[0], reordered.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution[1] = reordered.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution[1], reordered.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution[0]
	reordered.Affinity.PodAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution[0], reordered.Affinity.PodAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution[1] = reordered.Affinity.PodAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution[1], reordered.Affinity.PodAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution[0]
	require.Equal(t, digest, templateDigest(&reordered), "unordered scheduling declarations must hash canonically")

	sensitivities := map[string]func(*corev1.PodSpec){
		"init restart policy": func(spec *corev1.PodSpec) { spec.InitContainers[1].RestartPolicy = nil },
		"init semantic order": func(spec *corev1.PodSpec) {
			spec.InitContainers[0], spec.InitContainers[1] = spec.InitContainers[1], spec.InitContainers[0]
		},
		"pod resources": func(spec *corev1.PodSpec) { spec.Resources.Requests[corev1.ResourceCPU] = resource.MustParse("101m") },
		"required node affinity": func(spec *corev1.PodSpec) {
			spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0].MatchExpressions[0].Key = "changed"
		},
		"preferred node affinity": func(spec *corev1.PodSpec) {
			spec.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution[0].Weight++
		},
		"required pod affinity": func(spec *corev1.PodSpec) {
			spec.Affinity.PodAffinity.RequiredDuringSchedulingIgnoredDuringExecution[0].TopologyKey = "changed"
		},
		"preferred pod affinity": func(spec *corev1.PodSpec) {
			spec.Affinity.PodAffinity.PreferredDuringSchedulingIgnoredDuringExecution[0].Weight++
		},
		"required pod anti-affinity": func(spec *corev1.PodSpec) {
			spec.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution[0].TopologyKey = "changed"
		},
		"preferred pod anti-affinity": func(spec *corev1.PodSpec) {
			spec.Affinity.PodAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution[0].Weight++
		},
		"topology spread": func(spec *corev1.PodSpec) { spec.TopologySpreadConstraints[0].MaxSkew++ },
		"toleration":      func(spec *corev1.PodSpec) { spec.Tolerations[0].Effect = corev1.TaintEffectNoExecute },
		"volume":          func(spec *corev1.PodSpec) { spec.Volumes[0].PersistentVolumeClaim.ClaimName = "other" },
	}
	for name, mutate := range sensitivities {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			changed := *base.DeepCopy()
			mutate(&changed)
			require.NotEqual(t, digest, templateDigest(&changed))
		})
	}
}

func TestTemplateDigestCanonicalizesEphemeralVolumeSelectors(t *testing.T) {
	t.Parallel()
	storageClass := "fast"
	volumeMode := corev1.PersistentVolumeFilesystem
	apiGroup := "snapshot.storage.k8s.io"
	selector := func(reverse bool) *metav1.LabelSelector {
		labels := make(map[string]string, 2)
		if reverse {
			labels["zone"] = "a"
			labels["disk"] = "ssd"
		} else {
			labels["disk"] = "ssd"
			labels["zone"] = "a"
		}
		expressions := []metav1.LabelSelectorRequirement{
			{Key: "region", Operator: metav1.LabelSelectorOpIn, Values: []string{"mel", "syd"}},
			{Key: "tier", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"cold", "archive"}},
		}
		if reverse {
			expressions[0].Values[0], expressions[0].Values[1] = expressions[0].Values[1], expressions[0].Values[0]
			expressions[1].Values[0], expressions[1].Values[1] = expressions[1].Values[1], expressions[1].Values[0]
			expressions[0], expressions[1] = expressions[1], expressions[0]
		}
		return &metav1.LabelSelector{MatchLabels: labels, MatchExpressions: expressions}
	}
	spec := func(reverse bool) corev1.PodSpec {
		claim := corev1.PersistentVolumeClaimSpec{
			AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany, corev1.ReadWriteOnce},
			Selector:         selector(reverse),
			Resources:        corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}},
			StorageClassName: &storageClass,
			VolumeMode:       &volumeMode,
			DataSource:       &corev1.TypedLocalObjectReference{APIGroup: &apiGroup, Kind: "VolumeSnapshot", Name: "seed"},
		}
		return corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}, Volumes: []corev1.Volume{{
			Name: "scratch", VolumeSource: corev1.VolumeSource{Ephemeral: &corev1.EphemeralVolumeSource{
				VolumeClaimTemplate: &corev1.PersistentVolumeClaimTemplate{Spec: claim},
			}},
		}}}
	}
	base := spec(false)
	reordered := spec(true)
	reordered.Volumes[0].Ephemeral.VolumeClaimTemplate.Spec.AccessModes[0], reordered.Volumes[0].Ephemeral.VolumeClaimTemplate.Spec.AccessModes[1] = reordered.Volumes[0].Ephemeral.VolumeClaimTemplate.Spec.AccessModes[1], reordered.Volumes[0].Ephemeral.VolumeClaimTemplate.Spec.AccessModes[0]
	require.Equal(t, templateDigest(&base), templateDigest(&reordered), "unordered PVC selector and access mode declarations must hash identically")

	sensitivities := map[string]func(*corev1.PersistentVolumeClaimSpec){
		"selector key": func(claim *corev1.PersistentVolumeClaimSpec) { claim.Selector.MatchExpressions[0].Key = "changed" },
		"selector operator": func(claim *corev1.PersistentVolumeClaimSpec) {
			claim.Selector.MatchExpressions[0].Operator = metav1.LabelSelectorOpExists
		},
		"selector value": func(claim *corev1.PersistentVolumeClaimSpec) {
			claim.Selector.MatchExpressions[0].Values[0] = "changed"
		},
		"storage class": func(claim *corev1.PersistentVolumeClaimSpec) { value := "slow"; claim.StorageClassName = &value },
		"access modes": func(claim *corev1.PersistentVolumeClaimSpec) {
			claim.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadOnlyMany}
		},
		"resources": func(claim *corev1.PersistentVolumeClaimSpec) {
			claim.Resources.Requests[corev1.ResourceStorage] = resource.MustParse("20Gi")
		},
		"volume mode": func(claim *corev1.PersistentVolumeClaimSpec) {
			value := corev1.PersistentVolumeBlock
			claim.VolumeMode = &value
		},
		"data source": func(claim *corev1.PersistentVolumeClaimSpec) { claim.DataSource.Name = "other-seed" },
	}
	baseDigest := templateDigest(&base)
	for name, mutate := range sensitivities {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			changed := spec(false)
			mutate(&changed.Volumes[0].Ephemeral.VolumeClaimTemplate.Spec)
			require.NotEqual(t, baseDigest, templateDigest(&changed))
		})
	}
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

type rejectSpyReader struct{ calls int }

func (r *rejectSpyReader) called() error { r.calls++; return errors.New("reader must not be called") }
func (r *rejectSpyReader) GetNamespace(context.Context, string) (*corev1.Namespace, error) {
	return nil, r.called()
}
func (r *rejectSpyReader) ListPods(context.Context, string, metav1.ListOptions) (*corev1.PodList, error) {
	return nil, r.called()
}
func (r *rejectSpyReader) ListNodes(context.Context, metav1.ListOptions) (*corev1.NodeList, error) {
	return nil, r.called()
}
func (r *rejectSpyReader) ListDeployments(context.Context, string, metav1.ListOptions) (*appsv1.DeploymentList, error) {
	return nil, r.called()
}
func (r *rejectSpyReader) ListStatefulSets(context.Context, string, metav1.ListOptions) (*appsv1.StatefulSetList, error) {
	return nil, r.called()
}
func (r *rejectSpyReader) ListDaemonSets(context.Context, string, metav1.ListOptions) (*appsv1.DaemonSetList, error) {
	return nil, r.called()
}
func (r *rejectSpyReader) ListReplicaSets(context.Context, string, metav1.ListOptions) (*appsv1.ReplicaSetList, error) {
	return nil, r.called()
}
func (r *rejectSpyReader) ListJobs(context.Context, string, metav1.ListOptions) (*batchv1.JobList, error) {
	return nil, r.called()
}
func (r *rejectSpyReader) ListCronJobs(context.Context, string, metav1.ListOptions) (*batchv1.CronJobList, error) {
	return nil, r.called()
}
func (r *rejectSpyReader) ListPodMetrics(context.Context, string, metav1.ListOptions) (*metricsv1beta1.PodMetricsList, error) {
	return nil, r.called()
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

func TestCollectionGenerationIsExactAndOrderInvariant(t *testing.T) {
	t.Parallel()
	versions := []resourceVersion{{path: "/z", version: "3"}, {path: "/a", version: "1"}, {path: "/m", version: "2"}}
	got, err := collectionGeneration(versions)
	require.NoError(t, err)
	hash := sha256.New()
	for _, line := range []string{"/a\x001\n", "/m\x002\n", "/z\x003\n"} {
		_, _ = hash.Write([]byte(line))
	}
	require.Equal(t, "sha256:"+hex.EncodeToString(hash.Sum(nil)), got)
	reversed := []resourceVersion{{path: "/m", version: "2"}, {path: "/z", version: "3"}, {path: "/a", version: "1"}}
	second, err := collectionGeneration(reversed)
	require.NoError(t, err)
	require.Equal(t, got, second)
}

func TestCollectorAcceptsUnversionedPodMetricsList(t *testing.T) {
	t.Parallel()
	reader := completeFakeReader()
	reader.metrics["apps"].ResourceVersion = ""

	sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
	require.NoError(t, err)

	versions := namespaceResourceVersions("apps", "rv", "rv", "rv", "rv", "rv", "rv", "rv", "unversioned")
	versions = append(versions,
		resourceVersion{path: "/api/v1/namespaces/kube-system", version: "rv"},
		resourceVersion{path: "/api/v1/nodes", version: "rv"},
	)
	wantGeneration, err := collectionGeneration(versions)
	require.NoError(t, err)
	require.Equal(t, wantGeneration, sample.CollectionGeneration)
}

func TestCollectorHeaderSortingAndPrivacy(t *testing.T) {
	t.Parallel()
	reader := completeFakeReader()
	basePod := reader.pods["apps"].Items[0]
	basePod.Name, basePod.UID, basePod.Spec.NodeName = "z-pod", "raw-z-uid", "z-node"
	basePod.Spec.Containers = []corev1.Container{{Name: "z-container", Image: "private.registry/forbidden:tag", Env: []corev1.EnvVar{{Name: "TOKEN", Value: "raw-secret"}}, Command: []string{"forbidden-command"}, Args: []string{"forbidden-arg"}, Resources: requests("10m", "10Mi")}, {Name: "a-container", Resources: requests("20m", "20Mi")}}
	basePod.Labels = map[string]string{"forbidden-label": "raw-label-value"}
	basePod.Annotations = map[string]string{"forbidden-annotation": "raw-annotation-value"}
	basePod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "z-container", Ready: true}, {Name: "a-container", Ready: true}}
	secondPod := *basePod.DeepCopy()
	secondPod.Name, secondPod.UID, secondPod.Spec.NodeName = "a-pod", "raw-a-uid", "a-node"
	reader.pods["apps"].Items = []corev1.Pod{basePod, secondPod}
	metricFor := func(podName string) metricsv1beta1.PodMetrics {
		return metricsv1beta1.PodMetrics{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: podName}, Containers: []metricsv1beta1.ContainerMetrics{{Name: "z-container", Usage: list("1m", "1Mi")}, {Name: "a-container", Usage: list("2m", "2Mi")}}}
	}
	reader.metrics["apps"].Items = []metricsv1beta1.PodMetrics{metricFor("z-pod"), metricFor("a-pod")}
	reader.nodes.Items = []corev1.Node{
		{ObjectMeta: metav1.ObjectMeta{Name: "z-node", Labels: map[string]string{hostnameLabel: "z-node", nodePoolLabel: "core"}}, Status: corev1.NodeStatus{Allocatable: list("2", "4Gi")}},
		{ObjectMeta: metav1.ObjectMeta{Name: "a-node", Labels: map[string]string{hostnameLabel: "a-node", nodePoolLabel: "core"}}, Status: corev1.NodeStatus{Allocatable: list("2", "4Gi")}},
	}
	one := int32(1)
	template := corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "z"}, {Name: "a"}}}}
	reader.deployments["apps"].Items = []appsv1.Deployment{
		{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "z-deployment"}, Spec: appsv1.DeploymentSpec{Replicas: &one, Template: template}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "a-deployment"}, Spec: appsv1.DeploymentSpec{Replicas: &one, Template: template}},
	}
	location := time.FixedZone("AEST", 10*60*60)
	start := time.Date(2026, 8, 9, 12, 0, 0, 0, location)
	end := start.Add(1500 * time.Millisecond)
	sequence := &sequenceClock{Clock: clock.RealClock{}, times: []time.Time{start, end}}
	addEmptyNamespace(reader, "z")
	sample, err := (Collector{Reader: reader, Clock: sequence, Header: SampleHeader{IntervalSeconds: 60}}).Collect(context.Background(), []string{"z", "apps", "apps"})
	require.NoError(t, err)
	require.Equal(t, []string{"apps", "z"}, sample.Header.NamespaceScope)
	require.Equal(t, start.UTC(), sample.Header.CollectionStartedAt)
	require.Equal(t, end.UTC(), sample.Header.CollectionEndsAt)
	require.Equal(t, end.UTC(), sample.ObservedAt)
	require.Equal(t, int64(1500), sample.CollectionDurationMillis)

	controllerOrder := make([]string, 0, len(sample.Controllers))
	for _, observation := range sample.Controllers {
		controllerOrder = append(controllerOrder, fmt.Sprintf("%s/%s/%s", observation.Workload.Namespace, observation.Workload.ControllerKind, observation.Workload.ControllerName))
		names := make([]string, 0, len(observation.Containers))
		for _, container := range observation.Containers {
			names = append(names, container.Name+"/"+container.Type)
		}
		require.True(t, sort.StringsAreSorted(names), "controller containers: %v", names)
	}
	require.True(t, sort.StringsAreSorted(controllerOrder), controllerOrder)
	containerOrder := make([]string, 0, len(sample.Containers))
	for _, observation := range sample.Containers {
		containerOrder = append(containerOrder, fmt.Sprintf("%s/%s/%s/%s/%s/%s", observation.Workload.Namespace, observation.Workload.ControllerKind, observation.Workload.ControllerName, observation.ContainerName, observation.ReplicaKey, observation.NodeName))
	}
	require.True(t, sort.StringsAreSorted(containerOrder), containerOrder)
	requestOrder := make([]string, 0, len(sample.PodSchedulerRequests))
	for _, request := range sample.PodSchedulerRequests {
		requestOrder = append(requestOrder, fmt.Sprintf("%s/%s/%s/%s", request.Workload.Namespace, request.Workload.ControllerKind, request.Workload.ControllerName, request.ReplicaKey))
	}
	require.True(t, sort.StringsAreSorted(requestOrder), requestOrder)
	require.Equal(t, []string{"a-node", "z-node"}, []string{sample.Nodes[0].Name, sample.Nodes[1].Name})

	encoded, err := json.Marshal(sample)
	require.NoError(t, err)
	text := string(encoded)
	for _, forbidden := range []string{"raw-z-uid", "raw-a-uid", "private.registry", "raw-secret", "forbidden-command", "forbidden-arg", "raw-label-value", "raw-annotation-value"} {
		require.NotContains(t, text, forbidden)
	}
	var document any
	require.NoError(t, json.Unmarshal(encoded, &document))
	assertNoForbiddenJSONKeys(t, document, map[string]bool{"uid": true, "pod_name": true, "image": true, "env": true, "command": true, "args": true, "annotations": true, "labels": true})
}

func TestCollectorRejectsInvalidNamespaceScopeWithoutReaderCalls(t *testing.T) {
	t.Parallel()
	for _, scope := range [][]string{nil, {}, {""}, {"   "}, {"UPPER"}, {"bad_name"}, {"-leading"}, {strings.Repeat("a", 64)}, {"*", "apps"}, {"*", "*"}} {
		reader := &rejectSpyReader{}
		_, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), scope)
		require.Error(t, err, scope)
		require.Zero(t, reader.calls, scope)
	}
}

func TestCollectorAllNamespaceScopeUsesClusterListsAndPaths(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 5, 2, 3, 4, 0, time.UTC)
	reader := completeFakeReader()
	basePod := reader.pods["apps"].Items[0]
	secondPod := *basePod.DeepCopy()
	secondPod.Namespace = "system"
	secondPod.Name = "api-system"
	secondPod.UID = "pod-system-uid"
	secondMetric := *reader.metrics["apps"].Items[0].DeepCopy()
	secondMetric.Namespace = "system"
	secondMetric.Name = secondPod.Name
	rv := metav1.ListMeta{ResourceVersion: "rv"}
	reader.pods[""] = &corev1.PodList{ListMeta: rv, Items: []corev1.Pod{basePod, secondPod}}
	reader.deployments[""] = &appsv1.DeploymentList{ListMeta: rv}
	reader.statefulSets[""] = &appsv1.StatefulSetList{ListMeta: rv}
	reader.daemonSets[""] = &appsv1.DaemonSetList{ListMeta: rv}
	reader.replicaSets[""] = &appsv1.ReplicaSetList{ListMeta: rv}
	reader.jobs[""] = &batchv1.JobList{ListMeta: rv}
	reader.cronJobs[""] = &batchv1.CronJobList{ListMeta: rv}
	reader.metrics[""] = &metricsv1beta1.PodMetricsList{ListMeta: rv, Items: []metricsv1beta1.PodMetrics{reader.metrics["apps"].Items[0], secondMetric}}

	sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(now), Header: SampleHeader{IntervalSeconds: 60}}).Collect(context.Background(), []string{"*"})
	require.NoError(t, err)
	require.Equal(t, []string{"*"}, sample.Header.NamespaceScope)
	require.Len(t, sample.PodSchedulerRequests, 2)

	paths := []string{
		"/api/v1/namespaces/kube-system", "/api/v1/nodes", "/api/v1/pods",
		"/apis/apps/v1/deployments", "/apis/apps/v1/statefulsets", "/apis/apps/v1/daemonsets", "/apis/apps/v1/replicasets",
		"/apis/batch/v1/jobs", "/apis/batch/v1/cronjobs", "/apis/metrics.k8s.io/v1beta1/pods",
	}
	versions := make([]resourceVersion, 0, len(paths))
	for _, path := range paths {
		versions = append(versions, resourceVersion{path: path, version: "rv"})
	}
	wantGeneration, err := collectionGeneration(versions)
	require.NoError(t, err)
	require.Equal(t, wantGeneration, sample.CollectionGeneration)
}

func TestCollectorAllNamespaceMetricsRequireNamespace(t *testing.T) {
	t.Parallel()
	reader := completeFakeReader()
	rv := metav1.ListMeta{ResourceVersion: "rv"}
	reader.pods[""] = &corev1.PodList{ListMeta: rv}
	reader.deployments[""] = &appsv1.DeploymentList{ListMeta: rv}
	reader.statefulSets[""] = &appsv1.StatefulSetList{ListMeta: rv}
	reader.daemonSets[""] = &appsv1.DaemonSetList{ListMeta: rv}
	reader.replicaSets[""] = &appsv1.ReplicaSetList{ListMeta: rv}
	reader.jobs[""] = &batchv1.JobList{ListMeta: rv}
	reader.cronJobs[""] = &batchv1.CronJobList{ListMeta: rv}
	metric := reader.metrics["apps"].Items[0]
	metric.Namespace = ""
	reader.metrics[""] = &metricsv1beta1.PodMetricsList{ListMeta: rv, Items: []metricsv1beta1.PodMetrics{metric}}
	_, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now()), Header: SampleHeader{IntervalSeconds: 60}}).Collect(context.Background(), []string{"*"})
	require.ErrorContains(t, err, "nonempty namespace")
}

func TestCollectorDoesNotMutateSharedNamespaceScope(t *testing.T) {
	shared := []string{"z", "apps", "z"}
	original := slices.Clone(shared)
	reader := completeFakeReader()
	addEmptyNamespace(reader, "z")
	_, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), shared)
	require.NoError(t, err)
	require.Equal(t, original, shared)
}

func TestSchedulingProjectionFailsClosedForHardConstraints(t *testing.T) {
	t.Parallel()
	requiredNodes := func(terms []corev1.NodeSelectorTerm) corev1.PodSpec {
		return corev1.PodSpec{Affinity: &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: terms},
		}}}
	}
	tests := []struct {
		name string
		spec corev1.PodSpec
		want string
	}{
		{"required Pod affinity", corev1.PodSpec{Affinity: &corev1.Affinity{PodAffinity: &corev1.PodAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{TopologyKey: "zone"}}}}}, "required_pod_affinity"},
		{"non-host required anti-affinity", corev1.PodSpec{Affinity: &corev1.Affinity{PodAntiAffinity: &corev1.PodAntiAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{TopologyKey: "zone"}}}}}, "required_pod_anti_affinity"},
		{"unsupported hard spread", corev1.PodSpec{TopologySpreadConstraints: []corev1.TopologySpreadConstraint{{TopologyKey: "zone", MaxSkew: 1, WhenUnsatisfiable: corev1.DoNotSchedule}}}, "topology_spread_do_not_schedule"},
		{"empty required selector", requiredNodes(nil), "empty_required_node_selector"},
		{"empty required term", requiredNodes([]corev1.NodeSelectorTerm{{}}), "empty_required_node_term"},
		{"unknown operator", requiredNodes([]corev1.NodeSelectorTerm{{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "disk", Operator: corev1.NodeSelectorOperator("Unknown")}}}}), "invalid_node_selector_operator"},
		{"empty In values", requiredNodes([]corev1.NodeSelectorTerm{{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "disk", Operator: corev1.NodeSelectorOpIn}}}}), "invalid_node_selector_expression"},
		{"numeric operator unsupported", requiredNodes([]corev1.NodeSelectorTerm{{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "generation", Operator: corev1.NodeSelectorOpGt, Values: []string{"2"}}}}}), "unsupported_node_selector_operator"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			projection := projectScheduling(&tt.spec)
			require.Contains(t, projection.UnsupportedRequired, tt.want)
		})
	}
	supported := corev1.PodSpec{Affinity: &corev1.Affinity{PodAntiAffinity: &corev1.PodAntiAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{TopologyKey: hostnameLabel}}}}}
	projection := projectScheduling(&supported)
	require.True(t, projection.RequiresDistinctHost)
	require.Empty(t, projection.UnsupportedRequired)

	combined := tests[0].spec
	combined.Affinity.NodeAffinity = tests[3].spec.Affinity.NodeAffinity
	combined.Affinity.PodAntiAffinity = tests[1].spec.Affinity.PodAntiAffinity
	combined.TopologySpreadConstraints = tests[2].spec.TopologySpreadConstraints
	warnings := projectScheduling(&combined).UnsupportedRequired
	require.True(t, sort.StringsAreSorted(warnings))
	require.Len(t, warnings, len(slices.Compact(slices.Clone(warnings))))

	ordered := requiredNodes([]corev1.NodeSelectorTerm{
		{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "disk", Operator: corev1.NodeSelectorOpIn, Values: []string{"ssd"}}, {Key: "disk", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"slow"}}}},
		{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "zone", Operator: corev1.NodeSelectorOpExists}}},
	})
	reordered := *ordered.DeepCopy()
	reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0], reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[1] = reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[1], reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0]
	reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[1].MatchExpressions[0], reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[1].MatchExpressions[1] = reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[1].MatchExpressions[1], reordered.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[1].MatchExpressions[0]
	require.Equal(t, projectScheduling(&ordered), projectScheduling(&reordered))
}

func TestTemplateDigestAndProjectionCoverAdditionalSchedulingFields(t *testing.T) {
	t.Parallel()
	protocol := corev1.ProtocolTCP
	base := corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Ports: []corev1.ContainerPort{{Name: "b", HostPort: 8081, ContainerPort: 81, Protocol: protocol}, {Name: "a", HostPort: 8080, ContainerPort: 80, Protocol: protocol}}}}, SchedulingGates: []corev1.PodSchedulingGate{{Name: "gate-b"}, {Name: "gate-a"}}}
	digest := templateDigest(&base)
	reordered := *base.DeepCopy()
	reordered.Containers[0].Ports[0], reordered.Containers[0].Ports[1] = reordered.Containers[0].Ports[1], reordered.Containers[0].Ports[0]
	reordered.SchedulingGates[0], reordered.SchedulingGates[1] = reordered.SchedulingGates[1], reordered.SchedulingGates[0]
	require.Equal(t, digest, templateDigest(&reordered))

	sensitivities := map[string]func(*corev1.PodSpec){
		"nodeName":     func(spec *corev1.PodSpec) { spec.NodeName = "pinned" },
		"runtimeClass": func(spec *corev1.PodSpec) { value := "kata"; spec.RuntimeClassName = &value },
		"scheduler":    func(spec *corev1.PodSpec) { spec.SchedulerName = "custom" },
		"os":           func(spec *corev1.PodSpec) { spec.OS = &corev1.PodOS{Name: corev1.Linux} },
		"gate":         func(spec *corev1.PodSpec) { spec.SchedulingGates[0].Name = "changed" },
		"hostPort":     func(spec *corev1.PodSpec) { spec.Containers[0].Ports[0].HostPort++ },
	}
	for name, mutate := range sensitivities {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			changed := *base.DeepCopy()
			mutate(&changed)
			require.NotEqual(t, digest, templateDigest(&changed))
			require.NotEmpty(t, projectScheduling(&changed).UnsupportedRequired)
		})
	}
}

func TestCollectorRejectsTemporallyInvalidPodMetrics(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 9, 2, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		mutate func(*metricsv1beta1.PodMetrics, *corev1.Pod)
		valid  bool
	}{
		{"valid", func(*metricsv1beta1.PodMetrics, *corev1.Pod) {}, true},
		{"zero timestamp", func(metric *metricsv1beta1.PodMetrics, _ *corev1.Pod) { metric.Timestamp = metav1.Time{} }, false},
		{"zero window", func(metric *metricsv1beta1.PodMetrics, _ *corev1.Pod) { metric.Window = metav1.Duration{} }, false},
		{"negative window", func(metric *metricsv1beta1.PodMetrics, _ *corev1.Pod) {
			metric.Window = metav1.Duration{Duration: -time.Second}
		}, false},
		{"future", func(metric *metricsv1beta1.PodMetrics, _ *corev1.Pod) {
			metric.Timestamp = metav1.NewTime(now.Add(10 * time.Minute))
		}, false},
		{"recreated same-name Pod", func(metric *metricsv1beta1.PodMetrics, pod *corev1.Pod) {
			pod.CreationTimestamp = metav1.NewTime(now.Add(-10 * time.Second))
			metric.Timestamp = metav1.NewTime(now.Add(-5 * time.Second))
			metric.Window = metav1.Duration{Duration: 30 * time.Second}
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reader := completeFakeReader()
			pod := &reader.pods["apps"].Items[0]
			pod.CreationTimestamp = metav1.NewTime(now.Add(-time.Hour))
			metric := &reader.metrics["apps"].Items[0]
			metric.Timestamp = metav1.NewTime(now.Add(-time.Second))
			metric.Window = metav1.Duration{Duration: 30 * time.Second}
			tt.mutate(metric, pod)
			sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(now)}).Collect(context.Background(), []string{"apps"})
			require.NoError(t, err)
			if tt.valid {
				require.NotNil(t, sample.Containers[0].Usage.MilliCPU)
				require.NotContains(t, sample.WarningCodes, "pod_metrics_temporally_invalid")
			} else {
				require.Nil(t, sample.Containers[0].Usage.MilliCPU)
				require.Contains(t, sample.WarningCodes, "pod_metrics_temporally_invalid")
			}
		})
	}
}

func TestCollectorBoundsContainerReasonsAndPreservesOOMKilled(t *testing.T) {
	t.Parallel()
	reader := completeFakeReader()
	always := corev1.ContainerRestartPolicyAlways
	pod := &reader.pods["apps"].Items[0]
	pod.Spec.InitContainers = []corev1.Container{{Name: "sidecar", RestartPolicy: &always}}
	pod.Status.ContainerStatuses[0].State.Waiting = &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}
	pod.Status.ContainerStatuses[0].LastTerminationState.Terminated = &corev1.ContainerStateTerminated{Reason: "OOMKilled"}
	pod.Status.ContainerStatuses[1].State.Terminated = &corev1.ContainerStateTerminated{Reason: "private-arbitrary-reason"}
	pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "sidecar", Ready: true, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "private-init-reason"}}}}
	reader.metrics["apps"].Items[0].Containers = append(reader.metrics["apps"].Items[0].Containers, metricsv1beta1.ContainerMetrics{Name: "sidecar", Usage: list("1m", "1Mi")})
	sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
	require.NoError(t, err)
	reasons := map[string]string{}
	for _, observation := range sample.Containers {
		reasons[observation.ContainerName] = observation.LastReason
	}
	require.Equal(t, "OOMKilled", reasons["api"])
	require.Equal(t, "Unknown", reasons["missing"])
	require.Equal(t, "Unknown", reasons["sidecar"])
	encoded, err := json.Marshal(sample)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "private-arbitrary-reason")
	require.NotContains(t, string(encoded), "private-init-reason")
}

func TestCollectorMergesLivePodTopologyIntoJoinedController(t *testing.T) {
	t.Parallel()
	reader := completeFakeReader()
	controller := true
	pod := &reader.pods["apps"].Items[0]
	pod.Spec.NodeSelector = map[string]string{"rollout.example.com/class": "legacy", "capacity.example.com/tier": "storage"}
	pod.OwnerReferences = []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "api-rs", UID: "rs", Controller: &controller}}
	secondPod := *pod.DeepCopy()
	secondPod.Name, secondPod.UID = "api-1", "pod-uid-2"
	secondPod.Spec.NodeSelector = map[string]string{"hardware.example.com/generation": "2"}
	reader.pods["apps"].Items = append(reader.pods["apps"].Items, secondPod)
	secondMetric := *reader.metrics["apps"].Items[0].DeepCopy()
	secondMetric.Name = secondPod.Name
	reader.metrics["apps"].Items = append(reader.metrics["apps"].Items, secondMetric)
	reader.replicaSets["apps"].Items = []appsv1.ReplicaSet{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-rs", UID: "rs", OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "api", UID: "dep", Controller: &controller}}},
		Spec:       appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{Spec: *pod.Spec.DeepCopy()}},
	}}
	reader.deployments["apps"].Items = []appsv1.Deployment{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api", UID: "dep"},
		Spec:       appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: slices.Clone(pod.Spec.Containers)}}},
	}}
	for key, value := range pod.Spec.NodeSelector {
		reader.nodes.Items[0].Labels[key] = value
	}
	reader.nodes.Items[0].Labels["hardware.example.com/generation"] = "2"

	sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Date(2026, 8, 9, 2, 0, 0, 0, time.UTC)), Header: SampleHeader{IntervalSeconds: 60}}).Collect(context.Background(), []string{"apps"})
	require.NoError(t, err)
	require.Len(t, sample.Controllers, 1)
	require.Equal(t, []string{"capacity.example.com/tier", "hardware.example.com/generation", "rollout.example.com/class"}, sample.Controllers[0].Scheduling.ReferencedTopologyKeys)

	path := filepath.Join(t.TempDir(), "rollout.ndjson")
	writer, err := OpenWriter(path, DefaultMaxSampleFileBytes)
	require.NoError(t, err)
	require.NoError(t, writer.WriteSample(sample))
	require.NoError(t, writer.Close())
	roundTrip, err := ReadSamples(path)
	require.NoError(t, err)
	require.Equal(t, sample.Controllers[0].Scheduling.ReferencedTopologyKeys, roundTrip[0].Controllers[0].Scheduling.ReferencedTopologyKeys)
}

func TestCollectorRejectsInvalidLivePodTopologyKey(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"live Pod", "controller template"} {
		t.Run(source, func(t *testing.T) {
			reader := completeFakeReader()
			if source == "live Pod" {
				reader.pods["apps"].Items[0].Spec.NodeSelector = map[string]string{"bad key": "value"}
			} else {
				reader.deployments["apps"].Items = []appsv1.Deployment{{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "invalid"}, Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}, NodeSelector: map[string]string{"bad key": "value"}}}}}}
			}
			_, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
			require.ErrorContains(t, err, "invalid topology key")
		})
	}
}

func TestCollectorMetricsFreshnessBoundaries(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 9, 2, 0, 0, 0, time.UTC)
	const intervalSeconds = int64(5 * 60)
	maxAge := time.Duration(intervalSeconds)*time.Second + podMetricsFreshnessAllowance
	tests := []struct {
		name            string
		age             time.Duration
		missingCreation bool
		wantUsage       bool
	}{
		{name: "fresh", age: 30 * time.Second, wantUsage: true},
		{name: "exact boundary", age: maxAge, wantUsage: true},
		{name: "one over", age: maxAge + time.Nanosecond},
		{name: "ancient long-lived Pod", age: 24 * time.Hour},
		{name: "missing Pod creation", age: 30 * time.Second, missingCreation: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := completeFakeReader()
			pod := &reader.pods["apps"].Items[0]
			pod.CreationTimestamp = metav1.NewTime(now.Add(-48 * time.Hour))
			if tt.missingCreation {
				pod.CreationTimestamp = metav1.Time{}
			}
			metric := &reader.metrics["apps"].Items[0]
			metric.Timestamp = metav1.NewTime(now.Add(-tt.age))
			metric.Window = metav1.Duration{Duration: 30 * time.Second}
			sample, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(now), Header: SampleHeader{IntervalSeconds: intervalSeconds}}).Collect(context.Background(), []string{"apps"})
			require.NoError(t, err)
			if tt.wantUsage {
				require.NotNil(t, sample.Containers[0].Usage.MilliCPU)
			} else {
				require.Nil(t, sample.Containers[0].Usage.MilliCPU)
				require.Contains(t, sample.WarningCodes, warningPodMetricsTemporallyInvalid)
			}
		})
	}
}

type deadlineSpyReader struct {
	ClusterReader
	remaining time.Duration
}

func (r *deadlineSpyReader) GetNamespace(ctx context.Context, _ string) (*corev1.Namespace, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return nil, errors.New("missing collection deadline")
	}
	r.remaining = time.Until(deadline)
	return nil, errors.New("stop after deadline inspection")
}

func TestCollectorBoundsTotalDeadlineAndRespectsCallerDeadline(t *testing.T) {
	t.Parallel()
	reader := &deadlineSpyReader{}
	_, err := (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(context.Background(), []string{"apps"})
	require.Error(t, err)
	require.InDelta(t, collectorTotalTimeout, reader.remaining, float64(time.Second))

	callerCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	reader = &deadlineSpyReader{}
	_, err = (Collector{Reader: reader, Clock: clocktesting.NewFakeClock(time.Now())}).Collect(callerCtx, []string{"apps"})
	require.Error(t, err)
	require.LessOrEqual(t, reader.remaining, 10*time.Second)
	require.Greater(t, reader.remaining, 9*time.Second)
}

type sequenceClock struct {
	clock.Clock
	times []time.Time
	index int
}

func (c *sequenceClock) Now() time.Time {
	value := c.times[c.index]
	c.index++
	return value
}

func addEmptyNamespace(reader *fakeClusterReader, namespace string) {
	rv := metav1.ListMeta{ResourceVersion: "rv"}
	reader.pods[namespace] = &corev1.PodList{ListMeta: rv}
	reader.deployments[namespace] = &appsv1.DeploymentList{ListMeta: rv}
	reader.statefulSets[namespace] = &appsv1.StatefulSetList{ListMeta: rv}
	reader.daemonSets[namespace] = &appsv1.DaemonSetList{ListMeta: rv}
	reader.replicaSets[namespace] = &appsv1.ReplicaSetList{ListMeta: rv}
	reader.jobs[namespace] = &batchv1.JobList{ListMeta: rv}
	reader.cronJobs[namespace] = &batchv1.CronJobList{ListMeta: rv}
	reader.metrics[namespace] = &metricsv1beta1.PodMetricsList{ListMeta: rv}
}

func assertNoForbiddenJSONKeys(t *testing.T, value any, forbidden map[string]bool) {
	t.Helper()
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			require.False(t, forbidden[key], "forbidden JSON descriptor %q", key)
			assertNoForbiddenJSONKeys(t, child, forbidden)
		}
	case []any:
		for _, child := range typed {
			assertNoForbiddenJSONKeys(t, child, forbidden)
		}
	}
}

func completeFakeReader() *fakeClusterReader {
	ready := true
	createdAt := time.Date(2026, 8, 5, 2, 0, 0, 0, time.UTC)
	metricAt := createdAt.Add(3 * time.Minute)
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-0", UID: "pod-uid", CreationTimestamp: metav1.NewTime(createdAt)}, Spec: corev1.PodSpec{
		NodeName: "node-a", Containers: []corev1.Container{{Name: "api", Resources: requests("100m", "128Mi")}, {Name: "missing", Resources: requests("50m", "64Mi")}},
	}, Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}, ContainerStatuses: []corev1.ContainerStatus{{Name: "api", Ready: ready, RestartCount: 2}, {Name: "missing", Ready: ready}}}}
	metrics := metricsv1beta1.PodMetrics{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-0"}, Timestamp: metav1.NewTime(metricAt), Window: metav1.Duration{Duration: 30 * time.Second}, Containers: []metricsv1beta1.ContainerMetrics{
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
