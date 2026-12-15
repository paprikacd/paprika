package apiserver

import (
	"context"
	"strings"

	"connectrpc.com/connect"

	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	"github.com/benebsworth/paprika/internal/intelligence"
)

// CompileMissionDashboard discovers live ObservabilityProvider CRs and capabilities for an investigation objective
// and compiles a canonical editable dashboard draft without auto-saving (#274).
func (s *IntelligenceServer) CompileMissionDashboard(
	ctx context.Context,
	req *connect.Request[intelligencev1.CompileMissionDashboardRequest],
) (*connect.Response[intelligencev1.CompileMissionDashboardResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	proj := strings.TrimSpace(req.Msg.GetProject())
	if authErr := s.authorizeIntelligenceRead(ctx, ns, proj); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	snap := s.loadIntelligenceFleetSnapshot(ctx, ns, proj)
	plan := buildLiveMissionDashboard(
		&snap,
		req.Msg.GetObjective(),
		req.Msg.GetRequestedCapabilities(),
		req.Msg.GetAvailableProviders(),
		s.now().UTC(),
	)
	return connect.NewResponse(&intelligencev1.CompileMissionDashboardResponse{
		Plan: toProtoMissionDashboardPlan(&plan),
	}), nil
}

// GetResilienceRiskWorkspace ranks emerging resilience concerns from live cluster, rollout, and application state (#275).
func (s *IntelligenceServer) GetResilienceRiskWorkspace(
	ctx context.Context,
	req *connect.Request[intelligencev1.GetResilienceRiskWorkspaceRequest],
) (*connect.Response[intelligencev1.GetResilienceRiskWorkspaceResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	proj := strings.TrimSpace(req.Msg.GetProject())
	if authErr := s.authorizeIntelligenceRead(ctx, ns, proj); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	snap := s.loadIntelligenceFleetSnapshot(ctx, ns, proj)
	ws := buildLiveResilienceWorkspace(&snap, s.now().UTC())
	return connect.NewResponse(&intelligencev1.GetResilienceRiskWorkspaceResponse{
		Workspace: toProtoResilienceRiskWorkspace(&ws),
	}), nil
}

// GetAIWorkloadTraceFixture returns persisted live AI workload traces or an explicit uninstrumented state (#276).
func (s *IntelligenceServer) GetAIWorkloadTraceFixture(
	ctx context.Context,
	req *connect.Request[intelligencev1.GetAIWorkloadTraceFixtureRequest],
) (*connect.Response[intelligencev1.GetAIWorkloadTraceFixtureResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	proj := strings.TrimSpace(req.Msg.GetProject())
	if authErr := s.authorizeIntelligenceRead(ctx, ns, proj); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	snap := s.loadIntelligenceFleetSnapshot(ctx, ns, proj)
	persisted, _ := s.loadPersistedAIWorkloadTrace(ctx, ns, proj)
	ws := buildLiveAIWorkloadTrace(&snap, persisted, s.now().UTC())
	return connect.NewResponse(&intelligencev1.GetAIWorkloadTraceFixtureResponse{
		Workspace: toProtoAIWorkloadTraceWorkspace(&ws),
	}), nil
}

func toProtoMissionDashboardPlan(p *intelligence.MissionDashboardPlan) *intelligencev1.MissionDashboardPlan {
	fields := make([]*intelligencev1.DiscoveredSourceField, 0, len(p.DiscoveredFields))
	for i := range p.DiscoveredFields {
		f := &p.DiscoveredFields[i]
		fields = append(fields, &intelligencev1.DiscoveredSourceField{
			Provider: f.Provider, FieldName: f.FieldName, Unit: f.Unit, Population: f.Population, Available: f.Available, Note: f.Note,
		})
	}
	widgets := make([]*intelligencev1.MissionWidgetDraft, 0, len(p.Widgets))
	for i := range p.Widgets {
		w := &p.Widgets[i]
		widgets = append(widgets, &intelligencev1.MissionWidgetDraft{
			WidgetId: w.WidgetID, Title: w.Title, RendererCapability: w.RendererCapability, ResponsivePriority: w.ResponsivePriority,
			QueryBinding: w.QueryBinding, Unit: w.Unit, Population: w.Population, Provenance: w.Provenance, Assumptions: w.Assumptions,
		})
	}
	repairs := make([]*intelligencev1.MissionRepairSuggestion, 0, len(p.Repairs))
	for i := range p.Repairs {
		r := &p.Repairs[i]
		repairs = append(repairs, &intelligencev1.MissionRepairSuggestion{
			IssueCode: r.IssueCode, Severity: r.Severity, Summary: r.Summary, Repair: r.Repair,
		})
	}
	return &intelligencev1.MissionDashboardPlan{
		PlanId: p.PlanID, Objective: p.Objective, Scope: toProtoIncidentScope(&p.Scope), WindowSummary: p.WindowSummary,
		DraftOnly: p.DraftOnly, AutoSaved: p.AutoSaved, SupportedCapabilities: p.SupportedCapabilities,
		DiscoveredFields: fields, Widgets: widgets, Repairs: repairs,
		Evaluation: &intelligencev1.MissionEvaluationMetrics{
			CompletenessScore: p.Evaluation.CompletenessScore, BindingCorrectnessScore: p.Evaluation.BindingCorrectnessScore, CorrectionEffortEdits: p.Evaluation.CorrectionEffortEdits,
		},
		ApplySaveNotice: p.ApplySaveNotice,
	}
}

func toProtoResilienceRiskWorkspace(ws *intelligence.ResilienceRiskWorkspace) *intelligencev1.ResilienceRiskWorkspace {
	concerns := make([]*intelligencev1.ResilienceRiskConcern, 0, len(ws.Concerns))
	for i := range ws.Concerns {
		c := &ws.Concerns[i]
		concerns = append(concerns, &intelligencev1.ResilienceRiskConcern{
			ConcernId: c.ConcernID, Rank: c.Rank, RiskClass: c.RiskClass, EpistemicKind: c.EpistemicKind, Title: c.Title,
			TargetResource: c.TargetResource, SourceOwner: c.SourceOwner, CoverageSummary: c.CoverageSummary,
			FreshnessSeconds: c.FreshnessSeconds, RankingRationale: c.RankingRationale,
			SupportingEvidence: c.SupportingEvidence, ContradictingEvidence: c.ContradictingEvidence,
			ProposedExperiment: c.ProposedExperiment, TargetBoundPlanRef: c.TargetBoundPlanRef, AutonomousActionPolicy: c.AutonomousActionPolicy,
		})
	}
	return &intelligencev1.ResilienceRiskWorkspace{
		WorkspaceId: ws.WorkspaceID, Scope: toProtoIncidentScope(&ws.Scope), Concerns: concerns,
		Evaluation: &intelligencev1.ResilienceEvaluationMetrics{
			EvaluatedScenarios: ws.Evaluation.EvaluatedScenarios, FalseAlarmRate: ws.Evaluation.FalseAlarmRate,
			UsefulLeadTimeMinutes: ws.Evaluation.UsefulLeadTimeMinutes, OperatorBurdenScore: ws.Evaluation.OperatorBurdenScore,
			VerifiedExperimentsCount: ws.Evaluation.VerifiedExperimentsCount,
		},
		CapacityOwnerNotice: ws.CapacityOwnerNotice, PreflightOwnerNotice: ws.PreflightOwnerNotice,
		NoAutoRemediationNotice: ws.NoAutoRemediationNotice, AutonomousDispatchBlocked: ws.AutonomousDispatchBlocked,
	}
}

func toProtoAIWorkloadTraceWorkspace(ws *intelligence.AIWorkloadTraceWorkspace) *intelligencev1.AIWorkloadTraceWorkspace {
	spans := make([]*intelligencev1.AIWorkloadSpan, 0, len(ws.Spans))
	for i := range ws.Spans {
		sp := &ws.Spans[i]
		spans = append(spans, &intelligencev1.AIWorkloadSpan{
			SpanId: sp.SpanID, ParentSpanId: sp.ParentSpanID, StageKind: sp.StageKind, Name: sp.Name,
			ModelRevision: sp.ModelRevision, PromptRevision: sp.PromptRevision, ServingRevision: sp.ServingRevision,
			LatencyMs: sp.LatencyMs, LatencyUnit: sp.LatencyUnit, UsageAvailable: sp.UsageAvailable,
			InputTokens: sp.InputTokens, OutputTokens: sp.OutputTokens, BilledCostUsd: sp.BilledCostUSD,
			CostAvailable: sp.CostAvailable, EvalAvailable: sp.EvalAvailable, EvalScore: sp.EvalScore, EvalLabel: sp.EvalLabel, Status: sp.Status,
		})
	}
	cohorts := make([]*intelligencev1.AIWorkloadCohortComparison, 0, len(ws.CohortComparisons))
	for i := range ws.CohortComparisons {
		ch := &ws.CohortComparisons[i]
		cohorts = append(cohorts, &intelligencev1.AIWorkloadCohortComparison{
			CohortLabel: ch.CohortLabel, PromptRevision: ch.PromptRevision, ModelRevision: ch.ModelRevision,
			RequestCount: ch.RequestCount, LatencyP95Ms: ch.LatencyP95Ms, AvgCostUsd: ch.AvgCostUSD,
			CostCoveragePct: ch.CostCoveragePct, EvalScoreAvg: ch.EvalScoreAvg, EvalCoveragePct: ch.EvalCoveragePct, CompatibleCohort: ch.CompatibleCohort,
		})
	}
	return &intelligencev1.AIWorkloadTraceWorkspace{
		TraceId: ws.TraceID, Application: ws.Application, Scope: toProtoIncidentScope(&ws.Scope),
		TotalLatencyMs: ws.TotalLatencyMs, BilledCostUsd: ws.BilledCostUSD, CostAvailable: ws.CostAvailable,
		EvalScore: ws.EvalScore, EvalAvailable: ws.EvalAvailable, Spans: spans, CohortComparisons: cohorts,
		PrivacyPolicy: &intelligencev1.AIWorkloadPrivacyPolicy{
			RawPromptsCaptured: ws.PrivacyPolicy.RawPromptsCaptured, MetadataOnlySufficient: ws.PrivacyPolicy.MetadataOnlySufficient,
			RetentionDays: ws.PrivacyPolicy.RetentionDays, PiiRedactionPolicy: ws.PrivacyPolicy.PIIRedactionPolicy, MaxSpansPerTrace: ws.PrivacyPolicy.MaxSpansPerTrace,
		},
		AdapterGaps: ws.AdapterGaps, PrivacyNotice: ws.PrivacyNotice, MissingMetricNote: ws.MissingMetricNote,
	}
}
