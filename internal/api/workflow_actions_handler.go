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
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/workflows"
)

const (
	workflowActionKindLabel    = "paprika.io/kind"
	workflowActionKindValue    = "workflow-action"
	workflowActionProjectLabel = "paprika.io/project"
	workflowActionIDAnnotation = "paprika.io/action-id"
	workflowActionPayloadKey   = "action.json"
)

// ListWorkflowActions returns maintained native/Job actions merged with durable persisted
// actions in scope, alongside honest adapter capability discovery (HTTP/MCP unavailable).
func (s *PaprikaServer) ListWorkflowActions(
	ctx context.Context,
	req *connect.Request[paprikav1.ListWorkflowActionsRequest],
) (*connect.Response[paprikav1.ListWorkflowActionsResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	projectFilter := strings.TrimSpace(req.Msg.GetProject())
	executorFilter := strings.TrimSpace(req.Msg.GetExecutor())

	records, err := s.collectWorkflowActionRecords(ctx, ns, projectFilter)
	if err != nil {
		return nil, err
	}
	summaries := buildFilteredActionSummaries(records, executorFilter)
	return connect.NewResponse(&paprikav1.ListWorkflowActionsResponse{
		Actions:                   summaries,
		Adapters:                  toProtoWorkflowActionAdapters(workflows.DiscoverActionAdapters()),
		ProductionSafetyNotice:    workflows.ActionProductionSafetyNotice,
		JobTransportNotice:        workflows.ActionJobTransportNotice,
		CredentialIsolationNotice: workflows.ActionCredentialIsolationNotice,
	}), nil
}

// GetWorkflowAction returns one action's active draft, immutable published versions,
// canonical JSON definition, and honest adapter capability matrix.
func (s *PaprikaServer) GetWorkflowAction(
	ctx context.Context,
	req *connect.Request[paprikav1.GetWorkflowActionRequest],
) (*connect.Response[paprikav1.GetWorkflowActionResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	actionID := strings.TrimSpace(req.Msg.GetActionId())
	if actionID == "" {
		return nil, fleetInvalidArgument("action_id is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	proj := defaultActionProject(req.Msg.GetProject())

	rec, _, err := s.loadWorkflowAction(ctx, ns, proj, actionID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	if v := req.Msg.GetVersion(); v > 0 && rec.FindPublishedVersion(v) == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("action %q has no published version v%d", actionID, v))
	}

	return connect.NewResponse(&paprikav1.GetWorkflowActionResponse{
		Action:                    toProtoWorkflowActionDetail(rec),
		Adapters:                  toProtoWorkflowActionAdapters(workflows.DiscoverActionAdapters()),
		ProductionSafetyNotice:    workflows.ActionProductionSafetyNotice,
		JobTransportNotice:        workflows.ActionJobTransportNotice,
		CredentialIsolationNotice: workflows.ActionCredentialIsolationNotice,
	}), nil
}

type saveActionDraftInput struct {
	namespace        string
	project          string
	actionID         string
	spec             *workflows.ActionContractSpec
	expectedRevision string
}

// SaveWorkflowActionDraft creates or updates a mutable draft with revision guards without
// altering any immutable published action version.
func (s *PaprikaServer) SaveWorkflowActionDraft(
	ctx context.Context,
	req *connect.Request[paprikav1.SaveWorkflowActionDraftRequest],
) (*connect.Response[paprikav1.SaveWorkflowActionDraftResponse], error) {
	in, err := parseSaveActionDraftInput(s.client, req)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, in.namespace, in.project, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}

	existing, existingCM, err := s.loadOptionalWorkflowAction(ctx, in.namespace, in.project, in.actionID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		if authErr := s.authorizeNamespaceProject(ctx, existing.Namespace, existing.Project, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
			return nil, connect.NewError(connect.CodePermissionDenied, authErr)
		}
	}
	updated, err := workflows.SaveActionDraft(existing, in.namespace, in.project, in.spec, principalActorFromContext(ctx), in.expectedRevision, s.now().UTC())
	if err != nil {
		if errors.Is(err, workflows.ErrRevisionConflict) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		return nil, fleetInvalidArgument("%v", err)
	}
	if err := s.persistWorkflowActionConfigMap(ctx, updated, existingCM); err != nil {
		return nil, err
	}

	return connect.NewResponse(&paprikav1.SaveWorkflowActionDraftResponse{
		Action:           toProtoWorkflowActionDetail(updated),
		ValidationIssues: toProtoWorkflowValidationIssues(updated.Draft.ValidationIssues),
		ValidForPublish:  updated.Draft.ValidForPublish,
	}), nil
}

func parseSaveActionDraftInput(
	k8sClient client.Client,
	req *connect.Request[paprikav1.SaveWorkflowActionDraftRequest],
) (*saveActionDraftInput, error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if k8sClient == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	msg := req.Msg
	actionID := strings.TrimSpace(msg.GetActionId())
	if actionID == "" && msg.GetSpec() != nil {
		actionID = strings.TrimSpace(msg.GetSpec().GetActionId())
	}
	if actionID == "" {
		return nil, fleetInvalidArgument("action_id is required")
	}
	spec, err := decodeRequestedActionSpec(msg)
	if err != nil {
		return nil, fleetInvalidArgument("%v", err)
	}
	spec.ActionID = actionID
	return &saveActionDraftInput{
		namespace:        defaultActionNamespace(msg.GetNamespace()),
		project:          defaultActionProject(msg.GetProject()),
		actionID:         actionID,
		spec:             spec,
		expectedRevision: msg.GetExpectedRevision(),
	}, nil
}

// PublishWorkflowActionVersion validates the active draft strictly and pins a new immutable
// version with SHA-256 digest without modifying prior published versions.
func (s *PaprikaServer) PublishWorkflowActionVersion(
	ctx context.Context,
	req *connect.Request[paprikav1.PublishWorkflowActionVersionRequest],
) (*connect.Response[paprikav1.PublishWorkflowActionVersionResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	msg := req.Msg
	ns := defaultActionNamespace(msg.GetNamespace())
	proj := defaultActionProject(msg.GetProject())
	actionID := strings.TrimSpace(msg.GetActionId())
	if actionID == "" {
		return nil, fleetInvalidArgument("action_id is required")
	}
	if authErr := s.authorizeNamespaceProject(ctx, ns, proj, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}

	existing, existingCM, err := s.loadWorkflowAction(ctx, ns, proj, actionID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, existing.Namespace, existing.Project, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	updated, version, issues, err := workflows.PublishActionDraft(existing, principalActorFromContext(ctx), msg.GetExpectedRevision(), msg.GetSummary(), s.now().UTC())
	if err != nil {
		return nil, mapPublishActionError(err, issues)
	}
	if err := s.persistWorkflowActionConfigMap(ctx, updated, existingCM); err != nil {
		return nil, err
	}

	return connect.NewResponse(&paprikav1.PublishWorkflowActionVersionResponse{
		Action:           toProtoWorkflowActionDetail(updated),
		PublishedVersion: toProtoWorkflowActionVersion(version),
		ValidationIssues: toProtoWorkflowValidationIssues(issues),
	}), nil
}

// TestWorkflowActionFixture executes a deterministic stubbed fixture scenario without calling production.
func (s *PaprikaServer) TestWorkflowActionFixture(
	ctx context.Context,
	req *connect.Request[paprikav1.TestWorkflowActionFixtureRequest],
) (*connect.Response[paprikav1.TestWorkflowActionFixtureResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	msg := req.Msg
	actionID := strings.TrimSpace(msg.GetActionId())
	if actionID == "" {
		return nil, fleetInvalidArgument("action_id is required")
	}
	ns := defaultActionNamespace(msg.GetNamespace())
	proj := defaultActionProject(msg.GetProject())

	rec, _, err := s.loadWorkflowAction(ctx, ns, proj, actionID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}

	targetSpec, targetLabel, err := selectActionSpecForFixture(rec, msg.GetVersion(), msg.GetUseDraft())
	if err != nil {
		return nil, err
	}
	fixtureReq, err := buildActionFixtureRequest(msg)
	if err != nil {
		return nil, fleetInvalidArgument("%v", err)
	}
	res := workflows.RunActionFixtureTest(targetSpec, fixtureReq)

	return connect.NewResponse(&paprikav1.TestWorkflowActionFixtureResponse{
		ActionId:             rec.ActionID,
		EvaluatedTargetLabel: targetLabel,
		Result:               toProtoWorkflowFixtureResult(&res),
	}), nil
}

func (s *PaprikaServer) collectWorkflowActionRecords(ctx context.Context, ns, projectFilter string) ([]workflows.ActionRecord, error) {
	byKey := make(map[string]*workflows.ActionRecord)
	builtinNS := defaultActionNamespace(ns)
	builtinProj := defaultActionProject(projectFilter)
	builtins := workflows.BuiltinActions(builtinNS, builtinProj)
	for i := range builtins {
		b := &builtins[i]
		if s.authorizeNamespaceProject(ctx, b.Namespace, b.Project, auth.ActionRead, auth.ResourcePipelines) == nil {
			byKey[actionRecordKey(b.Namespace, b.ActionID)] = b
		}
	}
	if s.client != nil {
		persisted, err := s.listPersistedWorkflowActions(ctx, ns, projectFilter)
		if err != nil {
			return nil, err
		}
		for i := range persisted {
			rec := &persisted[i]
			if s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourcePipelines) == nil {
				byKey[actionRecordKey(rec.Namespace, rec.ActionID)] = rec
			}
		}
	}
	records := make([]workflows.ActionRecord, 0, len(byKey))
	for _, rec := range byKey {
		records = append(records, *rec)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].ActionID != records[j].ActionID {
			return records[i].ActionID < records[j].ActionID
		}
		return records[i].Namespace < records[j].Namespace
	})
	return records, nil
}

func (s *PaprikaServer) listPersistedWorkflowActions(ctx context.Context, ns, projectFilter string) ([]workflows.ActionRecord, error) {
	labels := client.MatchingLabels{workflowActionKindLabel: workflowActionKindValue}
	if projectFilter != "" {
		labels[workflowActionProjectLabel] = projectFilter
	}
	opts := []client.ListOption{labels}
	if ns != "" {
		opts = append(opts, client.InNamespace(ns))
	}
	var cms corev1.ConfigMapList
	if err := s.client.List(ctx, &cms, opts...); err != nil {
		return nil, fmt.Errorf("listing workflow actions: %w", err)
	}
	out := make([]workflows.ActionRecord, 0, len(cms.Items))
	for i := range cms.Items {
		rec, ok := decodeActionConfigMap(&cms.Items[i])
		if ok {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (s *PaprikaServer) loadWorkflowAction(ctx context.Context, ns, proj, actionID string) (*workflows.ActionRecord, *corev1.ConfigMap, error) {
	rec, cm, err := s.loadOptionalWorkflowAction(ctx, ns, proj, actionID)
	if err != nil {
		return nil, nil, err
	}
	if rec == nil {
		return nil, nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("workflow action %q not found in namespace %q", actionID, ns))
	}
	return rec, cm, nil
}

func (s *PaprikaServer) loadOptionalWorkflowAction(ctx context.Context, ns, proj, actionID string) (*workflows.ActionRecord, *corev1.ConfigMap, error) {
	if s.client != nil {
		cmName := workflowActionConfigMapName(actionID)
		var cm corev1.ConfigMap
		err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: cmName}, &cm)
		if err == nil {
			rec, ok := decodeActionConfigMap(&cm)
			if !ok {
				return nil, nil, connect.NewError(connect.CodeInternal, fmt.Errorf("corrupt workflow action payload in ConfigMap %s/%s", ns, cmName))
			}
			return &rec, &cm, nil
		}
		if !apierrors.IsNotFound(err) {
			return nil, nil, fmt.Errorf("get workflow action %s/%s: %w", ns, actionID, err)
		}
	}
	builtins := workflows.BuiltinActions(ns, proj)
	for i := range builtins {
		if builtins[i].ActionID == actionID {
			copyRec := builtins[i]
			return &copyRec, nil, nil
		}
	}
	return nil, nil, nil
}

func (s *PaprikaServer) persistWorkflowActionConfigMap(ctx context.Context, rec *workflows.ActionRecord, existingCM *corev1.ConfigMap) error {
	payload, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal workflow action: %w", err)
	}
	cmName := workflowActionConfigMapName(rec.ActionID)
	if existingCM != nil {
		updated := existingCM.DeepCopy()
		if updated.Data == nil {
			updated.Data = make(map[string]string)
		}
		updated.Data[workflowActionPayloadKey] = string(payload)
		if err := s.client.Update(ctx, updated); err != nil {
			return fmt.Errorf("update workflow action ConfigMap: %w", err)
		}
		return nil
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      cmName,
			Namespace: rec.Namespace,
			Labels: map[string]string{
				workflowActionKindLabel:    workflowActionKindValue,
				workflowActionProjectLabel: rec.Project,
			},
			Annotations: map[string]string{
				workflowActionIDAnnotation: rec.ActionID,
			},
		},
		Data: map[string]string{
			workflowActionPayloadKey: string(payload),
		},
	}
	if err := s.client.Create(ctx, cm); err != nil {
		return fmt.Errorf("create workflow action ConfigMap: %w", err)
	}
	return nil
}

func decodeActionConfigMap(cm *corev1.ConfigMap) (workflows.ActionRecord, bool) {
	var rec workflows.ActionRecord
	if cm == nil || cm.Data == nil {
		return rec, false
	}
	raw := cm.Data[workflowActionPayloadKey]
	if strings.TrimSpace(raw) == "" {
		return rec, false
	}
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return rec, false
	}
	if rec.Namespace == "" {
		rec.Namespace = cm.Namespace
	}
	if rec.Project == "" {
		rec.Project = defaultActionProject(cm.Labels[workflowActionProjectLabel])
	}
	return rec, true
}

func decodeRequestedActionSpec(msg *paprikav1.SaveWorkflowActionDraftRequest) (*workflows.ActionContractSpec, error) {
	if msg.GetSpec() != nil {
		spec := fromProtoWorkflowActionSpec(msg.GetSpec())
		return &spec, nil
	}
	raw := strings.TrimSpace(msg.GetSpecJson())
	if raw == "" {
		return nil, errors.New("either spec or spec_json is required")
	}
	var spec workflows.ActionContractSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return nil, fmt.Errorf("invalid spec_json: %w", err)
	}
	return &spec, nil
}

func mapPublishActionError(err error, issues []workflows.ValidationIssue) error {
	if errors.Is(err, workflows.ErrDraftNotFound) || errors.Is(err, workflows.ErrRevisionConflict) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if errors.Is(err, workflows.ErrValidationBlocked) {
		if len(issues) > 0 {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s: %s (%s)", err.Error(), issues[0].Message, issues[0].Code))
		}
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return fmt.Errorf("publish action version: %w", err)
}

func selectActionSpecForFixture(rec *workflows.ActionRecord, version int32, useDraft bool) (*workflows.ActionContractSpec, string, error) {
	if version > 0 {
		found := rec.FindPublishedVersion(version)
		if found == nil {
			return nil, "", connect.NewError(connect.CodeNotFound, fmt.Errorf("action %q has no published version v%d", rec.ActionID, version))
		}
		return &found.Spec, fmt.Sprintf("Published v%d", found.Version), nil
	}
	if useDraft && rec.Draft == nil {
		return nil, "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("action %q has no active draft", rec.ActionID))
	}
	if rec.Draft != nil {
		return &rec.Draft.Spec, fmt.Sprintf("Draft v%d · based on v%d", rec.Draft.DraftVersion, rec.Draft.BasedOnVersion), nil
	}
	if latest := rec.LatestPublishedVersion(); latest != nil {
		return &latest.Spec, fmt.Sprintf("Published v%d", latest.Version), nil
	}
	return nil, "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("action %q has no contract version to test", rec.ActionID))
}

func buildActionFixtureRequest(msg *paprikav1.TestWorkflowActionFixtureRequest) (*workflows.ActionFixtureRequest, error) {
	scenario := workflows.FixtureScenario(strings.TrimSpace(msg.GetScenario()))
	if scenario == "" {
		scenario = workflows.ScenarioValidChange
	}
	fixtureReq := &workflows.ActionFixtureRequest{
		Scenario:     scenario,
		ConnectionID: strings.TrimSpace(msg.GetConnectionId()),
	}
	if raw := strings.TrimSpace(msg.GetInputsJson()); raw != "" {
		if err := json.Unmarshal([]byte(raw), &fixtureReq.Inputs); err != nil {
			return nil, fmt.Errorf("invalid inputs_json: %w", err)
		}
	}
	if raw := strings.TrimSpace(msg.GetSimulatedOutputsJson()); raw != "" {
		if err := json.Unmarshal([]byte(raw), &fixtureReq.SimulatedOutputs); err != nil {
			return nil, fmt.Errorf("invalid simulated_outputs_json: %w", err)
		}
	}
	return fixtureReq, nil
}

func buildFilteredActionSummaries(records []workflows.ActionRecord, executorFilter string) []*paprikav1.WorkflowActionSummary {
	out := make([]*paprikav1.WorkflowActionSummary, 0, len(records))
	for i := range records {
		summary := toProtoWorkflowActionSummary(&records[i])
		if executorFilter != "" && !strings.EqualFold(summary.GetExecutor(), executorFilter) {
			continue
		}
		out = append(out, summary)
	}
	return out
}

func workflowActionConfigMapName(actionID string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(actionID))))
	return "paprika-action-" + hex.EncodeToString(sum[:8])
}

func actionRecordKey(ns, actionID string) string {
	return ns + "/" + actionID
}

func defaultActionNamespace(ns string) string {
	trimmed := strings.TrimSpace(ns)
	if trimmed == "" {
		return "paprika-system"
	}
	return trimmed
}

func defaultActionProject(project string) string {
	trimmed := strings.TrimSpace(project)
	if trimmed == "" {
		return auth.DefaultProjectName
	}
	return trimmed
}
