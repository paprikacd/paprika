package vkeprofile

import "time"

const SampleSchemaVersion = 1

//nolint:tagliatelle // The versioned NDJSON contract intentionally uses snake_case.
type Quantity struct {
	MilliCPU    *int64 `json:"milli_cpu,omitempty"`
	MemoryBytes *int64 `json:"memory_bytes,omitempty"`
}

//nolint:tagliatelle // The versioned NDJSON contract intentionally uses snake_case.
type WorkloadRef struct {
	Namespace      string `json:"namespace"`
	ControllerKind string `json:"controller_kind"`
	ControllerName string `json:"controller_name"`
}

//nolint:tagliatelle // The versioned NDJSON contract intentionally uses snake_case.
type SampleHeader struct {
	ClusterUID          string    `json:"cluster_uid"`
	IntervalSeconds     int64     `json:"interval_seconds"`
	NamespaceScope      []string  `json:"namespace_scope"`
	CollectionStartedAt time.Time `json:"collection_started_at"`
	CollectionEndsAt    time.Time `json:"collection_ends_at"`
}

type DeclaredContainer struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Requests Quantity `json:"requests"`
	Limits   Quantity `json:"limits"`
}

type NodeRequirement struct {
	Key      string   `json:"key"`
	Operator string   `json:"operator"`
	Values   []string `json:"values,omitempty"`
}

//nolint:tagliatelle // The versioned NDJSON contract intentionally uses snake_case.
type SchedulingProjection struct {
	RequiredNodeTerms      [][]NodeRequirement `json:"required_node_terms,omitempty"`
	ReferencedTopologyKeys []string            `json:"referenced_topology_keys,omitempty"`
	ToleratesSearch        bool                `json:"tolerates_search"`
	RequiresDistinctHost   bool                `json:"requires_distinct_host"`
	HasPersistentVolume    bool                `json:"has_persistent_volume"`
	UnsupportedRequired    []string            `json:"unsupported_required,omitempty"`
	SoftConstraintWarnings []string            `json:"soft_constraint_warnings,omitempty"`
}

//nolint:tagliatelle // The versioned NDJSON contract intentionally uses snake_case.
type ContainerObservation struct {
	Workload       WorkloadRef `json:"workload"`
	ReplicaKey     string      `json:"replica_key"` // sha256:<64 lowercase hexadecimal characters>
	ContainerName  string      `json:"container_name"`
	ContainerType  string      `json:"container_type"`
	TemplateDigest string      `json:"template_digest"`
	Ready          bool        `json:"ready"`
	Usage          Quantity    `json:"usage"`
	Requests       Quantity    `json:"requests"`
	Limits         Quantity    `json:"limits"`
	RestartCount   int32       `json:"restart_count"`
	LastReason     string      `json:"last_reason,omitempty"`
	NodeName       string      `json:"node_name"`
	NodePool       string      `json:"node_pool"`
}

//nolint:tagliatelle // The versioned NDJSON contract intentionally uses snake_case.
type PodSchedulerRequest struct {
	Namespace  string      `json:"namespace"`
	ReplicaKey string      `json:"replica_key"` // sha256:<64 lowercase hexadecimal characters>
	Workload   WorkloadRef `json:"workload"`
	Effective  Quantity    `json:"effective"`
}

//nolint:tagliatelle // The versioned NDJSON contract intentionally uses snake_case.
type ControllerObservation struct {
	Workload         WorkloadRef          `json:"workload"`
	TemplateDigest   string               `json:"template_digest"`
	Desired          int32                `json:"desired"`
	Ready            int32                `json:"ready"`
	Containers       []DeclaredContainer  `json:"containers"`
	PodLevelRequests Quantity             `json:"pod_level_requests"`
	Overhead         Quantity             `json:"overhead"`
	Scheduling       SchedulingProjection `json:"scheduling"`
	ShortLived       bool                 `json:"short_lived"`
}

type NodeObservation struct {
	Name        string            `json:"name"`
	Pool        string            `json:"pool"`
	Allocatable Quantity          `json:"allocatable"`
	Topology    map[string]string `json:"topology,omitempty"`
	Ready       bool              `json:"ready"`
}

//nolint:tagliatelle // The versioned NDJSON contract intentionally uses snake_case.
type Sample struct {
	SchemaVersion            int                     `json:"schema_version"`
	Header                   SampleHeader            `json:"header"`
	ObservedAt               time.Time               `json:"observed_at"`
	CollectionGeneration     string                  `json:"collection_generation"`
	CollectionDurationMillis int64                   `json:"collection_duration_millis"`
	Containers               []ContainerObservation  `json:"containers"`
	Controllers              []ControllerObservation `json:"controllers"`
	PodSchedulerRequests     []PodSchedulerRequest   `json:"pod_scheduler_requests"`
	Nodes                    []NodeObservation       `json:"nodes"`
	WarningCodes             []string                `json:"warning_codes,omitempty"`
}
