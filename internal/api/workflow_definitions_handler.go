package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/auth"
	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/workflows"
)

const (
	workflowDefKindLabel    = "paprika.io/kind"
	workflowDefKindValue    = "workflow-definition"
	workflowDefProjectLabel = "paprika.io/project"
	workflowDefIDAnnotation = "paprika.io/workflow-id"
	workflowDefPayloadKey   = "workflow-definition.json"
)

// ListWorkflowDefinitions lists durable workflow definitions in scope (never fabricates demo workflows).
func (s *WorkflowPlatformServer) ListWorkflowDefinitions(
	ctx context.Context,
	req *connect.Request[workflowsv1.ListWorkflowDefinitionsRequest],
) (*connect.Response[workflowsv1.ListWorkflowDefinitionsResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	recs, err := s.listAuthorizedWorkflowDefs(ctx, strings.TrimSpace(req.Msg.GetNamespace()), strings.TrimSpace(req.Msg.GetProject()))
	if err != nil {
		return nil, err
	}
	summaries := make([]*workflowsv1.WorkflowDefinitionSummary, 0, len(recs))
	for _, r := range recs {
		summaries = append(summaries, toProtoWorkflowDefinitionSummary(r))
	}
	return connect.NewResponse(&workflowsv1.ListWorkflowDefinitionsResponse{
		Workflows:         summaries,
		DraftBoundaryNote: workflows.DraftChangesBoundaryNotice,
		AuthoredEdgeNote:  workflows.AuthoredEdgeBoundaryNotice,
	}), nil
}

// GetWorkflowDefinition returns the canonical draft, last valid preview, and immutable published versions.
func (s *WorkflowPlatformServer) GetWorkflowDefinition(
	ctx context.Context,
	req *connect.Request[workflowsv1.GetWorkflowDefinitionRequest],
) (*connect.Response[workflowsv1.GetWorkflowDefinitionResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	wfID := strings.TrimSpace(req.Msg.GetWorkflowId())
	if wfID == "" {
		return nil, fleetInvalidArgument("workflow_id is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	rec, _, err := s.loadWorkflowDefConfigMap(ctx, ns, wfID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	return connect.NewResponse(&workflowsv1.GetWorkflowDefinitionResponse{
		Workflow:          toProtoWorkflowDefinitionDetail(rec),
		DraftBoundaryNote: workflows.DraftChangesBoundaryNotice,
		AuthoredEdgeNote:  workflows.AuthoredEdgeBoundaryNotice,
	}), nil
}

// SaveWorkflowDraft creates or updates the canonical workflow draft with optimistic revision guards.
// Invalid drafts are retained while preserving LastValidSnapshot for safe editing recovery.
func (s *WorkflowPlatformServer) SaveWorkflowDraft(
	ctx context.Context,
	req *connect.Request[workflowsv1.SaveWorkflowDraftRequest],
) (*connect.Response[workflowsv1.SaveWorkflowDraftResponse], error) {
	if req == nil || req.Msg == nil || req.Msg.GetDraft() == nil {
		return nil, fleetInvalidArgument("workflow draft is required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	wfID := strings.TrimSpace(req.Msg.GetWorkflowId())
	if wfID == "" {
		return nil, fleetInvalidArgument("workflow_id is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	proj := defaultActionProject(req.Msg.GetProject())
	if authErr := s.authorizeNamespaceProject(ctx, ns, proj, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}

	actor := principalSubject(ctx)
	draftSpec := fromProtoWorkflowGraphSpec(req.Msg.GetDraft())
	lookup := s.buildPublishedActionLookup(ctx, ns)

	existing, cm, loadErr := s.loadWorkflowDefConfigMap(ctx, ns, wfID)
	if loadErr != nil {
		if connect.CodeOf(loadErr) != connect.CodeNotFound {
			return nil, loadErr
		}
		return s.createInitialWorkflowDraft(ctx, wfID, ns, proj, actor, &draftSpec, lookup)
	}

	return s.updateExistingWorkflowDraft(ctx, existing, cm, req.Msg.GetExpectedRevision(), &draftSpec, actor, lookup)
}

func (s *WorkflowPlatformServer) createInitialWorkflowDraft(
	ctx context.Context,
	wfID, ns, proj, actor string,
	draftSpec *workflows.WorkflowGraphSpec,
	lookup workflows.PublishedActionLookup,
) (*connect.Response[workflowsv1.SaveWorkflowDraftResponse], error) {
	created, err := workflows.NewWorkflowDefinition(wfID, ns, proj, actor, draftSpec, lookup, s.now().UTC())
	if err != nil {
		return nil, fleetInvalidArgument("%v", err)
	}
	if err := s.persistWorkflowDefConfigMap(ctx, created, nil); err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.SaveWorkflowDraftResponse{
		Workflow:       toProtoWorkflowDefinitionDetail(created),
		ServerRevision: created.DraftRevision,
	}), nil
}

func (s *WorkflowPlatformServer) updateExistingWorkflowDraft(
	ctx context.Context,
	existing *workflows.WorkflowDefinitionRecord,
	cm *corev1.ConfigMap,
	expectedRev int32,
	draftSpec *workflows.WorkflowGraphSpec,
	actor string,
	lookup workflows.PublishedActionLookup,
) (*connect.Response[workflowsv1.SaveWorkflowDraftResponse], error) {
	if err := workflows.SaveWorkflowDraft(existing, expectedRev, draftSpec, actor, lookup, s.now().UTC()); err != nil {
		if errors.Is(err, workflows.ErrDraftRevisionConflict) {
			return connect.NewResponse(&workflowsv1.SaveWorkflowDraftResponse{
				Workflow:        toProtoWorkflowDefinitionDetail(existing),
				Conflict:        true,
				ServerRevision:  existing.DraftRevision,
				ConflictMessage: err.Error(),
			}), nil
		}
		return nil, fleetInvalidArgument("%v", err)
	}
	if err := s.persistWorkflowDefConfigMap(ctx, existing, cm); err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.SaveWorkflowDraftResponse{
		Workflow:       toProtoWorkflowDefinitionDetail(existing),
		ServerRevision: existing.DraftRevision,
	}), nil
}

// ValidateWorkflowDraft validates a draft without persisting it.
func (s *WorkflowPlatformServer) ValidateWorkflowDraft(
	ctx context.Context,
	req *connect.Request[workflowsv1.ValidateWorkflowDraftRequest],
) (*connect.Response[workflowsv1.ValidateWorkflowDraftResponse], error) {
	if req == nil || req.Msg == nil || req.Msg.GetDraft() == nil {
		return nil, fleetInvalidArgument("workflow draft is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	proj := defaultActionProject(req.Msg.GetProject())
	if authErr := s.authorizeNamespaceProject(ctx, ns, proj, auth.ActionRead, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	draftSpec := fromProtoWorkflowGraphSpec(req.Msg.GetDraft())
	res := workflows.ValidateWorkflowGraph(&draftSpec, s.buildPublishedActionLookup(ctx, ns))
	return connect.NewResponse(&workflowsv1.ValidateWorkflowDraftResponse{
		Validation: toProtoWorkflowValidation(&res),
	}), nil
}

// PublishWorkflowVersion validates the persisted draft and appends an immutable published version.
func (s *WorkflowPlatformServer) PublishWorkflowVersion(
	ctx context.Context,
	req *connect.Request[workflowsv1.PublishWorkflowVersionRequest],
) (*connect.Response[workflowsv1.PublishWorkflowVersionResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	wfID := strings.TrimSpace(req.Msg.GetWorkflowId())
	if wfID == "" {
		return nil, fleetInvalidArgument("workflow_id is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	rec, cm, err := s.loadWorkflowDefConfigMap(ctx, ns, wfID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	ver, pubErr := workflows.PublishWorkflowVersion(
		rec,
		req.Msg.GetExpectedRevision(),
		req.Msg.GetReleaseNote(),
		principalSubject(ctx),
		s.buildPublishedActionLookup(ctx, ns),
		s.now().UTC(),
	)
	if pubErr != nil {
		if errors.Is(pubErr, workflows.ErrDraftRevisionConflict) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, pubErr)
		}
		return nil, fleetInvalidArgument("%v", pubErr)
	}
	if err := s.persistWorkflowDefConfigMap(ctx, rec, cm); err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.PublishWorkflowVersionResponse{
		Workflow:          toProtoWorkflowDefinitionDetail(rec),
		Published:         toProtoPublishedWorkflowVersion(ver),
		DraftBoundaryNote: workflows.DraftChangesBoundaryNotice,
	}), nil
}

// ProposeWorkflowDiff synthesizes an inspectable AI graph diff without modifying persisted state.
func (s *WorkflowPlatformServer) ProposeWorkflowDiff(
	ctx context.Context,
	req *connect.Request[workflowsv1.ProposeWorkflowDiffRequest],
) (*connect.Response[workflowsv1.ProposeWorkflowDiffResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	wfID := strings.TrimSpace(req.Msg.GetWorkflowId())
	if wfID == "" {
		return nil, fleetInvalidArgument("workflow_id is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	rec, err := s.resolveDraftForInspection(ctx, ns, req.Msg.GetProject(), wfID, req.Msg.GetDraftOverride(), auth.ActionWrite)
	if err != nil {
		return nil, err
	}
	prop, propErr := workflows.ProposeWorkflowDiff(rec, req.Msg.GetPrompt(), s.buildPublishedActionLookup(ctx, ns))
	if propErr != nil {
		return nil, fleetInvalidArgument("%v", propErr)
	}
	return connect.NewResponse(toProtoWorkflowDiffProposal(prop)), nil
}

// TestWorkflowDraft runs a strictly non-mutating stubbed preview of the current draft.
func (s *WorkflowPlatformServer) TestWorkflowDraft(
	ctx context.Context,
	req *connect.Request[workflowsv1.TestWorkflowDraftRequest],
) (*connect.Response[workflowsv1.TestWorkflowDraftResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	wfID := strings.TrimSpace(req.Msg.GetWorkflowId())
	if wfID == "" {
		return nil, fleetInvalidArgument("workflow_id is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	rec, err := s.resolveDraftForInspection(ctx, ns, req.Msg.GetProject(), wfID, req.Msg.GetDraftOverride(), auth.ActionRead)
	if err != nil {
		return nil, err
	}
	preview := workflows.PreviewWorkflowDraft(rec, req.Msg.GetBranchScenario(), s.buildPublishedActionLookup(ctx, ns))
	return connect.NewResponse(toProtoWorkflowTestPreview(&preview)), nil
}

func (s *WorkflowPlatformServer) resolveDraftForInspection(
	ctx context.Context,
	ns, project, wfID string,
	override *workflowsv1.WorkflowGraphSpecProto,
	action auth.Action,
) (*workflows.WorkflowDefinitionRecord, error) {
	if override != nil {
		proj := defaultActionProject(project)
		if authErr := s.authorizeNamespaceProject(ctx, ns, proj, action, auth.ResourcePipelines); authErr != nil {
			return nil, connect.NewError(connect.CodePermissionDenied, authErr)
		}
		spec := fromProtoWorkflowGraphSpec(override)
		return &workflows.WorkflowDefinitionRecord{
			WorkflowID: wfID,
			Namespace:  ns,
			Project:    proj,
			Draft:      spec,
		}, nil
	}
	rec, _, err := s.loadWorkflowDefConfigMap(ctx, ns, wfID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, action, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	return rec, nil
}

func (s *WorkflowPlatformServer) buildPublishedActionLookup(ctx context.Context, ns string) workflows.PublishedActionLookup {
	if s.client == nil {
		return nil
	}
	var list corev1.ConfigMapList
	if err := s.client.List(ctx, &list, client.InNamespace(ns), client.MatchingLabels{
		workflowActionKindLabel: workflowActionKindValue,
	}); err != nil {
		return nil
	}
	if len(list.Items) == 0 {
		return nil
	}
	byKey := make(map[string]*workflows.ActionVersion)
	for i := range list.Items {
		raw := list.Items[i].Data[workflowActionPayloadKey]
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var rec workflows.ActionRecord
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			continue
		}
		for j := range rec.PublishedVersions {
			v := rec.PublishedVersions[j]
			key := fmt.Sprintf("%s@%d", rec.ActionID, v.Version)
			vCopy := v
			byKey[key] = &vCopy
		}
	}
	if len(byKey) == 0 {
		return nil
	}
	return func(actionID string, version int32) (*workflows.ActionVersion, bool) {
		v, ok := byKey[fmt.Sprintf("%s@%d", actionID, version)]
		return v, ok
	}
}

func (s *WorkflowPlatformServer) listAuthorizedWorkflowDefs(
	ctx context.Context,
	namespace, project string,
) ([]*workflows.WorkflowDefinitionRecord, error) {
	if s.client == nil {
		return nil, nil
	}
	var list corev1.ConfigMapList
	opts := []client.ListOption{client.MatchingLabels{workflowDefKindLabel: workflowDefKindValue}}
	if namespace != "" {
		opts = append(opts, client.InNamespace(namespace))
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, fmt.Errorf("list workflow definitions: %w", err)
	}
	var recs []*workflows.WorkflowDefinitionRecord
	for i := range list.Items {
		rec, ok := decodeWorkflowDefRecord(&list.Items[i])
		if !ok {
			continue
		}
		if project != "" && rec.Project != project {
			continue
		}
		if s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourcePipelines) != nil {
			continue
		}
		recs = append(recs, rec)
	}
	sort.Slice(recs, func(i, j int) bool {
		if recs[i].UpdatedAt.Equal(recs[j].UpdatedAt) {
			return recs[i].WorkflowID < recs[j].WorkflowID
		}
		return recs[i].UpdatedAt.After(recs[j].UpdatedAt)
	})
	return recs, nil
}

func (s *WorkflowPlatformServer) loadWorkflowDefConfigMap(
	ctx context.Context,
	ns, wfID string,
) (*workflows.WorkflowDefinitionRecord, *corev1.ConfigMap, error) {
	return loadTypedWorkflowConfigMap(ctx, s.client, ns, workflowDefConfigMapName(wfID), "workflow definition", wfID, decodeWorkflowDefRecord)
}

func (s *WorkflowPlatformServer) persistWorkflowDefConfigMap(
	ctx context.Context,
	rec *workflows.WorkflowDefinitionRecord,
	existing *corev1.ConfigMap,
) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal workflow definition %s: %w", rec.WorkflowID, err)
	}
	cmName := workflowDefConfigMapName(rec.WorkflowID)
	labels := map[string]string{
		workflowDefKindLabel:    workflowDefKindValue,
		workflowDefProjectLabel: defaultActionProject(rec.Project),
	}
	annotations := map[string]string{
		workflowDefIDAnnotation: rec.WorkflowID,
	}
	if existing != nil {
		updated := existing.DeepCopy()
		updated.Labels = labels
		updated.Annotations = annotations
		if updated.Data == nil {
			updated.Data = make(map[string]string)
		}
		updated.Data[workflowDefPayloadKey] = string(raw)
		if err := s.client.Update(ctx, updated); err != nil {
			return fmt.Errorf("update workflow definition ConfigMap: %w", err)
		}
		return nil
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:        cmName,
			Namespace:   rec.Namespace,
			Labels:      labels,
			Annotations: annotations,
		},
		Data: map[string]string{workflowDefPayloadKey: string(raw)},
	}
	if err := s.client.Create(ctx, cm); err != nil {
		return fmt.Errorf("create workflow definition ConfigMap: %w", err)
	}
	return nil
}

func decodeWorkflowDefRecord(cm *corev1.ConfigMap) (*workflows.WorkflowDefinitionRecord, bool) {
	raw := cm.Data[workflowDefPayloadKey]
	if raw == "" {
		return nil, false
	}
	var rec workflows.WorkflowDefinitionRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, false
	}
	if rec.Namespace == "" {
		rec.Namespace = cm.Namespace
	}
	return &rec, true
}

func workflowDefConfigMapName(wfID string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(wfID))))
	return "paprika-wfdef-" + hex.EncodeToString(sum[:8])
}
