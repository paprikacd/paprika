package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/workflows"
)

const (
	workflowRunKindLabel    = "paprika.io/kind"
	workflowRunKindValue    = "workflow-run"
	workflowRunProjectLabel = "paprika.io/project"
	workflowRunIDAnnotation = "paprika.io/run-id"
	workflowRunPayloadKey   = "run.json"
)

// ListWorkflowRuns lists durable workflow runs persisted in scope (never fabricates demo runs).
func (s *PaprikaServer) ListWorkflowRuns(
	ctx context.Context,
	req *connect.Request[paprikav1.ListWorkflowRunsRequest],
) (*connect.Response[paprikav1.ListWorkflowRunsResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	proj := strings.TrimSpace(req.Msg.GetProject())
	phaseFilter := strings.TrimSpace(req.Msg.GetPhase())

	runs, err := s.listAuthorizedWorkflowRuns(ctx, ns, proj)
	if err != nil {
		return nil, err
	}
	summaries := make([]*paprikav1.WorkflowRunSummary, 0, len(runs))
	for _, run := range runs {
		if phaseFilter != "" && !strings.EqualFold(string(run.Phase), phaseFilter) {
			continue
		}
		summaries = append(summaries, toProtoWorkflowRunSummary(run))
	}

	return connect.NewResponse(&paprikav1.ListWorkflowRunsResponse{
		Runs:                       summaries,
		VersionPinNotice:           workflows.RunVersionPinNotice,
		ReplayBoundaryNotice:       workflows.RunReplayBoundaryNotice,
		CancellationBoundaryNotice: workflows.RunCancellationBoundaryNotice,
	}), nil
}

// GetWorkflowRun returns full durable scheduling state, pinned versions, 4-tier execution
// identities, 3-valued decisions, fan-in states, waits, and replay plan for one run.
func (s *PaprikaServer) GetWorkflowRun(
	ctx context.Context,
	req *connect.Request[paprikav1.GetWorkflowRunRequest],
) (*connect.Response[paprikav1.GetWorkflowRunResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	runID := strings.TrimSpace(req.Msg.GetRunId())
	if runID == "" {
		return nil, fleetInvalidArgument("run_id is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())

	run, _, err := s.loadWorkflowRunConfigMap(ctx, ns, runID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, run.Namespace, run.Project, auth.ActionRead, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}

	return connect.NewResponse(&paprikav1.GetWorkflowRunResponse{
		Run:                        toProtoWorkflowRunDetail(run),
		VersionPinNotice:           workflows.RunVersionPinNotice,
		ReplayBoundaryNotice:       workflows.RunReplayBoundaryNotice,
		CancellationBoundaryNotice: workflows.RunCancellationBoundaryNotice,
	}), nil
}

// CreateWorkflowRun submits a trigger delivery with deduplication, incident coalescing,
// resource concurrency locking, pinned versions, and #246 causal journal projection.
func (s *PaprikaServer) CreateWorkflowRun(
	ctx context.Context,
	req *connect.Request[paprikav1.CreateWorkflowRunRequest],
) (*connect.Response[paprikav1.CreateWorkflowRunResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	msg := req.Msg
	ns := defaultActionNamespace(msg.GetNamespace())
	proj := defaultActionProject(msg.GetProject())
	if authErr := s.authorizeNamespaceProject(ctx, ns, proj, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}

	store, cmByRunID, err := s.hydrateNamespaceRunStore(ctx, ns, proj)
	if err != nil {
		return nil, err
	}
	submitReq := fromProtoCreateWorkflowRunRequest(msg, ns, proj, principalActorFromContext(ctx))
	res, err := store.SubmitTrigger(submitReq)
	if err != nil {
		return nil, mapWorkflowRunError(err)
	}
	if authErr := s.authorizeNamespaceProject(ctx, res.Run.Namespace, res.Run.Project, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	if err := s.persistWorkflowRunConfigMap(ctx, res.Run, cmByRunID[res.Run.RunID]); err != nil {
		return nil, err
	}

	return connect.NewResponse(&paprikav1.CreateWorkflowRunResponse{
		Run:          toProtoWorkflowRunDetail(res.Run),
		Deduplicated: res.Deduplicated,
		Coalesced:    res.Coalesced,
		Reason:       res.Reason,
	}), nil
}

// HoldWorkflowRun pauses new step scheduling without erasing active waits or in-flight attempts.
func (s *PaprikaServer) HoldWorkflowRun(
	ctx context.Context,
	req *connect.Request[paprikav1.HoldWorkflowRunRequest],
) (*connect.Response[paprikav1.HoldWorkflowRunResponse], error) {
	run, cm, err := s.loadAuthorizedMutableWorkflowRun(ctx, req.Msg.GetNamespace(), req.Msg.GetRunId())
	if err != nil {
		return nil, err
	}
	store, err := s.singleRunStore(run)
	if err != nil {
		return nil, err
	}
	updated, err := store.PauseRun(run.RunID, principalActorFromContext(ctx), req.Msg.GetReason())
	if err != nil {
		return nil, mapWorkflowRunError(err)
	}
	if err := s.persistWorkflowRunConfigMap(ctx, updated, cm); err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.HoldWorkflowRunResponse{Run: toProtoWorkflowRunDetail(updated)}), nil
}

// ResumeWorkflowRun lifts a scheduling pause and resumes from persisted decisions without reissuing completed calls.
func (s *PaprikaServer) ResumeWorkflowRun(
	ctx context.Context,
	req *connect.Request[paprikav1.ResumeWorkflowRunRequest],
) (*connect.Response[paprikav1.ResumeWorkflowRunResponse], error) {
	run, cm, err := s.loadAuthorizedMutableWorkflowRun(ctx, req.Msg.GetNamespace(), req.Msg.GetRunId())
	if err != nil {
		return nil, err
	}
	store, err := s.singleRunStore(run)
	if err != nil {
		return nil, err
	}
	updated, err := store.ResumeScheduling(run.RunID, principalActorFromContext(ctx))
	if err != nil {
		return nil, mapWorkflowRunError(err)
	}
	if err := s.persistWorkflowRunConfigMap(ctx, updated, cm); err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.ResumeWorkflowRunResponse{Run: toProtoWorkflowRunDetail(updated)}), nil
}

// ResumeWorkflowWait consumes a single-use wait resume token (or correlation key) under worker fencing.
func (s *PaprikaServer) ResumeWorkflowWait(
	ctx context.Context,
	req *connect.Request[paprikav1.ResumeWorkflowWaitRequest],
) (*connect.Response[paprikav1.ResumeWorkflowWaitResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	msg := req.Msg
	run, cm, err := s.loadAuthorizedMutableWorkflowRun(ctx, msg.GetNamespace(), msg.GetRunId())
	if err != nil {
		return nil, err
	}
	store, err := s.singleRunStore(run)
	if err != nil {
		return nil, err
	}
	epoch := msg.GetExpectedFenceEpoch()
	if epoch <= 0 {
		epoch = run.Lease.FenceEpoch
	}
	actor := principalActorFromContext(ctx)
	var updated *workflows.WorkflowRun
	if strings.TrimSpace(msg.GetCorrelationKey()) != "" && strings.TrimSpace(msg.GetWaitId()) == "" {
		updated, err = store.ResumeByCorrelation(run.RunID, msg.GetCorrelationKey(), actor, msg.GetResolutionJson(), epoch)
	} else {
		updated, err = store.ResumeWait(run.RunID, msg.GetWaitId(), msg.GetResumeToken(), actor, msg.GetResolutionJson(), msg.GetDecisionReceiptRef(), epoch)
	}
	if err != nil {
		return nil, mapWorkflowRunError(err)
	}
	if err := s.persistWorkflowRunConfigMap(ctx, updated, cm); err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.ResumeWorkflowWaitResponse{Run: toProtoWorkflowRunDetail(updated)}), nil
}

// CancelWorkflowRun cancels scheduling and records in-flight operations & uncertain outcomes
// separately from rollback or compensation.
func (s *PaprikaServer) CancelWorkflowRun(
	ctx context.Context,
	req *connect.Request[paprikav1.CancelWorkflowRunRequest],
) (*connect.Response[paprikav1.CancelWorkflowRunResponse], error) {
	run, cm, err := s.loadAuthorizedMutableWorkflowRun(ctx, req.Msg.GetNamespace(), req.Msg.GetRunId())
	if err != nil {
		return nil, err
	}
	store, err := s.singleRunStore(run)
	if err != nil {
		return nil, err
	}
	updated, err := store.CancelRun(run.RunID, principalActorFromContext(ctx), req.Msg.GetReason())
	if err != nil {
		return nil, mapWorkflowRunError(err)
	}
	if err := s.persistWorkflowRunConfigMap(ctx, updated, cm); err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.CancelWorkflowRunResponse{Run: toProtoWorkflowRunDetail(updated)}), nil
}

func (s *PaprikaServer) loadAuthorizedMutableWorkflowRun(ctx context.Context, namespace, runID string) (*workflows.WorkflowRun, *corev1.ConfigMap, error) {
	if s.client == nil {
		return nil, nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	trimmedID := strings.TrimSpace(runID)
	if trimmedID == "" {
		return nil, nil, fleetInvalidArgument("run_id is required")
	}
	ns := defaultActionNamespace(namespace)
	run, cm, err := s.loadWorkflowRunConfigMap(ctx, ns, trimmedID)
	if err != nil {
		return nil, nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, run.Namespace, run.Project, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	return run, cm, nil
}

func (s *PaprikaServer) listAuthorizedWorkflowRuns(ctx context.Context, ns, projectFilter string) ([]*workflows.WorkflowRun, error) {
	if s.client == nil {
		return nil, nil
	}
	labels := client.MatchingLabels{workflowRunKindLabel: workflowRunKindValue}
	if projectFilter != "" {
		labels[workflowRunProjectLabel] = projectFilter
	}
	opts := []client.ListOption{labels}
	if ns != "" {
		opts = append(opts, client.InNamespace(ns))
	}
	var cms corev1.ConfigMapList
	if err := s.client.List(ctx, &cms, opts...); err != nil {
		return nil, fmt.Errorf("listing workflow runs: %w", err)
	}
	out := make([]*workflows.WorkflowRun, 0, len(cms.Items))
	for i := range cms.Items {
		run, ok := decodeWorkflowRunConfigMap(&cms.Items[i])
		if !ok {
			continue
		}
		if s.authorizeNamespaceProject(ctx, run.Namespace, run.Project, auth.ActionRead, auth.ResourcePipelines) != nil {
			continue
		}
		out = append(out, run)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].RunID < out[j].RunID
	})
	return out, nil
}

func (s *PaprikaServer) hydrateNamespaceRunStore(ctx context.Context, ns, proj string) (*workflows.RunStore, map[string]*corev1.ConfigMap, error) {
	store, err := workflows.OpenRunStore(workflows.RunStoreOptions{
		Now:     s.now,
		Journal: s.executionJournal,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("open workflow run store: %w", err)
	}
	cmByRunID := make(map[string]*corev1.ConfigMap)
	var cms corev1.ConfigMapList
	if err := s.client.List(ctx, &cms, client.InNamespace(ns), client.MatchingLabels{workflowRunKindLabel: workflowRunKindValue}); err != nil {
		return nil, nil, fmt.Errorf("list workflow runs in %s: %w", ns, err)
	}
	for i := range cms.Items {
		cm := cms.Items[i].DeepCopy()
		run, ok := decodeWorkflowRunConfigMap(cm)
		if !ok {
			continue
		}
		if proj != "" && run.Project != proj {
			continue
		}
		if s.authorizeNamespaceProject(ctx, run.Namespace, run.Project, auth.ActionRead, auth.ResourcePipelines) != nil {
			continue
		}
		store.UpsertRun(run)
		cmByRunID[run.RunID] = cm
	}
	return store, cmByRunID, nil
}

func (s *PaprikaServer) singleRunStore(run *workflows.WorkflowRun) (*workflows.RunStore, error) {
	store, err := workflows.OpenRunStore(workflows.RunStoreOptions{
		Now:     s.now,
		Journal: s.executionJournal,
	})
	if err != nil {
		return nil, fmt.Errorf("open workflow run store: %w", err)
	}
	store.UpsertRun(run)
	return store, nil
}

func (s *PaprikaServer) loadWorkflowRunConfigMap(ctx context.Context, ns, runID string) (*workflows.WorkflowRun, *corev1.ConfigMap, error) {
	if s.client == nil {
		return nil, nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	cmName := workflowRunConfigMapName(runID)
	var cm corev1.ConfigMap
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: cmName}, &cm); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("workflow run %q not found in namespace %q", runID, ns))
		}
		return nil, nil, fmt.Errorf("get workflow run %s/%s: %w", ns, runID, err)
	}
	run, ok := decodeWorkflowRunConfigMap(&cm)
	if !ok {
		return nil, nil, connect.NewError(connect.CodeInternal, fmt.Errorf("corrupt workflow run payload in ConfigMap %s/%s", ns, cmName))
	}
	return run, &cm, nil
}

func (s *PaprikaServer) persistWorkflowRunConfigMap(ctx context.Context, run *workflows.WorkflowRun, existingCM *corev1.ConfigMap) error {
	payload, err := json.Marshal(run)
	if err != nil {
		return fmt.Errorf("marshal workflow run: %w", err)
	}
	if existingCM != nil {
		updated := existingCM.DeepCopy()
		if updated.Data == nil {
			updated.Data = make(map[string]string)
		}
		updated.Data[workflowRunPayloadKey] = string(payload)
		if err := s.client.Update(ctx, updated); err != nil {
			return fmt.Errorf("update workflow run ConfigMap: %w", err)
		}
		return nil
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      workflowRunConfigMapName(run.RunID),
			Namespace: run.Namespace,
			Labels: map[string]string{
				workflowRunKindLabel:    workflowRunKindValue,
				workflowRunProjectLabel: run.Project,
			},
			Annotations: map[string]string{
				workflowRunIDAnnotation: run.RunID,
			},
		},
		Data: map[string]string{
			workflowRunPayloadKey: string(payload),
		},
	}
	if err := s.client.Create(ctx, cm); err != nil {
		return fmt.Errorf("create workflow run ConfigMap: %w", err)
	}
	return nil
}

func decodeWorkflowRunConfigMap(cm *corev1.ConfigMap) (*workflows.WorkflowRun, bool) {
	if cm == nil || cm.Data == nil {
		return nil, false
	}
	raw := cm.Data[workflowRunPayloadKey]
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}
	var run workflows.WorkflowRun
	if err := json.Unmarshal([]byte(raw), &run); err != nil || run.RunID == "" {
		return nil, false
	}
	if run.Namespace == "" {
		run.Namespace = cm.Namespace
	}
	if run.Project == "" {
		run.Project = defaultActionProject(cm.Labels[workflowRunProjectLabel])
	}
	return &run, true
}

func workflowRunConfigMapName(runID string) string {
	return workflows.RunConfigMapName(runID)
}

func mapWorkflowRunError(err error) error {
	switch {
	case errors.Is(err, workflows.ErrRunNotFound), errors.Is(err, workflows.ErrWaitNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, workflows.ErrStaleWorkerFence),
		errors.Is(err, workflows.ErrResumeTokenConsumed),
		errors.Is(err, workflows.ErrResumeTokenInvalid),
		errors.Is(err, workflows.ErrWaitNotActive),
		errors.Is(err, workflows.ErrResourceConcurrency),
		errors.Is(err, workflows.ErrRunAlreadyTerminal):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	default:
		return fleetInvalidArgument("%v", err)
	}
}
