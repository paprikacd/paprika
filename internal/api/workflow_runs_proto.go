package apiserver

import (
	"maps"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/workflows"
)

func toProtoWorkflowRunSummary(run *workflows.WorkflowRun) *paprikav1.WorkflowRunSummary {
	completed := 0
	for i := range run.Invocations {
		if run.Invocations[i].Status == workflows.StepExecCompleted {
			completed++
		}
	}
	activeWaits := 0
	for i := range run.Waits {
		if run.Waits[i].Status == workflows.WaitActive {
			activeWaits++
		}
	}
	return &paprikav1.WorkflowRunSummary{
		RunId:           run.RunID,
		Namespace:       run.Namespace,
		Project:         run.Project,
		Application:     run.Application,
		ScopeLabel:      run.ScopeLabel,
		Phase:           string(run.Phase),
		Paused:          run.Paused,
		WorkflowId:      run.PinnedWorkflow.WorkflowID,
		WorkflowVersion: run.PinnedWorkflow.Version,
		WorkflowTitle:   run.PinnedWorkflow.Title,
		IncidentId:      run.Trigger.IncidentID,
		FenceEpoch:      run.Lease.FenceEpoch,
		ActiveWaits:     clampIntToInt32(activeWaits),
		CompletedSteps:  clampIntToInt32(completed),
		TotalSteps:      clampIntToInt32(len(run.Steps)),
		CreatedAtUnixMs: unixMsOrZero(run.CreatedAt),
		UpdatedAtUnixMs: unixMsOrZero(run.UpdatedAt),
	}
}

func toProtoWorkflowRunDetail(run *workflows.WorkflowRun) *paprikav1.WorkflowRunDetail {
	plan := workflows.ReplayAndPlanNext(run)
	out := &paprikav1.WorkflowRunDetail{
		RunId:        run.RunID,
		Namespace:    run.Namespace,
		Project:      run.Project,
		Application:  run.Application,
		ScopeLabel:   run.ScopeLabel,
		StateVersion: run.StateVersion,
		Phase:        string(run.Phase),
		Paused:       run.Paused,
		PauseReason:  run.PauseReason,
		PausedBy:     run.PausedBy,
		PinnedWorkflow: &paprikav1.PinnedWorkflowVersionProto{
			WorkflowId: run.PinnedWorkflow.WorkflowID,
			Version:    run.PinnedWorkflow.Version,
			Digest:     run.PinnedWorkflow.Digest,
			Title:      run.PinnedWorkflow.Title,
		},
		PinnedActions: toProtoPinnedActions(run.PinnedActions),
		TriggerPolicy: &paprikav1.WorkflowTriggerPolicyProto{
			IncidentCoalescing:  string(run.TriggerPolicy.IncidentCoalescing),
			ResourceConcurrency: string(run.TriggerPolicy.ResourceConcurrency),
			ResourceLockKey:     run.TriggerPolicy.ResourceLockKey,
		},
		Trigger:           toProtoTriggerDelivery(&run.Trigger),
		CoalescedTriggers: toProtoTriggerDeliveries(run.CoalescedTriggers),
		Lease: &paprikav1.WorkflowWorkerLeaseProto{
			FenceEpoch:       run.Lease.FenceEpoch,
			WorkerId:         run.Lease.WorkerID,
			AcquiredAtUnixMs: unixMsOrZero(run.Lease.AcquiredAt),
			ExpiresAtUnixMs:  unixMsOrZero(run.Lease.ExpiresAt),
		},
		Steps:          toProtoWorkflowStepDefs(run.Steps),
		Invocations:    toProtoWorkflowInvocations(run.Invocations),
		Conditions:     toProtoWorkflowConditions(run.Conditions),
		FanIns:         toProtoWorkflowFanIns(run.FanIns),
		Waits:          toProtoWorkflowWaits(run.Waits),
		JournalEntries: toProtoRunJournalEntries(run.PendingProjections),
		ReplayPlan: &paprikav1.WorkflowReplayPlanProto{
			AlreadyCompletedSteps: plan.AlreadyCompletedSteps,
			WaitingSteps:          plan.WaitingSteps,
			NextSchedulableSteps:  plan.NextSchedulableSteps,
			SkippedBranchSteps:    plan.SkippedBranchSteps,
			ReissuedCallCount:     clampIntToInt32(plan.ReissuedCallCount),
			ReplayBoundaryNotice:  plan.ReplayBoundaryNotice,
		},
		CreatedAtUnixMs: unixMsOrZero(run.CreatedAt),
		UpdatedAtUnixMs: unixMsOrZero(run.UpdatedAt),
	}
	if run.PausedAt != nil {
		out.PausedAtUnixMs = unixMsOrZero(*run.PausedAt)
	}
	if run.PinnedAgent != nil {
		out.PinnedAgent = &paprikav1.PinnedAgentConfigProto{
			AgentId:           run.PinnedAgent.AgentID,
			ModelId:           run.PinnedAgent.ModelID,
			PromptDigest:      run.PinnedAgent.PromptDigest,
			ToolPolicyVersion: run.PinnedAgent.ToolPolicyVersion,
			MaxCalls:          clampIntToInt32(run.PinnedAgent.MaxCalls),
		}
	}
	if run.Cancellation != nil {
		out.Cancellation = toProtoCancellationRecord(run.Cancellation)
	}
	return out
}

func toProtoPinnedActions(items []workflows.PinnedActionRef) []*paprikav1.PinnedActionRefProto {
	out := make([]*paprikav1.PinnedActionRefProto, 0, len(items))
	for _, a := range items {
		out = append(out, &paprikav1.PinnedActionRefProto{
			ActionId:               a.ActionID,
			Version:                a.Version,
			Digest:                 a.Digest,
			ImplementationIdentity: a.ImplementationIdentity,
			EffectType:             a.EffectType,
		})
	}
	return out
}

func toProtoTriggerDelivery(d *workflows.TriggerDelivery) *paprikav1.WorkflowTriggerDeliveryProto {
	return &paprikav1.WorkflowTriggerDeliveryProto{
		SourceEventId:    d.SourceEventID,
		TriggerId:        d.TriggerID,
		IncidentId:       d.IncidentID,
		ResourceKey:      d.ResourceKey,
		Actor:            d.Actor,
		ReceivedAtUnixMs: unixMsOrZero(d.ReceivedAt),
	}
}

func toProtoTriggerDeliveries(items []workflows.TriggerDelivery) []*paprikav1.WorkflowTriggerDeliveryProto {
	out := make([]*paprikav1.WorkflowTriggerDeliveryProto, 0, len(items))
	for i := range items {
		out = append(out, toProtoTriggerDelivery(&items[i]))
	}
	return out
}

func toProtoWorkflowStepDefs(steps []workflows.WorkflowStepDef) []*paprikav1.WorkflowStepDefProto {
	out := make([]*paprikav1.WorkflowStepDefProto, 0, len(steps))
	for i := range steps {
		s := &steps[i]
		out = append(out, &paprikav1.WorkflowStepDefProto{
			Name:             s.Name,
			Kind:             s.Kind,
			ActionId:         s.ActionID,
			DependsOn:        append([]string(nil), s.DependsOn...),
			OptionalDepends:  append([]string(nil), s.OptionalDepends...),
			BranchCondition:  s.BranchCondition,
			RequiredOutcome:  s.RequiredOutcome,
			HasExternalSide:  s.HasExternalSide,
			RequiresApproval: s.RequiresApproval,
		})
	}
	return out
}

func toProtoWorkflowInvocations(invs []workflows.StepInvocationState) []*paprikav1.WorkflowStepInvocationProto {
	out := make([]*paprikav1.WorkflowStepInvocationProto, 0, len(invs))
	for i := range invs {
		inv := &invs[i]
		atts := make([]*paprikav1.WorkflowStepAttemptProto, 0, len(inv.Attempts))
		for j := range inv.Attempts {
			a := &inv.Attempts[j]
			pa := &paprikav1.WorkflowStepAttemptProto{
				AttemptId:       a.AttemptID,
				AttemptNumber:   a.AttemptNumber,
				InvocationId:    a.InvocationID,
				LogicalEffectId: a.LogicalEffectID,
				WorkerId:        a.WorkerID,
				FenceEpoch:      a.FenceEpoch,
				Status:          string(a.Status),
				StartedAtUnixMs: unixMsOrZero(a.StartedAt),
				ResultJson:      a.ResultJSON,
				ErrorMessage:    a.ErrorMessage,
				EffectUncertain: a.EffectUncertain,
			}
			if a.CompletedAt != nil {
				pa.CompletedAtUnixMs = unixMsOrZero(*a.CompletedAt)
			}
			atts = append(atts, pa)
		}
		out = append(out, &paprikav1.WorkflowStepInvocationProto{
			StepName:             inv.StepName,
			Kind:                 inv.Kind,
			ActionId:             inv.ActionID,
			InvocationId:         inv.InvocationID,
			LogicalEffectId:      inv.LogicalEffectID,
			Status:               string(inv.Status),
			Attempts:             atts,
			CompletedResult:      inv.CompletedResult,
			CompletedByAttemptId: inv.CompletedByAtt,
			HasExternalSide:      inv.HasExternalSide,
			UpdatedAtUnixMs:      unixMsOrZero(inv.UpdatedAt),
		})
	}
	return out
}

func toProtoWorkflowConditions(items []workflows.ConditionDecision) []*paprikav1.WorkflowConditionDecisionProto {
	out := make([]*paprikav1.WorkflowConditionDecisionProto, 0, len(items))
	for i := range items {
		c := &items[i]
		out = append(out, &paprikav1.WorkflowConditionDecisionProto{
			StepName:        c.StepName,
			InvocationId:    c.InvocationID,
			Expression:      c.Expression,
			Outcome:         string(c.Outcome),
			EvaluatedPath:   c.EvaluatedPath,
			MissingInputs:   append([]string(nil), c.MissingInputs...),
			DecidedAtUnixMs: unixMsOrZero(c.DecidedAt),
			AttemptId:       c.AttemptID,
		})
	}
	return out
}

func toProtoWorkflowFanIns(items []workflows.FanInState) []*paprikav1.WorkflowFanInStateProto {
	out := make([]*paprikav1.WorkflowFanInStateProto, 0, len(items))
	for i := range items {
		f := &items[i]
		cr := make(map[string]string, len(f.CompletedRequired))
		maps.Copy(cr, f.CompletedRequired)
		co := make(map[string]string, len(f.CompletedOptional))
		maps.Copy(co, f.CompletedOptional)
		out = append(out, &paprikav1.WorkflowFanInStateProto{
			StepName:          f.StepName,
			RequiredInputs:    append([]string(nil), f.RequiredInputs...),
			OptionalInputs:    append([]string(nil), f.OptionalInputs...),
			CompletedRequired: cr,
			CompletedOptional: co,
			FailedRequired:    append([]string(nil), f.FailedRequired...),
			FailedOptional:    append([]string(nil), f.FailedOptional...),
			Satisfied:         f.Satisfied,
			BlockedReason:     f.BlockedReason,
			UpdatedAtUnixMs:   unixMsOrZero(f.UpdatedAt),
		})
	}
	return out
}

func toProtoWorkflowWaits(items []workflows.WaitRecord) []*paprikav1.WorkflowWaitRecordProto {
	out := make([]*paprikav1.WorkflowWaitRecordProto, 0, len(items))
	for i := range items {
		w := &items[i]
		pw := &paprikav1.WorkflowWaitRecordProto{
			WaitId:             w.WaitID,
			StepName:           w.StepName,
			InvocationId:       w.InvocationID,
			Kind:               string(w.Kind),
			Status:             string(w.Status),
			ResumeToken:        w.ResumeToken,
			CorrelationKey:     w.CorrelationKey,
			PayloadJson:        w.PayloadJSON,
			OpenedAtUnixMs:     unixMsOrZero(w.OpenedAt),
			ConsumedBy:         w.ConsumedBy,
			ResolutionJson:     w.ResolutionJSON,
			DecisionReceiptRef: w.DecisionReceiptRef,
		}
		if w.TimerDeadline != nil {
			pw.TimerDeadlineUnixMs = unixMsOrZero(*w.TimerDeadline)
		}
		if w.ConsumedAt != nil {
			pw.ConsumedAtUnixMs = unixMsOrZero(*w.ConsumedAt)
		}
		out = append(out, pw)
	}
	return out
}

func toProtoCancellationRecord(c *workflows.CancellationRecord) *paprikav1.WorkflowCancellationRecordProto {
	unc := make([]*paprikav1.WorkflowUncertainOutcomeProto, 0, len(c.UncertainOutcomes))
	for _, u := range c.UncertainOutcomes {
		unc = append(unc, &paprikav1.WorkflowUncertainOutcomeProto{
			StepName:               u.StepName,
			InvocationId:           u.InvocationID,
			AttemptId:              u.AttemptID,
			LogicalEffectId:        u.LogicalEffectID,
			ReconciliationRequired: u.ReconciliationRequired,
			Reason:                 u.Reason,
		})
	}
	return &paprikav1.WorkflowCancellationRecordProto{
		CancelledAtUnixMs:      unixMsOrZero(c.CancelledAt),
		CancelledBy:            c.CancelledBy,
		Reason:                 c.Reason,
		InFlightSteps:          append([]string(nil), c.InFlightSteps...),
		UncertainOutcomes:      unc,
		RollbackCompensation:   c.RollbackCompensation,
		RollbackBoundaryNotice: c.RollbackBoundaryNotice,
	}
}

func toProtoRunJournalEntries(items []workflows.RunJournalProjectionEntry) []*paprikav1.WorkflowRunJournalEntryProto {
	out := make([]*paprikav1.WorkflowRunJournalEntryProto, 0, len(items))
	for i := range items {
		e := &items[i]
		out = append(out, &paprikav1.WorkflowRunJournalEntryProto{
			EventId:          e.EventID,
			OccurredAtUnixMs: unixMsOrZero(e.OccurredAt),
			Operation:        e.Operation,
			Title:            e.Title,
			Status:           e.Status,
			Detail:           e.Detail,
			Actor:            e.Actor,
			AttemptId:        e.AttemptID,
			CausalParentId:   e.CausalParentID,
			Projected:        e.Projected,
		})
	}
	return out
}

func fromProtoCreateWorkflowRunRequest(msg *paprikav1.CreateWorkflowRunRequest, ns, proj, actor string) *workflows.SubmitTriggerRequest {
	actions := make([]workflows.PinnedActionRef, 0, len(msg.GetPinnedActions()))
	for _, a := range msg.GetPinnedActions() {
		actions = append(actions, workflows.PinnedActionRef{
			ActionID:               a.GetActionId(),
			Version:                a.GetVersion(),
			Digest:                 a.GetDigest(),
			ImplementationIdentity: a.GetImplementationIdentity(),
			EffectType:             a.GetEffectType(),
		})
	}
	steps := make([]workflows.WorkflowStepDef, 0, len(msg.GetSteps()))
	for _, s := range msg.GetSteps() {
		steps = append(steps, workflows.WorkflowStepDef{
			Name:             s.GetName(),
			Kind:             s.GetKind(),
			ActionID:         s.GetActionId(),
			DependsOn:        append([]string(nil), s.GetDependsOn()...),
			OptionalDepends:  append([]string(nil), s.GetOptionalDepends()...),
			BranchCondition:  s.GetBranchCondition(),
			RequiredOutcome:  s.GetRequiredOutcome(),
			HasExternalSide:  s.GetHasExternalSide(),
			RequiresApproval: s.GetRequiresApproval(),
		})
	}
	out := &workflows.SubmitTriggerRequest{
		Namespace:     ns,
		Project:       proj,
		Application:   msg.GetApplication(),
		ScopeLabel:    msg.GetScopeLabel(),
		PinnedActions: actions,
		Steps:         steps,
		WorkerID:      msg.GetWorkerId(),
	}
	if pw := msg.GetPinnedWorkflow(); pw != nil {
		out.PinnedWorkflow = workflows.PinnedWorkflowVersion{
			WorkflowID: pw.GetWorkflowId(),
			Version:    pw.GetVersion(),
			Digest:     pw.GetDigest(),
			Title:      pw.GetTitle(),
		}
	}
	if pa := msg.GetPinnedAgent(); pa != nil {
		out.PinnedAgent = &workflows.PinnedAgentConfig{
			AgentID:           pa.GetAgentId(),
			ModelID:           pa.GetModelId(),
			PromptDigest:      pa.GetPromptDigest(),
			ToolPolicyVersion: pa.GetToolPolicyVersion(),
			MaxCalls:          int(pa.GetMaxCalls()),
		}
	}
	if tp := msg.GetTriggerPolicy(); tp != nil {
		out.TriggerPolicy = workflows.TriggerPolicy{
			IncidentCoalescing:  workflows.IncidentCoalescingPolicy(tp.GetIncidentCoalescing()),
			ResourceConcurrency: workflows.ResourceConcurrencyPolicy(tp.GetResourceConcurrency()),
			ResourceLockKey:     tp.GetResourceLockKey(),
		}
	}
	if tr := msg.GetTrigger(); tr != nil {
		trActor := tr.GetActor()
		if trActor == "" {
			trActor = actor
		}
		out.Trigger = workflows.TriggerDelivery{
			SourceEventID: tr.GetSourceEventId(),
			TriggerID:     tr.GetTriggerId(),
			IncidentID:    tr.GetIncidentId(),
			ResourceKey:   tr.GetResourceKey(),
			Actor:         trActor,
		}
	}
	return out
}
