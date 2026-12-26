package v1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	rolloutsv1 "github.com/benebsworth/paprika/api/rollouts/v1"
)

// ApplicationPhase represents the phase of an application.
// ApplicationPhase represents the phase of an application.
type ApplicationPhase string

const (
	// ApplicationPending indicates the application is pending.
	ApplicationPending ApplicationPhase = "Pending"
	// ApplicationBuilding indicates the application is building.
	ApplicationBuilding ApplicationPhase = "Building"
	// ApplicationPromoting indicates the application is promoting.
	ApplicationPromoting ApplicationPhase = "Promoting"
	// ApplicationCanarying indicates the application is canarying.
	ApplicationCanarying ApplicationPhase = "Canarying"
	// ApplicationVerifying indicates the application is verifying.
	ApplicationVerifying ApplicationPhase = "Verifying"
	// ApplicationHealthy indicates the application is healthy.
	ApplicationHealthy ApplicationPhase = "Healthy"
	// ApplicationDegraded indicates the application is degraded.
	ApplicationDegraded ApplicationPhase = "Degraded"
	// ApplicationFailed indicates the application has failed.
	ApplicationFailed ApplicationPhase = "Failed"
	// ApplicationRolledBack indicates the application has been rolled back.
	ApplicationRolledBack ApplicationPhase = "RolledBack"
)

// ConditionReleaseRetriesExhausted is the Application condition type set when
// the automatic retry budget for the active release is used up. It is a latch,
// not a phase: it clears when a new release flow starts or the Application
// becomes Healthy.
const ConditionReleaseRetriesExhausted = "ReleaseRetriesExhausted"

// ConditionRetryNeeded is the Application condition type set when the active
// Release failed or is parked and needs either a new source/spec revision or
// an explicit operator retry. Its message surfaces the active Release's failure
// reason and how to retry.
const ConditionRetryNeeded = "RetryNeeded"

// SyncPolicy defines how the application syncs.
// SyncPolicy defines how the application syncs.
type SyncPolicy string

const (
	// SyncAuto enables automatic syncing of changes.
	SyncAuto SyncPolicy = "Auto"
	// SyncManual requires manual approval to sync changes.
	SyncManual SyncPolicy = "Manual"
)

// ApplicationTriggerType selects how a new deployment candidate is discovered.
// +kubebuilder:validation:Enum=GitOps;Promotion;Manual
type ApplicationTriggerType string

const (
	// ApplicationTriggerGitOps discovers candidates from the configured source.
	ApplicationTriggerGitOps ApplicationTriggerType = "GitOps"
	// ApplicationTriggerPromotion discovers candidates from a completed upstream Application release.
	ApplicationTriggerPromotion ApplicationTriggerType = "Promotion"
	// ApplicationTriggerManual discovers candidates only when an operator requests a sync.
	ApplicationTriggerManual ApplicationTriggerType = "Manual"
)

// ApplicationReference identifies an Application on the Paprika management cluster.
// The referenced Application's stages determine its deployment clusters.
type ApplicationReference struct {
	// Name of the Application.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
	// Namespace defaults to the referencing Application's namespace.
	// +optional
	// +kubebuilder:validation:MaxLength=63
	Namespace string `json:"namespace,omitempty"`
}

// ApplicationTrigger selects deployment candidates independently of syncPolicy,
// which controls whether a selected candidate needs manual authorization.
// Promotion supports Git sources and independently rendered immutable inline
// artifacts. Each environment retains its own deployment configuration.
// +kubebuilder:validation:XValidation:rule="self.type == 'Promotion' ? has(self.from) : !has(self.from)",message="from is required only for Promotion triggers"
// +kubebuilder:validation:XValidation:rule="self.type == 'Promotion' || (!has(self.tests) && !has(self.gates))",message="tests and gates require a Promotion trigger"
type ApplicationTrigger struct {
	// Type selects GitOps, Promotion, or Manual triggering.
	Type ApplicationTriggerType `json:"type"`
	// From is the upstream environment whose completed release is promoted.
	// +optional
	From *ApplicationReference `json:"from,omitempty"`
	// Tests runs a new verification pipeline for each upstream release before deployment.
	// Its container steps execute on the management cluster.
	// +optional
	Tests *ApplicationBuildSpec `json:"tests,omitempty"`
	// Gates verify the upstream environment before its release is promoted.
	// +optional
	Gates []GateConfig `json:"gates,omitempty"`
}

// ApplicationPromotionStatus records the selected upstream release and its
// verification state. The source identity stays fixed while promotion runs.
type ApplicationPromotionStatus struct {
	SourceApplication    ApplicationReference `json:"sourceApplication"`
	SourceApplicationUID string               `json:"sourceApplicationUID,omitempty"` //nolint:tagliatelle // Preserve the deployed Kubernetes UID wire field.
	SourceRelease        string               `json:"sourceRelease,omitempty"`
	SourceReleaseUID     string               `json:"sourceReleaseUID,omitempty"` //nolint:tagliatelle // Preserve the deployed Kubernetes UID wire field.
	Revision             string               `json:"revision,omitempty"`
	// +kubebuilder:validation:Enum=Verifying;AwaitingApproval;Ready;Promoting;Complete;Failed
	Phase                   string `json:"phase,omitempty"`
	VerificationPipelineRef string `json:"verificationPipelineRef,omitempty"`
	// VerificationConfigHash invalidates verification when tests or gates change.
	VerificationConfigHash string `json:"verificationConfigHash,omitempty"`
	// VerificationAttempt is the last consumed explicit retry token. Each retry
	// receives a fresh Pipeline identity; replaying this token cannot reopen it.
	// +optional
	VerificationAttempt string `json:"verificationAttempt,omitempty"`
	// ConsumedVerificationAttempts prevents replay of older retry requests for
	// this candidate. At most 32 retries are admitted; history is never evicted.
	// +optional
	// +kubebuilder:validation:MaxItems=32
	ConsumedVerificationAttempts []string `json:"consumedVerificationAttempts,omitempty"`
	// VerificationStartedAt records when gates began after verification tests passed.
	// It is reset when the verification configuration changes.
	// +optional
	VerificationStartedAt *metav1.Time `json:"verificationStartedAt,omitempty"`
	Message               string       `json:"message,omitempty"`
}

// ApplicationDeploymentObservation binds the last successful desired/live diff
// and live resource-health snapshot to the exact deployed release.
type ApplicationDeploymentObservation struct {
	Release            string      `json:"release"`
	ReleaseUID         string      `json:"releaseUID"` //nolint:tagliatelle // Preserve the deployed Kubernetes UID wire field.
	Revision           string      `json:"revision"`
	ObservedGeneration int64       `json:"observedGeneration"`
	ObservedAt         metav1.Time `json:"observedAt"`
}

// DeliveryStrategy defines the deployment strategy.
// DeliveryStrategy defines the deployment strategy.
type DeliveryStrategy string

const (
	// StrategyRolling performs a rolling update deployment.
	StrategyRolling DeliveryStrategy = "Rolling"
	// StrategyCanary performs a canary deployment.
	StrategyCanary DeliveryStrategy = "Canary"
	// StrategyBlueGreen performs a blue-green deployment.
	StrategyBlueGreen DeliveryStrategy = "BlueGreen"
)

// SyncOptions controls how manifests are applied and pruned.
type SyncOptions struct {
	// Prune deletes live resources that carry Paprika management labels but are
	// no longer present in the applied manifest set. Default false.
	// +optional
	Prune bool `json:"prune,omitempty"`
	// PruneClusterScopedKinds lists cluster-scoped kinds eligible for pruning.
	// Only these kinds are considered; Namespaces, CRDs, and other critical
	// cluster resources are never pruned. Default ["ClusterRole",
	// "ClusterRoleBinding"].
	// +optional
	PruneClusterScopedKinds []string `json:"pruneClusterScopedKinds,omitempty"`
	// PrunePropagationPolicy selects the deletion propagation policy used when
	// pruning managed resources.
	// +kubebuilder:validation:Enum=Foreground;Background;Orphan
	// +optional
	PrunePropagationPolicy string `json:"prunePropagationPolicy,omitempty"`
	// Replace uses Update instead of server-side apply.
	// +optional
	Replace bool `json:"replace,omitempty"`
	// Force enables force-conflicts for server-side apply.
	// +optional
	Force bool `json:"force,omitempty"`
	// ApplyOutOfSyncOnly skips applying resources whose live state already
	// matches the desired manifest.
	// +optional
	ApplyOutOfSyncOnly bool `json:"applyOutOfSyncOnly,omitempty"`
	// ServerSideValidate dry-run applies every sync-phase document before any
	// real mutation, so admission webhooks and schema violations fail the
	// release before the cluster is touched rather than midway through apply.
	// Costs one extra API round trip per document per sync. Default false.
	// +optional
	ServerSideValidate bool `json:"serverSideValidate,omitempty"`
	// HookTimeoutSeconds is the max time to wait for any single hook to reach
	// a terminal state, and the bound for a sync wave waiting for its
	// resources to become Healthy. Default 300 (5 minutes). 0 means
	// fire-and-forget (skip the per-hook/wave poll entirely).
	// +optional
	HookTimeoutSeconds int32 `json:"hookTimeoutSeconds,omitempty"`
}

// AnalysisTemplateRef references an AnalysisTemplate and supplies arguments.
type AnalysisTemplateRef struct {
	// Name of the AnalysisTemplate to use.
	Name string `json:"name"`
	// Args override template arguments.
	// +optional
	Args map[string]string `json:"args,omitempty"`
	// IntervalSeconds overrides the default analysis interval.
	// +optional
	IntervalSeconds int `json:"intervalSeconds,omitempty"`
	// OnFailure defines the action to take when the analysis fails.
	// +optional
	OnFailure *FailureAction `json:"onFailure,omitempty"`
}

// AnalysisResult aggregates the latest state of a single AnalysisRun for the UI/API.
type AnalysisResult struct {
	Name      string           `json:"name"`
	Phase     AnalysisRunPhase `json:"phase"`
	Passed    bool             `json:"passed"`
	Message   string           `json:"message,omitempty"`
	CheckedAt *metav1.Time     `json:"checkedAt,omitempty"`
}

// MaxHealthFailureThreshold bounds self-heal configuration and persisted failure streaks.
const MaxHealthFailureThreshold int32 = 10

// SelfHealConfig controls automatic remediation behavior.
type SelfHealConfig struct {
	// AutoSyncOnDrift triggers a re-sync when managed resources are out of sync.
	// +optional
	AutoSyncOnDrift bool `json:"autoSyncOnDrift,omitempty"`

	// AutoRevertOnHealthFailure rolls back the current release when the
	// application becomes Degraded within HealthRevertWindow of the release completing.
	// +optional
	AutoRevertOnHealthFailure bool `json:"autoRevertOnHealthFailure,omitempty"`

	// HealthRevertWindow is how long after a release completes a health failure
	// may still roll it back. A later failure marks the application Degraded and
	// leaves the release in place, because something else broke it. "0s" removes
	// the limit. Defaults to 10m.
	// +optional
	HealthRevertWindow string `json:"healthRevertWindow,omitempty"`

	// HealthFailureThreshold is the number of consecutive, distinct Degraded
	// observations of one current health check required before automatic rollback.
	// Omitted or 1 preserves immediate rollback. Cached results do not count;
	// recovery, unknown health, changed checks, and observation gaps reset the streak.
	// +kubebuilder:default=1
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=10
	// +optional
	HealthFailureThreshold int32 `json:"healthFailureThreshold,omitempty"`

	// Cooldown between self-heal actions. Defaults to 5m.
	// +kubebuilder:default="5m"
	// +optional
	Cooldown string `json:"cooldown,omitempty"`
}

// SyncWindowKind selects whether a window permits or denies sync.
// +kubebuilder:validation:Enum=Allow;Block
type SyncWindowKind string

const (
	// SyncWindowAllow permits automatic sync during the window.
	SyncWindowAllow SyncWindowKind = "Allow"
	// SyncWindowBlock denies automatic sync during the window.
	SyncWindowBlock SyncWindowKind = "Block"
)

// IgnoreDiff specifies JSON pointer paths to ignore during diff computation,
// analogous to ArgoCD's ignoreDifferences. Group, Kind, Name, and Namespace
// scope the rule to matching resources; empty fields match everything.
type IgnoreDiff struct {
	// JSONPointers lists JSON paths to ignore during diff computation.
	// Each path follows RFC 6901 JSON Pointer format (e.g., "/spec/replicas").
	// +optional
	JSONPointers []string `json:"jsonPointers,omitempty"`
	// Group limits the rule to an API group ("" matches core and any group).
	// +optional
	Group string `json:"group,omitempty"`
	// Kind limits the rule to a resource kind.
	// +optional
	Kind string `json:"kind,omitempty"`
	// Name limits the rule to a resource name.
	// +optional
	Name string `json:"name,omitempty"`
	// Namespace limits the rule to a resource namespace.
	// +optional
	Namespace string `json:"namespace,omitempty"`
	// Reason records why the rule exists (set by IgnoreDriftedField).
	// +optional
	Reason string `json:"reason,omitempty"`
	// CreatedBy records the principal that added the rule.
	// +optional
	CreatedBy string `json:"createdBy,omitempty"`
	// CreatedAt records when the rule was added.
	// +optional
	CreatedAt *metav1.Time `json:"createdAt,omitempty"`
}

// SyncWindow defines a cron-based time window that controls automatic sync.
type SyncWindow struct {
	// Kind is whether this window allows or blocks sync.
	// +kubebuilder:validation:Required
	Kind SyncWindowKind `json:"kind"`

	// Schedule is a standard 5-field cron expression:
	//   MIN HOUR DOM MONTH DOW
	// Example: "0 9 * * MON-FRI" for 09:00 on weekdays.
	// +kubebuilder:validation:Required
	Schedule string `json:"schedule"`

	// Duration is how long the window stays active after each scheduled start.
	// Parsed with time.ParseDuration, e.g. "8h".
	// +kubebuilder:validation:Required
	Duration string `json:"duration"`

	// Timezone is an IANA timezone name (e.g. "America/New_York"). Defaults to
	// UTC when empty.
	// +optional
	Timezone string `json:"timezone,omitempty"`

	// Stages limits the window to the named stages. Empty means all stages.
	// +optional
	Stages []string `json:"stages,omitempty"`
}

// Source type constants.
const (
	SourceTypeGit       = "git"
	SourceTypeHelm      = "helm"
	SourceTypeKustomize = "kustomize"
	SourceTypeS3        = "s3"
	SourceTypeOCI       = "oci"
	SourceTypeInline    = "inline"
)

// ArtifactImageReference is a full immutable application image reference.
// +kubebuilder:validation:MaxLength=512
// +kubebuilder:validation:Pattern="^[a-zA-Z0-9][a-zA-Z0-9._:/-]*@sha256:[a-f0-9]{64}$"
type ArtifactImageReference string

// InlineArtifact identifies the immutable application version inside a rendered
// bundle. Environments may vary configuration and dependencies, while declared
// application components must deploy exactly the same immutable image refs.
type InlineArtifact struct {
	// Repository is the logical Git repository URL; Paprika does not fetch it.
	// +kubebuilder:validation:MinLength=1
	Repository string `json:"repository"`
	// Revision is the exact source/image commit represented by this bundle.
	// +kubebuilder:validation:Pattern="^[a-f0-9]{40}$"
	Revision string `json:"revision"`
	// Images maps primary application component names to immutable full image references.
	// Each component must label a Deployment/StatefulSet/DaemonSet/Rollout/Pod
	// with app.kubernetes.io/component and name its primary container accordingly.
	// Other dependency images may differ between environments.
	// +kubebuilder:validation:MinProperties=1
	// +kubebuilder:validation:MaxProperties=32
	Images map[string]ArtifactImageReference `json:"images"`
}

// InlineSourceSpec references a manifest snapshot ConfigMap for inline sources.
// +kubebuilder:validation:XValidation:rule="!has(self.artifact) || has(self.manifestHash)",message="versioned inline artifacts require manifestHash"
type InlineSourceSpec struct {
	// ConfigMapRef is the name of the ConfigMap containing the rendered manifest bundle.
	// +optional
	ConfigMapRef string `json:"configMapRef,omitempty"`
	// ManifestHash is the SHA256 of the exact manifests.yaml bytes, independent
	// per environment. It binds verification and approval to the staged payload.
	// Required when Artifact is declared.
	// +kubebuilder:validation:Pattern="^[a-f0-9]{64}$"
	// +optional
	ManifestHash string `json:"manifestHash,omitempty"`
	// Artifact declares validated immutable provenance for cross-environment promotion.
	// Its snapshot ConfigMap must be immutable and contain matching workload images.
	// +optional
	Artifact *InlineArtifact `json:"artifact,omitempty"`
}

// ApplicationSource defines the source of an application.
// ApplicationSource defines the source of an application.
type ApplicationSource struct {
	// +kubebuilder:validation:Enum=git;helm;kustomize;s3;oci;inline
	Type string `json:"type"`
	// RepoRef references a core.paprika.io Repository by name. When set, takes
	// precedence over inline URL/credentials fields.
	// +optional
	RepoRef string `json:"repoRef,omitempty"`
	// Git repository URL (for type=git)
	RepoURL string `json:"repoUrl,omitempty"`
	// Git branch, tag, or commit (for type=git)
	Revision string `json:"revision,omitempty"`
	// Path within the repo to the chart/source (for type=git or type=s3)
	Path string `json:"path,omitempty"`
	// Helm chart reference (for type=helm)
	Chart ChartRef `json:"chart,omitempty"`
	// OCI registry reference (for type=oci)
	// +optional
	OCI *OCISourceSpec `json:"oci,omitempty"`
	// S3 bucket (for type=s3)
	Bucket string `json:"bucket,omitempty"`
	// S3 object key (for type=s3)
	Key string `json:"key,omitempty"`
	// S3 region (for type=s3)
	Region string `json:"region,omitempty"`
	// S3 endpoint URL (for type=s3, use LocalStack endpoint for testing)
	Endpoint string `json:"endpoint,omitempty"`
	// Secret reference for private repos, S3, or OCI credentials.
	// For OCI this should contain dockerconfigjson or username/password.
	SecretRef string `json:"secretRef,omitempty"`
	// Insecure allows plain HTTP for OCI registries (type=oci)
	// +optional
	Insecure bool `json:"insecure,omitempty"`
	// Poll interval for change detection (default 30s)
	// +kubebuilder:default="30s"
	// +kubebuilder:validation:Pattern=`^([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+$`
	PollInterval string `json:"pollInterval,omitempty"`
	// FetchTTL bounds how often a warm git mirror consults the remote for
	// branch/tag revisions (type=git), e.g. "45s". Within the TTL the
	// previous refs are reused — poll loops stop paying a remote fetch per
	// resolve. Empty always fetches (previous behaviour). Pinned SHAs
	// always skip the remote once mirrored — commits are immutable.
	// +optional
	FetchTTL string `json:"fetchTtl,omitempty"`
	// TargetNamespace is the namespace passed to Helm for rendered resources.
	// Defaults to the Application namespace.
	// +optional
	TargetNamespace string `json:"targetNamespace,omitempty"`
	// ValuesFile contains inline YAML Helm values merged with release parameters.
	// +optional
	ValuesFile string `json:"valuesFile,omitempty"`
	// Inline references a manifest snapshot ConfigMap (for type=inline).
	// +optional
	Inline *InlineSourceSpec `json:"inline,omitempty"`
	// Deprecated: Image is the legacy OCI URL field. Use oci.url instead.
	// +optional
	Image string `json:"image,omitempty"`
}

// ApplicationBuildStep defines a step in the build pipeline.
// ApplicationBuildStep defines a step in the build pipeline.
type ApplicationBuildStep struct {
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	Script  string   `json:"script"`
	Depends []string `json:"depends,omitempty"`
	// +optional
	Timeout int `json:"timeout,omitempty"`
	// +optional
	Retry int `json:"retry,omitempty"`
}

// ApplicationBuildSpec defines the build specification.
// ApplicationBuildSpec defines the build specification.
type ApplicationBuildSpec struct {
	Steps []ApplicationBuildStep `json:"steps"`
	// +optional
	Sources []Source `json:"sources,omitempty"`
	// +optional
	MaxParallel int `json:"maxParallel,omitempty"`
	// +optional
	Artifacts []PipelineOutput `json:"artifacts,omitempty"`
}

// ApplicationPromotionStage defines a promotion stage.
// ApplicationPromotionStage defines a promotion stage.
type ApplicationPromotionStage struct {
	Name string `json:"name"`
	// Ring number (lower = earlier environment)
	Ring int `json:"ring"`
	// Cluster to deploy to (defaults to same cluster)
	// +optional
	Cluster ClusterRef `json:"cluster,omitempty"`
	// Delivery strategy for this stage (overrides spec.strategy if set)
	// +optional
	Strategy *DeliveryStrategy `json:"strategy,omitempty"`
	// Canary config for this stage (overrides spec.canary if set)
	// +optional
	Canary *CanaryConfig `json:"canary,omitempty"`
	// RolloutStrategy is an advanced deployment strategy for this stage.
	// Mutually exclusive with Canary.
	// +optional
	RolloutStrategy *rolloutsv1.RolloutStrategy `json:"rolloutStrategy,omitempty"`
	// Verification gates to run after promotion
	// +optional
	Gates []GateConfig `json:"gates,omitempty"`
	// ApprovalGates define manual/webhook/Slack approval gates for promotion into this stage.
	// +optional
	ApprovalGates []ApprovalGate `json:"approvalGates,omitempty"`
	// Feature flag / parameter overrides for this stage
	// +optional
	Parameters map[string]string `json:"parameters,omitempty"`
	// Auto-promote to the next ring after this stage is healthy
	// +optional
	AutoPromote bool `json:"autoPromote,omitempty"`
	// ManagementPolicies narrows what Paprika may do in this stage. The
	// effective set is this list intersected with the target Cluster's own
	// ceiling, so a cluster set to Observe cannot be written to by any stage.
	// Unset means full management; an explicitly empty list makes the stage
	// observe-only.
	// +optional
	// +kubebuilder:validation:MaxItems=8
	ManagementPolicies []ManagementPolicy `json:"managementPolicies,omitempty"`
}

// HealthStatus represents the health status of an application or resource.
type HealthStatus string

const (
	// HealthHealthy indicates the resource is healthy.
	HealthHealthy HealthStatus = "Healthy"
	// HealthDegraded indicates the resource is degraded.
	HealthDegraded HealthStatus = "Degraded"
	// HealthUnknown indicates the resource health is unknown.
	HealthUnknown HealthStatus = "Unknown"
	// HealthProgressing indicates the resource is progressing toward healthy.
	HealthProgressing HealthStatus = "Progressing"
)

// HTTPProbe defines an HTTP probe for health checks.
// HTTPProbe defines an HTTP probe for health checks.
type HTTPProbe struct {
	// URL to probe
	URL string `json:"url"`
	// HTTP method (GET, POST, PUT, DELETE, HEAD)
	// +kubebuilder:default=GET
	Method string `json:"method,omitempty"`
	// Request headers
	Headers map[string]string `json:"headers,omitempty"`
	// Request body (for POST/PUT)
	Body string `json:"body,omitempty"`
	// Expected HTTP status code (default 200)
	ExpectedStatus int `json:"expectedStatus,omitempty"`
	// Timeout in seconds (default 5)
	// +kubebuilder:default=5
	Timeout int `json:"timeout,omitempty"`
}

// HealthCheck defines a health check.
// +kubebuilder:validation:XValidation:rule="!has(self.slo) || has(self.httpProbe)",message="an availability SLO requires an HTTP probe"
type HealthCheck struct {
	// Name of the health check
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	Name string `json:"name"`
	// CEL expression to evaluate. Available variables:
	//   app (Application spec), status (Application status), http (HTTP probe results).
	// HTTP results expose http.statusCode, http.body, http.headers, and parsed
	// JSON response bodies as http.bodyJson and http.json.
	// Expression must return a boolean or a string matching HealthStatus.
	Expression string `json:"expression"`
	// Optional HTTP probe to run before evaluating the expression.
	// Results available in CEL as http.statusCode, http.body, http.headers,
	// http.bodyJson, and http.json.
	// +optional
	HTTPProbe *HTTPProbe `json:"httpProbe,omitempty"`
	// How often to run this check (default 30s)
	// +kubebuilder:default="30s"
	Interval string `json:"interval,omitempty"`
	// SLO adds rolling availability analysis to this HTTP check. The interval
	// must be a whole number of seconds from 10s to 1h; GET/HEAD only.
	// +optional
	SLO *AvailabilitySLO `json:"slo,omitempty"`
}

// ApprovalGateType values.
const (
	ApprovalGateTypeManual  = "manual"
	ApprovalGateTypeWebhook = "webhook"
	ApprovalGateTypeSlack   = "slack"
)

// GateStatus values.
const (
	GateStatusPending  = "Pending"
	GateStatusApproved = "Approved"
	GateStatusRejected = "Rejected"
)

// ApprovalGate defines a manual or automated approval gate for stage transitions.
type ApprovalGate struct {
	// Name of the gate
	Name string `json:"name"`
	// Stage at which this gate applies (e.g., "prod"). Empty applies to all stages.
	// +optional
	Stage string `json:"stage,omitempty"`
	// Type of gate: manual, webhook, slack
	// +kubebuilder:validation:Enum=manual;webhook;slack
	Type string `json:"type"`
	// Whether the gate is required (default true)
	// +kubebuilder:default=true
	// +optional
	Required bool `json:"required,omitempty"`

	// URL is the webhook URL for webhook gates.
	// +optional
	URL string `json:"url,omitempty"`
	// HTTP method for webhook gates. Defaults to POST.
	// +kubebuilder:default=POST
	// +optional
	Method string `json:"method,omitempty"`
	// Headers to send with webhook requests.
	// +optional
	Headers map[string]string `json:"headers,omitempty"`
	// Body template sent to webhook gates.
	// +optional
	Body string `json:"body,omitempty"`
	// SuccessStatus is the expected HTTP status code for approval (default any 2xx).
	// +kubebuilder:default=200
	// +optional
	SuccessStatus int `json:"successStatus,omitempty"`
	// SecretRef names a Secret in the same namespace whose data is added to webhook headers.
	// +optional
	SecretRef string `json:"secretRef,omitempty"`

	// SlackWebhookURL is the incoming Slack webhook URL used to notify a channel.
	// Phase 2: actual Slack interaction handling.
	// +optional
	SlackWebhookURL string `json:"slackWebhookUrl,omitempty"`
	// SlackChannel is the channel to notify for Slack gates.
	// +optional
	SlackChannel string `json:"slackChannel,omitempty"`
}

// ConftestPolicyRef references a ConftestPolicy by name in the Application's namespace.
type ConftestPolicyRef struct {
	// Name of the ConftestPolicy.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

// GateStatus represents the current status of an approval gate.
type GateStatus struct {
	Name       string `json:"name"`
	Stage      string `json:"stage"`
	Type       string `json:"type,omitempty"`
	Status     string `json:"status"` // Pending, Approved, Rejected
	ApprovedBy string `json:"approvedBy,omitempty"`
	Message    string `json:"message,omitempty"`
}

// HealthCheckFailure preserves bounded diagnostic evidence after a check recovers.
type HealthCheckFailure struct {
	CheckedAt metav1.Time  `json:"checkedAt"`
	Status    HealthStatus `json:"status"`
	Reason    string       `json:"reason,omitempty"`
	// +kubebuilder:validation:MaxLength=1024
	Message        string `json:"message,omitempty"`
	HTTPStatusCode int    `json:"httpStatusCode,omitempty"`
	DurationMillis int64  `json:"durationMillis,omitempty"`
	// Sanitized response excerpt; request/response headers are never retained.
	// +kubebuilder:validation:MaxLength=2048
	HTTPBody      string `json:"httpBody,omitempty"`
	BodyTruncated bool   `json:"bodyTruncated,omitempty"`
}

// HealthCheckResult contains the result of a single health check evaluation.
type HealthCheckResult struct {
	Name      string       `json:"name"`
	Status    HealthStatus `json:"status"`
	Message   string       `json:"message,omitempty"`
	CheckedAt *metav1.Time `json:"checkedAt,omitempty"`
	// HTTP probe results
	HTTPStatusCode int    `json:"httpStatusCode,omitempty"`
	HTTPBody       string `json:"httpBody,omitempty"`
	// ConfigurationHash invalidates cached results when a probe changes.
	ConfigurationHash string `json:"configurationHash,omitempty"`
	// ConsecutiveFailures counts distinct consecutive Degraded observations of
	// this configuration, capped at 10. Non-degraded observations and gaps longer
	// than twice the check interval reset it. Cached observations leave it intact.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=10
	// +optional
	ConsecutiveFailures int32 `json:"consecutiveFailures,omitempty"`
	DurationMillis      int64 `json:"durationMillis,omitempty"`
	// +optional
	SLOHistory    *SLOHistory `json:"sloHistory,omitempty"`
	Reason        string      `json:"reason,omitempty"`
	BodyTruncated bool        `json:"bodyTruncated,omitempty"`
	// Newest five unsuccessful observations within 30 days, reset on probe changes.
	// +optional
	// +kubebuilder:validation:MaxItems=5
	RecentFailures []HealthCheckFailure `json:"recentFailures,omitempty"`
}

// ApplicationSpec defines the specification for an application.
// +kubebuilder:validation:XValidation:rule="!has(self.trigger) || self.trigger.type != 'Promotion' || self.source.type == 'git' || (self.source.type == 'inline' && has(self.source.inline) && has(self.source.inline.artifact))",message="Promotion requires a Git source or a versioned inline artifact"
type ApplicationSpec struct {
	// Project references the AppProject that governs this application.
	// +optional
	// +kubebuilder:default:=default
	Project string `json:"project,omitempty"`

	// Source defines where the application code/chart lives.
	Source ApplicationSource `json:"source"`

	// Trigger selects how new deployment candidates are discovered. Omitted
	// preserves GitOps behavior; syncPolicy remains the authorization policy.
	// +optional
	Trigger *ApplicationTrigger `json:"trigger,omitempty"`

	// Build defines the CI pipeline steps (optional — skip if no build needed).
	// +optional
	Build *ApplicationBuildSpec `json:"build,omitempty"`

	// Stages defines the promotion environments (dev, staging, prod, etc.).
	Stages []ApplicationPromotionStage `json:"stages"`

	// Strategy is the default delivery strategy for all stages.
	// Can be overridden per-stage.
	// +kubebuilder:validation:Enum=Rolling;Canary;BlueGreen
	// +kubebuilder:default=Rolling
	Strategy DeliveryStrategy `json:"strategy,omitempty"`

	// Canary defines the default canary configuration.
	// Overridden by per-stage canary config.
	// +optional
	Canary *CanaryConfig `json:"canary,omitempty"`

	// SyncPolicy controls whether changes are applied automatically.
	// +kubebuilder:validation:Enum=Auto;Manual
	// +kubebuilder:default=Auto
	SyncPolicy SyncPolicy `json:"syncPolicy,omitempty"`

	// SyncOptions fine-tunes how manifests are applied and pruned.
	// +optional
	SyncOptions *SyncOptions `json:"syncOptions,omitempty"`

	// Parameters are Helm value overrides passed to all releases.
	// +optional
	Parameters map[string]string `json:"parameters,omitempty"`

	// OnFailure defines the action when a promotion fails.
	// +optional
	OnFailure *FailureAction `json:"onFailure,omitempty"`

	// HealthChecks define custom CEL-based health checks for the application.
	// +optional
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:XValidation:rule="self.filter(c, has(c.slo)).size() <= 4",message="at most four availability SLOs can retain history per application"
	// +kubebuilder:validation:XValidation:rule="self.all(c, self.filter(other, other.name == c.name).size() == 1)",message="health check names must be unique"
	HealthChecks []HealthCheck `json:"healthChecks,omitempty"`

	// Operations contains public operational links and application context.
	// +optional
	Operations *ApplicationOperations `json:"operations,omitempty"`

	// ApprovalGates define manual approval gates for stage transitions.
	// +optional
	ApprovalGates []ApprovalGate `json:"approvalGates,omitempty"`

	// ConftestPolicies are Rego policies evaluated against rendered manifests before each
	// promotion. References are namespace-scoped. A missing or uncompilable policy blocks
	// promotion (fail-closed).
	// +optional
	ConftestPolicies []ConftestPolicyRef `json:"conftestPolicies,omitempty"`

	// SelfHeal controls automatic remediation when drift or health failures are detected.
	// +optional
	SelfHeal *SelfHealConfig `json:"selfHeal,omitempty"`

	// SyncWindows restrict when automatic sync may run.
	// +optional
	SyncWindows []SyncWindow `json:"syncWindows,omitempty"`

	// IgnoreDifferences lists JSON pointer paths to exclude from diff computation.
	// +optional
	IgnoreDifferences []IgnoreDiff `json:"ignoreDifferences,omitempty"`

	// AnalysisTemplates references reusable analysis templates that run continuously
	// in the background after the application is healthy.
	// +optional
	AnalysisTemplates []AnalysisTemplateRef `json:"analysisTemplates,omitempty"`
}

// ResourceSync tracks the sync status of a managed Kubernetes resource.
type ResourceSync struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
	// +kubebuilder:validation:Enum=Synced;OutOfSync;Missing;Pruned
	Status string `json:"status"`
}

// ResourceHealth tracks the health status of a deployed Kubernetes resource.
type ResourceHealth struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
	// +kubebuilder:validation:Enum=Healthy;Degraded;Progressing;Unknown;Missing
	Health  string `json:"health"`
	Message string `json:"message,omitempty"`
}

// ApplicationStageStatus represents the status of an application stage.
// ApplicationStageStatus represents the status of an application stage.
type ApplicationStageStatus struct {
	Name      string       `json:"name"`
	Ring      int          `json:"ring"`
	Phase     string       `json:"phase,omitempty"`
	Release   string       `json:"release,omitempty"`
	Revision  string       `json:"revision,omitempty"`
	UpdatedAt *metav1.Time `json:"updatedAt,omitempty"`
}

// ApplicationStatus represents the status of an application.
// ApplicationStatus represents the status of an application.
type ApplicationStatus struct {
	// ObservedGeneration is the last observed generation of the spec.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// +kubebuilder:validation:Enum=Pending;Building;Promoting;Canarying;Verifying;Healthy;Degraded;Failed;RolledBack
	Phase ApplicationPhase `json:"phase,omitempty"`

	// Current stage being promoted/verified
	CurrentStage string `json:"currentStage,omitempty"`

	// Per-stage status
	Stages []ApplicationStageStatus `json:"stages,omitempty"`

	// Whether the source has been synced
	Synced bool `json:"synced,omitempty"`

	// Last deployed revision (git commit hash or chart version)
	Revision string `json:"revision,omitempty"`

	// AppliedRevision is the source revision from the last Release that
	// successfully completed and applied to the cluster, distinct from
	// sourceRevision (the latest resolved desired revision).
	// +optional
	AppliedRevision string `json:"appliedRevision,omitempty"`

	// AppliedParameters records the parameter set from the last Release that
	// successfully completed and applied to the cluster, distinct from desired
	// spec.parameters so tooling can tell when a newer desired parameter patch
	// has not yet been applied.
	// +optional
	AppliedParameters map[string]string `json:"appliedParameters,omitempty"`

	// LastReleaseError surfaces the failure message from the active Release when
	// rendering, policy evaluation, or rollout fails, allowing operators and
	// deploy scripts to fail fast without inspecting the Release separately.
	// +optional
	LastReleaseError string `json:"lastReleaseError,omitempty"`

	// Owned resource references
	SourceHash     string   `json:"sourceHash,omitempty"`
	SourceRevision string   `json:"sourceRevision,omitempty"`
	TemplateRef    string   `json:"templateRef,omitempty"`
	PipelineRef    string   `json:"pipelineRef,omitempty"`
	StageRefs      []string `json:"stageRefs,omitempty"`
	ReleaseRef     string   `json:"releaseRef,omitempty"`

	// Promotion records the upstream release selected by a Promotion trigger.
	// +optional
	Promotion *ApplicationPromotionStatus `json:"promotion,omitempty"`

	// AcceptedDeployment preserves the deployment intent accepted by promotion.
	// Generated Templates, Stages, and self-heal use this snapshot while spec
	// changes await a future promotion candidate.
	// +optional
	AcceptedDeployment *ApplicationSpec `json:"acceptedDeployment,omitempty"`

	// DeploymentObservation identifies the release observed by the most recent
	// successful desired/live diff and live resource-health assessment.
	// +optional
	DeploymentObservation *ApplicationDeploymentObservation `json:"deploymentObservation,omitempty"`

	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Canary weight if currently canarying
	CanaryWeight int `json:"canaryWeight,omitempty"`
	// Index into the canary steps array
	CanaryStepIndex int `json:"canaryStepIndex,omitempty"`
	// Overall health status computed from health checks
	Health HealthStatus `json:"health,omitempty"`
	// Results of health check evaluations
	HealthChecks []HealthCheckResult `json:"healthChecks,omitempty"`

	// ResourceSync tracks the diff status of each managed resource
	// +optional
	Resources []ResourceSync `json:"resources,omitempty"`

	// HookStatuses mirrors the active Release's HookStatuses for UI/API
	// consumption. Populated by the Application controller from the active
	// Release at each reconcile; cleared when no active Release exists.
	// +optional
	HookStatuses []HookStatus `json:"hookStatuses,omitempty"`

	// ResourceHealth tracks the health status of each deployed resource
	// +optional
	ResourceHealth []ResourceHealth `json:"resourceHealth,omitempty"`

	// Pruned resources count
	// +optional
	PrunedResources int `json:"prunedResources,omitempty"`

	// PrunableResources lists live resources that would be pruned on the next
	// apply with syncOptions.prune enabled. This is a preview; nothing is
	// deleted unless prune is enabled.
	// +optional
	PrunableResources []ResourceSync `json:"prunableResources,omitempty"`

	// OutOfSync resources count
	// +optional
	OutOfSync int `json:"outOfSync,omitempty"`

	// Approval gate status
	// +optional
	Gates []GateStatus `json:"gates,omitempty"`

	// LastSelfHealTime records the last time a self-heal action was taken.
	// +optional
	LastSelfHealTime *metav1.Time `json:"lastSelfHealTime,omitempty"`

	// AnalysisResults aggregate the latest background analysis state.
	// +optional
	AnalysisResults []AnalysisResult `json:"analysisResults,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:storageversion
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Stage",type=string,JSONPath=".status.currentStage"
// +kubebuilder:printcolumn:name="Revision",type=string,JSONPath=".status.revision"
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=".metadata.creationTimestamp"

// Application represents a Paprika application.
// Application represents a Paprika application.
type Application struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitzero"`

	Spec ApplicationSpec `json:"spec"`
	// +optional
	Status ApplicationStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// ApplicationList is a list of Applications.
// ApplicationList is a list of Applications.
type ApplicationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Application `json:"items"`
}

// EffectiveOCI returns the OCI source spec to use, migrating the deprecated
// Image field into the URL when OCI is unset or has no URL.
func (s *ApplicationSource) EffectiveOCI() *OCISourceSpec {
	if s.OCI != nil && s.OCI.URL != "" {
		return s.OCI
	}
	if s.Image != "" {
		out := &OCISourceSpec{}
		if s.OCI != nil {
			*out = *s.OCI
		}
		out.URL = s.Image
		return out
	}
	return s.OCI
}

// Shared annotation constants for ArgoCD-compatible resource hooks.
// Recognized on individual manifest documents during the Sync apply path.
const (
	// HookAnnotation identifies a resource as a hook. Value is a
	// comma-separated list of phases, e.g. "PreSync,PostSync".
	// Resources without this annotation (or with an empty value) are
	// treated as normal Sync-phase managed resources.
	HookAnnotation = "argocd.argoproj.io/hook"
	// HookDeletePolicyAnnotation controls when a hook resource is deleted.
	// MVP honors only "BeforeHookCreation" (the default when the annotation
	// is absent). Other values ("HookSucceeded", "HookFailed") are accepted
	// but treated as no-ops until prune-on-sync lands.
	HookDeletePolicyAnnotation = "argocd.argoproj.io/hook-delete-policy"
	// HookWeightAnnotation is parsed for forward-compat but ignored in MVP.
	// YAML declaration order is used within a phase.
	HookWeightAnnotation = "argocd.argoproj.io/hook-weight"
)

func init() {
	SchemeBuilder.Register(&Application{}, &ApplicationList{})
}
