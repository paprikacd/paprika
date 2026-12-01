package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// SandboxReference resolves only in the SandboxRun's namespace.
type SandboxReference struct {
	Name LocalResourceName `json:"name"`
	// UID optionally pins the request to a particular incarnation of the Sandbox.
	UID types.UID `json:"uid,omitempty"`
}

type SandboxRunRetryPolicy struct {
	// MaxAttempts includes the initial attempt. An unknown outcome blocks replay.
	// +kubebuilder:default=1
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=3
	MaxAttempts int32 `json:"maxAttempts,omitempty"`
}

// SandboxRunSpec is an immutable execution request.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a SandboxRun spec is immutable"
type SandboxRunSpec struct {
	SandboxRef SandboxReference `json:"sandboxRef"`
	// Command is an argv vector. Element zero names the executable.
	// +listType=atomic
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=128
	// +kubebuilder:validation:items:MaxLength=4096
	// +kubebuilder:validation:XValidation:rule="size(self) > 0 && self[0] != ''",message="command must name an executable"
	Command []string `json:"command"`
	// TimeoutSeconds bounds execution and cannot extend the Sandbox lifetime.
	// +kubebuilder:default=600
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=86400
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
	// +kubebuilder:default={}
	RetryPolicy *SandboxRunRetryPolicy `json:"retryPolicy,omitempty"`
	// ArtifactPaths requests export of absolute paths in the guest filesystem.
	// +listType=set
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:MaxLength=4096
	// +kubebuilder:validation:items:Pattern="^/"
	ArtifactPaths []string `json:"artifactPaths,omitempty"`
}

// +kubebuilder:validation:Enum=Pending;Running;Succeeded;Failed;Unknown
type SandboxRunPhase string

const (
	RunPending   SandboxRunPhase = "Pending"
	RunRunning   SandboxRunPhase = "Running"
	RunSucceeded SandboxRunPhase = "Succeeded"
	RunFailed    SandboxRunPhase = "Failed"
	RunUnknown   SandboxRunPhase = "Unknown"
)

type SandboxRunStatus struct {
	ObservedGeneration int64           `json:"observedGeneration,omitempty"`
	Phase              SandboxRunPhase `json:"phase,omitempty"`
	// SandboxUID identifies the resolved target, including across controller restarts.
	SandboxUID types.UID `json:"sandboxUID,omitempty"` //nolint:tagliatelle // Match Kubernetes UID field spelling.
	// +kubebuilder:validation:Minimum=1
	Attempt int32 `json:"attempt,omitempty"`
	// +kubebuilder:validation:Minimum=1
	LeaseEpoch  int64        `json:"leaseEpoch,omitempty"`
	ExecutionID string       `json:"executionID,omitempty"` //nolint:tagliatelle // Preserve the PRD execution ID field name.
	StartedAt   *metav1.Time `json:"startedAt,omitempty"`
	FinishedAt  *metav1.Time `json:"finishedAt,omitempty"`
	// ExitCode is absent until the outcome is known. Zero is a recorded result.
	ExitCode *int32 `json:"exitCode,omitempty"`
	// ArtifactRefs names published pipelines.paprika.io Artifacts in this namespace.
	// +listType=set
	ArtifactRefs []LocalResourceName `json:"artifactRefs,omitempty"`
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:printcolumn:name="Sandbox",type=string,JSONPath=".spec.sandboxRef.name"
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=".metadata.creationTimestamp"

// SandboxRun requests execution against one Sandbox.
type SandboxRun struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitzero"`
	Spec              SandboxRunSpec `json:"spec"`
	// +optional
	Status SandboxRunStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// SandboxRunList contains the runs visible to the requesting client.
type SandboxRunList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []SandboxRun `json:"items"`
}

func init() {
	SchemeBuilder.Register(&SandboxRun{}, &SandboxRunList{})
}
