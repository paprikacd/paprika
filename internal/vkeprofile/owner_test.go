package vkeprofile

import (
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestOwnerResolver(t *testing.T) {
	t.Parallel()

	controller := true
	owner := func(kind, name, uid string) metav1.OwnerReference {
		apiVersion := map[string]string{
			"CronJob": "batch/v1", "Job": "batch/v1",
			"DaemonSet": "apps/v1", "Deployment": "apps/v1", "ReplicaSet": "apps/v1", "StatefulSet": "apps/v1",
			"Pod": "v1", "Widget": "widgets.example/v1",
		}[kind]
		return metav1.OwnerReference{APIVersion: apiVersion, Kind: kind, Name: name, UID: types.UID(uid), Controller: &controller}
	}
	nonController := func(kind, name, uid string) metav1.OwnerReference {
		isController := false
		return metav1.OwnerReference{Kind: kind, Name: name, UID: types.UID(uid), Controller: &isController}
	}
	pod := func(namespace, name string, owners ...metav1.OwnerReference) corev1.Pod {
		return corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, OwnerReferences: owners}}
	}
	deployment := func(namespace, name, uid string) appsv1.Deployment {
		return appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, UID: types.UID(uid)}}
	}
	replicaSet := func(namespace, name, uid string, owners ...metav1.OwnerReference) appsv1.ReplicaSet {
		return appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, UID: types.UID(uid), OwnerReferences: owners}}
	}
	cronJob := func(namespace, name, uid string) batchv1.CronJob {
		return batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, UID: types.UID(uid)}}
	}
	job := func(namespace, name, uid string, owners ...metav1.OwnerReference) batchv1.Job {
		return batchv1.Job{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, UID: types.UID(uid), OwnerReferences: owners}}
	}

	tests := []struct {
		name         string
		deployments  []appsv1.Deployment
		replicaSets  []appsv1.ReplicaSet
		cronJobs     []batchv1.CronJob
		jobs         []batchv1.Job
		pod          corev1.Pod
		want         WorkloadRef
		wantWarnings []string
	}{
		{
			name:        "Pod to ReplicaSet to Deployment",
			deployments: []appsv1.Deployment{deployment("apps", "api", "deployment-api")},
			replicaSets: []appsv1.ReplicaSet{replicaSet("apps", "api-7d8", "rs-api", owner("Deployment", "api", "deployment-api"))},
			pod:         pod("apps", "api-7d8-abc", owner("ReplicaSet", "api-7d8", "rs-api")),
			want:        WorkloadRef{Namespace: "apps", ControllerKind: "Deployment", ControllerName: "api"},
		},
		{
			name:     "Pod to Job to CronJob",
			cronJobs: []batchv1.CronJob{cronJob("jobs", "backup", "cron-backup")},
			jobs:     []batchv1.Job{job("jobs", "backup-123", "job-backup", owner("CronJob", "backup", "cron-backup"))},
			pod:      pod("jobs", "backup-123-abc", owner("Job", "backup-123", "job-backup")),
			want:     WorkloadRef{Namespace: "jobs", ControllerKind: "CronJob", ControllerName: "backup"},
		},
		{
			name: "Pod directly owned by StatefulSet",
			pod:  pod("data", "postgres-0", owner("StatefulSet", "postgres", "sts-postgres")),
			want: WorkloadRef{Namespace: "data", ControllerKind: "StatefulSet", ControllerName: "postgres"},
		},
		{
			name: "Pod directly owned by DaemonSet",
			pod:  pod("system", "agent-abc", owner("DaemonSet", "agent", "ds-agent")),
			want: WorkloadRef{Namespace: "system", ControllerKind: "DaemonSet", ControllerName: "agent"},
		},
		{
			name: "Pod directly owned by Job",
			jobs: []batchv1.Job{job("jobs", "one-off", "job-one-off")},
			pod:  pod("jobs", "one-off-abc", owner("Job", "one-off", "job-one-off")),
			want: WorkloadRef{Namespace: "jobs", ControllerKind: "Job", ControllerName: "one-off"},
		},
		{
			name: "Pod directly owned by unknown controller",
			pod:  pod("custom", "widget-abc", owner("Widget", "widget", "widget-uid")),
			want: WorkloadRef{Namespace: "custom", ControllerKind: "Widget", ControllerName: "widget"},
		},
		{
			name: "standalone Pod",
			pod:  pod("tools", "debug"),
			want: WorkloadRef{Namespace: "tools", ControllerKind: "Pod", ControllerName: "debug"},
		},
		{
			name: "non-controller owner is ignored",
			pod:  pod("tools", "debug", nonController("ReplicaSet", "ignored", "ignored-uid")),
			want: WorkloadRef{Namespace: "tools", ControllerKind: "Pod", ControllerName: "debug"},
		},
		{
			name:         "missing intermediate ReplicaSet",
			pod:          pod("apps", "api-deleted-abc", owner("ReplicaSet", "api-deleted", "deleted-rs")),
			want:         WorkloadRef{Namespace: "apps", ControllerKind: "ReplicaSet", ControllerName: "api-deleted"},
			wantWarnings: []string{"owner_resolution_incomplete"},
		},
		{
			name:         "missing intermediate Job",
			pod:          pod("jobs", "backup-deleted-abc", owner("Job", "backup-deleted", "deleted-job")),
			want:         WorkloadRef{Namespace: "jobs", ControllerKind: "Job", ControllerName: "backup-deleted"},
			wantWarnings: []string{"owner_resolution_incomplete"},
		},
		{
			name:         "recreated intermediate ReplicaSet UID does not match",
			replicaSets:  []appsv1.ReplicaSet{replicaSet("apps", "api-7d8", "replacement-rs", owner("Deployment", "api", "deployment-api"))},
			deployments:  []appsv1.Deployment{deployment("apps", "api", "deployment-api")},
			pod:          pod("apps", "api-7d8-old", owner("ReplicaSet", "api-7d8", "deleted-rs")),
			want:         WorkloadRef{Namespace: "apps", ControllerKind: "ReplicaSet", ControllerName: "api-7d8"},
			wantWarnings: []string{"owner_resolution_incomplete"},
		},
		{
			name:         "deleted top-level Deployment",
			replicaSets:  []appsv1.ReplicaSet{replicaSet("apps", "api-7d8", "rs-api", owner("Deployment", "api", "deleted-deployment"))},
			pod:          pod("apps", "api-7d8-abc", owner("ReplicaSet", "api-7d8", "rs-api")),
			want:         WorkloadRef{Namespace: "apps", ControllerKind: "ReplicaSet", ControllerName: "api-7d8"},
			wantWarnings: []string{"owner_resolution_incomplete"},
		},
		{
			name:         "deleted top-level CronJob",
			jobs:         []batchv1.Job{job("jobs", "backup-123", "job-backup", owner("CronJob", "backup", "deleted-cron"))},
			pod:          pod("jobs", "backup-123-abc", owner("Job", "backup-123", "job-backup")),
			want:         WorkloadRef{Namespace: "jobs", ControllerKind: "Job", ControllerName: "backup-123"},
			wantWarnings: []string{"owner_resolution_incomplete"},
		},
		{
			name:         "multiple controller owners are blocked",
			pod:          pod("apps", "ambiguous", owner("ReplicaSet", "api", "rs-api"), owner("Job", "repair", "job-repair")),
			want:         WorkloadRef{Namespace: "apps", ControllerKind: "Pod", ControllerName: "ambiguous"},
			wantWarnings: []string{"owner_resolution_blocked_ambiguous"},
		},
		{
			name:         "cross-namespace ReplicaSet reference is blocked",
			replicaSets:  []appsv1.ReplicaSet{replicaSet("other", "api-7d8", "rs-api", owner("Deployment", "api", "deployment-api"))},
			deployments:  []appsv1.Deployment{deployment("other", "api", "deployment-api")},
			pod:          pod("apps", "api-7d8-abc", owner("ReplicaSet", "api-7d8", "rs-api")),
			want:         WorkloadRef{Namespace: "apps", ControllerKind: "Pod", ControllerName: "api-7d8-abc"},
			wantWarnings: []string{"owner_resolution_blocked_cross_namespace"},
		},
		{
			name:         "cross-namespace top-level parent is blocked",
			replicaSets:  []appsv1.ReplicaSet{replicaSet("apps", "api-7d8", "rs-api", owner("Deployment", "api", "deployment-api"))},
			deployments:  []appsv1.Deployment{deployment("other", "api", "deployment-api")},
			pod:          pod("apps", "api-7d8-abc", owner("ReplicaSet", "api-7d8", "rs-api")),
			want:         WorkloadRef{Namespace: "apps", ControllerKind: "ReplicaSet", ControllerName: "api-7d8"},
			wantWarnings: []string{"owner_resolution_blocked_cross_namespace"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			index, indexWarnings := NewOwnerIndex(tt.deployments, tt.replicaSets, tt.cronJobs, tt.jobs)
			require.Empty(t, indexWarnings)

			got, warnings := index.Resolve(tt.pod)
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.wantWarnings, warnings)
		})
	}
}

func TestOwnerResolverRequiresExactTopLevelUID(t *testing.T) {
	t.Parallel()

	controller := true
	index, warnings := NewOwnerIndex(
		[]appsv1.Deployment{{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api", UID: "new-deployment"}}},
		[]appsv1.ReplicaSet{{ObjectMeta: metav1.ObjectMeta{
			Namespace: "apps",
			Name:      "api-7d8",
			UID:       "rs-api",
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "apps/v1", Kind: "Deployment", Name: "api", UID: "old-deployment", Controller: &controller,
			}},
		}}},
		nil,
		nil,
	)
	require.Empty(t, warnings)

	got, warnings := index.Resolve(corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Namespace: "apps",
		Name:      "api-7d8-abc",
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "api-7d8", UID: "rs-api", Controller: &controller,
		}},
	}})

	require.Equal(t, WorkloadRef{Namespace: "apps", ControllerKind: "ReplicaSet", ControllerName: "api-7d8"}, got)
	require.Equal(t, []string{"owner_resolution_incomplete"}, warnings)
}

func TestOwnerResolverIndexConstructionIsDeterministic(t *testing.T) {
	t.Parallel()

	controller := true
	controllerRef := metav1.OwnerReference{APIVersion: "apps/v1", Kind: "Deployment", Name: "api", UID: "deployment-api", Controller: &controller}
	secondControllerRef := metav1.OwnerReference{APIVersion: "apps/v1", Kind: "Deployment", Name: "other", UID: "deployment-other", Controller: &controller}
	wrongVersionRef := metav1.OwnerReference{APIVersion: "evil/v1", Kind: "Deployment", Name: "api", UID: "deployment-api", Controller: &controller}
	deployments := []appsv1.Deployment{
		{ObjectMeta: metav1.ObjectMeta{Namespace: "z", Name: "duplicate", UID: "uid-z"}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "a", Name: "duplicate", UID: "uid-a-2"}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "a", Name: "duplicate", UID: "uid-a-1"}},
	}
	replicaSets := []appsv1.ReplicaSet{
		{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "ambiguous-parent", UID: "rs-parent", OwnerReferences: []metav1.OwnerReference{secondControllerRef, controllerRef}}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "duplicate", UID: "rs-2"}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "duplicate", UID: "rs-1"}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "same-uid-different-parent", UID: "rs-same", OwnerReferences: []metav1.OwnerReference{wrongVersionRef}}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "same-uid-different-parent", UID: "rs-same", OwnerReferences: []metav1.OwnerReference{controllerRef}}},
	}

	forward, forwardWarnings := NewOwnerIndex(deployments, replicaSets, nil, nil)
	reverse, reverseWarnings := NewOwnerIndex(reverseDeployments(deployments), reverseReplicaSets(replicaSets), nil, nil)

	require.Equal(t, forwardWarnings, reverseWarnings)
	require.Equal(t, []string{"owner_index_ambiguous"}, forwardWarnings)
	require.Equal(t, forward, reverse)

	podOwner := metav1.OwnerReference{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "ambiguous-parent", UID: "rs-parent", Controller: &controller}
	got, warnings := forward.Resolve(corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-abc", OwnerReferences: []metav1.OwnerReference{podOwner}}})
	require.Equal(t, WorkloadRef{Namespace: "apps", ControllerKind: "Pod", ControllerName: "api-abc"}, got)
	require.Equal(t, []string{"owner_resolution_blocked_ambiguous"}, warnings)
}

func TestOwnerResolverDoesNotMutateOrRetainInputs(t *testing.T) {
	t.Parallel()

	controller := true
	replicaSets := []appsv1.ReplicaSet{{ObjectMeta: metav1.ObjectMeta{
		Namespace: "apps",
		Name:      "api-7d8",
		UID:       "rs-api",
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: "apps/v1", Kind: "Deployment", Name: "api", UID: "deployment-api", Controller: &controller,
		}},
	}}}
	original := replicaSets[0].DeepCopy()

	index, warnings := NewOwnerIndex(nil, replicaSets, nil, nil)
	require.Empty(t, warnings)
	require.Equal(t, original, &replicaSets[0])

	replicaSets[0].Name = "mutated"
	replicaSets[0].OwnerReferences[0].APIVersion = "evil/v1"
	*replicaSets[0].OwnerReferences[0].Controller = false
	indexed := index.ReplicaSets[types.NamespacedName{Namespace: "apps", Name: "api-7d8"}]
	require.NotNil(t, indexed.Parent)
	require.Equal(t, "apps/v1", indexed.Parent.APIVersion)
	require.Equal(t, "api", indexed.Parent.Name)
	require.True(t, *indexed.Parent.Controller)
}

func TestOwnerResolverRejectsUnsupportedReferences(t *testing.T) {
	t.Parallel()

	controller := true
	canonicalReplicaSet := metav1.OwnerReference{
		APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "api-7d8", UID: "rs-api", Controller: &controller,
	}
	matchingReplicaSet := appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-7d8", UID: "rs-api"}}
	index, indexWarnings := NewOwnerIndex(nil, []appsv1.ReplicaSet{matchingReplicaSet}, nil, nil)
	require.Empty(t, indexWarnings)

	tests := []struct {
		name  string
		owner metav1.OwnerReference
		want  WorkloadRef
	}{
		{
			name:  "evil API group cannot spoof ReplicaSet",
			owner: withOwnerAPIVersion(canonicalReplicaSet, "evil/v1"),
			want:  WorkloadRef{Namespace: "apps", ControllerKind: "Pod", ControllerName: "api-7d8-abc"},
		},
		{
			name:  "empty API version is malformed",
			owner: withOwnerAPIVersion(canonicalReplicaSet, ""),
			want:  WorkloadRef{Namespace: "apps", ControllerKind: "Pod", ControllerName: "api-7d8-abc"},
		},
		{
			name:  "syntactically invalid API version is malformed",
			owner: withOwnerAPIVersion(canonicalReplicaSet, "not/a/group/version"),
			want:  WorkloadRef{Namespace: "apps", ControllerKind: "Pod", ControllerName: "api-7d8-abc"},
		},
		{
			name:  "empty kind is malformed",
			owner: withOwnerField(canonicalReplicaSet, "kind", ""),
			want:  WorkloadRef{Namespace: "apps", ControllerKind: "Pod", ControllerName: "api-7d8-abc"},
		},
		{
			name:  "empty name is malformed",
			owner: withOwnerField(canonicalReplicaSet, "name", ""),
			want:  WorkloadRef{Namespace: "apps", ControllerKind: "Pod", ControllerName: "api-7d8-abc"},
		},
		{
			name:  "empty UID is malformed",
			owner: withOwnerField(canonicalReplicaSet, "uid", ""),
			want:  WorkloadRef{Namespace: "apps", ControllerKind: "Pod", ControllerName: "api-7d8-abc"},
		},
		{
			name: "known direct controller requires canonical API version",
			owner: metav1.OwnerReference{
				APIVersion: "batch/v1", Kind: "StatefulSet", Name: "database", UID: "sts-database", Controller: &controller,
			},
			want: WorkloadRef{Namespace: "apps", ControllerKind: "Pod", ControllerName: "api-7d8-abc"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{
				Namespace: "apps", Name: "api-7d8-abc", OwnerReferences: []metav1.OwnerReference{tt.owner},
			}}

			got, warnings := index.Resolve(pod)
			require.Equal(t, tt.want, got)
			require.Equal(t, []string{"owner_resolution_blocked_unsupported_reference"}, warnings)
		})
	}

	validPod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Namespace: "apps", Name: "api-7d8-abc", OwnerReferences: []metav1.OwnerReference{canonicalReplicaSet},
	}}
	got, warnings := index.Resolve(validPod)
	require.Equal(t, WorkloadRef{Namespace: "apps", ControllerKind: "ReplicaSet", ControllerName: "api-7d8"}, got)
	require.Empty(t, warnings)
}

func TestOwnerResolverWarnsOnUnsupportedIntermediateChains(t *testing.T) {
	t.Parallel()

	controller := true
	podOwner := metav1.OwnerReference{
		APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "api-7d8", UID: "rs-api", Controller: &controller,
	}
	validParent := metav1.OwnerReference{
		APIVersion: "apps/v1", Kind: "Deployment", Name: "api", UID: "deployment-api", Controller: &controller,
	}

	tests := []struct {
		name   string
		parent metav1.OwnerReference
	}{
		{
			name: "custom parent kind",
			parent: metav1.OwnerReference{
				APIVersion: "widgets.example/v1", Kind: "Widget", Name: "api", UID: "widget-api", Controller: &controller,
			},
		},
		{name: "expected parent kind with evil API group", parent: withOwnerAPIVersion(validParent, "evil/v1")},
		{name: "mismatched built-in parent kind", parent: withOwnerField(validParent, "kind", "StatefulSet")},
		{name: "parent missing API version", parent: withOwnerAPIVersion(validParent, "")},
		{name: "parent missing kind", parent: withOwnerField(validParent, "kind", "")},
		{name: "parent missing name", parent: withOwnerField(validParent, "name", "")},
		{name: "parent missing UID", parent: withOwnerField(validParent, "uid", "")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			replicaSet := appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
				Namespace: "apps", Name: "api-7d8", UID: "rs-api", OwnerReferences: []metav1.OwnerReference{tt.parent},
			}}
			index, indexWarnings := NewOwnerIndex(nil, []appsv1.ReplicaSet{replicaSet}, nil, nil)
			require.Empty(t, indexWarnings)
			pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{
				Namespace: "apps", Name: "api-7d8-abc", OwnerReferences: []metav1.OwnerReference{podOwner},
			}}

			got, warnings := index.Resolve(pod)
			require.Equal(t, WorkloadRef{Namespace: "apps", ControllerKind: "ReplicaSet", ControllerName: "api-7d8"}, got)
			require.Equal(t, []string{"owner_resolution_blocked_unsupported_chain"}, warnings)
		})
	}

	t.Run("Job with mismatched parent chain", func(t *testing.T) {
		t.Parallel()
		job := batchv1.Job{ObjectMeta: metav1.ObjectMeta{
			Namespace: "jobs", Name: "backup-123", UID: "job-backup", OwnerReferences: []metav1.OwnerReference{validParent},
		}}
		index, indexWarnings := NewOwnerIndex(nil, nil, nil, []batchv1.Job{job})
		require.Empty(t, indexWarnings)
		jobOwner := metav1.OwnerReference{
			APIVersion: "batch/v1", Kind: "Job", Name: "backup-123", UID: "job-backup", Controller: &controller,
		}
		pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{
			Namespace: "jobs", Name: "backup-123-abc", OwnerReferences: []metav1.OwnerReference{jobOwner},
		}}

		got, warnings := index.Resolve(pod)
		require.Equal(t, WorkloadRef{Namespace: "jobs", ControllerKind: "Job", ControllerName: "backup-123"}, got)
		require.Equal(t, []string{"owner_resolution_blocked_unsupported_chain"}, warnings)
	})
}

func TestOwnerResolverNormalizesIrrelevantOwnerFields(t *testing.T) {
	t.Parallel()

	controller := true
	blockDeletion := true
	withoutBlock := metav1.OwnerReference{
		APIVersion: "apps/v1", Kind: "Deployment", Name: "api", UID: "deployment-api", Controller: &controller,
	}
	withBlock := withoutBlock
	withBlock.BlockOwnerDeletion = &blockDeletion
	forwardObjects := []appsv1.ReplicaSet{
		{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-7d8", UID: "rs-api", OwnerReferences: []metav1.OwnerReference{withoutBlock}}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "api-7d8", UID: "rs-api", OwnerReferences: []metav1.OwnerReference{withBlock}}},
	}

	forward, forwardWarnings := NewOwnerIndex(nil, forwardObjects, nil, nil)
	reverse, reverseWarnings := NewOwnerIndex(nil, reverseReplicaSets(forwardObjects), nil, nil)
	require.Empty(t, forwardWarnings)
	require.Equal(t, forwardWarnings, reverseWarnings)
	require.Equal(t, forward, reverse)
	parent := forward.ReplicaSets[types.NamespacedName{Namespace: "apps", Name: "api-7d8"}].Parent
	require.NotNil(t, parent)
	require.Nil(t, parent.BlockOwnerDeletion)
}

func withOwnerAPIVersion(owner metav1.OwnerReference, apiVersion string) metav1.OwnerReference {
	owner.APIVersion = apiVersion
	return owner
}

func withOwnerField(owner metav1.OwnerReference, field, value string) metav1.OwnerReference {
	switch field {
	case "kind":
		owner.Kind = value
	case "name":
		owner.Name = value
	case "uid":
		owner.UID = types.UID(value)
	}
	return owner
}

func reverseDeployments(in []appsv1.Deployment) []appsv1.Deployment {
	out := append([]appsv1.Deployment(nil), in...)
	for left, right := 0, len(out)-1; left < right; left, right = left+1, right-1 {
		out[left], out[right] = out[right], out[left]
	}
	return out
}

func reverseReplicaSets(in []appsv1.ReplicaSet) []appsv1.ReplicaSet {
	out := append([]appsv1.ReplicaSet(nil), in...)
	for left, right := 0, len(out)-1; left < right; left, right = left+1, right-1 {
		out[left], out[right] = out[right], out[left]
	}
	return out
}
