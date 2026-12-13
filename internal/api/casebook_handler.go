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

	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/investigator"
)

const (
	casebookKindLabel    = "paprika.io/kind"
	casebookKindValue    = "investigation-casebook"
	casebookAppLabel     = "app.paprika.io/name"
	casebookProjectLabel = "paprika.io/project"
	casebookIDAnnotation = "paprika.io/casebook-id"
	casebookPayloadKey   = "casebook.json"
)

// ListInvestigationCasebooks lists durable saved investigation casebooks scoped by
// namespace, application, and project. Each entry is authorized individually under
// the caller's own permissions.
func (s *PaprikaServer) ListInvestigationCasebooks(
	ctx context.Context,
	req *connect.Request[paprikav1.ListInvestigationCasebooksRequest],
) (*connect.Response[paprikav1.ListInvestigationCasebooksResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if s.client == nil {
		return connect.NewResponse(&paprikav1.ListInvestigationCasebooksResponse{
			ImmutabilityNotice:    investigator.CasebookImmutabilityNotice,
			SharingBoundaryNotice: investigator.CasebookSharingBoundaryNotice,
		}), nil
	}

	ns := strings.TrimSpace(req.Msg.GetNamespace())
	appName := strings.TrimSpace(req.Msg.GetApplication())
	projectFilter := strings.TrimSpace(req.Msg.GetProject())

	labels := client.MatchingLabels{casebookKindLabel: casebookKindValue}
	if appName != "" {
		labels[casebookAppLabel] = appName
	}
	opts := []client.ListOption{labels}
	if ns != "" {
		opts = append(opts, client.InNamespace(ns))
	}

	var cms corev1.ConfigMapList
	if err := s.client.List(ctx, &cms, opts...); err != nil {
		return nil, fmt.Errorf("listing investigation casebooks: %w", err)
	}

	summaries := s.collectAuthorizedCasebookSummaries(ctx, cms.Items, appName, projectFilter)
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].GetCapturedAtUnixMs() != summaries[j].GetCapturedAtUnixMs() {
			return summaries[i].GetCapturedAtUnixMs() > summaries[j].GetCapturedAtUnixMs()
		}
		return summaries[i].GetCaseId() < summaries[j].GetCaseId()
	})

	return connect.NewResponse(&paprikav1.ListInvestigationCasebooksResponse{
		Casebooks:             summaries,
		ImmutabilityNotice:    investigator.CasebookImmutabilityNotice,
		SharingBoundaryNotice: investigator.CasebookSharingBoundaryNotice,
	}), nil
}

// GetInvestigationCasebook reopens one saved casebook verbatim without refreshing
// its immutable captured evidence or hiding missing signals.
func (s *PaprikaServer) GetInvestigationCasebook(
	ctx context.Context,
	req *connect.Request[paprikav1.GetInvestigationCasebookRequest],
) (*connect.Response[paprikav1.GetInvestigationCasebookResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.GetNamespace())
	appName := strings.TrimSpace(req.Msg.GetApplication())
	caseID := strings.TrimSpace(req.Msg.GetCaseId())
	if ns == "" || appName == "" || caseID == "" {
		return nil, fleetInvalidArgument("namespace, application, and case_id are required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}

	rec, _, err := s.getCasebookConfigMap(ctx, ns, appName, caseID)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourceApplications); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}

	return connect.NewResponse(&paprikav1.GetInvestigationCasebookResponse{
		Casebook: toProtoCasebookDetail(rec),
	}), nil
}

// CreateInvestigationCasebook saves a new durable immutable evidence snapshot paired
// with separate editable notes. Missing sources (for example unavailable logs) stay
// explicitly uncaptured rather than becoming zero.
func (s *PaprikaServer) CreateInvestigationCasebook(
	ctx context.Context,
	req *connect.Request[paprikav1.CreateInvestigationCasebookRequest],
) (*connect.Response[paprikav1.CreateInvestigationCasebookResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}

	msg := req.Msg
	ns := strings.TrimSpace(msg.GetNamespace())
	appName := strings.TrimSpace(msg.GetApplication())
	if ns == "" || appName == "" {
		return nil, fleetInvalidArgument("namespace and application are required")
	}

	liveApp, project, err := s.authorizeChecklistAppWrite(ctx, ns, appName, strings.TrimSpace(msg.GetProject()))
	if err != nil {
		return nil, err
	}

	now := s.now().UTC()
	winStart, winEnd := resolveCasebookWindow(msg.GetWindowStartUnixMs(), msg.GetWindowEndExclusiveUnixMs(), now)
	items := fromProtoCasebookItems(msg.GetItems())
	manifest := fromProtoCasebookManifest(msg.GetManifest())

	// If caller did not pass explicit evidence items, capture existing live Investigator
	// findings under the caller's own permissions without inventing unavailable logs.
	if len(items) == 0 {
		items, manifest = s.captureLiveInvestigatorEvidence(ctx, ns, appName, liveApp, winStart, winEnd, now, &manifest)
	}

	rec, err := investigator.BuildCasebookRecord(&investigator.CasebookBuildInput{
		Namespace:          ns,
		Application:        appName,
		Project:            project,
		Title:              msg.GetTitle(),
		Narrative:          msg.GetNarrative(),
		Actor:              principalActorFromContext(ctx),
		CapturedAt:         now,
		WindowStart:        winStart,
		WindowEndExclusive: winEnd,
		Manifest:           manifest,
		Items:              items,
		Notes:              fromProtoCasebookNotes(msg.GetNotes()),
		SchematicNodes:     msg.GetSchematicNodes(),
		SelectedEvidenceID: msg.GetSelectedEvidenceId(),
	})
	if err != nil {
		return nil, fleetInvalidArgument("%v", err)
	}

	if err := s.persistCasebookConfigMap(ctx, rec, nil); err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.CreateInvestigationCasebookResponse{
		Casebook: toProtoCasebookDetail(rec),
	}), nil
}

// SaveInvestigationCasebookNotes updates only mutable narrative, selection, and notes
// under optimistic concurrency (expected_revision). Immutable captured evidence is
// preserved verbatim from storage and verified before writing.
func (s *PaprikaServer) SaveInvestigationCasebookNotes(
	ctx context.Context,
	req *connect.Request[paprikav1.SaveInvestigationCasebookNotesRequest],
) (*connect.Response[paprikav1.SaveInvestigationCasebookNotesResponse], error) {
	msg, ns, appName, caseID, err := validateSaveCasebookTarget(s.client, req)
	if err != nil {
		return nil, err
	}

	existing, existingCM, err := s.loadAuthorizedCasebook(ctx, ns, appName, caseID, auth.ActionWrite)
	if err != nil {
		return nil, err
	}
	if msg.GetExpectedRevision() != existing.Revision {
		return nil, connect.NewError(
			connect.CodeFailedPrecondition,
			fmt.Errorf("stale casebook revision: expected %d, live is %d; reload before saving", msg.GetExpectedRevision(), existing.Revision),
		)
	}

	updated, err := investigator.ApplyCasebookNotesUpdate(existing, &investigator.CasebookNotesUpdate{
		Title:              msg.GetTitle(),
		Narrative:          msg.GetNarrative(),
		SelectedEvidenceID: msg.GetSelectedEvidenceId(),
		Notes:              fromProtoCasebookNotes(msg.GetNotes()),
		Actor:              principalActorFromContext(ctx),
		Now:                s.now().UTC(),
	})
	if err != nil {
		return nil, mapCasebookUpdateErr(err)
	}
	if immErr := investigator.VerifyCaptureImmutability(existing, updated); immErr != nil {
		return nil, connect.NewError(connect.CodeInternal, immErr)
	}

	if err := s.persistCasebookConfigMap(ctx, updated, existingCM); err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.SaveInvestigationCasebookNotesResponse{
		Casebook: toProtoCasebookDetail(updated),
	}), nil
}

func validateSaveCasebookTarget(
	c client.Client,
	req *connect.Request[paprikav1.SaveInvestigationCasebookNotesRequest],
) (msg *paprikav1.SaveInvestigationCasebookNotesRequest, ns, appName, caseID string, err error) {
	if req == nil || req.Msg == nil {
		return nil, "", "", "", fleetInvalidArgument("request is required")
	}
	if c == nil {
		return nil, "", "", "", connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	msg = req.Msg
	ns = strings.TrimSpace(msg.GetNamespace())
	appName = strings.TrimSpace(msg.GetApplication())
	caseID = strings.TrimSpace(msg.GetCaseId())
	if ns == "" || appName == "" || caseID == "" {
		return nil, "", "", "", fleetInvalidArgument("namespace, application, and case_id are required")
	}
	return msg, ns, appName, caseID, nil
}

func (s *PaprikaServer) loadAuthorizedCasebook(
	ctx context.Context,
	ns, appName, caseID string,
	action auth.Action,
) (*investigator.CasebookRecord, *corev1.ConfigMap, error) {
	rec, cm, err := s.getCasebookConfigMap(ctx, ns, appName, caseID)
	if err != nil {
		return nil, nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, action, auth.ResourceApplications); authErr != nil {
		return nil, nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}
	return rec, cm, nil
}

func mapCasebookUpdateErr(err error) error {
	if errors.Is(err, investigator.ErrCasebookImmutableCapture) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return fleetInvalidArgument("%v", err)
}

// CompareCasebookWithCurrent runs a separate, read-only live observation under the
// caller's own permissions without overwriting or refreshing the saved capture.
func (s *PaprikaServer) CompareCasebookWithCurrent(
	ctx context.Context,
	req *connect.Request[paprikav1.CompareCasebookWithCurrentRequest],
) (*connect.Response[paprikav1.CompareCasebookWithCurrentResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}

	msg := req.Msg
	ns, appName, caseID := strings.TrimSpace(msg.GetNamespace()), strings.TrimSpace(msg.GetApplication()), strings.TrimSpace(msg.GetCaseId())
	if ns == "" || appName == "" || caseID == "" {
		return nil, fleetInvalidArgument("namespace, application, and case_id are required")
	}

	rec, _, err := s.loadAuthorizedCasebook(ctx, ns, appName, caseID, auth.ActionRead)
	if err != nil {
		return nil, err
	}

	liveSummary, liveFindings := s.runLiveCasebookComparison(ctx, ns, appName, msg)
	return connect.NewResponse(&paprikav1.CompareCasebookWithCurrentResponse{
		CaseId:                rec.CaseID,
		CaptureId:             rec.Capture.CaptureID,
		SavedRevision:         firstEvidenceRevision(rec.Capture.Items),
		LiveRevision:          s.liveApplicationRevision(ctx, ns, appName),
		SavedCapturedAtUnixMs: rec.Capture.CapturedAt.UnixMilli(),
		LiveObservedAtUnixMs:  s.now().UTC().UnixMilli(),
		LiveSummary:           liveSummary,
		LiveFindings:          liveFindings,
		CurrentLogsState:      paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_NOT_CAPTURED,
		CurrentLogsReason:     "Live log stream not attached for this comparison; open Resource Logs under your own permissions.",
		SavedCaptureUnchanged: true,
		ComparisonNotice:      investigator.CasebookComparisonNotice,
		SharingBoundaryNotice: investigator.CasebookSharingBoundaryNotice,
	}), nil
}

func firstEvidenceRevision(items []investigator.CasebookEvidenceItem) string {
	if len(items) == 0 {
		return ""
	}
	return items[0].Revision
}

func (s *PaprikaServer) liveApplicationRevision(ctx context.Context, ns, appName string) string {
	liveApp := s.loadOptionalLiveApplication(ctx, ns, appName)
	if liveApp == nil {
		return ""
	}
	return firstNonEmpty(liveApp.Status.SourceRevision, liveApp.Status.Revision, liveApp.Spec.Source.Revision)
}

func (s *PaprikaServer) runLiveCasebookComparison(
	ctx context.Context,
	ns, appName string,
	msg *paprikav1.CompareCasebookWithCurrentRequest,
) (summary string, findings []*paprikav1.InvestigationFinding) {
	invRes, err := s.Investigate(ctx, connect.NewRequest(&paprikav1.InvestigateRequest{
		ApplicationNamespace: ns,
		ApplicationName:      appName,
		ResourceKind:         strings.TrimSpace(msg.GetResourceKind()),
		ResourceName:         strings.TrimSpace(msg.GetResourceName()),
		ResourceNamespace:    firstNonEmpty(strings.TrimSpace(msg.GetResourceNamespace()), ns),
	}))
	if err != nil {
		return "Current live investigation unavailable under caller permissions or target state; saved capture remains intact.", nil
	}
	return firstNonEmpty(invRes.Msg.GetSummary(), "Current live check completed."), invRes.Msg.GetFindings()
}

func (s *PaprikaServer) captureLiveInvestigatorEvidence(
	ctx context.Context,
	ns, appName string,
	liveApp client.Object,
	winStart, winEnd, now time.Time,
	baseManifest *investigator.CasebookSignalManifest,
) ([]investigator.CasebookEvidenceItem, investigator.CasebookSignalManifest) {
	m := *baseManifest
	rev := ""
	if liveApp != nil {
		rev = s.liveApplicationRevision(ctx, ns, appName)
	}
	items := s.collectInvestigatorFindingItems(ctx, ns, appName, rev, winStart, winEnd, now)
	applyDefaultUncapturedSignals(&m)
	return items, m
}

func (s *PaprikaServer) collectInvestigatorFindingItems(
	ctx context.Context,
	ns, appName, rev string,
	winStart, winEnd, now time.Time,
) []investigator.CasebookEvidenceItem {
	invRes, err := s.Investigate(ctx, connect.NewRequest(&paprikav1.InvestigateRequest{
		ApplicationNamespace: ns,
		ApplicationName:      appName,
	}))
	if err != nil || invRes == nil || invRes.Msg == nil {
		return nil
	}
	findings := invRes.Msg.GetFindings()
	items := make([]investigator.CasebookEvidenceItem, 0, len(findings))
	for idx, f := range findings {
		items = append(items, investigator.CasebookEvidenceItem{
			EvidenceID:          fmt.Sprintf("ev-finding-%d", idx+1),
			Kind:                investigator.CasebookEvidenceFinding,
			SourceQueryIdentity: "investigator." + firstNonEmpty(f.GetId(), "finding"),
			Provider:            "paprika-investigator",
			WindowStart:         winStart,
			WindowEndExclusive:  winEnd,
			CapturedAt:          now,
			ArrivedAt:           now,
			Units:               "—",
			Revision:            rev,
			Summary:             firstNonEmpty(f.GetTitle(), f.GetDescription(), "Observed finding"),
			Detail:              f.GetDescription(),
			ObservationCount:    1,
		})
	}
	return items
}

func applyDefaultUncapturedSignals(m *investigator.CasebookSignalManifest) {
	if m.LogsState == "" {
		m.LogsState = investigator.CasebookSignalNotCaptured
		if m.LogsReason == "" {
			m.LogsReason = "Source unavailable"
		}
	}
	if m.TracesState == "" {
		m.TracesState = investigator.CasebookSignalNotCaptured
		if m.TracesReason == "" {
			m.TracesReason = "No trace source captured"
		}
	}
}

func (s *PaprikaServer) collectAuthorizedCasebookSummaries(
	ctx context.Context,
	items []corev1.ConfigMap,
	appFilter, projectFilter string,
) []*paprikav1.CasebookSummary {
	out := make([]*paprikav1.CasebookSummary, 0, len(items))
	for i := range items {
		raw, ok := items[i].Data[casebookPayloadKey]
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		rec, err := investigator.DecodeCasebookRecord([]byte(raw))
		if err != nil {
			continue
		}
		if appFilter != "" && rec.Application != appFilter {
			continue
		}
		if projectFilter != "" && rec.Project != projectFilter {
			continue
		}
		if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourceApplications); authErr != nil {
			continue
		}
		out = append(out, toProtoCasebookSummary(rec))
	}
	return out
}

func (s *PaprikaServer) getCasebookConfigMap(
	ctx context.Context,
	namespace, appName, caseID string,
) (*investigator.CasebookRecord, *corev1.ConfigMap, error) {
	var cm corev1.ConfigMap
	cmName := casebookConfigMapName(appName, caseID)
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: cmName}, &cm); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("casebook %q not found", caseID))
		}
		return nil, nil, fmt.Errorf("get casebook configmap: %w", err)
	}
	raw, ok := cm.Data[casebookPayloadKey]
	if !ok {
		return nil, nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("casebook %q payload missing", caseID))
	}
	rec, err := investigator.DecodeCasebookRecord([]byte(raw))
	if err != nil {
		return nil, nil, connect.NewError(connect.CodeInternal, fmt.Errorf("decode casebook %q: %w", caseID, err))
	}
	return rec, &cm, nil
}

func (s *PaprikaServer) persistCasebookConfigMap(
	ctx context.Context,
	rec *investigator.CasebookRecord,
	existing *corev1.ConfigMap,
) error {
	payload, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal casebook: %w", err)
	}
	if existing != nil {
		cp := existing.DeepCopy()
		if cp.Data == nil {
			cp.Data = make(map[string]string, 1)
		}
		cp.Data[casebookPayloadKey] = string(payload)
		if err := s.client.Update(ctx, cp); err != nil {
			if apierrors.IsConflict(err) {
				return connect.NewError(connect.CodeFailedPrecondition, errors.New("casebook modified concurrently; reload and retry"))
			}
			return fmt.Errorf("update casebook configmap: %w", err)
		}
		return nil
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      casebookConfigMapName(rec.Application, rec.CaseID),
			Namespace: rec.Namespace,
			Labels: map[string]string{
				casebookKindLabel:    casebookKindValue,
				casebookAppLabel:     rec.Application,
				casebookProjectLabel: rec.Project,
			},
			Annotations: map[string]string{
				casebookIDAnnotation: rec.CaseID,
			},
		},
		Data: map[string]string{
			casebookPayloadKey: string(payload),
		},
	}
	if err := s.client.Create(ctx, cm); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("casebook %q already exists", rec.CaseID))
		}
		return fmt.Errorf("create casebook configmap: %w", err)
	}
	return nil
}

func casebookConfigMapName(appName, caseID string) string {
	sum := sha256.Sum256([]byte(appName + "/" + caseID))
	return "paprika-casebook-" + hex.EncodeToString(sum[:8])
}

func resolveCasebookWindow(startMs, endMs int64, now time.Time) (winStart, winEnd time.Time) {
	winEnd = now
	if endMs > 0 {
		winEnd = time.UnixMilli(endMs).UTC()
	}
	winStart = winEnd.Add(-12 * time.Minute)
	if startMs > 0 {
		candidate := time.UnixMilli(startMs).UTC()
		if candidate.Before(winEnd) {
			winStart = candidate
		}
	}
	return winStart, winEnd
}

func toProtoCasebookSummary(rec *investigator.CasebookRecord) *paprikav1.CasebookSummary {
	return &paprikav1.CasebookSummary{
		Namespace:                rec.Namespace,
		Application:              rec.Application,
		Project:                  rec.Project,
		CaseId:                   rec.CaseID,
		Title:                    rec.Title,
		Revision:                 rec.Revision,
		CaptureState:             toProtoCasebookCaptureState(rec.Capture.CaptureState),
		StatusLabel:              rec.Capture.StatusLabel,
		CapturedAtUnixMs:         unixMsOrZero(rec.Capture.CapturedAt),
		WindowStartUnixMs:        unixMsOrZero(rec.Capture.WindowStart),
		WindowEndExclusiveUnixMs: unixMsOrZero(rec.Capture.WindowEndExclusive),
		EvidenceCount:            safeInt32API(len(rec.Capture.Items)),
		NoteCount:                safeInt32API(len(rec.Notes)),
		SchemaIncompatible:       rec.SchemaIncompatible,
	}
}

func toProtoCasebookDetail(rec *investigator.CasebookRecord) *paprikav1.CasebookDetail {
	return &paprikav1.CasebookDetail{
		SchemaVersion:         rec.SchemaVersion,
		Namespace:             rec.Namespace,
		Application:           rec.Application,
		Project:               rec.Project,
		CaseId:                rec.CaseID,
		Title:                 rec.Title,
		Narrative:             rec.Narrative,
		SelectedEvidenceId:    rec.SelectedEvidenceID,
		Revision:              rec.Revision,
		Capture:               toProtoCasebookSnapshot(&rec.Capture),
		Notes:                 toProtoCasebookNotes(rec.Notes),
		CreatedAtUnixMs:       unixMsOrZero(rec.CreatedAt),
		UpdatedAtUnixMs:       unixMsOrZero(rec.UpdatedAt),
		UpdatedBy:             rec.UpdatedBy,
		SchemaIncompatible:    rec.SchemaIncompatible,
		SchemaNotice:          rec.SchemaNotice,
		ImmutabilityNotice:    investigator.CasebookImmutabilityNotice,
		SharingBoundaryNotice: investigator.CasebookSharingBoundaryNotice,
	}
}

func toProtoCasebookSnapshot(snap *investigator.CasebookCaptureSnapshot) *paprikav1.CasebookCaptureSnapshot {
	items := make([]*paprikav1.CasebookEvidenceItem, 0, len(snap.Items))
	for i := range snap.Items {
		items = append(items, toProtoCasebookItem(&snap.Items[i]))
	}
	return &paprikav1.CasebookCaptureSnapshot{
		CaptureId:                snap.CaptureID,
		SchemaVersion:            snap.SchemaVersion,
		CapturedAtUnixMs:         unixMsOrZero(snap.CapturedAt),
		CapturedBy:               snap.CapturedBy,
		WindowStartUnixMs:        unixMsOrZero(snap.WindowStart),
		WindowEndExclusiveUnixMs: unixMsOrZero(snap.WindowEndExclusive),
		CaptureState:             toProtoCasebookCaptureState(snap.CaptureState),
		StatusLabel:              snap.StatusLabel,
		Manifest:                 toProtoCasebookManifest(&snap.Manifest),
		Truncated:                snap.Truncated,
		TruncationNotice:         snap.TruncationNotice,
		RedactionNotice:          snap.RedactionNotice,
		RetentionPolicy:          snap.RetentionPolicy,
		SchematicNodes:           snap.SchematicNodes,
		Items:                    items,
		ContentDigest:            snap.ContentDigest,
	}
}

func toProtoCasebookManifest(m *investigator.CasebookSignalManifest) *paprikav1.CasebookSignalManifest {
	return &paprikav1.CasebookSignalManifest{
		MetricObservations: m.MetricObservations,
		MetricTimestamps:   m.MetricTimestamps,
		MetricSeries:       m.MetricSeries,
		MetricCohorts:      m.MetricCohorts,
		MetricsState:       toProtoCasebookSignalState(m.MetricsState),
		MetricsReason:      m.MetricsReason,
		TraceCount:         m.TraceCount,
		TracesState:        toProtoCasebookSignalState(m.TracesState),
		TracesReason:       m.TracesReason,
		LogCount:           m.LogCount,
		LogsState:          toProtoCasebookSignalState(m.LogsState),
		LogsReason:         m.LogsReason,
		FindingCount:       m.FindingCount,
	}
}

func toProtoCasebookItem(it *investigator.CasebookEvidenceItem) *paprikav1.CasebookEvidenceItem {
	pts := make([]*paprikav1.CasebookObservationPoint, 0, len(it.Points))
	for i := range it.Points {
		p := &it.Points[i]
		pts = append(pts, &paprikav1.CasebookObservationPoint{
			OccurredAtUnixMs:          unixMsOrZero(p.OccurredAt),
			CollectorObservedAtUnixMs: unixMsOrZero(p.CollectorObservedAt),
			PaprikaReceivedAtUnixMs:   unixMsOrZero(p.PaprikaReceivedAt),
			Series:                    p.Series,
			Cohort:                    p.Cohort,
			Value:                     p.Value,
			HasValue:                  p.HasValue,
			Label:                     p.Label,
		})
	}
	return &paprikav1.CasebookEvidenceItem{
		EvidenceId:               it.EvidenceID,
		Kind:                     toProtoCasebookEvidenceKind(it.Kind),
		SourceQueryIdentity:      it.SourceQueryIdentity,
		Provider:                 it.Provider,
		DocumentRef:              it.DocumentRef,
		WindowStartUnixMs:        unixMsOrZero(it.WindowStart),
		WindowEndExclusiveUnixMs: unixMsOrZero(it.WindowEndExclusive),
		CapturedAtUnixMs:         unixMsOrZero(it.CapturedAt),
		ArrivedAtUnixMs:          unixMsOrZero(it.ArrivedAt),
		SelectedTimeUnixMs:       unixMsOrZero(it.SelectedTime),
		Units:                    it.Units,
		Revision:                 it.Revision,
		Summary:                  it.Summary,
		Detail:                   it.Detail,
		ObservationCount:         it.ObservationCount,
		TimestampCount:           it.TimestampCount,
		SeriesCount:              it.SeriesCount,
		CohortCount:              it.CohortCount,
		Truncated:                it.Truncated,
		UnavailableReason:        it.UnavailableReason,
		Points:                   pts,
	}
}

func toProtoCasebookNotes(notes []investigator.CasebookNote) []*paprikav1.CasebookNote {
	out := make([]*paprikav1.CasebookNote, 0, len(notes))
	for i := range notes {
		n := &notes[i]
		out = append(out, &paprikav1.CasebookNote{
			NoteId:           n.NoteID,
			Kind:             toProtoCasebookNoteKind(n.Kind),
			Body:             n.Body,
			Author:           n.Author,
			LinkedEvidenceId: n.LinkedEvidenceID,
			CreatedAtUnixMs:  unixMsOrZero(n.CreatedAt),
			UpdatedAtUnixMs:  unixMsOrZero(n.UpdatedAt),
		})
	}
	return out
}

func fromProtoCasebookManifest(m *paprikav1.CasebookSignalManifest) investigator.CasebookSignalManifest {
	if m == nil {
		return investigator.CasebookSignalManifest{}
	}
	return investigator.CasebookSignalManifest{
		MetricObservations: m.GetMetricObservations(),
		MetricTimestamps:   m.GetMetricTimestamps(),
		MetricSeries:       m.GetMetricSeries(),
		MetricCohorts:      m.GetMetricCohorts(),
		MetricsState:       fromProtoCasebookSignalState(m.GetMetricsState()),
		MetricsReason:      m.GetMetricsReason(),
		TraceCount:         m.GetTraceCount(),
		TracesState:        fromProtoCasebookSignalState(m.GetTracesState()),
		TracesReason:       m.GetTracesReason(),
		LogCount:           m.GetLogCount(),
		LogsState:          fromProtoCasebookSignalState(m.GetLogsState()),
		LogsReason:         m.GetLogsReason(),
		FindingCount:       m.GetFindingCount(),
	}
}

func fromProtoCasebookItems(in []*paprikav1.CasebookEvidenceItem) []investigator.CasebookEvidenceItem {
	if len(in) == 0 {
		return nil
	}
	out := make([]investigator.CasebookEvidenceItem, 0, len(in))
	for _, it := range in {
		if it == nil {
			continue
		}
		pts := make([]investigator.CasebookObservationPoint, 0, len(it.GetPoints()))
		for _, p := range it.GetPoints() {
			if p == nil {
				continue
			}
			pts = append(pts, investigator.CasebookObservationPoint{
				OccurredAt:          timeFromUnixMs(p.GetOccurredAtUnixMs()),
				CollectorObservedAt: timeFromUnixMs(p.GetCollectorObservedAtUnixMs()),
				PaprikaReceivedAt:   timeFromUnixMs(p.GetPaprikaReceivedAtUnixMs()),
				Series:              p.GetSeries(),
				Cohort:              p.GetCohort(),
				Value:               p.GetValue(),
				HasValue:            p.GetHasValue(),
				Label:               p.GetLabel(),
			})
		}
		out = append(out, investigator.CasebookEvidenceItem{
			EvidenceID:          it.GetEvidenceId(),
			Kind:                fromProtoCasebookEvidenceKind(it.GetKind()),
			SourceQueryIdentity: it.GetSourceQueryIdentity(),
			Provider:            it.GetProvider(),
			DocumentRef:         it.GetDocumentRef(),
			WindowStart:         timeFromUnixMs(it.GetWindowStartUnixMs()),
			WindowEndExclusive:  timeFromUnixMs(it.GetWindowEndExclusiveUnixMs()),
			CapturedAt:          timeFromUnixMs(it.GetCapturedAtUnixMs()),
			ArrivedAt:           timeFromUnixMs(it.GetArrivedAtUnixMs()),
			SelectedTime:        timeFromUnixMs(it.GetSelectedTimeUnixMs()),
			Units:               it.GetUnits(),
			Revision:            it.GetRevision(),
			Summary:             it.GetSummary(),
			Detail:              it.GetDetail(),
			ObservationCount:    it.GetObservationCount(),
			TimestampCount:      it.GetTimestampCount(),
			SeriesCount:         it.GetSeriesCount(),
			CohortCount:         it.GetCohortCount(),
			Truncated:           it.GetTruncated(),
			UnavailableReason:   it.GetUnavailableReason(),
			Points:              pts,
		})
	}
	return out
}

func fromProtoCasebookNotes(in []*paprikav1.CasebookNote) []investigator.CasebookNote {
	out := make([]investigator.CasebookNote, 0, len(in))
	for _, n := range in {
		if n == nil {
			continue
		}
		out = append(out, investigator.CasebookNote{
			NoteID:           n.GetNoteId(),
			Kind:             fromProtoCasebookNoteKind(n.GetKind()),
			Body:             n.GetBody(),
			Author:           n.GetAuthor(),
			LinkedEvidenceID: n.GetLinkedEvidenceId(),
			CreatedAt:        timeFromUnixMs(n.GetCreatedAtUnixMs()),
			UpdatedAt:        timeFromUnixMs(n.GetUpdatedAtUnixMs()),
		})
	}
	return out
}

func toProtoCasebookCaptureState(s investigator.CasebookCaptureState) paprikav1.CasebookCaptureState {
	switch s {
	case investigator.CasebookCaptureComplete:
		return paprikav1.CasebookCaptureState_CASEBOOK_CAPTURE_STATE_COMPLETE
	case investigator.CasebookCapturePartial:
		return paprikav1.CasebookCaptureState_CASEBOOK_CAPTURE_STATE_PARTIAL
	case investigator.CasebookCaptureDegraded:
		return paprikav1.CasebookCaptureState_CASEBOOK_CAPTURE_STATE_DEGRADED
	case investigator.CasebookCaptureIncompatible:
		return paprikav1.CasebookCaptureState_CASEBOOK_CAPTURE_STATE_INCOMPATIBLE
	default:
		return paprikav1.CasebookCaptureState_CASEBOOK_CAPTURE_STATE_UNSPECIFIED
	}
}

func toProtoCasebookSignalState(s investigator.CasebookSignalState) paprikav1.CasebookSignalState {
	switch s {
	case investigator.CasebookSignalCaptured:
		return paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_CAPTURED
	case investigator.CasebookSignalNotCaptured:
		return paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_NOT_CAPTURED
	case investigator.CasebookSignalUnavailable:
		return paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_UNAVAILABLE
	case investigator.CasebookSignalTruncated:
		return paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_TRUNCATED
	default:
		return paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_UNSPECIFIED
	}
}

func fromProtoCasebookSignalState(s paprikav1.CasebookSignalState) investigator.CasebookSignalState {
	switch s {
	case paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_CAPTURED:
		return investigator.CasebookSignalCaptured
	case paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_NOT_CAPTURED:
		return investigator.CasebookSignalNotCaptured
	case paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_UNAVAILABLE:
		return investigator.CasebookSignalUnavailable
	case paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_TRUNCATED:
		return investigator.CasebookSignalTruncated
	case paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_UNSPECIFIED:
		return ""
	default:
		return ""
	}
}

func toProtoCasebookEvidenceKind(k investigator.CasebookEvidenceKind) paprikav1.CasebookEvidenceKind {
	switch k {
	case investigator.CasebookEvidenceMetric:
		return paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_METRIC_OBSERVATION
	case investigator.CasebookEvidenceTrace:
		return paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_TRACE
	case investigator.CasebookEvidenceLog:
		return paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_LOG
	case investigator.CasebookEvidenceFinding:
		return paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_FINDING
	case investigator.CasebookEvidenceEvent:
		return paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_EVENT
	default:
		return paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_UNSPECIFIED
	}
}

func fromProtoCasebookEvidenceKind(k paprikav1.CasebookEvidenceKind) investigator.CasebookEvidenceKind {
	switch k {
	case paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_METRIC_OBSERVATION:
		return investigator.CasebookEvidenceMetric
	case paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_TRACE:
		return investigator.CasebookEvidenceTrace
	case paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_LOG:
		return investigator.CasebookEvidenceLog
	case paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_FINDING:
		return investigator.CasebookEvidenceFinding
	case paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_EVENT:
		return investigator.CasebookEvidenceEvent
	case paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_UNSPECIFIED:
		return investigator.CasebookEvidenceFinding
	default:
		return investigator.CasebookEvidenceFinding
	}
}

func toProtoCasebookNoteKind(k investigator.CasebookNoteKind) paprikav1.CasebookNoteKind {
	switch k {
	case investigator.CasebookNoteObservation:
		return paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_OBSERVATION
	case investigator.CasebookNoteCandidateExplanation:
		return paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_CANDIDATE_EXPLANATION
	case investigator.CasebookNoteNextAction:
		return paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_NEXT_ACTION
	default:
		return paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_UNSPECIFIED
	}
}

func fromProtoCasebookNoteKind(k paprikav1.CasebookNoteKind) investigator.CasebookNoteKind {
	switch k {
	case paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_OBSERVATION:
		return investigator.CasebookNoteObservation
	case paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_CANDIDATE_EXPLANATION:
		return investigator.CasebookNoteCandidateExplanation
	case paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_NEXT_ACTION:
		return investigator.CasebookNoteNextAction
	case paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_UNSPECIFIED:
		return ""
	default:
		return ""
	}
}

func safeInt32API(n int) int32 {
	if n < 0 {
		return 0
	}
	if n > 1<<30 {
		return 1 << 30
	}
	return int32(n)
}
