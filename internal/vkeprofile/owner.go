package vkeprofile

import (
	"slices"
	"sort"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

const (
	warningOwnerResolutionIncomplete                  = "owner_resolution_incomplete"
	warningOwnerResolutionBlockedAmbiguous            = "owner_resolution_blocked_ambiguous"
	warningOwnerResolutionBlockedCrossNS              = "owner_resolution_blocked_cross_namespace"
	warningOwnerResolutionBlockedUnsupportedReference = "owner_resolution_blocked_unsupported_reference"
	warningOwnerResolutionBlockedUnsupportedChain     = "owner_resolution_blocked_unsupported_chain"
	warningOwnerIndexAmbiguous                        = "owner_index_ambiguous"
)

// IndexedOwner records an object's UID and its single controller owner, when
// one exists. Parent is nil for a top-level object.
type IndexedOwner struct {
	UID    types.UID
	Parent *metav1.OwnerReference
}

type ownerIdentity struct {
	kind string
	name string
	uid  types.UID
}

// OwnerIndex is a namespace-local view of objects used to resolve a Pod to the
// workload that owns it.
type OwnerIndex struct {
	Deployments map[types.NamespacedName]types.UID
	ReplicaSets map[types.NamespacedName]IndexedOwner
	CronJobs    map[types.NamespacedName]types.UID
	Jobs        map[types.NamespacedName]IndexedOwner

	ambiguous  map[string]struct{}
	identityNS map[ownerIdentity][]string
}

// NewOwnerIndex constructs a deterministic ownership index without retaining
// or mutating any of the supplied Kubernetes objects.
func NewOwnerIndex(
	deployments []appsv1.Deployment,
	replicaSets []appsv1.ReplicaSet,
	cronJobs []batchv1.CronJob,
	jobs []batchv1.Job,
) (ownerIndex OwnerIndex, warningCodes []string) {
	ownerIndex = OwnerIndex{
		Deployments: make(map[types.NamespacedName]types.UID, len(deployments)),
		ReplicaSets: make(map[types.NamespacedName]IndexedOwner, len(replicaSets)),
		CronJobs:    make(map[types.NamespacedName]types.UID, len(cronJobs)),
		Jobs:        make(map[types.NamespacedName]IndexedOwner, len(jobs)),
		ambiguous:   make(map[string]struct{}),
		identityNS:  make(map[ownerIdentity][]string),
	}
	warningCodes = make([]string, 0)

	deployments = slices.Clone(deployments)
	sort.Slice(deployments, func(left, right int) bool {
		return objectLess(&deployments[left].ObjectMeta, &deployments[right].ObjectMeta)
	})
	for position := range deployments {
		deployment := &deployments[position]
		ownerIndex.addTopLevel("Deployment", &deployment.ObjectMeta, ownerIndex.Deployments, &warningCodes)
	}

	replicaSets = slices.Clone(replicaSets)
	sort.Slice(replicaSets, func(left, right int) bool {
		return objectLess(&replicaSets[left].ObjectMeta, &replicaSets[right].ObjectMeta)
	})
	for position := range replicaSets {
		replicaSet := &replicaSets[position]
		ownerIndex.addIntermediate("ReplicaSet", &replicaSet.ObjectMeta, ownerIndex.ReplicaSets, &warningCodes)
	}

	cronJobs = slices.Clone(cronJobs)
	sort.Slice(cronJobs, func(left, right int) bool {
		return objectLess(&cronJobs[left].ObjectMeta, &cronJobs[right].ObjectMeta)
	})
	for position := range cronJobs {
		cronJob := &cronJobs[position]
		ownerIndex.addTopLevel("CronJob", &cronJob.ObjectMeta, ownerIndex.CronJobs, &warningCodes)
	}

	jobs = slices.Clone(jobs)
	sort.Slice(jobs, func(left, right int) bool {
		return objectLess(&jobs[left].ObjectMeta, &jobs[right].ObjectMeta)
	})
	for position := range jobs {
		job := &jobs[position]
		ownerIndex.addIntermediate("Job", &job.ObjectMeta, ownerIndex.Jobs, &warningCodes)
	}

	for identity, namespaces := range ownerIndex.identityNS {
		sort.Strings(namespaces)
		ownerIndex.identityNS[identity] = slices.Compact(namespaces)
	}

	return ownerIndex, sortedUnique(warningCodes)
}

// Resolve returns a deterministic workload identity and any warning codes for
// a Pod. Ambiguous and cross-namespace ownership is blocked instead of guessed.
//
//nolint:gocritic // The value parameter is part of the required resolver API.
func (i OwnerIndex) Resolve(pod corev1.Pod) (workload WorkloadRef, warningCodes []string) {
	podRef := workloadRef(pod.Namespace, "Pod", pod.Name)
	controllers := controllerOwners(pod.OwnerReferences)
	if len(controllers) == 0 {
		return podRef, nil
	}
	if len(controllers) != 1 {
		return podRef, []string{warningOwnerResolutionBlockedAmbiguous}
	}

	owner := &controllers[0]
	if !validOwnerReference(owner) {
		return podRef, []string{warningOwnerResolutionBlockedUnsupportedReference}
	}
	switch owner.Kind {
	case "ReplicaSet":
		return i.resolveReplicaSet(podRef, pod.Namespace, owner)
	case "Job":
		return i.resolveJob(podRef, pod.Namespace, owner)
	case "Deployment":
		return i.resolveDirectTopLevel(podRef, pod.Namespace, owner, i.Deployments)
	case "CronJob":
		return i.resolveDirectTopLevel(podRef, pod.Namespace, owner, i.CronJobs)
	default:
		return workloadRef(pod.Namespace, owner.Kind, owner.Name), nil
	}
}

func (i OwnerIndex) resolveReplicaSet(
	podRef WorkloadRef,
	namespace string,
	owner *metav1.OwnerReference,
) (workload WorkloadRef, warningCodes []string) {
	immediate := workloadRef(namespace, "ReplicaSet", owner.Name)
	indexed, warning := i.exactIntermediate(namespace, "ReplicaSet", owner, i.ReplicaSets)
	if warning != "" {
		if warning == warningOwnerResolutionIncomplete {
			return immediate, []string{warning}
		}
		return podRef, []string{warning}
	}
	if i.isAmbiguous("ReplicaSet", namespace, owner.Name) {
		return podRef, []string{warningOwnerResolutionBlockedAmbiguous}
	}
	if indexed.Parent == nil {
		return immediate, nil
	}
	if indexed.Parent.Kind != "Deployment" || !validOwnerReference(indexed.Parent) {
		return immediate, []string{warningOwnerResolutionBlockedUnsupportedChain}
	}

	return i.resolveParent(immediate, namespace, indexed.Parent, i.Deployments)
}

func (i OwnerIndex) resolveJob(
	podRef WorkloadRef,
	namespace string,
	owner *metav1.OwnerReference,
) (workload WorkloadRef, warningCodes []string) {
	immediate := workloadRef(namespace, "Job", owner.Name)
	indexed, warning := i.exactIntermediate(namespace, "Job", owner, i.Jobs)
	if warning != "" {
		if warning == warningOwnerResolutionIncomplete {
			return immediate, []string{warning}
		}
		return podRef, []string{warning}
	}
	if i.isAmbiguous("Job", namespace, owner.Name) {
		return podRef, []string{warningOwnerResolutionBlockedAmbiguous}
	}
	if indexed.Parent == nil {
		return immediate, nil
	}
	if indexed.Parent.Kind != "CronJob" || !validOwnerReference(indexed.Parent) {
		return immediate, []string{warningOwnerResolutionBlockedUnsupportedChain}
	}

	return i.resolveParent(immediate, namespace, indexed.Parent, i.CronJobs)
}

func (i OwnerIndex) exactIntermediate(
	namespace string,
	kind string,
	owner *metav1.OwnerReference,
	objects map[types.NamespacedName]IndexedOwner,
) (indexedOwner IndexedOwner, warningCode string) {
	if i.isAmbiguous(kind, namespace, owner.Name) {
		return IndexedOwner{}, warningOwnerResolutionBlockedAmbiguous
	}
	key := types.NamespacedName{Namespace: namespace, Name: owner.Name}
	indexedOwner, ok := objects[key]
	if !ok || indexedOwner.UID != owner.UID || owner.UID == "" {
		if i.existsOutsideNamespace(namespace, kind, owner) {
			return IndexedOwner{}, warningOwnerResolutionBlockedCrossNS
		}
		return IndexedOwner{}, warningOwnerResolutionIncomplete
	}
	return indexedOwner, ""
}

func (i OwnerIndex) resolveParent(
	immediate WorkloadRef,
	namespace string,
	owner *metav1.OwnerReference,
	objects map[types.NamespacedName]types.UID,
) (workload WorkloadRef, warningCodes []string) {
	if i.isAmbiguous(owner.Kind, namespace, owner.Name) {
		return immediate, []string{warningOwnerResolutionBlockedAmbiguous}
	}
	key := types.NamespacedName{Namespace: namespace, Name: owner.Name}
	uid, ok := objects[key]
	if !ok || uid != owner.UID || owner.UID == "" {
		if i.existsOutsideNamespace(namespace, owner.Kind, owner) {
			return immediate, []string{warningOwnerResolutionBlockedCrossNS}
		}
		return immediate, []string{warningOwnerResolutionIncomplete}
	}

	return workloadRef(namespace, owner.Kind, owner.Name), nil
}

func (i OwnerIndex) resolveDirectTopLevel(
	podRef WorkloadRef,
	namespace string,
	owner *metav1.OwnerReference,
	objects map[types.NamespacedName]types.UID,
) (workload WorkloadRef, warningCodes []string) {
	if i.isAmbiguous(owner.Kind, namespace, owner.Name) {
		return podRef, []string{warningOwnerResolutionBlockedAmbiguous}
	}
	uid, ok := objects[types.NamespacedName{Namespace: namespace, Name: owner.Name}]
	if ok && owner.UID != "" && uid == owner.UID {
		return workloadRef(namespace, owner.Kind, owner.Name), nil
	}
	if i.existsOutsideNamespace(namespace, owner.Kind, owner) {
		return podRef, []string{warningOwnerResolutionBlockedCrossNS}
	}

	return podRef, []string{warningOwnerResolutionIncomplete}
}

func (i *OwnerIndex) addTopLevel(
	kind string,
	meta *metav1.ObjectMeta,
	objects map[types.NamespacedName]types.UID,
	warnings *[]string,
) {
	i.recordIdentity(kind, meta)
	key := types.NamespacedName{Namespace: meta.Namespace, Name: meta.Name}
	if existing, ok := objects[key]; ok && existing != meta.UID {
		i.markAmbiguous(kind, key, warnings)
		if meta.UID < existing {
			objects[key] = meta.UID
		}
		return
	}
	objects[key] = meta.UID
}

func (i *OwnerIndex) addIntermediate(
	kind string,
	meta *metav1.ObjectMeta,
	objects map[types.NamespacedName]IndexedOwner,
	warnings *[]string,
) {
	i.recordIdentity(kind, meta)
	key := types.NamespacedName{Namespace: meta.Namespace, Name: meta.Name}
	parents := controllerOwners(meta.OwnerReferences)
	if len(parents) > 1 {
		i.markAmbiguous(kind, key, warnings)
	}

	var parent *metav1.OwnerReference
	if len(parents) == 1 {
		parentCopy := parents[0]
		parent = &parentCopy
	}
	value := IndexedOwner{UID: meta.UID, Parent: parent}
	if existing, ok := objects[key]; ok && !indexedOwnersEqual(existing, value) {
		i.markAmbiguous(kind, key, warnings)
		if indexedOwnerLess(value, existing) {
			objects[key] = value
		}
		return
	}
	objects[key] = value
}

func (i *OwnerIndex) markAmbiguous(kind string, key types.NamespacedName, warnings *[]string) {
	i.ambiguous[ambiguityKey(kind, key.Namespace, key.Name)] = struct{}{}
	*warnings = append(*warnings, warningOwnerIndexAmbiguous)
}

func (i *OwnerIndex) recordIdentity(kind string, meta *metav1.ObjectMeta) {
	identity := ownerIdentity{kind: kind, name: meta.Name, uid: meta.UID}
	i.identityNS[identity] = append(i.identityNS[identity], meta.Namespace)
}

func (i OwnerIndex) isAmbiguous(kind, namespace, name string) bool {
	_, ok := i.ambiguous[ambiguityKey(kind, namespace, name)]
	return ok
}

func (i OwnerIndex) existsOutsideNamespace(namespace, kind string, owner *metav1.OwnerReference) bool {
	if owner.UID == "" {
		return false
	}
	for _, candidateNamespace := range i.identityNS[ownerIdentity{kind: kind, name: owner.Name, uid: owner.UID}] {
		if candidateNamespace != namespace {
			return true
		}
	}
	return false
}

func controllerOwners(references []metav1.OwnerReference) []metav1.OwnerReference {
	owners := make([]metav1.OwnerReference, 0, len(references))
	for _, reference := range references {
		if reference.Controller != nil && *reference.Controller {
			owners = append(owners, cloneOwnerReference(&reference))
		}
	}
	sort.Slice(owners, func(left, right int) bool {
		if owners[left].APIVersion != owners[right].APIVersion {
			return owners[left].APIVersion < owners[right].APIVersion
		}
		if owners[left].Kind != owners[right].Kind {
			return owners[left].Kind < owners[right].Kind
		}
		if owners[left].Name != owners[right].Name {
			return owners[left].Name < owners[right].Name
		}
		return owners[left].UID < owners[right].UID
	})
	return owners
}

func cloneOwnerReference(reference *metav1.OwnerReference) metav1.OwnerReference {
	controller := true
	return metav1.OwnerReference{
		APIVersion: reference.APIVersion,
		Kind:       reference.Kind,
		Name:       reference.Name,
		UID:        reference.UID,
		Controller: &controller,
	}
}

func indexedOwnersEqual(left, right IndexedOwner) bool {
	if left.UID != right.UID {
		return false
	}
	if left.Parent == nil || right.Parent == nil {
		return left.Parent == nil && right.Parent == nil
	}
	return left.Parent.APIVersion == right.Parent.APIVersion &&
		left.Parent.Kind == right.Parent.Kind &&
		left.Parent.Name == right.Parent.Name &&
		left.Parent.UID == right.Parent.UID
}

func indexedOwnerLess(left, right IndexedOwner) bool {
	if left.UID != right.UID {
		return left.UID < right.UID
	}
	if left.Parent == nil || right.Parent == nil {
		return left.Parent == nil && right.Parent != nil
	}
	if left.Parent.APIVersion != right.Parent.APIVersion {
		return left.Parent.APIVersion < right.Parent.APIVersion
	}
	if left.Parent.Kind != right.Parent.Kind {
		return left.Parent.Kind < right.Parent.Kind
	}
	if left.Parent.Name != right.Parent.Name {
		return left.Parent.Name < right.Parent.Name
	}
	return left.Parent.UID < right.Parent.UID
}

func validOwnerReference(owner *metav1.OwnerReference) bool {
	if owner.APIVersion == "" || owner.Kind == "" || owner.Name == "" || owner.UID == "" {
		return false
	}
	groupVersion, err := schema.ParseGroupVersion(owner.APIVersion)
	if err != nil || groupVersion.Version == "" {
		return false
	}

	expected, known := expectedOwnerAPIVersion(owner.Kind)
	return !known || owner.APIVersion == expected
}

func expectedOwnerAPIVersion(kind string) (apiVersion string, known bool) {
	switch kind {
	case "Deployment", "ReplicaSet", "StatefulSet", "DaemonSet":
		return "apps/v1", true
	case "CronJob", "Job":
		return "batch/v1", true
	case "Pod":
		return "v1", true
	default:
		return "", false
	}
}

func objectLess(left, right *metav1.ObjectMeta) bool {
	if left.Namespace != right.Namespace {
		return left.Namespace < right.Namespace
	}
	if left.Name != right.Name {
		return left.Name < right.Name
	}
	return left.UID < right.UID
}

func workloadRef(namespace, kind, name string) WorkloadRef {
	return WorkloadRef{Namespace: namespace, ControllerKind: kind, ControllerName: name}
}

func ambiguityKey(kind, namespace, name string) string {
	return kind + "\x00" + namespace + "\x00" + name
}

func sortedUnique(values []string) []string {
	sort.Strings(values)
	return slices.Compact(values)
}
