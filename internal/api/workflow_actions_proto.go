package apiserver

import (
	"encoding/json"
	"math"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/workflows"
)

func clampIntToInt32(n int) int32 {
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	if n < math.MinInt32 {
		return math.MinInt32
	}
	return int32(n)
}

func toProtoWorkflowActionAdapters(items []workflows.AdapterCapability) []*paprikav1.WorkflowActionAdapter {
	out := make([]*paprikav1.WorkflowActionAdapter, 0, len(items))
	for i := range items {
		a := &items[i]
		out = append(out, &paprikav1.WorkflowActionAdapter{
			Kind:                    string(a.Kind),
			DisplayName:             a.DisplayName,
			Status:                  string(a.Status),
			Summary:                 a.Summary,
			UnavailableReason:       a.UnavailableReason,
			SupportsCancellation:    a.SupportsCancellation,
			SupportsAsyncCompletion: a.SupportsAsyncCompletion,
			RequiresPinnedImage:     a.RequiresPinnedImage,
			RequiresJobTransport:    a.RequiresJobTransport,
		})
	}
	return out
}

func toProtoWorkflowActionSummary(rec *workflows.ActionRecord) *paprikav1.WorkflowActionSummary {
	summary := &paprikav1.WorkflowActionSummary{
		ActionId:   rec.ActionID,
		Namespace:  rec.Namespace,
		Project:    rec.Project,
		Builtin:    rec.Builtin,
		Revision:   rec.Revision,
		UsageCount: clampIntToInt32(len(rec.UsedBy)),
	}
	if latest := rec.LatestPublishedVersion(); latest != nil {
		summary.LatestPublishedVersion = latest.Version
		summary.Title = latest.Spec.Title
		summary.Executor = string(latest.Spec.Executor)
		summary.EffectType = string(latest.Spec.EffectType)
		summary.EffectSummary = latest.Spec.EffectSummary
	}
	if rec.Draft != nil {
		summary.HasDraft = true
		summary.DraftVersion = rec.Draft.DraftVersion
		summary.DraftValidForPublish = rec.Draft.ValidForPublish
		summary.Title = rec.Draft.Spec.Title
		summary.Executor = string(rec.Draft.Spec.Executor)
		summary.EffectType = string(rec.Draft.Spec.EffectType)
		summary.EffectSummary = rec.Draft.Spec.EffectSummary
	}
	return summary
}

func toProtoWorkflowActionDetail(rec *workflows.ActionRecord) *paprikav1.WorkflowActionDetail {
	versions := make([]*paprikav1.WorkflowActionVersion, 0, len(rec.PublishedVersions))
	for i := range rec.PublishedVersions {
		versions = append(versions, toProtoWorkflowActionVersion(&rec.PublishedVersions[i]))
	}
	usages := make([]*paprikav1.WorkflowActionUsageRef, 0, len(rec.UsedBy))
	for _, u := range rec.UsedBy {
		usages = append(usages, &paprikav1.WorkflowActionUsageRef{
			Kind:          u.Kind,
			Namespace:     u.Namespace,
			Name:          u.Name,
			PinnedVersion: u.PinnedVersion,
			StepName:      u.StepName,
		})
	}
	var draft *paprikav1.WorkflowActionDraft
	if rec.Draft != nil {
		draft = &paprikav1.WorkflowActionDraft{
			DraftVersion:     rec.Draft.DraftVersion,
			BasedOnVersion:   rec.Draft.BasedOnVersion,
			UpdatedAtUnixMs:  unixMsOrZero(rec.Draft.UpdatedAt),
			UpdatedBy:        rec.Draft.UpdatedBy,
			Spec:             toProtoWorkflowActionSpec(&rec.Draft.Spec),
			ValidationIssues: toProtoWorkflowValidationIssues(rec.Draft.ValidationIssues),
			ValidForPublish:  rec.Draft.ValidForPublish,
		}
	}
	canonical := "{}"
	if encoded, err := json.MarshalIndent(rec, "", "  "); err == nil {
		canonical = string(encoded)
	}
	return &paprikav1.WorkflowActionDetail{
		ActionId:          rec.ActionID,
		Namespace:         rec.Namespace,
		Project:           rec.Project,
		Revision:          rec.Revision,
		Builtin:           rec.Builtin,
		PublishedVersions: versions,
		Draft:             draft,
		UsedBy:            usages,
		CanonicalJson:     canonical,
	}
}

func toProtoWorkflowActionVersion(v *workflows.ActionVersion) *paprikav1.WorkflowActionVersion {
	if v == nil {
		return nil
	}
	return &paprikav1.WorkflowActionVersion{
		Version:           v.Version,
		Digest:            v.Digest,
		PublishedAtUnixMs: unixMsOrZero(v.PublishedAt),
		PublishedBy:       v.PublishedBy,
		Summary:           v.Summary,
		Immutable:         v.Immutable,
		Spec:              toProtoWorkflowActionSpec(&v.Spec),
	}
}

func toProtoWorkflowActionSpec(spec *workflows.ActionContractSpec) *paprikav1.WorkflowActionContractSpec {
	if spec == nil {
		return nil
	}
	out := &paprikav1.WorkflowActionContractSpec{
		ActionId:               spec.ActionID,
		Title:                  spec.Title,
		Description:            spec.Description,
		Executor:               string(spec.Executor),
		ImplementationIdentity: spec.ImplementationIdentity,
		EffectType:             string(spec.EffectType),
		EffectSummary:          spec.EffectSummary,
		Inputs:                 toProtoWorkflowActionFields(spec.Inputs),
		Outputs:                toProtoWorkflowActionFields(spec.Outputs),
		VerificationRules:      toProtoWorkflowVerificationRules(spec.VerificationRules),
		TargetBinding: &paprikav1.WorkflowActionTargetBinding{
			PermittedConnections: append([]string(nil), spec.TargetBinding.PermittedConnections...),
			PermittedTargetKinds: append([]string(nil), spec.TargetBinding.PermittedTargetKinds...),
			PreconditionFields:   append([]string(nil), spec.TargetBinding.PreconditionFields...),
			OnTargetConflict:     string(spec.TargetBinding.OnTargetConflict),
			DefaultConnection:    spec.TargetBinding.DefaultConnection,
		},
		Credentials:       toProtoWorkflowCredentials(spec.Credentials),
		Capabilities:      toProtoWorkflowCapabilities(&spec.Capabilities),
		FixtureValuesJson: spec.FixtureValuesJSON,
	}
	if spec.JobTransport != nil {
		out.JobTransport = &paprikav1.WorkflowActionJobTransport{
			PinnedImage:             spec.JobTransport.PinnedImage,
			InputMode:               spec.JobTransport.InputMode,
			InputPath:               spec.JobTransport.InputPath,
			OutputMode:              spec.JobTransport.OutputMode,
			OutputPath:              spec.JobTransport.OutputPath,
			Command:                 append([]string(nil), spec.JobTransport.Command...),
			SecurityContextEnforced: spec.JobTransport.SecurityContextEnforced,
			DataTransportNotice:     spec.JobTransport.DataTransportNotice,
		}
	}
	return out
}

func toProtoWorkflowActionFields(fields []workflows.ActionFieldSpec) []*paprikav1.WorkflowActionField {
	out := make([]*paprikav1.WorkflowActionField, 0, len(fields))
	for i := range fields {
		f := &fields[i]
		pf := &paprikav1.WorkflowActionField{
			Name:        f.Name,
			Label:       f.Label,
			Type:        string(f.Type),
			Required:    f.Required,
			Nullable:    f.Nullable,
			Unit:        f.Unit,
			DefaultJson: f.DefaultJSON,
			BindingHint: f.BindingHint,
			Description: f.Description,
		}
		if f.Constraints != nil {
			pf.Constraints = toProtoFieldConstraints(f.Constraints)
		}
		out = append(out, pf)
	}
	return out
}

func toProtoFieldConstraints(c *workflows.FieldConstraints) *paprikav1.WorkflowActionFieldConstraints {
	pc := &paprikav1.WorkflowActionFieldConstraints{
		Min:        c.Min,
		Max:        c.Max,
		Pattern:    c.Pattern,
		EnumValues: append([]string(nil), c.EnumValues...),
		ItemType:   c.ItemType,
	}
	if c.MinLength != nil {
		v := clampIntToInt32(*c.MinLength)
		pc.MinLength = &v
	}
	if c.MaxLength != nil {
		v := clampIntToInt32(*c.MaxLength)
		pc.MaxLength = &v
	}
	return pc
}

func toProtoWorkflowVerificationRules(rules []workflows.VerificationRule) []*paprikav1.WorkflowActionVerificationRule {
	out := make([]*paprikav1.WorkflowActionVerificationRule, 0, len(rules))
	for _, r := range rules {
		out = append(out, &paprikav1.WorkflowActionVerificationRule{
			Name:        r.Name,
			ObservedKey: r.ObservedKey,
			Operator:    r.Operator,
			ExpectedRef: r.ExpectedRef,
			Description: r.Description,
		})
	}
	return out
}

func toProtoWorkflowCredentials(creds []workflows.CredentialBindingSpec) []*paprikav1.WorkflowActionCredentialRef {
	out := make([]*paprikav1.WorkflowActionCredentialRef, 0, len(creds))
	for _, c := range creds {
		out = append(out, &paprikav1.WorkflowActionCredentialRef{
			RefName:            c.RefName,
			SecretRef:          c.SecretRef,
			ConnectionScope:    c.ConnectionScope,
			RequiredPermission: c.RequiredPermission,
			RedactedInReceipts: c.RedactedInReceipts,
		})
	}
	return out
}

func toProtoWorkflowCapabilities(c *workflows.ActionCapabilities) *paprikav1.WorkflowActionCapabilities {
	return &paprikav1.WorkflowActionCapabilities{
		TimeoutSeconds:         clampIntToInt32(c.TimeoutSeconds),
		MaxAttempts:            clampIntToInt32(c.MaxAttempts),
		OperationKeyTemplate:   c.OperationKeyTemplate,
		Cancellation:           string(c.Cancellation),
		CancellationDetail:     c.CancellationDetail,
		AsyncCompletion:        string(c.AsyncCompletion),
		AsyncDetail:            c.AsyncDetail,
		RetryClassification:    string(c.RetryClassification),
		RetryableErrors:        append([]string(nil), c.RetryableErrors...),
		Reconciliation:         string(c.Reconciliation),
		ReconciliationDetail:   c.ReconciliationDetail,
		Verification:           string(c.Verification),
		VerificationSummary:    c.VerificationSummary,
		RecoveryBoundaryNotice: c.RecoveryBoundaryNotice,
		Compensation: &paprikav1.WorkflowActionCompensation{
			Supported:            c.Compensation.Supported,
			CompensationActionId: c.Compensation.CompensationActionID,
			Description:          c.Compensation.Description,
		},
	}
}

func toProtoWorkflowValidationIssues(issues []workflows.ValidationIssue) []*paprikav1.WorkflowActionValidationIssue {
	out := make([]*paprikav1.WorkflowActionValidationIssue, 0, len(issues))
	for _, issue := range issues {
		out = append(out, &paprikav1.WorkflowActionValidationIssue{
			Severity: issue.Severity,
			Code:     issue.Code,
			Field:    issue.Field,
			Message:  issue.Message,
		})
	}
	return out
}

func toProtoWorkflowFixtureResult(res *workflows.ActionFixtureResult) *paprikav1.WorkflowActionFixtureResult {
	steps := make([]*paprikav1.WorkflowActionFixtureStep, 0, len(res.Steps))
	for _, st := range res.Steps {
		steps = append(steps, &paprikav1.WorkflowActionFixtureStep{
			Name:   st.Name,
			Status: st.Status,
			Detail: st.Detail,
		})
	}
	bindings := make([]*paprikav1.WorkflowActionDownstreamBinding, 0, len(res.DownstreamBindings))
	for _, b := range res.DownstreamBindings {
		bindings = append(bindings, &paprikav1.WorkflowActionDownstreamBinding{
			FieldName: b.FieldName,
			Bound:     b.Bound,
			ValueJson: b.ValueJSON,
			BlockedBy: toProtoWorkflowValidationIssues(b.BlockedBy),
		})
	}
	out := &paprikav1.WorkflowActionFixtureResult{
		Scenario:               string(res.Scenario),
		Outcome:                string(res.Outcome),
		Valid:                  res.Valid,
		Stubbed:                res.Stubbed,
		ProductionCallBlocked:  res.ProductionCallBlocked,
		SafetyNotice:           res.SafetyNotice,
		Summary:                res.Summary,
		Steps:                  steps,
		ValidationIssues:       toProtoWorkflowValidationIssues(res.ValidationIssues),
		SyntheticResultJson:    res.SyntheticResultJSON,
		SanitizedReceiptJson:   res.SanitizedReceiptJSON,
		DownstreamBindings:     bindings,
		CredentialsRedacted:    res.CredentialsRedacted,
		RecoveryBoundaryNotice: res.RecoveryBoundaryNotice,
	}
	if res.ResolvedConnection != nil {
		out.ResolvedConnection = &paprikav1.WorkflowActionResolvedConnection{
			ConnectionId:       res.ResolvedConnection.ConnectionID,
			Resolved:           res.ResolvedConnection.Resolved,
			Authorized:         res.ResolvedConnection.Authorized,
			CredentialRefNames: append([]string(nil), res.ResolvedConnection.CredentialRefNames...),
			RedactedInReceipts: res.ResolvedConnection.RedactedInReceipts,
			Reason:             res.ResolvedConnection.Reason,
		}
	}
	if res.Preview != nil {
		out.Preview = &paprikav1.WorkflowActionOperationPreview{
			TargetKind:         res.Preview.TargetKind,
			TargetRef:          res.Preview.TargetRef,
			ExpectedRevision:   res.Preview.ExpectedRevision,
			ObservedRevision:   res.Preview.ObservedRevision,
			DiffLines:          append([]string(nil), res.Preview.DiffLines...),
			OperationKey:       res.Preview.OperationKey,
			TransportSummary:   res.Preview.TransportSummary,
			ConflictAction:     res.Preview.ConflictAction,
			ReconciliationStep: res.Preview.ReconciliationStep,
		}
	}
	return out
}

func fromProtoWorkflowActionSpec(p *paprikav1.WorkflowActionContractSpec) workflows.ActionContractSpec {
	spec := workflows.ActionContractSpec{
		ActionID:               p.GetActionId(),
		Title:                  p.GetTitle(),
		Description:            p.GetDescription(),
		Executor:               workflows.AdapterKind(p.GetExecutor()),
		ImplementationIdentity: p.GetImplementationIdentity(),
		EffectType:             workflows.EffectType(p.GetEffectType()),
		EffectSummary:          p.GetEffectSummary(),
		Inputs:                 fromProtoWorkflowActionFields(p.GetInputs()),
		Outputs:                fromProtoWorkflowActionFields(p.GetOutputs()),
		VerificationRules:      fromProtoWorkflowVerificationRules(p.GetVerificationRules()),
		Credentials:            fromProtoWorkflowCredentials(p.GetCredentials()),
		FixtureValuesJSON:      p.GetFixtureValuesJson(),
	}
	if tb := p.GetTargetBinding(); tb != nil {
		spec.TargetBinding = workflows.ActionTargetBinding{
			PermittedConnections: append([]string(nil), tb.GetPermittedConnections()...),
			PermittedTargetKinds: append([]string(nil), tb.GetPermittedTargetKinds()...),
			PreconditionFields:   append([]string(nil), tb.GetPreconditionFields()...),
			OnTargetConflict:     workflows.TargetConflictMode(tb.GetOnTargetConflict()),
			DefaultConnection:    tb.GetDefaultConnection(),
		}
	}
	if jt := p.GetJobTransport(); jt != nil {
		spec.JobTransport = &workflows.JobTransportSpec{
			PinnedImage:             jt.GetPinnedImage(),
			InputMode:               jt.GetInputMode(),
			InputPath:               jt.GetInputPath(),
			OutputMode:              jt.GetOutputMode(),
			OutputPath:              jt.GetOutputPath(),
			Command:                 append([]string(nil), jt.GetCommand()...),
			SecurityContextEnforced: jt.GetSecurityContextEnforced(),
			DataTransportNotice:     jt.GetDataTransportNotice(),
		}
	}
	if capProto := p.GetCapabilities(); capProto != nil {
		spec.Capabilities = fromProtoWorkflowCapabilities(capProto)
	}
	return spec
}

func fromProtoWorkflowActionFields(fields []*paprikav1.WorkflowActionField) []workflows.ActionFieldSpec {
	out := make([]workflows.ActionFieldSpec, 0, len(fields))
	for _, f := range fields {
		item := workflows.ActionFieldSpec{
			Name:        f.GetName(),
			Label:       f.GetLabel(),
			Type:        workflows.FieldType(f.GetType()),
			Required:    f.GetRequired(),
			Nullable:    f.GetNullable(),
			Unit:        f.GetUnit(),
			DefaultJSON: f.GetDefaultJson(),
			BindingHint: f.GetBindingHint(),
			Description: f.GetDescription(),
		}
		if c := f.GetConstraints(); c != nil {
			item.Constraints = fromProtoFieldConstraints(c)
		}
		out = append(out, item)
	}
	return out
}

func fromProtoFieldConstraints(c *paprikav1.WorkflowActionFieldConstraints) *workflows.FieldConstraints {
	fc := &workflows.FieldConstraints{
		Min:        c.Min,
		Max:        c.Max,
		Pattern:    c.GetPattern(),
		EnumValues: append([]string(nil), c.GetEnumValues()...),
		ItemType:   c.GetItemType(),
	}
	if c.MinLength != nil {
		v := int(*c.MinLength)
		fc.MinLength = &v
	}
	if c.MaxLength != nil {
		v := int(*c.MaxLength)
		fc.MaxLength = &v
	}
	return fc
}

func fromProtoWorkflowVerificationRules(rules []*paprikav1.WorkflowActionVerificationRule) []workflows.VerificationRule {
	out := make([]workflows.VerificationRule, 0, len(rules))
	for _, r := range rules {
		out = append(out, workflows.VerificationRule{
			Name:        r.GetName(),
			ObservedKey: r.GetObservedKey(),
			Operator:    r.GetOperator(),
			ExpectedRef: r.GetExpectedRef(),
			Description: r.GetDescription(),
		})
	}
	return out
}

func fromProtoWorkflowCredentials(creds []*paprikav1.WorkflowActionCredentialRef) []workflows.CredentialBindingSpec {
	out := make([]workflows.CredentialBindingSpec, 0, len(creds))
	for _, c := range creds {
		out = append(out, workflows.CredentialBindingSpec{
			RefName:            c.GetRefName(),
			SecretRef:          c.GetSecretRef(),
			ConnectionScope:    c.GetConnectionScope(),
			RequiredPermission: c.GetRequiredPermission(),
			RedactedInReceipts: c.GetRedactedInReceipts(),
		})
	}
	return out
}

func fromProtoWorkflowCapabilities(c *paprikav1.WorkflowActionCapabilities) workflows.ActionCapabilities {
	caps := workflows.ActionCapabilities{
		TimeoutSeconds:         int(c.GetTimeoutSeconds()),
		MaxAttempts:            int(c.GetMaxAttempts()),
		OperationKeyTemplate:   c.GetOperationKeyTemplate(),
		Cancellation:           workflows.CancellationMode(c.GetCancellation()),
		CancellationDetail:     c.GetCancellationDetail(),
		AsyncCompletion:        workflows.AsyncMode(c.GetAsyncCompletion()),
		AsyncDetail:            c.GetAsyncDetail(),
		RetryClassification:    workflows.RetryClass(c.GetRetryClassification()),
		RetryableErrors:        append([]string(nil), c.GetRetryableErrors()...),
		Reconciliation:         workflows.ReconciliationMode(c.GetReconciliation()),
		ReconciliationDetail:   c.GetReconciliationDetail(),
		Verification:           workflows.VerificationMode(c.GetVerification()),
		VerificationSummary:    c.GetVerificationSummary(),
		RecoveryBoundaryNotice: c.GetRecoveryBoundaryNotice(),
	}
	if comp := c.GetCompensation(); comp != nil {
		caps.Compensation = workflows.CompensationCapability{
			Supported:            comp.GetSupported(),
			CompensationActionID: comp.GetCompensationActionId(),
			Description:          comp.GetDescription(),
		}
	}
	return caps
}
