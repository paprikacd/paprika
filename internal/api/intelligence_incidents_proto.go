package apiserver

import (
	"maps"

	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	"github.com/benebsworth/paprika/internal/intelligence"
)

func toProtoIncidentScope(sc *intelligence.IncidentScope) *intelligencev1.IncidentScope {
	return &intelligencev1.IncidentScope{
		Namespace:   sc.Namespace,
		Project:     sc.Project,
		Application: sc.Application,
		Environment: sc.Environment,
		Cluster:     sc.Cluster,
	}
}

func fromProtoIncidentScope(sc *intelligencev1.IncidentScope) intelligence.IncidentScope {
	if sc == nil {
		return intelligence.IncidentScope{}
	}
	return intelligence.IncidentScope{
		Namespace:   sc.GetNamespace(),
		Project:     sc.GetProject(),
		Application: sc.GetApplication(),
		Environment: sc.GetEnvironment(),
		Cluster:     sc.GetCluster(),
	}
}

func toProtoIncidentEvidenceRef(ev *intelligence.IncidentEvidenceRef) *intelligencev1.IncidentEvidenceRef {
	out := &intelligencev1.IncidentEvidenceRef{
		EvidenceId:          ev.EvidenceID,
		Kind:                string(ev.Kind),
		State:               string(ev.State),
		Title:               ev.Title,
		Summary:             ev.Summary,
		DisplayValue:        ev.DisplayValue,
		Unit:                ev.Unit,
		Population:          ev.Population,
		Revision:            ev.Revision,
		ObservedAtUnixMs:    unixMsOrZero(ev.ObservedAt),
		CapturedAtUnixMs:    unixMsOrZero(ev.CapturedAt),
		CasebookId:          ev.CasebookID,
		SourceQueryIdentity: ev.SourceQueryIdentity,
		Trace:               toProtoTraceDetail(ev.Trace),
		ConfigDiff:          toProtoConfigDiffDetail(ev.ConfigDiff),
		CohortComparison:    toProtoCohortComparisonDetail(ev.CohortComparison),
		QueryReceipt:        toProtoQueryReceiptDetail(ev.QueryReceipt),
	}
	return out
}

func toProtoTraceDetail(tr *intelligence.TraceEvidenceDetail) *intelligencev1.TraceEvidenceDetail {
	if tr == nil {
		return nil
	}
	segs := make([]*intelligencev1.TraceSegment, 0, len(tr.Segments))
	for i := range tr.Segments {
		seg := &tr.Segments[i]
		segs = append(segs, &intelligencev1.TraceSegment{
			SegmentId:  seg.SegmentID,
			Label:      seg.Label,
			Category:   seg.Category,
			DurationMs: seg.DurationMs,
			Unit:       seg.Unit,
			SharePct:   seg.SharePct,
		})
	}
	return &intelligencev1.TraceEvidenceDetail{
		TraceId:          tr.TraceID,
		Operation:        tr.Operation,
		Revision:         tr.Revision,
		Population:       tr.Population,
		TotalDuration:    tr.TotalDuration,
		TotalUnit:        tr.TotalUnit,
		HighlightLabel:   tr.HighlightLabel,
		HighlightValue:   tr.HighlightValue,
		HighlightUnit:    tr.HighlightUnit,
		CapturedAtUnixMs: unixMsOrZero(tr.CapturedAt),
		Segments:         segs,
		SourceProvider:   tr.SourceProvider,
		Truncated:        tr.Truncated,
		UnavailableNote:  tr.UnavailableNote,
	}
}

func toProtoConfigDiffDetail(cd *intelligence.ConfigDiffEvidenceDetail) *intelligencev1.ConfigDiffEvidenceDetail {
	if cd == nil {
		return nil
	}
	entries := make([]*intelligencev1.ConfigDiffEntry, 0, len(cd.Entries))
	for i := range cd.Entries {
		e := &cd.Entries[i]
		entries = append(entries, &intelligencev1.ConfigDiffEntry{
			Key:         e.Key,
			BeforeValue: e.BeforeValue,
			AfterValue:  e.AfterValue,
			Source:      e.Source,
		})
	}
	return &intelligencev1.ConfigDiffEvidenceDetail{
		Revision:       cd.Revision,
		BaseRevision:   cd.BaseRevision,
		TargetResource: cd.TargetResource,
		Cohort:         cd.Cohort,
		Entries:        entries,
	}
}

func toProtoCohortComparisonDetail(cc *intelligence.CohortComparisonDetail) *intelligencev1.CohortComparisonDetail {
	if cc == nil {
		return nil
	}
	cohorts := make([]*intelligencev1.CohortMetricReading, 0, len(cc.Cohorts))
	for i := range cc.Cohorts {
		ch := &cc.Cohorts[i]
		cohorts = append(cohorts, &intelligencev1.CohortMetricReading{
			Population:    ch.Population,
			Revision:      ch.Revision,
			TrafficPct:    ch.TrafficPct,
			LatencyP95:    ch.LatencyP95,
			LatencyUnit:   ch.LatencyUnit,
			ErrorRate_5Xx: ch.ErrorRate5xx,
			ErrorRateUnit: ch.ErrorRateUnit,
			SampleCount:   ch.SampleCount,
		})
	}
	return &intelligencev1.CohortComparisonDetail{
		MetricName:        cc.MetricName,
		WindowStartUnixMs: unixMsOrZero(cc.WindowStart),
		WindowEndUnixMs:   unixMsOrZero(cc.WindowEnd),
		Cohorts:           cohorts,
		ComparisonNote:    cc.ComparisonNote,
	}
}

func toProtoQueryReceiptDetail(qr *intelligence.QueryReceiptDetail) *intelligencev1.QueryReceiptDetail {
	if qr == nil {
		return nil
	}
	return &intelligencev1.QueryReceiptDetail{
		ReceiptId:         qr.ReceiptID,
		Provider:          qr.Provider,
		Query:             qr.Query,
		ExecutedAtUnixMs:  unixMsOrZero(qr.ExecutedAt),
		WindowStartUnixMs: unixMsOrZero(qr.WindowStart),
		WindowEndUnixMs:   unixMsOrZero(qr.WindowEnd),
		CoverageSummary:   qr.CoverageSummary,
		DurationMs:        qr.DurationMs,
		ResultSummary:     qr.ResultSummary,
		Unit:              qr.Unit,
		Population:        qr.Population,
	}
}

func fromProtoIncidentEvidenceRef(ev *intelligencev1.IncidentEvidenceRef) intelligence.IncidentEvidenceRef {
	if ev == nil {
		return intelligence.IncidentEvidenceRef{}
	}
	return intelligence.IncidentEvidenceRef{
		EvidenceID:          ev.GetEvidenceId(),
		Kind:                intelligence.EvidenceKind(ev.GetKind()),
		State:               intelligence.EvidenceState(ev.GetState()),
		Title:               ev.GetTitle(),
		Summary:             ev.GetSummary(),
		DisplayValue:        ev.GetDisplayValue(),
		Unit:                ev.GetUnit(),
		Population:          ev.GetPopulation(),
		Revision:            ev.GetRevision(),
		ObservedAt:          timeFromUnixMs(ev.GetObservedAtUnixMs()),
		CapturedAt:          timeFromUnixMs(ev.GetCapturedAtUnixMs()),
		CasebookID:          ev.GetCasebookId(),
		SourceQueryIdentity: ev.GetSourceQueryIdentity(),
		Trace:               fromProtoTraceDetail(ev.GetTrace()),
		ConfigDiff:          fromProtoConfigDiffDetail(ev.GetConfigDiff()),
		CohortComparison:    fromProtoCohortComparisonDetail(ev.GetCohortComparison()),
		QueryReceipt:        fromProtoQueryReceiptDetail(ev.GetQueryReceipt()),
	}
}

func fromProtoTraceDetail(tr *intelligencev1.TraceEvidenceDetail) *intelligence.TraceEvidenceDetail {
	if tr == nil {
		return nil
	}
	segs := make([]intelligence.TraceSegment, 0, len(tr.GetSegments()))
	for _, s := range tr.GetSegments() {
		segs = append(segs, intelligence.TraceSegment{
			SegmentID:  s.GetSegmentId(),
			Label:      s.GetLabel(),
			Category:   s.GetCategory(),
			DurationMs: s.GetDurationMs(),
			Unit:       s.GetUnit(),
			SharePct:   s.GetSharePct(),
		})
	}
	return &intelligence.TraceEvidenceDetail{
		TraceID:         tr.GetTraceId(),
		Operation:       tr.GetOperation(),
		Revision:        tr.GetRevision(),
		Population:      tr.GetPopulation(),
		TotalDuration:   tr.GetTotalDuration(),
		TotalUnit:       tr.GetTotalUnit(),
		HighlightLabel:  tr.GetHighlightLabel(),
		HighlightValue:  tr.GetHighlightValue(),
		HighlightUnit:   tr.GetHighlightUnit(),
		CapturedAt:      timeFromUnixMs(tr.GetCapturedAtUnixMs()),
		Segments:        segs,
		SourceProvider:  tr.GetSourceProvider(),
		Truncated:       tr.GetTruncated(),
		UnavailableNote: tr.GetUnavailableNote(),
	}
}

func fromProtoConfigDiffDetail(cd *intelligencev1.ConfigDiffEvidenceDetail) *intelligence.ConfigDiffEvidenceDetail {
	if cd == nil {
		return nil
	}
	entries := make([]intelligence.ConfigDiffEntry, 0, len(cd.GetEntries()))
	for _, e := range cd.GetEntries() {
		entries = append(entries, intelligence.ConfigDiffEntry{
			Key:         e.GetKey(),
			BeforeValue: e.GetBeforeValue(),
			AfterValue:  e.GetAfterValue(),
			Source:      e.GetSource(),
		})
	}
	return &intelligence.ConfigDiffEvidenceDetail{
		Revision:       cd.GetRevision(),
		BaseRevision:   cd.GetBaseRevision(),
		TargetResource: cd.GetTargetResource(),
		Cohort:         cd.GetCohort(),
		Entries:        entries,
	}
}

func fromProtoCohortComparisonDetail(cc *intelligencev1.CohortComparisonDetail) *intelligence.CohortComparisonDetail {
	if cc == nil {
		return nil
	}
	cohorts := make([]intelligence.CohortMetricReading, 0, len(cc.GetCohorts()))
	for _, ch := range cc.GetCohorts() {
		cohorts = append(cohorts, intelligence.CohortMetricReading{
			Population:    ch.GetPopulation(),
			Revision:      ch.GetRevision(),
			TrafficPct:    ch.GetTrafficPct(),
			LatencyP95:    ch.GetLatencyP95(),
			LatencyUnit:   ch.GetLatencyUnit(),
			ErrorRate5xx:  ch.GetErrorRate_5Xx(),
			ErrorRateUnit: ch.GetErrorRateUnit(),
			SampleCount:   ch.GetSampleCount(),
		})
	}
	return &intelligence.CohortComparisonDetail{
		MetricName:     cc.GetMetricName(),
		WindowStart:    timeFromUnixMs(cc.GetWindowStartUnixMs()),
		WindowEnd:      timeFromUnixMs(cc.GetWindowEndUnixMs()),
		Cohorts:        cohorts,
		ComparisonNote: cc.GetComparisonNote(),
	}
}

func fromProtoQueryReceiptDetail(qr *intelligencev1.QueryReceiptDetail) *intelligence.QueryReceiptDetail {
	if qr == nil {
		return nil
	}
	return &intelligence.QueryReceiptDetail{
		ReceiptID:       qr.GetReceiptId(),
		Provider:        qr.GetProvider(),
		Query:           qr.GetQuery(),
		ExecutedAt:      timeFromUnixMs(qr.GetExecutedAtUnixMs()),
		WindowStart:     timeFromUnixMs(qr.GetWindowStartUnixMs()),
		WindowEnd:       timeFromUnixMs(qr.GetWindowEndUnixMs()),
		CoverageSummary: qr.GetCoverageSummary(),
		DurationMs:      qr.GetDurationMs(),
		ResultSummary:   qr.GetResultSummary(),
		Unit:            qr.GetUnit(),
		Population:      qr.GetPopulation(),
	}
}

func toProtoHypothesisTestExecution(ex *intelligence.HypothesisTestExecution) *intelligencev1.HypothesisTestExecution {
	return &intelligencev1.HypothesisTestExecution{
		ExecutionId:        ex.ExecutionID,
		HypothesisId:       ex.HypothesisID,
		TestId:             ex.TestID,
		ActionId:           ex.ActionID,
		ActionVersion:      ex.ActionVersion,
		AgentTaskId:        ex.AgentTaskID,
		TargetScope:        toProtoIncidentScope(&ex.TargetScope),
		Status:             string(ex.Status),
		DispatchedBy:       ex.DispatchedBy,
		DispatchedAtUnixMs: unixMsOrZero(ex.DispatchedAt),
		CompletedAtUnixMs:  unixMsOrZero(ex.CompletedAt),
		ResultSummary:      ex.ResultSummary,
		ProducedEvidenceId: ex.ProducedEvidenceID,
		CountsAsSupport:    ex.CountsAsSupport,
	}
}

func toProtoIncidentCaseSummary(c *intelligence.IncidentCase) *intelligencev1.IncidentCaseSummary {
	leadingTitle := ""
	for i := range c.Hypotheses {
		if c.Hypotheses[i].HypothesisID == c.LeadingHypothesisID {
			leadingTitle = c.Hypotheses[i].Title
			break
		}
	}
	return &intelligencev1.IncidentCaseSummary{
		CaseId:                 c.CaseID,
		Title:                  c.Title,
		WorkingTheoryLabel:     c.WorkingTheoryLabel,
		Scope:                  toProtoIncidentScope(&c.Scope),
		CurrentRevision:        c.CurrentRevision,
		LeadingHypothesisId:    c.LeadingHypothesisID,
		LeadingHypothesisTitle: leadingTitle,
		ComparisonsComplete:    c.ComparisonsComplete,
		OpenQuestionsCount:     c.OpenQuestionsCount,
		UpdatedAtUnixMs:        unixMsOrZero(c.UpdatedAt),
	}
}

func toProtoIncidentCaseDetail(c *intelligence.IncidentCase) *intelligencev1.IncidentCaseDetail {
	timeline := make([]*intelligencev1.IncidentTimelineEvent, 0, len(c.Timeline))
	for i := range c.Timeline {
		ev := &c.Timeline[i]
		timeline = append(timeline, &intelligencev1.IncidentTimelineEvent{
			EventId:          ev.EventID,
			TimeLabel:        ev.TimeLabel,
			OccurredAtUnixMs: unixMsOrZero(ev.OccurredAt),
			Title:            ev.Title,
			Detail:           ev.Detail,
			Kind:             ev.Kind,
			EvidenceId:       ev.EvidenceID,
		})
	}
	evidence := make([]*intelligencev1.IncidentEvidenceRef, 0, len(c.Evidence))
	for i := range c.Evidence {
		evidence = append(evidence, toProtoIncidentEvidenceRef(&c.Evidence[i]))
	}
	nodes, edges := toProtoIncidentCanvas(c.CanvasNodes, c.CanvasEdges)
	return &intelligencev1.IncidentCaseDetail{
		CaseId:                   c.CaseID,
		Title:                    c.Title,
		WorkingTheoryLabel:       c.WorkingTheoryLabel,
		Summary:                  c.Summary,
		Scope:                    toProtoIncidentScope(&c.Scope),
		WindowStartUnixMs:        unixMsOrZero(c.WindowStart),
		WindowEndExclusiveUnixMs: unixMsOrZero(c.WindowEndExclusive),
		SnapshotAtUnixMs:         unixMsOrZero(c.SnapshotAt),
		LinkedCasebookId:         c.LinkedCasebookID,
		CurrentRevision:          c.CurrentRevision,
		LeadingHypothesisId:      c.LeadingHypothesisID,
		ComparisonsComplete:      c.ComparisonsComplete,
		OpenQuestionsCount:       c.OpenQuestionsCount,
		Timeline:                 timeline,
		Evidence:                 evidence,
		CanvasNodes:              nodes,
		CanvasEdges:              edges,
		Hypotheses:               toProtoHypotheses(c.Hypotheses),
		Revisions:                toProtoHypothesisRevisions(c.Revisions),
		CreatedAtUnixMs:          unixMsOrZero(c.CreatedAt),
		UpdatedAtUnixMs:          unixMsOrZero(c.UpdatedAt),
		HypothesisBoundaryNote:   c.HypothesisBoundaryNote,
		OperationalBoundaryNote:  c.OperationalBoundaryNote,
	}
}

func toProtoIncidentCanvas(nodesIn []intelligence.EvidenceCanvasNode, edgesIn []intelligence.EvidenceCanvasEdge) ([]*intelligencev1.EvidenceCanvasNode, []*intelligencev1.EvidenceCanvasEdge) {
	nodes := make([]*intelligencev1.EvidenceCanvasNode, 0, len(nodesIn))
	for i := range nodesIn {
		n := &nodesIn[i]
		nodes = append(nodes, &intelligencev1.EvidenceCanvasNode{
			NodeId:           n.NodeID,
			Title:            n.Title,
			Subtitle:         n.Subtitle,
			PrimaryReading:   n.PrimaryReading,
			SecondaryReading: n.SecondaryReading,
			State:            string(n.State),
			EvidenceId:       n.EvidenceID,
			Cohort:           n.Cohort,
			X:                n.X,
			Y:                n.Y,
		})
	}
	edges := make([]*intelligencev1.EvidenceCanvasEdge, 0, len(edgesIn))
	for i := range edgesIn {
		e := &edgesIn[i]
		edges = append(edges, &intelligencev1.EvidenceCanvasEdge{
			EdgeId:       e.EdgeID,
			FromNodeId:   e.FromNodeID,
			ToNodeId:     e.ToNodeID,
			Label:        e.Label,
			RelationKind: e.RelationKind,
		})
	}
	return nodes, edges
}

func toProtoHypotheses(hyps []intelligence.Hypothesis) []*intelligencev1.Hypothesis {
	out := make([]*intelligencev1.Hypothesis, 0, len(hyps))
	for i := range hyps {
		h := &hyps[i]
		missing := make([]*intelligencev1.MissingEvidenceItem, 0, len(h.MissingEvidence))
		for j := range h.MissingEvidence {
			m := &h.MissingEvidence[j]
			missing = append(missing, &intelligencev1.MissingEvidenceItem{
				ItemId:      m.ItemID,
				Description: m.Description,
				SignalClass: m.SignalClass,
				Reason:      m.Reason,
			})
		}
		execs := make([]*intelligencev1.HypothesisTestExecution, 0, len(h.TestExecutions))
		for j := range h.TestExecutions {
			execs = append(execs, toProtoHypothesisTestExecution(&h.TestExecutions[j]))
		}
		ph := &intelligencev1.Hypothesis{
			HypothesisId:             h.HypothesisID,
			Rank:                     h.Rank,
			Title:                    h.Title,
			MechanismSummary:         h.MechanismSummary,
			State:                    string(h.State),
			SupportLevel:             string(h.SupportLevel),
			WorkingTheoryLabel:       h.WorkingTheoryLabel,
			SupportingEvidenceIds:    h.SupportingEvidenceIDs,
			ContradictingEvidenceIds: h.ContradictingEvidenceIDs,
			MissingEvidence:          missing,
			TestExecutions:           execs,
		}
		if h.NextDiscriminatingTest != nil {
			inputs := make(map[string]string, len(h.NextDiscriminatingTest.Inputs))
			maps.Copy(inputs, h.NextDiscriminatingTest.Inputs)
			ph.NextDiscriminatingTest = &intelligencev1.DiscriminatingTestSpec{
				TestId:         h.NextDiscriminatingTest.TestID,
				Question:       h.NextDiscriminatingTest.Question,
				ActionId:       h.NextDiscriminatingTest.ActionID,
				ActionVersion:  h.NextDiscriminatingTest.ActionVersion,
				ExpectedSignal: h.NextDiscriminatingTest.ExpectedSignal,
				TargetScope:    toProtoIncidentScope(&h.NextDiscriminatingTest.TargetScope),
				Inputs:         inputs,
			}
		}
		out = append(out, ph)
	}
	return out
}

func toProtoHypothesisRevisions(revs []intelligence.HypothesisRevision) []*intelligencev1.HypothesisRevision {
	out := make([]*intelligencev1.HypothesisRevision, 0, len(revs))
	for i := range revs {
		rev := &revs[i]
		states := make([]*intelligencev1.HypothesisRevisionSnapshot, 0, len(rev.HypothesisStates))
		for j := range rev.HypothesisStates {
			st := &rev.HypothesisStates[j]
			states = append(states, &intelligencev1.HypothesisRevisionSnapshot{
				HypothesisId:             st.HypothesisID,
				Title:                    st.Title,
				State:                    string(st.State),
				SupportLevel:             string(st.SupportLevel),
				SupportingEvidenceIds:    st.SupportingEvidenceIDs,
				ContradictingEvidenceIds: st.ContradictingEvidenceIDs,
			})
		}
		out = append(out, &intelligencev1.HypothesisRevision{
			Revision:                    rev.Revision,
			RecordedAtUnixMs:            unixMsOrZero(rev.RecordedAt),
			Actor:                       rev.Actor,
			LeadingHypothesisId:         rev.LeadingHypothesisID,
			PreviousLeadingHypothesisId: rev.PreviousLeadingHypothesisID,
			LeadingChanged:              rev.LeadingChanged,
			MaterialChangeReason:        rev.MaterialChangeReason,
			KnownEvidenceIds:            rev.KnownEvidenceIDs,
			HypothesisStates:            states,
			Digest:                      rev.Digest,
		})
	}
	return out
}

func fromProtoIncidentCaseDetail(p *intelligencev1.IncidentCaseDetail) intelligence.IncidentCase {
	timeline := make([]intelligence.IncidentTimelineEvent, 0, len(p.GetTimeline()))
	for _, ev := range p.GetTimeline() {
		timeline = append(timeline, intelligence.IncidentTimelineEvent{
			EventID:    ev.GetEventId(),
			TimeLabel:  ev.GetTimeLabel(),
			OccurredAt: timeFromUnixMs(ev.GetOccurredAtUnixMs()),
			Title:      ev.GetTitle(),
			Detail:     ev.GetDetail(),
			Kind:       ev.GetKind(),
			EvidenceID: ev.GetEvidenceId(),
		})
	}
	evidence := make([]intelligence.IncidentEvidenceRef, 0, len(p.GetEvidence()))
	for _, ev := range p.GetEvidence() {
		evidence = append(evidence, fromProtoIncidentEvidenceRef(ev))
	}
	nodes, edges := fromProtoIncidentCanvas(p.GetCanvasNodes(), p.GetCanvasEdges())
	return intelligence.IncidentCase{
		SchemaVersion:           intelligence.IncidentCaseSchemaVersion,
		CaseID:                  p.GetCaseId(),
		Title:                   p.GetTitle(),
		WorkingTheoryLabel:      p.GetWorkingTheoryLabel(),
		Summary:                 p.GetSummary(),
		Scope:                   fromProtoIncidentScope(p.GetScope()),
		WindowStart:             timeFromUnixMs(p.GetWindowStartUnixMs()),
		WindowEndExclusive:      timeFromUnixMs(p.GetWindowEndExclusiveUnixMs()),
		SnapshotAt:              timeFromUnixMs(p.GetSnapshotAtUnixMs()),
		LinkedCasebookID:        p.GetLinkedCasebookId(),
		CurrentRevision:         p.GetCurrentRevision(),
		LeadingHypothesisID:     p.GetLeadingHypothesisId(),
		ComparisonsComplete:     p.GetComparisonsComplete(),
		OpenQuestionsCount:      p.GetOpenQuestionsCount(),
		Timeline:                timeline,
		Evidence:                evidence,
		CanvasNodes:             nodes,
		CanvasEdges:             edges,
		Hypotheses:              fromProtoHypotheses(p.GetHypotheses()),
		Revisions:               fromProtoHypothesisRevisions(p.GetRevisions()),
		CreatedAt:               timeFromUnixMs(p.GetCreatedAtUnixMs()),
		UpdatedAt:               timeFromUnixMs(p.GetUpdatedAtUnixMs()),
		HypothesisBoundaryNote:  p.GetHypothesisBoundaryNote(),
		OperationalBoundaryNote: p.GetOperationalBoundaryNote(),
	}
}

func fromProtoIncidentCanvas(nodesIn []*intelligencev1.EvidenceCanvasNode, edgesIn []*intelligencev1.EvidenceCanvasEdge) ([]intelligence.EvidenceCanvasNode, []intelligence.EvidenceCanvasEdge) {
	nodes := make([]intelligence.EvidenceCanvasNode, 0, len(nodesIn))
	for _, n := range nodesIn {
		nodes = append(nodes, intelligence.EvidenceCanvasNode{
			NodeID:           n.GetNodeId(),
			Title:            n.GetTitle(),
			Subtitle:         n.GetSubtitle(),
			PrimaryReading:   n.GetPrimaryReading(),
			SecondaryReading: n.GetSecondaryReading(),
			State:            intelligence.HypothesisState(n.GetState()),
			EvidenceID:       n.GetEvidenceId(),
			Cohort:           n.GetCohort(),
			X:                n.GetX(),
			Y:                n.GetY(),
		})
	}
	edges := make([]intelligence.EvidenceCanvasEdge, 0, len(edgesIn))
	for _, e := range edgesIn {
		edges = append(edges, intelligence.EvidenceCanvasEdge{
			EdgeID:       e.GetEdgeId(),
			FromNodeID:   e.GetFromNodeId(),
			ToNodeID:     e.GetToNodeId(),
			Label:        e.GetLabel(),
			RelationKind: e.GetRelationKind(),
		})
	}
	return nodes, edges
}

func fromProtoHypotheses(hyps []*intelligencev1.Hypothesis) []intelligence.Hypothesis {
	out := make([]intelligence.Hypothesis, 0, len(hyps))
	for _, h := range hyps {
		missing := make([]intelligence.MissingEvidenceItem, 0, len(h.GetMissingEvidence()))
		for _, m := range h.GetMissingEvidence() {
			missing = append(missing, intelligence.MissingEvidenceItem{
				ItemID:      m.GetItemId(),
				Description: m.GetDescription(),
				SignalClass: m.GetSignalClass(),
				Reason:      m.GetReason(),
			})
		}
		execs := make([]intelligence.HypothesisTestExecution, 0, len(h.GetTestExecutions()))
		for _, ex := range h.GetTestExecutions() {
			execs = append(execs, intelligence.HypothesisTestExecution{
				ExecutionID:        ex.GetExecutionId(),
				HypothesisID:       ex.GetHypothesisId(),
				TestID:             ex.GetTestId(),
				ActionID:           ex.GetActionId(),
				ActionVersion:      ex.GetActionVersion(),
				AgentTaskID:        ex.GetAgentTaskId(),
				TargetScope:        fromProtoIncidentScope(ex.GetTargetScope()),
				Status:             intelligence.TestExecutionStatus(ex.GetStatus()),
				DispatchedBy:       ex.GetDispatchedBy(),
				DispatchedAt:       timeFromUnixMs(ex.GetDispatchedAtUnixMs()),
				CompletedAt:        timeFromUnixMs(ex.GetCompletedAtUnixMs()),
				ResultSummary:      ex.GetResultSummary(),
				ProducedEvidenceID: ex.GetProducedEvidenceId(),
				CountsAsSupport:    ex.GetCountsAsSupport(),
			})
		}
		dh := intelligence.Hypothesis{
			HypothesisID:             h.GetHypothesisId(),
			Rank:                     h.GetRank(),
			Title:                    h.GetTitle(),
			MechanismSummary:         h.GetMechanismSummary(),
			State:                    intelligence.HypothesisState(h.GetState()),
			SupportLevel:             intelligence.HypothesisSupportLevel(h.GetSupportLevel()),
			WorkingTheoryLabel:       h.GetWorkingTheoryLabel(),
			SupportingEvidenceIDs:    h.GetSupportingEvidenceIds(),
			ContradictingEvidenceIDs: h.GetContradictingEvidenceIds(),
			MissingEvidence:          missing,
			TestExecutions:           execs,
		}
		if dt := h.GetNextDiscriminatingTest(); dt != nil {
			inputs := make(map[string]string, len(dt.GetInputs()))
			maps.Copy(inputs, dt.GetInputs())
			dh.NextDiscriminatingTest = &intelligence.DiscriminatingTestSpec{
				TestID:         dt.GetTestId(),
				Question:       dt.GetQuestion(),
				ActionID:       dt.GetActionId(),
				ActionVersion:  dt.GetActionVersion(),
				ExpectedSignal: dt.GetExpectedSignal(),
				TargetScope:    fromProtoIncidentScope(dt.GetTargetScope()),
				Inputs:         inputs,
			}
		}
		out = append(out, dh)
	}
	return out
}

func fromProtoHypothesisRevisions(revs []*intelligencev1.HypothesisRevision) []intelligence.HypothesisRevision {
	out := make([]intelligence.HypothesisRevision, 0, len(revs))
	for _, rev := range revs {
		states := make([]intelligence.HypothesisRevisionSnapshot, 0, len(rev.GetHypothesisStates()))
		for _, st := range rev.GetHypothesisStates() {
			states = append(states, intelligence.HypothesisRevisionSnapshot{
				HypothesisID:             st.GetHypothesisId(),
				Title:                    st.GetTitle(),
				State:                    intelligence.HypothesisState(st.GetState()),
				SupportLevel:             intelligence.HypothesisSupportLevel(st.GetSupportLevel()),
				SupportingEvidenceIDs:    st.GetSupportingEvidenceIds(),
				ContradictingEvidenceIDs: st.GetContradictingEvidenceIds(),
			})
		}
		out = append(out, intelligence.HypothesisRevision{
			Revision:                    rev.GetRevision(),
			RecordedAt:                  timeFromUnixMs(rev.GetRecordedAtUnixMs()),
			Actor:                       rev.GetActor(),
			LeadingHypothesisID:         rev.GetLeadingHypothesisId(),
			PreviousLeadingHypothesisID: rev.GetPreviousLeadingHypothesisId(),
			LeadingChanged:              rev.GetLeadingChanged(),
			MaterialChangeReason:        rev.GetMaterialChangeReason(),
			KnownEvidenceIDs:            rev.GetKnownEvidenceIds(),
			HypothesisStates:            states,
			Digest:                      rev.GetDigest(),
		})
	}
	return out
}
