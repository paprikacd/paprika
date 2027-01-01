package apiserver

import (
	"context"
	"fmt"
	"strings"

	"connectrpc.com/connect"

	"github.com/benebsworth/paprika/internal/api/auth"
	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/workflows"
)

// GetRunInspector returns a strictly read-only inspection view combining authoritative #264
// runtime state, pinned #266 authored positions, #267 effect receipts, linked #221 captures /
// #234 checklists (keeping attestation, execution, and recovery separate), and paged #246 journal.
func (s *WorkflowPlatformServer) GetRunInspector(
	ctx context.Context,
	req *connect.Request[workflowsv1.GetRunInspectorRequest],
) (*connect.Response[workflowsv1.GetRunInspectorResponse], error) {
	run, ns, err := s.loadAuthorizedRunForInspector(ctx, req.Msg.GetNamespace(), req.Msg.GetRunId(), auth.ActionRead)
	if err != nil {
		return nil, err
	}

	defRec := s.loadAuthorizedWorkflowDefForRun(ctx, ns, run.PinnedWorkflow.WorkflowID)

	effects := s.loadRunEffectReceipts(ctx, ns, run.Project, run.RunID)
	linked := s.collectRunLinkedArtifacts(ctx, run)
	historyConfigured := s.client != nil

	view, buildErr := workflows.BuildRunInspectorView(
		run,
		defRec,
		effects,
		linked,
		int(req.Msg.GetPageSize()),
		req.Msg.GetPageToken(),
		historyConfigured,
	)
	if buildErr != nil {
		return nil, fleetInvalidArgument("%v", buildErr)
	}
	return connect.NewResponse(toProtoRunInspectorResponse(view)), nil
}

// TestRunRecordedInputs simulates a run's recorded inputs with every external effect stubbed
// (never dispatches live cluster calls).
func (s *WorkflowPlatformServer) TestRunRecordedInputs(
	ctx context.Context,
	req *connect.Request[workflowsv1.TestRunRecordedInputsRequest],
) (*connect.Response[workflowsv1.TestRunRecordedInputsResponse], error) {
	run, _, err := s.loadAuthorizedRunForInspector(ctx, req.Msg.GetNamespace(), req.Msg.GetRunId(), auth.ActionRead)
	if err != nil {
		return nil, err
	}
	res, testErr := workflows.TestRecordedRunInputs(run)
	if testErr != nil {
		return nil, fleetInvalidArgument("%v", testErr)
	}
	return connect.NewResponse(toProtoRecordedInputTestResponse(res)), nil
}

// ForkWorkflowRun creates a brand-new durable workflow run with fresh run and invocation
// identities derived from a historical run's pinned workflow and step set.
func (s *WorkflowPlatformServer) ForkWorkflowRun(
	ctx context.Context,
	req *connect.Request[workflowsv1.ForkWorkflowRunRequest],
) (*connect.Response[workflowsv1.ForkWorkflowRunResponse], error) {
	source, ns, err := s.loadAuthorizedRunForInspector(ctx, req.Msg.GetNamespace(), req.Msg.GetSourceRunId(), auth.ActionWrite)
	if err != nil {
		return nil, err
	}
	store, _, err := s.hydrateNamespaceRunStore(ctx, ns, source.Project)
	if err != nil {
		return nil, err
	}
	forked, forkErr := workflows.ForkWorkflowRunFromHistory(store, source, req.Msg.GetNewRunId(), principalSubject(ctx), s.now().UTC())
	if forkErr != nil {
		return nil, fleetInvalidArgument("%v", forkErr)
	}
	if err := s.persistWorkflowRunConfigMap(ctx, forked, nil); err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.ForkWorkflowRunResponse{
		SourceRunId:           source.RunID,
		ForkedRunId:           forked.RunID,
		PinnedWorkflowId:      forked.PinnedWorkflow.WorkflowID,
		PinnedWorkflowVersion: forked.PinnedWorkflow.Version,
		FreshInvocationCount:  clampIntToInt32(len(forked.Invocations)),
		ForkBoundaryNotice:    "Fork created a fresh durable run with new run, trigger, invocation, and logical effect identities.",
	}), nil
}

// PromoteRunToTemplateDraft saves an unpublished, disabled Workflow Studio draft (#266)
// from a historical run without automatically enabling or publishing it.
func (s *WorkflowPlatformServer) PromoteRunToTemplateDraft(
	ctx context.Context,
	req *connect.Request[workflowsv1.PromoteRunToTemplateDraftRequest],
) (*connect.Response[workflowsv1.PromoteRunToTemplateDraftResponse], error) {
	source, ns, err := s.loadAuthorizedRunForInspector(ctx, req.Msg.GetNamespace(), req.Msg.GetSourceRunId(), auth.ActionWrite)
	if err != nil {
		return nil, err
	}
	sourceDef := s.loadAuthorizedWorkflowDefForRun(ctx, ns, source.PinnedWorkflow.WorkflowID)
	promo, promoErr := workflows.PromoteRunToTemplateDraft(
		source,
		sourceDef,
		req.Msg.GetDraftWorkflowId(),
		req.Msg.GetTitle(),
		principalSubject(ctx),
		s.now().UTC(),
	)
	if promoErr != nil {
		return nil, fleetInvalidArgument("%v", promoErr)
	}
	defCopy := promo.Definition
	if err := s.persistWorkflowDefConfigMap(ctx, &defCopy, nil); err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.PromoteRunToTemplateDraftResponse{
		SourceRunId:     promo.SourceRunID,
		DraftWorkflowId: promo.DraftWorkflowID,
		DraftRevision:   promo.DraftRevision,
		Published:       promo.Published,
		AutoEnabled:     promo.AutoEnabled,
		BoundaryNotice:  promo.BoundaryNotice,
		Definition:      toProtoWorkflowDefinitionDetail(&defCopy),
	}), nil
}

func (s *WorkflowPlatformServer) loadAuthorizedWorkflowDefForRun(
	ctx context.Context,
	ns, wfID string,
) *workflows.WorkflowDefinitionRecord {
	id := strings.TrimSpace(wfID)
	if id == "" {
		return nil
	}
	loaded, _, loadErr := s.loadWorkflowDefConfigMap(ctx, ns, id)
	if loadErr != nil {
		return nil
	}
	if s.authorizeNamespaceProject(ctx, loaded.Namespace, loaded.Project, auth.ActionRead, auth.ResourcePipelines) != nil {
		return nil
	}
	return loaded
}

func (s *WorkflowPlatformServer) loadAuthorizedRunForInspector(
	ctx context.Context,
	namespace, runID string,
	action auth.Action,
) (*workflows.WorkflowRun, string, error) {
	trimmedID := strings.TrimSpace(runID)
	if trimmedID == "" {
		return nil, "", fleetInvalidArgument("run_id is required")
	}
	ns := defaultActionNamespace(namespace)
	run, _, err := s.loadWorkflowRunConfigMap(ctx, ns, trimmedID)
	if err != nil {
		return nil, "", err
	}
	if authErr := s.authorizeNamespaceProject(ctx, run.Namespace, run.Project, action, auth.ResourcePipelines); authErr != nil {
		return nil, "", connect.NewError(connect.CodePermissionDenied, authErr)
	}
	return run, ns, nil
}

func (s *WorkflowPlatformServer) loadRunEffectReceipts(ctx context.Context, ns, project, runID string) []workflows.EffectInvocationRecord {
	all, err := s.listAuthorizedEffectInvocations(ctx, ns, project)
	if err != nil {
		return nil
	}
	var out []workflows.EffectInvocationRecord
	for _, e := range all {
		if e.RunID == runID {
			out = append(out, *e)
		}
	}
	return out
}

func (s *WorkflowPlatformServer) collectRunLinkedArtifacts(_ context.Context, run *workflows.WorkflowRun) []workflows.LinkedArtifactState {
	var linked []workflows.LinkedArtifactState
	if inc := strings.TrimSpace(run.Trigger.IncidentID); inc != "" {
		linked = append(linked, workflows.LinkedArtifactState{
			Kind:             "casebook_capture",
			ID:               "casebook-" + inc,
			Title:            fmt.Sprintf("Incident capture (%s)", inc),
			AttestationState: "linked_by_incident",
			ExecutionState:   string(run.Phase),
			RecoveryState:    "evaluated_separately",
			Href:             "/dashboard/applications/?incident=" + inc,
		})
	}
	if run.Application != "" {
		linked = append(linked, workflows.LinkedArtifactState{
			Kind:             "evidence_checklist",
			ID:               "checklist-" + run.Application,
			Title:            fmt.Sprintf("Evidence checklist (%s)", run.Application),
			AttestationState: "independent_attestation",
			ExecutionState:   string(run.Phase),
			RecoveryState:    "evaluated_separately",
			Href:             fmt.Sprintf("/dashboard/application/?namespace=%s&name=%s", run.Namespace, run.Application),
		})
	}
	return linked
}
