package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8syaml "sigs.k8s.io/yaml"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/engine/hooks"
)

const (
	// DeploymentPreflightPointInTimeNotice states the point-in-time non-atomic
	// honesty guarantee required by F25 (#242).
	DeploymentPreflightPointInTimeNotice = "Preflight is point-in-time evidence only; no changes were applied. Passed checks do not make multi-resource apply atomic or guarantee eventual workload health."

	// DeploymentPreflightRevalidationNotice states the plan binding contract.
	DeploymentPreflightRevalidationNotice = "Plan results are bound to candidate content hash, configuration hash, target identity, and observation time. Later execution revalidates live state and rejects expired or drifted plans."

	// DefaultPreflightPlanTTL bounds how long a preflight snapshot is considered fresh.
	DefaultPreflightPlanTTL = 15 * time.Minute

	// PruneAnnotationKey matches the controller's opt-out annotation.
	PruneAnnotationKey = "paprika.io/prune"
)

// PreflightCapabilityState represents one operation's transport/runtime support.
type PreflightCapabilityState string

const (
	CapabilitySupported   PreflightCapabilityState = "Supported"
	CapabilityUnsupported PreflightCapabilityState = "Unsupported"
	CapabilityUnreachable PreflightCapabilityState = "Unreachable"
	CapabilityNotChecked  PreflightCapabilityState = "Not checked"
	CapabilityFailed      PreflightCapabilityState = "Failed"
)

// PreflightAction is the planned resource operation.
type PreflightAction string

const (
	PreflightActionCreate         PreflightAction = "Create"
	PreflightActionUpdate         PreflightAction = "Update"
	PreflightActionProposedPrune  PreflightAction = "Proposed prune"
	PreflightActionPruneProtected PreflightAction = "Prune protected"
	PreflightActionUnchanged      PreflightAction = "Unchanged"
	PreflightActionHook           PreflightAction = "Hook"
	PreflightActionUnknown        PreflightAction = "Unknown"
)

// PreflightResourceStatus summarizes the per-resource evaluation state.
type PreflightResourceStatus string

const (
	PreflightStatusAdmissionPassed PreflightResourceStatus = "Admission passed"
	PreflightStatusReview          PreflightResourceStatus = "Review"
	PreflightStatusBlocked         PreflightResourceStatus = "Blocked"
	PreflightStatusUnchanged       PreflightResourceStatus = "Unchanged"
	PreflightStatusUnknown         PreflightResourceStatus = "Unknown"
)

// TargetCapabilityInputs captures all observed transport/config facts for
// deriving separate operation capabilities without conflating them.
type TargetCapabilityInputs struct {
	ClusterMode            clustersv1alpha1.ClusterMode
	ClusterUnreachable     bool
	ClusterUnavailableWhy  string
	LiveReadClientPresent  bool
	IncludeAdmission       bool
	CallerCanWrite         bool
	HasVerificationChecks  bool
	HasRollout             bool
	RequiredHookNames      []string
	AdmissionChecksPassed  int
	AdmissionChecksFailed  int
	AdmissionChecksUnknown int
	ManagementPolicies     []pipelinesv1alpha1.ManagementPolicy
}

// PreflightCapabilityEntry describes one operation capability.
type PreflightCapabilityEntry struct {
	Operation string
	State     PreflightCapabilityState
	Detail    string
}

// PreflightCapabilities holds all six separately evaluated operation states.
type PreflightCapabilities struct {
	Apply        PreflightCapabilityEntry
	Read         PreflightCapabilityEntry
	Verification PreflightCapabilityEntry
	Hooks        PreflightCapabilityEntry
	Rollout      PreflightCapabilityEntry
	Admission    PreflightCapabilityEntry
}

// EvaluateTargetCapabilities derives explicit, independent capability states
// for apply, live-read, verification, hooks, rollout, and server admission.
func EvaluateTargetCapabilities(in *TargetCapabilityInputs) PreflightCapabilities {
	caps := PreflightCapabilities{
		Apply:        evalApplyCapability(in),
		Read:         evalReadCapability(in),
		Verification: evalVerificationCapability(in),
		Hooks:        evalHooksCapability(in),
		Rollout:      evalRolloutCapability(in),
		Admission:    evalAdmissionCapability(in),
	}
	return caps
}

func evalApplyCapability(in *TargetCapabilityInputs) PreflightCapabilityEntry {
	if !pipelinesv1alpha1.Allows(in.ManagementPolicies, pipelinesv1alpha1.ManagementPolicyApply) {
		return PreflightCapabilityEntry{
			Operation: "apply",
			State:     CapabilityUnsupported,
			Detail:    "Effective cluster and stage managementPolicies exclude Apply.",
		}
	}
	if in.ClusterUnreachable {
		return PreflightCapabilityEntry{
			Operation: "apply",
			State:     CapabilityUnreachable,
			Detail:    fallbackReason(in.ClusterUnavailableWhy, "Target cluster is unreachable."),
		}
	}
	if in.ClusterMode == clustersv1alpha1.ClusterModeAgent {
		return PreflightCapabilityEntry{
			Operation: "apply",
			State:     CapabilitySupported,
			Detail:    "Supported via satellite apply dispatch (no live read or hook API).",
		}
	}
	return PreflightCapabilityEntry{
		Operation: "apply",
		State:     CapabilitySupported,
		Detail:    "Supported via direct Kubernetes API apply.",
	}
}

func evalReadCapability(in *TargetCapabilityInputs) PreflightCapabilityEntry {
	if !pipelinesv1alpha1.Allows(in.ManagementPolicies, pipelinesv1alpha1.ManagementPolicyObserve) {
		return PreflightCapabilityEntry{
			Operation: "read",
			State:     CapabilityUnsupported,
			Detail:    "Effective cluster and stage managementPolicies exclude Observe.",
		}
	}
	if in.ClusterMode == clustersv1alpha1.ClusterModeAgent {
		return PreflightCapabilityEntry{
			Operation: "read",
			State:     CapabilityUnsupported,
			Detail:    "Satellite agent clusters do not serve live resource reads from the control plane.",
		}
	}
	if in.ClusterUnreachable || !in.LiveReadClientPresent {
		return PreflightCapabilityEntry{
			Operation: "read",
			State:     CapabilityUnreachable,
			Detail:    fallbackReason(in.ClusterUnavailableWhy, "Target cluster live read client is unavailable."),
		}
	}
	return PreflightCapabilityEntry{
		Operation: "read",
		State:     CapabilitySupported,
		Detail:    "Authorized live reads against resolved target cluster.",
	}
}

func evalVerificationCapability(in *TargetCapabilityInputs) PreflightCapabilityEntry {
	if !in.HasVerificationChecks {
		return PreflightCapabilityEntry{
			Operation: "verification",
			State:     CapabilityNotChecked,
			Detail:    "No post-deploy verification checks configured on this stage or application.",
		}
	}
	return PreflightCapabilityEntry{
		Operation: "verification",
		State:     CapabilitySupported,
		Detail:    "Verification checks are configured for post-deploy execution.",
	}
}

func evalHooksCapability(in *TargetCapabilityInputs) PreflightCapabilityEntry {
	if !pipelinesv1alpha1.Allows(in.ManagementPolicies, pipelinesv1alpha1.ManagementPolicyApply) {
		return PreflightCapabilityEntry{
			Operation: "hooks",
			State:     CapabilityUnsupported,
			Detail:    "Effective cluster and stage managementPolicies exclude Apply (required for sync hooks).",
		}
	}
	if in.ClusterMode == clustersv1alpha1.ClusterModeAgent {
		detail := "Lifecycle hooks require direct target API access and are unsupported on satellite agent clusters."
		if len(in.RequiredHookNames) > 0 {
			detail = fmt.Sprintf("Required hook(s) (%s) cannot run: satellite agent clusters do not support hook execution.", strings.Join(in.RequiredHookNames, ", "))
		}
		return PreflightCapabilityEntry{
			Operation: "hooks",
			State:     CapabilityUnsupported,
			Detail:    detail,
		}
	}
	if in.ClusterUnreachable || !in.LiveReadClientPresent {
		return PreflightCapabilityEntry{
			Operation: "hooks",
			State:     CapabilityUnreachable,
			Detail:    fallbackReason(in.ClusterUnavailableWhy, "Target cluster cannot be reached for hook execution."),
		}
	}
	if len(in.RequiredHookNames) == 0 {
		return PreflightCapabilityEntry{
			Operation: "hooks",
			State:     CapabilitySupported,
			Detail:    "Direct hook execution is supported; no hooks declared in candidate manifests.",
		}
	}
	return PreflightCapabilityEntry{
		Operation: "hooks",
		State:     CapabilitySupported,
		Detail:    fmt.Sprintf("Direct hook execution is supported (%d declared hook(s)); hooks are not executed during preflight.", len(in.RequiredHookNames)),
	}
}

func evalRolloutCapability(in *TargetCapabilityInputs) PreflightCapabilityEntry {
	if in.ClusterMode == clustersv1alpha1.ClusterModeAgent {
		return PreflightCapabilityEntry{
			Operation: "rollout",
			State:     CapabilityUnsupported,
			Detail:    "Progressive Rollouts require direct kubeconfig access and are unsupported on satellite agent clusters.",
		}
	}
	if !pipelinesv1alpha1.Allows(in.ManagementPolicies, pipelinesv1alpha1.ManagementPolicyRollout) {
		return PreflightCapabilityEntry{
			Operation: "rollout",
			State:     CapabilityUnsupported,
			Detail:    "Effective cluster and stage managementPolicies exclude Rollout.",
		}
	}
	if !in.HasRollout {
		return PreflightCapabilityEntry{
			Operation: "rollout",
			State:     CapabilityNotChecked,
			Detail:    "No progressive Rollout attached or rollout progression not evaluated in preflight.",
		}
	}
	if in.ClusterUnreachable {
		return PreflightCapabilityEntry{
			Operation: "rollout",
			State:     CapabilityUnreachable,
			Detail:    fallbackReason(in.ClusterUnavailableWhy, "Target cluster is unreachable for rollout inspection."),
		}
	}
	return PreflightCapabilityEntry{
		Operation: "rollout",
		State:     CapabilityNotChecked,
		Detail:    "Rollout progression is not simulated during read-only preflight.",
	}
}

func evalAdmissionCapability(in *TargetCapabilityInputs) PreflightCapabilityEntry {
	if in.ClusterMode == clustersv1alpha1.ClusterModeAgent {
		return PreflightCapabilityEntry{
			Operation: "admission",
			State:     CapabilityUnsupported,
			Detail:    "Server-side dryRun=All admission is unsupported on satellite agent clusters.",
		}
	}
	if !in.IncludeAdmission {
		return PreflightCapabilityEntry{
			Operation: "admission",
			State:     CapabilityNotChecked,
			Detail:    "Server-side dryRun=All admission checks were skipped by request.",
		}
	}
	if !in.CallerCanWrite {
		return PreflightCapabilityEntry{
			Operation: "admission",
			State:     CapabilityNotChecked,
			Detail:    "Write authorization is required to run server-side dryRun=All admission checks.",
		}
	}
	if in.ClusterUnreachable || !in.LiveReadClientPresent {
		return PreflightCapabilityEntry{
			Operation: "admission",
			State:     CapabilityUnreachable,
			Detail:    fallbackReason(in.ClusterUnavailableWhy, "Target cluster API is unavailable for dryRun=All admission."),
		}
	}
	return evalAdmissionOutcome(in)
}

func evalAdmissionOutcome(in *TargetCapabilityInputs) PreflightCapabilityEntry {
	switch {
	case in.AdmissionChecksFailed > 0:
		return PreflightCapabilityEntry{
			Operation: "admission",
			State:     CapabilityFailed,
			Detail:    fmt.Sprintf("%d passed, %d failed via server-side dryRun=All.", in.AdmissionChecksPassed, in.AdmissionChecksFailed),
		}
	case in.AdmissionChecksPassed > 0 && in.AdmissionChecksUnknown > 0:
		return PreflightCapabilityEntry{
			Operation: "admission",
			State:     CapabilitySupported,
			Detail:    fmt.Sprintf("%d passed, %d unchecked via server-side dryRun=All.", in.AdmissionChecksPassed, in.AdmissionChecksUnknown),
		}
	case in.AdmissionChecksPassed == 0 && in.AdmissionChecksUnknown > 0:
		return PreflightCapabilityEntry{
			Operation: "admission",
			State:     CapabilityNotChecked,
			Detail:    fmt.Sprintf("%d resource(s) could not be mapped for server-side dryRun=All admission.", in.AdmissionChecksUnknown),
		}
	case in.AdmissionChecksPassed == 0:
		return PreflightCapabilityEntry{
			Operation: "admission",
			State:     CapabilitySupported,
			Detail:    "No creates, updates, or prunes required server-side dryRun=All checks.",
		}
	default:
		return PreflightCapabilityEntry{
			Operation: "admission",
			State:     CapabilitySupported,
			Detail:    fmt.Sprintf("%d check(s) passed via server-side dryRun=All.", in.AdmissionChecksPassed),
		}
	}
}

// PreflightHookSummary describes one declared hook found in candidate manifests.
type PreflightHookSummary struct {
	Kind         string
	Name         string
	Namespace    string
	Phase        string
	DeletePolicy string
}

func parsePreflightYAMLObjects(rawManifests []byte) ([]*unstructured.Unstructured, error) {
	docs := SplitYAMLDocuments(rawManifests)
	objs := make([]*unstructured.Unstructured, 0, len(docs))
	for i, doc := range docs {
		if strings.TrimSpace(string(doc)) == "" {
			continue
		}
		var raw map[string]any
		if err := k8syaml.Unmarshal(doc, &raw); err != nil {
			return nil, fmt.Errorf("document %d: %w", i, err)
		}
		if len(raw) == 0 {
			continue
		}
		obj := &unstructured.Unstructured{Object: raw}
		if obj.GetKind() == "" {
			continue
		}
		objs = append(objs, obj)
	}
	return objs, nil
}

// PartitionPreflightManifests splits raw YAML manifests into Sync-phase objects
// and declared lifecycle hook summaries without mutating anything.
func PartitionPreflightManifests(rawManifests []byte, defaultNamespace string) (syncObjs []*unstructured.Unstructured, declaredHooks []PreflightHookSummary, err error) {
	if len(rawManifests) == 0 {
		return nil, nil, nil
	}
	parsed, err := parsePreflightYAMLObjects(rawManifests)
	if err != nil {
		return nil, nil, fmt.Errorf("parse candidate manifests: %w", err)
	}
	paired, err := hooks.PairWithBytes(parsed, rawManifests)
	if err != nil {
		// Fallback when document splits differ (e.g. leading/trailing comments):
		// classify objects directly without preserving raw byte pairing.
		paired = make([]hooks.PairedObj, len(parsed))
		for i, obj := range parsed {
			paired[i] = hooks.PairedObj{Obj: obj}
		}
	}
	bucket, err := hooks.ClassifyPaired(paired)
	if err != nil {
		return nil, nil, fmt.Errorf("classify candidate hooks: %w", err)
	}

	syncObjs = make([]*unstructured.Unstructured, 0, len(bucket.Sync))
	for _, r := range bucket.Sync {
		syncObjs = append(syncObjs, r.Obj)
	}
	appendHooks := func(list []hooks.Resource) {
		for _, r := range list {
			ns := r.Obj.GetNamespace()
			if ns == "" {
				ns = defaultNamespace
			}
			declaredHooks = append(declaredHooks, PreflightHookSummary{
				Kind:         r.Obj.GetKind(),
				Name:         r.Obj.GetName(),
				Namespace:    ns,
				Phase:        string(r.Phase),
				DeletePolicy: r.DeletePolicy,
			})
		}
	}
	appendHooks(bucket.PreSync)
	appendHooks(bucket.PostSync)
	appendHooks(bucket.SyncFail)
	return syncObjs, declaredHooks, nil
}

// EvaluatePruneProtection determines whether a prune candidate is allowed to be
// proposed for pruning or protected by annotation, cluster-scope allowlist, or
// management policy.
func EvaluatePruneProtection(
	live *unstructured.Unstructured,
	kind string,
	clusterScoped bool,
	syncOpts *pipelinesv1alpha1.SyncOptions,
	managementPolicies []pipelinesv1alpha1.ManagementPolicy,
) (protected bool, reason string) {
	if syncOpts == nil || !syncOpts.Prune {
		return true, "SyncOptions.Prune is disabled; stale resource is retained."
	}
	if live != nil {
		if live.GetAnnotations()[PruneAnnotationKey] == "false" {
			return true, "Protected by annotation paprika.io/prune: \"false\"."
		}
		if len(live.GetOwnerReferences()) > 0 {
			return true, "Resource has Kubernetes ownerReferences and is not pruned directly."
		}
	}
	if !pipelinesv1alpha1.Allows(managementPolicies, pipelinesv1alpha1.ManagementPolicyPrune) {
		return true, "Effective cluster and stage managementPolicies exclude Prune."
	}
	if clusterScoped {
		allowlist := effectiveClusterPruneAllowlist(syncOpts)
		if !slices.Contains(allowlist, kind) {
			return true, fmt.Sprintf("Cluster-scoped kind %s is excluded from effective pruneClusterScopedKinds.", kind)
		}
	}
	return false, ""
}

func effectiveClusterPruneAllowlist(syncOpts *pipelinesv1alpha1.SyncOptions) []string {
	if syncOpts != nil && len(syncOpts.PruneClusterScopedKinds) > 0 {
		return syncOpts.PruneClusterScopedKinds
	}
	return []string{"ClusterRole", "ClusterRoleBinding"}
}

// PreflightPlanBinding binds a preflight plan to immutable candidate content,
// resolved configuration, and target identity.
type PreflightPlanBinding struct {
	PlanID      string
	ContentHash string
	ConfigHash  string
}

// ComputePreflightPlanBinding computes deterministic SHA-256 hashes and a short
// human plan identifier (`pln-<6hex>`).
func ComputePreflightPlanBinding(
	rawManifests []byte,
	app *pipelinesv1alpha1.Application,
	stage *pipelinesv1alpha1.Stage,
	clusterKey, targetNamespace, candidateVersion string,
) PreflightPlanBinding {
	contentSum := sha256.Sum256(rawManifests)
	contentHash := hex.EncodeToString(contentSum[:])

	cfgPayload := struct {
		CandidateVersion  string                               `json:"candidateVersion"`
		ClusterKey        string                               `json:"clusterKey"`
		TargetNamespace   string                               `json:"targetNamespace"`
		SyncOptions       *pipelinesv1alpha1.SyncOptions       `json:"syncOptions,omitempty"`
		IgnoreDifferences []pipelinesv1alpha1.IgnoreDiff       `json:"ignoreDifferences,omitempty"`
		StageName         string                               `json:"stageName,omitempty"`
		StagePolicies     []pipelinesv1alpha1.ManagementPolicy `json:"stagePolicies,omitempty"`
	}{
		CandidateVersion: candidateVersion,
		ClusterKey:       clusterKey,
		TargetNamespace:  targetNamespace,
	}
	if app != nil {
		cfgPayload.SyncOptions = app.Spec.SyncOptions
		cfgPayload.IgnoreDifferences = app.Spec.IgnoreDifferences
	}
	if stage != nil {
		cfgPayload.StageName = stage.Name
		cfgPayload.StagePolicies = stage.Spec.ManagementPolicies
	}
	cfgBytes, marshalErr := json.Marshal(cfgPayload)
	if marshalErr != nil {
		cfgBytes = []byte(candidateVersion + "|" + clusterKey + "|" + targetNamespace)
	}
	cfgSum := sha256.Sum256(cfgBytes)
	configHash := hex.EncodeToString(cfgSum[:])

	planSum := sha256.Sum256([]byte(contentHash + "|" + configHash + "|" + clusterKey + "|" + targetNamespace))
	planID := "pln-" + hex.EncodeToString(planSum[:3])

	return PreflightPlanBinding{
		PlanID:      planID,
		ContentHash: contentHash,
		ConfigHash:  configHash,
	}
}

// CollectPreflightBlockers synthesizes explicit blocking reasons across
// capabilities, required hooks, local policies, and admission failures.
// Notice: admission passes NEVER suppress an unsupported required hook or
// policy violation!
func CollectPreflightBlockers(
	caps *PreflightCapabilities,
	requiredHooks []PreflightHookSummary,
	enforcedPolicyFailures int,
	admissionFailures int,
) []string {
	var blockers []string
	if caps.Apply.State == CapabilityUnreachable || caps.Apply.State == CapabilityUnsupported {
		blockers = append(blockers, "Target apply unavailable: "+caps.Apply.Detail)
	}
	if len(requiredHooks) > 0 && (caps.Hooks.State == CapabilityUnsupported || caps.Hooks.State == CapabilityUnreachable) {
		blockers = append(blockers, caps.Hooks.Detail)
	}
	if enforcedPolicyFailures > 0 {
		blockers = append(blockers, fmt.Sprintf("%d enforced local policy check(s) failed.", enforcedPolicyFailures))
	}
	if admissionFailures > 0 {
		blockers = append(blockers, fmt.Sprintf("%d server-side dryRun=All admission check(s) failed.", admissionFailures))
	}
	return blockers
}

func fallbackReason(primary, fallback string) string {
	if strings.TrimSpace(primary) != "" {
		return strings.TrimSpace(primary)
	}
	return fallback
}
