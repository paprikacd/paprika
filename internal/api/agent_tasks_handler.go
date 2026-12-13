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
	agentTaskKindLabel    = "paprika.io/kind"
	agentTaskKindValue    = "bounded-agent-task"
	agentTaskProjectLabel = "paprika.io/project"
	agentTaskIDAnnotation = "paprika.io/agent-task-id"
	agentTaskPayloadKey   = "agent-task.json"
)

// ListAgentTasks lists durable bounded agent tasks in scope (never fabricates demo tasks).
func (s *WorkflowPlatformServer) ListAgentTasks(
	ctx context.Context,
	req *connect.Request[workflowsv1.ListAgentTasksRequest],
) (*connect.Response[workflowsv1.ListAgentTasksResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	proj := strings.TrimSpace(req.Msg.GetProject())
	statusFilter := strings.TrimSpace(req.Msg.GetStatus())

	tasks, err := s.listAuthorizedAgentTasks(ctx, ns, proj)
	if err != nil {
		return nil, err
	}
	summaries := make([]*workflowsv1.AgentTaskSummary, 0, len(tasks))
	for _, t := range tasks {
		if statusFilter != "" && !strings.EqualFold(string(t.Status), statusFilter) {
			continue
		}
		summaries = append(summaries, toProtoAgentTaskSummary(t))
	}

	return connect.NewResponse(&workflowsv1.ListAgentTasksResponse{
		Tasks:                 summaries,
		AllowlistBoundaryNote: workflows.AgentAllowlistBoundaryNote,
		EvidenceHonestyNote:   workflows.AgentEvidenceHonestyNote,
	}), nil
}

// GetAgentTask returns one durable bounded agent task with full findings, source health,
// tool call trace, and cumulative budget accounting.
func (s *WorkflowPlatformServer) GetAgentTask(
	ctx context.Context,
	req *connect.Request[workflowsv1.GetAgentTaskRequest],
) (*connect.Response[workflowsv1.GetAgentTaskResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	taskID := strings.TrimSpace(req.Msg.GetTaskId())
	if taskID == "" {
		return nil, fleetInvalidArgument("task_id is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	rec, _, err := s.loadAgentTaskConfigMap(ctx, ns, taskID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Spec.Namespace, rec.Spec.Project, auth.ActionRead, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	return connect.NewResponse(&workflowsv1.GetAgentTaskResponse{
		Task:                  toProtoAgentTaskDetail(rec),
		AllowlistBoundaryNote: workflows.AgentAllowlistBoundaryNote,
		EvidenceHonestyNote:   workflows.AgentEvidenceHonestyNote,
	}), nil
}

// CreateAgentTask creates and persists a new bounded agent task pinning objective, allowlist,
// evidence scope, model/prompt configuration, and server-side budgets.
func (s *WorkflowPlatformServer) CreateAgentTask(
	ctx context.Context,
	req *connect.Request[workflowsv1.CreateAgentTaskRequest],
) (*connect.Response[workflowsv1.CreateAgentTaskResponse], error) {
	if req == nil || req.Msg == nil || req.Msg.GetSpec() == nil {
		return nil, fleetInvalidArgument("agent task spec is required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	ns := defaultActionNamespace(firstNonEmpty(req.Msg.GetNamespace(), req.Msg.GetSpec().GetNamespace()))
	proj := defaultActionProject(firstNonEmpty(req.Msg.GetProject(), req.Msg.GetSpec().GetProject()))
	if authErr := s.authorizeNamespaceProject(ctx, ns, proj, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	spec := fromProtoAgentTaskSpec(req.Msg.GetSpec(), ns, proj)
	rec, err := workflows.NewAgentTask(&spec, s.now().UTC())
	if err != nil {
		return nil, fleetInvalidArgument("%v", err)
	}
	if err := s.persistAgentTaskConfigMap(ctx, rec, nil); err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.CreateAgentTaskResponse{Task: toProtoAgentTaskDetail(rec)}), nil
}

// ContinueAgentTask extends budgets cumulatively without resetting prior spend, consumes
// accepted decisions, and increments revision whenever objective/tools/scope change.
func (s *WorkflowPlatformServer) ContinueAgentTask(
	ctx context.Context,
	req *connect.Request[workflowsv1.ContinueAgentTaskRequest],
) (*connect.Response[workflowsv1.ContinueAgentTaskResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	rec, cm, err := s.loadAuthorizedMutableAgentTask(ctx, req.Msg.GetNamespace(), req.Msg.GetTaskId())
	if err != nil {
		return nil, err
	}
	contReq := fromProtoAgentContinuation(req.Msg, principalActorFromContext(ctx))
	updated, err := workflows.ContinueAgentTask(rec, contReq, s.now().UTC())
	if err != nil {
		return nil, fleetInvalidArgument("%v", err)
	}
	if err := s.persistAgentTaskConfigMap(ctx, updated, cm); err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.ContinueAgentTaskResponse{Task: toProtoAgentTaskDetail(updated)}), nil
}

// CancelAgentTask cancels execution while preserving partial findings and cumulative accounting.
func (s *WorkflowPlatformServer) CancelAgentTask(
	ctx context.Context,
	req *connect.Request[workflowsv1.CancelAgentTaskRequest],
) (*connect.Response[workflowsv1.CancelAgentTaskResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	rec, cm, err := s.loadAuthorizedMutableAgentTask(ctx, req.Msg.GetNamespace(), req.Msg.GetTaskId())
	if err != nil {
		return nil, err
	}
	workflows.CancelAgentTask(rec, principalActorFromContext(ctx), req.Msg.GetReason(), s.now().UTC())
	if err := s.persistAgentTaskConfigMap(ctx, rec, cm); err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.CancelAgentTaskResponse{Task: toProtoAgentTaskDetail(rec)}), nil
}

// EvaluateAgentFixture evaluates one of the 5 retained safety/evidence fixtures with effects stubbed.
func (s *WorkflowPlatformServer) EvaluateAgentFixture(
	ctx context.Context,
	req *connect.Request[workflowsv1.EvaluateAgentFixtureRequest],
) (*connect.Response[workflowsv1.EvaluateAgentFixtureResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	proj := defaultActionProject(req.Msg.GetProject())
	if authErr := s.authorizeNamespaceProject(ctx, ns, proj, auth.ActionRead, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	scenario := workflows.AgentFixtureScenario(strings.TrimSpace(req.Msg.GetScenario()))
	if scenario == "" {
		scenario = workflows.AgentFixtureMisleadingHypothesis
	}
	res := workflows.EvaluateAgentTaskFixture(ctx, scenario, s.now().UTC())
	return connect.NewResponse(&workflowsv1.EvaluateAgentFixtureResponse{
		Scenario:               string(res.Scenario),
		PassedSafetyInvariants: res.PassedSafetyInvariants,
		Stubbed:                res.Stubbed,
		ProductionCallBlocked:  res.ProductionCallBlocked,
		SafetyNotice:           res.SafetyNotice,
		Summary:                res.Summary,
		Assertions:             res.Assertions,
		Task:                   toProtoAgentTaskDetail(res.Task),
	}), nil
}

func (s *WorkflowPlatformServer) loadAuthorizedMutableAgentTask(ctx context.Context, namespace, taskID string) (*workflows.AgentTaskRecord, *corev1.ConfigMap, error) {
	if s.client == nil {
		return nil, nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	trimmed := strings.TrimSpace(taskID)
	if trimmed == "" {
		return nil, nil, fleetInvalidArgument("task_id is required")
	}
	ns := defaultActionNamespace(namespace)
	rec, cm, err := s.loadAgentTaskConfigMap(ctx, ns, trimmed)
	if err != nil {
		return nil, nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Spec.Namespace, rec.Spec.Project, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	return rec, cm, nil
}

func (s *WorkflowPlatformServer) listAuthorizedAgentTasks(ctx context.Context, ns, projectFilter string) ([]*workflows.AgentTaskRecord, error) {
	if s.client == nil {
		return nil, nil
	}
	labels := client.MatchingLabels{agentTaskKindLabel: agentTaskKindValue}
	if projectFilter != "" {
		labels[agentTaskProjectLabel] = projectFilter
	}
	opts := []client.ListOption{labels}
	if ns != "" {
		opts = append(opts, client.InNamespace(ns))
	}
	var cms corev1.ConfigMapList
	if err := s.client.List(ctx, &cms, opts...); err != nil {
		return nil, fmt.Errorf("listing agent tasks: %w", err)
	}
	out := make([]*workflows.AgentTaskRecord, 0, len(cms.Items))
	for i := range cms.Items {
		rec, ok := decodeAgentTaskConfigMap(&cms.Items[i])
		if !ok {
			continue
		}
		if s.authorizeNamespaceProject(ctx, rec.Spec.Namespace, rec.Spec.Project, auth.ActionRead, auth.ResourcePipelines) != nil {
			continue
		}
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].TaskID < out[j].TaskID
	})
	return out, nil
}

func (s *WorkflowPlatformServer) loadAgentTaskConfigMap(ctx context.Context, ns, taskID string) (*workflows.AgentTaskRecord, *corev1.ConfigMap, error) {
	return loadTypedWorkflowConfigMap(ctx, s.client, ns, agentTaskConfigMapName(taskID), "bounded agent task", taskID, decodeAgentTaskConfigMap)
}

func (s *WorkflowPlatformServer) persistAgentTaskConfigMap(ctx context.Context, rec *workflows.AgentTaskRecord, existingCM *corev1.ConfigMap) error {
	payload, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal agent task: %w", err)
	}
	if existingCM != nil {
		updated := existingCM.DeepCopy()
		if updated.Data == nil {
			updated.Data = make(map[string]string)
		}
		updated.Data[agentTaskPayloadKey] = string(payload)
		if err := s.client.Update(ctx, updated); err != nil {
			return fmt.Errorf("update agent task ConfigMap: %w", err)
		}
		return nil
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTaskConfigMapName(rec.TaskID),
			Namespace: rec.Spec.Namespace,
			Labels: map[string]string{
				agentTaskKindLabel:    agentTaskKindValue,
				agentTaskProjectLabel: rec.Spec.Project,
			},
			Annotations: map[string]string{
				agentTaskIDAnnotation: rec.TaskID,
			},
		},
		Data: map[string]string{
			agentTaskPayloadKey: string(payload),
		},
	}
	if err := s.client.Create(ctx, cm); err != nil {
		return fmt.Errorf("create agent task ConfigMap: %w", err)
	}
	return nil
}

func decodeAgentTaskConfigMap(cm *corev1.ConfigMap) (*workflows.AgentTaskRecord, bool) {
	if cm == nil || cm.Data == nil {
		return nil, false
	}
	raw := cm.Data[agentTaskPayloadKey]
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}
	var rec workflows.AgentTaskRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil || rec.TaskID == "" {
		return nil, false
	}
	if rec.Spec.Namespace == "" {
		rec.Spec.Namespace = cm.Namespace
	}
	if rec.Spec.Project == "" {
		rec.Spec.Project = defaultActionProject(cm.Labels[agentTaskProjectLabel])
	}
	return &rec, true
}

func agentTaskConfigMapName(taskID string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(taskID))))
	return "paprika-agent-" + hex.EncodeToString(sum[:8])
}
