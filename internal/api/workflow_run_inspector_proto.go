package apiserver

import (
	"slices"

	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/workflows"
)

func toProtoRunInspectorResponse(v *workflows.RunInspectorView) *workflowsv1.GetRunInspectorResponse {
	actions := make([]*workflowsv1.PinnedActionAllowlistEntry, 0, len(v.PinnedActions))
	for i := range v.PinnedActions {
		actions = append(actions, toProtoPinnedActionEntry(v.PinnedActions[i]))
	}
	nodes := make([]*workflowsv1.RunInspectorNodeProto, 0, len(v.Nodes))
	for i := range v.Nodes {
		nodes = append(nodes, toProtoRunInspectorNode(&v.Nodes[i]))
	}
	linked := make([]*workflowsv1.LinkedArtifactStateProto, 0, len(v.LinkedArtifacts))
	for i := range v.LinkedArtifacts {
		a := &v.LinkedArtifacts[i]
		linked = append(linked, &workflowsv1.LinkedArtifactStateProto{
			Kind:             a.Kind,
			Id:               a.ID,
			Title:            a.Title,
			AttestationState: a.AttestationState,
			ExecutionState:   a.ExecutionState,
			RecoveryState:    a.RecoveryState,
			Href:             a.Href,
		})
	}
	return &workflowsv1.GetRunInspectorResponse{
		RunId:                 v.RunID,
		Namespace:             v.Namespace,
		Project:               v.Project,
		Phase:                 v.Phase,
		Paused:                v.Paused,
		PinnedWorkflowId:      v.PinnedWorkflow.WorkflowID,
		PinnedWorkflowVersion: v.PinnedWorkflow.Version,
		PinnedWorkflowDigest:  v.PinnedWorkflow.Digest,
		PinnedWorkflowTitle:   v.PinnedWorkflow.Title,
		PinnedActions:         actions,
		NewerDraftRevision:    v.NewerDraftRevision,
		DraftIsolationNotice:  v.DraftIsolationNotice,
		ActionBoundaryNotice:  v.ActionBoundaryNotice,
		DispatchedLiveCalls:   v.DispatchedLiveCalls,
		AvailableActions: &workflowsv1.RuntimeDerivedActionsProto{
			CanPause:              v.AvailableActions.CanPause,
			CanResume:             v.AvailableActions.CanResume,
			CanCancel:             v.AvailableActions.CanCancel,
			CanResumeWait:         v.AvailableActions.CanResumeWait,
			CanTestRecordedInputs: v.AvailableActions.CanTestRecordedInputs,
			CanForkRun:            v.AvailableActions.CanForkRun,
			CanCreateTemplate:     v.AvailableActions.CanCreateTemplate,
			DerivationNotice:      v.AvailableActions.DerivationNotice,
		},
		Nodes:           nodes,
		LinkedArtifacts: linked,
		JournalPage:     toProtoRunJournalPage(&v.JournalPage),
	}
}

func toProtoRunInspectorNode(n *workflows.RunInspectorNode) *workflowsv1.RunInspectorNodeProto {
	attempts := make([]*workflowsv1.RunInspectorAttemptProto, 0, len(n.Attempts))
	for i := range n.Attempts {
		a := &n.Attempts[i]
		attempts = append(attempts, &workflowsv1.RunInspectorAttemptProto{
			AttemptId:       a.AttemptID,
			AttemptNumber:   a.AttemptNumber,
			InvocationId:    a.InvocationID,
			LogicalEffectId: a.LogicalEffectID,
			WorkerId:        a.WorkerID,
			FenceEpoch:      a.FenceEpoch,
			Status:          string(a.Status),
			ResultJson:      a.ResultJSON,
			ErrorMessage:    a.ErrorMessage,
			EffectUncertain: a.EffectUncertain,
			StartedAtUnixMs: unixMsOrZero(a.StartedAt),
		})
	}
	waits := make([]*workflowsv1.RunInspectorWaitProto, 0, len(n.Waits))
	for i := range n.Waits {
		w := &n.Waits[i]
		waits = append(waits, &workflowsv1.RunInspectorWaitProto{
			WaitId:         w.WaitID,
			StepName:       w.StepName,
			Kind:           string(w.Kind),
			Status:         string(w.Status),
			ResumeToken:    w.ResumeToken,
			CorrelationKey: w.CorrelationKey,
			PayloadJson:    w.PayloadJSON,
			ResolutionJson: w.ResolutionJSON,
			OpenedAtUnixMs: unixMsOrZero(w.OpenedAt),
		})
	}
	receipts := make([]*workflowsv1.EffectInvocationDetail, 0, len(n.EffectReceipts))
	for i := range n.EffectReceipts {
		receipts = append(receipts, toProtoEffectInvocationDetail(&n.EffectReceipts[i]))
	}
	p := &workflowsv1.RunInspectorNodeProto{
		StepName:          n.StepName,
		Title:             n.Title,
		Kind:              n.Kind,
		Order:             n.Order,
		Position:          &workflowsv1.NodePositionProto{X: n.Position.X, Y: n.Position.Y, Manual: n.Position.Manual},
		DependsOn:         slices.Clone(n.DependsOn),
		OptionalDepends:   slices.Clone(n.OptionalDepends),
		Status:            n.Status,
		InvocationId:      n.InvocationID,
		LogicalEffectId:   n.LogicalEffectID,
		InputsJson:        n.InputsJSON,
		OutputsJson:       n.OutputsJSON,
		EvidenceState:     n.EvidenceState,
		EvidenceNote:      n.EvidenceNote,
		Attempts:          attempts,
		Waits:             waits,
		VerificationState: n.VerificationState,
		RecoveryState:     n.RecoveryState,
		EffectReceipts:    receipts,
	}
	if n.PinnedAction != nil {
		p.PinnedAction = toProtoPinnedActionEntry(*n.PinnedAction)
	}
	return p
}

func toProtoRunJournalPage(p *workflows.RunJournalPage) *workflowsv1.RunJournalPageProto {
	entries := make([]*workflowsv1.RunJournalEventProto, 0, len(p.Entries))
	for i := range p.Entries {
		e := &p.Entries[i]
		entries = append(entries, &workflowsv1.RunJournalEventProto{
			EventId:          e.EventID,
			OccurredAtUnixMs: unixMsOrZero(e.OccurredAt),
			Operation:        e.Operation,
			Title:            e.Title,
			Status:           e.Status,
			Detail:           e.Detail,
			Actor:            e.Actor,
			AttemptId:        e.AttemptID,
			Projected:        e.Projected,
		})
	}
	return &workflowsv1.RunJournalPageProto{
		Entries:             entries,
		Completeness:        p.Completeness,
		TotalEvents:         p.TotalEvents,
		NextPageToken:       p.NextPageToken,
		HistoryStatusNotice: p.HistoryStatusNotice,
	}
}

func toProtoRecordedInputTestResponse(r *workflows.RecordedInputTestResult) *workflowsv1.TestRunRecordedInputsResponse {
	steps := make([]*workflowsv1.WorkflowTestStepPreviewProto, 0, len(r.Steps))
	for i := range r.Steps {
		s := &r.Steps[i]
		steps = append(steps, &workflowsv1.WorkflowTestStepPreviewProto{
			NodeId:        s.NodeID,
			Kind:          s.Kind,
			Status:        s.Status,
			EffectType:    s.EffectType,
			EffectStubbed: s.EffectStubbed,
			Summary:       s.Summary,
		})
	}
	return &workflowsv1.TestRunRecordedInputsResponse{
		SourceRunId:           r.SourceRunID,
		PinnedWorkflowId:      r.PinnedWorkflow.WorkflowID,
		PinnedWorkflowVersion: r.PinnedWorkflow.Version,
		ProductionBlocked:     r.ProductionBlocked,
		DispatchedLive:        r.DispatchedLive,
		SafetyNotice:          r.SafetyNotice,
		Steps:                 steps,
	}
}
