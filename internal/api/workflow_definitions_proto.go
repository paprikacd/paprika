package apiserver

import (
	"slices"

	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/workflows"
)

func toProtoWorkflowDefinitionSummary(rec *workflows.WorkflowDefinitionRecord) *workflowsv1.WorkflowDefinitionSummary {
	latestPublished := int32(0)
	for i := range rec.PublishedVersions {
		if rec.PublishedVersions[i].Version > latestPublished {
			latestPublished = rec.PublishedVersions[i].Version
		}
	}
	return &workflowsv1.WorkflowDefinitionSummary{
		WorkflowId:             rec.WorkflowID,
		Namespace:              rec.Namespace,
		Project:                rec.Project,
		Title:                  rec.Draft.Title,
		DraftRevision:          rec.DraftRevision,
		BasedOnVersion:         rec.BasedOnVersion,
		LatestPublishedVersion: latestPublished,
		DraftValid:             rec.DraftValidation.Valid,
		DiagnosticCount:        clampIntToInt32(len(rec.DraftValidation.Diagnostics)),
		NodeCount:              clampIntToInt32(len(rec.Draft.Nodes)),
		UpdatedAtUnixMs:        rec.UpdatedAt.UnixMilli(),
	}
}

func toProtoWorkflowDefinitionDetail(rec *workflows.WorkflowDefinitionRecord) *workflowsv1.WorkflowDefinitionDetail {
	versions := make([]*workflowsv1.PublishedWorkflowVersionProto, 0, len(rec.PublishedVersions))
	for i := range rec.PublishedVersions {
		v := &rec.PublishedVersions[i]
		versions = append(versions, toProtoPublishedWorkflowVersion(v))
	}
	detail := &workflowsv1.WorkflowDefinitionDetail{
		WorkflowId:        rec.WorkflowID,
		Namespace:         rec.Namespace,
		Project:           rec.Project,
		DraftRevision:     rec.DraftRevision,
		BasedOnVersion:    rec.BasedOnVersion,
		Draft:             toProtoWorkflowGraphSpec(&rec.Draft),
		DraftValidation:   toProtoWorkflowValidation(&rec.DraftValidation),
		LastValidRevision: rec.LastValidRevision,
		PublishedVersions: versions,
		CreatedAtUnixMs:   rec.CreatedAt.UnixMilli(),
		UpdatedAtUnixMs:   rec.UpdatedAt.UnixMilli(),
		UpdatedBy:         rec.UpdatedBy,
	}
	if rec.LastValidSnapshot != nil {
		detail.LastValidSnapshot = toProtoWorkflowGraphSpec(rec.LastValidSnapshot)
	}
	return detail
}

func toProtoPublishedWorkflowVersion(v *workflows.PublishedWorkflowVersion) *workflowsv1.PublishedWorkflowVersionProto {
	return &workflowsv1.PublishedWorkflowVersionProto{
		Version:           v.Version,
		Digest:            v.Digest,
		PublishedAtUnixMs: v.PublishedAt.UnixMilli(),
		PublishedBy:       v.PublishedBy,
		ReleaseNote:       v.ReleaseNote,
		Spec:              toProtoWorkflowGraphSpec(&v.Spec),
	}
}

func toProtoWorkflowValidation(v *workflows.WorkflowValidationResult) *workflowsv1.WorkflowValidationResultProto {
	diags := make([]*workflowsv1.ValidationDiagnosticProto, 0, len(v.Diagnostics))
	for i := range v.Diagnostics {
		d := &v.Diagnostics[i]
		diags = append(diags, &workflowsv1.ValidationDiagnosticProto{
			Code:     d.Code,
			Severity: d.Severity,
			NodeId:   d.NodeID,
			Field:    d.Field,
			Message:  d.Message,
		})
	}
	return &workflowsv1.WorkflowValidationResultProto{
		Valid:       v.Valid,
		Diagnostics: diags,
	}
}

func toProtoWorkflowGraphSpec(spec *workflows.WorkflowGraphSpec) *workflowsv1.WorkflowGraphSpecProto {
	if spec == nil {
		return nil
	}
	nodes := make([]*workflowsv1.WorkflowNodeSpecProto, 0, len(spec.Nodes))
	for i := range spec.Nodes {
		nodes = append(nodes, toProtoWorkflowNodeSpec(&spec.Nodes[i]))
	}
	return &workflowsv1.WorkflowGraphSpecProto{
		SchemaVersion: clampIntToInt32(spec.SchemaVersion),
		Title:         spec.Title,
		Description:   spec.Description,
		TriggerPolicy: &workflowsv1.WorkflowTriggerPolicyProto{
			IncidentCoalescing:  string(spec.TriggerPolicy.IncidentCoalescing),
			ResourceConcurrency: string(spec.TriggerPolicy.ResourceConcurrency),
			ResourceLockKey:     spec.TriggerPolicy.ResourceLockKey,
		},
		Nodes: nodes,
	}
}

func toProtoWorkflowNodeSpec(n *workflows.WorkflowNodeSpec) *workflowsv1.WorkflowNodeSpecProto {
	p := &workflowsv1.WorkflowNodeSpecProto{
		Id:               n.ID,
		Title:            n.Title,
		Kind:             string(n.Kind),
		Order:            n.Order,
		GroupId:          n.GroupID,
		Position:         &workflowsv1.NodePositionProto{X: n.Position.X, Y: n.Position.Y, Manual: n.Position.Manual},
		Bindings:         toProtoNodeBindings(n.Bindings),
		DeclaredOutputs:  toProtoDeclaredOutputs(n.DeclaredOutputs),
		DependsOn:        slices.Clone(n.DependsOn),
		OptionalDepends:  slices.Clone(n.OptionalDepends),
		RequiresApproval: n.RequiresApproval,
		ScopeNamespaces:  slices.Clone(n.ScopeNamespaces),
		ScopeClusters:    slices.Clone(n.ScopeClusters),
	}
	if n.ActionRef != nil {
		p.ActionRef = toProtoPinnedActionEntry(*n.ActionRef)
	}
	if n.AgentConfig != nil {
		p.AgentConfig = toProtoAgentNodeConfig(n.AgentConfig)
	}
	if n.Condition != nil {
		p.Condition = &workflowsv1.ConditionNodeConfigProto{
			Expression:    n.Condition.Expression,
			TrueTarget:    n.Condition.TrueTarget,
			FalseTarget:   n.Condition.FalseTarget,
			UnknownTarget: n.Condition.UnknownTarget,
			UnknownLabel:  n.Condition.UnknownLabel,
		}
	}
	if n.FanIn != nil {
		p.FanIn = &workflowsv1.FanInNodeConfigProto{
			RequiredUpstream:    slices.Clone(n.FanIn.RequiredUpstream),
			OptionalUpstream:    slices.Clone(n.FanIn.OptionalUpstream),
			MinRequiredEvidence: n.FanIn.MinRequiredEvidence,
		}
	}
	return p
}

func toProtoPinnedActionEntry(ref workflows.PinnedActionRef) *workflowsv1.PinnedActionAllowlistEntry {
	return &workflowsv1.PinnedActionAllowlistEntry{
		ActionId:               ref.ActionID,
		Version:                ref.Version,
		Digest:                 ref.Digest,
		ImplementationIdentity: ref.ImplementationIdentity,
		EffectType:             ref.EffectType,
	}
}

func toProtoAgentNodeConfig(cfg *workflows.AgentNodeConfig) *workflowsv1.AgentNodeConfigProto {
	allowed := make([]*workflowsv1.PinnedActionAllowlistEntry, 0, len(cfg.AllowedActions))
	for i := range cfg.AllowedActions {
		allowed = append(allowed, toProtoPinnedActionEntry(cfg.AllowedActions[i]))
	}
	return &workflowsv1.AgentNodeConfigProto{
		Goal:              cfg.Goal,
		AllowedActions:    allowed,
		MaxToolCalls:      cfg.MaxToolCalls,
		MaxIterations:     cfg.MaxIterations,
		MaxDurationSec:    cfg.MaxDurationSec,
		OnMissingEvidence: cfg.OnMissingEvidence,
	}
}

func toProtoNodeBindings(bindings []workflows.NodeInputBinding) []*workflowsv1.NodeInputBindingProto {
	out := make([]*workflowsv1.NodeInputBindingProto, 0, len(bindings))
	for i := range bindings {
		b := &bindings[i]
		out = append(out, &workflowsv1.NodeInputBindingProto{
			InputName:        b.InputName,
			ExpectedType:     string(b.ExpectedType),
			Required:         b.Required,
			SourceNodeId:     b.SourceNodeID,
			SourceOutputName: b.SourceOutputName,
			SourceOutputType: string(b.SourceOutputType),
			LiteralJson:      b.LiteralJSON,
		})
	}
	return out
}

func toProtoDeclaredOutputs(fields []workflows.ActionFieldSpec) []*workflowsv1.DeclaredOutputFieldProto {
	out := make([]*workflowsv1.DeclaredOutputFieldProto, 0, len(fields))
	for i := range fields {
		f := &fields[i]
		out = append(out, &workflowsv1.DeclaredOutputFieldProto{
			Name:        f.Name,
			Type:        string(f.Type),
			Required:    f.Required,
			Nullable:    f.Nullable,
			Unit:        f.Unit,
			Description: f.Description,
		})
	}
	return out
}

func fromProtoWorkflowGraphSpec(p *workflowsv1.WorkflowGraphSpecProto) workflows.WorkflowGraphSpec {
	if p == nil {
		return workflows.WorkflowGraphSpec{SchemaVersion: workflows.WorkflowDefinitionSchemaVersion}
	}
	spec := workflows.WorkflowGraphSpec{
		SchemaVersion: int(p.GetSchemaVersion()),
		Title:         p.GetTitle(),
		Description:   p.GetDescription(),
		Nodes:         make([]workflows.WorkflowNodeSpec, 0, len(p.GetNodes())),
	}
	if spec.SchemaVersion == 0 {
		spec.SchemaVersion = workflows.WorkflowDefinitionSchemaVersion
	}
	if tp := p.GetTriggerPolicy(); tp != nil {
		spec.TriggerPolicy = workflows.TriggerPolicy{
			IncidentCoalescing:  workflows.IncidentCoalescingPolicy(tp.GetIncidentCoalescing()),
			ResourceConcurrency: workflows.ResourceConcurrencyPolicy(tp.GetResourceConcurrency()),
			ResourceLockKey:     tp.GetResourceLockKey(),
		}
	}
	for _, pn := range p.GetNodes() {
		spec.Nodes = append(spec.Nodes, fromProtoWorkflowNodeSpec(pn))
	}
	return spec
}

func fromProtoWorkflowNodeSpec(pn *workflowsv1.WorkflowNodeSpecProto) workflows.WorkflowNodeSpec {
	n := workflows.WorkflowNodeSpec{
		ID:               pn.GetId(),
		Title:            pn.GetTitle(),
		Kind:             workflows.WorkflowNodeKind(pn.GetKind()),
		Order:            pn.GetOrder(),
		GroupID:          pn.GetGroupId(),
		Bindings:         fromProtoNodeBindings(pn.GetBindings()),
		DeclaredOutputs:  fromProtoDeclaredOutputs(pn.GetDeclaredOutputs()),
		DependsOn:        slices.Clone(pn.GetDependsOn()),
		OptionalDepends:  slices.Clone(pn.GetOptionalDepends()),
		RequiresApproval: pn.GetRequiresApproval(),
		ScopeNamespaces:  slices.Clone(pn.GetScopeNamespaces()),
		ScopeClusters:    slices.Clone(pn.GetScopeClusters()),
	}
	if pos := pn.GetPosition(); pos != nil {
		n.Position = workflows.NodePosition{X: pos.GetX(), Y: pos.GetY(), Manual: pos.GetManual()}
	}
	if ref := pn.GetActionRef(); ref != nil {
		n.ActionRef = &workflows.PinnedActionRef{
			ActionID:               ref.GetActionId(),
			Version:                ref.GetVersion(),
			Digest:                 ref.GetDigest(),
			ImplementationIdentity: ref.GetImplementationIdentity(),
			EffectType:             ref.GetEffectType(),
		}
	}
	if ac := pn.GetAgentConfig(); ac != nil {
		n.AgentConfig = fromProtoAgentNodeConfig(ac)
	}
	if cond := pn.GetCondition(); cond != nil {
		n.Condition = &workflows.ConditionNodeConfig{
			Expression:    cond.GetExpression(),
			TrueTarget:    cond.GetTrueTarget(),
			FalseTarget:   cond.GetFalseTarget(),
			UnknownTarget: cond.GetUnknownTarget(),
			UnknownLabel:  cond.GetUnknownLabel(),
		}
	}
	if fi := pn.GetFanIn(); fi != nil {
		n.FanIn = &workflows.FanInNodeConfig{
			RequiredUpstream:    slices.Clone(fi.GetRequiredUpstream()),
			OptionalUpstream:    slices.Clone(fi.GetOptionalUpstream()),
			MinRequiredEvidence: fi.GetMinRequiredEvidence(),
		}
	}
	return n
}

func fromProtoAgentNodeConfig(ac *workflowsv1.AgentNodeConfigProto) *workflows.AgentNodeConfig {
	allowed := make([]workflows.PinnedActionRef, 0, len(ac.GetAllowedActions()))
	for _, a := range ac.GetAllowedActions() {
		allowed = append(allowed, workflows.PinnedActionRef{
			ActionID:               a.GetActionId(),
			Version:                a.GetVersion(),
			Digest:                 a.GetDigest(),
			ImplementationIdentity: a.GetImplementationIdentity(),
			EffectType:             a.GetEffectType(),
		})
	}
	return &workflows.AgentNodeConfig{
		Goal:              ac.GetGoal(),
		AllowedActions:    allowed,
		MaxToolCalls:      ac.GetMaxToolCalls(),
		MaxIterations:     ac.GetMaxIterations(),
		MaxDurationSec:    ac.GetMaxDurationSec(),
		OnMissingEvidence: ac.GetOnMissingEvidence(),
	}
}

func fromProtoNodeBindings(in []*workflowsv1.NodeInputBindingProto) []workflows.NodeInputBinding {
	out := make([]workflows.NodeInputBinding, 0, len(in))
	for _, b := range in {
		out = append(out, workflows.NodeInputBinding{
			InputName:        b.GetInputName(),
			ExpectedType:     workflows.FieldType(b.GetExpectedType()),
			Required:         b.GetRequired(),
			SourceNodeID:     b.GetSourceNodeId(),
			SourceOutputName: b.GetSourceOutputName(),
			SourceOutputType: workflows.FieldType(b.GetSourceOutputType()),
			LiteralJSON:      b.GetLiteralJson(),
		})
	}
	return out
}

func fromProtoDeclaredOutputs(in []*workflowsv1.DeclaredOutputFieldProto) []workflows.ActionFieldSpec {
	out := make([]workflows.ActionFieldSpec, 0, len(in))
	for _, f := range in {
		out = append(out, workflows.ActionFieldSpec{
			Name:        f.GetName(),
			Type:        workflows.FieldType(f.GetType()),
			Required:    f.GetRequired(),
			Nullable:    f.GetNullable(),
			Unit:        f.GetUnit(),
			Description: f.GetDescription(),
		})
	}
	return out
}

func toProtoWorkflowDiffProposal(p *workflows.WorkflowGraphDiffProposal) *workflowsv1.ProposeWorkflowDiffResponse {
	changes := make([]*workflowsv1.WorkflowGraphDiffChangeProto, 0, len(p.Changes))
	for i := range p.Changes {
		c := &p.Changes[i]
		changes = append(changes, &workflowsv1.WorkflowGraphDiffChangeProto{
			Category:  c.Category,
			Operation: c.Operation,
			TargetId:  c.TargetID,
			Summary:   c.Summary,
			Detail:    c.Detail,
			RiskLevel: c.RiskLevel,
		})
	}
	return &workflowsv1.ProposeWorkflowDiffResponse{
		ProposalId:         p.ProposalID,
		WorkflowId:         p.WorkflowID,
		BaseDraftRevision:  p.BaseDraftRevision,
		Prompt:             p.Prompt,
		Summary:            p.Summary,
		Changes:            changes,
		ProposedDraft:      toProtoWorkflowGraphSpec(&p.ProposedDraft),
		ProposedValidation: toProtoWorkflowValidation(&p.ProposedValidation),
		BoundaryNotice:     p.BoundaryNotice,
	}
}

func toProtoWorkflowTestPreview(r *workflows.WorkflowTestPreviewResult) *workflowsv1.TestWorkflowDraftResponse {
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
	diags := make([]*workflowsv1.ValidationDiagnosticProto, 0, len(r.Diagnostics))
	for i := range r.Diagnostics {
		d := &r.Diagnostics[i]
		diags = append(diags, &workflowsv1.ValidationDiagnosticProto{
			Code:     d.Code,
			Severity: d.Severity,
			NodeId:   d.NodeID,
			Field:    d.Field,
			Message:  d.Message,
		})
	}
	return &workflowsv1.TestWorkflowDraftResponse{
		WorkflowId:        r.WorkflowID,
		DraftRevision:     r.DraftRevision,
		Valid:             r.Valid,
		ProductionBlocked: r.ProductionBlocked,
		SafetyNotice:      r.SafetyNotice,
		BranchScenario:    r.BranchScenario,
		Steps:             steps,
		Diagnostics:       diags,
	}
}
