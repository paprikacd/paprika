package mcp

import "github.com/benebsworth/paprika/internal/api/auth"

// ToolPermission returns the permission an agent tool needs, on either MCP
// surface. Registry.Register refuses a tool that has none.
//
// The scope an agent was granted is checked first and is separate: it says what
// the person let the agent do, while the permission says what the person may do.
func ToolPermission(name string) (auth.Permission, bool) {
	p, ok := toolPermissions[name]
	return p, ok
}

var toolPermissions = map[string]auth.Permission{
	// Fleet: applications.
	"fleet_map":              auth.PermissionApplicationsView,
	"fleet_status":           auth.PermissionApplicationsView,
	"get_application":        auth.PermissionApplicationsView,
	"get_application_health": auth.PermissionApplicationsView,
	"get_connection":         auth.PermissionApplicationsView,
	"get_pipeline_run":       auth.PermissionApplicationsView,
	"get_resource_tree":      auth.PermissionApplicationsView,
	"get_rollout":            auth.PermissionApplicationsView,
	"get_system_health":      auth.PermissionApplicationsView,
	"investigate":            auth.PermissionApplicationsView,
	"list_applications":      auth.PermissionApplicationsView,
	"list_pipelines":         auth.PermissionApplicationsView,
	"list_releases":          auth.PermissionApplicationsView,
	"list_rollouts":          auth.PermissionApplicationsView,
	"open_fleet":             auth.PermissionApplicationsView,
	"query_cost":             auth.PermissionApplicationsView,
	"search_mentions":        auth.PermissionApplicationsView,
	"get_logs":               auth.PermissionApplicationsLogs,
	"list_clusters":          auth.PermissionClustersView,
	"sync_application":       auth.PermissionApplicationsSync,
	"retry_step":             auth.PermissionApplicationsSync,
	"cancel_pipeline":        auth.PermissionApplicationsSync,
	"restart_workload":       auth.PermissionApplicationsRestart,
	"scale_workload":         auth.PermissionApplicationsRestart,
	"skip_step":              auth.PermissionPipelinesEdit,
	"approve_gate":           auth.PermissionGatesApprove,
	"reject_gate":            auth.PermissionGatesApprove,
	"rollback_release":       auth.PermissionReleasesRollback,
	"promote_rollout":        auth.PermissionRolloutsControl,
	"abort_rollout":          auth.PermissionRolloutsControl,
	"hold_rollout":           auth.PermissionRolloutsControl,
	"resume_rollout":         auth.PermissionRolloutsControl,

	// Fleet: workloads.
	"list_workloads":      auth.PermissionWorkloadsView,
	"get_workload":        auth.PermissionWorkloadsView,
	"create_workload":     auth.PermissionWorkloadsRun,
	"create_workload_run": auth.PermissionWorkloadsRun,
	"terminate_workload":  auth.PermissionWorkloadsRun,

	// Fleet: live stream and flight recorder.
	"get_incident_capsule":         auth.PermissionStreamView,
	"get_recording_trigger_schema": auth.PermissionStreamView,
	"get_rollout_guardian":         auth.PermissionStreamView,
	"list_incident_capsules":       auth.PermissionStreamView,
	"list_recording_triggers":      auth.PermissionStreamView,
	"list_saved_stream_queries":    auth.PermissionStreamView,
	"query_stream":                 auth.PermissionStreamView,
	"tail_stream":                  auth.PermissionStreamView,
	"test_recording_trigger":       auth.PermissionStreamView,
	"delete_recording_trigger":     auth.PermissionStreamManage,
	"delete_saved_stream_query":    auth.PermissionStreamManage,
	"trigger_flight_capture":       auth.PermissionStreamManage,
	"upsert_recording_trigger":     auth.PermissionStreamManage,
	"upsert_saved_stream_query":    auth.PermissionStreamManage,
	"override_wave_breaker":        auth.PermissionRolloutsOverride,

	// Observe: signals from connected providers.
	"describe_provider_type":       auth.PermissionProvidersView,
	"get_observability_provider":   auth.PermissionProvidersView,
	"list_observability_providers": auth.PermissionProvidersView,
	"list_provider_types":          auth.PermissionProvidersView,
	"validate_provider":            auth.PermissionProvidersView,
	"get_metric_metadata":          auth.PermissionSignalsQuery,
	"list_label_names":             auth.PermissionSignalsQuery,
	"list_label_values":            auth.PermissionSignalsQuery,
	"list_metric_names":            auth.PermissionSignalsQuery,
	"list_metric_series":           auth.PermissionSignalsQuery,
	"list_trace_services":          auth.PermissionSignalsQuery,
	"query_dashboard":              auth.PermissionSignalsQuery,
	"query_logs":                   auth.PermissionSignalsQuery,
	"query_metrics":                auth.PermissionSignalsQuery,
	"query_records":                auth.PermissionSignalsQuery,
	"query_traces":                 auth.PermissionSignalsQuery,
	"render_chart":                 auth.PermissionSignalsQuery,
	"render_dashboard":             auth.PermissionSignalsQuery,

	// Observe: dashboards, saved queries, alerts and chart events.
	"convert_dashboard":           auth.PermissionDashboardsView,
	"get_dashboard":               auth.PermissionDashboardsView,
	"get_dashboard_revision":      auth.PermissionDashboardsView,
	"get_insights_schema":         auth.PermissionDashboardsView,
	"get_saved_query":             auth.PermissionDashboardsView,
	"get_starter":                 auth.PermissionDashboardsView,
	"list_alert_instances":        auth.PermissionDashboardsView,
	"list_alert_rules":            auth.PermissionDashboardsView,
	"list_application_dashboards": auth.PermissionDashboardsView,
	"list_dashboard_revisions":    auth.PermissionDashboardsView,
	"list_dashboards":             auth.PermissionDashboardsView,
	"list_events":                 auth.PermissionDashboardsView,
	"list_insights_providers":     auth.PermissionDashboardsView,
	"list_saved_queries":          auth.PermissionDashboardsView,
	"list_starters":               auth.PermissionDashboardsView,
	"plan_dashboards":             auth.PermissionDashboardsView,
	"validate_dashboard":          auth.PermissionDashboardsView,
	"apply_dashboards":            auth.PermissionDashboardsEdit,
	"create_dashboard":            auth.PermissionDashboardsEdit,
	"create_saved_query":          auth.PermissionDashboardsEdit,
	"patch_dashboard":             auth.PermissionDashboardsEdit,
	"patch_saved_query":           auth.PermissionDashboardsEdit,
	"release_dashboard":           auth.PermissionDashboardsEdit,
	"restore_dashboard_revision":  auth.PermissionDashboardsEdit,
	"update_dashboard":            auth.PermissionDashboardsEdit,
	"update_saved_query":          auth.PermissionDashboardsEdit,
}
