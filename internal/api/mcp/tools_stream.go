package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"connectrpc.com/connect"

	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

// RegisterStreamTools registers the Black-Box Flight Recorder & Fleet Contagion
// MCP tools (`list_incident_capsules`, `get_incident_capsule`,
// `trigger_flight_capture`) routed through streamClient over the same auth and
// audit interceptor stack as ConnectRPC console requests.
func RegisterStreamTools(r *Registry, streamClient streamv1connect.StreamServiceClient) error {
	if streamClient == nil {
		return errors.New("mcp: stream client is required to register flight recorder tools")
	}
	tools := []Tool{
		queryStreamTool(streamClient),
		tailStreamTool(streamClient),
		listSavedStreamQueriesTool(streamClient),
		upsertSavedStreamQueryTool(streamClient),
		deleteSavedStreamQueryTool(streamClient),
		listIncidentCapsulesTool(streamClient),
		getIncidentCapsuleTool(streamClient),
		triggerFlightCaptureTool(streamClient),
		getRolloutGuardianTool(streamClient),
		overrideWaveBreakerTool(streamClient),
		listRecordingTriggersTool(streamClient),
		upsertRecordingTriggerTool(streamClient),
		deleteRecordingTriggerTool(streamClient),
		testRecordingTriggerTool(streamClient),
		getRecordingTriggerSchemaTool(streamClient),
	}
	for i := range tools {
		if err := r.Register(tools[i]); err != nil {
			return err
		}
	}
	return nil
}

func listIncidentCapsulesTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "list_incident_capsules",
		Title:       "List Flight Recorder capsules",
		Scope:       ScopeRead,
		Description: "List Black-Box Flight Recorder incident capsules (captured automatically on anomalies, top-level app failures, or manually) alongside active cross-cluster contagion alerts and persistent disk LRU metrics.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"cluster": {"type": "string", "description": "Optional cluster filter."},
				"namespace": {"type": "string", "description": "Optional namespace filter."},
				"application": {"type": "string", "description": "Optional application filter."},
				"search": {"type": "string", "description": "Optional Query Horizon DSL or free-text search."},
				"limit": {"type": "integer", "minimum": 1, "maximum": 100, "default": 20}
			},
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			filter := &streamv1.StreamFilter{Search: strings.TrimSpace(in.string("search"))}
			if c := strings.TrimSpace(in.string("cluster")); c != "" {
				filter.Clusters = []string{c}
			}
			if ns := strings.TrimSpace(in.string("namespace")); ns != "" {
				filter.Namespaces = []string{ns}
			}
			if app := strings.TrimSpace(in.string("application")); app != "" {
				filter.Applications = []string{app}
			}
			limit := clampPageSize(in.uint32("limit"))
			res, err := streamClient.ListIncidentCapsules(ctx, connect.NewRequest(&streamv1.ListIncidentCapsulesRequest{
				Filter: filter,
				Limit:  int32(min(limit, 100)),
			}))
			if err != nil {
				return nil, fmt.Errorf("list incident capsules: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func singleIDStreamTool(
	name, title string,
	scope Scope,
	description, argKey, argDesc string,
	call func(ctx context.Context, id string) (any, error),
) Tool {
	schema := fmt.Sprintf(`{
		"type": "object",
		"properties": {
			%q: {"type": "string", "minLength": 1, "description": %q}
		},
		"required": [%q],
		"additionalProperties": false
	}`, argKey, argDesc, argKey)
	return Tool{
		Name:        name,
		Title:       title,
		Scope:       scope,
		Description: description,
		InputSchema: json.RawMessage(schema),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			id := strings.TrimSpace(in.string(argKey))
			if id == "" {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s is required", argKey))
			}
			return call(ctx, id)
		},
	}
}

func getIncidentCapsuleTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return singleIDStreamTool(
		"get_incident_capsule",
		"Get Flight Recorder capsule",
		ScopeRead,
		"Retrieve a complete frozen Black-Box Flight Recorder incident capsule by capsule_id: pre-crash and post-crash multi-signal timeline records, ranked Suspect Changes ('What Changed?'), Causal Edges, Novel Log Templates, live K8s Resource Snapshots, and drilldowns.",
		"capsule_id",
		"Capsule ID returned by list_incident_capsules or trigger_flight_capture.",
		func(ctx context.Context, id string) (any, error) {
			res, err := streamClient.GetIncidentCapsule(ctx, connect.NewRequest(&streamv1.GetIncidentCapsuleRequest{
				CapsuleId: id,
			}))
			if err != nil {
				return nil, fmt.Errorf("get incident capsule: %w", err)
			}
			return res.Msg, nil
		},
	)
}

func triggerFlightCaptureTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "trigger_flight_capture",
		Title:       "Trigger Flight Recorder capture",
		Scope:       ScopeWrite,
		Description: "Trigger an on-demand lossless Black-Box Flight Recorder capture for a cluster/namespace/application, freezing pre-trigger Horizon history and temporarily promoting pod log tailing and CRD inspection.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"cluster": {"type": "string", "description": "Target cluster name (defaults to in-cluster)."},
				"namespace": {"type": "string", "description": "Target Kubernetes namespace."},
				"application": {"type": "string", "description": "Target application or workload name."},
				"reason": {"type": "string", "description": "Operator or agent reason for starting this capture."},
				"pre_window_seconds": {"type": "integer", "minimum": 10, "maximum": 600, "default": 90},
				"post_window_seconds": {"type": "integer", "minimum": 10, "maximum": 600, "default": 120},
				"seal_immediately": {"type": "boolean", "default": false}
			},
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			req := &streamv1.TriggerFlightCaptureRequest{
				Cluster:           strings.TrimSpace(in.string("cluster")),
				Namespace:         strings.TrimSpace(in.string("namespace")),
				Application:       strings.TrimSpace(in.string("application")),
				Reason:            strings.TrimSpace(in.string("reason")),
				Severity:          streamv1.StreamSeverity_STREAM_SEVERITY_ERROR,
				PreWindowSeconds:  int32(min(in.uint32("pre_window_seconds"), 600)),
				PostWindowSeconds: int32(min(in.uint32("post_window_seconds"), 600)),
				SealImmediately:   in.bool("seal_immediately"),
			}
			res, err := streamClient.TriggerFlightCapture(ctx, connect.NewRequest(req))
			if err != nil {
				return nil, fmt.Errorf("trigger flight capture: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func getRolloutGuardianTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "get_rollout_guardian",
		Title:       "Get Streaming Rollout Guardian verdicts & Wave Breakers",
		Scope:       ScopeRead,
		Description: "Inspect live sub-second Streaming Rollout Guardian canary-vs-baseline differential verdicts (novel canary-only error templates, K8s failures, trace latency/error deltas, metric z-scores) alongside active multi-cluster promotion Wave Circuit-Breakers.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {},
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, _ json.RawMessage) (any, error) {
			res, err := streamClient.GetRolloutGuardian(ctx, connect.NewRequest(&streamv1.GetRolloutGuardianRequest{}))
			if err != nil {
				return nil, fmt.Errorf("get rollout guardian: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func overrideWaveBreakerTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "override_wave_breaker",
		Title:       "Trip or reset a multi-cluster Wave Circuit-Breaker",
		Scope:       ScopeWrite,
		Description: "Manually trip a fleet promotion Wave Circuit-Breaker (trip=true) or reset/clear a tripped breaker (trip=false, breaker_id) with an auditable reason.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"breaker_id": {"type": "string", "description": "Wave breaker ID to clear when trip=false."},
				"trip": {"type": "boolean", "default": false, "description": "Set true to manually trip a wave breaker, false to clear an existing breaker."},
				"namespace": {"type": "string", "description": "Optional namespace scope when tripping manually."},
				"application": {"type": "string", "description": "Optional application scope when tripping manually."},
				"pipeline": {"type": "string", "description": "Optional pipeline scope when tripping manually."},
				"reason": {"type": "string", "description": "Auditable reason for tripping or clearing this wave breaker."}
			},
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			req := &streamv1.OverrideWaveBreakerRequest{
				BreakerId:   strings.TrimSpace(in.string("breaker_id")),
				Trip:        in.bool("trip"),
				Namespace:   strings.TrimSpace(in.string("namespace")),
				Application: strings.TrimSpace(in.string("application")),
				Pipeline:    strings.TrimSpace(in.string("pipeline")),
				Reason:      strings.TrimSpace(in.string("reason")),
			}
			res, err := streamClient.OverrideWaveBreaker(ctx, connect.NewRequest(req))
			if err != nil {
				return nil, fmt.Errorf("override wave breaker: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func listRecordingTriggersTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "list_recording_triggers",
		Title:       "List CEL Flight Recorder triggers",
		Scope:       ScopeRead,
		Description: "List configured CEL-based Flight Recorder recording trigger rules with hit counts, cooldowns, scope filters, and last captured capsule IDs.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"cluster": {"type": "string", "description": "Optional cluster filter."},
				"namespace": {"type": "string", "description": "Optional namespace filter."},
				"application": {"type": "string", "description": "Optional application filter."}
			},
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			res, err := streamClient.ListRecordingTriggers(ctx, connect.NewRequest(&streamv1.ListRecordingTriggersRequest{
				Cluster:     strings.TrimSpace(in.string("cluster")),
				Namespace:   strings.TrimSpace(in.string("namespace")),
				Application: strings.TrimSpace(in.string("application")),
			}))
			if err != nil {
				return nil, fmt.Errorf("list recording triggers: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func upsertRecordingTriggerTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "upsert_recording_trigger",
		Title:       "Create or update a CEL Flight Recorder trigger",
		Scope:       ScopeWrite,
		Description: "Create or update a CEL expression rule that automatically starts a Black-Box Flight Recorder capture when incoming stream signals match, and dynamically attaches Kubernetes informers for any referenced CRD or K8s Kind. Supports top-level fields (signal, severity, severity_level 1-4, cluster, ns, app, kind, api_version, name, pod, container, source, summary, body, reason, trace_id, span_duration_ms, labels, annotations, metric) and full CRD/K8s JSON maps (spec, status, metadata, object, including array .exists(item, ...) and bracketed custom keys).",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"id": {"type": "string", "description": "Existing trigger ID to update; omit to create a new trigger."},
				"name": {"type": "string", "minLength": 1, "description": "Human-readable trigger name."},
				"description": {"type": "string", "description": "Optional description of what this trigger captures."},
				"expression": {"type": "string", "minLength": 1, "description": "Boolean CEL expression evaluated on incoming stream records."},
				"enabled": {"type": "boolean", "default": true},
				"cluster": {"type": "string", "description": "Optional cluster scope pre-filter."},
				"namespace": {"type": "string", "description": "Optional namespace scope pre-filter."},
				"application": {"type": "string", "description": "Optional application scope pre-filter."},
				"severity": {"type": "string", "enum": ["info", "warning", "error", "critical"], "description": "Optional severity assigned to triggered capsules."},
				"cooldown_seconds": {"type": "integer", "minimum": 5, "maximum": 86400, "default": 60},
				"pre_window_seconds": {"type": "integer", "minimum": 0, "maximum": 600},
				"post_window_seconds": {"type": "integer", "minimum": 0, "maximum": 600},
				"seal_immediately": {"type": "boolean", "default": false}
			},
			"required": ["name", "expression"],
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			enabled := true
			if raw, exists := in["enabled"]; exists {
				if b, ok := raw.(bool); ok {
					enabled = b
				}
			}
			rule := &streamv1.RecordingTriggerRule{
				Id:                strings.TrimSpace(in.string("id")),
				Name:              strings.TrimSpace(in.string("name")),
				Description:       strings.TrimSpace(in.string("description")),
				Expression:        strings.TrimSpace(in.string("expression")),
				Enabled:           enabled,
				Cluster:           strings.TrimSpace(in.string("cluster")),
				Namespace:         strings.TrimSpace(in.string("namespace")),
				Application:       strings.TrimSpace(in.string("application")),
				Severity:          parseMCPStreamSeverity(in.string("severity")),
				CooldownSeconds:   int32(min(in.uint32("cooldown_seconds"), 86400)),
				PreWindowSeconds:  int32(min(in.uint32("pre_window_seconds"), 600)),
				PostWindowSeconds: int32(min(in.uint32("post_window_seconds"), 600)),
				SealImmediately:   in.bool("seal_immediately"),
			}
			res, err := streamClient.UpsertRecordingTrigger(ctx, connect.NewRequest(&streamv1.UpsertRecordingTriggerRequest{
				Trigger: rule,
			}))
			if err != nil {
				return nil, fmt.Errorf("upsert recording trigger: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func deleteRecordingTriggerTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "delete_recording_trigger",
		Title:       "Delete a CEL Flight Recorder trigger",
		Scope:       ScopeWrite,
		Description: "Delete an existing CEL recording trigger rule by trigger_id.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"trigger_id": {"type": "string", "minLength": 1, "description": "Trigger ID to remove."}
			},
			"required": ["trigger_id"],
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			res, err := streamClient.DeleteRecordingTrigger(ctx, connect.NewRequest(&streamv1.DeleteRecordingTriggerRequest{
				TriggerId: strings.TrimSpace(in.string("trigger_id")),
			}))
			if err != nil {
				return nil, fmt.Errorf("delete recording trigger: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func testRecordingTriggerTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "test_recording_trigger",
		Title:       "Validate & dry-run test a CEL filter or trigger expression",
		Scope:       ScopeRead,
		Description: "Compile, schema-validate against live cluster K8s OpenAPI v3 discovery (reporting fast-path guards, resolved K8s resources/CRDs, dynamic watch status, and field/kind warnings), and zero-copy dry-run evaluate a CEL expression against recent Query Horizon records without opening a capture.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"expression": {"type": "string", "minLength": 1, "description": "Boolean CEL expression to validate and dry-run test."},
				"cluster": {"type": "string"},
				"namespace": {"type": "string"},
				"application": {"type": "string"},
				"limit": {"type": "integer", "minimum": 1, "maximum": 2000, "default": 1000}
			},
			"required": ["expression"],
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			res, err := streamClient.TestRecordingTrigger(ctx, connect.NewRequest(&streamv1.TestRecordingTriggerRequest{
				Expression:  strings.TrimSpace(in.string("expression")),
				Cluster:     strings.TrimSpace(in.string("cluster")),
				Namespace:   strings.TrimSpace(in.string("namespace")),
				Application: strings.TrimSpace(in.string("application")),
				Limit:       int32(min(in.uint32("limit"), 2000)),
			}))
			if err != nil {
				return nil, fmt.Errorf("test recording trigger: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func getRecordingTriggerSchemaTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "get_recording_trigger_schema",
		Title:       "Discover cluster CRDs, K8s resources & CEL schema",
		Scope:       ScopeRead,
		Description: "Discover live Kubernetes API resources (built-in kinds, aggregated APIs, and CRDs) with OpenAPI v3 schemas, nested array-of-object fields, printer columns, live namespaces, and custom fields directly from attached Kubernetes clusters. Use omit_fields=true to list all cluster kinds compactly, or pass kind/search/field_search to inspect specific CRD or K8s fields.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"refresh": {"type": "boolean", "default": false, "description": "Force a fresh K8s API discovery query bypassing the 5-minute schema cache."},
				"kind": {"type": "string", "description": "Exact Kubernetes Kind filter (case-insensitive, e.g. Rollout, StatefulSet, Certificate)."},
				"category": {"type": "string", "enum": ["cluster_crd", "k8s_builtin", "stream_signal"], "description": "Optional resource category filter."},
				"search": {"type": "string", "description": "Optional substring filter on Kind, apiVersion, resource name, or description."},
				"field_search": {"type": "string", "description": "Optional substring filter on returned field paths/descriptions (e.g. conditions, phase)."},
				"omit_fields": {"type": "boolean", "default": false, "description": "When true, omit full field arrays and return a compact directory of kinds with field_count."}
			},
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			res, err := streamClient.GetRecordingTriggerSchema(ctx, connect.NewRequest(&streamv1.GetRecordingTriggerSchemaRequest{
				Refresh:     in.bool("refresh"),
				Kind:        strings.TrimSpace(in.string("kind")),
				Category:    strings.TrimSpace(in.string("category")),
				Search:      strings.TrimSpace(in.string("search")),
				FieldSearch: strings.TrimSpace(in.string("field_search")),
				OmitFields:  in.bool("omit_fields"),
			}))
			if err != nil {
				return nil, fmt.Errorf("get recording trigger schema: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func queryStreamTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "query_stream",
		Title:       "Query live Stream Horizon with saved views, DSL, or CEL",
		Scope:       ScopeRead,
		Description: "Query the real-time Stream Horizon for matching K8s events, CRD objects, logs, metrics, traces, alerts, rollouts, active anomalies, and focus targets. Supports running a reusable saved_query_id (optionally narrowed with extra inline filters), structured filters, Query Horizon search DSL, and/or any boolean CEL expression.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"saved_query_id": {"type": "string", "description": "Optional saved stream query ID from list_saved_stream_queries to reuse. Any inline filter fields below narrow the saved query without modifying it."},
				"cluster": {"type": "string", "description": "Optional cluster filter."},
				"clusters": {"type": "array", "items": {"type": "string"}, "description": "Optional list of cluster names."},
				"namespace": {"type": "string", "description": "Optional namespace filter."},
				"namespaces": {"type": "array", "items": {"type": "string"}, "description": "Optional list of namespaces."},
				"exclude_namespaces": {"type": "array", "items": {"type": "string"}, "description": "Optional namespaces to exclude."},
				"application": {"type": "string", "description": "Optional application filter."},
				"applications": {"type": "array", "items": {"type": "string"}, "description": "Optional list of application names."},
				"kind": {"type": "string", "description": "Optional Kubernetes Kind filter (e.g. Pod, Rollout, Certificate, ScaledObject)."},
				"kinds": {"type": "array", "items": {"type": "string"}, "description": "Optional list of Kubernetes Kinds/CRDs to filter simultaneously (e.g. [\"Certificate\", \"HTTPRoute\"])."},
				"api_version": {"type": "string", "description": "Optional Kubernetes apiVersion filter to disambiguate same-Kind CRDs (e.g. postgresql.cnpg.io/v1 or cert-manager.io/v1)."},
				"group": {"type": "string", "description": "Optional Kubernetes API group filter (e.g. cert-manager.io, gateway.networking.k8s.io)."},
				"crd": {"type": "string", "description": "Optional CRD shorthand filter: Kind, group, apiVersion, or Kind@apiVersion (e.g. Cluster@postgresql.cnpg.io/v1)."},
				"signals": {"type": "array", "items": {"type": "string", "enum": ["k8s_event", "k8s_resource", "log", "metric", "trace", "alert", "rollout", "anomaly"]}, "description": "Optional signal kind filters."},
				"min_severity": {"type": "string", "enum": ["info", "warning", "error", "critical"], "description": "Minimum severity level."},
				"search": {"type": "string", "description": "Optional Query Horizon DSL or free-text search (e.g. ns:commerce reason:OOMKilled)."},
				"cel_expression": {"type": "string", "description": "Optional boolean CEL expression evaluated against buffered stream records (supports CRD spec/status/conditions/annotations)."},
				"window_seconds": {"type": "integer", "minimum": 10, "maximum": 3600, "description": "Optional lookback window in seconds."},
				"limit": {"type": "integer", "minimum": 1, "maximum": 500, "default": 50}
			},
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			filter := buildMCPStreamFilter(in)
			limit := int32(min(max(in.uint32("limit"), 1), 500))
			if _, exists := in["limit"]; !exists {
				limit = 50
			}
			res, err := streamClient.GetStreamSnapshot(ctx, connect.NewRequest(&streamv1.GetStreamSnapshotRequest{
				SavedQueryId: strings.TrimSpace(in.string("saved_query_id")),
				Filter:       filter,
				Limit:        limit,
			}))
			if err != nil {
				return nil, fmt.Errorf("query stream: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func tailStreamTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "tail_stream",
		Title:       "Stream live fleet events & anomalies with resumable cursor",
		Scope:       ScopeRead,
		Description: "Tail live real-time Kubernetes events, CRD transitions, logs, metrics, traces, alerts, and surfaced anomalies from the Paprika Stream Engine using a saved_query_id and/or inline filters. Dynamically attaches lightweight CRD watchers on matching clusters while tailing. Pass the returned next_sequence as after_sequence on consecutive calls for lossless continuous streaming with zero missed records.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"saved_query_id": {"type": "string", "description": "Optional saved stream query ID from list_saved_stream_queries to stream. Inline filters below narrow the saved query."},
				"after_sequence": {"oneOf": [{"type": "integer", "minimum": 0}, {"type": "string"}], "description": "Monotonic sequence cursor returned as next_sequence by a previous tail_stream or query_stream call (0 starts from current head or snapshot)."},
				"wait_seconds": {"type": "integer", "minimum": 0, "maximum": 25, "default": 5, "description": "Maximum seconds to wait for live incoming matching records (returns early once a live burst arrives or max_records is reached)."},
				"max_records": {"type": "integer", "minimum": 1, "maximum": 200, "default": 50, "description": "Maximum records returned in one tail batch."},
				"include_snapshot": {"type": "boolean", "default": false, "description": "When true and after_sequence is 0, seeds recent matching buffered records before streaming live arrivals."},
				"cluster": {"type": "string", "description": "Optional cluster filter."},
				"clusters": {"type": "array", "items": {"type": "string"}, "description": "Optional list of clusters."},
				"namespace": {"type": "string", "description": "Optional namespace filter."},
				"namespaces": {"type": "array", "items": {"type": "string"}, "description": "Optional list of namespaces."},
				"exclude_namespaces": {"type": "array", "items": {"type": "string"}, "description": "Optional namespaces to exclude."},
				"application": {"type": "string", "description": "Optional application filter."},
				"applications": {"type": "array", "items": {"type": "string"}, "description": "Optional list of applications."},
				"kind": {"type": "string", "description": "Optional Kubernetes Kind/CRD filter."},
				"kinds": {"type": "array", "items": {"type": "string"}, "description": "Optional list of Kubernetes Kinds/CRDs."},
				"api_version": {"type": "string", "description": "Optional Kubernetes apiVersion filter (e.g. cert-manager.io/v1)."},
				"group": {"type": "string", "description": "Optional Kubernetes API group filter."},
				"crd": {"type": "string", "description": "Optional CRD shorthand (e.g. Certificate@cert-manager.io/v1)."},
				"signals": {"type": "array", "items": {"type": "string", "enum": ["k8s_event", "k8s_resource", "log", "metric", "trace", "alert", "rollout", "anomaly"]}},
				"min_severity": {"type": "string", "enum": ["info", "warning", "error", "critical"]},
				"search": {"type": "string", "description": "Optional Query Horizon DSL or free-text search."}
			},
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			afterSeq, err := parseMCPSequenceArg(in, "after_sequence")
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			waitSec := int32(5)
			if _, exists := in["wait_seconds"]; exists {
				waitSec = int32(min(in.uint32("wait_seconds"), 25))
			}
			maxRecs := int32(50)
			if _, exists := in["max_records"]; exists {
				maxRecs = int32(min(max(in.uint32("max_records"), 1), 200))
			}
			res, err := streamClient.TailStream(ctx, connect.NewRequest(&streamv1.TailStreamRequest{
				SavedQueryId:    strings.TrimSpace(in.string("saved_query_id")),
				Filter:          buildMCPStreamFilter(in),
				AfterSequence:   afterSeq,
				WaitSeconds:     waitSec,
				MaxRecords:      maxRecs,
				IncludeSnapshot: in.bool("include_snapshot"),
			}))
			if err != nil {
				return nil, fmt.Errorf("tail stream: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func listSavedStreamQueriesTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "list_saved_stream_queries",
		Title:       "List saved Stream queries & reusable views",
		Scope:       ScopeRead,
		Description: "List reusable saved stream filters/views persisted on Paprika (shared across the Stream console and MCP) that can be executed directly with query_stream(saved_query_id=...) or streamed live with tail_stream(saved_query_id=...).",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"tag": {"type": "string", "description": "Optional tag filter (e.g. canary, crd, security)."},
				"pinned_only": {"type": "boolean", "default": false, "description": "When true, return only pinned quick-access queries."},
				"search": {"type": "string", "description": "Optional substring search across ID, name, description, tags, kinds, and DSL."}
			},
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			res, err := streamClient.ListSavedQueries(ctx, connect.NewRequest(&streamv1.ListSavedQueriesRequest{
				Tag:        strings.TrimSpace(in.string("tag")),
				PinnedOnly: in.bool("pinned_only"),
				Search:     strings.TrimSpace(in.string("search")),
			}))
			if err != nil {
				return nil, fmt.Errorf("list saved stream queries: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func upsertSavedStreamQueryTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return Tool{
		Name:        "upsert_saved_stream_query",
		Title:       "Save or update a reusable Stream filter/query",
		Scope:       ScopeWrite,
		Description: "Create or update a named, reusable stream filter/view persisted for both Stream console users and MCP agents. Set watch_background=true to keep lightweight PartialObjectMetadata watchers warm for any CRD referenced by this query across matching clusters.",
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"id": {"type": "string", "description": "Optional stable slug ID (lowercase letters, digits, '-', '_'). Omit to auto-generate from name."},
				"name": {"type": "string", "minLength": 1, "description": "Human-readable name for the saved view."},
				"description": {"type": "string", "description": "Optional explanation of when operators or agents should use this query."},
				"tags": {"type": "array", "items": {"type": "string"}, "description": "Optional categorization tags (e.g. [\"crd\", \"tls\", \"canary\"])."},
				"pinned": {"type": "boolean", "default": false, "description": "Pin this view to the quick-access bar in the Stream console."},
				"watch_background": {"type": "boolean", "default": false, "description": "Keep lightweight CRD metadata informers attached in the background on matching clusters so live queries and tails are warm immediately."},
				"hot_window_seconds": {"type": "integer", "minimum": 0, "maximum": 86400, "description": "Optional preferred hot horizon window (seconds) when opened in the console."},
				"cluster": {"type": "string"},
				"clusters": {"type": "array", "items": {"type": "string"}},
				"namespace": {"type": "string"},
				"namespaces": {"type": "array", "items": {"type": "string"}},
				"exclude_namespaces": {"type": "array", "items": {"type": "string"}},
				"application": {"type": "string"},
				"applications": {"type": "array", "items": {"type": "string"}},
				"kind": {"type": "string"},
				"kinds": {"type": "array", "items": {"type": "string"}},
				"api_version": {"type": "string"},
				"group": {"type": "string"},
				"crd": {"type": "string"},
				"signals": {"type": "array", "items": {"type": "string", "enum": ["k8s_event", "k8s_resource", "log", "metric", "trace", "alert", "rollout", "anomaly"]}},
				"min_severity": {"type": "string", "enum": ["info", "warning", "error", "critical"]},
				"search": {"type": "string", "description": "Query Horizon DSL or free-text search."}
			},
			"required": ["name"],
			"additionalProperties": false
		}`),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
			in, err := decodeArgs(args)
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			q := &streamv1.SavedStreamQuery{
				Id:               strings.TrimSpace(in.string("id")),
				Name:             strings.TrimSpace(in.string("name")),
				Description:      strings.TrimSpace(in.string("description")),
				Tags:             parseMCPStringList(in, "", "tags"),
				Pinned:           in.bool("pinned"),
				WatchBackground:  in.bool("watch_background"),
				HotWindowSeconds: int32(min(in.uint32("hot_window_seconds"), 86400)),
				Filter:           buildMCPStreamFilter(in),
			}
			res, err := streamClient.UpsertSavedQuery(ctx, connect.NewRequest(&streamv1.UpsertSavedQueryRequest{
				Query: q,
			}))
			if err != nil {
				return nil, fmt.Errorf("upsert saved stream query: %w", err)
			}
			return res.Msg, nil
		},
	}
}

func deleteSavedStreamQueryTool(streamClient streamv1connect.StreamServiceClient) Tool {
	return singleIDStreamTool(
		"delete_saved_stream_query",
		"Delete a saved Stream filter/query",
		ScopeWrite,
		"Delete an existing saved stream query by query_id.",
		"query_id",
		"Saved stream query ID to remove.",
		func(ctx context.Context, id string) (any, error) {
			res, err := streamClient.DeleteSavedQuery(ctx, connect.NewRequest(&streamv1.DeleteSavedQueryRequest{
				QueryId: id,
			}))
			if err != nil {
				return nil, fmt.Errorf("delete saved stream query: %w", err)
			}
			return res.Msg, nil
		},
	)
}

func buildMCPStreamFilter(in toolArgs) *streamv1.StreamFilter {
	filter := &streamv1.StreamFilter{
		Search:            appendMCPCRDDSLTokens(strings.TrimSpace(in.string("search")), in),
		CelExpression:     strings.TrimSpace(in.string("cel_expression")),
		MinSeverity:       parseMCPStreamSeverity(in.string("min_severity")),
		WindowSeconds:     int32(min(in.uint32("window_seconds"), 3600)),
		Clusters:          parseMCPStringList(in, "cluster", "clusters"),
		Namespaces:        parseMCPStringList(in, "namespace", "namespaces"),
		ExcludeNamespaces: parseMCPStringList(in, "", "exclude_namespaces"),
		Applications:      parseMCPStringList(in, "application", "applications"),
		Kinds:             parseMCPStringList(in, "kind", "kinds"),
		ApiVersions:       parseMCPStringList(in, "api_version", "api_versions"),
		ApiGroups:         parseMCPStringList(in, "group", "api_groups"),
		Signals:           parseMCPStreamSignals(in),
	}
	return filter
}

func parseMCPStringList(in toolArgs, singleKey, listKey string) []string {
	var out []string
	if singleKey != "" {
		if v := strings.TrimSpace(in.string(singleKey)); v != "" {
			out = append(out, v)
		}
	}
	if listKey == "" {
		return out
	}
	raw, ok := in[listKey].([]any)
	if !ok {
		return out
	}
	for _, item := range raw {
		if s, okStr := item.(string); okStr {
			if clean := strings.TrimSpace(s); clean != "" {
				out = append(out, clean)
			}
		}
	}
	return out
}

func parseMCPSequenceArg(in toolArgs, key string) (uint64, error) {
	raw, exists := in[key]
	if !exists || raw == nil {
		return 0, nil
	}
	switch v := raw.(type) {
	case float64:
		if v < 0 {
			return 0, fmt.Errorf("%s must be non-negative", key)
		}
		return uint64(v), nil
	case string:
		clean := strings.TrimSpace(v)
		if clean == "" {
			return 0, nil
		}
		n, err := strconv.ParseUint(clean, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid %s %q: %w", key, clean, err)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("invalid %s type", key)
	}
}

func appendMCPCRDDSLTokens(base string, in toolArgs) string {
	crd := strings.TrimSpace(in.string("crd"))
	if crd == "" {
		return base
	}
	tok := "crd:" + crd
	if base == "" {
		return tok
	}
	return base + " " + tok
}

func parseMCPStreamSignals(in toolArgs) []streamv1.StreamSignalKind {
	rawSignals, ok := in["signals"].([]any)
	if !ok {
		return nil
	}
	var out []streamv1.StreamSignalKind
	for _, item := range rawSignals {
		if s, okStr := item.(string); okStr {
			if sig := parseMCPStreamSignal(s); sig != streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_UNSPECIFIED {
				out = append(out, sig)
			}
		}
	}
	return out
}

func parseMCPStreamSeverity(raw string) streamv1.StreamSeverity {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "info":
		return streamv1.StreamSeverity_STREAM_SEVERITY_INFO
	case "warning", "warn":
		return streamv1.StreamSeverity_STREAM_SEVERITY_WARNING
	case "error":
		return streamv1.StreamSeverity_STREAM_SEVERITY_ERROR
	case "critical":
		return streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL
	default:
		return streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED
	}
}

func parseMCPStreamSignal(raw string) streamv1.StreamSignalKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "k8s_event":
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_EVENT
	case "k8s_resource":
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE
	case "log":
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_LOG
	case "metric":
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_METRIC
	case "trace":
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_TRACE
	case "alert":
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ALERT
	case "rollout":
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ROLLOUT
	case "anomaly":
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ANOMALY
	default:
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_UNSPECIFIED
	}
}
