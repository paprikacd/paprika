package apiserver

import (
	"context"
	"errors"
	"sort"
	"strings"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/investigator"
)

// GetIncidentReplay serves read-only, paused-first historical replay backed by an
// immutable saved casebook capture (F01 / #222). Occurrence, collector observation,
// and Paprika receipt timestamps remain strictly distinct; future evidence never leaks
// into Known then, and missing Paprika receipt timestamps disable Known then cleanly.
func (s *PaprikaServer) GetIncidentReplay(
	ctx context.Context,
	req *connect.Request[paprikav1.GetIncidentReplayRequest],
) (*connect.Response[paprikav1.GetIncidentReplayResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	msg := req.Msg
	ns := strings.TrimSpace(msg.GetNamespace())
	appName := strings.TrimSpace(msg.GetApplication())
	if ns == "" || appName == "" {
		return nil, fleetInvalidArgument("namespace and application are required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}

	rec, err := s.resolveReplayCasebook(ctx, ns, appName, strings.TrimSpace(msg.GetProject()), strings.TrimSpace(msg.GetCaseId()))
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return connect.NewResponse(&paprikav1.GetIncidentReplayResponse{
			State:                   paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
			UnavailableReason:       "No immutable investigation casebook capture exists for this application; save a casebook snapshot first so replay has explicit capture ownership and receipt timestamps.",
			InitiallyPaused:         true,
			KnownThenAvailable:      false,
			KnownThenDisabledReason: investigator.ReplayKnownThenMissingReceiptReason,
			ScopeNotice:             investigator.ReplayScopeNotice,
			NoSmoothingNotice:       investigator.ReplayNoSmoothingNotice,
		}), nil
	}
	if rec.SchemaIncompatible {
		return connect.NewResponse(&paprikav1.GetIncidentReplayResponse{
			State:                   paprikav1.DataState_DATA_STATE_NOT_AVAILABLE,
			UnavailableReason:       rec.SchemaNotice,
			CaseId:                  rec.CaseID,
			CaptureId:               rec.Capture.CaptureID,
			InitiallyPaused:         true,
			KnownThenAvailable:      false,
			KnownThenDisabledReason: rec.SchemaNotice,
			ScopeNotice:             investigator.ReplayScopeNotice,
			NoSmoothingNotice:       investigator.ReplayNoSmoothingNotice,
		}), nil
	}

	mode := protoToReplayMode(msg.GetMode())
	playhead := timeFromUnixMs(msg.GetPlayheadUnixMs())
	in := investigator.BuildReplayInputFromCasebook(rec, mode, playhead)
	eval := investigator.EvaluateIncidentReplay(&in)

	return connect.NewResponse(toProtoIncidentReplay(&eval)), nil
}

func (s *PaprikaServer) resolveReplayCasebook(
	ctx context.Context,
	ns, appName, project, caseID string,
) (*investigator.CasebookRecord, error) {
	if caseID != "" {
		rec, _, err := s.loadAuthorizedCasebook(ctx, ns, appName, caseID, auth.ActionRead)
		if err != nil {
			return nil, err
		}
		return rec, nil
	}
	return s.loadLatestAuthorizedCasebook(ctx, ns, appName, project)
}

func (s *PaprikaServer) loadLatestAuthorizedCasebook(
	ctx context.Context,
	ns, appName, projectFilter string,
) (*investigator.CasebookRecord, error) {
	var cms corev1.ConfigMapList
	if err := s.client.List(
		ctx,
		&cms,
		client.InNamespace(ns),
		client.MatchingLabels{
			casebookKindLabel: casebookKindValue,
			casebookAppLabel:  appName,
		},
	); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	candidates := make([]*investigator.CasebookRecord, 0, len(cms.Items))
	for i := range cms.Items {
		if rec := s.decodeAuthorizedCasebookCM(ctx, &cms.Items[i], projectFilter); rec != nil {
			candidates = append(candidates, rec)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].Capture.CapturedAt.Equal(candidates[j].Capture.CapturedAt) {
			return candidates[i].Capture.CapturedAt.After(candidates[j].Capture.CapturedAt)
		}
		return candidates[i].CaseID < candidates[j].CaseID
	})
	return candidates[0], nil
}

func (s *PaprikaServer) decodeAuthorizedCasebookCM(
	ctx context.Context,
	cm *corev1.ConfigMap,
	projectFilter string,
) *investigator.CasebookRecord {
	raw, ok := cm.Data[casebookPayloadKey]
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	rec, err := investigator.DecodeCasebookRecord([]byte(raw))
	if err != nil {
		return nil
	}
	if projectFilter != "" && rec.Project != projectFilter {
		return nil
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourceApplications); authErr != nil {
		return nil
	}
	return rec
}

func toProtoIncidentReplay(eval *investigator.ReplayEvaluation) *paprikav1.GetIncidentReplayResponse {
	vis := make([]*paprikav1.EvaluatedReplayRecord, 0, len(eval.VisibleRecords))
	for i := range eval.VisibleRecords {
		vis = append(vis, toProtoEvaluatedReplayRecord(&eval.VisibleRecords[i]))
	}
	gaps := make([]*paprikav1.ReplayTrackGap, 0, len(eval.Gaps))
	for i := range eval.Gaps {
		g := &eval.Gaps[i]
		gaps = append(gaps, &paprikav1.ReplayTrackGap{
			GapId:              g.GapID,
			Track:              replayTrackToProto(g.Track),
			SignalName:         g.SignalName,
			StartUnixMs:        unixMsOrZero(g.Start),
			EndExclusiveUnixMs: unixMsOrZero(g.EndExclusive),
			Reason:             g.Reason,
			RetrospectiveOnly:  g.RetrospectiveOnly,
		})
	}
	seeks := make([]int64, 0, len(eval.SeekTimestamps))
	for i := range eval.SeekTimestamps {
		seeks = append(seeks, unixMsOrZero(eval.SeekTimestamps[i]))
	}

	return &paprikav1.GetIncidentReplayResponse{
		State:                    paprikav1.DataState_DATA_STATE_OK,
		CaseId:                   eval.CaseID,
		CaptureId:                eval.CaptureID,
		Scope:                    &paprikav1.ReplayScope{Service: eval.Scope.Service, Environment: eval.Scope.Environment, Region: eval.Scope.Region, Route: eval.Scope.Route},
		ScopeLabel:               eval.ScopeLabel,
		WindowStartUnixMs:        unixMsOrZero(eval.WindowStart),
		WindowEndExclusiveUnixMs: unixMsOrZero(eval.WindowEndExclusive),
		RequestedMode:            replayModeToProto(eval.RequestedMode),
		EffectiveMode:            replayModeToProto(eval.EffectiveMode),
		InitiallyPaused:          eval.InitiallyPaused,
		PlayheadUnixMs:           unixMsOrZero(eval.Playhead),
		KnownThenAvailable:       eval.KnownThenAvailable,
		KnownThenDisabledReason:  eval.KnownThenDisabledReason,
		VisibleRecords:           vis,
		HiddenFutureCount:        eval.HiddenFutureCount,
		Gaps:                     gaps,
		RetrospectiveNotes:       eval.RetrospectiveNotes,
		SeekTimestampsUnixMs:     seeks,
		SelectedRecordId:         eval.SelectedRecordID,
		SchematicNodes:           eval.SchematicNodes,
		ScopeNotice:              eval.ScopeNotice,
		NoSmoothingNotice:        eval.NoSmoothingNotice,
	}
}

func toProtoEvaluatedReplayRecord(ev *investigator.EvaluatedReplayRecord) *paprikav1.EvaluatedReplayRecord {
	r := &ev.Record
	return &paprikav1.EvaluatedReplayRecord{
		Record: &paprikav1.ReplayRecord{
			RecordId:                  r.RecordID,
			Track:                     replayTrackToProto(r.Track),
			TrackLabel:                r.TrackLabel,
			Title:                     r.Title,
			Summary:                   r.Summary,
			Status:                    replayEventStatusToProto(r.Status),
			OccurredAtUnixMs:          unixMsOrZero(r.OccurredAt),
			CollectorObservedAtUnixMs: unixMsOrZero(r.CollectorObservedAt),
			PaprikaReceivedAtUnixMs:   unixMsOrZero(r.PaprikaReceivedAt),
			Value:                     r.Value,
			HasValue:                  r.HasValue,
			Units:                     r.Units,
			Revision:                  r.Revision,
			SourceEvidenceId:          r.SourceEvidenceID,
		},
		Visible:           ev.Visible,
		ExcludedReason:    ev.ExcludedReason,
		LateArrival:       ev.LateArrival,
		ArrivalLagSeconds: ev.ArrivalLagSeconds,
		LateArrivalLabel:  ev.LateArrivalLabel,
		PlacedAtUnixMs:    unixMsOrZero(ev.PlacedAt),
	}
}

func protoToReplayMode(m paprikav1.ReplayMode) investigator.ReplayMode {
	switch m {
	case paprikav1.ReplayMode_REPLAY_MODE_EVENT_HISTORY:
		return investigator.ReplayModeEventHistory
	case paprikav1.ReplayMode_REPLAY_MODE_KNOWN_THEN,
		paprikav1.ReplayMode_REPLAY_MODE_UNSPECIFIED:
		return investigator.ReplayModeKnownThen
	default:
		return investigator.ReplayModeKnownThen
	}
}

func replayModeToProto(m investigator.ReplayMode) paprikav1.ReplayMode {
	if m == investigator.ReplayModeEventHistory {
		return paprikav1.ReplayMode_REPLAY_MODE_EVENT_HISTORY
	}
	return paprikav1.ReplayMode_REPLAY_MODE_KNOWN_THEN
}

func replayTrackToProto(t investigator.ReplayTrackKind) paprikav1.ReplayTrackKind {
	switch t {
	case investigator.ReplayTrackMetric:
		return paprikav1.ReplayTrackKind_REPLAY_TRACK_KIND_METRIC
	case investigator.ReplayTrackService:
		return paprikav1.ReplayTrackKind_REPLAY_TRACK_KIND_SERVICE
	case investigator.ReplayTrackDeployment:
		return paprikav1.ReplayTrackKind_REPLAY_TRACK_KIND_DEPLOYMENT
	case investigator.ReplayTrackEvidence:
		return paprikav1.ReplayTrackKind_REPLAY_TRACK_KIND_EVIDENCE
	default:
		return paprikav1.ReplayTrackKind_REPLAY_TRACK_KIND_UNSPECIFIED
	}
}

func replayEventStatusToProto(s investigator.ReplayEventStatus) paprikav1.ReplayEventStatus {
	switch s {
	case investigator.ReplayEventFailure:
		return paprikav1.ReplayEventStatus_REPLAY_EVENT_STATUS_FAILURE
	case investigator.ReplayEventDegraded:
		return paprikav1.ReplayEventStatus_REPLAY_EVENT_STATUS_DEGRADED
	case investigator.ReplayEventHealthy:
		return paprikav1.ReplayEventStatus_REPLAY_EVENT_STATUS_HEALTHY
	case investigator.ReplayEventChange:
		return paprikav1.ReplayEventStatus_REPLAY_EVENT_STATUS_CHANGE
	case investigator.ReplayEventUnknown:
		return paprikav1.ReplayEventStatus_REPLAY_EVENT_STATUS_UNKNOWN
	default:
		return paprikav1.ReplayEventStatus_REPLAY_EVENT_STATUS_UNSPECIFIED
	}
}
