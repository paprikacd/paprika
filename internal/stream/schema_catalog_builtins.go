package stream

import "sync"

var cachedDefaultK8sCommonFields = sync.OnceValue(func() []TriggerSchemaField {
	return []TriggerSchemaField{
		{Path: "ns", CELExpr: "ns", ValueType: "string", Description: "Kubernetes namespace (alias for record.namespace)"},
		{Path: "app", CELExpr: "app", ValueType: "string", Description: "Resolved Paprika application or workload name"},
		{Path: "cluster", CELExpr: "cluster", ValueType: "string", Description: "Source Kubernetes cluster name"},
		{Path: "name", CELExpr: "name", ValueType: "string", Description: "Kubernetes resource object name"},
		{Path: "severity", CELExpr: "severity", ValueType: "string", Description: "Normalized stream severity", EnumValues: []string{"info", "warning", "error", "critical"}},
		{Path: "severity_level", CELExpr: "severity_level", ValueType: "int", Description: "Numeric severity rank (1=info, 2=warning, 3=error, 4=critical)", ExampleValues: []string{"2", "3", "4"}},
		{Path: "reason", CELExpr: "reason", ValueType: "string", Description: "Kubernetes event or status reason label"},
		{Path: "summary", CELExpr: "summary", ValueType: "string", Description: "Normalized human-readable event summary", Source: "builtin"},
		{Path: "labels", CELExpr: "labels", ValueType: "map", Description: "Record labels map (e.g. labels[\"role\"] == \"canary\")", Source: "builtin", PreserveUnknown: true},
		{Path: "annotations", CELExpr: "annotations", ValueType: "map", Description: "Kubernetes object annotations map (e.g. annotations[\"team\"] == \"payments\")", Source: "builtin", PreserveUnknown: true},
		{Path: "metadata.labels", CELExpr: "metadata.labels", ValueType: "map", Description: "Kubernetes metadata.labels map", RequiresHasCheck: true, Source: "builtin", PreserveUnknown: true},
		{Path: "metadata.annotations", CELExpr: "metadata.annotations", ValueType: "map", Description: "Kubernetes metadata.annotations map", RequiresHasCheck: true, Source: "builtin", PreserveUnknown: true},
	}
})

// defaultK8sCommonFields returns the shared immutable slice of common K8s CEL
// fields. Callers must treat the returned slice as read-only.
func defaultK8sCommonFields() []TriggerSchemaField {
	return cachedDefaultK8sCommonFields()
}

var cachedStreamSignalSchemaTypes = sync.OnceValue(func() []TriggerSchemaType {
	return []TriggerSchemaType{
		{
			ID: "signal:any", Kind: "Any Signal", Category: SchemaCategorySignal,
			Description: "Match across all telemetry signals, logs, metrics, traces, alerts, and Kubernetes resources.",
			Fields: []TriggerSchemaField{
				{Path: "signal", CELExpr: "signal", ValueType: "string", Description: "Telemetry signal domain", EnumValues: []string{"k8s_event", "k8s_resource", "log", "metric", "trace", "alert", "rollout", "anomaly"}},
				{Path: "severity", CELExpr: "severity", ValueType: "string", Description: "Record severity", EnumValues: []string{"info", "warning", "error", "critical"}},
				{Path: "severity_level", CELExpr: "severity_level", ValueType: "int", Description: "Numeric severity (1=info, 2=warning, 3=error, 4=critical)", ExampleValues: []string{"2", "3", "4"}},
				{Path: "cluster", CELExpr: "cluster", ValueType: "string", Description: "Cluster name"},
				{Path: "ns", CELExpr: "ns", ValueType: "string", Description: "Kubernetes namespace"},
				{Path: "app", CELExpr: "app", ValueType: "string", Description: "Application or service name"},
				{Path: "kind", CELExpr: "kind", ValueType: "string", Description: "Kubernetes resource kind"},
				{Path: "pod", CELExpr: "pod", ValueType: "string", Description: "Pod name"},
				{Path: "reason", CELExpr: "reason", ValueType: "string", Description: "Event/status reason"},
				{Path: "summary", CELExpr: "summary", ValueType: "string", Description: "Primary record summary"},
				{Path: "body", CELExpr: "body", ValueType: "string", Description: "Full log line or event detail payload"},
				{Path: "source", CELExpr: "source", ValueType: "string", Description: "Telemetry producer source"},
				{Path: "has_anomaly", CELExpr: "has_anomaly", ValueType: "bool", Description: "True when record is linked to a surfaced anomaly"},
				{Path: "labels", CELExpr: "labels", ValueType: "map", Description: "Key/value labels map"},
			},
		},
		{
			ID: "signal:log", Kind: "Pod Log", Category: SchemaCategorySignal, SignalHint: string(SignalLog),
			Description: "Container log lines streamed by dynamic PodLogTailer.",
			Fields: []TriggerSchemaField{
				{Path: "severity", CELExpr: "severity", ValueType: "string", Description: "Log line severity", EnumValues: []string{"info", "warning", "error", "critical"}},
				{Path: "severity_level", CELExpr: "severity_level", ValueType: "int", Description: "Numeric severity (3=error, 4=critical)", ExampleValues: []string{"3", "4"}},
				{Path: "summary", CELExpr: "summary", ValueType: "string", Description: "Log message line", ExampleValues: []string{"pgxpool", "503", "panic", "timeout"}},
				{Path: "body", CELExpr: "body", ValueType: "string", Description: "Structured JSON or extended log payload"},
				{Path: "pod", CELExpr: "pod", ValueType: "string", Description: "Source pod name"},
				{Path: "container", CELExpr: "container", ValueType: "string", Description: "Source container name"},
				{Path: "trace_id", CELExpr: "trace_id", ValueType: "string", Description: "Correlated OpenTelemetry trace ID"},
				{Path: "ns", CELExpr: "ns", ValueType: "string", Description: "Kubernetes namespace"},
				{Path: "app", CELExpr: "app", ValueType: "string", Description: "Application name"},
				{Path: "labels", CELExpr: "labels", ValueType: "map", Description: "Log labels (e.g. role, revision)"},
			},
		},
		{
			ID: "signal:metric", Kind: "Metric Sample", Category: SchemaCategorySignal, SignalHint: string(SignalMetric),
			Description: "Prometheus / Insights metric observations with online Welford baseline & z-score.",
			Fields: []TriggerSchemaField{
				{Path: "metric.name", CELExpr: "metric.name", ValueType: "string", Description: "Metric series name", ExampleValues: []string{"http_5xx_ratio", "http_request_duration_p99_ms", "kube_pod_container_status_restarts_total"}},
				{Path: "metric.value", CELExpr: "metric.value", ValueType: "double", Description: "Observed numeric value", ExampleValues: []string{"5.0", "250.0", "500.0"}},
				{Path: "metric.baseline", CELExpr: "metric.baseline", ValueType: "double", Description: "Rolling Welford baseline mean"},
				{Path: "metric.z_score", CELExpr: "metric.z_score", ValueType: "double", Description: "Standard deviations from baseline", ExampleValues: []string{"3.0", "4.0", "5.0"}},
				{Path: "metric.unit", CELExpr: "metric.unit", ValueType: "string", Description: "Metric unit", EnumValues: []string{"%", "ms", "req/s", "restarts"}},
				{Path: "ns", CELExpr: "ns", ValueType: "string", Description: "Kubernetes namespace"},
				{Path: "app", CELExpr: "app", ValueType: "string", Description: "Service / application name"},
				{Path: "severity_level", CELExpr: "severity_level", ValueType: "int", Description: "Numeric severity (1-4)", ExampleValues: []string{"2", "3"}},
			},
		},
		{
			ID: "signal:trace", Kind: "Trace Span", Category: SchemaCategorySignal, SignalHint: string(SignalTrace),
			Description: "Distributed trace spans from Tempo / OTLP telemetry.",
			Fields: []TriggerSchemaField{
				{Path: "span_duration_ms", CELExpr: "span_duration_ms", ValueType: "double", Description: "Span latency in milliseconds", ExampleValues: []string{"250.0", "500.0", "1000.0"}},
				{Path: "trace_id", CELExpr: "trace_id", ValueType: "string", Description: "Distributed trace ID"},
				{Path: "severity", CELExpr: "severity", ValueType: "string", Description: "Span error severity", EnumValues: []string{"info", "warning", "error", "critical"}},
				{Path: "summary", CELExpr: "summary", ValueType: "string", Description: "Root operation & HTTP status summary"},
				{Path: "body", CELExpr: "body", ValueType: "string", Description: "Span attributes and error details"},
				{Path: "ns", CELExpr: "ns", ValueType: "string", Description: "Kubernetes namespace"},
				{Path: "app", CELExpr: "app", ValueType: "string", Description: "Service name"},
			},
		},
		{
			ID: "signal:alert", Kind: "Alert Firing", Category: SchemaCategorySignal, SignalHint: string(SignalAlert),
			Description: "Paprika Insights alert rule evaluations and firing transitions.",
			Fields: []TriggerSchemaField{
				{Path: "severity", CELExpr: "severity", ValueType: "string", Description: "Alert severity", EnumValues: []string{"warning", "error", "critical"}},
				{Path: "summary", CELExpr: "summary", ValueType: "string", Description: "Alert title & state"},
				{Path: "body", CELExpr: "body", ValueType: "string", Description: "Alert evaluation detail"},
				{Path: "ns", CELExpr: "ns", ValueType: "string", Description: "Affected namespace"},
				{Path: "app", CELExpr: "app", ValueType: "string", Description: "Affected application"},
				{Path: "labels", CELExpr: "labels", ValueType: "map", Description: "Alert labels (alert_rule, alert_rule_id, state)"},
			},
		},
	}
})

// streamSignalSchemaTypes returns the shared immutable slice of stream signal
// schema definitions. Callers must treat the returned slice as read-only.
func streamSignalSchemaTypes() []TriggerSchemaType {
	return cachedStreamSignalSchemaTypes()
}

var cachedBuiltinK8sSchemaTypes = sync.OnceValue(func() []TriggerSchemaType {
	common := defaultK8sCommonFields()
	return []TriggerSchemaType{
		{
			ID: "k8s:v1/Pod", Kind: "Pod", APIVersion: "v1", Version: "v1", Resource: "pods",
			Category: SchemaCategoryK8sBuiltin, Namespaced: true, SignalHint: string(SignalK8sResource),
			Description: "Kubernetes Pod lifecycle, container restarts, waiting/terminated states, and scheduling.",
			Fields: append([]TriggerSchemaField{
				{Path: "status.phase", CELExpr: "status.phase", ValueType: "string", Description: "Pod lifecycle phase", EnumValues: []string{"Pending", "Running", "Succeeded", "Failed", "Unknown"}, RequiresHasCheck: true},
				{Path: "status.ready", CELExpr: "status.ready", ValueType: "bool", Description: "True when all containers report Ready", RequiresHasCheck: true},
				{Path: "status.restarts", CELExpr: "status.restarts", ValueType: "int", Description: "Total container restart count across the pod", ExampleValues: []string{"1", "3", "5"}, RequiresHasCheck: true},
				{Path: "status.waitingReason", CELExpr: "status.waitingReason", ValueType: "string", Description: "Waiting container reason", EnumValues: []string{"CrashLoopBackOff", "ImagePullBackOff", "ErrImagePull", "CreateContainerConfigError", "ContainerCreating"}, RequiresHasCheck: true},
				{Path: "status.terminatedReason", CELExpr: "status.terminatedReason", ValueType: "string", Description: "Last terminated container reason", EnumValues: []string{"OOMKilled", "Error", "Completed", "ContainerCannotRun"}, RequiresHasCheck: true},
				{Path: "status.qosClass", CELExpr: "status.qosClass", ValueType: "string", Description: "Pod QoS class", EnumValues: []string{"Guaranteed", "Burstable", "BestEffort"}, RequiresHasCheck: true, Source: "builtin"},
				{Path: "status.conditions", CELExpr: "status.conditions", ValueType: "list", ArrayItemType: "object", Description: "Pod readiness/scheduling conditions array", RequiresHasCheck: true, Source: "builtin"},
				{Path: "status.conditions[].type", CELExpr: "status.conditions[].type", ValueType: "string", Description: "Pod condition type", EnumValues: []string{"Ready", "ContainersReady", "PodScheduled", "Initialized"}, RequiresHasCheck: true, Source: "builtin"},
				{Path: "status.conditions[].status", CELExpr: "status.conditions[].status", ValueType: "string", Description: "Pod condition status", EnumValues: []string{"True", "False", "Unknown"}, RequiresHasCheck: true, Source: "builtin"},
				{Path: "status.conditions[].reason", CELExpr: "status.conditions[].reason", ValueType: "string", Description: "Pod condition transition reason", RequiresHasCheck: true, Source: "builtin"},
				{Path: "spec.nodeName", CELExpr: "spec.nodeName", ValueType: "string", Description: "Scheduled Kubernetes node name", RequiresHasCheck: true},
				{Path: "spec.restartPolicy", CELExpr: "spec.restartPolicy", ValueType: "string", Description: "Pod restart policy", EnumValues: []string{"Always", "OnFailure", "Never"}, RequiresHasCheck: true},
				{Path: "pod", CELExpr: "pod", ValueType: "string", Description: "Pod name"},
				{Path: "container", CELExpr: "container", ValueType: "string", Description: "Container name"},
			}, common...),
		},
		{
			ID: "k8s:v1/Event", Kind: "Event", APIVersion: "v1", Version: "v1", Resource: "events",
			Category: SchemaCategoryK8sBuiltin, Namespaced: true, SignalHint: string(SignalK8sEvent),
			Description: "Kubernetes cluster Events streamed over protobuf (OOMKilled, Unhealthy, FailedScheduling, BackOff).",
			Fields: append([]TriggerSchemaField{
				{Path: "reason", CELExpr: "reason", ValueType: "string", Description: "Kubernetes Event reason", EnumValues: []string{"OOMKilled", "CrashLoopBackOff", "BackOff", "Unhealthy", "FailedScheduling", "ImagePullBackOff", "Evicted", "Killing", "FailedMount", "AnalysisFailed"}},
				{Path: "object.type", CELExpr: "object.type", ValueType: "string", Description: "Event type", EnumValues: []string{"Warning", "Normal"}, RequiresHasCheck: true},
				{Path: "object.count", CELExpr: "object.count", ValueType: "int", Description: "Repeated event occurrence count", ExampleValues: []string{"2", "5", "10"}, RequiresHasCheck: true},
				{Path: "object.involvedObject.kind", CELExpr: "object.involvedObject.kind", ValueType: "string", Description: "Target resource kind", EnumValues: []string{"Pod", "Deployment", "Node", "Rollout", "Application", "ReplicaSet"}, RequiresHasCheck: true},
				{Path: "object.source.component", CELExpr: "object.source.component", ValueType: "string", Description: "Emitting Kubernetes component", ExampleValues: []string{"kubelet", "default-scheduler", "deployment-controller"}, RequiresHasCheck: true},
			}, common...),
		},
		{
			ID: "k8s:apps/v1/Deployment", Kind: "Deployment", APIVersion: "apps/v1", Group: "apps", Version: "v1", Resource: "deployments",
			Category: SchemaCategoryK8sBuiltin, Namespaced: true, SignalHint: string(SignalK8sResource),
			Description: "Kubernetes Deployment replica availability, scaling, and rollout progress.",
			Fields: append([]TriggerSchemaField{
				{Path: "status.unavailableReplicas", CELExpr: "status.unavailableReplicas", ValueType: "int", Description: "Count of unavailable pods in the deployment", ExampleValues: []string{"1", "2"}, RequiresHasCheck: true},
				{Path: "status.readyReplicas", CELExpr: "status.readyReplicas", ValueType: "int", Description: "Count of ready pods", ExampleValues: []string{"0", "1"}, RequiresHasCheck: true},
				{Path: "status.availableReplicas", CELExpr: "status.availableReplicas", ValueType: "int", Description: "Count of available pods", RequiresHasCheck: true},
				{Path: "status.updatedReplicas", CELExpr: "status.updatedReplicas", ValueType: "int", Description: "Count of pods at desired template spec", RequiresHasCheck: true, Source: "builtin"},
				{Path: "status.conditions", CELExpr: "status.conditions", ValueType: "list", ArrayItemType: "object", Description: "Deployment conditions array", RequiresHasCheck: true, Source: "builtin"},
				{Path: "status.conditions[].type", CELExpr: "status.conditions[].type", ValueType: "string", Description: "Deployment condition type", EnumValues: []string{"Available", "Progressing", "ReplicaFailure"}, RequiresHasCheck: true, Source: "builtin"},
				{Path: "status.conditions[].status", CELExpr: "status.conditions[].status", ValueType: "string", Description: "Deployment condition status", EnumValues: []string{"True", "False", "Unknown"}, RequiresHasCheck: true, Source: "builtin"},
				{Path: "status.conditions[].reason", CELExpr: "status.conditions[].reason", ValueType: "string", Description: "Deployment condition reason", EnumValues: []string{"ProgressDeadlineExceeded", "MinimumReplicasUnavailable", "NewReplicaSetAvailable"}, RequiresHasCheck: true, Source: "builtin"},
				{Path: "spec.replicas", CELExpr: "spec.replicas", ValueType: "int", Description: "Desired replica count", ExampleValues: []string{"1", "2", "3"}, RequiresHasCheck: true},
				{Path: "spec.paused", CELExpr: "spec.paused", ValueType: "bool", Description: "True when deployment rollout is paused", RequiresHasCheck: true},
			}, common...),
		},
		{
			ID: "k8s:v1/Node", Kind: "Node", APIVersion: "v1", Version: "v1", Resource: "nodes",
			Category: SchemaCategoryK8sBuiltin, Namespaced: false, SignalHint: string(SignalK8sResource),
			Description: "Kubernetes cluster Node readiness and memory/disk/PID pressure conditions.",
			Fields: append([]TriggerSchemaField{
				{Path: "status.ready", CELExpr: "status.ready", ValueType: "bool", Description: "True when Node Ready condition is True", RequiresHasCheck: true},
				{Path: "status.memoryPressure", CELExpr: "status.memoryPressure", ValueType: "bool", Description: "True when node reports MemoryPressure", RequiresHasCheck: true},
				{Path: "status.diskPressure", CELExpr: "status.diskPressure", ValueType: "bool", Description: "True when node reports DiskPressure", RequiresHasCheck: true},
				{Path: "status.pidPressure", CELExpr: "status.pidPressure", ValueType: "bool", Description: "True when node reports PIDPressure", RequiresHasCheck: true, Source: "builtin"},
				{Path: "status.conditions", CELExpr: "status.conditions", ValueType: "list", ArrayItemType: "object", Description: "Node conditions array", RequiresHasCheck: true, Source: "builtin"},
				{Path: "status.conditions[].type", CELExpr: "status.conditions[].type", ValueType: "string", Description: "Node condition type", EnumValues: []string{"Ready", "MemoryPressure", "DiskPressure", "PIDPressure", "NetworkUnavailable"}, RequiresHasCheck: true, Source: "builtin"},
				{Path: "status.conditions[].status", CELExpr: "status.conditions[].status", ValueType: "string", Description: "Node condition status", EnumValues: []string{"True", "False", "Unknown"}, RequiresHasCheck: true, Source: "builtin"},
				{Path: "spec.unschedulable", CELExpr: "spec.unschedulable", ValueType: "bool", Description: "True when node is cordoned / unschedulable", RequiresHasCheck: true},
			}, common...),
		},
		{
			ID: "k8s:apps/v1/StatefulSet", Kind: "StatefulSet", APIVersion: "apps/v1", Group: "apps", Version: "v1", Resource: "statefulsets",
			Category: SchemaCategoryK8sBuiltin, Namespaced: true, SignalHint: string(SignalK8sResource),
			Description: "Kubernetes StatefulSet ordinal replicas and readiness.",
			Fields: append([]TriggerSchemaField{
				{Path: "status.readyReplicas", CELExpr: "status.readyReplicas", ValueType: "int", Description: "Ready stateful replicas", RequiresHasCheck: true},
				{Path: "status.currentReplicas", CELExpr: "status.currentReplicas", ValueType: "int", Description: "Replicas on current revision", RequiresHasCheck: true},
				{Path: "spec.replicas", CELExpr: "spec.replicas", ValueType: "int", Description: "Desired replica count", RequiresHasCheck: true},
			}, common...),
		},
		{
			ID: "k8s:v1/Service", Kind: "Service", APIVersion: "v1", Version: "v1", Resource: "services",
			Category: SchemaCategoryK8sBuiltin, Namespaced: true, SignalHint: string(SignalK8sResource),
			Description: "Kubernetes Service routing and telemetry correlation target.",
			Fields: append([]TriggerSchemaField{
				{Path: "spec.type", CELExpr: "spec.type", ValueType: "string", Description: "Kubernetes Service type", EnumValues: []string{"ClusterIP", "NodePort", "LoadBalancer", "ExternalName"}, RequiresHasCheck: true},
			}, common...),
		},
	}
})

// builtinK8sSchemaTypes returns the cached fallback Kubernetes built-in schema
// definitions. When clusters is nil, the shared read-only slice is returned
// with zero allocations.
func builtinK8sSchemaTypes(clusters []string) []TriggerSchemaType {
	base := cachedBuiltinK8sSchemaTypes()
	if len(clusters) == 0 {
		return base
	}
	cl := append([]string(nil), clusters...)
	out := make([]TriggerSchemaType, len(base))
	for i := range base {
		out[i] = base[i]
		out[i].Clusters = cl
	}
	return out
}
