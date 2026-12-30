package apiserver

import (
	"maps"

	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	"github.com/benebsworth/paprika/internal/intelligence"
)

func toProtoTemporalSystemAtlas(a *intelligence.TemporalSystemAtlas) *intelligencev1.TemporalSystemAtlas {
	nodes := make([]*intelligencev1.AtlasServiceNode, 0, len(a.Nodes))
	for i := range a.Nodes {
		nodes = append(nodes, toProtoAtlasNode(&a.Nodes[i]))
	}
	edges := make([]*intelligencev1.AtlasDependencyEdge, 0, len(a.Edges))
	for i := range a.Edges {
		e := &a.Edges[i]
		edges = append(edges, &intelligencev1.AtlasDependencyEdge{
			EdgeId:          e.EdgeID,
			FromServiceId:   e.FromServiceID,
			ToServiceId:     e.ToServiceID,
			Kind:            string(e.Kind),
			LineStyle:       e.LineStyle,
			Label:           e.Label,
			TelemetryState:  string(e.TelemetryState),
			ChangeStatus:    e.ChangeStatus,
			SourceIdentity:  e.SourceIdentity,
			WindowSummary:   e.WindowSummary,
			CohortScope:     e.CohortScope,
			CoverageSummary: e.CoverageSummary,
			Hypothetical:    e.Hypothetical,
		})
	}
	markers := make([]*intelligencev1.AtlasTimeLensMarker, 0, len(a.TimeMarkers))
	for i := range a.TimeMarkers {
		m := &a.TimeMarkers[i]
		markers = append(markers, &intelligencev1.AtlasTimeLensMarker{
			MarkerId:        m.MarkerID,
			TimeLabel:       m.TimeLabel,
			TimestampUnixMs: unixMsOrZero(m.Timestamp),
			Title:           m.Title,
			Detail:          m.Detail,
			IsSnapshot:      m.IsSnapshot,
		})
	}
	return &intelligencev1.TemporalSystemAtlas{
		AtlasId:             a.AtlasID,
		IncidentCaseId:      a.IncidentCaseID,
		Scope:               toProtoIncidentScope(&a.Scope),
		Mode:                string(a.Mode),
		SelectedTimeLabel:   a.SelectedTimeLabel,
		SelectedIdentityId:  a.SelectedIdentityID,
		HypotheticalOverlay: a.HypotheticalOverlay,
		Headline:            a.Headline,
		CoverageNote:        a.CoverageNote,
		Nodes:               nodes,
		Edges:               edges,
		TimeMarkers:         markers,
		BeforeAfterComparison: &intelligencev1.AtlasWindowComparison{
			BeforeLabel:         a.BeforeAfterComparison.BeforeLabel,
			AfterLabel:          a.BeforeAfterComparison.AfterLabel,
			ChangedRevisions:    a.BeforeAfterComparison.ChangedRevisions,
			NewlyObservedIds:    a.BeforeAfterComparison.NewlyObservedIDs,
			MissingTelemetryIds: a.BeforeAfterComparison.MissingTelemetry,
			PersistingEdgeCount: a.BeforeAfterComparison.PersistingEdgeCnt,
		},
		WorkflowBoundaryNote:   a.WorkflowBoundaryNote,
		ScenarioBoundaryNote:   a.ScenarioBoundaryNote,
		MissingTelemetryNotice: a.MissingTelemetryNotice,
	}
}

func toProtoAtlasNode(n *intelligence.AtlasServiceNode) *intelligencev1.AtlasServiceNode {
	cohorts := make([]*intelligencev1.AtlasRevisionCohort, 0, len(n.Cohorts))
	for i := range n.Cohorts {
		c := &n.Cohorts[i]
		cohorts = append(cohorts, &intelligencev1.AtlasRevisionCohort{
			Revision:      c.Revision,
			Cohort:        c.Cohort,
			TrafficPct:    c.TrafficPct,
			LatencyP95:    c.LatencyP95,
			LatencyUnit:   c.LatencyUnit,
			ErrorRate_5Xx: c.ErrorRate5xx,
			ErrorRateUnit: c.ErrorRateUnit,
			PoolSummary:   c.PoolSummary,
			WaitSummary:   c.WaitSummary,
		})
	}
	return &intelligencev1.AtlasServiceNode{
		ServiceId:      n.ServiceID,
		Name:           n.Name,
		DomainGroup:    n.DomainGroup,
		Environment:    n.Environment,
		Cluster:        n.Cluster,
		OwnerTeam:      n.OwnerTeam,
		TelemetryState: string(n.TelemetryState),
		TelemetryNote:  n.TelemetryNote,
		ActiveRevision: n.ActiveRevision,
		Cohorts:        cohorts,
		PrimaryReading: n.PrimaryReading,
		X:              n.X,
		Y:              n.Y,
	}
}

func toProtoRecoveryTarget(t *intelligence.RecoveryTargetIdentity) *intelligencev1.RecoveryTargetIdentity {
	return &intelligencev1.RecoveryTargetIdentity{
		Cluster:          t.Cluster,
		Namespace:        t.Namespace,
		Kind:             t.Kind,
		Name:             t.Name,
		Uid:              t.UID,
		ResourceRevision: t.ResourceRevision,
		ReleaseRevision:  t.ReleaseRevision,
	}
}

func toProtoRecoveryRehearsal(ws *intelligence.RecoveryRehearsalWorkspace) *intelligencev1.RecoveryRehearsalWorkspace {
	observed := make(map[string]string, len(ws.ObservedSummary))
	maps.Copy(observed, ws.ObservedSummary)
	candidates := make([]*intelligencev1.RecoveryCandidatePlan, 0, len(ws.Candidates))
	for i := range ws.Candidates {
		candidates = append(candidates, toProtoRecoveryCandidate(&ws.Candidates[i]))
	}
	checks := make([]*intelligencev1.RecoveryScenarioCheckResult, 0, len(ws.FixtureScenarioChecks))
	for i := range ws.FixtureScenarioChecks {
		ch := &ws.FixtureScenarioChecks[i]
		checks = append(checks, &intelligencev1.RecoveryScenarioCheckResult{
			ScenarioId: ch.ScenarioID,
			Title:      ch.Title,
			Passed:     ch.Passed,
			Summary:    ch.Summary,
		})
	}
	return &intelligencev1.RecoveryRehearsalWorkspace{
		IncidentCaseId:        ws.IncidentCaseID,
		Scope:                 toProtoIncidentScope(&ws.Scope),
		ObservedSummary:       observed,
		Candidates:            candidates,
		SelectedPlanId:        ws.SelectedPlanID,
		EffectDispatched:      ws.EffectDispatched,
		NoMutationNotice:      ws.NoMutationNotice,
		DirectionNotice:       ws.DirectionNotice,
		HandoffNotice:         ws.HandoffNotice,
		CapacityNotice:        ws.CapacityNotice,
		PreflightNotice:       ws.PreflightNotice,
		FixtureScenarioChecks: checks,
	}
}

func toProtoRecoveryCandidate(c *intelligence.RecoveryCandidatePlan) *intelligencev1.RecoveryCandidatePlan {
	diff := make([]*intelligencev1.RecoveryManifestDiffLine, 0, len(c.ManifestDiff))
	for i := range c.ManifestDiff {
		d := &c.ManifestDiff[i]
		diff = append(diff, &intelligencev1.RecoveryManifestDiffLine{Key: d.Key, Before: d.Before, After: d.After})
	}
	assumptions := make([]*intelligencev1.RecoveryAssumption, 0, len(c.Assumptions))
	for i := range c.Assumptions {
		a := &c.Assumptions[i]
		assumptions = append(assumptions, &intelligencev1.RecoveryAssumption{
			AssumptionId:   a.AssumptionID,
			Summary:        a.Summary,
			State:          a.State,
			ResolvingCheck: a.ResolvingCheck,
			EvidenceSource: a.EvidenceSource,
		})
	}
	return &intelligencev1.RecoveryCandidatePlan{
		PlanId:                c.PlanID,
		BranchCode:            c.BranchCode,
		Title:                 c.Title,
		Kind:                  string(c.Kind),
		IncidentCaseId:        c.IncidentCaseID,
		PlanVersion:           c.PlanVersion,
		PlanHash:              c.PlanHash,
		ChangeSummary:         c.ChangeSummary,
		ChangeScope:           c.ChangeScope,
		Target:                toProtoRecoveryTarget(&c.Target),
		AdmissionEvidence:     c.AdmissionEvidence,
		PreflightNotice:       c.PreflightNotice,
		CapacityNotice:        c.CapacityNotice,
		ManifestDiff:          diff,
		Prerequisites:         c.Prerequisites,
		Assumptions:           assumptions,
		VerificationSequence:  c.VerificationSequence,
		ExpectedDirection:     c.ExpectedDirection,
		ExpectedCondition:     c.ExpectedCondition,
		OpenQuestion:          c.OpenQuestion,
		Compatible:            c.Compatible,
		IncompatibilityReason: c.IncompatibilityReason,
	}
}

func toProtoSpecialistWorkStream(st *intelligence.SpecialistWorkStream) *intelligencev1.SpecialistWorkStream {
	return &intelligencev1.SpecialistWorkStream{
		StreamId:           st.StreamID,
		Role:               st.Role,
		TaskTitle:          st.TaskTitle,
		LinkedAgentTaskId:  st.LinkedAgentTaskID,
		LinkedRunId:        st.LinkedRunID,
		State:              string(st.State),
		OutputEvidenceId:   st.OutputEvidenceID,
		OutputSummary:      st.OutputSummary,
		SourceIdentity:     st.SourceIdentity,
		QueriesUsed:        st.QueriesUsed,
		QueryBudgetLimit:   st.QueryBudgetLimit,
		InFlightPreserved:  st.InFlightPreserved,
		UncertainEffectIds: st.UncertainEffectIDs,
		AvailableActions:   st.AvailableActions,
		Namespace:          st.Namespace,
		Project:            st.Project,
		X:                  st.X,
		Y:                  st.Y,
	}
}

func toProtoAgentOpsBoard(b *intelligence.AgentOpsSupervisionBoard) *intelligencev1.AgentOpsSupervisionBoard {
	streams := make([]*intelligencev1.SpecialistWorkStream, 0, len(b.Streams))
	for i := range b.Streams {
		streams = append(streams, toProtoSpecialistWorkStream(&b.Streams[i]))
	}
	conflicts := make([]*intelligencev1.AgentEvidenceConflict, 0, len(b.Conflicts))
	for i := range b.Conflicts {
		c := &b.Conflicts[i]
		conflicts = append(conflicts, &intelligencev1.AgentEvidenceConflict{
			ConflictId:          c.ConflictID,
			Title:               c.Title,
			Description:         c.Description,
			LeftStreamId:        c.LeftStreamID,
			LeftLabel:           c.LeftLabel,
			RightStreamId:       c.RightStreamID,
			RightLabel:          c.RightLabel,
			Status:              c.Status,
			ComparisonTaskId:    c.ComparisonTaskID,
			SourceReceiptStatus: c.SourceReceiptStatus,
			ResolutionSummary:   c.ResolutionSummary,
			AffectedMetricRows:  c.AffectedMetricRows,
		})
	}
	return &intelligencev1.AgentOpsSupervisionBoard{
		BoardId:                  b.BoardID,
		IncidentCaseId:           b.IncidentCaseID,
		Objective:                b.Objective,
		Scope:                    toProtoIncidentScope(&b.Scope),
		SnapshotLabel:            b.SnapshotLabel,
		RunState:                 b.RunState,
		LeadingHypothesisSummary: b.LeadingHypothesisSummary,
		QueryBudgetUsed:          b.QueryBudgetUsed,
		QueryBudgetLimit:         b.QueryBudgetLimit,
		ContinuationCount:        b.ContinuationCount,
		SelectedWorkItemId:       b.SelectedWorkItemID,
		Streams:                  streams,
		Conflicts:                conflicts,
		Evaluation: &intelligencev1.AgentOpsEvaluationMetrics{
			OperatorCorrectionBurdenScore: b.Evaluation.OperatorCorrectionBurdenScore,
			EvidenceRetrievalClicks:       b.Evaluation.EvidenceRetrievalClicks,
			UnresolvedConflictCount:       b.Evaluation.UnresolvedConflictCount,
			GraphPositionStabilityValid:   b.Evaluation.GraphPositionStabilityValid,
		},
		BudgetNotice:   b.BudgetNotice,
		ConflictNotice: b.ConflictNotice,
	}
}

func toProtoPrecedentCase(p *intelligence.PrecedentCaseRecord) *intelligencev1.PrecedentCaseRecord {
	return &intelligencev1.PrecedentCaseRecord{
		CaseId:               p.CaseID,
		ClusterName:          p.ClusterName,
		Application:          p.Application,
		Status:               p.Status,
		ChangeSummary:        p.ChangeSummary,
		ApplicationWait:      p.ApplicationWait,
		DatabaseSummary:      p.DatabaseSummary,
		AffectedCohort:       p.AffectedCohort,
		RecordedOutcome:      p.RecordedOutcome,
		SourceCaptureId:      p.SourceCaptureID,
		EvidenceCompleteness: p.EvidenceCompleteness,
		AnalogyStrength:      string(p.AnalogyStrength),
		SimilarityScore:      p.SimilarityScore,
		MatchReasons:         p.MatchReasons,
		MaterialDifferences:  p.MaterialDifferences,
		RecheckToday:         p.RecheckToday,
		InterventionReceipt:  p.InterventionReceipt,
		ConfigDiffSummary:    p.ConfigDiffSummary,
	}
}

func toProtoIncidentMemoryWorkspace(ws *intelligence.IncidentMemoryWorkspace) *intelligencev1.IncidentMemoryWorkspace {
	counts := make(map[string]int32, len(ws.ClusterCounts))
	maps.Copy(counts, ws.ClusterCounts)
	precedents := make([]*intelligencev1.PrecedentCaseRecord, 0, len(ws.RetrievedPrecedents))
	for i := range ws.RetrievedPrecedents {
		precedents = append(precedents, toProtoPrecedentCase(&ws.RetrievedPrecedents[i]))
	}
	return &intelligencev1.IncidentMemoryWorkspace{
		CurrentCaseId:       ws.CurrentCaseID,
		Scope:               toProtoIncidentScope(&ws.Scope),
		Headline:            ws.Headline,
		ClusterCounts:       counts,
		CurrentFingerprint:  toProtoPrecedentCase(&ws.CurrentFingerprint),
		RetrievedPrecedents: precedents,
		SelectedPrecedentId: ws.SelectedPrecedentID,
		ExcludedCount:       ws.ExcludedCount,
		Quality: &intelligencev1.IncidentMemoryQualityMetrics{
			EvaluatedCandidates:       ws.Quality.EvaluatedCandidates,
			ExcludedUnauthorizedCount: ws.Quality.ExcludedUnauthorizedCount,
			MissedDifferencesCount:    ws.Quality.MissedDifferencesCount,
			HindsightLeakageCount:     ws.Quality.HindsightLeakageCount,
			ContrastInc219VsInc187Ok:  ws.Quality.ContrastINC219vsINC187OK,
		},
		NonPredictionNotice:     ws.NonPredictionNotice,
		AuthorizationFilterNote: ws.AuthorizationFilterNote,
	}
}

func toProtoAgentOpsSteeringOutcomes(outcomes []steeringOutcome) []*intelligencev1.AgentOpsSteeringOutcome {
	out := make([]*intelligencev1.AgentOpsSteeringOutcome, 0, len(outcomes))
	for _, outcome := range outcomes {
		out = append(out, &intelligencev1.AgentOpsSteeringOutcome{
			StreamId: outcome.streamID,
			Title:    outcome.title,
			Changed:  outcome.changed,
			Message:  outcome.message,
		})
	}
	return out
}
