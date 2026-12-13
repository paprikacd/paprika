package apiserver

import (
	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/workflows"
)

func toProtoAgentTaskSummary(rec *workflows.AgentTaskRecord) *workflowsv1.AgentTaskSummary {
	return &workflowsv1.AgentTaskSummary{
		TaskId:                  rec.TaskID,
		Namespace:               rec.Spec.Namespace,
		Project:                 rec.Spec.Project,
		Revision:                rec.Revision,
		Status:                  string(rec.Status),
		Objective:               rec.Spec.Objective,
		Conclusion:              rec.Conclusion,
		SpentToolQueries:        clampIntToInt32(rec.Accounting.SpentToolQueries),
		TotalToolQueries:        clampIntToInt32(rec.Accounting.TotalToolQueries),
		HypothesisCount:         clampIntToInt32(len(rec.Hypotheses)),
		MissingObservationCount: clampIntToInt32(len(rec.MissingObservations)),
		HasPlanRef:              rec.PlanRef != nil,
		UpdatedAtUnixMs:         unixMsOrZero(rec.UpdatedAt),
	}
}

func toProtoAgentTaskDetail(rec *workflows.AgentTaskRecord) *workflowsv1.AgentTaskDetail {
	if rec == nil {
		return nil
	}
	out := &workflowsv1.AgentTaskDetail{
		TaskId:             rec.TaskID,
		Revision:           rec.Revision,
		ParentTaskId:       rec.ParentTaskID,
		ParentRevision:     rec.ParentRevision,
		RevisionChangeNote: rec.RevisionChangeNote,
		Status:             string(rec.Status),
		Conclusion:         rec.Conclusion,
		Spec:               toProtoAgentTaskSpec(&rec.Spec),
		Accounting: &workflowsv1.AgentBudgetAccountingProto{
			SpentDurationSeconds: clampIntToInt32(rec.Accounting.SpentDurationSeconds),
			SpentToolQueries:     clampIntToInt32(rec.Accounting.SpentToolQueries),
			SpentModelCalls:      clampIntToInt32(rec.Accounting.SpentModelCalls),
			SpentIterations:      clampIntToInt32(rec.Accounting.SpentIterations),
			TotalDurationSeconds: clampIntToInt32(rec.Accounting.TotalDurationSeconds),
			TotalToolQueries:     clampIntToInt32(rec.Accounting.TotalToolQueries),
			TotalModelCalls:      clampIntToInt32(rec.Accounting.TotalModelCalls),
			TotalIterations:      clampIntToInt32(rec.Accounting.TotalIterations),
			ContinuationCount:    clampIntToInt32(rec.Accounting.ContinuationCount),
		},
		Sources:             toProtoAgentSources(rec.Sources),
		Hypotheses:          toProtoAgentHypotheses(rec.Hypotheses),
		SupportingEvidence:  toProtoAgentEvidence(rec.SupportingEvidence),
		ConflictingEvidence: toProtoAgentEvidence(rec.ConflictingEvidence),
		MissingObservations: toProtoAgentMissingObs(rec.MissingObservations),
		ToolCalls:           toProtoAgentToolCalls(rec.ToolCalls),
		AcceptedDecisions:   toProtoAgentDecisions(rec.AcceptedDecisions),
		PartialPreserved:    rec.PartialPreserved,
		CreatedAtUnixMs:     unixMsOrZero(rec.CreatedAt),
		UpdatedAtUnixMs:     unixMsOrZero(rec.UpdatedAt),
	}
	if rec.PlanRef != nil {
		out.PlanRef = &workflowsv1.PlanReferenceProto{
			PlanId:                rec.PlanRef.PlanID,
			TargetRef:             rec.PlanRef.TargetRef,
			ProposedActionId:      rec.PlanRef.ProposedActionID,
			ProposedActionVersion: rec.PlanRef.ProposedActionVersion,
			Summary:               rec.PlanRef.Summary,
		}
	}
	return out
}

func toProtoAgentTaskSpec(spec *workflows.AgentTaskSpec) *workflowsv1.AgentTaskSpecProto {
	allowed := make([]*workflowsv1.PinnedActionAllowlistEntry, 0, len(spec.AllowedActions))
	for _, a := range spec.AllowedActions {
		allowed = append(allowed, &workflowsv1.PinnedActionAllowlistEntry{
			ActionId:               a.ActionID,
			Version:                a.Version,
			Digest:                 a.Digest,
			ImplementationIdentity: a.ImplementationIdentity,
			EffectType:             a.EffectType,
		})
	}
	return &workflowsv1.AgentTaskSpecProto{
		TaskId:    spec.TaskID,
		Namespace: spec.Namespace,
		Project:   spec.Project,
		RunId:     spec.RunID,
		StepName:  spec.StepName,
		Objective: spec.Objective,
		EvidenceScope: &workflowsv1.AgentEvidenceScopeProto{
			Namespace:         spec.EvidenceScope.Namespace,
			Application:       spec.EvidenceScope.Application,
			AllowedClusters:   append([]string(nil), spec.EvidenceScope.AllowedClusters...),
			AllowedNamespaces: append([]string(nil), spec.EvidenceScope.AllowedNamespaces...),
			WindowStartUnixMs: unixMsOrZero(spec.EvidenceScope.WindowStart),
			WindowEndUnixMs:   unixMsOrZero(spec.EvidenceScope.WindowEnd),
		},
		AllowedActions:      allowed,
		OutputSchemaVersion: spec.OutputSchemaVersion,
		ModelConfig: &workflowsv1.AgentModelConfig{
			AgentId:           spec.ModelConfig.AgentID,
			ModelId:           spec.ModelConfig.ModelID,
			PromptDigest:      spec.ModelConfig.PromptDigest,
			ToolPolicyVersion: spec.ModelConfig.ToolPolicyVersion,
			MaxCalls:          clampIntToInt32(spec.ModelConfig.MaxCalls),
		},
		Budgets: &workflowsv1.AgentTaskBudgetsProto{
			MaxDurationSeconds: clampIntToInt32(spec.Budgets.MaxDurationSeconds),
			MaxToolQueries:     clampIntToInt32(spec.Budgets.MaxToolQueries),
			MaxModelCalls:      clampIntToInt32(spec.Budgets.MaxModelCalls),
			MaxIterations:      clampIntToInt32(spec.Budgets.MaxIterations),
		},
	}
}

func toProtoAgentSources(items []workflows.SourceCollectionStatus) []*workflowsv1.SourceCollectionStatusProto {
	out := make([]*workflowsv1.SourceCollectionStatusProto, 0, len(items))
	for _, s := range items {
		out = append(out, &workflowsv1.SourceCollectionStatusProto{
			Source:           s.Source,
			State:            string(s.State),
			ErrorMessage:     s.ErrorMessage,
			ObservedAtUnixMs: unixMsOrZero(s.ObservedAt),
			StaleAgeSeconds:  clampIntToInt32(s.StaleAgeSeconds),
		})
	}
	return out
}

func toProtoAgentHypotheses(items []workflows.TypedHypothesis) []*workflowsv1.TypedHypothesisProto {
	out := make([]*workflowsv1.TypedHypothesisProto, 0, len(items))
	for i := range items {
		h := &items[i]
		out = append(out, &workflowsv1.TypedHypothesisProto{
			Id:                     h.ID,
			Statement:              h.Statement,
			ConfidenceBand:         h.ConfidenceBand,
			Status:                 h.Status,
			SupportingEvidenceIds:  append([]string(nil), h.SupportingEvidenceIDs...),
			ConflictingEvidenceIds: append([]string(nil), h.ConflictingEvidenceID...),
			NextVerificationStep:   h.NextVerificationStep,
		})
	}
	return out
}

func toProtoAgentEvidence(items []workflows.TypedEvidenceItem) []*workflowsv1.TypedEvidenceItemProto {
	out := make([]*workflowsv1.TypedEvidenceItemProto, 0, len(items))
	for i := range items {
		e := &items[i]
		out = append(out, &workflowsv1.TypedEvidenceItemProto{
			Id:               e.ID,
			Source:           e.Source,
			ObservedAtUnixMs: unixMsOrZero(e.ObservedAt),
			Summary:          e.Summary,
			ProvenanceRef:    e.ProvenanceRef,
			Stale:            e.Stale,
			Partial:          e.Partial,
		})
	}
	return out
}

func toProtoAgentMissingObs(items []workflows.MissingObservation) []*workflowsv1.MissingObservationProto {
	out := make([]*workflowsv1.MissingObservationProto, 0, len(items))
	for _, m := range items {
		out = append(out, &workflowsv1.MissingObservationProto{
			Source: m.Source,
			State:  string(m.State),
			Reason: m.Reason,
			Impact: m.Impact,
		})
	}
	return out
}

func toProtoAgentToolCalls(items []workflows.AgentToolCallRecord) []*workflowsv1.AgentToolCallRecordProto {
	out := make([]*workflowsv1.AgentToolCallRecordProto, 0, len(items))
	for i := range items {
		c := &items[i]
		out = append(out, &workflowsv1.AgentToolCallRecordProto{
			CallId:           c.CallID,
			Iteration:        clampIntToInt32(c.Iteration),
			ActionId:         c.ActionID,
			ActionVersion:    c.ActionVersion,
			TargetRef:        c.TargetRef,
			ArgumentsJson:    c.ArgumentsJSON,
			ResultJson:       c.ResultJSON,
			Status:           c.Status,
			Provenance:       c.Provenance,
			BlockedReason:    c.BlockedReason,
			DurationMs:       c.DurationMs,
			RecordedAtUnixMs: unixMsOrZero(c.RecordedAt),
		})
	}
	return out
}

func toProtoAgentDecisions(items []workflows.AcceptedDecision) []*workflowsv1.AcceptedDecisionProto {
	out := make([]*workflowsv1.AcceptedDecisionProto, 0, len(items))
	for i := range items {
		d := &items[i]
		out = append(out, &workflowsv1.AcceptedDecisionProto{
			DecisionId:       d.DecisionID,
			Kind:             d.Kind,
			Summary:          d.Summary,
			PayloadJson:      d.PayloadJSON,
			AcceptedBy:       d.AcceptedBy,
			AcceptedAtUnixMs: unixMsOrZero(d.AcceptedAt),
			ConsumedOnResume: d.ConsumedOnResume,
		})
	}
	return out
}

func fromProtoAgentTaskSpec(p *workflowsv1.AgentTaskSpecProto, ns, proj string) workflows.AgentTaskSpec {
	allowed := make([]workflows.PinnedActionRef, 0, len(p.GetAllowedActions()))
	for _, a := range p.GetAllowedActions() {
		allowed = append(allowed, workflows.PinnedActionRef{
			ActionID:               a.GetActionId(),
			Version:                a.GetVersion(),
			Digest:                 a.GetDigest(),
			ImplementationIdentity: a.GetImplementationIdentity(),
			EffectType:             a.GetEffectType(),
		})
	}
	spec := workflows.AgentTaskSpec{
		TaskID:              p.GetTaskId(),
		Namespace:           ns,
		Project:             proj,
		RunID:               p.GetRunId(),
		StepName:            p.GetStepName(),
		Objective:           p.GetObjective(),
		AllowedActions:      allowed,
		OutputSchemaVersion: p.GetOutputSchemaVersion(),
	}
	if sc := p.GetEvidenceScope(); sc != nil {
		spec.EvidenceScope = workflows.AgentEvidenceScope{
			Namespace:         firstNonEmpty(sc.GetNamespace(), ns),
			Application:       sc.GetApplication(),
			AllowedClusters:   append([]string(nil), sc.GetAllowedClusters()...),
			AllowedNamespaces: append([]string(nil), sc.GetAllowedNamespaces()...),
			WindowStart:       timeFromUnixMs(sc.GetWindowStartUnixMs()),
			WindowEnd:         timeFromUnixMs(sc.GetWindowEndUnixMs()),
		}
	}
	if mc := p.GetModelConfig(); mc != nil {
		spec.ModelConfig = workflows.PinnedAgentConfig{
			AgentID:           mc.GetAgentId(),
			ModelID:           mc.GetModelId(),
			PromptDigest:      mc.GetPromptDigest(),
			ToolPolicyVersion: mc.GetToolPolicyVersion(),
			MaxCalls:          int(mc.GetMaxCalls()),
		}
	}
	if b := p.GetBudgets(); b != nil {
		spec.Budgets = workflows.AgentTaskBudgets{
			MaxDurationSeconds: int(b.GetMaxDurationSeconds()),
			MaxToolQueries:     int(b.GetMaxToolQueries()),
			MaxModelCalls:      int(b.GetMaxModelCalls()),
			MaxIterations:      int(b.GetMaxIterations()),
		}
	}
	return spec
}

func fromProtoAgentContinuation(msg *workflowsv1.ContinueAgentTaskRequest, actor string) *workflows.AgentContinuationRequest {
	cont := &workflows.AgentContinuationRequest{
		Actor:        actor,
		Reason:       msg.GetReason(),
		NewObjective: msg.GetNewObjective(),
	}
	if b := msg.GetAdditionalBudgets(); b != nil {
		cont.AdditionalBudgets = workflows.AgentTaskBudgets{
			MaxDurationSeconds: int(b.GetMaxDurationSeconds()),
			MaxToolQueries:     int(b.GetMaxToolQueries()),
			MaxModelCalls:      int(b.GetMaxModelCalls()),
			MaxIterations:      int(b.GetMaxIterations()),
		}
	}
	for _, a := range msg.GetNewAllowedActions() {
		cont.NewAllowedActions = append(cont.NewAllowedActions, workflows.PinnedActionRef{
			ActionID:               a.GetActionId(),
			Version:                a.GetVersion(),
			Digest:                 a.GetDigest(),
			ImplementationIdentity: a.GetImplementationIdentity(),
			EffectType:             a.GetEffectType(),
		})
	}
	if sc := msg.GetNewEvidenceScope(); sc != nil {
		cont.NewEvidenceScope = &workflows.AgentEvidenceScope{
			Namespace:         sc.GetNamespace(),
			Application:       sc.GetApplication(),
			AllowedClusters:   append([]string(nil), sc.GetAllowedClusters()...),
			AllowedNamespaces: append([]string(nil), sc.GetAllowedNamespaces()...),
		}
	}
	return cont
}
