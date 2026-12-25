package apiserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/journal"
)

const (
	executionJournalProviderName        = "execution-journal"
	executionJournalNotConfiguredReason = "durable deployment execution journal recorder is not configured"
)

func (s *PaprikaServer) executionJournalDataSourceStatus(
	class paprikav1.DataClass,
	unavailableReason string,
) *paprikav1.DataSourceStatus {
	if s.executionJournal == nil {
		return &paprikav1.DataSourceStatus{
			DataClass:         class,
			State:             paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
			UnavailableReason: unavailableReason,
		}
	}
	_, limit, latest, _ := s.executionJournal.Stats()
	observed := latest.UnixMilli()
	if observed == 0 {
		observed = s.now().UTC().UnixMilli()
	}
	return &paprikav1.DataSourceStatus{
		DataClass:        class,
		State:            paprikav1.DataState_DATA_STATE_OK,
		Provider:         executionJournalProviderName,
		ObservedAtUnixMs: observed,
		RetentionLimit:   safeUint32(limit),
	}
}

// GetDeploymentExecutionJournal serves a paged, authorized, read-only causal
// execution journal for an Application (optionally narrowed to a Release),
// preserving recorded terminal facts, completeness ranges, recorder gaps, and
// honest retention state for linked execution resources.
func (s *PaprikaServer) GetDeploymentExecutionJournal(
	ctx context.Context,
	req *connect.Request[paprikav1.GetDeploymentExecutionJournalRequest],
) (*connect.Response[paprikav1.GetDeploymentExecutionJournalResponse], error) {
	parsed, err := parseExecutionJournalRequest(req)
	if err != nil {
		return nil, err
	}

	app, err := s.authorizeJournalApplicationRead(ctx, parsed.namespace, parsed.name)
	if err != nil {
		return nil, err
	}

	if s.executionJournal == nil {
		return connect.NewResponse(&paprikav1.GetDeploymentExecutionJournalResponse{
			State:             paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
			UnavailableReason: executionJournalNotConfiguredReason,
			Application:       &paprikav1.FleetObjectKey{Namespace: parsed.namespace, Name: parsed.name},
			ReleaseName:       parsed.releaseName,
			ChronologyNotice:  journal.ChronologyHonestyNotice,
		}), nil
	}

	opts := &journal.QueryOptions{
		Namespace:   parsed.namespace,
		Application: parsed.name,
		ReleaseName: parsed.releaseName,
		PageSize:    parsed.pageSize,
		CursorSeq:   parsed.cursorSeq,
		Since:       parsed.since,
		Allow: func(rec *journal.EventRecord) bool {
			return s.authorizeJournalRecord(ctx, rec)
		},
	}

	qr := s.executionJournal.Query(opts)
	events := make([]*paprikav1.ExecutionJournalEvent, 0, len(qr.Events))
	for i := range qr.Events {
		events = append(events, s.toProtoJournalEvent(ctx, &qr.Events[i]))
	}
	gaps := toProtoJournalGaps(qr.Gaps)

	relName, configID, targetLabel := resolveJournalHeaderMetadata(app, parsed.releaseName, qr.Events)
	return connect.NewResponse(&paprikav1.GetDeploymentExecutionJournalResponse{
		State:                  paprikav1.DataState_DATA_STATE_OK,
		Application:            &paprikav1.FleetObjectKey{Namespace: parsed.namespace, Name: parsed.name},
		ReleaseName:            relName,
		ConfigId:               configID,
		TargetLabel:            targetLabel,
		Events:                 events,
		Gaps:                   gaps,
		NextCursor:             formatJournalCursor(qr.NextCursorSeq),
		WindowStartUnixMs:      unixMsOrZero(qr.WindowStart),
		WindowEndUnixMs:        unixMsOrZero(qr.WindowEnd),
		RetentionHorizonUnixMs: unixMsOrZero(qr.RetentionHorizon),
		RetentionLimit:         safeUint32(qr.RetentionLimit),
		EvictedCount:           qr.EvictedCount,
		ObservedAtUnixMs:       s.now().UTC().UnixMilli(),
		ChronologyNotice:       journal.ChronologyHonestyNotice,
	}), nil
}

type parsedExecutionJournalReq struct {
	namespace   string
	name        string
	releaseName string
	pageSize    int
	cursorSeq   uint64
	since       time.Time
}

func parseExecutionJournalRequest(
	req *connect.Request[paprikav1.GetDeploymentExecutionJournalRequest],
) (parsedExecutionJournalReq, error) {
	if req == nil || req.Msg == nil {
		return parsedExecutionJournalReq{}, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.Namespace)
	name := strings.TrimSpace(req.Msg.Name)
	if ns == "" || name == "" {
		return parsedExecutionJournalReq{}, fleetInvalidArgument("namespace and name are required")
	}
	if err := validateHistoryWindow(req.Msg.PageSize, req.Msg.SinceUnixMs); err != nil {
		return parsedExecutionJournalReq{}, err
	}
	cursorSeq, err := parseJournalCursor(req.Msg.Cursor)
	if err != nil {
		return parsedExecutionJournalReq{}, err
	}
	parsed := parsedExecutionJournalReq{
		namespace:   ns,
		name:        name,
		releaseName: strings.TrimSpace(req.Msg.ReleaseName),
		pageSize:    int(req.Msg.PageSize),
		cursorSeq:   cursorSeq,
	}
	if req.Msg.SinceUnixMs > 0 {
		parsed.since = time.UnixMilli(req.Msg.SinceUnixMs).UTC()
	}
	return parsed, nil
}

func (s *PaprikaServer) authorizeJournalApplicationRead(
	ctx context.Context,
	ns, name string,
) (*pipelinesv1alpha1.Application, error) {
	if s.client == nil {
		if err := s.authorizeNamespaceProject(ctx, ns, auth.DefaultProjectName, auth.ActionRead, auth.ResourceApplications); err != nil {
			return nil, connect.NewError(connect.CodePermissionDenied, err)
		}
		return nil, nil
	}
	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &app); err != nil {
		if apierrors.IsNotFound(err) {
			// Live Application may have been deleted while durable journal records survive.
			if authErr := s.authorizeNamespaceProject(ctx, ns, auth.DefaultProjectName, auth.ActionRead, auth.ResourceApplications); authErr != nil {
				return nil, connect.NewError(connect.CodePermissionDenied, authErr)
			}
			return nil, nil
		}
		return nil, fmt.Errorf("getting application %s/%s: %w", ns, name, err)
	}
	if err := s.authorizeApplication(ctx, auth.ActionRead, &app); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	return &app, nil
}

func (s *PaprikaServer) authorizeJournalRecord(ctx context.Context, rec *journal.EventRecord) bool {
	if s.authorizer == nil {
		return true
	}
	project := firstNonEmpty(rec.Project, auth.DefaultProjectName)
	return s.authorizeNamespaceProject(auth.WithApplication(ctx, rec.Application), rec.Namespace, project, auth.ActionRead, auth.ResourceApplications) == nil
}

func (s *PaprikaServer) authorizeNamespaceProject(
	ctx context.Context,
	ns, project string,
	action auth.Action,
	resource auth.Resource,
) error {
	if s.authorizer == nil {
		return nil
	}
	p := auth.PrincipalFromContext(ctx)
	if err := s.authorizer.Authorize(ctx, p, action, resource, ns, project); err != nil {
		return fmt.Errorf("authorize %s on %s/%s: %w", action, ns, project, err)
	}
	return nil
}

func (s *PaprikaServer) recordApplicationJournalEvent(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	rec *journal.EventRecord,
) {
	if s.executionJournal == nil || app == nil || rec == nil {
		return
	}
	entry := enrichApplicationJournalRecord(ctx, app, rec, s.now().UTC())
	if _, err := s.executionJournal.Record(&entry); err != nil {
		slog.WarnContext(ctx, "failed to append deployment execution journal event",
			"application", app.Namespace+"/"+app.Name,
			"category", entry.Category,
			"error", err,
		)
	}
}

func enrichApplicationJournalRecord(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	rec *journal.EventRecord,
	now time.Time,
) journal.EventRecord {
	entry := *rec
	entry.Namespace = app.Namespace
	entry.Application = app.Name
	entry.Project = firstNonEmpty(app.Spec.Project, auth.DefaultProjectName)
	entry.ReleaseName = firstNonEmpty(entry.ReleaseName, app.Status.ReleaseRef)
	if entry.ConfigID == "" {
		cfgID, cfgHash := engine.ComputeTargetArtifactConfigHash(app)
		entry.ConfigID = cfgID
		entry.ConfigHash = firstNonEmpty(entry.ConfigHash, cfgHash)
	}
	entry.TargetNamespace = firstNonEmpty(entry.TargetNamespace, app.Spec.Source.TargetNamespace, app.Namespace)
	entry.Actor = firstNonEmpty(entry.Actor, principalActorFromContext(ctx))
	if entry.OccurredAt.IsZero() {
		entry.OccurredAt = now
	}
	return entry
}

func principalActorFromContext(ctx context.Context) string {
	p := auth.PrincipalFromContext(ctx)
	if p == nil {
		return ""
	}
	return firstNonEmpty(p.Subject, p.Email, p.Name)
}

func (s *PaprikaServer) listSourceEventsLive(
	ctx context.Context,
	req *connect.Request[paprikav1.ListSourceEventsRequest],
) (*connect.Response[paprikav1.ListSourceEventsResponse], error) {
	cursorSeq, err := parseJournalCursor(req.Msg.Cursor)
	if err != nil {
		return nil, err
	}
	nsFilter := ""
	if req.Msg.Namespace != nil {
		nsFilter = strings.TrimSpace(*req.Msg.Namespace)
	}
	appKeys := make(map[string]struct{}, len(req.Msg.Applications))
	for _, a := range req.Msg.Applications {
		if a != nil {
			appKeys[a.Namespace+"/"+a.Name] = struct{}{}
		}
	}
	kindSet := make(map[paprikav1.SourceEventKind]struct{}, len(req.Msg.Kinds))
	for _, k := range req.Msg.Kinds {
		kindSet[k] = struct{}{}
	}

	opts := journal.QueryOptions{
		Namespace:  nsFilter,
		Categories: []journal.EventCategory{journal.CategorySource},
		PageSize:   int(req.Msg.PageSize),
		CursorSeq:  cursorSeq,
		Descending: true,
		Allow: func(rec *journal.EventRecord) bool {
			return s.allowSourceEventRecord(ctx, rec, appKeys, kindSet)
		},
	}
	if req.Msg.SinceUnixMs > 0 {
		opts.Since = time.UnixMilli(req.Msg.SinceUnixMs).UTC()
	}

	qr := s.executionJournal.Query(&opts)
	events := make([]*paprikav1.SourceEvent, 0, len(qr.Events))
	for i := range qr.Events {
		events = append(events, toProtoSourceEvent(&qr.Events[i]))
	}
	return connect.NewResponse(&paprikav1.ListSourceEventsResponse{
		State:                  paprikav1.DataState_DATA_STATE_OK,
		Events:                 events,
		NextCursor:             formatJournalCursor(qr.NextCursorSeq),
		RetentionHorizonUnixMs: unixMsOrZero(qr.RetentionHorizon),
		RetentionLimit:         safeUint32(qr.RetentionLimit),
	}), nil
}

func (s *PaprikaServer) allowSourceEventRecord(
	ctx context.Context,
	rec *journal.EventRecord,
	appKeys map[string]struct{},
	kindSet map[paprikav1.SourceEventKind]struct{},
) bool {
	if !s.authorizeJournalRecord(ctx, rec) {
		return false
	}
	if len(appKeys) > 0 {
		if _, ok := appKeys[rec.Namespace+"/"+rec.Application]; !ok {
			return false
		}
	}
	if len(kindSet) > 0 {
		k := mapSourceEventKind(rec.SourceEvent)
		if _, ok := kindSet[k]; !ok {
			return false
		}
	}
	return true
}

func (s *PaprikaServer) listPipelineRunsLive(
	ctx context.Context,
	req *connect.Request[paprikav1.ListPipelineRunsRequest],
) (*connect.Response[paprikav1.ListPipelineRunsResponse], error) {
	cursorSeq, err := parseJournalCursor(req.Msg.Cursor)
	if err != nil {
		return nil, err
	}
	nsFilter := ""
	if req.Msg.Namespace != nil {
		nsFilter = strings.TrimSpace(*req.Msg.Namespace)
	}
	opts := journal.QueryOptions{
		Namespace:  nsFilter,
		Categories: []journal.EventCategory{journal.CategoryPipelineRun},
		PageSize:   int(req.Msg.PageSize),
		CursorSeq:  cursorSeq,
		Descending: true,
		Allow: func(rec *journal.EventRecord) bool {
			return s.allowPipelineRunRecord(ctx, rec, req.Msg.Pipeline, req.Msg.Application)
		},
	}
	if req.Msg.SinceUnixMs > 0 {
		opts.Since = time.UnixMilli(req.Msg.SinceUnixMs).UTC()
	}

	qr := s.executionJournal.Query(&opts)
	runs := make([]*paprikav1.PipelineRunSummary, 0, len(qr.Events))
	for i := range qr.Events {
		if summary := toProtoPipelineRunSummary(&qr.Events[i]); summary != nil {
			runs = append(runs, summary)
		}
	}
	return connect.NewResponse(&paprikav1.ListPipelineRunsResponse{
		State:                  paprikav1.DataState_DATA_STATE_OK,
		Runs:                   runs,
		NextCursor:             formatJournalCursor(qr.NextCursorSeq),
		RetentionHorizonUnixMs: unixMsOrZero(qr.RetentionHorizon),
		RetentionLimit:         safeUint32(qr.RetentionLimit),
	}), nil
}

func (s *PaprikaServer) allowPipelineRunRecord(
	ctx context.Context,
	rec *journal.EventRecord,
	pipelineFilter, appFilter *paprikav1.FleetObjectKey,
) bool {
	if rec.PipelineRun == nil || !s.authorizeJournalRecord(ctx, rec) {
		return false
	}
	if pipelineFilter != nil &&
		(rec.PipelineRun.PipelineNamespace != pipelineFilter.Namespace || rec.PipelineRun.PipelineName != pipelineFilter.Name) {
		return false
	}
	if appFilter != nil && (rec.Namespace != appFilter.Namespace || rec.Application != appFilter.Name) {
		return false
	}
	return true
}

func (s *PaprikaServer) getPipelineRunLive(
	ctx context.Context,
	req *connect.Request[paprikav1.GetPipelineRunRequest],
) (*connect.Response[paprikav1.GetPipelineRunResponse], error) {
	ns := strings.TrimSpace(req.Msg.Namespace)
	name := strings.TrimSpace(req.Msg.Name)
	if ns == "" || name == "" {
		return nil, fleetInvalidArgument("namespace and name are required")
	}
	rec, found := s.executionJournal.GetPipelineRun(ns, name)
	if !found || !s.authorizeJournalRecord(ctx, &rec) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("pipeline run not found in retained execution journal"))
	}
	return connect.NewResponse(&paprikav1.GetPipelineRunResponse{
		Run: toProtoPipelineRunSummary(&rec),
	}), nil
}

func (s *PaprikaServer) toProtoJournalEvent(ctx context.Context, rec *journal.EventRecord) *paprikav1.ExecutionJournalEvent {
	comps := make([]*paprikav1.ExecutionJournalComponent, 0, len(rec.Components))
	for _, c := range rec.Components {
		comps = append(comps, &paprikav1.ExecutionJournalComponent{Name: c.Name, Digest: c.Digest})
	}
	var linked *paprikav1.ExecutionJournalLinkedReceipt
	if rec.LinkedReceipt != nil {
		linked = &paprikav1.ExecutionJournalLinkedReceipt{
			RolloutNamespace: rec.LinkedReceipt.RolloutNamespace,
			RolloutName:      rec.LinkedReceipt.RolloutName,
			ReceiptId:        rec.LinkedReceipt.ReceiptID,
		}
	}
	return &paprikav1.ExecutionJournalEvent{
		EventId:          rec.EventID,
		IngestionSeq:     rec.IngestionSeq,
		OccurredAtUnixMs: rec.OccurredAt.UnixMilli(),
		RecordedAtUnixMs: rec.RecordedAt.UnixMilli(),
		OutOfOrder:       rec.OutOfOrder,
		Delayed:          rec.Delayed,
		ReleaseName:      rec.ReleaseName,
		ReleaseUid:       rec.ReleaseUID,
		AttemptId:        rec.AttemptID,
		ConfigId:         rec.ConfigID,
		ConfigHash:       rec.ConfigHash,
		ManifestRef:      rec.ManifestRef,
		Revision:         rec.Revision,
		ClusterLabel:     rec.ClusterLabel,
		TargetNamespace:  rec.TargetNamespace,
		Category:         toProtoJournalCategory(rec.Category),
		Operation:        rec.Operation,
		Title:            rec.Title,
		Status:           toProtoJournalStatus(rec.Status),
		ResultSummary:    rec.ResultSummary,
		Detail:           rec.Detail,
		Actor:            rec.Actor,
		CausalParentId:   rec.CausalParentID,
		Components:       comps,
		ResourceRef:      s.resolveJournalResourceRetention(ctx, rec.ResourceRef),
		LinkedReceipt:    linked,
		ScopeNote:        journalEventScopeNote(rec.Category),
	}
}

func (s *PaprikaServer) resolveJournalResourceRetention(
	ctx context.Context,
	ref *journal.ExecutionResourceRef,
) *paprikav1.ExecutionJournalResourceRef {
	if ref == nil {
		return nil
	}
	out := &paprikav1.ExecutionJournalResourceRef{
		Kind:      ref.Kind,
		Namespace: ref.Namespace,
		Name:      ref.Name,
		Uid:       ref.UID,
		LogRef:    ref.LogRef,
	}
	if s.client == nil {
		out.RetentionState = paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_MISSING_EVIDENCE
		out.RetentionDetail = "Control-plane client unavailable; cannot confirm whether live object is still retained."
		return out
	}
	state, detail := s.probeLiveExecutionObject(ctx, ref)
	out.RetentionState = state
	out.RetentionDetail = detail
	return out
}

func (s *PaprikaServer) probeLiveExecutionObject(
	ctx context.Context,
	ref *journal.ExecutionResourceRef,
) (state paprikav1.ExecutionResourceRetentionState, detail string) {
	var obj client.Object
	switch ref.Kind {
	case "Release":
		obj = &pipelinesv1alpha1.Release{}
	case "Pipeline":
		obj = &pipelinesv1alpha1.Pipeline{}
	case "Rollout":
		obj = &rolloutsv1alpha1.Rollout{}
	case "Job":
		obj = &batchv1.Job{}
	default:
		return paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_MISSING_EVIDENCE,
			fmt.Sprintf("Live retention lookup is not implemented for kind %s.", ref.Kind)
	}
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ref.Namespace, Name: ref.Name}, obj); err != nil {
		if apierrors.IsNotFound(err) {
			return paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_EXPIRED,
				fmt.Sprintf("%s %s/%s is no longer retained in cluster; recorded journal facts remain preserved.", ref.Kind, ref.Namespace, ref.Name)
		}
		return paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_MISSING_EVIDENCE,
			fmt.Sprintf("Unable to verify live %s retention: %v", ref.Kind, err)
	}
	if ref.UID != "" && string(obj.GetUID()) != ref.UID {
		return paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_EXPIRED,
			fmt.Sprintf("%s %s/%s was replaced (UID changed); original object is no longer retained.", ref.Kind, ref.Namespace, ref.Name)
	}
	return paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_RETAINED,
		fmt.Sprintf("%s %s/%s is currently retained.", ref.Kind, ref.Namespace, ref.Name)
}

func resolveJournalHeaderMetadata(
	app *pipelinesv1alpha1.Application,
	reqRelease string,
	events []journal.EventRecord,
) (releaseName, configID, targetLabel string) {
	releaseName, configID, targetLabel = latestHeaderFromEvents(events, strings.TrimSpace(reqRelease))
	if app == nil {
		return releaseName, configID, targetLabel
	}
	releaseName = firstNonEmpty(releaseName, app.Status.ReleaseRef)
	if configID == "" {
		configID, _ = engine.ComputeTargetArtifactConfigHash(app)
	}
	if targetLabel == "" {
		targetLabel = firstNonEmpty(app.Status.CurrentStage, app.Spec.Source.TargetNamespace, app.Namespace)
	}
	return releaseName, configID, targetLabel
}

func latestHeaderFromEvents(
	events []journal.EventRecord,
	initialRelease string,
) (releaseName, configID, targetLabel string) {
	releaseName = initialRelease
	for i := len(events) - 1; i >= 0; i-- {
		ev := &events[i]
		releaseName = firstNonEmpty(releaseName, ev.ReleaseName)
		configID = firstNonEmpty(configID, ev.ConfigID)
		if targetLabel == "" {
			targetLabel = formatEventTargetLabel(ev.ClusterLabel, ev.TargetNamespace)
		}
		if releaseName != "" && configID != "" && targetLabel != "" {
			break
		}
	}
	return releaseName, configID, targetLabel
}

func formatEventTargetLabel(clusterLabel, targetNamespace string) string {
	if clusterLabel == "" && targetNamespace == "" {
		return ""
	}
	return strings.Trim(clusterLabel+" / "+targetNamespace, " /")
}

func journalEventScopeNote(cat journal.EventCategory) string {
	switch cat {
	case journal.CategoryApply:
		return "Resource application completed. Workload health is recorded in a separate event."
	case journal.CategoryRollbackPreview:
		return "Rollback preview requested. Preview does not execute or complete a rollback."
	case journal.CategoryRolloutGate:
		return "Typed rollout gate decision evidence remains owned by Rollout decision receipts (#235)."
	case journal.CategoryWorkflowRun:
		return "Durable workflow scheduling transition; history replay never reissues completed tool, model, or external-effect calls."
	case journal.CategorySource, journal.CategoryCandidate, journal.CategoryVerification,
		journal.CategoryApproval, journal.CategoryWindow, journal.CategoryHealth,
		journal.CategoryRollback, journal.CategoryPipelineRun:
		return "Recorded fact only; does not grant execution or approval authority."
	default:
		return "Recorded fact only; does not grant execution or approval authority."
	}
}

func toProtoJournalGaps(in []journal.RecorderGap) []*paprikav1.ExecutionJournalGap {
	out := make([]*paprikav1.ExecutionJournalGap, 0, len(in))
	for _, g := range in {
		out = append(out, &paprikav1.ExecutionJournalGap{
			GapId:         g.GapID,
			StartAtUnixMs: g.StartAt.UnixMilli(),
			EndAtUnixMs:   g.EndAt.UnixMilli(),
			Reason:        g.Reason,
			Detail:        g.Detail,
		})
	}
	return out
}

func toProtoSourceEvent(rec *journal.EventRecord) *paprikav1.SourceEvent {
	ev := &paprikav1.SourceEvent{
		Identity:         &paprikav1.FleetObjectKey{Namespace: rec.Namespace, Name: rec.EventID},
		Kind:             mapSourceEventKind(rec.SourceEvent),
		ReceivedAtUnixMs: rec.RecordedAt.UnixMilli(),
		Outcome:          mapSourceEventOutcome(rec.SourceEvent),
		Message:          firstNonEmpty(rec.ResultSummary, rec.Title),
	}
	if rec.SourceEvent != nil {
		ev.RepositoryUrl = rec.SourceEvent.RepositoryURL
		ev.Reference = rec.SourceEvent.Reference
		ev.Provider = rec.SourceEvent.Provider
		ev.DeliveryId = rec.SourceEvent.DeliveryID
		if rec.SourceEvent.CommitSHA != "" {
			short := rec.SourceEvent.CommitSHA
			if len(short) > 7 {
				short = short[:7]
			}
			ev.Commit = &paprikav1.CommitInfo{
				State:         paprikav1.DataState_DATA_STATE_OK,
				Revision:      rec.SourceEvent.CommitSHA,
				ShortRevision: short,
				AuthorName:    rec.SourceEvent.CommitAuthor,
				Message:       rec.SourceEvent.CommitMessage,
			}
		}
		ev.TriggeredApplicationCount = safeUint32(len(rec.SourceEvent.TriggeredApps))
		for _, appRef := range rec.SourceEvent.TriggeredApps {
			ns, name, ok := strings.Cut(appRef, "/")
			if ok {
				ev.TriggeredApplications = append(ev.TriggeredApplications, &paprikav1.FleetObjectKey{Namespace: ns, Name: name})
			}
		}
	}
	return ev
}

func toProtoPipelineRunSummary(rec *journal.EventRecord) *paprikav1.PipelineRunSummary {
	if rec.PipelineRun == nil {
		return nil
	}
	pr := rec.PipelineRun
	steps := make([]*paprikav1.PipelineRunStep, 0, len(pr.Steps))
	for _, st := range pr.Steps {
		steps = append(steps, &paprikav1.PipelineRunStep{
			Name:             st.Name,
			Phase:            st.Phase,
			StartedAtUnixMs:  st.StartedAt,
			FinishedAtUnixMs: st.FinishedAt,
			DurationMs:       st.DurationMs,
			Attempts:         st.Attempts,
			Image:            st.Image,
			Message:          st.Message,
		})
	}
	return &paprikav1.PipelineRunSummary{
		Identity:         &paprikav1.FleetObjectKey{Namespace: rec.Namespace, Name: pr.RunName},
		Pipeline:         &paprikav1.FleetObjectKey{Namespace: firstNonEmpty(pr.PipelineNamespace, rec.Namespace), Name: pr.PipelineName},
		Application:      &paprikav1.FleetObjectKey{Namespace: rec.Namespace, Name: rec.Application},
		RunNumber:        pr.RunNumber,
		Outcome:          mapPipelineRunOutcome(pr.Outcome),
		StartedAtUnixMs:  pr.StartedAtUnixMs,
		FinishedAtUnixMs: pr.FinishedAtUnixMs,
		DurationMs:       pr.DurationMs,
		StepsTotal:       pr.StepsTotal,
		StepsSucceeded:   pr.StepsSucceeded,
		Steps:            steps,
		TriggeredBy:      firstNonEmpty(pr.TriggeredBy, rec.Actor),
		ComputeState:     paprikav1.DataState_DATA_STATE_NOT_AVAILABLE,
	}
}

func mapSourceEventKind(f *journal.SourceEventFacts) paprikav1.SourceEventKind {
	if f == nil {
		return paprikav1.SourceEventKind_SOURCE_EVENT_KIND_UNSPECIFIED
	}
	switch strings.ToLower(f.Kind) {
	case "git_push":
		return paprikav1.SourceEventKind_SOURCE_EVENT_KIND_GIT_PUSH
	case "git_tag":
		return paprikav1.SourceEventKind_SOURCE_EVENT_KIND_GIT_TAG
	case "oci_push":
		return paprikav1.SourceEventKind_SOURCE_EVENT_KIND_OCI_PUSH
	case "s3_object":
		return paprikav1.SourceEventKind_SOURCE_EVENT_KIND_S3_OBJECT
	case "poll_detected":
		return paprikav1.SourceEventKind_SOURCE_EVENT_KIND_POLL_DETECTED
	case "manual_sync":
		return paprikav1.SourceEventKind_SOURCE_EVENT_KIND_MANUAL_SYNC
	default:
		return paprikav1.SourceEventKind_SOURCE_EVENT_KIND_UNSPECIFIED
	}
}

func mapSourceEventOutcome(f *journal.SourceEventFacts) paprikav1.SourceEventOutcome {
	if f == nil {
		return paprikav1.SourceEventOutcome_SOURCE_EVENT_OUTCOME_UNSPECIFIED
	}
	switch strings.ToLower(f.Outcome) {
	case "accepted":
		return paprikav1.SourceEventOutcome_SOURCE_EVENT_OUTCOME_ACCEPTED
	case "no_match":
		return paprikav1.SourceEventOutcome_SOURCE_EVENT_OUTCOME_NO_MATCH
	case "rejected":
		return paprikav1.SourceEventOutcome_SOURCE_EVENT_OUTCOME_REJECTED
	case "failed":
		return paprikav1.SourceEventOutcome_SOURCE_EVENT_OUTCOME_FAILED
	default:
		return paprikav1.SourceEventOutcome_SOURCE_EVENT_OUTCOME_UNSPECIFIED
	}
}

func mapPipelineRunOutcome(outcome string) paprikav1.PipelineRunOutcome {
	switch strings.ToLower(outcome) {
	case "succeeded":
		return paprikav1.PipelineRunOutcome_PIPELINE_RUN_OUTCOME_SUCCEEDED
	case "failed":
		return paprikav1.PipelineRunOutcome_PIPELINE_RUN_OUTCOME_FAILED
	case "cancelled":
		return paprikav1.PipelineRunOutcome_PIPELINE_RUN_OUTCOME_CANCELLED
	default:
		return paprikav1.PipelineRunOutcome_PIPELINE_RUN_OUTCOME_UNSPECIFIED
	}
}

var journalCategoryToProto = map[journal.EventCategory]paprikav1.ExecutionJournalEventCategory{
	journal.CategorySource:          paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_SOURCE,
	journal.CategoryCandidate:       paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_CANDIDATE,
	journal.CategoryVerification:    paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_VERIFICATION,
	journal.CategoryApproval:        paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_APPROVAL,
	journal.CategoryWindow:          paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_WINDOW,
	journal.CategoryApply:           paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_APPLY,
	journal.CategoryHealth:          paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_HEALTH,
	journal.CategoryRollbackPreview: paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_ROLLBACK_PREVIEW,
	journal.CategoryRollback:        paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_ROLLBACK,
	journal.CategoryRolloutGate:     paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_ROLLOUT_GATE,
	journal.CategoryPipelineRun:     paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_PIPELINE_RUN,
}

func toProtoJournalCategory(cat journal.EventCategory) paprikav1.ExecutionJournalEventCategory {
	if mapped, ok := journalCategoryToProto[cat]; ok {
		return mapped
	}
	return paprikav1.ExecutionJournalEventCategory_EXECUTION_JOURNAL_EVENT_CATEGORY_UNSPECIFIED
}

func toProtoJournalStatus(st journal.EventStatus) paprikav1.ExecutionJournalEventStatus {
	switch st {
	case journal.StatusStarted:
		return paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_STARTED
	case journal.StatusPassed:
		return paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_PASSED
	case journal.StatusEligible:
		return paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_ELIGIBLE
	case journal.StatusFailed:
		return paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_FAILED
	case journal.StatusPending:
		return paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_PENDING
	case journal.StatusAborted:
		return paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_ABORTED
	case journal.StatusUnknown:
		return paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_UNKNOWN
	default:
		return paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_UNSPECIFIED
	}
}

func parseJournalCursor(cursor string) (uint64, error) {
	trimmed := strings.TrimSpace(cursor)
	if trimmed == "" {
		return 0, nil
	}
	raw, ok := strings.CutPrefix(trimmed, "seq:")
	if !ok {
		return 0, fleetInvalidArgument("invalid journal cursor")
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, fleetInvalidArgument("invalid journal cursor sequence")
	}
	return v, nil
}

func formatJournalCursor(seq uint64) string {
	if seq == 0 {
		return ""
	}
	return fmt.Sprintf("seq:%d", seq)
}

func unixMsOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
