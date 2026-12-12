package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	sigsyaml "sigs.k8s.io/yaml"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

const (
	// RollbackBindingAnnotation stores the JSON-encoded reviewed rollback binding
	// attached by RollbackRelease and enforced by ReleaseReconciler before apply.
	RollbackBindingAnnotation = "paprika.io/rollback-binding"
	// RollbackSelectionController marks a restore target chosen by controller rules.
	RollbackSelectionController = "controller-selected"
	// RollbackSelectionExplicit marks a restore target explicitly selected from eligible candidates.
	RollbackSelectionExplicit = "explicit"

	rollbackPlanSchemaVersion = "v1"
)

// RollbackBinding captures the exact reviewed identities and hashes that
// RollbackRelease binds execution to and ReleaseReconciler revalidates before apply.
type RollbackBinding struct {
	PlanVersion       string `json:"planVersion"`
	CurrentRelease    string `json:"currentRelease"`
	CurrentReleaseUID string `json:"currentReleaseUid"`
	RestoreRelease    string `json:"restoreRelease"`
	RestoreReleaseUID string `json:"restoreReleaseUid"`
	SnapshotName      string `json:"snapshotName"`
	SnapshotUID       string `json:"snapshotUid"`
	SnapshotHash      string `json:"snapshotHash"`
	TargetStage       string `json:"targetStage"`
	TargetCluster     string `json:"targetCluster,omitempty"`
	TargetConfigHash  string `json:"targetConfigHash"`
	SelectionMode     string `json:"selectionMode"`
}

// RollbackResourceChange summarizes one Kubernetes resource difference between
// the current release's manifest snapshot and the restore snapshot.
type RollbackResourceChange struct {
	APIVersion    string
	Kind          string
	Namespace     string
	Name          string
	ChangeKind    string // "modify", "add", "not-in-restore", "unchanged"
	FieldSummary  string
	BeforeSummary string
	AfterSummary  string
	Summary       string
	ChangedPaths  []string
}

// ReleaseSnapshotName returns the ConfigMap name holding a release's retained
// rendered manifests, matching the release controller's resolution order.
func ReleaseSnapshotName(release *pipelinesv1alpha1.Release) string {
	if release == nil {
		return ""
	}
	if release.Status.RenderedManifestSnapshot != "" {
		return release.Status.RenderedManifestSnapshot
	}
	if release.Spec.ManifestSource != nil {
		return release.Spec.ManifestSource.ConfigMapRef
	}
	return ""
}

// CollectRollbackCandidates selects every eligible rollback candidate for source
// using the release controller's rules: same target, excluding source, excluding
// Failed releases, and requiring a non-empty snapshot reference. Returned newest first.
func CollectRollbackCandidates(
	source *pipelinesv1alpha1.Release,
	list *pipelinesv1alpha1.ReleaseList,
) []*pipelinesv1alpha1.Release {
	if source == nil || list == nil {
		return nil
	}
	candidates := make([]*pipelinesv1alpha1.Release, 0, len(list.Items))
	for i := range list.Items {
		other := &list.Items[i]
		if !isEligibleRollbackCandidate(source, other) {
			continue
		}
		candidates = append(candidates, other)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].CreationTimestamp.Equal(&candidates[j].CreationTimestamp) {
			return candidates[i].Name > candidates[j].Name
		}
		return candidates[i].CreationTimestamp.After(candidates[j].CreationTimestamp.Time)
	})
	return candidates
}

func isEligibleRollbackCandidate(source, candidate *pipelinesv1alpha1.Release) bool {
	if candidate.Name == source.Name {
		return false
	}
	if candidate.Spec.Target != source.Spec.Target {
		return false
	}
	if candidate.Status.Phase == pipelinesv1alpha1.ReleaseFailed {
		return false
	}
	return ReleaseSnapshotName(candidate) != ""
}

// SelectControllerRollbackTarget chooses the controller's default restore target
// from sorted candidates: newest Complete release, else newest eligible candidate.
func SelectControllerRollbackTarget(candidates []*pipelinesv1alpha1.Release) *pipelinesv1alpha1.Release {
	if len(candidates) == 0 {
		return nil
	}
	for _, candidate := range candidates {
		if candidate.Status.Phase == pipelinesv1alpha1.ReleaseComplete {
			return candidate
		}
	}
	return candidates[0]
}

// SnapshotManifestHash computes the immutable SHA-256 digest of a snapshot's
// manifests.yaml payload.
func SnapshotManifestHash(manifests []byte) string {
	sum := sha256.Sum256(manifests)
	return "sha256:" + hex.EncodeToString(sum[:])
}

type targetFingerprintPayload struct {
	Target             string                               `json:"target"`
	StageNamespace     string                               `json:"stageNamespace"`
	StageName          string                               `json:"stageName"`
	StageUID           string                               `json:"stageUid"`
	Ring               int                                  `json:"ring"`
	Cluster            pipelinesv1alpha1.ClusterRef         `json:"cluster"`
	ManagementPolicies []pipelinesv1alpha1.ManagementPolicy `json:"managementPolicies,omitempty"`
	SyncOptions        *pipelinesv1alpha1.SyncOptions       `json:"syncOptions,omitempty"`
}

// TargetConfigFingerprint hashes the resolved Stage identity, Cluster routing
// reference, management policies, and Release sync options so target routing
// changes invalidate a reviewed rollback plan before apply.
func TargetConfigFingerprint(stage *pipelinesv1alpha1.Stage, release *pipelinesv1alpha1.Release) string {
	payload := targetFingerprintPayload{}
	if release != nil {
		payload.Target = release.Spec.Target
		payload.SyncOptions = release.Spec.SyncOptions
	}
	if stage != nil {
		payload.StageNamespace = stage.Namespace
		payload.StageName = stage.Name
		payload.StageUID = string(stage.UID)
		payload.Ring = stage.Spec.Ring
		payload.Cluster = stage.Spec.Cluster
		payload.ManagementPolicies = stage.Spec.ManagementPolicies
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte(payload.Target + "|" + payload.StageUID)
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ComputeRollbackPlanVersion computes a deterministic plan version token bound
// to current release UID, restore release UID, snapshot identity/hash, and target config hash.
func ComputeRollbackPlanVersion(b *RollbackBinding) string {
	if b == nil {
		return ""
	}
	canonical := strings.Join([]string{
		rollbackPlanSchemaVersion,
		b.CurrentRelease,
		b.CurrentReleaseUID,
		b.RestoreRelease,
		b.RestoreReleaseUID,
		b.SnapshotName,
		b.SnapshotUID,
		b.SnapshotHash,
		b.TargetStage,
		b.TargetConfigHash,
	}, "|")
	sum := sha256.Sum256([]byte(canonical))
	return "rbp-" + hex.EncodeToString(sum[:])[:12]
}

// MarshalRollbackBinding serializes a binding for the release annotation.
func MarshalRollbackBinding(b *RollbackBinding) (string, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return "", fmt.Errorf("marshal rollback binding: %w", err)
	}
	return string(raw), nil
}

// UnmarshalRollbackBinding parses a binding from the release annotation.
func UnmarshalRollbackBinding(raw string) (*RollbackBinding, error) {
	var b RollbackBinding
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return nil, fmt.Errorf("parse rollback binding: %w", err)
	}
	if b.PlanVersion == "" || b.RestoreRelease == "" || b.SnapshotName == "" || b.SnapshotHash == "" {
		return nil, errors.New("rollback binding is missing required snapshot or plan identity")
	}
	return &b, nil
}

// ValidateRollbackBinding enforces every bound identity and hash before rollback
// manifests are applied.
func ValidateRollbackBinding(
	binding *RollbackBinding,
	current *pipelinesv1alpha1.Release,
	target *pipelinesv1alpha1.Release,
	snapshotCM *corev1.ConfigMap,
	stage *pipelinesv1alpha1.Stage,
) error {
	if err := validateBoundReleases(binding, current, target); err != nil {
		return err
	}
	if err := validateBoundSnapshot(binding, snapshotCM); err != nil {
		return err
	}
	if stage == nil {
		return fmt.Errorf("target stage %q is unavailable; refresh rollback plan before executing", binding.TargetStage)
	}
	liveTargetHash := TargetConfigFingerprint(stage, current)
	if liveTargetHash != binding.TargetConfigHash {
		return fmt.Errorf(
			"target routing or stage configuration for %q changed since plan %s; refresh rollback plan before executing",
			current.Spec.Target, binding.PlanVersion,
		)
	}
	wantVersion := ComputeRollbackPlanVersion(binding)
	if binding.PlanVersion != wantVersion {
		return fmt.Errorf("rollback plan version %q does not match bound snapshot and target identity; refresh rollback plan", binding.PlanVersion)
	}
	return nil
}

func validateBoundReleases(
	binding *RollbackBinding,
	current *pipelinesv1alpha1.Release,
	target *pipelinesv1alpha1.Release,
) error {
	if binding == nil || current == nil {
		return errors.New("rollback binding and current release are required")
	}
	if binding.CurrentReleaseUID != "" && string(current.UID) != binding.CurrentReleaseUID {
		return fmt.Errorf("current release identity changed (expected UID %q, live UID %q); refresh rollback plan", binding.CurrentReleaseUID, string(current.UID))
	}
	if target == nil {
		return fmt.Errorf("bound restore release %q no longer exists; refresh rollback plan", binding.RestoreRelease)
	}
	if target.Name != binding.RestoreRelease {
		return fmt.Errorf("restore release mismatch (expected %q, got %q)", binding.RestoreRelease, target.Name)
	}
	if binding.RestoreReleaseUID != "" && string(target.UID) != binding.RestoreReleaseUID {
		return fmt.Errorf("restore release %q identity changed (expected UID %q, live UID %q); refresh rollback plan", target.Name, binding.RestoreReleaseUID, string(target.UID))
	}
	if !isEligibleRollbackCandidate(current, target) {
		return fmt.Errorf("restore release %q is no longer an eligible rollback target for %q (phase=%s, target=%s)", target.Name, current.Name, target.Status.Phase, target.Spec.Target)
	}
	return nil
}

func validateBoundSnapshot(binding *RollbackBinding, snapshotCM *corev1.ConfigMap) error {
	if snapshotCM == nil {
		return fmt.Errorf("bound restore snapshot ConfigMap %q is missing or deleted; refresh rollback plan", binding.SnapshotName)
	}
	if snapshotCM.Name != binding.SnapshotName {
		return fmt.Errorf("restore snapshot name mismatch (expected %q, got %q)", binding.SnapshotName, snapshotCM.Name)
	}
	if binding.SnapshotUID != "" && string(snapshotCM.UID) != binding.SnapshotUID {
		return fmt.Errorf("restore snapshot ConfigMap %q was replaced (expected UID %q, live UID %q); refresh rollback plan", snapshotCM.Name, binding.SnapshotUID, string(snapshotCM.UID))
	}
	manifests, ok := snapshotCM.Data["manifests.yaml"]
	if !ok || strings.TrimSpace(manifests) == "" {
		return fmt.Errorf("restore snapshot ConfigMap %q is missing manifests.yaml payload", snapshotCM.Name)
	}
	liveHash := SnapshotManifestHash([]byte(manifests))
	if liveHash != binding.SnapshotHash {
		return fmt.Errorf("restore snapshot %q content changed (expected %s, live %s); refresh rollback plan", snapshotCM.Name, shortDigest(binding.SnapshotHash), shortDigest(liveHash))
	}
	return nil
}

func shortDigest(digest string) string {
	trimmed := strings.TrimPrefix(digest, "sha256:")
	if len(trimmed) <= 12 {
		return digest
	}
	return "sha256:" + trimmed[:12]
}

// ComputeRollbackResourceDelta parses current and restore YAML bundles and
// returns a deterministic per-resource change ledger.
func ComputeRollbackResourceDelta(currentManifests, restoreManifests []byte) ([]RollbackResourceChange, error) {
	currentObjs, err := parseManifestDocuments(currentManifests)
	if err != nil {
		return nil, fmt.Errorf("parse current release manifests: %w", err)
	}
	restoreObjs, err := parseManifestDocuments(restoreManifests)
	if err != nil {
		return nil, fmt.Errorf("parse restore snapshot manifests: %w", err)
	}

	keys := unionResourceKeys(currentObjs, restoreObjs)
	changes := make([]RollbackResourceChange, 0, len(keys))
	for _, key := range keys {
		cur := currentObjs[key]
		rest := restoreObjs[key]
		changes = append(changes, buildResourceChange(cur, rest))
	}

	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Kind != changes[j].Kind {
			return changes[i].Kind < changes[j].Kind
		}
		if changes[i].Namespace != changes[j].Namespace {
			return changes[i].Namespace < changes[j].Namespace
		}
		return changes[i].Name < changes[j].Name
	})
	return changes, nil
}

func parseManifestDocuments(raw []byte) (map[string]*unstructured.Unstructured, error) {
	objs := make(map[string]*unstructured.Unstructured)
	if strings.TrimSpace(string(raw)) == "" {
		return objs, nil
	}
	docs := splitYAMLDocuments(string(raw))
	for _, doc := range docs {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		var m map[string]any
		if err := sigsyaml.Unmarshal([]byte(doc), &m); err != nil {
			return nil, fmt.Errorf("unmarshal manifest YAML: %w", err)
		}
		if len(m) == 0 {
			continue
		}
		obj := &unstructured.Unstructured{Object: m}
		if obj.GetKind() == "" || obj.GetName() == "" {
			continue
		}
		key := fmt.Sprintf("%s|%s|%s|%s", obj.GetAPIVersion(), obj.GetKind(), obj.GetNamespace(), obj.GetName())
		objs[key] = obj
	}
	return objs, nil
}

func splitYAMLDocuments(input string) []string {
	lines := strings.Split(input, "\n")
	var docs []string
	var buf strings.Builder
	for _, line := range lines {
		if strings.TrimSpace(line) == "---" {
			docs = append(docs, buf.String())
			buf.Reset()
			continue
		}
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	if buf.Len() > 0 {
		docs = append(docs, buf.String())
	}
	return docs
}

func unionResourceKeys(a, b map[string]*unstructured.Unstructured) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		seen[k] = struct{}{}
	}
	for k := range b {
		seen[k] = struct{}{}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func buildResourceChange(cur, rest *unstructured.Unstructured) RollbackResourceChange {
	ref := rest
	if ref == nil {
		ref = cur
	}
	change := RollbackResourceChange{
		APIVersion: ref.GetAPIVersion(),
		Kind:       ref.GetKind(),
		Namespace:  ref.GetNamespace(),
		Name:       ref.GetName(),
	}

	switch {
	case cur == nil && rest != nil:
		change.ChangeKind = "add"
		change.FieldSummary = "Resource"
		change.Summary = "Re-applied from restore snapshot (absent from current snapshot)"
	case cur != nil && rest == nil:
		change.ChangeKind = "not-in-restore"
		change.FieldSummary = "Resource"
		change.Summary = "Present in current snapshot only (not deleted automatically by rollback)"
	case reflect.DeepEqual(cur.Object, rest.Object):
		change.ChangeKind = "unchanged"
		change.FieldSummary = "State"
		change.Summary = "Unchanged"
	default:
		change.ChangeKind = "modify"
		paths := diffObjectPaths("", cur.Object, rest.Object)
		change.ChangedPaths = paths
		summarizeModifiedResource(&change, cur, rest)
	}
	return change
}

func summarizeModifiedResource(change *RollbackResourceChange, cur, rest *unstructured.Unstructured) {
	if beforeImg, afterImg, ok := firstContainerImageDiff(cur, rest); ok {
		change.FieldSummary = "Image"
		change.BeforeSummary = beforeImg
		change.AfterSummary = afterImg
		change.Summary = fmt.Sprintf("Image %s → %s", beforeImg, afterImg)
		return
	}
	if cur.GetKind() == "Secret" {
		change.FieldSummary = "Secret"
		change.BeforeSummary = "<redacted>"
		change.AfterSummary = "<redacted>"
		change.Summary = fmt.Sprintf("Secret data changes (%d path(s), values redacted)", len(change.ChangedPaths))
		return
	}
	if cur.GetKind() == "ConfigMap" {
		if beforeCfg, afterCfg, key, ok := firstConfigMapDataDiff(cur, rest); ok {
			change.FieldSummary = "Config"
			change.BeforeSummary = beforeCfg
			change.AfterSummary = afterCfg
			change.Summary = fmt.Sprintf("Config %s: %s → %s", key, beforeCfg, afterCfg)
			return
		}
	}
	if beforeRep, afterRep, ok := replicasDiff(cur, rest); ok {
		change.FieldSummary = "Replicas"
		change.BeforeSummary = beforeRep
		change.AfterSummary = afterRep
		change.Summary = fmt.Sprintf("Replicas %s → %s", beforeRep, afterRep)
		return
	}
	change.FieldSummary = "Manifest"
	if len(change.ChangedPaths) == 1 {
		change.Summary = "Changes " + change.ChangedPaths[0]
	} else {
		change.Summary = fmt.Sprintf("%d field(s) change", len(change.ChangedPaths))
	}
}

func firstContainerImageDiff(cur, rest *unstructured.Unstructured) (before, after string, ok bool) {
	curImgs := extractContainerImages(cur)
	restImgs := extractContainerImages(rest)
	for name, curImg := range curImgs {
		if restImg, exists := restImgs[name]; exists && curImg != restImg {
			return curImg, restImg, true
		}
	}
	return "", "", false
}

func extractContainerImages(obj *unstructured.Unstructured) map[string]string {
	containers, found, err := unstructured.NestedSlice(obj.Object, "spec", "template", "spec", "containers")
	if err != nil || !found {
		return nil
	}
	images := make(map[string]string, len(containers))
	for _, entry := range containers {
		cMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		name, nameOK := cMap["name"].(string)
		img, imgOK := cMap["image"].(string)
		if nameOK && imgOK && name != "" && img != "" {
			images[name] = img
		}
	}
	return images
}

func firstConfigMapDataDiff(cur, rest *unstructured.Unstructured) (before, after, key string, ok bool) {
	curData, _, curErr := unstructured.NestedStringMap(cur.Object, "data")
	restData, _, restErr := unstructured.NestedStringMap(rest.Object, "data")
	if curErr != nil || restErr != nil {
		return "", "", "", false
	}
	keys := make([]string, 0, len(curData)+len(restData))
	seen := make(map[string]struct{}, len(curData)+len(restData))
	for k := range curData {
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	for k := range restData {
		if _, exists := seen[k]; !exists {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if curData[k] != restData[k] {
			return truncateSummary(curData[k]), truncateSummary(restData[k]), k, true
		}
	}
	return "", "", "", false
}

func replicasDiff(cur, rest *unstructured.Unstructured) (before, after string, ok bool) {
	curRep, curFound, curErr := unstructured.NestedInt64(cur.Object, "spec", "replicas")
	restRep, restFound, restErr := unstructured.NestedInt64(rest.Object, "spec", "replicas")
	if curErr != nil || restErr != nil || (!curFound && !restFound) || curRep == restRep {
		return "", "", false
	}
	return strconv.FormatInt(curRep, 10), strconv.FormatInt(restRep, 10), true
}

func truncateSummary(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return "(unset)"
	}
	if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
		trimmed = trimmed[:idx] + "…"
	}
	if len(trimmed) > 48 {
		return trimmed[:47] + "…"
	}
	return trimmed
}

func diffObjectPaths(prefix string, a, b any) []string {
	if reflect.DeepEqual(a, b) {
		return nil
	}
	mapA, okA := a.(map[string]any)
	mapB, okB := b.(map[string]any)
	if okA && okB {
		return diffMapPaths(prefix, mapA, mapB)
	}
	if prefix == "" {
		return []string{"."}
	}
	return []string{prefix}
}

func diffMapPaths(prefix string, a, b map[string]any) []string {
	keySet := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		keySet[k] = struct{}{}
	}
	for k := range b {
		keySet[k] = struct{}{}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var paths []string
	for _, k := range keys {
		next := k
		if prefix != "" {
			next = prefix + "." + k
		}
		paths = append(paths, diffObjectPaths(next, a[k], b[k])...)
		if len(paths) >= 16 {
			return paths[:16]
		}
	}
	return paths
}
