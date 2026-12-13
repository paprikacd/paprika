package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/benebsworth/paprika/internal/api/auth"
	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/workflows"
)

const (
	effectInvKindLabel    = "paprika.io/kind"
	effectInvKindValue    = "effect-invocation"
	effectInvProjectLabel = "paprika.io/project"
	effectInvIDAnnotation = "paprika.io/effect-invocation-id"
	effectInvPayloadKey   = "effect-invocation.json"
)

// ListEffectInvocations lists durable target-bound effect invocations in scope (never fabricates demo rows).
func (s *WorkflowPlatformServer) ListEffectInvocations(
	ctx context.Context,
	req *connect.Request[workflowsv1.ListEffectInvocationsRequest],
) (*connect.Response[workflowsv1.ListEffectInvocationsResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	recs, err := s.listAuthorizedEffectInvocations(ctx, strings.TrimSpace(req.Msg.GetNamespace()), strings.TrimSpace(req.Msg.GetProject()))
	if err != nil {
		return nil, err
	}
	runFilter := strings.TrimSpace(req.Msg.GetRunId())
	phaseFilter := strings.TrimSpace(req.Msg.GetPhase())
	summaries := make([]*workflowsv1.EffectInvocationSummary, 0, len(recs))
	for _, r := range recs {
		if runFilter != "" && r.RunID != runFilter {
			continue
		}
		if phaseFilter != "" && !strings.EqualFold(string(r.Phase), phaseFilter) {
			continue
		}
		summaries = append(summaries, toProtoEffectInvocationSummary(r))
	}
	return connect.NewResponse(&workflowsv1.ListEffectInvocationsResponse{
		Invocations:                summaries,
		PreflightPlannerNotice:     workflows.EffectPreflightPlannerNotice,
		AttributionBoundaryNotice:  workflows.EffectAttributionBoundaryNotice,
		RetryDistinctionNotice:     workflows.EffectRetryDistinctionNotice,
		CompensationBoundaryNotice: workflows.EffectCompensationBoundaryNotice,
		NamespaceIsolationNotice:   workflows.EffectNamespaceIsolationNotice,
	}), nil
}

// GetEffectInvocation returns full intent, attempts, revalidations, reconciliations, and verification state.
func (s *WorkflowPlatformServer) GetEffectInvocation(
	ctx context.Context,
	req *connect.Request[workflowsv1.GetEffectInvocationRequest],
) (*connect.Response[workflowsv1.GetEffectInvocationResponse], error) {
	rec, _, err := s.loadAuthorizedEffectInvocation(ctx, req.Msg.GetNamespace(), req.Msg.GetInvocationId(), auth.ActionRead)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.GetEffectInvocationResponse{
		Invocation:                 toProtoEffectInvocationDetail(rec),
		PreflightPlannerNotice:     workflows.EffectPreflightPlannerNotice,
		AttributionBoundaryNotice:  workflows.EffectAttributionBoundaryNotice,
		CompensationBoundaryNotice: workflows.EffectCompensationBoundaryNotice,
	}), nil
}

func (s *WorkflowPlatformServer) loadAuthorizedEffectInvocation(
	ctx context.Context,
	namespace, invocationID string,
	action auth.Action,
) (*workflows.EffectInvocationRecord, *corev1.ConfigMap, error) {
	invID := strings.TrimSpace(invocationID)
	if invID == "" {
		return nil, nil, fleetInvalidArgument("invocation_id is required")
	}
	rec, cm, err := s.loadEffectInvocationConfigMap(ctx, defaultActionNamespace(namespace), invID)
	if err != nil {
		return nil, nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, action, auth.ResourcePipelines); authErr != nil {
		return nil, nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	return rec, cm, nil
}

// CreateEffectIntent persists target-bound effect intent BEFORE any dispatch occurs and enforces
// strict isolation between Kubernetes Job execution namespace and target namespace.
func (s *WorkflowPlatformServer) CreateEffectIntent(
	ctx context.Context,
	req *connect.Request[workflowsv1.CreateEffectIntentRequest],
) (*connect.Response[workflowsv1.CreateEffectIntentResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	proj := defaultActionProject(req.Msg.GetProject())
	if authErr := s.authorizeNamespaceProject(ctx, ns, proj, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	ref := req.Msg.GetActionRef()
	rec, err := workflows.PersistEffectIntent(&workflows.EffectIntentRequest{
		InvocationID:           req.Msg.GetInvocationId(),
		Namespace:              ns,
		Project:                proj,
		RunID:                  req.Msg.GetRunId(),
		StepName:               req.Msg.GetStepName(),
		ActionRef:              workflows.PinnedActionRef{ActionID: ref.GetActionId(), Version: ref.GetVersion(), Digest: ref.GetDigest(), ImplementationIdentity: ref.GetImplementationIdentity(), EffectType: ref.GetEffectType()},
		Adapter:                workflows.AdapterKind(req.Msg.GetAdapter()),
		RetryClass:             workflows.RetryClass(req.Msg.GetRetryClass()),
		MaxAttempts:            req.Msg.GetMaxAttempts(),
		TriggerOrigin:          req.Msg.GetTriggerOrigin(),
		SupersedesInvocationID: req.Msg.GetSupersedesInvocationId(),
		Binding:                fromProtoTargetEffectBinding(req.Msg.GetBinding()),
		Actor:                  principalSubject(ctx),
	}, s.now().UTC())
	if err != nil {
		return nil, fleetInvalidArgument("%v", err)
	}
	if err := s.persistEffectInvocationConfigMap(ctx, rec, nil); err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.CreateEffectIntentResponse{
		Invocation: toProtoEffectInvocationDetail(rec),
	}), nil
}

// RevalidateEffectTarget runs dispatch-time or post-wait target binding revalidation against live state.
func (s *WorkflowPlatformServer) RevalidateEffectTarget(
	ctx context.Context,
	req *connect.Request[workflowsv1.RevalidateEffectTargetRequest],
) (*connect.Response[workflowsv1.RevalidateEffectTargetResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	invID := strings.TrimSpace(req.Msg.GetInvocationId())
	if invID == "" {
		return nil, fleetInvalidArgument("invocation_id is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	rec, cm, err := s.loadEffectInvocationConfigMap(ctx, ns, invID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	check, revalErr := workflows.RevalidateTargetBinding(rec, &workflows.LiveTargetSnapshot{
		TargetCluster:    req.Msg.GetLiveCluster(),
		TargetNamespace:  req.Msg.GetLiveNamespace(),
		TargetKind:       req.Msg.GetLiveKind(),
		TargetName:       req.Msg.GetLiveName(),
		TargetUID:        req.Msg.GetLiveUid(),
		ResourceRevision: req.Msg.GetLiveResourceRevision(),
		ReleaseRevision:  req.Msg.GetLiveReleaseRevision(),
		PlanHash:         req.Msg.GetLivePlanHash(),
		ObservedAt:       s.now().UTC(),
	}, req.Msg.GetPhase(), s.now().UTC())
	if persistErr := s.persistEffectInvocationConfigMap(ctx, rec, cm); persistErr != nil {
		return nil, persistErr
	}
	if revalErr != nil && !errors.Is(revalErr, workflows.ErrTargetBindingDrift) && !errors.Is(revalErr, workflows.ErrApprovalReviewStale) {
		return nil, fleetInvalidArgument("%v", revalErr)
	}
	return connect.NewResponse(&workflowsv1.RevalidateEffectTargetResponse{
		Invocation: toProtoEffectInvocationDetail(rec),
		Check:      toProtoRevalidationCheck(check),
	}), nil
}

// ReconcileEffectInvocation reconciles an uncertain/lost-response effect via receipts and live state,
// preserving uncertainty whenever causal attribution cannot be established.
func (s *WorkflowPlatformServer) ReconcileEffectInvocation(
	ctx context.Context,
	req *connect.Request[workflowsv1.ReconcileEffectInvocationRequest],
) (*connect.Response[workflowsv1.ReconcileEffectInvocationResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	invID := strings.TrimSpace(req.Msg.GetInvocationId())
	if invID == "" {
		return nil, fleetInvalidArgument("invocation_id is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	rec, cm, err := s.loadEffectInvocationConfigMap(ctx, ns, invID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	decision, recErr := workflows.ReconcileUncertainEffect(rec, &workflows.EffectReconcileProbe{
		ProviderReceiptFound:        req.Msg.GetProviderReceiptFound(),
		ProviderReceiptID:           req.Msg.GetProviderReceiptId(),
		ProviderReceiptOperationKey: req.Msg.GetProviderReceiptOperationKey(),
		ProviderConfirmedNotApplied: req.Msg.GetProviderConfirmedNotApplied(),
		TargetAtDesiredValue:        req.Msg.GetTargetAtDesiredValue(),
		TargetObservedRevision:      req.Msg.GetTargetObservedRevision(),
		TargetOperationKeyMarker:    req.Msg.GetTargetOperationKeyMarker(),
		AdapterNote:                 req.Msg.GetAdapterNote(),
		ProbedAt:                    s.now().UTC(),
	}, s.now().UTC())
	if recErr != nil {
		return nil, fleetInvalidArgument("%v", recErr)
	}
	if err := s.persistEffectInvocationConfigMap(ctx, rec, cm); err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.ReconcileEffectInvocationResponse{
		Invocation: toProtoEffectInvocationDetail(rec),
		Decision:   toProtoReconcileDecision(decision),
	}), nil
}

// RecordEffectVerification records post-change verification and incident recovery outcomes separately
// from action completion.
func (s *WorkflowPlatformServer) RecordEffectVerification(
	ctx context.Context,
	req *connect.Request[workflowsv1.RecordEffectVerificationRequest],
) (*connect.Response[workflowsv1.RecordEffectVerificationResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	invID := strings.TrimSpace(req.Msg.GetInvocationId())
	if invID == "" {
		return nil, fleetInvalidArgument("invocation_id is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	rec, cm, err := s.loadEffectInvocationConfigMap(ctx, ns, invID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	if err := workflows.RecordVerificationAndRecovery(
		rec,
		workflows.PostVerificationState(req.Msg.GetPostChangeVerification()),
		req.Msg.GetVerificationSummary(),
		workflows.RecoveryOutcomeState(req.Msg.GetRecoveryOutcome()),
		req.Msg.GetRecoverySummary(),
		s.now().UTC(),
	); err != nil {
		return nil, fleetInvalidArgument("%v", err)
	}
	if err := s.persistEffectInvocationConfigMap(ctx, rec, cm); err != nil {
		return nil, err
	}
	return connect.NewResponse(&workflowsv1.RecordEffectVerificationResponse{
		Invocation: toProtoEffectInvocationDetail(rec),
	}), nil
}

// EvaluateEffectSafetyScenario runs a deterministic #267 safety scenario with zero live mutations.
func (s *WorkflowPlatformServer) EvaluateEffectSafetyScenario(
	ctx context.Context,
	req *connect.Request[workflowsv1.EvaluateEffectSafetyScenarioRequest],
) (*connect.Response[workflowsv1.EvaluateEffectSafetyScenarioResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := defaultActionNamespace(req.Msg.GetNamespace())
	proj := defaultActionProject(req.Msg.GetProject())
	if authErr := s.authorizeNamespaceProject(ctx, ns, proj, auth.ActionRead, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	rep := workflows.EvaluateEffectSafetyScenario(req.Msg.GetScenario(), s.now().UTC())
	return connect.NewResponse(&workflowsv1.EvaluateEffectSafetyScenarioResponse{
		Scenario:          rep.Scenario,
		PassedInvariants:  rep.PassedInvariants,
		Summary:           rep.Summary,
		Assertions:        rep.Assertions,
		Invocation:        toProtoEffectInvocationDetail(&rep.Invocation),
		Compensation:      toProtoEffectInvocationDetail(rep.Compensation),
		NamespaceIsolated: rep.NamespaceIsolated,
	}), nil
}

func (s *WorkflowPlatformServer) listAuthorizedEffectInvocations(
	ctx context.Context,
	namespace, project string,
) ([]*workflows.EffectInvocationRecord, error) {
	return listAuthorizedWorkflowConfigMaps(ctx, s.PaprikaServer, namespace, project, workflowRecordMeta[*workflows.EffectInvocationRecord]{
		KindLabel: effectInvKindLabel,
		KindValue: effectInvKindValue,
		LabelName: "effect invocations",
		Decode:    decodeEffectInvocationRecord,
		Meta: func(r *workflows.EffectInvocationRecord) (string, string, string, time.Time) {
			return r.Namespace, r.Project, r.InvocationID, r.UpdatedAt
		},
	})
}

func (s *WorkflowPlatformServer) loadEffectInvocationConfigMap(
	ctx context.Context,
	ns, invID string,
) (*workflows.EffectInvocationRecord, *corev1.ConfigMap, error) {
	return loadTypedWorkflowConfigMap(ctx, s.client, ns, effectInvocationConfigMapName(invID), "effect invocation", invID, decodeEffectInvocationRecord)
}

func (s *WorkflowPlatformServer) persistEffectInvocationConfigMap(
	ctx context.Context,
	rec *workflows.EffectInvocationRecord,
	existing *corev1.ConfigMap,
) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal effect invocation %s: %w", rec.InvocationID, err)
	}
	labels := map[string]string{
		effectInvKindLabel:    effectInvKindValue,
		effectInvProjectLabel: defaultActionProject(rec.Project),
	}
	annotations := map[string]string{
		effectInvIDAnnotation: rec.InvocationID,
	}
	if existing != nil {
		updated := existing.DeepCopy()
		updated.Labels = labels
		updated.Annotations = annotations
		if updated.Data == nil {
			updated.Data = make(map[string]string)
		}
		updated.Data[effectInvPayloadKey] = string(raw)
		if err := s.client.Update(ctx, updated); err != nil {
			return fmt.Errorf("update effect invocation ConfigMap: %w", err)
		}
		return nil
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:        effectInvocationConfigMapName(rec.InvocationID),
			Namespace:   rec.Namespace,
			Labels:      labels,
			Annotations: annotations,
		},
		Data: map[string]string{effectInvPayloadKey: string(raw)},
	}
	if err := s.client.Create(ctx, cm); err != nil {
		return fmt.Errorf("create effect invocation ConfigMap: %w", err)
	}
	return nil
}

func decodeEffectInvocationRecord(cm *corev1.ConfigMap) (*workflows.EffectInvocationRecord, bool) {
	if cm == nil || cm.Data == nil {
		return nil, false
	}
	raw := cm.Data[effectInvPayloadKey]
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}
	var rec workflows.EffectInvocationRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil || rec.InvocationID == "" {
		return nil, false
	}
	if rec.Namespace == "" {
		rec.Namespace = cm.Namespace
	}
	return &rec, true
}

func effectInvocationConfigMapName(invID string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(invID))))
	return "paprika-effect-" + hex.EncodeToString(sum[:8])
}
