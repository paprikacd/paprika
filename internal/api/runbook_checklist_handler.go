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
	"time"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/investigator"
)

const (
	runbookChecklistKindLabel    = "paprika.io/kind"
	runbookChecklistKindValue    = "runbook-checklist"
	runbookChecklistAppLabel     = "app.paprika.io/name"
	runbookChecklistProjectLabel = "paprika.io/project"
	runbookChecklistIDAnnotation = "paprika.io/runbook-checklist-id"
	runbookChecklistPayloadKey   = "checklist.json"
	runbookChecklistMaxSteps     = 50
	runbookChecklistMaxStepEvs   = 24
)

// ListRunbookChecklists lists durable evidence-linked checklists scoped by namespace, application, and project.
func (s *PaprikaServer) ListRunbookChecklists(
	ctx context.Context,
	req *connect.Request[paprikav1.ListRunbookChecklistsRequest],
) (*connect.Response[paprikav1.ListRunbookChecklistsResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if s.client == nil {
		return connect.NewResponse(&paprikav1.ListRunbookChecklistsResponse{
			ScopeNotice: investigator.RunbookChecklistScopeNotice,
		}), nil
	}

	ns := strings.TrimSpace(req.Msg.Namespace)
	appName := strings.TrimSpace(req.Msg.Application)
	projectFilter := strings.TrimSpace(req.Msg.Project)

	labels := client.MatchingLabels{runbookChecklistKindLabel: runbookChecklistKindValue}
	if appName != "" {
		labels[runbookChecklistAppLabel] = appName
	}
	opts := []client.ListOption{labels}
	if ns != "" {
		opts = append(opts, client.InNamespace(ns))
	}

	var cms corev1.ConfigMapList
	if err := s.client.List(ctx, &cms, opts...); err != nil {
		return nil, fmt.Errorf("listing runbook checklists: %w", err)
	}

	summaries := s.collectAuthorizedChecklistSummaries(ctx, cms.Items, appName, projectFilter)
	sortChecklistSummaries(summaries)
	return connect.NewResponse(&paprikav1.ListRunbookChecklistsResponse{
		Checklists:  summaries,
		ScopeNotice: investigator.RunbookChecklistScopeNotice,
	}), nil
}

// GetRunbookChecklist fetches one durable checklist and evaluates live evidence staleness
// without silently refreshing or altering recorded proof.
func (s *PaprikaServer) GetRunbookChecklist(
	ctx context.Context,
	req *connect.Request[paprikav1.GetRunbookChecklistRequest],
) (*connect.Response[paprikav1.GetRunbookChecklistResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.Namespace)
	appName := strings.TrimSpace(req.Msg.Application)
	chkID := strings.TrimSpace(req.Msg.ChecklistId)
	if ns == "" || appName == "" || chkID == "" {
		return nil, fleetInvalidArgument("namespace, application, and checklist_id are required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}

	rec, _, err := s.getRunbookChecklistConfigMap(ctx, ns, appName, chkID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourceApplications); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}

	liveApp := s.loadOptionalLiveApplication(ctx, rec.Namespace, rec.Application)
	eval := investigator.EvaluateRunbookChecklist(&rec, liveApp, s.now().UTC(), investigator.DefaultEvidenceStalenessAge)
	return connect.NewResponse(&paprikav1.GetRunbookChecklistResponse{
		Checklist: toProtoChecklistDetail(&eval),
	}), nil
}

// SaveRunbookChecklist creates or updates a versioned evidence-linked runbook checklist
// with optimistic concurrency on expected_revision, keeping verification, attestation,
// and operational actions strictly distinct and blocking approval bypasses.
func (s *PaprikaServer) SaveRunbookChecklist(
	ctx context.Context,
	req *connect.Request[paprikav1.SaveRunbookChecklistRequest],
) (*connect.Response[paprikav1.SaveRunbookChecklistResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	draft, err := parseChecklistSaveRequest(req.Msg, principalActorFromContext(ctx), s.now().UTC())
	if err != nil {
		return nil, err
	}

	liveApp, project, err := s.authorizeChecklistAppWrite(ctx, draft.namespace, draft.application, draft.project)
	if err != nil {
		return nil, err
	}
	draft.project = project

	existing, existingCM, err := s.findExistingRunbookChecklist(ctx, draft.namespace, draft.application, draft.checklistID)
	if err != nil {
		return nil, err
	}
	nextRev, defVer, defBumped, err := resolveChecklistSaveVersions(existing, &draft, req.Msg.ExpectedRevision)
	if err != nil {
		return nil, err
	}

	rec := buildPersistedChecklistRecord(existing, &draft, nextRev, defVer, s.now().UTC(), principalActorFromContext(ctx))
	if err := s.persistRunbookChecklistConfigMap(ctx, &rec, existingCM); err != nil {
		return nil, err
	}

	eval := investigator.EvaluateRunbookChecklist(&rec, liveApp, s.now().UTC(), investigator.DefaultEvidenceStalenessAge)
	return connect.NewResponse(&paprikav1.SaveRunbookChecklistResponse{
		Checklist:               toProtoChecklistDetail(&eval),
		DefinitionVersionBumped: defBumped,
	}), nil
}

// RunChecklistDiagnosticRead executes an explicit, bounded, read-only investigation
// query reusing Paprika's existing Investigator registry and caller permissions.
// It never executes arbitrary commands, mutates resources, or silently overwrites saved proof.
func (s *PaprikaServer) RunChecklistDiagnosticRead(
	ctx context.Context,
	req *connect.Request[paprikav1.RunChecklistDiagnosticReadRequest],
) (*connect.Response[paprikav1.RunChecklistDiagnosticReadResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.Namespace)
	appName := strings.TrimSpace(req.Msg.Application)
	chkID := strings.TrimSpace(req.Msg.ChecklistId)
	stepID := strings.TrimSpace(req.Msg.StepId)
	if ns == "" || appName == "" || stepID == "" {
		return nil, fleetInvalidArgument("namespace, application, and step_id are required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}

	invRes, err := s.Investigate(ctx, connect.NewRequest(&paprikav1.InvestigateRequest{
		ApplicationNamespace: ns,
		ApplicationName:      appName,
		ResourceKind:         strings.TrimSpace(req.Msg.ResourceKind),
		ResourceName:         strings.TrimSpace(req.Msg.ResourceName),
		ResourceNamespace:    firstNonEmpty(strings.TrimSpace(req.Msg.ResourceNamespace), ns),
	}))
	if err != nil {
		return nil, err
	}

	now := s.now().UTC()
	liveApp := s.loadOptionalLiveApplication(ctx, ns, appName)
	observedRev := ""
	if liveApp != nil {
		observedRev = firstNonEmpty(liveApp.Status.SourceRevision, liveApp.Status.Revision, liveApp.Spec.Source.Revision)
	}
	candidates := diagnosticFindingsToCandidateEvidence(invRes.Msg, ns, appName, observedRev, now)
	return connect.NewResponse(&paprikav1.RunChecklistDiagnosticReadResponse{
		ChecklistId:       chkID,
		StepId:            stepID,
		ObservedRevision:  observedRev,
		CapturedAtUnixMs:  now.UnixMilli(),
		Summary:           firstNonEmpty(invRes.Msg.GetSummary(), "Bounded diagnostic read completed."),
		CandidateEvidence: candidates,
		ScopeNotice:       investigator.RunbookChecklistScopeNotice,
	}), nil
}

type parsedChecklistDraft struct {
	namespace    string
	application  string
	project      string
	checklistID  string
	title        string
	findingID    string
	findingTitle string
	owner        string
	steps        []investigator.ChecklistStep
}

func parseChecklistSaveRequest(
	msg *paprikav1.SaveRunbookChecklistRequest,
	actor string,
	now time.Time,
) (parsedChecklistDraft, error) {
	ns := strings.TrimSpace(msg.Namespace)
	appName := strings.TrimSpace(msg.Application)
	title := strings.TrimSpace(msg.Title)
	if ns == "" || appName == "" || title == "" {
		return parsedChecklistDraft{}, fleetInvalidArgument("namespace, application, and title are required")
	}
	if len(msg.Steps) == 0 {
		return parsedChecklistDraft{}, fleetInvalidArgument("at least one checklist step is required")
	}
	if len(msg.Steps) > runbookChecklistMaxSteps {
		return parsedChecklistDraft{}, fleetInvalidArgument("at most %d checklist steps are allowed", runbookChecklistMaxSteps)
	}

	steps, err := parseProtoChecklistSteps(msg.Steps, actor, now)
	if err != nil {
		return parsedChecklistDraft{}, err
	}
	chkID := strings.TrimSpace(msg.ChecklistId)
	if chkID == "" {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d", ns, appName, title, now.UnixNano())))
		chkID = "chk-" + hex.EncodeToString(sum[:6])
	}
	return parsedChecklistDraft{
		namespace:    ns,
		application:  appName,
		project:      strings.TrimSpace(msg.Project),
		checklistID:  chkID,
		title:        title,
		findingID:    strings.TrimSpace(msg.FindingId),
		findingTitle: strings.TrimSpace(msg.FindingTitle),
		owner:        strings.TrimSpace(msg.Owner),
		steps:        steps,
	}, nil
}

func parseProtoChecklistSteps(
	in []*paprikav1.RunbookChecklistStep,
	actor string,
	now time.Time,
) ([]investigator.ChecklistStep, error) {
	out := make([]investigator.ChecklistStep, 0, len(in))
	seenIDs := make(map[string]struct{}, len(in))
	for i, s := range in {
		if s == nil {
			continue
		}
		step, err := convertSingleProtoStep(s, i, actor, now)
		if err != nil {
			return nil, err
		}
		if _, dup := seenIDs[step.StepID]; dup {
			return nil, fleetInvalidArgument("duplicate checklist step_id %q", step.StepID)
		}
		seenIDs[step.StepID] = struct{}{}
		out = append(out, step)
	}
	if len(out) == 0 {
		return nil, fleetInvalidArgument("at least one non-empty checklist step is required")
	}
	return out, nil
}

func convertSingleProtoStep(
	s *paprikav1.RunbookChecklistStep,
	index int,
	actor string,
	now time.Time,
) (investigator.ChecklistStep, error) {
	stepID := firstNonEmpty(strings.TrimSpace(s.StepId), fmt.Sprintf("step-%02d", index+1))
	order := s.Order
	if order <= 0 {
		order = safeInt32(index + 1)
	}
	if len(s.Evidence) > runbookChecklistMaxStepEvs {
		return investigator.ChecklistStep{}, fleetInvalidArgument("step %s exceeds maximum %d evidence items", stepID, runbookChecklistMaxStepEvs)
	}
	step := investigator.ChecklistStep{
		StepID:             stepID,
		Order:              order,
		Title:              strings.TrimSpace(s.Title),
		Instruction:        strings.TrimSpace(s.Instruction),
		Owner:              strings.TrimSpace(s.Owner),
		RequiresApproval:   s.RequiresApproval,
		ApprovalResolved:   s.ApprovalResolved,
		ApprovalResolvedBy: strings.TrimSpace(s.ApprovalResolvedBy),
		ApprovalResolvedAt: timeFromUnixMs(s.ApprovalResolvedAtUnixMs),
		VerificationState:  fromProtoStepVerification(s.VerificationState),
		VerificationTime:   timeFromUnixMs(s.VerificationTimeUnixMs),
		VerificationActor:  strings.TrimSpace(s.VerificationActor),
		BlockedReason:      strings.TrimSpace(s.BlockedReason),
		ObservedCondition:  strings.TrimSpace(s.ObservedCondition),
		AttestationState:   fromProtoStepAttestation(s.AttestationState),
		AttestedBy:         strings.TrimSpace(s.AttestedBy),
		AttestedAt:         timeFromUnixMs(s.AttestedAtUnixMs),
		AttestationNote:    strings.TrimSpace(s.AttestationNote),
		ActionState:        fromProtoStepAction(s.ActionState),
		ActionResourceURL:  strings.TrimSpace(s.ActionResourceUrl),
		ActionSummary:      strings.TrimSpace(s.ActionSummary),
		ResourceKind:       strings.TrimSpace(s.ResourceKind),
		ResourceName:       strings.TrimSpace(s.ResourceName),
		ResourceNamespace:  strings.TrimSpace(s.ResourceNamespace),
		Evidence:           parseProtoStepEvidence(s.Evidence, stepID, actor, now),
	}
	stampStepAuditDefaults(&step, actor, now)
	if err := investigator.ValidateChecklistStepMutation(&step); err != nil {
		return investigator.ChecklistStep{}, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return step, nil
}

func stampStepAuditDefaults(step *investigator.ChecklistStep, actor string, now time.Time) {
	if step.VerificationState == investigator.StepVerificationVerified {
		if step.VerificationTime.IsZero() {
			step.VerificationTime = now
		}
		step.VerificationActor = firstNonEmpty(step.VerificationActor, actor)
	}
	if step.AttestationState == investigator.StepAttestationAttested {
		if step.AttestedAt.IsZero() {
			step.AttestedAt = now
		}
		step.AttestedBy = firstNonEmpty(step.AttestedBy, actor)
	}
	if step.ApprovalResolved {
		if step.ApprovalResolvedAt.IsZero() {
			step.ApprovalResolvedAt = now
		}
		step.ApprovalResolvedBy = firstNonEmpty(step.ApprovalResolvedBy, actor)
	}
}

func parseProtoStepEvidence(
	in []*paprikav1.RunbookStepEvidence,
	stepID, actor string,
	now time.Time,
) []investigator.AttachedStepEvidence {
	if len(in) == 0 {
		return nil
	}
	out := make([]investigator.AttachedStepEvidence, 0, len(in))
	for idx, e := range in {
		if e == nil {
			continue
		}
		capturedAt := timeFromUnixMs(e.CapturedAtUnixMs)
		if capturedAt.IsZero() {
			capturedAt = now
		}
		attachedAt := timeFromUnixMs(e.AttachedAtUnixMs)
		if attachedAt.IsZero() {
			attachedAt = now
		}
		evID := strings.TrimSpace(e.EvidenceId)
		if evID == "" {
			sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d", stepID, e.Source, e.Summary, idx)))
			evID = "ev-" + hex.EncodeToString(sum[:6])
		}
		cohorts := make([]investigator.CohortEvidenceMetric, 0, len(e.CohortMetrics))
		for _, c := range e.CohortMetrics {
			if c == nil {
				continue
			}
			cohorts = append(cohorts, investigator.CohortEvidenceMetric{
				Label:        strings.TrimSpace(c.Label),
				Failures:     c.Failures,
				Requests:     c.Requests,
				ErrorPercent: c.ErrorPercent,
			})
		}
		out = append(out, investigator.AttachedStepEvidence{
			EvidenceID:    evID,
			Source:        firstNonEmpty(strings.TrimSpace(e.Source), "operator"),
			Window:        strings.TrimSpace(e.Window),
			Revision:      strings.TrimSpace(e.Revision),
			CapturedAt:    capturedAt,
			AttachedBy:    firstNonEmpty(strings.TrimSpace(e.AttachedBy), actor),
			AttachedAt:    attachedAt,
			Summary:       strings.TrimSpace(e.Summary),
			Detail:        strings.TrimSpace(e.Detail),
			ResourceURL:   strings.TrimSpace(e.ResourceUrl),
			CohortMetrics: cohorts,
		})
	}
	return out
}

func (s *PaprikaServer) authorizeChecklistAppWrite(
	ctx context.Context,
	ns, appName, requestedProject string,
) (liveApp *pipelinesv1alpha1.Application, project string, err error) {
	liveApp = s.loadOptionalLiveApplication(ctx, ns, appName)
	if liveApp != nil {
		project = firstNonEmpty(liveApp.Spec.Project, auth.DefaultProjectName)
		if authErr := s.authorizeApplication(ctx, auth.ActionWrite, liveApp); authErr != nil {
			return nil, "", connect.NewError(connect.CodePermissionDenied, authErr)
		}
		return liveApp, project, nil
	}
	project = firstNonEmpty(requestedProject, auth.DefaultProjectName)
	if authErr := s.authorizeNamespaceProject(ctx, ns, project, auth.ActionWrite, auth.ResourceApplications); authErr != nil {
		return nil, "", connect.NewError(connect.CodePermissionDenied, authErr)
	}
	return nil, project, nil
}

func resolveChecklistSaveVersions(
	existing *investigator.RunbookChecklistRecord,
	draft *parsedChecklistDraft,
	expectedRevision uint32,
) (nextRev, defVer uint32, defBumped bool, err error) {
	if existing == nil {
		if expectedRevision != 0 {
			return 0, 0, false, connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("checklist %s does not exist yet (expected revision %d)", draft.checklistID, expectedRevision))
		}
		return 1, 1, false, nil
	}
	if existing.Project != draft.project {
		return 0, 0, false, connect.NewError(connect.CodePermissionDenied,
			fmt.Errorf("checklist %s belongs to project %q, not %q", draft.checklistID, existing.Project, draft.project))
	}
	if expectedRevision != existing.Revision {
		return 0, 0, false, connect.NewError(connect.CodeFailedPrecondition,
			fmt.Errorf("checklist %s is at revision %d (expected %d); refresh and retry", draft.checklistID, existing.Revision, expectedRevision))
	}
	defVer = max(existing.DefinitionVersion, 1)
	if investigator.ComputeChecklistDefinitionFingerprint(existing.Steps) != investigator.ComputeChecklistDefinitionFingerprint(draft.steps) {
		defVer++
		defBumped = true
	}
	return existing.Revision + 1, defVer, defBumped, nil
}

func buildPersistedChecklistRecord(
	existing *investigator.RunbookChecklistRecord,
	draft *parsedChecklistDraft,
	revision, defVer uint32,
	now time.Time,
	actor string,
) investigator.RunbookChecklistRecord {
	createdAt := now
	if existing != nil && !existing.CreatedAt.IsZero() {
		createdAt = existing.CreatedAt
	}
	return investigator.RunbookChecklistRecord{
		Namespace:         draft.namespace,
		Application:       draft.application,
		Project:           draft.project,
		ChecklistID:       draft.checklistID,
		Title:             draft.title,
		FindingID:         draft.findingID,
		FindingTitle:      draft.findingTitle,
		Owner:             draft.owner,
		DefinitionVersion: defVer,
		Revision:          revision,
		Steps:             draft.steps,
		CreatedAt:         createdAt,
		UpdatedAt:         now,
		UpdatedBy:         actor,
	}
}

func (s *PaprikaServer) collectAuthorizedChecklistSummaries(
	ctx context.Context,
	items []corev1.ConfigMap,
	appFilter, projectFilter string,
) []*paprikav1.RunbookChecklistSummary {
	out := make([]*paprikav1.RunbookChecklistSummary, 0, len(items))
	for i := range items {
		rec, ok := decodeRunbookChecklistConfigMap(&items[i])
		if !ok {
			continue
		}
		if appFilter != "" && rec.Application != appFilter {
			continue
		}
		if projectFilter != "" && rec.Project != projectFilter {
			continue
		}
		if s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourceApplications) != nil {
			continue
		}
		liveApp := s.loadOptionalLiveApplication(ctx, rec.Namespace, rec.Application)
		eval := investigator.EvaluateRunbookChecklist(&rec, liveApp, s.now().UTC(), investigator.DefaultEvidenceStalenessAge)
		out = append(out, toProtoChecklistSummary(&eval))
	}
	return out
}

func sortChecklistSummaries(items []*paprikav1.RunbookChecklistSummary) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].UpdatedAtUnixMs != items[j].UpdatedAtUnixMs {
			return items[i].UpdatedAtUnixMs > items[j].UpdatedAtUnixMs
		}
		return items[i].ChecklistId < items[j].ChecklistId
	})
}

func (s *PaprikaServer) loadOptionalLiveApplication(ctx context.Context, ns, name string) *pipelinesv1alpha1.Application {
	if s.client == nil || ns == "" || name == "" {
		return nil
	}
	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &app); err != nil {
		return nil
	}
	return &app
}

func (s *PaprikaServer) getRunbookChecklistConfigMap(
	ctx context.Context,
	ns, appName, chkID string,
) (investigator.RunbookChecklistRecord, *corev1.ConfigMap, error) {
	cmName := runbookChecklistConfigMapName(appName, chkID)
	var cm corev1.ConfigMap
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: cmName}, &cm); err != nil {
		if apierrors.IsNotFound(err) {
			return investigator.RunbookChecklistRecord{}, nil, connect.NewError(connect.CodeNotFound,
				fmt.Errorf("runbook checklist %s/%s (%s) not found", ns, appName, chkID))
		}
		return investigator.RunbookChecklistRecord{}, nil, fmt.Errorf("getting runbook checklist %s: %w", chkID, err)
	}
	rec, ok := decodeRunbookChecklistConfigMap(&cm)
	if !ok {
		return investigator.RunbookChecklistRecord{}, nil, connect.NewError(connect.CodeInternal,
			fmt.Errorf("runbook checklist %s payload is corrupt", chkID))
	}
	return rec, &cm, nil
}

func (s *PaprikaServer) findExistingRunbookChecklist(
	ctx context.Context,
	ns, appName, chkID string,
) (*investigator.RunbookChecklistRecord, *corev1.ConfigMap, error) {
	rec, cm, err := s.getRunbookChecklistConfigMap(ctx, ns, appName, chkID)
	if err != nil {
		if connect.CodeOf(err) == connect.CodeNotFound {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	return &rec, cm, nil
}

func (s *PaprikaServer) persistRunbookChecklistConfigMap(
	ctx context.Context,
	rec *investigator.RunbookChecklistRecord,
	existingCM *corev1.ConfigMap,
) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshaling runbook checklist: %w", err)
	}
	cmName := runbookChecklistConfigMapName(rec.Application, rec.ChecklistID)
	labels := map[string]string{
		"app.paprika.io/managed-by":  "paprika",
		runbookChecklistKindLabel:    runbookChecklistKindValue,
		runbookChecklistAppLabel:     sanitizeK8sLabelValue(rec.Application),
		runbookChecklistProjectLabel: sanitizeK8sLabelValue(rec.Project),
	}
	annotations := map[string]string{
		runbookChecklistIDAnnotation: rec.ChecklistID,
		runbookChecklistProjectLabel: rec.Project,
	}

	if existingCM == nil {
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Namespace:   rec.Namespace,
				Name:        cmName,
				Labels:      labels,
				Annotations: annotations,
			},
			Data: map[string]string{runbookChecklistPayloadKey: string(raw)},
		}
		if createErr := s.client.Create(ctx, cm); createErr != nil {
			if apierrors.IsAlreadyExists(createErr) {
				return connect.NewError(connect.CodeFailedPrecondition,
					fmt.Errorf("runbook checklist %s already exists; refresh and retry", rec.ChecklistID))
			}
			return fmt.Errorf("creating runbook checklist %s: %w", rec.ChecklistID, createErr)
		}
		return nil
	}

	updated := existingCM.DeepCopy()
	updated.Labels = labels
	updated.Annotations = annotations
	updated.Data = map[string]string{runbookChecklistPayloadKey: string(raw)}
	if updateErr := s.client.Update(ctx, updated); updateErr != nil {
		if apierrors.IsConflict(updateErr) {
			return connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("concurrent edit conflict on runbook checklist %s; refresh and retry", rec.ChecklistID))
		}
		return fmt.Errorf("updating runbook checklist %s: %w", rec.ChecklistID, updateErr)
	}
	return nil
}

func decodeRunbookChecklistConfigMap(cm *corev1.ConfigMap) (investigator.RunbookChecklistRecord, bool) {
	if cm == nil || cm.Data == nil {
		return investigator.RunbookChecklistRecord{}, false
	}
	raw, ok := cm.Data[runbookChecklistPayloadKey]
	if !ok || strings.TrimSpace(raw) == "" {
		return investigator.RunbookChecklistRecord{}, false
	}
	var rec investigator.RunbookChecklistRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil || rec.ChecklistID == "" {
		return investigator.RunbookChecklistRecord{}, false
	}
	rec.Namespace = firstNonEmpty(rec.Namespace, cm.Namespace)
	rec.Project = firstNonEmpty(rec.Project, cm.Annotations[runbookChecklistProjectLabel], auth.DefaultProjectName)
	return rec, true
}

func runbookChecklistConfigMapName(appName, chkID string) string {
	const prefix = "paprika-runbook-"
	sum := sha256.Sum256([]byte(appName + "/" + chkID))
	suffix := "-" + hex.EncodeToString(sum[:5])
	slug := sanitizeK8sLabelValue(appName + "-" + chkID)
	slug = strings.ReplaceAll(slug, "_", "-")
	slug = strings.ReplaceAll(slug, ".", "-")
	maxSlug := 63 - len(prefix) - len(suffix)
	if len(slug) > maxSlug {
		slug = strings.TrimRight(slug[:maxSlug], "-")
	}
	return prefix + slug + suffix
}

func diagnosticFindingsToCandidateEvidence(
	resp *paprikav1.InvestigateResponse,
	ns, appName, revision string,
	now time.Time,
) []*paprikav1.RunbookStepEvidence {
	if resp == nil {
		return nil
	}
	out := make([]*paprikav1.RunbookStepEvidence, 0, len(resp.Findings))
	appURL := fmt.Sprintf("/dashboard/application/?namespace=%s&name=%s", ns, appName)
	for _, f := range resp.Findings {
		if f == nil {
			continue
		}
		if len(f.Evidence) == 0 {
			out = append(out, &paprikav1.RunbookStepEvidence{
				EvidenceId:       diagnosticEvidenceID(f.Id, "investigator", f.Title),
				Source:           "investigator:" + f.Id,
				Window:           "current",
				Revision:         revision,
				CapturedAtUnixMs: now.UnixMilli(),
				Summary:          firstNonEmpty(f.Title, f.Description),
				Detail:           f.Description,
				ResourceUrl:      appURL,
			})
			continue
		}
		for _, ev := range f.Evidence {
			out = append(out, &paprikav1.RunbookStepEvidence{
				EvidenceId:       diagnosticEvidenceID(f.Id, ev.Source, ev.Summary),
				Source:           firstNonEmpty(ev.Source, "investigator:"+f.Id),
				Window:           "current",
				Revision:         revision,
				CapturedAtUnixMs: now.UnixMilli(),
				Summary:          firstNonEmpty(ev.Summary, f.Title),
				Detail:           f.Description,
				ResourceUrl:      appURL,
			})
		}
	}
	return out
}

func diagnosticEvidenceID(findingID, source, summary string) string {
	sum := sha256.Sum256([]byte(findingID + "|" + source + "|" + summary))
	return "diag-" + hex.EncodeToString(sum[:6])
}

func timeFromUnixMs(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

// --- Proto conversions ---

func toProtoChecklistSummary(eval *investigator.EvaluatedRunbookChecklist) *paprikav1.RunbookChecklistSummary {
	return &paprikav1.RunbookChecklistSummary{
		Namespace:         eval.Record.Namespace,
		Application:       eval.Record.Application,
		Project:           eval.Record.Project,
		ChecklistId:       eval.Record.ChecklistID,
		Title:             eval.Record.Title,
		FindingId:         eval.Record.FindingID,
		Owner:             eval.Record.Owner,
		DefinitionVersion: eval.Record.DefinitionVersion,
		Revision:          eval.Record.Revision,
		Counts:            toProtoChecklistCounts(&eval.Counts),
		UpdatedAtUnixMs:   unixMsOrZero(eval.Record.UpdatedAt),
		UpdatedBy:         eval.Record.UpdatedBy,
	}
}

func toProtoChecklistDetail(eval *investigator.EvaluatedRunbookChecklist) *paprikav1.RunbookChecklistDetail {
	steps := make([]*paprikav1.RunbookChecklistStep, 0, len(eval.Steps))
	for i := range eval.Steps {
		steps = append(steps, toProtoChecklistStep(&eval.Steps[i]))
	}
	return &paprikav1.RunbookChecklistDetail{
		Namespace:         eval.Record.Namespace,
		Application:       eval.Record.Application,
		Project:           eval.Record.Project,
		ChecklistId:       eval.Record.ChecklistID,
		Title:             eval.Record.Title,
		FindingId:         eval.Record.FindingID,
		FindingTitle:      eval.Record.FindingTitle,
		Owner:             eval.Record.Owner,
		DefinitionVersion: eval.Record.DefinitionVersion,
		Revision:          eval.Record.Revision,
		LiveRevision:      eval.LiveRevision,
		Steps:             steps,
		Counts:            toProtoChecklistCounts(&eval.Counts),
		CreatedAtUnixMs:   unixMsOrZero(eval.Record.CreatedAt),
		UpdatedAtUnixMs:   unixMsOrZero(eval.Record.UpdatedAt),
		UpdatedBy:         eval.Record.UpdatedBy,
		ObservedAtUnixMs:  unixMsOrZero(eval.ObservedAt),
		ScopeNotice:       eval.ScopeNotice,
	}
}

func toProtoChecklistStep(es *investigator.EvaluatedChecklistStep) *paprikav1.RunbookChecklistStep {
	s := &es.Step
	evs := make([]*paprikav1.RunbookStepEvidence, 0, len(es.EvaluatedEvidence))
	for i := range es.EvaluatedEvidence {
		evs = append(evs, toProtoStepEvidence(&es.EvaluatedEvidence[i]))
	}
	return &paprikav1.RunbookChecklistStep{
		StepId:                   s.StepID,
		Order:                    s.Order,
		Title:                    s.Title,
		Instruction:              s.Instruction,
		Owner:                    s.Owner,
		RequiresApproval:         s.RequiresApproval,
		ApprovalResolved:         s.ApprovalResolved,
		ApprovalResolvedBy:       s.ApprovalResolvedBy,
		ApprovalResolvedAtUnixMs: unixMsOrZero(s.ApprovalResolvedAt),
		VerificationState:        toProtoStepVerification(s.VerificationState),
		VerificationTimeUnixMs:   unixMsOrZero(s.VerificationTime),
		VerificationActor:        s.VerificationActor,
		BlockedReason:            s.BlockedReason,
		ObservedCondition:        s.ObservedCondition,
		AttestationState:         toProtoStepAttestation(s.AttestationState),
		AttestedBy:               s.AttestedBy,
		AttestedAtUnixMs:         unixMsOrZero(s.AttestedAt),
		AttestationNote:          s.AttestationNote,
		ActionState:              toProtoStepAction(s.ActionState),
		ActionResourceUrl:        s.ActionResourceURL,
		ActionSummary:            s.ActionSummary,
		ResourceKind:             s.ResourceKind,
		ResourceName:             s.ResourceName,
		ResourceNamespace:        s.ResourceNamespace,
		Evidence:                 evs,
		HasStaleEvidence:         es.HasStaleEvidence,
		VerificationBlocked:      es.VerificationBlocked,
	}
}

func toProtoStepEvidence(ev *investigator.EvaluatedStepEvidence) *paprikav1.RunbookStepEvidence {
	a := &ev.Attached
	cohorts := make([]*paprikav1.RunbookCohortMetric, 0, len(a.CohortMetrics))
	for i := range a.CohortMetrics {
		c := a.CohortMetrics[i]
		cohorts = append(cohorts, &paprikav1.RunbookCohortMetric{
			Label:        c.Label,
			Failures:     c.Failures,
			Requests:     c.Requests,
			ErrorPercent: c.ErrorPercent,
		})
	}
	return &paprikav1.RunbookStepEvidence{
		EvidenceId:       a.EvidenceID,
		Source:           a.Source,
		Window:           a.Window,
		Revision:         a.Revision,
		CapturedAtUnixMs: unixMsOrZero(a.CapturedAt),
		AttachedBy:       a.AttachedBy,
		AttachedAtUnixMs: unixMsOrZero(a.AttachedAt),
		Summary:          a.Summary,
		Detail:           a.Detail,
		ResourceUrl:      a.ResourceURL,
		CohortMetrics:    cohorts,
		Stale:            ev.Stale,
		StaleReason:      ev.StaleReason,
	}
}

func toProtoChecklistCounts(c *investigator.ChecklistCounts) *paprikav1.RunbookChecklistCounts {
	return &paprikav1.RunbookChecklistCounts{
		Verified:      c.Verified,
		InProgress:    c.InProgress,
		Blocked:       c.Blocked,
		Pending:       c.Pending,
		Failed:        c.Failed,
		Attested:      c.Attested,
		StaleEvidence: c.StaleEvidence,
	}
}

var stepVerificationToProto = map[investigator.StepVerificationState]paprikav1.RunbookStepVerificationState{
	investigator.StepVerificationPending:    paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_PENDING,
	investigator.StepVerificationInProgress: paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_IN_PROGRESS,
	investigator.StepVerificationVerified:   paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_VERIFIED,
	investigator.StepVerificationBlocked:    paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_BLOCKED,
	investigator.StepVerificationFailed:     paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_FAILED,
}

func toProtoStepVerification(s investigator.StepVerificationState) paprikav1.RunbookStepVerificationState {
	if v, ok := stepVerificationToProto[s]; ok {
		return v
	}
	return paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_UNSPECIFIED
}

var protoToStepVerification = map[paprikav1.RunbookStepVerificationState]investigator.StepVerificationState{
	paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_PENDING:     investigator.StepVerificationPending,
	paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_IN_PROGRESS: investigator.StepVerificationInProgress,
	paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_VERIFIED:    investigator.StepVerificationVerified,
	paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_BLOCKED:     investigator.StepVerificationBlocked,
	paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_FAILED:      investigator.StepVerificationFailed,
}

func fromProtoStepVerification(s paprikav1.RunbookStepVerificationState) investigator.StepVerificationState {
	if v, ok := protoToStepVerification[s]; ok {
		return v
	}
	return investigator.StepVerificationPending
}

var stepAttestationToProto = map[investigator.StepAttestationState]paprikav1.RunbookStepAttestationState{
	investigator.StepAttestationNotAttested: paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_NOT_ATTESTED,
	investigator.StepAttestationAttested:    paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_ATTESTED,
	investigator.StepAttestationRejected:    paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_REJECTED,
}

func toProtoStepAttestation(s investigator.StepAttestationState) paprikav1.RunbookStepAttestationState {
	if v, ok := stepAttestationToProto[s]; ok {
		return v
	}
	return paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_UNSPECIFIED
}

var protoToStepAttestation = map[paprikav1.RunbookStepAttestationState]investigator.StepAttestationState{
	paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_NOT_ATTESTED: investigator.StepAttestationNotAttested,
	paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_ATTESTED:     investigator.StepAttestationAttested,
	paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_REJECTED:     investigator.StepAttestationRejected,
}

func fromProtoStepAttestation(s paprikav1.RunbookStepAttestationState) investigator.StepAttestationState {
	if v, ok := protoToStepAttestation[s]; ok {
		return v
	}
	return investigator.StepAttestationNotAttested
}

var stepActionToProto = map[investigator.StepActionState]paprikav1.RunbookStepActionState{
	investigator.StepActionNone:              paprikav1.RunbookStepActionState_RUNBOOK_STEP_ACTION_STATE_NONE,
	investigator.StepActionLinkedWorkflow:    paprikav1.RunbookStepActionState_RUNBOOK_STEP_ACTION_STATE_LINKED_WORKFLOW,
	investigator.StepActionExternalCompleted: paprikav1.RunbookStepActionState_RUNBOOK_STEP_ACTION_STATE_EXTERNAL_COMPLETED,
}

func toProtoStepAction(s investigator.StepActionState) paprikav1.RunbookStepActionState {
	if v, ok := stepActionToProto[s]; ok {
		return v
	}
	return paprikav1.RunbookStepActionState_RUNBOOK_STEP_ACTION_STATE_UNSPECIFIED
}

var protoToStepAction = map[paprikav1.RunbookStepActionState]investigator.StepActionState{
	paprikav1.RunbookStepActionState_RUNBOOK_STEP_ACTION_STATE_NONE:               investigator.StepActionNone,
	paprikav1.RunbookStepActionState_RUNBOOK_STEP_ACTION_STATE_LINKED_WORKFLOW:    investigator.StepActionLinkedWorkflow,
	paprikav1.RunbookStepActionState_RUNBOOK_STEP_ACTION_STATE_EXTERNAL_COMPLETED: investigator.StepActionExternalCompleted,
}

func fromProtoStepAction(s paprikav1.RunbookStepActionState) investigator.StepActionState {
	if v, ok := protoToStepAction[s]; ok {
		return v
	}
	return investigator.StepActionNone
}
