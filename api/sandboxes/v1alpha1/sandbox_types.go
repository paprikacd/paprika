package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// LocalResourceName names a Kubernetes object in the requesting object's namespace.
// +kubebuilder:validation:MaxLength=253
// +kubebuilder:validation:Pattern="^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$"
type LocalResourceName string

// SandboxRuntime describes the image and compute required of the provider.
// IntOrString preserves the admitted quantity spelling on a typed read/update.
// resource.Quantity would normalize values such as "0.5" to "500m" and change
// the immutable spec during an unrelated metadata or lifecycle update.
type SandboxRuntime struct {
	// Image identifies the OCI image the provider must be able to run.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	Image string `json:"image"`
	// CPU is a positive Kubernetes CPU quantity, for example 500m or 2.
	// +kubebuilder:validation:XIntOrString
	// +kubebuilder:validation:Pattern="^[+]?([0-9]+([.][0-9]*)?|[.][0-9]+)([KMGTPE]i|[numkMGTPE]|[eE][+-]?[0-9]+)?$"
	// +kubebuilder:validation:XValidation:rule="type(self) == int ? self > 0 && self <= 2147483647 : string(self).matches('^[+]?[0-9.]*[1-9]')",message="use a positive CPU quantity and quote integers larger than 2147483647"
	CPU intstr.IntOrString `json:"cpu"`
	// Memory is a positive Kubernetes memory quantity, for example 512Mi.
	// +kubebuilder:validation:XIntOrString
	// +kubebuilder:validation:Pattern="^[+]?([0-9]+([.][0-9]*)?|[.][0-9]+)([KMGTPE]i|[numkMGTPE]|[eE][+-]?[0-9]+)?$"
	// +kubebuilder:validation:XValidation:rule="type(self) == int ? self > 0 && self <= 2147483647 : string(self).matches('^[+]?[0-9.]*[1-9]')",message="use a positive memory quantity and quote integers larger than 2147483647"
	Memory intstr.IntOrString `json:"memory"`
}

// SandboxLifecycle bounds the lifetime of the instance from its creation.
// +kubebuilder:validation:XValidation:rule="!has(self.idleTTLSeconds) || self.idleTTLSeconds <= self.maxLifetimeSeconds",message="idleTTLSeconds must fit within maxLifetimeSeconds"
type SandboxLifecycle struct {
	// IdleTTLSeconds requests earlier cleanup after this much inactivity.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=86400
	IdleTTLSeconds *int32 `json:"idleTTLSeconds,omitempty"` //nolint:tagliatelle // The public field uses the PRD spelling for TTL.
	// MaxLifetimeSeconds caps total lifetime, including provisioning.
	// +kubebuilder:default=7200
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=86400
	MaxLifetimeSeconds int32 `json:"maxLifetimeSeconds,omitempty"`
}

type SandboxNetwork struct {
	// EgressPolicy requires project-restricted egress or complete egress denial.
	// All sandboxes require inbound connections to be denied.
	// +kubebuilder:default=restricted
	// +kubebuilder:validation:Enum=restricted;deny
	EgressPolicy string `json:"egressPolicy,omitempty"`
}

type SandboxExecution struct {
	// AgentMode selects required, preferred or disabled guest-agent execution.
	// +kubebuilder:default=preferred
	// +kubebuilder:validation:Enum=required;preferred;disabled
	AgentMode string `json:"agentMode,omitempty"`
}

// SandboxSpec fixes the tenant, placement requirements and runtime at admission.
// Only lifecycle bounds may be updated in place.
// +kubebuilder:validation:XValidation:rule="self.projectRef == oldSelf.projectRef && self.providerSelector == oldSelf.providerSelector && self.runtime == oldSelf.runtime && self.network == oldSelf.network && self.execution == oldSelf.execution",message="projectRef, providerSelector, runtime, network and execution are immutable"
type SandboxSpec struct {
	// ProjectRef names the AppProject which must authorize placement in this namespace.
	ProjectRef LocalResourceName `json:"projectRef"`
	// ProviderSelector matches labels on eligible providers. An empty selector
	// leaves placement to the project and the scheduler.
	// +kubebuilder:default={}
	ProviderSelector *metav1.LabelSelector `json:"providerSelector,omitempty"`
	Runtime          SandboxRuntime        `json:"runtime"`
	// +kubebuilder:default={}
	Lifecycle *SandboxLifecycle `json:"lifecycle,omitempty"`
	// +kubebuilder:default={}
	Network *SandboxNetwork `json:"network,omitempty"`
	// +kubebuilder:default={}
	Execution *SandboxExecution `json:"execution,omitempty"`
}

// ProviderReference identifies the bound instance without granting access to it.
type ProviderReference struct {
	// +kubebuilder:validation:MinLength=1
	Adapter string `json:"adapter"`
	// ID is the opaque, non-secret instance identifier in this adapter.
	// +kubebuilder:validation:MinLength=1
	ID     string `json:"id"`
	Region string `json:"region,omitempty"`
}

// +kubebuilder:validation:Enum=Pending;Provisioning;Ready;Degraded;Failed;Terminating
type SandboxPhase string

const (
	SandboxPending      SandboxPhase = "Pending"
	SandboxProvisioning SandboxPhase = "Provisioning"
	SandboxReady        SandboxPhase = "Ready"
	SandboxDegraded     SandboxPhase = "Degraded"
	SandboxFailed       SandboxPhase = "Failed"
	SandboxTerminating  SandboxPhase = "Terminating"
)

// SandboxCharge is the cumulative charge for this Sandbox UID in the named currency.
type SandboxCharge struct {
	// +kubebuilder:validation:Minimum=0
	AmountMicros int64 `json:"amountMicros"`
	// +kubebuilder:validation:Pattern="^[A-Z]{3}$"
	Currency string `json:"currency"`
}

// SandboxUsage is the latest provider sample. Absent measurements are unknown.
// +kubebuilder:validation:XValidation:rule="has(self.cpuMillicores) || has(self.memoryBytes) || has(self.accruedCharge)",message="a usage sample requires at least one observation"
type SandboxUsage struct {
	ObservedAt metav1.Time `json:"observedAt"`
	// +kubebuilder:validation:Minimum=0
	CPUMillicores *int64 `json:"cpuMillicores,omitempty"`
	// +kubebuilder:validation:Minimum=0
	MemoryBytes   *int64         `json:"memoryBytes,omitempty"`
	AccruedCharge *SandboxCharge `json:"accruedCharge,omitempty"`
}

// SandboxPlacement pins an operator-defined compute target before provisioning.
// The digest covers dispatch settings. Credentials and cloud endpoints stay outside the API.
type SandboxPlacement struct {
	// +kubebuilder:validation:MinLength=1
	Adapter string `json:"adapter"`
	// +kubebuilder:validation:MinLength=1
	Pool string `json:"pool"`
	// +kubebuilder:validation:Pattern="^[0-9a-f]{64}$"
	ConfigurationDigest string `json:"configurationDigest"`
}

type SandboxStatus struct {
	Placement          *SandboxPlacement  `json:"placement,omitempty"`
	Usage              *SandboxUsage      `json:"usage,omitempty"`
	ObservedGeneration int64              `json:"observedGeneration,omitempty"`
	Phase              SandboxPhase       `json:"phase,omitempty"`
	ProviderRef        *ProviderReference `json:"providerRef,omitempty"`
	// Capabilities records capabilities observed on the bound provider instance.
	// +listType=set
	Capabilities      []string     `json:"capabilities,omitempty"`
	LastHeartbeatTime *metav1.Time `json:"lastHeartbeatTime,omitempty"`
	ExpiresAt         *metav1.Time `json:"expiresAt,omitempty"`
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:printcolumn:name="Project",type=string,JSONPath=".spec.projectRef"
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=".metadata.creationTimestamp"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.status) || !has(oldSelf.status.placement) || (has(self.status) && has(self.status.placement) && self.status.placement == oldSelf.status.placement)",message="a recorded placement cannot be removed or replaced"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.status) || !has(oldSelf.status.providerRef) || (has(self.status) && has(self.status.providerRef) && self.status.providerRef == oldSelf.status.providerRef)",message="a recorded providerRef cannot be removed or replaced"

// Sandbox declares one provider-backed compute instance.
type Sandbox struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitzero"`
	Spec              SandboxSpec `json:"spec"`
	// +optional
	Status SandboxStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// SandboxList contains the sandboxes visible to the requesting client.
type SandboxList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Sandbox `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Sandbox{}, &SandboxList{})
}
