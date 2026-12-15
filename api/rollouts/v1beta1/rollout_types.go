/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1beta1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// RolloutPhase represents the phase of a Rollout.
type RolloutPhase string

const (
	// RolloutPhasePending indicates the rollout is waiting to start.
	RolloutPhasePending RolloutPhase = "Pending"
	// RolloutPhaseProgressing indicates the rollout is actively reconciling.
	RolloutPhaseProgressing RolloutPhase = "Progressing"
	// RolloutPhasePaused indicates the rollout is paused by spec.paused or a strategy pause.
	RolloutPhasePaused RolloutPhase = "Paused"
	// RolloutPhaseHealthy indicates the rollout completed successfully.
	RolloutPhaseHealthy RolloutPhase = "Healthy"
	// RolloutPhaseDegraded indicates the rollout is unhealthy but not yet failed.
	RolloutPhaseDegraded RolloutPhase = "Degraded"
	// RolloutPhaseFailed indicates the rollout has failed.
	RolloutPhaseFailed RolloutPhase = "Failed"
	// RolloutPhaseRolledBack indicates the rollout was rolled back.
	RolloutPhaseRolledBack RolloutPhase = "RolledBack"
	// RolloutPhaseAborted indicates the rollout was aborted; stable traffic retained.
	RolloutPhaseAborted RolloutPhase = "Aborted"
)

// RolloutTarget defines the workload targeted by a Rollout.
type RolloutTarget struct {
	// +kubebuilder:validation:Enum=Deployment;""
	// +optional
	Kind string `json:"kind,omitempty"`
	// +optional
	Name string `json:"name,omitempty"`
}

// RolloutStrategy selects one advanced deployment strategy and its configuration.
type RolloutStrategy struct {
	// +kubebuilder:validation:Enum=Rolling;Canary;BlueGreen;ABTest;Mirror
	Type      string             `json:"type"`
	Rolling   *RollingStrategy   `json:"rolling,omitempty"`
	Canary    *CanaryStrategy    `json:"canary,omitempty"`
	BlueGreen *BlueGreenStrategy `json:"blueGreen,omitempty"`
	ABTest    *ABTestStrategy    `json:"abTest,omitempty"`
	Mirror    *MirrorStrategy    `json:"mirror,omitempty"`
}

// RollingStrategy performs a standard rolling update.
type RollingStrategy struct {
	MaxUnavailable *intstr.IntOrString `json:"maxUnavailable,omitempty"`
	MaxSurge       *intstr.IntOrString `json:"maxSurge,omitempty"`
}

// CanaryStrategy progressively shifts traffic to the canary version.
type CanaryStrategy struct {
	Steps         []CanaryStep     `json:"steps"`
	Analysis      *RolloutAnalysis `json:"analysis,omitempty"`
	StableService string           `json:"stableService,omitempty"`
	CanaryService string           `json:"canaryService,omitempty"`
}

// CanaryStep defines a single step in a canary rollout.
type CanaryStep struct {
	SetWeight int32            `json:"setWeight"`
	Duration  *metav1.Duration `json:"duration,omitempty"`
	Analysis  *RolloutAnalysis `json:"analysis,omitempty"`
}

// BlueGreenStrategy runs the new version behind a preview service, then cuts over.
type BlueGreenStrategy struct {
	PreviewService        string           `json:"previewService,omitempty"`
	ActiveService         string           `json:"activeService"`
	AutoPromotionSeconds  *int32           `json:"autoPromotionSeconds,omitempty"`
	ScaleDownDelaySeconds *int32           `json:"scaleDownDelaySeconds,omitempty"`
	Analysis              *RolloutAnalysis `json:"analysis,omitempty"`
	PreviewReplicaCount   *int32           `json:"previewReplicaCount,omitempty"`
}

// ABTestStrategy routes traffic to stable or canary based on headers or cookies.
type ABTestStrategy struct {
	Routes        []ABTestRoute    `json:"routes"`
	StableService string           `json:"stableService,omitempty"`
	CanaryService string           `json:"canaryService,omitempty"`
	Analysis      *RolloutAnalysis `json:"analysis,omitempty"`
}

// ABTestRoute matches a header or cookie and routes to a service.
type ABTestRoute struct {
	Type    string `json:"type"` // Header or Cookie
	Name    string `json:"name"`
	Value   string `json:"value"`
	Service string `json:"service"` // stable or canary
}

// MirrorStrategy mirrors a percentage of traffic to canary.
type MirrorStrategy struct {
	MirrorPercent int32            `json:"mirrorPercent"`
	StableService string           `json:"stableService,omitempty"`
	CanaryService string           `json:"canaryService,omitempty"`
	Duration      *metav1.Duration `json:"duration,omitempty"`
	Analysis      *RolloutAnalysis `json:"analysis,omitempty"`
}

// RolloutAnalysis defines analysis checks for a Rollout.
type RolloutAnalysis struct {
	Checks           []AnalysisCheck  `json:"checks,omitempty"`
	FailedThreshold  *int32           `json:"failedThreshold,omitempty"`
	SuccessThreshold *int32           `json:"successThreshold,omitempty"`
	Interval         *metav1.Duration `json:"interval,omitempty"`
}

// AnalysisCheck defines a single analysis check.
type AnalysisCheck struct {
	// Name uniquely identifies the check in typed decision receipts.
	// +optional
	Name string `json:"name,omitempty"`
	// +kubebuilder:validation:Enum=http;podMetrics;prometheus
	Type string `json:"type"`
	// URL to probe (for type=http)
	URL string `json:"url,omitempty"`
	// HTTP headers to send with the request
	HTTPHeaders map[string]string `json:"httpHeaders,omitempty"`
	// Fraction of requests that must succeed as a percentage string
	SuccessThreshold string `json:"successThreshold,omitempty"`
	// Timeout per request in seconds
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
	// Number of requests to make per analysis cycle
	RequestCount int `json:"requestCount,omitempty"`
	// Pod metric to check (for type=podMetrics)
	// +kubebuilder:validation:Enum=errorRate;latencyP99;restartRate
	Metric string `json:"metric,omitempty"`
	// Label selector for pods evaluated by podMetrics checks. Pods are listed
	// in the Rollout's namespace. Required for type=podMetrics.
	PodSelector string `json:"podSelector,omitempty"`
	// Threshold as a string
	Threshold string `json:"threshold,omitempty"`
	// Time window in seconds to evaluate the metric
	WindowSeconds int `json:"windowSeconds,omitempty"`

	// Address is the Prometheus server base URL (for type=prometheus).
	// +optional
	Address string `json:"address,omitempty"`
	// Query is the PromQL instant query evaluated each analysis cycle (for
	// type=prometheus).
	// +optional
	Query string `json:"query,omitempty"`
	// SuccessCondition is a CEL expression over `result` (a list of
	// {metric, value}); the check passes when true. When empty, a non-empty
	// result passes.
	// +optional
	SuccessCondition string `json:"successCondition,omitempty"`
	// FailureCondition is a CEL expression over `result` that fails the check
	// when true. Evaluated before SuccessCondition.
	// +optional
	FailureCondition string `json:"failureCondition,omitempty"`
	// DryRun marks an optional advisory check recorded under dry_run authority
	// without blocking authoritative progression.
	// +optional
	DryRun bool `json:"dryRun,omitempty"`
	// Unit overrides the typed unit for observed and threshold values.
	// +optional
	Unit string `json:"unit,omitempty"`
	// MinSamples requires at least this many observations before the check is
	// eligible to pass.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MinSamples *int32 `json:"minSamples,omitempty"`
	// MinCoveragePercent requires at least this coverage percentage (0-100)
	// before the check is eligible to pass.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	MinCoveragePercent *int32 `json:"minCoveragePercent,omitempty"`
	// MaxStalenessSeconds caps the allowed observation age before evidence is
	// marked Stale.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaxStalenessSeconds *int32 `json:"maxStalenessSeconds,omitempty"`
}

// RollbackPolicy controls automatic rollback behaviour.
type RollbackPolicy struct {
	Auto       *bool  `json:"auto,omitempty"`
	MaxRetries *int32 `json:"maxRetries,omitempty"`
}

// TrafficRouter selects a traffic provider for a Rollout.
type TrafficRouter struct {
	// Provider specifies the traffic router provider ("istio" or "gateway-api").
	// +kubebuilder:validation:Enum=istio;gateway-api
	Provider string `json:"provider"`
	// +optional
	Istio *IstioRouterConfig `json:"istio,omitempty"`
	// +optional
	GatewayAPI *GatewayAPIRouterConfig `json:"gatewayApi,omitempty"`
}

// IstioRouterConfig manages an Istio VirtualService.
type IstioRouterConfig struct {
	// +optional
	VirtualService string `json:"virtualService,omitempty"`
	// +optional
	Routes []string `json:"routes,omitempty"`
	// +optional
	Hosts []string `json:"hosts,omitempty"`
	// +optional
	StableService string `json:"stableService,omitempty"`
	// +optional
	CanaryService string `json:"canaryService,omitempty"`
}

// GatewayAPIRouterConfig manages a Gateway API HTTPRoute.
type GatewayAPIRouterConfig struct {
	// +optional
	HTTPRoute string `json:"httpRoute,omitempty"`
	// +optional
	StableService string `json:"stableService,omitempty"`
	// +optional
	CanaryService string `json:"canaryService,omitempty"`
}

// RolloutTemplateMetadata is the subset of pod-template metadata a Rollout
// may set. Embedded metav1.ObjectMeta collapses to a bare "type: object" in
// the generated schema, which strict-decodes labels/annotations as unknown
// fields — declaring them explicitly keeps the pod spec validated.
type RolloutTemplateMetadata struct {
	// +optional
	Labels map[string]string `json:"labels,omitempty"`
	// +optional
	Annotations map[string]string `json:"annotations,omitempty"`
}

// RolloutTemplate describes the pods a Rollout manages.
type RolloutTemplate struct {
	// +optional
	Metadata RolloutTemplateMetadata `json:"metadata,omitempty"`
	// +optional
	Spec corev1.PodSpec `json:"spec"`
}

// PodTemplateSpec converts the rollout template to the core type ReplicaSets
// consume. Only labels and annotations carry over — name, namespace, and the
// other ObjectMeta fields have no meaning on a ReplicaSet pod template.
//
//nolint:gocritic // Value conversion intentionally keeps a copy of the source template.
func (t RolloutTemplate) PodTemplateSpec() *corev1.PodTemplateSpec {
	return &corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{
			Labels:      t.Metadata.Labels,
			Annotations: t.Metadata.Annotations,
		},
		Spec: t.Spec,
	}
}

// RolloutTemplateFromPodTemplate converts a core PodTemplateSpec (e.g. adopted
// from a target Deployment) to the rollout template type.
//
//nolint:gocritic // Value conversion keeps the public conversion API compatible.
func RolloutTemplateFromPodTemplate(t corev1.PodTemplateSpec) RolloutTemplate {
	return RolloutTemplate{
		Metadata: RolloutTemplateMetadata{
			Labels:      t.Labels,
			Annotations: t.Annotations,
		},
		Spec: t.Spec,
	}
}

// RolloutSpec defines the desired state of a Rollout.
type RolloutSpec struct {
	Target               RolloutTarget   `json:"target"`
	Strategy             RolloutStrategy `json:"strategy"`
	Template             RolloutTemplate `json:"template,omitempty"`
	Replicas             *int32          `json:"replicas,omitempty"`
	RevisionHistoryLimit *int32          `json:"revisionHistoryLimit,omitempty"`
	Paused               bool            `json:"paused,omitempty"`
	RollbackPolicy       *RollbackPolicy `json:"rollbackPolicy,omitempty"`
	TrafficRouter        *TrafficRouter  `json:"trafficRouter,omitempty"`
	// Cluster is where the target workload lives and where the rollout acts.
	// Empty means the control plane's own cluster.
	// +optional
	Cluster *RolloutClusterRef `json:"cluster,omitempty"`
}

// RolloutClusterRef names a registered Cluster to run a rollout against.
//
// It mirrors a stage's cluster reference: the name is the Cluster resource and
// the namespace is where the registration lives, which is usually the control
// plane's namespace rather than the rollout's.
type RolloutClusterRef struct {
	// +optional
	Name string `json:"name,omitempty"`
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// DefaultRolloutDecisionReceiptLimit is the default bounded retention cap for
// durable decision receipts persisted on RolloutStatus.
const DefaultRolloutDecisionReceiptLimit int32 = 32

// RolloutDecisionOutcome is the overall outcome recorded on a durable rollout
// decision receipt.
type RolloutDecisionOutcome string

const (
	// RolloutDecisionAllowed indicates all required gates passed and the
	// rollout was eligible to progress.
	RolloutDecisionAllowed RolloutDecisionOutcome = "Allowed"
	// RolloutDecisionBlocked indicates at least one authoritative check failed
	// or blocked progression.
	RolloutDecisionBlocked RolloutDecisionOutcome = "Blocked"
	// RolloutDecisionAborted indicates the rollout was aborted.
	RolloutDecisionAborted RolloutDecisionOutcome = "Aborted"
	// RolloutDecisionInconclusive indicates missing, stale, partial, errored,
	// or inconclusive evidence prevented an authoritative pass.
	RolloutDecisionInconclusive RolloutDecisionOutcome = "Inconclusive"
)

// RolloutCheckOutcome is the typed evaluation state of one check observation.
// Missing, Stale, Partial, Error, and Inconclusive never silently become Pass.
type RolloutCheckOutcome string

const (
	RolloutCheckPass         RolloutCheckOutcome = "Pass"
	RolloutCheckFail         RolloutCheckOutcome = "Fail"
	RolloutCheckMissing      RolloutCheckOutcome = "Missing"
	RolloutCheckStale        RolloutCheckOutcome = "Stale"
	RolloutCheckPartial      RolloutCheckOutcome = "Partial"
	RolloutCheckError        RolloutCheckOutcome = "Error"
	RolloutCheckInconclusive RolloutCheckOutcome = "Inconclusive"
)

// RolloutDecisionAuthority distinguishes automated checks, human approvals,
// and non-authoritative dry-run checks.
type RolloutDecisionAuthority string

const (
	RolloutAuthorityAutomatedCheck RolloutDecisionAuthority = "automated_check"
	RolloutAuthorityHumanApproval  RolloutDecisionAuthority = "human_approval"
	RolloutAuthorityDryRun         RolloutDecisionAuthority = "dry_run"
)

// RolloutCheckEvidence stores typed evidence for one rollout gate check.
type RolloutCheckEvidence struct {
	Name                string                   `json:"name"`
	CheckType           string                   `json:"checkType"`
	Metric              string                   `json:"metric,omitempty"`
	Unit                string                   `json:"unit,omitempty"`
	ThresholdOperator   string                   `json:"thresholdOperator,omitempty"`
	ThresholdValue      *float64                 `json:"thresholdValue,omitempty"`
	ThresholdDisplay    string                   `json:"thresholdDisplay,omitempty"`
	ObservedValue       *float64                 `json:"observedValue,omitempty"`
	BaselineValue       *float64                 `json:"baselineValue,omitempty"`
	Samples             int64                    `json:"samples,omitempty"`
	Failures            int64                    `json:"failures,omitempty"`
	MinSamples          int64                    `json:"minSamples,omitempty"`
	CoveragePercent     *float64                 `json:"coveragePercent,omitempty"`
	MinCoveragePercent  *float64                 `json:"minCoveragePercent,omitempty"`
	WindowSeconds       int32                    `json:"windowSeconds,omitempty"`
	MaxStalenessSeconds int32                    `json:"maxStalenessSeconds,omitempty"`
	FreshnessSeconds    *int64                   `json:"freshnessSeconds,omitempty"`
	Source              string                   `json:"source,omitempty"`
	Outcome             RolloutCheckOutcome      `json:"outcome"`
	Authority           RolloutDecisionAuthority `json:"authority"`
	DryRun              bool                     `json:"dryRun,omitempty"`
	Eligible            bool                     `json:"eligible"`
	IneligibleReason    string                   `json:"ineligibleReason,omitempty"`
	ObservedAt          *metav1.Time             `json:"observedAt,omitempty"`
	Summary             string                   `json:"summary,omitempty"`
}

// RolloutDecisionReceipt is a durable, read-only record of why a rollout
// decision was taken for a specific release, stage, and policy revision.
type RolloutDecisionReceipt struct {
	ID               string                   `json:"id"`
	ReleaseName      string                   `json:"releaseName,omitempty"`
	ReleaseRevision  string                   `json:"releaseRevision,omitempty"`
	Stage            string                   `json:"stage,omitempty"`
	StepIndex        int32                    `json:"stepIndex,omitempty"`
	TrafficWeight    int32                    `json:"trafficWeight,omitempty"`
	PolicyID         string                   `json:"policyId,omitempty"`
	PolicyHash       string                   `json:"policyHash,omitempty"`
	Outcome          RolloutDecisionOutcome   `json:"outcome"`
	Authority        RolloutDecisionAuthority `json:"authority"`
	Actor            string                   `json:"actor,omitempty"`
	Reason           string                   `json:"reason,omitempty"`
	Message          string                   `json:"message,omitempty"`
	PassedChecks     int32                    `json:"passedChecks,omitempty"`
	FailedChecks     int32                    `json:"failedChecks,omitempty"`
	IneligibleChecks int32                    `json:"ineligibleChecks,omitempty"`
	DryRunChecks     int32                    `json:"dryRunChecks,omitempty"`
	DecidedAt        metav1.Time              `json:"decidedAt"`
	Checks           []RolloutCheckEvidence   `json:"checks,omitempty"`
}

// RolloutStatus defines the observed state of a Rollout.
type RolloutStatus struct {
	ObservedGeneration int64              `json:"observedGeneration,omitempty"`
	Phase              RolloutPhase       `json:"phase,omitempty"`
	Conditions         []metav1.Condition `json:"conditions,omitempty"`
	CurrentStepIndex   int32              `json:"currentStepIndex,omitempty"`
	CurrentStepWeight  int32              `json:"currentStepWeight,omitempty"`
	// CurrentStepStartedAt is the baseline for CanaryStep.Duration accounting.
	// +optional
	CurrentStepStartedAt *metav1.Time `json:"currentStepStartedAt,omitempty"`
	StableRS             string       `json:"stableRs,omitempty"`
	CanaryRS             string       `json:"canaryRs,omitempty"`
	ActiveService        string       `json:"activeService,omitempty"`
	PreviewService       string       `json:"previewService,omitempty"`
	// PromotedAt is set when a BlueGreen rollout promotes preview to active.
	// +optional
	PromotedAt *metav1.Time `json:"promotedAt,omitempty"`
	// PreviewHealthyAt is the time the preview ReplicaSet first became fully ready.
	// +optional
	PreviewHealthyAt *metav1.Time `json:"previewHealthyAt,omitempty"`
	// Abort is set to true when the rollout has been aborted; cleared on resume.
	// +optional
	Abort bool `json:"abort,omitempty"`
	// CurrentPodHash is the hash of the most recently reconciled pod template.
	// +optional
	CurrentPodHash string `json:"currentPodHash,omitempty"`
	// StableReadyReplicas is the observed ready replica count of the stable ReplicaSet.
	// +optional
	StableReadyReplicas int32 `json:"stableReadyReplicas,omitempty"`
	// CanaryReadyReplicas is the observed ready replica count of the canary/preview ReplicaSet.
	// +optional
	CanaryReadyReplicas int32 `json:"canaryReadyReplicas,omitempty"`
	// PreviousActiveRS is set by the BlueGreen strategy after promotion. It
	// names the ReplicaSet that was active before the current active RS. The
	// controller uses it to drain (scale to 0) the previous active RS after
	// ScaleDownDelaySeconds, then clears it.
	// +optional
	PreviousActiveRS string `json:"previousActiveRs,omitempty"`
	Message          string `json:"message,omitempty"`
	// DecisionReceipts retains the newest bounded rollout decision receipts
	// (newest first) across controller restarts.
	// +optional
	DecisionReceipts []RolloutDecisionReceipt `json:"decisionReceipts,omitempty"`
	// DecisionReceiptLimit records the active retention cap for DecisionReceipts.
	// +optional
	DecisionReceiptLimit int32 `json:"decisionReceiptLimit,omitempty"`
	// DecisionReceiptsEvicted counts historical receipts trimmed beyond the cap.
	// +optional
	DecisionReceiptsEvicted int64 `json:"decisionReceiptsEvicted,omitempty"`
	// OldestRetainedDecisionAt is the timestamp of the oldest receipt currently
	// retained in DecisionReceipts.
	// +optional
	OldestRetainedDecisionAt *metav1.Time `json:"oldestRetainedDecisionAt,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:storageversion
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=ro
// +kubebuilder:printcolumn:name="Strategy",type=string,JSONPath=".spec.strategy.type"
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=".metadata.creationTimestamp"

// Rollout manages an advanced deployment strategy for a workload.
type Rollout struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              RolloutSpec   `json:"spec,omitempty"`
	Status            RolloutStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// RolloutList is a list of Rollouts.
type RolloutList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Rollout `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Rollout{}, &RolloutList{})
}
