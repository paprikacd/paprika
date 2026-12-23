package engine

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/engine/hooks"
)

// DiffResult contains the result of a diff between desired and live resources.
type DiffResult struct {
	Added     []ResourceDiff
	Modified  []ResourceDiff
	Deleted   []ResourceDiff
	Unchanged []ResourceDiff
	Summary   string
	// Live holds the live objects consulted by the diff so callers can run
	// follow-up analysis (resource health) off the same snapshot instead of
	// re-fetching each resource through the API.
	Live []unstructured.Unstructured
}

// ResourceDiff describes the diff for a single resource between desired and live state.
type ResourceDiff struct {
	Kind        string
	Name        string
	Namespace   string
	Action      string // Added, Modified, Deleted, Unchanged
	LiveHash    string
	DesiredHash string
}

// DiffOptions configures how ComputeDiff fetches live resources.
type DiffOptions struct {
	Namespace       string
	LabelSelector   string
	FieldSelector   string
	ApplicationName string
	// IgnoreDifferences lists JSON pointer paths to exclude from diff computation.
	IgnoreDifferences []pipelinesv1alpha1.IgnoreDiff
}

// DiffEngine computes diffs between desired and live Kubernetes resources.
type DiffEngine struct {
	DynClient *dynamic.DynamicClient
	Discovery discovery.DiscoveryInterface
}

// NewDiffEngine creates a new DiffEngine with the given dynamic client and discovery interface.
func NewDiffEngine(dynClient *dynamic.DynamicClient, discovery discovery.DiscoveryInterface) *DiffEngine {
	return &DiffEngine{
		DynClient: dynClient,
		Discovery: discovery,
	}
}

// ComputeDiff computes the diff between desired and live resources in the given namespace.
//
//nolint:cyclop // added/modified/unchanged/deleted are four inherent outcomes.
func (d *DiffEngine) ComputeDiff(ctx context.Context, desired []unstructured.Unstructured, opts *DiffOptions) (*DiffResult, error) {
	result := &DiffResult{}

	desired = hooks.FilterHooks(desired)

	desiredMap := make(map[string]unstructured.Unstructured)
	for _, obj := range desired {
		key := resourceKey(&obj)
		desiredMap[key] = obj
	}

	liveMap, err := d.fetchLiveResources(ctx, opts.Namespace)
	if err != nil {
		return nil, fmt.Errorf("fetch live resources: %w", err)
	}

	if len(opts.IgnoreDifferences) > 0 {
		ApplyIgnoreDifferences(desiredMap, liveMap, opts.IgnoreDifferences)
	}

	for key, desiredObj := range desiredMap {
		liveObj, exists := liveMap[key]
		if !exists {
			result.Added = append(result.Added, ResourceDiff{
				Kind:      desiredObj.GetKind(),
				Name:      desiredObj.GetName(),
				Namespace: desiredObj.GetNamespace(),
				Action:    "Added",
			})
		} else {
			if resourceEqual(desiredObj, liveObj) {
				result.Unchanged = append(result.Unchanged, ResourceDiff{
					Kind:      desiredObj.GetKind(),
					Name:      desiredObj.GetName(),
					Namespace: desiredObj.GetNamespace(),
					Action:    "Unchanged",
				})
			} else {
				result.Modified = append(result.Modified, ResourceDiff{
					Kind:      desiredObj.GetKind(),
					Name:      desiredObj.GetName(),
					Namespace: desiredObj.GetNamespace(),
					Action:    "Modified",
				})
			}
		}
	}

	desiredKinds := make(map[string]bool, len(desiredMap))
	for _, desiredObj := range desiredMap {
		desiredKinds[desiredObj.GetKind()] = true
	}
	for key, liveObj := range liveMap {
		if _, exists := desiredMap[key]; !exists {
			if isGeneratedChildResource(&liveObj, desiredKinds) {
				continue
			}
			result.Deleted = append(result.Deleted, ResourceDiff{
				Kind:      liveObj.GetKind(),
				Name:      liveObj.GetName(),
				Namespace: liveObj.GetNamespace(),
				Action:    "Deleted",
			})
		}
	}

	result.Summary = fmt.Sprintf("+%d ~%d -%d", len(result.Added), len(result.Modified), len(result.Deleted))
	result.Live = liveObjects(liveMap)
	return result, nil
}

// liveObjects flattens the live map into a slice for follow-up readers.
func liveObjects(liveMap map[string]unstructured.Unstructured) []unstructured.Unstructured {
	objects := make([]unstructured.Unstructured, 0, len(liveMap))
	for _, obj := range liveMap {
		objects = append(objects, obj)
	}
	return objects
}

//nolint:cyclop // one branch per discovery edge case; see fetchLiveResources in scalable_diff.go.
func (d *DiffEngine) fetchLiveResources(ctx context.Context, namespace string) (map[string]unstructured.Unstructured, error) {
	result := make(map[string]unstructured.Unstructured)

	apiResources, err := d.Discovery.ServerPreferredResources()
	if err != nil {
		if !discovery.IsGroupDiscoveryFailedError(err) {
			return nil, fmt.Errorf("discover resources: %w", err)
		}
	}

	for _, apiResourceList := range apiResources {
		groupVersion, err := schema.ParseGroupVersion(apiResourceList.GroupVersion)
		if err != nil {
			continue
		}

		for i := range apiResourceList.APIResources {
			r := apiResourceList.APIResources[i]
			if !slices.Contains(r.Verbs, "list") {
				continue
			}
			gvr := schema.GroupVersionResource{
				Group:    groupVersion.Group,
				Version:  groupVersion.Version,
				Resource: r.Name,
			}
			resource := d.DynClient.Resource(gvr)
			var list *unstructured.UnstructuredList
			if r.Namespaced {
				list, err = resource.Namespace(namespace).List(ctx, metav1.ListOptions{})
			} else {
				list, err = resource.List(ctx, metav1.ListOptions{})
			}
			if err != nil {
				continue
			}
			for i := range list.Items {
				item := &list.Items[i]
				if shouldIgnoreLiveResource(item) {
					continue
				}
				key := resourceKey(item)
				result[key] = *item
			}
		}
	}

	return result, nil
}

func resourceKey(obj *unstructured.Unstructured) string {
	ns := obj.GetNamespace()
	if ns == "" {
		ns = "default"
	}
	// Qualify by apiVersion: distinct API groups can reuse a Kind within one
	// application (core Service vs serving.knative.dev Service). A bare
	// Kind/namespace/name key collapses them onto each other.
	return fmt.Sprintf("%s/%s/%s/%s", obj.GetAPIVersion(), obj.GetKind(), ns, obj.GetName())
}

// serverManagedAnnotationPrefixes lists annotation key prefixes that are
// injected by Kubernetes controllers and should not trigger drift.
var serverManagedAnnotationPrefixes = []string{
	"deployment.kubernetes.io/",
	"kubectl.kubernetes.io/",
	"pv.kubernetes.io/",
	"service.kubernetes.io/",
	"volume.kubernetes.io/",
	"volume.beta.kubernetes.io/",
	"node.kubernetes.io/",
	"volumealpha.kubernetes.io/",
	"meta.helm.sh/",
}

// resourceEqual compares two unstructured objects for semantic equality.
// Server-managed metadata fields, controller-injected annotations, and
// Kubernetes-defaulted spec keys (present in live but absent in desired) are
// ignored so that only user-declared configuration drives drift detection.
func resourceEqual(desired, live unstructured.Unstructured) bool {
	desired = normalizeServicePublishNotReadyAddresses(desired, live)
	if desired.GetKind() == "PriorityClass" && strings.HasPrefix(desired.GetAPIVersion(), "scheduling.k8s.io/") {
		desired = normalizePriorityClassDefaults(desired)
		live = normalizePriorityClassDefaults(live)
	}
	if !metaEqual(desired, live) {
		return false
	}
	if desired.GetAPIVersion() == "v1" && desired.GetKind() == "ResourceQuota" {
		desired = normalizeQuotaQuantities(desired)
		live = normalizeQuotaQuantities(live)
	}
	if desired.GetKind() == "NetworkPolicy" && strings.HasPrefix(desired.GetAPIVersion(), "networking.k8s.io/") {
		var ok bool
		desired, ok = normalizeEmptyNetworkPolicyRules(desired, live)
		if !ok {
			return false
		}
	}
	return payloadContains(desired.Object, live.Object)
}

// payloadExcludedKeys are the top-level keys payloadContains never compares:
// apiVersion/kind are identity, metadata is covered by metaEqual, and status
// is server-owned.
var payloadExcludedKeys = map[string]bool{
	"apiVersion": true,
	"kind":       true,
	"metadata":   true,
	"status":     true,
}

type diffPathFlags uint8

const (
	pathInEnv diffPathFlags = 1 << iota
	pathInProbe
	pathInResources
	pathInResourceQty
)

func nextPathFlags(flags diffPathFlags, key string) diffPathFlags {
	switch key {
	case "env":
		return flags | pathInEnv
	case "livenessProbe", "readinessProbe", "startupProbe":
		return flags | pathInProbe
	case "resources":
		return flags | pathInResources
	case "limits", "requests":
		if flags&pathInResources != 0 {
			return flags | pathInResourceQty
		}
	}
	return flags
}

// payloadContains compares every desired top-level payload key against live —
// spec plus the data-carrying fields of kinds that have no spec (ConfigMap
// data/binaryData/immutable, Secret data/type, RBAC rules/roleRef, Service
// type handled under spec anyway, etc.). Live-only keys are tolerated, so
// server-populated fields never report drift.
func payloadContains(desired, live map[string]interface{}) bool {
	if desired["stringData"] != nil {
		// Secret stringData is write-only — the API server stores it as
		// base64 under data. Fold it into a normalized desired data map so
		// secrets declared via stringData don't report permanent drift.
		desired = normalizeSecretStringData(desired)
	}
	for k, dv := range desired {
		if payloadExcludedKeys[k] {
			continue
		}
		if !specContainsFlags(nextPathFlags(0, k), dv, live[k]) {
			return false
		}
	}
	return true
}

// normalizeSecretStringData returns a copy of the desired Secret object with
// stringData merged into data as base64 values, matching the live
// representation.
func normalizeSecretStringData(desired map[string]interface{}) map[string]interface{} {
	stringData, ok := desired["stringData"].(map[string]interface{})
	if !ok {
		return desired
	}
	out := make(map[string]interface{}, len(desired))
	for k, v := range desired {
		out[k] = v
	}
	delete(out, "stringData")
	data := map[string]interface{}{}
	if existing, ok := desired["data"].(map[string]interface{}); ok {
		for k, v := range existing {
			data[k] = v
		}
	}
	for k, v := range stringData {
		if s, ok := v.(string); ok {
			data[k] = base64.StdEncoding.EncodeToString([]byte(s))
		}
	}
	out["data"] = data
	return out
}

// metaEqual compares name, namespace, labels, and annotations after stripping
// server-managed fields and controller-injected annotations without allocating
// intermediate label/annotation map copies.
func metaEqual(desired, live unstructured.Unstructured) bool {
	if desired.GetName() != live.GetName() {
		return false
	}
	if desired.GetNamespace() != live.GetNamespace() {
		return false
	}
	if !rawStringMapContains(nestedRawMapNoCopy(desired.Object, "metadata", "labels"), nestedRawMapNoCopy(live.Object, "metadata", "labels"), false) {
		return false
	}
	return rawStringMapContains(nestedRawMapNoCopy(desired.Object, "metadata", "annotations"), nestedRawMapNoCopy(live.Object, "metadata", "annotations"), true)
}

func nestedRawMapNoCopy(obj map[string]interface{}, fields ...string) map[string]interface{} {
	val, found, err := unstructured.NestedFieldNoCopy(obj, fields...)
	if err != nil || !found {
		return nil
	}
	m, ok := val.(map[string]interface{})
	if !ok {
		return nil
	}
	return m
}

func rawStringMapContains(desired, live map[string]interface{}, skipServerAnnotations bool) bool {
	for k, dv := range desired {
		if skipServerAnnotations && isServerManagedAnnotation(k) {
			continue
		}
		ds, ok := dv.(string)
		if !ok {
			continue
		}
		lv, exists := live[k]
		if !exists {
			return false
		}
		ls, lok := lv.(string)
		if !lok || ls != ds {
			return false
		}
	}
	return true
}

func stripServerAnnotations(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if isServerManagedAnnotation(k) {
			continue
		}
		out[k] = v
	}
	return out
}

func isServerManagedAnnotation(key string) bool {
	for _, prefix := range serverManagedAnnotationPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func shouldIgnoreLiveResource(obj *unstructured.Unstructured) bool {
	if hooks.IsHook(obj) {
		return true
	}
	return isPaprikaInternalResource(obj)
}

func isPaprikaInternalResource(obj *unstructured.Unstructured) bool {
	if isApplicationManifestSnapshot(obj) {
		return true
	}
	rel, found, err := unstructured.NestedString(obj.Object, "metadata", "labels", ReleaseNameLabelKey)
	if err != nil || !found || rel == "" {
		return false
	}
	for _, ref := range obj.GetOwnerReferences() {
		if ref.Kind == "Release" && strings.HasPrefix(ref.APIVersion, "pipelines.paprika.io/") {
			return true
		}
	}
	return false
}

// Pending and accepted immutable inline bundles can remain Application-owned
// across releases. Their payload is a control-plane input, not a workload.
func isApplicationManifestSnapshot(obj *unstructured.Unstructured) bool {
	if obj.GetKind() != "ConfigMap" {
		return false
	}
	immutable, _, err := unstructured.NestedBool(obj.Object, "immutable")
	if err != nil || !immutable {
		return false
	}
	_, hasPayload, err := unstructured.NestedString(obj.Object, "data", "manifests.yaml")
	if err != nil || !hasPayload {
		return false
	}
	appLabel, _, err := unstructured.NestedString(obj.Object, "metadata", "labels", ApplicationNameLabelKey)
	if err != nil {
		return false
	}
	return ownedByApplication(obj, appLabel)
}

func ownedByApplication(obj *unstructured.Unstructured, appLabel string) bool {
	for _, owner := range obj.GetOwnerReferences() {
		if owner.Kind == "Application" && strings.HasPrefix(owner.APIVersion, "pipelines.paprika.io/") &&
			owner.Name == appLabel {
			return true
		}
	}
	return false
}

// specContainsFlags performs a zero-allocation desired-centric comparison using
// bitmask flags instead of allocating a []string path slice. Every key-value
// pair in desired must be present and equal in live; extra defaulted keys in
// live are allowed.
func specContainsFlags(flags diffPathFlags, desired, live interface{}) bool {
	dMap, dOK := desired.(map[string]interface{})
	lMap, lOK := live.(map[string]interface{})
	if dOK && lOK {
		return mapContainsFlags(flags, dMap, lMap)
	}
	dSlice, dOK := desired.([]interface{})
	lSlice, lOK := live.([]interface{})
	if dOK && lOK {
		return sliceContainsFlags(flags, dSlice, lSlice)
	}
	if flags&pathInResourceQty != 0 {
		if quantitiesEqual(desired, live) {
			return true
		}
	}
	return scalarEqual(desired, live)
}

func mapContainsFlags(flags diffPathFlags, dMap, lMap map[string]interface{}) bool {
	for k, dv := range dMap {
		nextFlags := nextPathFlags(flags, k)
		lv, ok := lMap[k]
		if !ok {
			// An explicit null is the manifest-level way to say "field absent".
			// server-side apply removes the field, so a live object whose key is
			// missing matches a declared null and is not drift.
			if dv == nil || isOmittedKubernetesDefaultFlag(flags, k, dv) {
				continue
			}
			return false
		}
		if !specContainsFlags(nextFlags, dv, lv) {
			return false
		}
	}
	return true
}

func sliceContainsFlags(flags diffPathFlags, dSlice, lSlice []interface{}) bool {
	if len(dSlice) > len(lSlice) {
		return false
	}
	for _, dv := range dSlice {
		matched := false
		for _, lv := range lSlice {
			if specContainsFlags(flags, dv, lv) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func pathFlagsFromSlice(path []string) diffPathFlags {
	var flags diffPathFlags
	for _, part := range path {
		flags = nextPathFlags(flags, part)
	}
	return flags
}

func sliceContains(path []string, dSlice, lSlice []interface{}) bool {
	return sliceContainsFlags(pathFlagsFromSlice(path), dSlice, lSlice)
}

func isOmittedKubernetesDefaultFlag(parentFlags diffPathFlags, key string, desired interface{}) bool {
	if key == "value" && parentFlags&pathInEnv != 0 && isEmptyString(desired) {
		return true
	}
	return key == "initialDelaySeconds" && parentFlags&pathInProbe != 0 && isZeroNumber(desired)
}

// scalarEqual compares scalar YAML/JSON values without allocating formatted
// strings on the common typed paths, falling back to fmt.Sprintf only when
// types differ (e.g. int64 vs float64) or are non-primitive.
func scalarEqual(desired, live interface{}) bool {
	if desired == nil || live == nil {
		return desired == nil && live == nil
	}
	if d, ok := desired.(string); ok {
		l, lok := live.(string)
		return lok && d == l
	}
	if d, ok := desired.(bool); ok {
		l, lok := live.(bool)
		return lok && d == l
	}
	if d, ok := scalarNumber(desired); ok {
		if l, lok := scalarNumber(live); lok {
			return d == l
		}
	}
	return fmt.Sprintf("%v", desired) == fmt.Sprintf("%v", live)
}

func scalarNumber(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	case float64:
		return n, true
	default:
		return 0, false
	}
}

func appendPath(path []string, key string) []string {
	next := make([]string, 0, len(path)+1)
	next = append(next, path...)
	next = append(next, key)
	return next
}

// It grows by one branch per known default; that is the point of it.
//
//nolint:cyclop // one branch per server-side default Kubernetes omits.
func isOmittedKubernetesDefault(path []string, desired interface{}) bool {
	if len(path) > 0 && path[len(path)-1] == "value" && isEmptyString(desired) {
		for _, part := range path {
			if part == "env" {
				return true
			}
		}
	}
	if len(path) == 0 || path[len(path)-1] != "initialDelaySeconds" || !isZeroNumber(desired) {
		return false
	}
	for _, part := range path {
		if part == "livenessProbe" || part == "readinessProbe" || part == "startupProbe" {
			return true
		}
	}
	return false
}

func isEmptyString(value interface{}) bool {
	stringValue, ok := value.(string)
	return ok && stringValue == ""
}

func isZeroNumber(value interface{}) bool {
	switch v := value.(type) {
	case string:
		return v == "0"
	case int64:
		return v == 0
	case int:
		return v == 0
	case float64:
		return v == 0
	default:
		n, err := strconv.ParseFloat(fmt.Sprintf("%v", value), 64)
		return err == nil && n == 0
	}
}

func isResourceQuantityPath(path []string) bool {
	for i, part := range path {
		if part != "resources" {
			continue
		}
		for _, child := range path[i+1:] {
			if child == "limits" || child == "requests" {
				return true
			}
		}
	}
	return false
}

func quantitiesEqual(desired, live interface{}) bool {
	if ds, ok := desired.(string); ok {
		if ls, ok := live.(string); ok && ds == ls {
			return true
		}
	}
	desiredQty, ok := parseQuantity(desired)
	if !ok {
		return false
	}
	liveQty, ok := parseQuantity(live)
	if !ok {
		return false
	}
	return desiredQty.Equal(liveQty)
}

func parseQuantity(value interface{}) (resource.Quantity, bool) {
	switch v := value.(type) {
	case string:
		q, err := resource.ParseQuantity(v)
		return q, err == nil
	default:
		q, err := resource.ParseQuantity(fmt.Sprintf("%v", v))
		return q, err == nil
	}
}

// ResourceSyncs converts the diff result into a flat list of resource sync statuses.
func (r *DiffResult) ResourceSyncs() []ResourceDiff {
	syncs := make([]ResourceDiff, 0, len(r.Added)+len(r.Modified)+len(r.Unchanged)+len(r.Deleted))
	for _, d := range r.Added {
		syncs = append(syncs, ResourceDiff{Kind: d.Kind, Name: d.Name, Namespace: d.Namespace, Action: "Missing"})
	}
	for _, d := range r.Modified {
		syncs = append(syncs, ResourceDiff{Kind: d.Kind, Name: d.Name, Namespace: d.Namespace, Action: "OutOfSync"})
	}
	for _, d := range r.Unchanged {
		syncs = append(syncs, ResourceDiff{Kind: d.Kind, Name: d.Name, Namespace: d.Namespace, Action: "Synced"})
	}
	for _, d := range r.Deleted {
		syncs = append(syncs, ResourceDiff{Kind: d.Kind, Name: d.Name, Namespace: d.Namespace, Action: "Pruned"})
	}
	return syncs
}

// HasDiff returns true if there are any added, modified, or deleted resources.
func (r *DiffResult) HasDiff() bool {
	return len(r.Added) > 0 || len(r.Modified) > 0 || len(r.Deleted) > 0
}

// OutOfSyncCount returns the total number of out-of-sync resources.
func (r *DiffResult) OutOfSyncCount() int {
	return len(r.Added) + len(r.Modified) + len(r.Deleted)
}
