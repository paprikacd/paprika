package apiserver

import (
	"fmt"
	"slices"
	"strings"
	"time"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	observabilityv1alpha1 "github.com/benebsworth/paprika/api/observability/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/dataprovider"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/intelligence"
)

var liveSupportedMissionCapabilities = []string{
	"timeseries", "stat", "bar", "table", "gauge", "heatmap",
	"trace_waterfall", "diff_ledger", "log-list", "slo-summary",
}

func buildLiveMissionDashboard(
	snap *intelligenceFleetSnapshot,
	objective string,
	requestedCaps, explicitProviders []string,
	now time.Time,
) intelligence.MissionDashboardPlan {
	obj := firstNonEmpty(strings.TrimSpace(objective), "Investigate service latency and release health")
	promRef, tempoRef, lokiRef := classifyLiveProviders(snap.Providers, explicitProviders)

	appLabel := "all applications"
	scopeApp := ""
	if len(snap.Apps) > 0 {
		scopeApp = snap.Apps[0].Name
		appLabel = snap.Apps[0].Name
	}

	fields, repairs := buildLiveMissionFieldsAndRepairs(promRef, tempoRef, lokiRef, appLabel, requestedCaps)
	widgets := buildLiveMissionWidgets(promRef, tempoRef, lokiRef, appLabel)

	availableCount := 1 // paprika.diff is always available from control plane
	for _, ref := range []string{promRef, tempoRef, lokiRef} {
		if ref != "" {
			availableCount++
		}
	}
	completeness := float64(availableCount) / 4.0

	return intelligence.MissionDashboardPlan{
		PlanID:                "mission-draft-" + firstNonEmpty(scopeApp, snap.Namespace, "fleet"),
		Objective:             obj,
		Scope:                 liveScopeFor(snap, scopeApp),
		WindowSummary:         fmt.Sprintf("Trailing 1h live window · %d configured provider(s)", len(snap.Providers)),
		DraftOnly:             true,
		AutoSaved:             false,
		SupportedCapabilities: slices.Clone(liveSupportedMissionCapabilities),
		DiscoveredFields:      fields,
		Widgets:               widgets,
		Repairs:               repairs,
		Evaluation: intelligence.MissionEvaluationMetrics{
			CompletenessScore:       completeness,
			BindingCorrectnessScore: 1.0,
			CorrectionEffortEdits:   clampIntToInt32Local(len(repairs)),
		},
		ApplySaveNotice: intelligence.MissionApplySaveNotice,
		GeneratedAt:     now.UTC(),
	}
}

func classifyLiveProviders(providers []observabilityv1alpha1.ObservabilityProvider, explicit []string) (promRef, tempoRef, lokiRef string) {
	for _, raw := range explicit {
		assignProviderByHint(strings.TrimSpace(raw), &promRef, &tempoRef, &lokiRef)
	}
	for i := range providers {
		assignProviderByType(&providers[i], &promRef, &tempoRef, &lokiRef)
	}
	return promRef, tempoRef, lokiRef
}

func hasAnySubstring(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func assignProviderByHint(raw string, promRef, tempoRef, lokiRef *string) {
	lower := strings.ToLower(raw)
	switch {
	case *promRef == "" && hasAnySubstring(lower, "prom", "metric"):
		*promRef = raw
	case *tempoRef == "" && hasAnySubstring(lower, "tempo", "trace", "xray"):
		*tempoRef = raw
	case *lokiRef == "" && hasAnySubstring(lower, "loki", "log"):
		*lokiRef = raw
	}
}

func assignProviderByType(p *observabilityv1alpha1.ObservabilityProvider, promRef, tempoRef, lokiRef *string) {
	ref := p.Namespace + "/" + p.Name
	switch strings.ToLower(p.Spec.Type) {
	case "prometheus", "cloudwatch-metrics", "gcp-monitoring", "vultr-monitoring":
		if *promRef == "" {
			*promRef = ref
		}
	case "tempo", "xray":
		if *tempoRef == "" {
			*tempoRef = ref
		}
	case "loki", "cloudwatch-logs", "gcp-logging":
		if *lokiRef == "" {
			*lokiRef = ref
		}
	}
}

func buildLiveMissionFieldsAndRepairs(promRef, tempoRef, lokiRef, appLabel string, requestedCaps []string) ([]intelligence.DiscoveredSourceField, []intelligence.MissionRepairSuggestion) {
	fields := []intelligence.DiscoveredSourceField{
		{
			Provider:   firstNonEmpty(promRef, "unconfigured"),
			FieldName:  "http_request_duration_seconds",
			Unit:       "s",
			Population: appLabel,
			Available:  promRef != "",
			Note:       availabilityNote(promRef, "Metrics provider"),
		},
		{
			Provider:   firstNonEmpty(tempoRef, "unconfigured"),
			FieldName:  "trace.span.duration_ms",
			Unit:       "ms",
			Population: appLabel,
			Available:  tempoRef != "",
			Note:       availabilityNote(tempoRef, "Trace provider"),
		},
		{
			Provider:   firstNonEmpty(lokiRef, "unconfigured"),
			FieldName:  "container.error_logs",
			Unit:       "entries/min",
			Population: appLabel,
			Available:  lokiRef != "",
			Note:       availabilityNote(lokiRef, "Log provider"),
		},
		{
			Provider:   "paprika.control-plane",
			FieldName:  "application.release_revisions",
			Unit:       "events",
			Population: appLabel,
			Available:  true,
			Note:       "Always available from live Application and Release CRs",
		},
	}

	var repairs []intelligence.MissionRepairSuggestion
	if promRef == "" {
		repairs = append(repairs, intelligence.MissionRepairSuggestion{
			IssueCode: "missing_source",
			Severity:  "warning",
			Summary:   "No metrics ObservabilityProvider is configured in this cluster.",
			Repair:    "Create a Prometheus or cloud metrics ObservabilityProvider under Observability to bind live latency and error-rate widgets.",
		})
	}
	if tempoRef == "" {
		repairs = append(repairs, intelligence.MissionRepairSuggestion{
			IssueCode: "missing_source",
			Severity:  "warning",
			Summary:   "No trace ObservabilityProvider is configured; trace waterfall panels cannot query live spans.",
			Repair:    "Connect a Tempo or X-Ray ObservabilityProvider to enable span waterfalls.",
		})
	}
	if lokiRef == "" {
		repairs = append(repairs, intelligence.MissionRepairSuggestion{
			IssueCode: "missing_source",
			Severity:  "warning",
			Summary:   "No log ObservabilityProvider is configured; log correlation panels are omitted rather than zero-filled.",
			Repair:    "Connect a Loki, CloudWatch Logs, or GCP Logging ObservabilityProvider.",
		})
	}
	for _, capName := range requestedCaps {
		trimmed := strings.TrimSpace(capName)
		if trimmed != "" && !containsStringFold(liveSupportedMissionCapabilities, trimmed) {
			repairs = append(repairs, intelligence.MissionRepairSuggestion{
				IssueCode: "unsupported_capability",
				Severity:  "blocker",
				Summary:   fmt.Sprintf("Requested renderer capability %q is not supported by Insights native renderer.", trimmed),
				Repair:    "Replace with a supported canonical renderer (timeseries, stat, table, gauge, heatmap, trace_waterfall, or diff_ledger).",
			})
		}
	}
	return fields, repairs
}

func availabilityNote(ref, label string) string {
	if ref == "" {
		return label + " not configured in cluster"
	}
	return "Discovered live ObservabilityProvider " + ref
}

func buildLiveMissionWidgets(promRef, tempoRef, lokiRef, appLabel string) []intelligence.MissionWidgetDraft {
	widgets := []intelligence.MissionWidgetDraft{
		{
			WidgetID:           "w-release-ledger",
			Title:              "Recent release & sync state — " + appLabel,
			RendererCapability: "diff_ledger",
			ResponsivePriority: "primary",
			QueryBinding:       fmt.Sprintf("paprika.releases(application=%q)", appLabel),
			Unit:               "revisions",
			Population:         appLabel,
			Provenance:         "paprika.control-plane",
			Assumptions:        []string{"Backed by live Application and Release CRs"},
		},
	}
	if promRef != "" {
		widgets = append(widgets, intelligence.MissionWidgetDraft{
			WidgetID:           "w-latency-p95",
			Title:              "Request latency p95 — " + appLabel,
			RendererCapability: "timeseries",
			ResponsivePriority: "primary",
			QueryBinding:       fmt.Sprintf(`histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service=%q}[5m])))`, appLabel),
			Unit:               "s",
			Population:         appLabel,
			Provenance:         promRef,
			Assumptions:        []string{"Adjust metric name or label matcher to match your service's Prometheus instrumentation"},
		})
	}
	if tempoRef != "" {
		widgets = append(widgets, intelligence.MissionWidgetDraft{
			WidgetID:           "w-trace-waterfall",
			Title:              "Slowest request traces — " + appLabel,
			RendererCapability: "trace_waterfall",
			ResponsivePriority: "secondary",
			QueryBinding:       fmt.Sprintf(`{ resource.service.name = %q && duration > 250ms }`, appLabel),
			Unit:               "ms",
			Population:         appLabel,
			Provenance:         tempoRef,
			Assumptions:        []string{"Requires OpenTelemetry trace instrumentation on the target service"},
		})
	}
	if lokiRef != "" {
		widgets = append(widgets, intelligence.MissionWidgetDraft{
			WidgetID:           "w-error-logs",
			Title:              "Error logs — " + appLabel,
			RendererCapability: "log-list",
			ResponsivePriority: "inspector",
			QueryBinding:       fmt.Sprintf(`{app=%q} |= "error"`, appLabel),
			Unit:               "entries",
			Population:         appLabel,
			Provenance:         lokiRef,
			Assumptions:        []string{"Log stream label matcher may be customized before saving"},
		})
	}
	return widgets
}

func buildLiveResilienceWorkspace(snap *intelligenceFleetSnapshot, now time.Time) intelligence.ResilienceRiskWorkspace {
	nowUTC := now.UTC()
	concerns := make([]intelligence.ResilienceRiskConcern, 0, len(snap.Apps)+len(snap.Clusters)+len(snap.Rollouts))

	concerns = append(concerns, buildAppResilienceConcerns(snap.Apps, snap.Releases)...)
	concerns = append(concerns, buildClusterResilienceConcerns(snap.Clusters)...)
	concerns = append(concerns, buildRolloutResilienceConcerns(snap.Rollouts)...)

	// Sort observed degradations ahead of inferred risks, then assign 1-based ranks.
	slices.SortStableFunc(concerns, func(a, b intelligence.ResilienceRiskConcern) int {
		if a.EpistemicKind == b.EpistemicKind {
			return strings.Compare(a.TargetResource, b.TargetResource)
		}
		if a.EpistemicKind == "observed_degradation" {
			return -1
		}
		return 1
	})
	for i := range concerns {
		concerns[i].Rank = clampIntToInt32Local(i + 1)
	}
	if concerns == nil {
		concerns = []intelligence.ResilienceRiskConcern{}
	}

	evaluated := len(snap.Apps) + len(snap.Clusters) + len(snap.Rollouts)
	return intelligence.ResilienceRiskWorkspace{
		WorkspaceID: "resilience-live-" + firstNonEmpty(snap.Namespace, "fleet"),
		Scope:       liveScopeFor(snap, ""),
		Concerns:    concerns,
		Evaluation: intelligence.ResilienceEvaluationMetrics{
			EvaluatedScenarios:       clampIntToInt32Local(evaluated),
			FalseAlarmRate:           0,
			UsefulLeadTimeMinutes:    0,
			OperatorBurdenScore:      0,
			VerifiedExperimentsCount: 0,
		},
		CapacityOwnerNotice:       dataprovider.CapacityAssumptionNotice + " " + dataprovider.CapacitySchedulabilityNotice,
		PreflightOwnerNotice:      engine.DeploymentPreflightPointInTimeNotice,
		NoAutoRemediationNotice:   intelligence.ResilienceNoAutoRemediationNotice,
		AutonomousDispatchBlocked: true,
		EvaluatedAt:               nowUTC,
	}
}

func buildAppResilienceConcerns(apps []pipelinesv1alpha1.Application, releases []pipelinesv1alpha1.Release) []intelligence.ResilienceRiskConcern {
	var out []intelligence.ResilienceRiskConcern
	for i := range apps {
		app := &apps[i]
		target := fmt.Sprintf("Application/%s/%s", app.Namespace, app.Name)
		if app.Status.Phase == pipelinesv1alpha1.ApplicationDegraded || app.Status.Phase == pipelinesv1alpha1.ApplicationFailed {
			supporting := []string{fmt.Sprintf("Live phase: %s (health: %s)", app.Status.Phase, firstNonEmpty(string(app.Status.Health), "Unknown"))}
			if app.Status.LastReleaseError != "" {
				supporting = append(supporting, "Last release error: "+app.Status.LastReleaseError)
			}
			out = append(out, intelligence.ResilienceRiskConcern{
				ConcernID:              fmt.Sprintf("risk-app-health-%s-%s", app.Namespace, app.Name),
				RiskClass:              "config_drift",
				EpistemicKind:          "observed_degradation",
				Title:                  fmt.Sprintf("Application %s is %s", app.Name, app.Status.Phase),
				TargetResource:         target,
				SourceOwner:            "Application controller status",
				CoverageSummary:        "Live Kubernetes Application CR status",
				FreshnessSeconds:       30,
				RankingRationale:       "Directly observed application health degradation or release failure.",
				SupportingEvidence:     supporting,
				ContradictingEvidence:  []string{"Inspect live pod logs and resource health to isolate workload vs infrastructure causes."},
				ProposedExperiment:     "Run read-only preflight and resource tree inspection before staging recovery handoff.",
				TargetBoundPlanRef:     fmt.Sprintf("recovery-rehearsal:plan-sync-%s-%s", app.Namespace, app.Name),
				AutonomousActionPolicy: "Blocked — requires explicit operator review and target-bound dispatch",
			})
			continue
		}
		if app.Status.OutOfSync > 0 {
			out = append(out, intelligence.ResilienceRiskConcern{
				ConcernID:              fmt.Sprintf("risk-app-drift-%s-%s", app.Namespace, app.Name),
				RiskClass:              "config_drift",
				EpistemicKind:          "observed_degradation",
				Title:                  fmt.Sprintf("Application %s has %d out-of-sync resource(s)", app.Name, app.Status.OutOfSync),
				TargetResource:         target,
				SourceOwner:            "#236 drift engine",
				CoverageSummary:        "Live desired vs observed manifest diff",
				FreshnessSeconds:       60,
				RankingRationale:       "Unreconciled manifest drift increases blast radius on the next deployment.",
				SupportingEvidence:     []string{fmt.Sprintf("OutOfSync resources: %d", app.Status.OutOfSync)},
				ContradictingEvidence:  []string{"Current health remains " + firstNonEmpty(string(app.Status.Health), "Unknown")},
				ProposedExperiment:     "Inspect live drift diff with paprika apps drift " + app.Name + ".",
				TargetBoundPlanRef:     fmt.Sprintf("recovery-rehearsal:plan-sync-%s-%s", app.Namespace, app.Name),
				AutonomousActionPolicy: "Blocked — requires explicit operator approval",
			})
		}
		if findPreviousHealthyRelease(app, releases) == nil && app.Status.ReleaseRef != "" {
			out = append(out, intelligence.ResilienceRiskConcern{
				ConcernID:              fmt.Sprintf("risk-no-rollback-%s-%s", app.Namespace, app.Name),
				RiskClass:              "recovery_readiness",
				EpistemicKind:          "inferred_risk",
				Title:                  fmt.Sprintf("Application %s has no prior completed rollback release", app.Name),
				TargetResource:         target,
				SourceOwner:            "Release inventory",
				CoverageSummary:        "Live Release CR history",
				FreshnessSeconds:       60,
				RankingRationale:       "Without a prior completed Release snapshot, rollback requires a forward Git revert.",
				SupportingEvidence:     []string{"Active release: " + app.Status.ReleaseRef, "Prior completed releases found: 0"},
				ContradictingEvidence:  []string{"Application is currently " + firstNonEmpty(string(app.Status.Phase), "Unknown")},
				ProposedExperiment:     "Verify Git revert workflow before promoting the next breaking change.",
				TargetBoundPlanRef:     target,
				AutonomousActionPolicy: "Blocked — advisory readiness check only",
			})
		}
	}
	return out
}

func buildClusterResilienceConcerns(clusters []clustersv1alpha1.Cluster) []intelligence.ResilienceRiskConcern {
	var out []intelligence.ResilienceRiskConcern
	for i := range clusters {
		cl := &clusters[i]
		target := fmt.Sprintf("Cluster/%s/%s", cl.Namespace, cl.Name)
		unreadyNodes := int32(0)
		if cl.Status.Inventory != nil && cl.Status.Inventory.NodeCount > cl.Status.Inventory.ReadyNodeCount {
			unreadyNodes = cl.Status.Inventory.NodeCount - cl.Status.Inventory.ReadyNodeCount
		}
		if cl.Status.Phase != clustersv1alpha1.ClusterPhaseUnhealthy && unreadyNodes == 0 {
			continue
		}
		title := fmt.Sprintf("Cluster %s reports phase %s", cl.Name, firstNonEmpty(string(cl.Status.Phase), "Unknown"))
		if unreadyNodes > 0 {
			title = fmt.Sprintf("Cluster %s has %d unready node(s)", cl.Name, unreadyNodes)
		}
		out = append(out, intelligence.ResilienceRiskConcern{
			ConcernID:              fmt.Sprintf("risk-cluster-%s-%s", cl.Namespace, cl.Name),
			RiskClass:              "capacity_pressure",
			EpistemicKind:          "observed_degradation",
			Title:                  title,
			TargetResource:         target,
			SourceOwner:            "Cluster health controller",
			CoverageSummary:        "Live Cluster CR health & inventory",
			FreshnessSeconds:       60,
			RankingRationale:       "Unhealthy cluster or unready nodes reduce scheduling headroom and failover margin.",
			SupportingEvidence:     []string{fmt.Sprintf("Phase: %s · Unready nodes: %d", cl.Status.Phase, unreadyNodes)},
			ContradictingEvidence:  []string{"Inspect node conditions and cluster capacity scenarios before draining workloads."},
			ProposedExperiment:     "Run paprika clusters capacity " + cl.Name + " to review headroom.",
			TargetBoundPlanRef:     target,
			AutonomousActionPolicy: "Blocked — read-only capacity inspection",
		})
	}
	return out
}

func buildRolloutResilienceConcerns(rollouts []rolloutsv1alpha1.Rollout) []intelligence.ResilienceRiskConcern {
	var out []intelligence.ResilienceRiskConcern
	for i := range rollouts {
		ro := &rollouts[i]
		if ro.Status.Phase != rolloutsv1alpha1.RolloutPhasePaused && ro.Status.Phase != rolloutsv1alpha1.RolloutPhaseDegraded && !ro.Status.Abort {
			continue
		}
		target := fmt.Sprintf("Rollout/%s/%s", ro.Namespace, ro.Name)
		out = append(out, intelligence.ResilienceRiskConcern{
			ConcernID:              fmt.Sprintf("risk-rollout-%s-%s", ro.Namespace, ro.Name),
			RiskClass:              "recovery_readiness",
			EpistemicKind:          "observed_degradation",
			Title:                  fmt.Sprintf("Rollout %s is %s (canary weight %d%%)", ro.Name, ro.Status.Phase, ro.Status.CurrentStepWeight),
			TargetResource:         target,
			SourceOwner:            "Rollout controller status",
			CoverageSummary:        "Live Rollout CR status & receipts",
			FreshnessSeconds:       30,
			RankingRationale:       "A paused or degraded rollout splits live traffic until explicitly promoted or aborted.",
			SupportingEvidence:     []string{fmt.Sprintf("Phase: %s · Canary weight: %d%% · Message: %s", ro.Status.Phase, ro.Status.CurrentStepWeight, firstNonEmpty(ro.Status.Message, "none"))},
			ContradictingEvidence:  []string{fmt.Sprintf("Stable ready replicas: %d · Canary ready replicas: %d", ro.Status.StableReadyReplicas, ro.Status.CanaryReadyReplicas)},
			ProposedExperiment:     "Inspect rollout decision evidence with paprika rollouts evidence " + ro.Name + ".",
			TargetBoundPlanRef:     fmt.Sprintf("recovery-rehearsal:plan-abort-rollout-%s-%s", ro.Namespace, ro.Name),
			AutonomousActionPolicy: "Blocked — requires explicit promote or abort decision",
		})
	}
	return out
}

func buildLiveAIWorkloadTrace(snap *intelligenceFleetSnapshot, persisted *intelligence.AIWorkloadTraceWorkspace, now time.Time) intelligence.AIWorkloadTraceWorkspace {
	if persisted != nil {
		return *persisted
	}
	_, tempoRef, _ := classifyLiveProviders(snap.Providers, nil)
	gaps := []string{
		"No persisted OpenTelemetry GenAI workload trace captures were found in this scope.",
		"Instrument AI services with OpenTelemetry GenAI semantic conventions (gen_ai.system, gen_ai.request.model, gen_ai.usage.*) and forward spans to a configured trace provider.",
	}
	if tempoRef == "" {
		gaps = append(gaps, "No trace ObservabilityProvider (Tempo or X-Ray) is configured in this cluster yet.")
	} else {
		gaps = append(gaps, fmt.Sprintf("Trace provider %s is configured; awaiting GenAI-instrumented traces.", tempoRef))
	}
	return intelligence.AIWorkloadTraceWorkspace{
		TraceID:           "",
		Application:       "",
		Scope:             liveScopeFor(snap, ""),
		TotalLatencyMs:    0,
		BilledCostUSD:     0,
		CostAvailable:     false,
		EvalScore:         0,
		EvalAvailable:     false,
		Spans:             []intelligence.AIWorkloadSpan{},
		CohortComparisons: []intelligence.AIWorkloadCohortComparison{},
		PrivacyPolicy: intelligence.AIWorkloadPrivacyPolicy{
			RawPromptsCaptured:     false,
			MetadataOnlySufficient: true,
			RetentionDays:          14,
			PIIRedactionPolicy:     "Strip raw prompts and PII at OTel collector edge before ingest",
			MaxSpansPerTrace:       64,
		},
		AdapterGaps:       gaps,
		PrivacyNotice:     intelligence.AIWorkloadPrivacyNotice,
		MissingMetricNote: intelligence.AIWorkloadMissingMetricNotice,
		CapturedAt:        now.UTC(),
	}
}
