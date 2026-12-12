package engine

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

// MaxDriftedFieldsPerResource caps per-resource field diff payloads while
// keeping ChangedFieldCount authoritative.
const MaxDriftedFieldsPerResource = 20

const (
	redactedFieldValue = "[REDACTED]"
	maxFieldValueChars = 160
)

// DriftedFieldDetail describes a single normalized field difference between a
// desired manifest object and its live cluster counterpart.
type DriftedFieldDetail struct {
	Path         string
	Desired      string
	Live         string
	Ignored      bool
	FieldManager string
}

// ObjectDriftSummary is the bounded semantic diff between one desired and live
// Kubernetes object, annotated with existing ignore rules and managedFields
// ownership metadata.
type ObjectDriftSummary struct {
	Fields               []DriftedFieldDetail
	ChangedFieldCount    int
	ActionableFieldCount int
	IgnoredFieldCount    int
	FieldsTruncated      bool
	LastAppliedBy        string
	LastAppliedAt        time.Time
}

// ComputeObjectFieldDrift compares desired and live Kubernetes objects using
// the same normalization rules as DiffEngine.ComputeDiff, classifies each
// differing field against matching IgnoreDiff rules, redacts Secret data, and
// extracts Kubernetes managedFields writer metadata.
func ComputeObjectFieldDrift(
	desired, live *unstructured.Unstructured,
	ignoreDiffs []pipelinesv1alpha1.IgnoreDiff,
) ObjectDriftSummary {
	summary := ObjectDriftSummary{}
	if live != nil {
		summary.LastAppliedBy, summary.LastAppliedAt = ExtractLatestFieldManager(live.GetManagedFields())
	}
	if desired == nil || live == nil {
		return summary
	}

	dObj := *desired.DeepCopy()
	lObj := *live.DeepCopy()
	dObj, lObj = normalizeDriftPair(dObj, lObj)

	isSecret := dObj.GetKind() == "Secret"
	ignoredPointers := matchingIgnorePointers(dObj, lObj, ignoreDiffs)
	managers := indexManagedFieldOwners(live.GetManagedFields())

	var diffs []DriftedFieldDetail
	collectMetaDrift(&diffs, dObj, lObj, ignoredPointers, managers)
	collectPayloadDrift(&diffs, dObj.Object, lObj.Object, isSecret, ignoredPointers, managers)

	slices.SortFunc(diffs, func(a, b DriftedFieldDetail) int {
		return strings.Compare(a.Path, b.Path)
	})

	summary.ChangedFieldCount = len(diffs)
	for i := range diffs {
		if diffs[i].Ignored {
			summary.IgnoredFieldCount++
		} else {
			summary.ActionableFieldCount++
		}
	}
	if len(diffs) > MaxDriftedFieldsPerResource {
		summary.Fields = diffs[:MaxDriftedFieldsPerResource]
		summary.FieldsTruncated = true
	} else {
		summary.Fields = diffs
	}
	return summary
}

// ExtractLatestFieldManager returns the most recent manager and timestamp from
// Kubernetes metadata.managedFields. Returns empty strings/zero time when absent.
func ExtractLatestFieldManager(entries []metav1.ManagedFieldsEntry) (manager string, observedAt time.Time) {
	for i := range entries {
		e := entries[i]
		if e.Manager == "" {
			continue
		}
		if e.Time == nil || e.Time.IsZero() {
			if manager == "" {
				manager = e.Manager
			}
			continue
		}
		if observedAt.IsZero() || e.Time.After(observedAt) {
			observedAt = e.Time.UTC()
			manager = e.Manager
		}
	}
	return manager, observedAt
}

// MatchingIgnoreRules returns the subset of ignoreDiffs that apply to a
// resource identified by group, kind, name, and namespace.
func MatchingIgnoreRules(
	ignoreDiffs []pipelinesv1alpha1.IgnoreDiff,
	group, kind, name, namespace string,
) []pipelinesv1alpha1.IgnoreDiff {
	var matched []pipelinesv1alpha1.IgnoreDiff
	for i := range ignoreDiffs {
		if IgnoreDiffMatches(&ignoreDiffs[i], group, kind, name, namespace) {
			matched = append(matched, ignoreDiffs[i])
		}
	}
	return matched
}

func normalizeDriftPair(desired, live unstructured.Unstructured) (normDesired, normLive unstructured.Unstructured) {
	if desired.GetAPIVersion() == "v1" && desired.GetKind() == "ResourceQuota" {
		desired = normalizeQuotaQuantities(desired)
		live = normalizeQuotaQuantities(live)
	}
	if desired.GetKind() == "NetworkPolicy" && strings.HasPrefix(desired.GetAPIVersion(), "networking.k8s.io/") {
		if normalized, ok := normalizeEmptyNetworkPolicyRules(desired, live); ok {
			desired = normalized
		}
	}
	if desired.Object["stringData"] != nil {
		desired.Object = normalizeSecretStringData(desired.Object)
	}
	return desired, live
}

func matchingIgnorePointers(
	desired, live unstructured.Unstructured,
	ignoreDiffs []pipelinesv1alpha1.IgnoreDiff,
) []string {
	var pointers []string
	for i := range ignoreDiffs {
		rule := &ignoreDiffs[i]
		if ignoreDiffMatches(rule, desired) || ignoreDiffMatches(rule, live) {
			pointers = append(pointers, rule.JSONPointers...)
		}
	}
	return pointers
}

func isPointerIgnored(pointer string, rules []string) bool {
	for _, rule := range rules {
		if rule == "" {
			continue
		}
		if pointer == rule || strings.HasPrefix(pointer, strings.TrimSuffix(rule, "/")+"/") {
			return true
		}
	}
	return false
}

func collectMetaDrift(
	out *[]DriftedFieldDetail,
	desired, live unstructured.Unstructured,
	ignoredPointers []string,
	managers map[string]string,
) {
	collectStringMapDrift(out, []string{"metadata", "labels"}, desired.GetLabels(), live.GetLabels(), ignoredPointers, managers)
	dAnns := stripServerAnnotations(desired.GetAnnotations())
	lAnns := stripServerAnnotations(live.GetAnnotations())
	collectStringMapDrift(out, []string{"metadata", "annotations"}, dAnns, lAnns, ignoredPointers, managers)
}

func collectStringMapDrift(
	out *[]DriftedFieldDetail,
	basePath []string,
	desired, live map[string]string,
	ignoredPointers []string,
	managers map[string]string,
) {
	keys := make([]string, 0, len(desired))
	for k := range desired {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		dv := desired[k]
		lv, exists := live[k]
		if exists && lv == dv {
			continue
		}
		path := appendPath(basePath, k)
		ptr := formatJSONPointer(path)
		liveStr := ""
		if exists {
			liveStr = formatFieldScalar(lv)
		}
		*out = append(*out, DriftedFieldDetail{
			Path:         ptr,
			Desired:      formatFieldScalar(dv),
			Live:         liveStr,
			Ignored:      isPointerIgnored(ptr, ignoredPointers),
			FieldManager: lookupFieldManager(path, managers),
		})
	}
}

func collectPayloadDrift(
	out *[]DriftedFieldDetail,
	desired, live map[string]any,
	isSecret bool,
	ignoredPointers []string,
	managers map[string]string,
) {
	keys := make([]string, 0, len(desired))
	for k := range desired {
		if payloadExcludedKeys[k] {
			continue
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		collectValueDrift(out, []string{k}, desired[k], live[k], isSecret, ignoredPointers, managers)
	}
}

func collectValueDrift(
	out *[]DriftedFieldDetail,
	path []string,
	desired, live any,
	isSecret bool,
	ignoredPointers []string,
	managers map[string]string,
) {
	if handled := collectCompositeDrift(out, path, desired, live, isSecret, ignoredPointers, managers); handled {
		return
	}
	if isResourceQuantityPath(path) && quantitiesEqual(desired, live) {
		return
	}
	if fmt.Sprintf("%v", desired) == fmt.Sprintf("%v", live) {
		return
	}

	ptr := formatJSONPointer(path)
	redact := isSecret && isSecretDataPath(path)
	liveVal := ""
	if live != nil {
		liveVal = formatFieldValue(live, redact)
	}
	*out = append(*out, DriftedFieldDetail{
		Path:         ptr,
		Desired:      formatFieldValue(desired, redact),
		Live:         liveVal,
		Ignored:      isPointerIgnored(ptr, ignoredPointers),
		FieldManager: lookupFieldManager(path, managers),
	})
}

func collectCompositeDrift(
	out *[]DriftedFieldDetail,
	path []string,
	desired, live any,
	isSecret bool,
	ignoredPointers []string,
	managers map[string]string,
) bool {
	if dMap, dOK := desired.(map[string]any); dOK {
		if lMap, lOK := live.(map[string]any); lOK {
			collectMapDrift(out, path, dMap, lMap, isSecret, ignoredPointers, managers)
			return true
		}
	}
	if dSlice, dOK := desired.([]any); dOK {
		if lSlice, lOK := live.([]any); lOK {
			collectSliceDrift(out, path, dSlice, lSlice, isSecret, ignoredPointers, managers)
			return true
		}
	}
	return false
}

func collectMapDrift(
	out *[]DriftedFieldDetail,
	path []string,
	dMap, lMap map[string]any,
	isSecret bool,
	ignoredPointers []string,
	managers map[string]string,
) {
	keys := make([]string, 0, len(dMap))
	for k := range dMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fieldPath := appendPath(path, k)
		dv := dMap[k]
		lv, exists := lMap[k]
		if !exists {
			if dv == nil || isOmittedKubernetesDefault(fieldPath, dv) {
				continue
			}
			ptr := formatJSONPointer(fieldPath)
			*out = append(*out, DriftedFieldDetail{
				Path:         ptr,
				Desired:      formatFieldValue(dv, isSecret && isSecretDataPath(fieldPath)),
				Live:         "",
				Ignored:      isPointerIgnored(ptr, ignoredPointers),
				FieldManager: lookupFieldManager(fieldPath, managers),
			})
			continue
		}
		collectValueDrift(out, fieldPath, dv, lv, isSecret, ignoredPointers, managers)
	}
}

func collectSliceDrift(
	out *[]DriftedFieldDetail,
	path []string,
	dSlice, lSlice []any,
	isSecret bool,
	ignoredPointers []string,
	managers map[string]string,
) {
	if sliceContains(path, dSlice, lSlice) {
		return
	}
	for i, dv := range dSlice {
		idx := strconv.Itoa(i)
		matched, matchIdx := matchNamedSliceElement(dv, lSlice)
		if matched != nil {
			collectValueDrift(out, appendPath(path, strconv.Itoa(matchIdx)), dv, matched, isSecret, ignoredPointers, managers)
			continue
		}
		if i < len(lSlice) {
			collectValueDrift(out, appendPath(path, idx), dv, lSlice[i], isSecret, ignoredPointers, managers)
			continue
		}
		elemPath := appendPath(path, idx)
		ptr := formatJSONPointer(elemPath)
		*out = append(*out, DriftedFieldDetail{
			Path:         ptr,
			Desired:      formatFieldValue(dv, isSecret && isSecretDataPath(elemPath)),
			Live:         "",
			Ignored:      isPointerIgnored(ptr, ignoredPointers),
			FieldManager: lookupFieldManager(elemPath, managers),
		})
	}
}

func matchNamedSliceElement(desired any, liveSlice []any) (matched any, index int) {
	dMap, ok := desired.(map[string]any)
	if !ok {
		return nil, -1
	}
	name, ok := dMap["name"].(string)
	if !ok || name == "" {
		return nil, -1
	}
	for i, lv := range liveSlice {
		lMap, ok := lv.(map[string]any)
		if !ok {
			continue
		}
		if lName, ok := lMap["name"].(string); ok && lName == name {
			return lv, i
		}
	}
	return nil, -1
}

func isSecretDataPath(path []string) bool {
	return len(path) > 0 && (path[0] == "data" || path[0] == "stringData")
}

func formatJSONPointer(segments []string) string {
	var b strings.Builder
	for _, seg := range segments {
		b.WriteByte('/')
		escaped := strings.ReplaceAll(seg, "~", "~0")
		escaped = strings.ReplaceAll(escaped, "/", "~1")
		b.WriteString(escaped)
	}
	return b.String()
}

func formatFieldValue(v any, redact bool) string {
	if redact {
		return redactedFieldValue
	}
	switch val := v.(type) {
	case nil:
		return "null"
	case string:
		return formatFieldScalar(val)
	case bool, int, int32, int64, uint, uint32, uint64, float32, float64:
		return formatFieldScalar(fmt.Sprintf("%v", val))
	default:
		b, err := json.Marshal(val)
		if err != nil {
			return formatFieldScalar(fmt.Sprintf("%v", val))
		}
		return formatFieldScalar(string(b))
	}
}

func formatFieldScalar(s string) string {
	if len(s) <= maxFieldValueChars {
		return s
	}
	return s[:maxFieldValueChars] + "…"
}

// indexManagedFieldOwners parses Kubernetes fieldsV1 trees from managedFields
// into a lightweight path->manager map so drifted fields can attribute their
// controller/manager owner when Kubernetes recorded it.
func indexManagedFieldOwners(entries []metav1.ManagedFieldsEntry) map[string]string {
	if len(entries) == 0 {
		return nil
	}
	sorted := sortManagedFieldsOldestFirst(entries)
	owners := make(map[string]string)
	for i := range sorted {
		entry := sorted[i]
		if entry.Manager == "" || entry.FieldsV1 == nil {
			continue
		}
		raw := entry.FieldsV1.GetRawBytes()
		if len(raw) == 0 {
			continue
		}
		var tree map[string]any
		if err := json.Unmarshal(raw, &tree); err != nil {
			continue
		}
		walkFieldsV1(tree, nil, entry.Manager, owners)
	}
	return owners
}

func sortManagedFieldsOldestFirst(entries []metav1.ManagedFieldsEntry) []metav1.ManagedFieldsEntry {
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b metav1.ManagedFieldsEntry) int {
		ta := managedFieldTime(a.Time)
		tb := managedFieldTime(b.Time)
		if ta.Before(tb) {
			return -1
		}
		if ta.After(tb) {
			return 1
		}
		return 0
	})
	return sorted
}

func managedFieldTime(t *metav1.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.Time
}

func walkFieldsV1(node map[string]any, prefix []string, manager string, owners map[string]string) {
	for rawKey, child := range node {
		var nextPrefix []string
		switch {
		case strings.HasPrefix(rawKey, "f:"):
			nextPrefix = appendPath(prefix, strings.TrimPrefix(rawKey, "f:"))
		case strings.HasPrefix(rawKey, "k:"):
			// List item keyed selector (e.g. k:{"name":"app"}) applies to the parent list path.
			nextPrefix = prefix
		default:
			continue
		}
		if len(nextPrefix) > 0 {
			owners[strings.Join(nextPrefix, ".")] = manager
		}
		if childMap, ok := child.(map[string]any); ok && len(childMap) > 0 {
			walkFieldsV1(childMap, nextPrefix, manager, owners)
		}
	}
}

func lookupFieldManager(path []string, owners map[string]string) string {
	if len(owners) == 0 || len(path) == 0 {
		return ""
	}
	// Strip numeric slice indices when looking up fieldsV1 ownership because
	// Kubernetes keys associative lists by k:{...} rather than numeric index.
	nonNumeric := make([]string, 0, len(path))
	for _, seg := range path {
		if _, err := strconv.Atoi(seg); err == nil {
			continue
		}
		nonNumeric = append(nonNumeric, seg)
	}
	for end := len(nonNumeric); end > 0; end-- {
		if mgr, ok := owners[strings.Join(nonNumeric[:end], ".")]; ok {
			return mgr
		}
	}
	return ""
}
