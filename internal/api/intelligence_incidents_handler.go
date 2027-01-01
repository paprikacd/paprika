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
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/auth"
	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	"github.com/benebsworth/paprika/internal/intelligence"
	"github.com/benebsworth/paprika/internal/workflows"
)

const (
	incidentCaseKindLabel    = "paprika.io/kind"
	incidentCaseKindValue    = "incident-intelligence-case"
	incidentCaseProjectLabel = "paprika.io/project"
	incidentCaseIDAnnotation = "paprika.io/incident-case-id"
	incidentCasePayloadKey   = "incident-case.json"
)

// ListIncidentCases returns durable persisted incident intelligence cases in scope.
// Live lists never fabricate demo rows when no cases are persisted.
func (s *IntelligenceServer) ListIncidentCases(
	ctx context.Context,
	req *connect.Request[intelligencev1.ListIncidentCasesRequest],
) (*connect.Response[intelligencev1.ListIncidentCasesResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	recs, err := listAuthorizedWorkflowConfigMaps(ctx, s.PaprikaServer, strings.TrimSpace(req.Msg.GetNamespace()), strings.TrimSpace(req.Msg.GetProject()), incidentCaseRecordMeta())
	if err != nil {
		return nil, err
	}
	appFilter := strings.TrimSpace(req.Msg.GetApplication())
	summaries := make([]*intelligencev1.IncidentCaseSummary, 0, len(recs))
	for _, rec := range recs {
		if appFilter != "" && rec.Scope.Application != appFilter {
			continue
		}
		summaries = append(summaries, toProtoIncidentCaseSummary(rec))
	}
	return connect.NewResponse(&intelligencev1.ListIncidentCasesResponse{
		Cases:                   summaries,
		HypothesisBoundaryNote:  intelligence.IncidentHypothesisBoundaryNotice,
		OperationalBoundaryNote: intelligence.IncidentOperationalEffectBoundaryNotice,
	}), nil
}

// GetIncidentCase loads one persisted incident intelligence case with all evidence, hypotheses, and revisions.
func (s *IntelligenceServer) GetIncidentCase(
	ctx context.Context,
	req *connect.Request[intelligencev1.GetIncidentCaseRequest],
) (*connect.Response[intelligencev1.GetIncidentCaseResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	rec, _, err := s.loadAuthorizedIncidentCase(ctx, req.Msg.GetNamespace(), req.Msg.GetCaseId(), auth.ActionRead)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&intelligencev1.GetIncidentCaseResponse{
		IncidentCase: toProtoIncidentCaseDetail(rec),
	}), nil
}

// UpsertIncidentCase validates and persists an incident case with a new immutable hypothesis revision.
func (s *IntelligenceServer) UpsertIncidentCase(
	ctx context.Context,
	req *connect.Request[intelligencev1.UpsertIncidentCaseRequest],
) (*connect.Response[intelligencev1.UpsertIncidentCaseResponse], error) {
	if req == nil || req.Msg == nil || req.Msg.GetIncidentCase() == nil {
		return nil, fleetInvalidArgument("incident_case is required")
	}
	c := fromProtoIncidentCaseDetail(req.Msg.GetIncidentCase())
	normalizeIncidentCaseDefaults(&c, s.now().UTC())
	if authErr := s.authorizeNamespaceProject(ctx, c.Scope.Namespace, c.Scope.Project, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	if err := s.mergeExistingIncidentHistory(ctx, &c); err != nil {
		return nil, err
	}
	if err := s.finalizeIncidentCaseForSave(ctx, &c, req.Msg.GetActor(), req.Msg.GetMaterialChangeReason()); err != nil {
		return nil, err
	}
	if err := s.saveIncidentCaseConfigMap(ctx, &c); err != nil {
		return nil, err
	}
	return connect.NewResponse(&intelligencev1.UpsertIncidentCaseResponse{
		IncidentCase: toProtoIncidentCaseDetail(&c),
	}), nil
}

func (s *IntelligenceServer) finalizeIncidentCaseForSave(
	ctx context.Context,
	c *intelligence.IncidentCase,
	actor, reason string,
) error {
	if len(c.Revisions) == 0 || strings.TrimSpace(reason) != "" {
		if _, err := intelligence.AppendCaseRevision(c, resolveAuditActor(ctx, actor), reason, s.now().UTC()); err != nil {
			return mapIncidentDomainError(err)
		}
	}
	if err := intelligence.ValidateIncidentCase(c); err != nil {
		return mapIncidentDomainError(err)
	}
	return nil
}

func normalizeIncidentCaseDefaults(c *intelligence.IncidentCase, now time.Time) {
	c.Scope.Namespace = defaultActionNamespace(c.Scope.Namespace)
	if strings.TrimSpace(c.Scope.Project) == "" {
		c.Scope.Project = "default"
	}
	if c.HypothesisBoundaryNote == "" {
		c.HypothesisBoundaryNote = intelligence.IncidentHypothesisBoundaryNotice
	}
	if c.OperationalBoundaryNote == "" {
		c.OperationalBoundaryNote = intelligence.IncidentOperationalEffectBoundaryNotice
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now
	}
}

func (s *IntelligenceServer) mergeExistingIncidentHistory(ctx context.Context, c *intelligence.IncidentCase) error {
	if strings.TrimSpace(c.CaseID) == "" {
		return nil
	}
	existing, _, err := s.loadIncidentCaseConfigMap(ctx, c.Scope.Namespace, c.CaseID)
	if err != nil {
		if connect.CodeOf(err) == connect.CodeNotFound {
			return nil
		}
		return err
	}
	if existing == nil {
		return nil
	}
	existingNS := defaultActionNamespace(existing.Scope.Namespace)
	existingProj := defaultActionProject(existing.Scope.Project)
	if authErr := s.authorizeNamespaceProject(ctx, existingNS, existingProj, auth.ActionWrite, auth.ResourcePipelines); authErr != nil {
		return connect.NewError(connect.CodePermissionDenied, authErr)
	}
	c.CreatedAt = existing.CreatedAt
	if len(c.Revisions) < len(existing.Revisions) {
		c.Revisions = existing.Revisions
	}
	return nil
}

// DispatchHypothesisTest dispatches ONLY a scoped registered read-only diagnostic action and records
// a pending execution excluded from completed supporting evidence.
func (s *IntelligenceServer) DispatchHypothesisTest(
	ctx context.Context,
	req *connect.Request[intelligencev1.DispatchHypothesisTestRequest],
) (*connect.Response[intelligencev1.DispatchHypothesisTestResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	rec, _, err := s.loadAuthorizedIncidentCase(ctx, req.Msg.GetNamespace(), req.Msg.GetCaseId(), auth.ActionWrite)
	if err != nil {
		return nil, err
	}
	catalog := intelligence.DefaultDiagnosticActionCatalog(rec.Scope.Namespace, rec.Scope.Project)
	exec, err := intelligence.DispatchHypothesisTest(rec, &intelligence.DispatchHypothesisTestInput{
		HypothesisID:  strings.TrimSpace(req.Msg.GetHypothesisId()),
		TestID:        strings.TrimSpace(req.Msg.GetTestId()),
		ActionID:      strings.TrimSpace(req.Msg.GetActionId()),
		ActionVersion: strings.TrimSpace(req.Msg.GetActionVersion()),
		TargetScope:   fromProtoIncidentScope(req.Msg.GetTargetScope()),
		Actor:         resolveAuditActor(ctx, req.Msg.GetActor()),
	}, catalog, s.now().UTC())
	if err != nil {
		return nil, mapIncidentDomainError(err)
	}
	if err := s.saveIncidentCaseConfigMap(ctx, rec); err != nil {
		return nil, err
	}
	return connect.NewResponse(&intelligencev1.DispatchHypothesisTestResponse{
		Execution:    toProtoHypothesisTestExecution(&exec),
		IncidentCase: toProtoIncidentCaseDetail(rec),
	}), nil
}

// RecordHypothesisTestOutcome transitions a dispatched hypothesis test to completed, failed, or
// inconclusive and records any resulting observed evidence and revision shift.
func (s *IntelligenceServer) RecordHypothesisTestOutcome(
	ctx context.Context,
	req *connect.Request[intelligencev1.RecordHypothesisTestOutcomeRequest],
) (*connect.Response[intelligencev1.RecordHypothesisTestOutcomeResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	rec, _, err := s.loadAuthorizedIncidentCase(ctx, req.Msg.GetNamespace(), req.Msg.GetCaseId(), auth.ActionWrite)
	if err != nil {
		return nil, err
	}
	var produced *intelligence.IncidentEvidenceRef
	if req.Msg.GetProducedEvidence() != nil {
		ev := fromProtoIncidentEvidenceRef(req.Msg.GetProducedEvidence())
		produced = &ev
	}
	exec, err := intelligence.RecordHypothesisTestOutcome(rec, &intelligence.RecordHypothesisTestOutcomeInput{
		HypothesisID:          strings.TrimSpace(req.Msg.GetHypothesisId()),
		ExecutionID:           strings.TrimSpace(req.Msg.GetExecutionId()),
		Status:                intelligence.TestExecutionStatus(strings.TrimSpace(req.Msg.GetStatus())),
		ResultSummary:         strings.TrimSpace(req.Msg.GetResultSummary()),
		ProducedEvidence:      produced,
		SupportsHypothesis:    req.Msg.GetSupportsHypothesis(),
		ContradictsHypothesis: req.Msg.GetContradictsHypothesis(),
		NewLeadingID:          strings.TrimSpace(req.Msg.GetNewLeadingHypothesisId()),
		MaterialChangeReason:  strings.TrimSpace(req.Msg.GetMaterialChangeReason()),
		Actor:                 resolveAuditActor(ctx, req.Msg.GetActor()),
	}, s.now().UTC())
	if err != nil {
		return nil, mapIncidentDomainError(err)
	}
	if err := s.saveIncidentCaseConfigMap(ctx, rec); err != nil {
		return nil, err
	}
	return connect.NewResponse(&intelligencev1.RecordHypothesisTestOutcomeResponse{
		Execution:    toProtoHypothesisTestExecution(&exec),
		IncidentCase: toProtoIncidentCaseDetail(rec),
	}), nil
}

// EvaluateIncidentIntelligenceFixture evaluates the retained synthetic INC-284 case without writing
// or mutating live production state, returning quantitative claim and contradiction quality metrics.
func (s *IntelligenceServer) EvaluateIncidentIntelligenceFixture(
	ctx context.Context,
	req *connect.Request[intelligencev1.EvaluateIncidentIntelligenceFixtureRequest],
) (*connect.Response[intelligencev1.EvaluateIncidentIntelligenceFixtureResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if authErr := s.authorizeNamespaceProject(ctx, "production", "commerce", auth.ActionRead, auth.ResourcePipelines); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	fixture := intelligence.BuildINC284SyntheticCase(s.now().UTC())
	report := intelligence.EvaluateIncidentCaseQuality([]intelligence.IncidentCase{fixture})
	findings := make([]*intelligencev1.IncidentQualityFinding, 0, len(report.Findings))
	for _, f := range report.Findings {
		findings = append(findings, &intelligencev1.IncidentQualityFinding{
			CaseId:       f.CaseID,
			HypothesisId: f.HypothesisID,
			Category:     f.Category,
			Message:      f.Message,
		})
	}
	return connect.NewResponse(&intelligencev1.EvaluateIncidentIntelligenceFixtureResponse{
		FixtureCase: toProtoIncidentCaseDetail(&report.FixtureCase),
		Metrics: &intelligencev1.IncidentQualityMetrics{
			EvaluatedCases:                report.Metrics.EvaluatedCases,
			TotalClaims:                   report.Metrics.TotalClaims,
			UnsupportedClaimsCount:        report.Metrics.UnsupportedClaimsCount,
			MissedContradictionsCount:     report.Metrics.MissedContradictionsCount,
			PendingPromotedAsSupportCount: report.Metrics.PendingPromotedAsSupportCount,
			UnitPreservationViolations:    report.Metrics.UnitPreservationViolations,
			PopulationMixViolations:       report.Metrics.PopulationMixViolations,
			RevisionIntegrityValid:        report.Metrics.RevisionIntegrityValid,
		},
		Findings: findings,
		Passed:   report.Passed,
		Notice:   "Synthetic INC-284 evaluation only — read-only quality verification with zero production state mutation.",
	}), nil
}

func incidentCaseRecordMeta() workflowRecordMeta[*intelligence.IncidentCase] {
	return workflowRecordMeta[*intelligence.IncidentCase]{
		KindLabel: incidentCaseKindLabel,
		KindValue: incidentCaseKindValue,
		LabelName: "incident cases",
		Decode:    decodeIncidentCaseConfigMap,
		Meta: func(rec *intelligence.IncidentCase) (string, string, string, time.Time) {
			return rec.Scope.Namespace, rec.Scope.Project, rec.CaseID, rec.UpdatedAt
		},
	}
}

func (s *IntelligenceServer) loadAuthorizedIncidentCase(
	ctx context.Context,
	namespace, caseID string,
	action auth.Action,
) (*intelligence.IncidentCase, *corev1.ConfigMap, error) {
	id := strings.TrimSpace(caseID)
	if id == "" {
		return nil, nil, fleetInvalidArgument("case_id is required")
	}
	rec, cm, err := s.loadIncidentCaseConfigMap(ctx, defaultActionNamespace(namespace), id)
	if err != nil {
		return nil, nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Scope.Namespace, rec.Scope.Project, action, auth.ResourcePipelines); authErr != nil {
		return nil, nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	return rec, cm, nil
}

func (s *IntelligenceServer) loadIncidentCaseConfigMap(
	ctx context.Context,
	ns, caseID string,
) (*intelligence.IncidentCase, *corev1.ConfigMap, error) {
	return loadTypedWorkflowConfigMap(ctx, s.client, ns, incidentCaseConfigMapName(caseID), "incident case", caseID, decodeIncidentCaseConfigMap)
}

func (s *IntelligenceServer) saveIncidentCaseConfigMap(ctx context.Context, rec *intelligence.IncidentCase) error {
	if s.client == nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	payload, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal incident case: %w", err)
	}
	ns := defaultActionNamespace(rec.Scope.Namespace)
	cmName := incidentCaseConfigMapName(rec.CaseID)
	var existing corev1.ConfigMap
	err = s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: cmName}, &existing)
	if apierrors.IsNotFound(err) {
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      cmName,
				Namespace: ns,
				Labels: map[string]string{
					incidentCaseKindLabel:    incidentCaseKindValue,
					incidentCaseProjectLabel: defaultActionProject(rec.Scope.Project),
				},
				Annotations: map[string]string{
					incidentCaseIDAnnotation: rec.CaseID,
				},
			},
			Data: map[string]string{
				incidentCasePayloadKey: string(payload),
			},
		}
		if createErr := s.client.Create(ctx, cm); createErr != nil {
			return fmt.Errorf("create incident case ConfigMap: %w", createErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("get incident case ConfigMap: %w", err)
	}
	if existing.Data == nil {
		existing.Data = map[string]string{}
	}
	existing.Data[incidentCasePayloadKey] = string(payload)
	if existing.Labels == nil {
		existing.Labels = map[string]string{}
	}
	existing.Labels[incidentCaseKindLabel] = incidentCaseKindValue
	existing.Labels[incidentCaseProjectLabel] = defaultActionProject(rec.Scope.Project)
	if updateErr := s.client.Update(ctx, &existing); updateErr != nil {
		return fmt.Errorf("update incident case ConfigMap: %w", updateErr)
	}
	return nil
}

func decodeIncidentCaseConfigMap(cm *corev1.ConfigMap) (*intelligence.IncidentCase, bool) {
	if cm == nil || cm.Data == nil {
		return nil, false
	}
	raw, ok := cm.Data[incidentCasePayloadKey]
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, false
	}
	var rec intelligence.IncidentCase
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, false
	}
	return &rec, true
}

func incidentCaseConfigMapName(caseID string) string {
	sum := sha256.Sum256([]byte("incident-case:" + strings.TrimSpace(caseID)))
	return "paprika-incident-" + hex.EncodeToString(sum[:8])
}

func mapIncidentDomainError(err error) error {
	switch {
	case errors.Is(err, intelligence.ErrUnknownHypothesis), errors.Is(err, intelligence.ErrUnknownTestExecution):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, intelligence.ErrHypothesisTestOutOfScope), errors.Is(err, intelligence.ErrMutatingActionForbidden):
		return connect.NewError(connect.CodePermissionDenied, err)
	case errors.Is(err, intelligence.ErrActionNotRegistered),
		errors.Is(err, intelligence.ErrPendingTestPromotedAsSupport),
		errors.Is(err, intelligence.ErrMissingMaterialChangeReason),
		errors.Is(err, intelligence.ErrInvalidIncidentCase):
		return connect.NewError(connect.CodeInvalidArgument, err)
	default:
		return err
	}
}

func resolveAuditActor(ctx context.Context, explicit string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return trimmed
	}
	return principalActorFromContext(ctx)
}

// Compile-time check that workflows.ActionVersion stays linked for catalog lookup.
var _ workflows.ActionVersion
