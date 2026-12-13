package apiserver

import (
	"fmt"
	"slices"

	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/workflows"
)

func toProtoEffectInvocationSummary(rec *workflows.EffectInvocationRecord) *workflowsv1.EffectInvocationSummary {
	return &workflowsv1.EffectInvocationSummary{
		InvocationId:           rec.InvocationID,
		Namespace:              rec.Namespace,
		Project:                rec.Project,
		RunId:                  rec.RunID,
		StepName:               rec.StepName,
		ActionId:               rec.ActionRef.ActionID,
		ActionVersion:          rec.ActionRef.Version,
		OperationKey:           rec.OperationKey,
		TargetSummary:          fmt.Sprintf("%s/%s %s/%s", rec.Binding.TargetCluster, rec.Binding.TargetNamespace, rec.Binding.TargetKind, rec.Binding.TargetName),
		Phase:                  string(rec.Phase),
		Attribution:            string(rec.Attribution),
		ActionCompletion:       string(rec.ActionCompletion),
		PostChangeVerification: string(rec.PostChangeVerification),
		RecoveryOutcome:        string(rec.RecoveryOutcome),
		ActiveExternalEffect:   rec.ActiveExternalEffect,
		UpdatedAtUnixMs:        unixMsOrZero(rec.UpdatedAt),
	}
}

func toProtoEffectInvocationDetail(rec *workflows.EffectInvocationRecord) *workflowsv1.EffectInvocationDetail {
	if rec == nil {
		return nil
	}
	retryClass := workflows.ClassifyEffectRetry(rec)
	return &workflowsv1.EffectInvocationDetail{
		InvocationId:            rec.InvocationID,
		Namespace:               rec.Namespace,
		Project:                 rec.Project,
		RunId:                   rec.RunID,
		StepName:                rec.StepName,
		ActionRef:               toProtoPinnedActionEntry(rec.ActionRef),
		Adapter:                 string(rec.Adapter),
		OperationKey:            rec.OperationKey,
		RetryClass:              string(rec.RetryClass),
		MaxAttempts:             rec.MaxAttempts,
		TriggerOrigin:           rec.TriggerOrigin,
		SupersedesInvocationId:  rec.SupersedesInvocationID,
		CompensatesInvocationId: rec.CompensatesInvocationID,
		CompensationReceiptId:   rec.CompensationReceiptID,
		Binding:                 toProtoTargetEffectBinding(&rec.Binding),
		Phase:                   string(rec.Phase),
		IntentPersisted:         rec.IntentPersisted,
		IntentPersistedAtUnixMs: unixMsOrZero(rec.IntentPersistedAt),
		Revalidations:           toProtoRevalidationChecks(rec.Revalidations),
		Attempts:                toProtoEffectAttempts(rec.Attempts),
		Reconciliations:         toProtoReconcileDecisions(rec.Reconciliations),
		Attribution:             string(rec.Attribution),
		ActionCompletion:        string(rec.ActionCompletion),
		PostChangeVerification:  string(rec.PostChangeVerification),
		VerificationSummary:     rec.VerificationSummary,
		RecoveryOutcome:         string(rec.RecoveryOutcome),
		RecoverySummary:         rec.RecoverySummary,
		ActiveExternalEffect:    rec.ActiveExternalEffect,
		CancellationNote:        rec.CancellationNote,
		RetryClassification: &workflowsv1.EffectRetryClassificationProto{
			Allowed:             retryClass.Allowed,
			NextTriggerKind:     retryClass.NextTriggerKind,
			ReusesOperationKey:  retryClass.ReusesOperationKey,
			RemainingAttempts:   retryClass.RemainingAttempts,
			Reason:              retryClass.Reason,
			RetryBoundaryNotice: retryClass.RetryBoundaryNotice,
		},
		UpdatedAtUnixMs: unixMsOrZero(rec.UpdatedAt),
	}
}

func toProtoTargetEffectBinding(b *workflows.TargetEffectBinding) *workflowsv1.TargetEffectBindingProto {
	out := &workflowsv1.TargetEffectBindingProto{
		TargetCluster:         b.TargetCluster,
		TargetNamespace:       b.TargetNamespace,
		TargetKind:            b.TargetKind,
		TargetName:            b.TargetName,
		TargetUid:             b.TargetUID,
		ResourceRevision:      b.ResourceRevision,
		ReleaseName:           b.ReleaseName,
		ReleaseRevision:       b.ReleaseRevision,
		PlanId:                b.PlanID,
		PlanVersion:           b.PlanVersion,
		PlanHash:              b.PlanHash,
		ExecutionPolicy:       string(b.ExecutionPolicy),
		JobExecutionNamespace: b.JobExecutionNamespace,
		PreflightEvidenceHash: b.PreflightEvidenceHash,
		PreflightPointInTime:  b.PreflightPointInTime,
		PreflightRevalidation: b.PreflightRevalidation,
		LegacyDryRunForbidden: b.LegacyDryRunForbidden,
		ApprovalTokenId:       b.ApprovalTokenID,
	}
	if b.RollbackBinding != nil {
		out.RollbackBinding = &workflowsv1.RollbackBindingSummaryProto{
			PlanVersion:    b.RollbackBinding.PlanVersion,
			CurrentRelease: b.RollbackBinding.CurrentRelease,
			RestoreRelease: b.RollbackBinding.RestoreRelease,
			SnapshotHash:   b.RollbackBinding.SnapshotHash,
			TargetStage:    b.RollbackBinding.TargetStage,
			TargetCluster:  b.RollbackBinding.TargetCluster,
			SelectionMode:  b.RollbackBinding.SelectionMode,
		}
	}
	return out
}

func fromProtoTargetEffectBinding(p *workflowsv1.TargetEffectBindingProto) workflows.TargetEffectBinding {
	if p == nil {
		return workflows.TargetEffectBinding{LegacyDryRunForbidden: true}
	}
	b := workflows.TargetEffectBinding{
		TargetCluster:         p.GetTargetCluster(),
		TargetNamespace:       p.GetTargetNamespace(),
		TargetKind:            p.GetTargetKind(),
		TargetName:            p.GetTargetName(),
		TargetUID:             p.GetTargetUid(),
		ResourceRevision:      p.GetResourceRevision(),
		ReleaseName:           p.GetReleaseName(),
		ReleaseRevision:       p.GetReleaseRevision(),
		PlanID:                p.GetPlanId(),
		PlanVersion:           p.GetPlanVersion(),
		PlanHash:              p.GetPlanHash(),
		ExecutionPolicy:       workflows.ExecutionPolicyClass(p.GetExecutionPolicy()),
		JobExecutionNamespace: p.GetJobExecutionNamespace(),
		PreflightEvidenceHash: p.GetPreflightEvidenceHash(),
		PreflightPointInTime:  p.GetPreflightPointInTime(),
		PreflightRevalidation: p.GetPreflightRevalidation(),
		LegacyDryRunForbidden: true,
		ApprovalTokenID:       p.GetApprovalTokenId(),
	}
	if rb := p.GetRollbackBinding(); rb != nil {
		b.RollbackBinding = &engine.RollbackBinding{
			PlanVersion:    rb.GetPlanVersion(),
			CurrentRelease: rb.GetCurrentRelease(),
			RestoreRelease: rb.GetRestoreRelease(),
			SnapshotHash:   rb.GetSnapshotHash(),
			TargetStage:    rb.GetTargetStage(),
			TargetCluster:  rb.GetTargetCluster(),
			SelectionMode:  rb.GetSelectionMode(),
		}
	}
	return b
}

func toProtoRevalidationChecks(checks []workflows.RevalidationCheck) []*workflowsv1.RevalidationCheckProto {
	out := make([]*workflowsv1.RevalidationCheckProto, 0, len(checks))
	for i := range checks {
		c := &checks[i]
		out = append(out, toProtoRevalidationCheck(c))
	}
	return out
}

func toProtoRevalidationCheck(c *workflows.RevalidationCheck) *workflowsv1.RevalidationCheckProto {
	if c == nil {
		return nil
	}
	return &workflowsv1.RevalidationCheckProto{
		Phase:            c.Phase,
		Passed:           c.Passed,
		ObservedRevision: c.ObservedRevision,
		ObservedPlanHash: c.ObservedPlanHash,
		Mismatches:       slices.Clone(c.Mismatches),
		CheckedAtUnixMs:  unixMsOrZero(c.CheckedAt),
	}
}

func toProtoEffectAttempts(attempts []workflows.EffectAttemptRecord) []*workflowsv1.EffectAttemptRecordProto {
	out := make([]*workflowsv1.EffectAttemptRecordProto, 0, len(attempts))
	for i := range attempts {
		a := &attempts[i]
		out = append(out, &workflowsv1.EffectAttemptRecordProto{
			AttemptId:           a.AttemptID,
			AttemptNumber:       a.AttemptNumber,
			OperationKey:        a.OperationKey,
			TriggerKind:         a.TriggerKind,
			Outcome:             string(a.Outcome),
			ProviderAckId:       a.ProviderAckID,
			ProviderReceiptHash: a.ProviderReceiptHash,
			ErrorClass:          a.ErrorClass,
			ErrorMessage:        a.ErrorMessage,
			DispatchedAtUnixMs:  unixMsOrZero(a.DispatchedAt),
		})
	}
	return out
}

func toProtoReconcileDecisions(decisions []workflows.EffectReconcileDecision) []*workflowsv1.EffectReconcileDecisionProto {
	out := make([]*workflowsv1.EffectReconcileDecisionProto, 0, len(decisions))
	for i := range decisions {
		out = append(out, toProtoReconcileDecision(&decisions[i]))
	}
	return out
}

func toProtoReconcileDecision(d *workflows.EffectReconcileDecision) *workflowsv1.EffectReconcileDecisionProto {
	if d == nil {
		return nil
	}
	return &workflowsv1.EffectReconcileDecisionProto{
		Attribution:               string(d.Attribution),
		TargetAlreadyDesiredState: d.TargetAlreadyDesiredState,
		SafeToTransportRetry:      d.SafeToTransportRetry,
		ResultingPhase:            string(d.ResultingPhase),
		ProviderReceiptId:         d.ProviderReceiptID,
		Summary:                   d.Summary,
		RecordedAtUnixMs:          unixMsOrZero(d.RecordedAt),
	}
}
