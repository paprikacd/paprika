package mcp

import (
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// optedOutRPCs lists every RPC deliberately not exposed over MCP, with the
// reason. Adding an RPC to api.proto without registering a tool or adding it
// here fails this test on purpose. Reasons are specific to each RPC: either
// it is reachable through a merged tool, it is server-streaming (incompatible
// with request/response tool calls), it is deliberately withheld as too
// broad or dangerous to expose, or it is too narrow to earn its own schema
// budget alongside the read/write tools that already cover the operational
// surface. The four mutating exclusions repeat the spec's Exclusions table
// verbatim (docs/superpowers/specs/2026-09-11-mcp-server-design.md).
//
// GetResourceTreeDetailed, GetResourceLogs, and GetStepLogs are NOT listed
// here even though they are also reachable through a merged tool
// (get_resource_tree's detailed parameter, get_logs's kind parameter): they
// are already present in readToolRPCs, so the coverage loop marks them
// covered before optedOutRPCs is ever consulted. Listing them here too would
// just be dead weight.
var optedOutRPCs = map[string]string{
	// Compute inventory and drill-down are currently console surfaces.
	"ListCompute":   "Runtime and provider inventory for the Compute console; it has no dedicated MCP tool contract.",
	"GetComputePod": "Pod details for the Compute console, including container logs and trace links; it has no dedicated MCP tool contract.",

	// --- mutating: deliberately withheld (spec Exclusions table) ---
	"ApplyBundle":        "Applies an arbitrary manifest bundle. Effectively unbounded write access to the fleet; no useful scope boundary can be drawn around it.",
	"ApplyResourcePatch": "Arbitrary patch against an arbitrary resource. Same objection.",
	"SyncResources":      "Bulk multi-resource sync with a blast radius that is hard to preview, making the two-phase confirmation summary untrustworthy.",
	"IgnoreDriftedField": "Durably suppresses drift detection. A configuration-governance decision that should be made by a human in the console, not inferred by a model from a log line.",

	// --- server-streaming: incompatible with request/response tool calls ---
	"StreamResourceLogs":   "server-streaming RPC; MCP tool calls are request/response. get_logs wraps GetResourceLogs/GetStepLogs with a required tail limit instead.",
	"StreamPipelineEvents": "server-streaming RPC; MCP tool calls are request/response. get_pipeline_run covers pipeline execution inspection.",
	"StreamFleetEvents":    "server-streaming RPC; MCP tool calls are request/response. list_applications, get_application, list_releases, and get_system_status cover fleet state inspection.",
	"ValidatePipelineYAML": "read-only Pipeline-as-Code YAML validation and DAG wave preview for the console YAML editor; not an investigative fleet MCP tool.",
	"ApplyPipelineYAML":    "mutating Pipeline-as-Code YAML create/update with explicit dry-run diff preview; deliberately owned by console and CLI human authoring flows.",

	// --- reachable through a merged tool ---
	"ListStages":     "Application.stages is already embedded in get_application's response; a separate stage listing duplicates it.",
	"ListGateStatus": "Application.gates is already embedded in get_application's response; a separate gate-status listing duplicates it.",
	"GetResource":    "a single resource node is already reachable inside get_resource_tree's returned tree; no standalone fetch is needed.",

	// --- ListApplications: corrected per Task 10 brief ---
	"ListApplications": "no pagination on ListApplicationsRequest; list_applications is backed by QueryApplications instead.",

	// --- too narrow / overlapping: admin & config objects outside the
	// operational (fleet health / delivery) read surface the tool set targets ---
	"ListPolicies":            "static policy configuration listing (name/severity/action); not fleet runtime state, too narrow to justify a schema budget.",
	"ListApplicationSets":     "ApplicationSet is a fleet-templating admin object, not runtime delivery state; too narrow to justify a schema budget.",
	"GetApplicationSet":       "single-record form of ListApplicationSets; same admin-object reasoning.",
	"ListNotificationConfigs": "notification-routing configuration, unrelated to fleet health investigation; too narrow to justify a schema budget.",

	// --- too narrow: internal plumbing / rendering helpers ---
	"ResolveSource": "internal source-resolution helper used by the render/apply pipeline; takes an arbitrary spec_json blob and has no standalone investigative use case.",
	"Render":        "renders a manifest preview from arbitrary spec_json/values_json bytes; an internal templating passthrough, too narrow to justify a schema budget.",

	// --- too narrow: duplicated by richer tool responses ---
	"ListAnalysisRuns": "Argo Rollouts AnalysisRun detail is already summarized in Application.analysis_results and Rollout.analysis_checks; too narrow to justify a separate tool.",
	"GetAnalysisRun":   "single-record form of ListAnalysisRuns; same reasoning.",
	"GetPipeline":      "Pipeline's steps/statuses/artifacts duplicate what get_pipeline_run's PipelineRunSummary already returns for a run; too narrow to justify a separate tool.",
	"GetArtifact":      "a single ArtifactRef plus a download_url; artifacts are already listed on the owning pipeline run, and a download link is not actionable from an MCP read tool.",
	"ListArtifacts":    "artifact refs are already reachable via the owning pipeline/pipeline run response; too narrow to justify a separate tool.",
	"GetCluster":       "single-cluster detail is already covered by list_clusters, which returns full Cluster records; too narrow to justify a separate tool.",

	// --- too narrow: discovery / introspection, not fleet state ---
	"ListInvestigatorPlugins": "static list of investigator plugin names/types; capability discovery, not fleet state, too narrow to justify a schema budget.",
	"GetAccessReport":         "names what other people did, for the console page an install admin reads before roles decide.",
	"GetMyAccess":             "answers for the console page about a person's own roles; a refused tool call already says which role it needs.",
	"GetDataSources":          "reports which observability data classes are configured; operational introspection, not investigative fleet data, too narrow to justify a schema budget.",

	// --- too narrow: overlaps existing query tools ---
	"QueryFleetMatrix":        "pivot-table rendering of the same fleet index fleet_map already exposes as a tree with facets; too narrow a marginal use case to justify a second, overlapping tool.",
	"QueryApplicationSignals": "batch (up to 100 identities) health-signal query that overlaps investigate/fleet_map's existing health surfacing; too narrow a marginal use case to justify a second, overlapping tool.",

	// --- too narrow: history/event feeds not covered by any tool ---
	"ListSourceEvents":   "recent-window feed of raw source webhook/poll events; too narrow an operational value beyond investigate/get_application to justify a schema budget.",
	"ListRolloutHistory": "historical rollout event feed; get_rollout/list_rollouts already cover current rollout state, and history is too narrow to justify a separate tool.",
	"ListPipelineRuns":   "list_pipelines and get_pipeline_run already cover pipeline discovery and single-run detail; a bare multi-run listing is too narrow to justify a separate tool.",

	// --- too narrow: single peripheral fields ---
	"GetRevisionInfo":                       "commit/build metadata for a single revision; too narrow to justify a schema budget.",
	"GetApplicationOwnership":               "single-field ownership lookup (team/contact) for an application; too narrow to justify a separate tool.",
	"GetApplicationLifecycle":               "application lifecycle metadata (created/promoted timestamps); too narrow to justify a separate tool.",
	"GetRolloutHold":                        "hold detail (held_by/expiry/reason) beyond get_rollout's paused state; too narrow a marginal use case to justify a separate tool.",
	"GetApplicationSyncWindows":             "sync-window schedule forecast and rule inspector for the console Policy tab and CLI; current sync-window status is already surfaced on get_application and has no dedicated MCP tool contract yet.",
	"GetPipelineRetryPreview":               "selected-step retry-impact preview and Kubernetes Job/Pod stop-check inspector for the console pipeline detail view and CLI; has no dedicated MCP tool contract yet.",
	"GetReleaseRollbackPlan":                "release rollback plan preview and snapshot/target binding inspector for the console release history and CLI; has no dedicated MCP tool contract yet.",
	"GetApplicationPromotion":               "promotion candidate comparison workbench read model for the console and CLI; has no dedicated MCP tool contract yet.",
	"ApproveApplicationPromotion":           "guarded human candidate promotion approval bound to sourceReleaseUID and target config hash; deliberately owned by console and CLI human review flows.",
	"RetryApplicationPromotionVerification": "guarded candidate verification retry (max 32 attempts) bound to sourceReleaseUID and target config hash; deliberately owned by console and CLI review flows.",
	"GetFleetDriftReview":                   "bounded fleet-wide drift review matrix, field-diff classifier, and cross-fleet recurrence aggregator for the console Sync & Diff workbench and CLI; single-app drift investigation is already surfaced via investigate.",
	"GetRolloutDecisionEvidence":            "typed rollout gate evidence ledger and durable decision receipts inspector for the console rollout detail view and CLI; current rollout state is already surfaced via get_rollout.",
	"GetDeploymentPreflight":                "read-only target-aware deployment plan, operation capability matrix, local policy, and authorized dryRun=All admission inspector for the console Preflight workbench and CLI; has no dedicated MCP tool contract yet.",
	"GetArtifactComposer":                   "read-only shared artifact identity and target-manifest composer projection for the console Artifact workbench and CLI; has no dedicated MCP tool contract yet.",
	"ReviewArtifactPublication":             "read-only pre-publication validation and review token generator for versioned inline artifacts; deliberately owned by console and CLI human publication review flows.",
	"PublishVersionedArtifact":              "guarded immutable ConfigMap snapshot and Application inline artifact publication bound to a reviewed token, UID, and resourceVersion; deliberately owned by console and CLI human publication flows.",
	"GetDeploymentExecutionJournal":         "read-only durable causal deployment execution journal, completeness window, recorder gaps, and retention-aware resource reference inspector for the console Journal workbench and CLI; has no dedicated MCP tool contract yet.",
	"ListReleaseTrainPlans":                 "project-scoped list of saved multi-application version-set plans for the console Release Trains workbench and CLI; has no dedicated MCP tool contract yet.",
	"GetReleaseTrainPlan":                   "read-only pinned multi-application version-set plan evaluation, drift detection, and RollingSync owner context for the console Release Trains workbench and CLI; has no dedicated MCP tool contract yet.",
	"ReviewReleaseTrainPlan":                "read-only draft version-set review, compatibility validation, and constituent blocker evaluation for the console Release Trains workbench and CLI; has no dedicated MCP tool contract yet.",
	"SaveReleaseTrainPlan":                  "project-scoped durable version-set plan save and stale-pin revision refresh bound to expected_revision; deliberately owned by console and CLI human release planning flows.",
	"ListRunbookChecklists":                 "project-scoped list of durable evidence-linked investigation checklists for the console Runbook tab and CLI; has no dedicated MCP tool contract yet.",
	"GetRunbookChecklist":                   "read-only evidence-linked checklist detail and staleness evaluation for the console Runbook tab and CLI; has no dedicated MCP tool contract yet.",
	"SaveRunbookChecklist":                  "durable versioned runbook checklist status, evidence attachment, and operator attestation mutation bound to expected_revision; deliberately owned by console and CLI human investigation flows.",
	"RunChecklistDiagnosticRead":            "bounded, read-only investigator diagnostic read triggered explicitly from a runbook checklist step; fleet MCP already exposes investigate directly.",
	"GetClusterCapacityScenarios":           "read-only historical saturation and bounded capacity scenario planner for the console cluster detail view and CLI; has no dedicated MCP tool contract yet.",
	"ListInvestigationCasebooks":            "project-scoped list of saved immutable investigation casebooks for the console Casebook tab and CLI; has no dedicated MCP tool contract yet.",
	"GetInvestigationCasebook":              "read-only immutable investigation casebook capture, evidence manifest, and editable notes inspector for the console Casebook tab and CLI; has no dedicated MCP tool contract yet.",
	"CreateInvestigationCasebook":           "durable immutable investigation evidence capture saved to a project-scoped ConfigMap; deliberately owned by console and CLI human investigation flows.",
	"SaveInvestigationCasebookNotes":        "versioned editable casebook note and narrative mutation bound to expected_revision without modifying immutable captures; deliberately owned by console and CLI human investigation flows.",
	"CompareCasebookWithCurrent":            "read-only separate live observation comparison against a saved casebook using the caller's own source permissions; fleet MCP already exposes investigate directly.",
	"GetIncidentReplay":                     "read-only paused-first incident timeline replay backed by immutable casebook captures with distinct occurrence, collector-observed, and Paprika receipt clocks for the console Replay tab and CLI; has no dedicated MCP tool contract yet.",
	"ListWorkflowActions":                   "read-only typed workflow action catalogue and honest adapter capability discovery for the console Action Definition workbench and CLI; has no dedicated MCP tool contract yet.",
	"GetWorkflowAction":                     "read-only typed workflow action contract, immutable published versions, and active draft inspector for the console Action Definition workbench and CLI; has no dedicated MCP tool contract yet.",
	"SaveWorkflowActionDraft":               "durable mutable workflow action draft save guarded by expected_revision without modifying immutable published versions; deliberately owned by console and CLI authoring flows.",
	"PublishWorkflowActionVersion":          "guarded immutable workflow action version publication with SHA-256 contract digest and strict schema/adapter validation; deliberately owned by console and CLI human publication flows.",
	"TestWorkflowActionFixture":             "read-only strictly stubbed workflow action fixture test runner that verifies inputs, connections, preconditions, and output bindings with production calls blocked; deliberately owned by console and CLI authoring flows.",
	"ListWorkflowRuns":                      "read-only list of durable workflow runs with pinned versions, fence epochs, and active wait counts for the console Runs workspace and CLI; has no dedicated MCP tool contract yet.",
	"GetWorkflowRun":                        "read-only durable workflow run state, 4-tier execution identities, 3-valued branch decisions, fan-in states, waits, replay plan, and #246 journal projection for the console Runs workspace and CLI; has no dedicated MCP tool contract yet.",
	"CreateWorkflowRun":                     "mutating durable workflow trigger submission with source-event deduplication, incident coalescing, and resource concurrency enforcement; deliberately owned by workflow controllers, console, and CLI.",
	"HoldWorkflowRun":                       "mutating workflow scheduling pause stopping new step dispatch without modifying active waits or completed history; deliberately owned by console and CLI operator controls.",
	"ResumeWorkflowRun":                     "mutating workflow scheduling resume from persisted decisions without reissuing completed calls; deliberately owned by console and CLI operator controls.",
	"ResumeWorkflowWait":                    "mutating single-use resumable wait token consumption guarded by monotonic worker fence epochs; deliberately owned by console, CLI, and external event receivers.",
	"CancelWorkflowRun":                     "mutating workflow run cancellation that records in-flight operations and uncertain outcomes separately from rollback or compensation; deliberately owned by console and CLI operator controls.",

	// --- observability management: console-surface RPCs ---
	"ListObservabilityProviders": "provider inventory for the console's observability management page; the observability gateway's own MCP surface already exposes list_observability_providers as an observe-scoped tool backed by the same CRs.",
	"GetObservabilityUsage":      "gateway tool-call counters for the console's usage board; operational introspection, not investigative fleet data, too narrow to justify a schema budget.",

	// --- observability provider library: console onboarding surface ---
	"ListObservabilityProviderTypes": "connector catalog metadata for the console's provider library browser; the observability gateway's own MCP surface already exposes the same catalog through its describe tool, so the fleet surface need not duplicate connector vocabulary.",
	"GetObservabilityProviderType":   "single catalog entry (config schema, onboarding steps, probe shape) for the console's provider wizard; the gateway's describe tool already serves connector vocabulary to MCP clients, too narrow to justify a second surface.",
	"ValidateObservabilityProvider":  "preflight probe that posts a config and an optional raw credential document to the gateway; the fleet MCP surface is read-only fleet data and must never carry credential material, so this stays a console-only RPC.",
	"CreateObservabilityProvider":    "mutating control-plane write (ObservabilityProvider CR plus credential Secret); MCP write tools act on pipeline resources, not observability control-plane config, which the console's authorized onboarding flow owns.",
}

// toolRPCs merges readToolRPCs and writeToolRPCs. They are declared
// separately, one per tool file, because a single package-level identifier
// cannot be declared in two files.
func toolRPCs() map[string][]string {
	merged := make(map[string][]string, len(readToolRPCs)+len(writeToolRPCs))
	for name, rpcs := range readToolRPCs {
		merged[name] = rpcs
	}
	for name, rpcs := range writeToolRPCs {
		merged[name] = rpcs
	}
	return merged
}

// TestEveryProtoRPCIsExposedOrOptedOut enumerates every RPC declared in
// api.proto and asserts that each one is either exposed as an MCP tool
// (derived from the actual registered tools, never a hand-written list) or
// explicitly opted out with a stated reason. This is the standing guard
// against the audit-classifier failure mode: an RPC added to the proto with
// no decision made about it fails the build, rather than being silently
// dropped.
func TestEveryProtoRPCIsExposedOrOptedOut(t *testing.T) {
	data, err := os.ReadFile("../../../proto/paprika/v1/api.proto")
	require.NoError(t, err)
	// Only PaprikaService is a tool surface. The satellite link is an
	// agent-facing RPC on its own service with its own credential, so no MCP
	// tool can reach it and opting it out here would imply a decision that does
	// not exist.
	serviceRE := regexp.MustCompile(`(?ms)^service PaprikaService \{.*?^\}`)
	service := serviceRE.FindString(string(data))
	require.NotEmpty(t, service, "no PaprikaService block parsed from api.proto")

	re := regexp.MustCompile(`(?m)^\s+rpc\s+([A-Za-z]+)\s*\(`)
	matches := re.FindAllStringSubmatch(service, -1)
	require.NotEmpty(t, matches)

	r := NewRegistry()
	require.NoError(t, RegisterReadTools(r))
	require.NoError(t, RegisterWriteTools(r))

	merged := toolRPCs()
	covered := map[string]bool{}
	for _, tool := range r.All() {
		for _, rpc := range merged[tool.Name] {
			covered[rpc] = true
		}
	}

	for _, m := range matches {
		name := m[1]
		t.Run(name, func(t *testing.T) {
			if covered[name] {
				return
			}
			reason, ok := optedOutRPCs[name]
			assert.True(t, ok,
				"%s is neither exposed as a tool nor opted out: register a tool "+
					"or add it to optedOutRPCs with a reason", name)
			assert.NotEmpty(t, reason, "%s needs a stated reason", name)
		})
	}
}
