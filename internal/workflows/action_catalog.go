package workflows

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrRevisionConflict indicates an optimistic concurrency conflict on draft save or publish.
var ErrRevisionConflict = errors.New("action revision conflict")

// ErrValidationBlocked indicates publishing was blocked by contract validation errors.
var ErrValidationBlocked = errors.New("action contract validation failed")

// ErrDraftNotFound indicates publish was attempted without an active draft.
var ErrDraftNotFound = errors.New("no active draft to publish")

// BuiltinActions returns the maintained native and Kubernetes Job action catalogue.
func BuiltinActions(namespace, project string) []ActionRecord {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "paprika-system"
	}
	proj := strings.TrimSpace(project)
	if proj == "" {
		proj = "default"
	}
	t1 := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 1, 14, 30, 0, 0, time.UTC)

	return []ActionRecord{
		buildPatchEnvAction(ns, proj, t1, t2),
		buildRolloutVerifyAction(ns, proj, t2),
		buildConfigAuditJobAction(ns, proj, t2),
	}
}

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }

func buildPatchEnvAction(namespace, project string, t1, t2 time.Time) ActionRecord {
	v1Spec := patchEnvContractSpec(1, 30)
	v2Spec := patchEnvContractSpec(2, 60)
	v1Digest := mustContractDigest(&v1Spec)
	v2Digest := mustContractDigest(&v2Spec)

	return ActionRecord{
		SchemaVersion: ActionContractSchemaVersion,
		ActionID:      v2Spec.ActionID,
		Namespace:     namespace,
		Project:       project,
		Revision:      "builtin-v2",
		Builtin:       true,
		PublishedVersions: []ActionVersion{
			{
				Version:     1,
				Digest:      v1Digest,
				PublishedAt: t1,
				PublishedBy: "paprika-catalog",
				Summary:     "Initial native Deployment environment patch contract with optimistic revision guard.",
				Immutable:   true,
				Spec:        v1Spec,
			},
			{
				Version:     2,
				Digest:      v2Digest,
				PublishedAt: t2,
				PublishedBy: "paprika-catalog",
				Summary:     "Added bounded pool limits, lost-response target reconciliation, and post-state verification rule.",
				Immutable:   true,
				Spec:        v2Spec,
			},
		},
	}
}

func mustContractDigest(spec *ActionContractSpec) string {
	digest, err := CanonicalContractDigest(spec)
	if err != nil {
		return "sha256:invalid"
	}
	return digest
}

func patchEnvContractSpec(implMinor, timeoutSec int) ActionContractSpec {
	return ActionContractSpec{
		ActionID:               "kubernetes.patch-env",
		Title:                  "Restore connection pool",
		Description:            "Updates a bounded Deployment container environment variable with optimistic revision preconditions and post-patch verification.",
		Executor:               AdapterNative,
		ImplementationIdentity: fmt.Sprintf("native://paprika.io/actions/kubernetes.patch-env@1.%d.0", implMinor),
		EffectType:             EffectMutateConfig,
		EffectSummary:          "Update environment variable",
		Inputs:                 patchEnvInputs(),
		Outputs:                patchEnvOutputs(),
		VerificationRules: []VerificationRule{
			{
				Name:        "db_pool_max",
				ObservedKey: "DB_POOL_MAX",
				Operator:    "equals",
				ExpectedRef: "desiredPool",
				Description: "Observed DB_POOL_MAX equals desiredPool on target container.",
			},
		},
		TargetBinding: ActionTargetBinding{
			PermittedConnections: []string{"production/omega", "staging/omega", "local/in-cluster"},
			PermittedTargetKinds: []string{"Deployment"},
			PreconditionFields:   []string{"expectedRevision", "expectedPool"},
			OnTargetConflict:     TargetConflictRefreshReplan,
			DefaultConnection:    "production/omega",
		},
		Credentials: []CredentialBindingSpec{
			{
				RefName:            "cluster-patch-sa",
				SecretRef:          "paprika-system/omega-cluster-credentials",
				ConnectionScope:    "production/omega",
				RequiredPermission: "deployments.patch",
				RedactedInReceipts: true,
			},
		},
		Capabilities:      patchEnvCapabilities(timeoutSec),
		FixtureValuesJSON: `{"resourceRef":"commerce/checkout-api-canary","expectedRevision":"v2.8.1","expectedPool":5,"desiredPool":50}`,
	}
}

func patchEnvInputs() []ActionFieldSpec {
	return []ActionFieldSpec{
		{
			Name:        "resourceRef",
			Label:       "Target workload",
			Type:        FieldResourceRef,
			Required:    true,
			BindingHint: "{{ resourceRef }}",
			Description: "Namespaced Deployment reference (namespace/name).",
		},
		{
			Name:        "expectedRevision",
			Label:       "Expected revision",
			Type:        FieldString,
			Required:    true,
			Constraints: &FieldConstraints{MinLength: intPtr(1), MaxLength: intPtr(64)},
			BindingHint: "{{ expectedRevision }}",
			Description: "Optimistic revision guard checked before patching.",
		},
		{
			Name:        "expectedPool",
			Label:       "Expected pool size",
			Type:        FieldInteger,
			Required:    true,
			Unit:        "connections",
			Constraints: &FieldConstraints{Min: floatPtr(1), Max: floatPtr(500)},
			BindingHint: "{{ expectedPool }}",
			Description: "Observed DB_POOL_MAX before patch.",
		},
		{
			Name:        "desiredPool",
			Label:       "Desired pool size",
			Type:        FieldInteger,
			Required:    true,
			Unit:        "connections",
			Constraints: &FieldConstraints{Min: floatPtr(1), Max: floatPtr(500)},
			BindingHint: "{{ desiredPool }}",
			Description: "Target DB_POOL_MAX value.",
		},
	}
}

func patchEnvOutputs() []ActionFieldSpec {
	return []ActionFieldSpec{
		{
			Name:        "operationReceipt",
			Label:       "Operation receipt",
			Type:        FieldObject,
			Required:    true,
			Description: "Deterministic receipt with operation key and target identity.",
		},
		{
			Name:        "observedResourceVersion",
			Label:       "Observed resourceVersion",
			Type:        FieldString,
			Required:    true,
			Description: "Kubernetes resourceVersion observed after the patch.",
		},
		{
			Name:        "verificationRefs",
			Label:       "Verification checks",
			Type:        FieldArray,
			Required:    true,
			Constraints: &FieldConstraints{ItemType: string(FieldObject), MinLength: intPtr(1)},
			Description: "Post-state verification assertions evaluated against live spec.",
		},
	}
}

func patchEnvCapabilities(timeoutSec int) ActionCapabilities {
	return ActionCapabilities{
		TimeoutSeconds:         timeoutSec,
		MaxAttempts:            2,
		OperationKeyTemplate:   "run + step + invocation",
		Cancellation:           CancellationSupported,
		CancellationDetail:     "Cancels pending preflight or in-flight context before API server commit.",
		AsyncCompletion:        AsyncSynchronous,
		AsyncDetail:            "Completes synchronously on Kubernetes strategic merge patch response.",
		RetryClassification:    RetryTransientOnly,
		RetryableErrors:        []string{"apiserver_timeout", "connection_reset", "http_503"},
		Reconciliation:         ReconcileTargetBeforeRetry,
		ReconciliationDetail:   "On lost response, inspect target Deployment and operation key before retrying.",
		Verification:           VerificationPostStateCheck,
		VerificationSummary:    "Observed DB_POOL_MAX equals desiredPool",
		RecoveryBoundaryNotice: ActionRecoveryBoundaryNotice,
		Compensation: CompensationCapability{
			Supported:            true,
			CompensationActionID: "kubernetes.patch-env",
			Description:          "Re-applies expectedPool if downstream workflow verification fails.",
		},
	}
}

func buildRolloutVerifyAction(namespace, project string, publishedAt time.Time) ActionRecord {
	spec := ActionContractSpec{
		ActionID:               "paprika.rollout-verify",
		Title:                  "Verify rollout health gate",
		Description:            "Read-only check evaluating Rollout readiness, canary weight, and analysis gate status without mutating cluster state.",
		Executor:               AdapterNative,
		ImplementationIdentity: "native://paprika.io/actions/paprika.rollout-verify@1.0.0",
		EffectType:             EffectRead,
		EffectSummary:          "Read rollout health and analysis gates",
		Inputs: []ActionFieldSpec{
			{
				Name:        "resourceRef",
				Label:       "Rollout reference",
				Type:        FieldResourceRef,
				Required:    true,
				BindingHint: "{{ rolloutRef }}",
			},
			{
				Name:        "minReadyPercent",
				Label:       "Minimum ready percent",
				Type:        FieldNumber,
				Required:    true,
				Unit:        "percent",
				Constraints: &FieldConstraints{Min: floatPtr(0), Max: floatPtr(100)},
				BindingHint: "{{ minReadyPercent }}",
			},
			{
				Name:        "probeWindow",
				Label:       "Observation window",
				Type:        FieldDuration,
				Required:    false,
				Nullable:    true,
				BindingHint: "{{ probeWindow }}",
			},
		},
		Outputs: []ActionFieldSpec{
			{Name: "healthy", Label: "Rollout healthy", Type: FieldBoolean, Required: true},
			{Name: "observedReadyPercent", Label: "Observed ready percent", Type: FieldNumber, Required: true, Unit: "percent"},
			{Name: "observedResourceVersion", Label: "Observed resourceVersion", Type: FieldString, Required: true},
		},
		VerificationRules: []VerificationRule{
			{
				Name:        "ready_threshold",
				ObservedKey: "observedReadyPercent",
				Operator:    "gte",
				ExpectedRef: "minReadyPercent",
				Description: "Observed ready percentage meets or exceeds minReadyPercent.",
			},
		},
		TargetBinding: ActionTargetBinding{
			PermittedConnections: []string{"production/omega", "staging/omega", "local/in-cluster"},
			PermittedTargetKinds: []string{"Rollout", "Application"},
			OnTargetConflict:     TargetConflictFail,
			DefaultConnection:    "production/omega",
		},
		Credentials: []CredentialBindingSpec{
			{
				RefName:            "cluster-read-sa",
				SecretRef:          "paprika-system/omega-readonly-credentials",
				ConnectionScope:    "production/omega",
				RequiredPermission: "rollouts.get",
				RedactedInReceipts: true,
			},
		},
		Capabilities: ActionCapabilities{
			TimeoutSeconds:         30,
			MaxAttempts:            3,
			OperationKeyTemplate:   "run + step + invocation",
			Cancellation:           CancellationSupported,
			CancellationDetail:     "Immediate context cancellation; no remote mutation.",
			AsyncCompletion:        AsyncSynchronous,
			AsyncDetail:            "Single bounded read query against cluster API.",
			RetryClassification:    RetryIdempotentSafe,
			RetryableErrors:        []string{"apiserver_timeout", "connection_reset"},
			Reconciliation:         ReconcileNone,
			ReconciliationDetail:   "Pure read; safe to retry directly without reconciliation.",
			Verification:           VerificationPostStateCheck,
			VerificationSummary:    "Observed ready percentage >= minReadyPercent",
			RecoveryBoundaryNotice: ActionRecoveryBoundaryNotice,
			Compensation:           CompensationCapability{Supported: false, Description: "Read-only action requires no compensation."},
		},
		FixtureValuesJSON: `{"resourceRef":"commerce/checkout-api","minReadyPercent":95,"probeWindow":"5m"}`,
	}
	digest := mustContractDigest(&spec)
	return ActionRecord{
		SchemaVersion: ActionContractSchemaVersion,
		ActionID:      spec.ActionID,
		Namespace:     namespace,
		Project:       project,
		Revision:      "builtin-v1",
		Builtin:       true,
		PublishedVersions: []ActionVersion{{
			Version:     1,
			Digest:      digest,
			PublishedAt: publishedAt,
			PublishedBy: "paprika-catalog",
			Summary:     "Maintained read-only Rollout gate verification action.",
			Immutable:   true,
			Spec:        spec,
		}},
	}
}

func buildConfigAuditJobAction(namespace, project string, publishedAt time.Time) ActionRecord {
	pinnedImage := "ghcr.io/paprikacd/action-config-audit@sha256:4b227777d4dd1fc61c6f884f48641d02b4d121d3fd328cb08b5531fcacdabf8a"
	spec := ActionContractSpec{
		ActionID:               "job.config-audit",
		Title:                  "Run isolated configuration audit Job",
		Description:            "Executes an isolated non-root Kubernetes Job with digest-pinned image and explicit structured JSON input/output transport.",
		Executor:               AdapterKubernetesJob,
		ImplementationIdentity: pinnedImage,
		EffectType:             EffectCompute,
		EffectSummary:          "Audit rendered manifest compliance in isolated Job",
		Inputs:                 configAuditInputs(),
		Outputs: []ActionFieldSpec{
			{Name: "compliant", Label: "Compliant", Type: FieldBoolean, Required: true},
			{Name: "findingCount", Label: "Finding count", Type: FieldInteger, Required: true, Unit: "count"},
			{Name: "auditDigest", Label: "Audit digest", Type: FieldString, Required: true},
		},
		VerificationRules: []VerificationRule{
			{
				Name:        "policy_compliant",
				ObservedKey: "compliant",
				Operator:    "equals",
				ExpectedRef: "true",
				Description: "Structured result file reports compliant == true.",
			},
		},
		TargetBinding: ActionTargetBinding{
			PermittedConnections: []string{"production/omega", "staging/omega", "local/in-cluster"},
			PermittedTargetKinds: []string{"Application", "ConfigMap"},
			OnTargetConflict:     TargetConflictFail,
			DefaultConnection:    "staging/omega",
		},
		Credentials: []CredentialBindingSpec{
			{
				RefName:            "job-runner-sa",
				SecretRef:          "paprika-system/action-job-runner-token",
				ConnectionScope:    "staging/omega",
				RequiredPermission: "jobs.create",
				RedactedInReceipts: true,
			},
		},
		JobTransport: &JobTransportSpec{
			PinnedImage:             pinnedImage,
			InputMode:               "configmap_json_file",
			InputPath:               "/var/run/paprika/input/params.json",
			OutputMode:              "result_file_json",
			OutputPath:              "/var/run/paprika/output/result.json",
			Command:                 []string{"/usr/local/bin/config-audit", "--input", "/var/run/paprika/input/params.json", "--output", "/var/run/paprika/output/result.json"},
			SecurityContextEnforced: true,
			DataTransportNotice:     ActionJobTransportNotice,
		},
		Capabilities:      configAuditCapabilities(),
		FixtureValuesJSON: `{"resourceRef":"commerce/checkout-api","policyProfile":"restricted","maxFindings":25}`,
	}
	return ActionRecord{
		SchemaVersion: ActionContractSchemaVersion,
		ActionID:      spec.ActionID,
		Namespace:     namespace,
		Project:       project,
		Revision:      "builtin-v1",
		Builtin:       true,
		PublishedVersions: []ActionVersion{{
			Version:     1,
			Digest:      mustContractDigest(&spec),
			PublishedAt: publishedAt,
			PublishedBy: "paprika-catalog",
			Summary:     "Isolated Kubernetes Job action with digest-pinned image and structured JSON I/O transport.",
			Immutable:   true,
			Spec:        spec,
		}},
	}
}

func configAuditInputs() []ActionFieldSpec {
	return []ActionFieldSpec{
		{Name: "resourceRef", Label: "Target application", Type: FieldResourceRef, Required: true, BindingHint: "{{ appRef }}"},
		{Name: "policyProfile", Label: "Policy profile", Type: FieldString, Required: true, Constraints: &FieldConstraints{EnumValues: []string{"baseline", "restricted", "pci"}}, BindingHint: "{{ policyProfile }}"},
		{Name: "maxFindings", Label: "Maximum findings cap", Type: FieldInteger, Required: true, Unit: "count", Constraints: &FieldConstraints{Min: floatPtr(1), Max: floatPtr(250)}, BindingHint: "{{ maxFindings }}"},
	}
}

func configAuditCapabilities() ActionCapabilities {
	return ActionCapabilities{
		TimeoutSeconds:         180,
		MaxAttempts:            2,
		OperationKeyTemplate:   "run + step + invocation",
		Cancellation:           CancellationBestEffort,
		CancellationDetail:     "Deletes active Kubernetes Job with Background propagation; side effects inside container stop on SIGTERM.",
		AsyncCompletion:        AsyncPollHandle,
		AsyncDetail:            "Tracks Job UID handle until completion and reads structured output file.",
		RetryClassification:    RetryTransientOnly,
		RetryableErrors:        []string{"pod_evicted", "image_pull_backoff_transient"},
		Reconciliation:         ReconcileInspectOperationRecv,
		ReconciliationDetail:   "Inspects Job labelled with operation key before launching a replacement Job.",
		Verification:           VerificationPostStateCheck,
		VerificationSummary:    "Structured output JSON passes schema and compliant == true",
		RecoveryBoundaryNotice: ActionRecoveryBoundaryNotice,
		Compensation:           CompensationCapability{Supported: false, Description: "Read/compute audit Job performs no target mutation."},
	}
}

// LatestPublishedVersion returns the highest published immutable version if any.
func (r *ActionRecord) LatestPublishedVersion() *ActionVersion {
	if r == nil || len(r.PublishedVersions) == 0 {
		return nil
	}
	best := &r.PublishedVersions[0]
	for i := 1; i < len(r.PublishedVersions); i++ {
		if r.PublishedVersions[i].Version > best.Version {
			best = &r.PublishedVersions[i]
		}
	}
	return best
}

// FindPublishedVersion returns a copy of a specific immutable published version.
func (r *ActionRecord) FindPublishedVersion(version int32) *ActionVersion {
	if r == nil {
		return nil
	}
	for i := range r.PublishedVersions {
		if r.PublishedVersions[i].Version == version {
			v := r.PublishedVersions[i]
			return &v
		}
	}
	return nil
}

// CloneActionRecord returns a deep copy so mutations never alias caller memory.
func CloneActionRecord(src *ActionRecord) (*ActionRecord, error) {
	if src == nil {
		return nil, errors.New("action record is nil")
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return nil, fmt.Errorf("clone marshal action record: %w", err)
	}
	var out ActionRecord
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("clone unmarshal action record: %w", err)
	}
	return &out, nil
}

// SaveActionDraft creates or updates a mutable draft without altering any immutable published version.
func SaveActionDraft(
	existing *ActionRecord,
	namespace, project string,
	spec *ActionContractSpec,
	actor, expectedRevision string,
	now time.Time,
) (*ActionRecord, error) {
	if spec == nil {
		return nil, errors.New("action contract specification is required")
	}
	rec, err := prepareActionRecordForDraft(existing, namespace, project, spec.ActionID, expectedRevision)
	if err != nil {
		return nil, err
	}
	specCopy := normalizeActionContractSpec(spec, rec.ActionID)
	latestVer := latestVersionNumber(rec)
	issues := ValidateActionSpec(&specCopy)
	rec.Draft = &ActionDraft{
		DraftVersion:     latestVer + 1,
		BasedOnVersion:   latestVer,
		UpdatedAt:        now.UTC(),
		UpdatedBy:        defaultActor(actor),
		Spec:             specCopy,
		ValidationIssues: issues,
		ValidForPublish:  !HasValidationErrors(issues),
	}
	rec.Revision = fmt.Sprintf("rev-%d", now.UTC().UnixNano())
	return rec, nil
}

func prepareActionRecordForDraft(existing *ActionRecord, namespace, project, actionID, expectedRevision string) (*ActionRecord, error) {
	if existing == nil {
		return &ActionRecord{
			SchemaVersion: ActionContractSchemaVersion,
			ActionID:      strings.TrimSpace(actionID),
			Namespace:     strings.TrimSpace(namespace),
			Project:       strings.TrimSpace(project),
		}, nil
	}
	if expectedRevision != "" && existing.Revision != "" && expectedRevision != existing.Revision {
		return nil, fmt.Errorf("%w: expected revision %q, current revision is %q", ErrRevisionConflict, expectedRevision, existing.Revision)
	}
	rec, err := CloneActionRecord(existing)
	if err != nil {
		return nil, err
	}
	if rec.ActionID == "" {
		rec.ActionID = strings.TrimSpace(actionID)
	}
	return rec, nil
}

func normalizeActionContractSpec(spec *ActionContractSpec, actionID string) ActionContractSpec {
	specCopy := *spec
	specCopy.ActionID = actionID
	if specCopy.JobTransport != nil && strings.TrimSpace(specCopy.JobTransport.DataTransportNotice) == "" {
		specCopy.JobTransport.DataTransportNotice = ActionJobTransportNotice
	}
	if strings.TrimSpace(specCopy.Capabilities.RecoveryBoundaryNotice) == "" {
		specCopy.Capabilities.RecoveryBoundaryNotice = ActionRecoveryBoundaryNotice
	}
	return specCopy
}

func latestVersionNumber(rec *ActionRecord) int32 {
	if latest := rec.LatestPublishedVersion(); latest != nil {
		return latest.Version
	}
	return 0
}

// PublishActionDraft validates the active draft strictly and appends an immutable pinned version.
// Prior published versions remain untouched.
func PublishActionDraft(
	existing *ActionRecord,
	actor, expectedRevision, summary string,
	now time.Time,
) (*ActionRecord, *ActionVersion, []ValidationIssue, error) {
	if existing == nil || existing.Draft == nil {
		return nil, nil, nil, ErrDraftNotFound
	}
	if expectedRevision != "" && existing.Revision != "" && expectedRevision != existing.Revision {
		return nil, nil, nil, fmt.Errorf("%w: expected revision %q, current revision is %q", ErrRevisionConflict, expectedRevision, existing.Revision)
	}
	rec, err := CloneActionRecord(existing)
	if err != nil {
		return nil, nil, nil, err
	}
	issues := ValidateActionSpec(&rec.Draft.Spec)
	if HasValidationErrors(issues) {
		rec.Draft.ValidationIssues = issues
		rec.Draft.ValidForPublish = false
		return rec, nil, issues, ErrValidationBlocked
	}
	digest, err := CanonicalContractDigest(&rec.Draft.Spec)
	if err != nil {
		return nil, nil, nil, err
	}
	nextVersion := int32(1)
	if latest := rec.LatestPublishedVersion(); latest != nil {
		nextVersion = latest.Version + 1
	}
	version := ActionVersion{
		Version:     nextVersion,
		Digest:      digest,
		PublishedAt: now.UTC(),
		PublishedBy: defaultActor(actor),
		Summary:     strings.TrimSpace(summary),
		Immutable:   true,
		Spec:        rec.Draft.Spec,
	}
	rec.PublishedVersions = append(rec.PublishedVersions, version)
	rec.Draft = nil
	rec.Revision = fmt.Sprintf("v%d-%d", nextVersion, now.UTC().UnixNano())
	return rec, &version, issues, nil
}

func defaultActor(actor string) string {
	trimmed := strings.TrimSpace(actor)
	if trimmed == "" {
		return "operator"
	}
	return trimmed
}
