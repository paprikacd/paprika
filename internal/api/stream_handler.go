package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"go.opentelemetry.io/otel/attribute"

	"github.com/benebsworth/paprika/internal/api/auth"
	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/stream"
)

const (
	defaultStreamSnapshotLimit = 200
	maxStreamSnapshotLimit     = 1000
	streamBatchFlushInterval   = 150 * time.Millisecond
	streamBatchMaxSize         = 32
	streamTelemetryInterval    = 4 * time.Second
)

type streamResponseSink interface {
	Send(*streamv1.WatchStreamResponse) error
}

// StreamServer exposes StreamService backed by PaprikaServer's stream Engine,
// RBAC authorizer, stream concurrency limiter, and periodic re-authenticator.
type StreamServer struct {
	*PaprikaServer
}

// NewStreamServer wraps a PaprikaServer to serve paprika.stream.v1.StreamService.
func NewStreamServer(s *PaprikaServer) *StreamServer {
	return &StreamServer{PaprikaServer: s}
}

// StreamMuxRegistrar returns a ServeMux registrar mounting
// /paprika.stream.v1.StreamService/ with gzip envelope compression enabled
// (for clients that negotiate Connect-Accept-Encoding: gzip) plus caller opts.
func StreamMuxRegistrar(s *PaprikaServer, opts ...connect.HandlerOption) func(*http.ServeMux) {
	allOpts := make([]connect.HandlerOption, 0, len(opts)+1)
	allOpts = append(allOpts, opts...)
	allOpts = append(allOpts, connect.WithCompressMinBytes(512))
	path, handler := streamv1connect.NewStreamServiceHandler(NewStreamServer(s), allOpts...)
	return func(mux *http.ServeMux) {
		mux.Handle(path, handler)
	}
}

// WatchStream opens an authorized, cursor-resumable, backpressure-aware server
// stream delivering initial snapshots, batched signal records, surfaced anomaly
// events, and live attention/query-horizon telemetry.
func (s *StreamServer) WatchStream(
	ctx context.Context,
	req *connect.Request[streamv1.WatchStreamRequest],
	srvStream *connect.ServerStream[streamv1.WatchStreamResponse],
) error {
	return s.watchStream(ctx, req, srvStream)
}

func (s *StreamServer) resolveAuthorizedWatchFilter(
	ctx context.Context,
	eng *stream.Engine,
	msg *streamv1.WatchStreamRequest,
) (filter stream.Filter, namespaces []string, err error) {
	override := protoFilterToStream(msg.GetFilter())
	filter, _, err = eng.PeekEffectiveFilter(msg.GetSavedQueryId(), &override)
	if err != nil {
		if errors.Is(err, stream.ErrSavedQueryNotFound) {
			return stream.Filter{}, nil, connect.NewError(connect.CodeNotFound, err)
		}
		return stream.Filter{}, nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	namespaces = filterNamespaceList(&filter)
	if authErr := s.authorizeStreamNamespaces(ctx, namespaces, streamv1connect.StreamServiceWatchStreamProcedure); authErr != nil {
		return stream.Filter{}, nil, authErr
	}
	if id := strings.TrimSpace(msg.GetSavedQueryId()); id != "" {
		eng.SavedQueries().RecordUse(id)
	}
	return filter, namespaces, nil
}

func (s *StreamServer) watchStream(
	ctx context.Context,
	req *connect.Request[streamv1.WatchStreamRequest],
	sink streamResponseSink,
) error {
	var msg *streamv1.WatchStreamRequest
	if req != nil {
		msg = req.Msg
	}
	eng := s.ensureStreamEngine()
	filter, namespaces, err := s.resolveAuthorizedWatchFilter(ctx, eng, msg)
	if err != nil {
		return err
	}
	release, ok := s.acquireWatchStream(ctx)
	if !ok {
		return connect.NewError(connect.CodeResourceExhausted,
			fmt.Errorf("too many live streams are open for this caller (limit %d)", s.logStreamLimitOrDefault()))
	}
	defer release()

	limit := resolveSnapshotLimit(msg.GetSnapshotLimit())
	includeSnap := msg == nil || msg.GetIncludeSnapshot() || msg.GetAfterSequence() == 0
	sub := eng.Subscribe(&filter, msg.GetAfterSequence(), includeSnap, limit)
	if sub == nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("stream engine is closed"))
	}
	defer sub.Close()

	spanCtx, span := stream.StartStreamSpan(ctx, "stream.watch.session",
		attribute.String("subscription_id", sub.ID),
		attribute.Int("cluster_filters", len(filter.Clusters)),
		attribute.Int("namespace_filters", len(filter.Namespaces)),
		attribute.Bool("has_search", filter.Search != ""),
	)
	defer func() {
		st := sub.Stats()
		span.SetAttributes(
			attribute.Int64("delivered", int64(min(st.Delivered, uint64(1<<62)))),
			attribute.Int64("dropped", int64(min(st.Dropped, uint64(1<<62)))),
			attribute.Bool("overflowed", st.Overflowed),
		)
		span.End()
	}()

	streamCtx, cancelStream := context.WithCancel(spanCtx)
	defer cancelStream()

	var authEpoch atomic.Uint64
	stopRecheck := s.startFollowRecheck(ctx, cancelStream, func(checkCtx context.Context) error {
		err := s.recheckStreamAuth(checkCtx, namespaces)
		authEpoch.Add(1)
		return err
	})

	heartbeat := s.resolveHeartbeatInterval(msg.GetHeartbeatIntervalSeconds())
	query := eng.CompileFilter(&filter)
	forwardErr := s.runWatchStreamLoop(streamCtx, eng, sub, query, heartbeat, &authEpoch, sink)
	if checkErr := stopRecheck(); checkErr != nil {
		return checkErr
	}
	return forwardErr
}

// GetStreamSnapshot serves a point-in-time authorized snapshot of the stream
// horizon, active anomalies, and focus targets.
func (s *StreamServer) GetStreamSnapshot(
	ctx context.Context,
	req *connect.Request[streamv1.GetStreamSnapshotRequest],
) (*connect.Response[streamv1.GetStreamSnapshotResponse], error) {
	eng := s.ensureStreamEngine()
	override := protoFilterToStream(req.Msg.GetFilter())
	filter, savedQuery, err := eng.ResolveEffectiveFilter(req.Msg.GetSavedQueryId(), &override)
	if err != nil {
		if errors.Is(err, stream.ErrSavedQueryNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if authErr := s.authorizeReadNamespaces(ctx, filterNamespaceList(&filter)); authErr != nil {
		return nil, authErr
	}
	limit := resolveSnapshotLimit(req.Msg.GetLimit())
	celExpr := strings.TrimSpace(req.Msg.GetFilter().GetCelExpression())
	snap, err := eng.QuerySnapshotWithCEL(&filter, celExpr, limit)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	viewer := s.newStreamViewer()
	return connect.NewResponse(&streamv1.GetStreamSnapshotResponse{
		CurrentSequence: snap.CurrentSeq,
		OldestSequence:  snap.OldestSeq,
		Horizon:         s.filterHorizonStatsWithViewer(ctx, viewer, &snap.Stats),
		FocusTargets:    s.filterFocusTargetsWithViewer(ctx, viewer, snap.FocusTargets),
		Anomalies:       s.filterAnomaliesWithViewer(ctx, viewer, snap.Anomalies),
		Records:         s.filterRecordsWithViewer(ctx, viewer, snap.Records),
		SavedQuery:      streamSavedQueryToProto(savedQuery),
	}), nil
}

// SetStreamFocus pins or unpins a cluster/namespace/application in the Attention
// Controller and optionally tunes the active hot horizon window.
func (s *StreamServer) SetStreamFocus(
	ctx context.Context,
	req *connect.Request[streamv1.SetStreamFocusRequest],
) (*connect.Response[streamv1.SetStreamFocusResponse], error) {
	msg := req.Msg
	ns := strings.TrimSpace(msg.GetNamespace())
	if err := s.authorizeStreamProcedure(ctx, streamv1connect.StreamServiceSetStreamFocusProcedure, newStreamScope(ns, msg.GetApplication())); err != nil {
		return nil, err
	}
	var hotWindow time.Duration
	if sec := msg.GetHotWindowSeconds(); sec > 0 {
		hotWindow = time.Duration(sec) * time.Second
	}
	stats, targets := s.ensureStreamEngine().SetFocusPin(
		strings.TrimSpace(msg.GetCluster()),
		ns,
		strings.TrimSpace(msg.GetApplication()),
		msg.GetPinned(),
		hotWindow,
	)
	viewer := s.newStreamViewer()
	return connect.NewResponse(&streamv1.SetStreamFocusResponse{
		Horizon:      s.filterHorizonStatsWithViewer(ctx, viewer, &stats),
		FocusTargets: s.filterFocusTargetsWithViewer(ctx, viewer, targets),
	}), nil
}

// AcknowledgeAnomaly marks a surfaced anomaly event as acknowledged or resolved.
func (s *StreamServer) AcknowledgeAnomaly(
	ctx context.Context,
	req *connect.Request[streamv1.AcknowledgeAnomalyRequest],
) (*connect.Response[streamv1.AcknowledgeAnomalyResponse], error) {
	id := strings.TrimSpace(req.Msg.GetAnomalyId())
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("anomaly_id is required"))
	}
	eng := s.ensureStreamEngine()
	if s.authorizer != nil {
		anomalies := eng.Detector().Anomalies(nil)
		for i := range anomalies {
			if anomalies[i].ID != id {
				continue
			}
			scope := newStreamScope(anomalies[i].Entity.Namespace, anomalies[i].Entity.Application)
			if err := s.authorizeStreamProcedure(ctx, streamv1connect.StreamServiceAcknowledgeAnomalyProcedure, scope); err != nil {
				return nil, err
			}
			break
		}
	}
	ev, ok := eng.AcknowledgeAnomaly(id, req.Msg.GetResolve())
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("anomaly %q not found", id))
	}
	return connect.NewResponse(&streamv1.AcknowledgeAnomalyResponse{
		Event: streamAnomalyToProto(&ev),
	}), nil
}

// ListIncidentCapsules lists captured Flight Recorder capsules, active
// cross-cluster contagion alerts, and persistent LRU disk metrics.
func (s *StreamServer) ListIncidentCapsules(
	ctx context.Context,
	req *connect.Request[streamv1.ListIncidentCapsulesRequest],
) (*connect.Response[streamv1.ListIncidentCapsulesResponse], error) {
	eng := s.ensureStreamEngine()
	filter := protoFilterToStream(req.Msg.GetFilter())
	limit := int(req.Msg.GetLimit())
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	caps := eng.FlightRecorder().List(&filter, limit)
	contagions := eng.Contagion().Active()
	recStats := eng.FlightRecorder().Stats()
	viewer := s.newStreamViewer()
	return connect.NewResponse(&streamv1.ListIncidentCapsulesResponse{
		Capsules:   s.filterCapsulesWithViewer(ctx, viewer, caps),
		Contagions: s.filterContagionsWithViewer(ctx, viewer, contagions),
		Stats:      streamFlightRecorderStatsToProto(&recStats),
	}), nil
}

// GetIncidentCapsule retrieves a complete captured capsule by ID (promoting it
// to MRU in the persistent LRU store) after checking namespace read authorization.
func (s *StreamServer) GetIncidentCapsule(
	ctx context.Context,
	req *connect.Request[streamv1.GetIncidentCapsuleRequest],
) (*connect.Response[streamv1.GetIncidentCapsuleResponse], error) {
	id := strings.TrimSpace(req.Msg.GetCapsuleId())
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("capsule_id is required"))
	}
	capObj, found, err := s.ensureStreamEngine().FlightRecorder().Get(id)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("load incident capsule %q: %w", id, err))
	}
	if !found || capObj == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("incident capsule %q not found", id))
	}
	if !s.newStreamViewer().canSee(ctx, capObj.Summary.Entity.Namespace, capObj.Summary.Entity.Application) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied for capsule namespace"))
	}
	protoCap := streamCapsuleToProto(capObj)
	if s.authorizer != nil {
		protoCap.Records = s.filterRecordsToProto(ctx, capObj.Records)
	}
	return connect.NewResponse(&streamv1.GetIncidentCapsuleResponse{
		Capsule: protoCap,
	}), nil
}

// TriggerFlightCapture opens or extends an on-demand lossless Black-Box capture.
func (s *StreamServer) TriggerFlightCapture(
	ctx context.Context,
	req *connect.Request[streamv1.TriggerFlightCaptureRequest],
) (*connect.Response[streamv1.TriggerFlightCaptureResponse], error) {
	msg := req.Msg
	ns := strings.TrimSpace(msg.GetNamespace())
	if err := s.authorizeStreamProcedure(ctx, streamv1connect.StreamServiceTriggerFlightCaptureProcedure, newStreamScope(ns, msg.GetApplication())); err != nil {
		return nil, err
	}
	eng := s.ensureStreamEngine()
	var preWin, postWin time.Duration
	if sec := msg.GetPreWindowSeconds(); sec > 0 {
		preWin = time.Duration(min(sec, 600)) * time.Second
	}
	if sec := msg.GetPostWindowSeconds(); sec > 0 {
		postWin = time.Duration(min(sec, 600)) * time.Second
	}
	app := strings.TrimSpace(msg.GetApplication())
	sum, err := eng.TriggerCapture(&stream.CaptureTriggerRequest{
		TriggerKind:   stream.TriggerManual,
		TriggerReason: firstNonEmptyStr(strings.TrimSpace(msg.GetReason()), "Operator-triggered Black-Box capture"),
		Entity: stream.EntityKey{
			Cluster:     strings.TrimSpace(msg.GetCluster()),
			Namespace:   ns,
			Application: app,
			Kind:        "Application",
			Name:        app,
		},
		Severity:      protoSeverityToStream(msg.GetSeverity()),
		PreWindow:     preWin,
		PostWindow:    postWin,
		SealImmediate: msg.GetSealImmediately(),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("trigger flight capture: %w", err))
	}
	recStats := eng.FlightRecorder().Stats()
	return connect.NewResponse(&streamv1.TriggerFlightCaptureResponse{
		Capsule: streamCapsuleSummaryToProto(&sum),
		Stats:   streamFlightRecorderStatsToProto(&recStats),
	}), nil
}

// SetCapsulePin pins or unpins a Flight Recorder capsule in the persistent LRU.
func (s *StreamServer) SetCapsulePin(
	ctx context.Context,
	req *connect.Request[streamv1.SetCapsulePinRequest],
) (*connect.Response[streamv1.SetCapsulePinResponse], error) {
	id := strings.TrimSpace(req.Msg.GetCapsuleId())
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("capsule_id is required"))
	}
	eng := s.ensureStreamEngine()
	if s.authorizer != nil {
		existing, found, getErr := eng.FlightRecorder().Get(id)
		if getErr != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("load incident capsule %q: %w", id, getErr))
		}
		if found && existing != nil {
			scope := newStreamScope(existing.Summary.Entity.Namespace, existing.Summary.Entity.Application)
			if err := s.authorizeStreamProcedure(ctx, streamv1connect.StreamServiceSetCapsulePinProcedure, scope); err != nil {
				return nil, err
			}
		}
	}
	sum, found, err := eng.FlightRecorder().SetPinned(id, req.Msg.GetPinned())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("update capsule pin: %w", err))
	}
	if !found {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("incident capsule %q not found", id))
	}
	recStats := eng.FlightRecorder().Stats()
	return connect.NewResponse(&streamv1.SetCapsulePinResponse{
		Capsule: streamCapsuleSummaryToProto(&sum),
		Stats:   streamFlightRecorderStatsToProto(&recStats),
	}), nil
}

// GetRolloutGuardian returns live canary-vs-baseline streaming rollout verdicts
// and multi-cluster promotion wave circuit-breakers filtered by RBAC scope.
func (s *StreamServer) GetRolloutGuardian(
	ctx context.Context,
	_ *connect.Request[streamv1.GetRolloutGuardianRequest],
) (*connect.Response[streamv1.GetRolloutGuardianResponse], error) {
	eng := s.ensureStreamEngine()
	viewer := s.newStreamViewer()
	return connect.NewResponse(&streamv1.GetRolloutGuardianResponse{
		RolloutGuards: s.filterRolloutGuardsWithViewer(ctx, viewer, eng.RolloutGuardian().Active()),
		WaveBreakers:  s.filterWaveBreakersWithViewer(ctx, viewer, eng.WaveBreakers().List()),
	}), nil
}

// StartRolloutGuard opens or updates a live canary-vs-baseline streaming guard.
func (s *StreamServer) StartRolloutGuard(
	ctx context.Context,
	req *connect.Request[streamv1.StartRolloutGuardRequest],
) (*connect.Response[streamv1.StartRolloutGuardResponse], error) {
	msg := req.Msg
	ns := strings.TrimSpace(msg.GetNamespace())
	app := strings.TrimSpace(msg.GetApplication())
	rolloutName := strings.TrimSpace(msg.GetRolloutName())
	if ns == "" || (app == "" && rolloutName == "") {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("namespace and application or rollout_name are required"))
	}
	if err := s.authorizeStreamProcedure(ctx, streamv1connect.StreamServiceStartRolloutGuardProcedure, newStreamScope(ns, app)); err != nil {
		return nil, err
	}
	var ttl time.Duration
	if sec := msg.GetTtlSeconds(); sec > 0 {
		ttl = time.Duration(min(sec, 7200)) * time.Second
	}
	status := s.ensureStreamEngine().RolloutGuardian().StartWatch(&stream.RolloutWatchRequest{
		Cluster:        strings.TrimSpace(msg.GetCluster()),
		Namespace:      ns,
		RolloutName:    rolloutName,
		Application:    app,
		CanaryRevision: strings.TrimSpace(msg.GetCanaryRevision()),
		CanarySelector: strings.TrimSpace(msg.GetCanarySelector()),
		StableSelector: strings.TrimSpace(msg.GetStableSelector()),
		CanaryWeight:   msg.GetCanaryWeight(),
		TTL:            ttl,
	})
	return connect.NewResponse(&streamv1.StartRolloutGuardResponse{
		Guard: streamRolloutGuardToProto(&status),
	}), nil
}

// OverrideWaveBreaker trips a manual promotion wave breaker or resets/clears a
// tripped breaker with an auditable operator identity and reason.
func (s *StreamServer) OverrideWaveBreaker(
	ctx context.Context,
	req *connect.Request[streamv1.OverrideWaveBreakerRequest],
) (*connect.Response[streamv1.OverrideWaveBreakerResponse], error) {
	msg := req.Msg
	ns := strings.TrimSpace(msg.GetNamespace())
	if err := s.authorizeStreamProcedure(ctx, streamv1connect.StreamServiceOverrideWaveBreakerProcedure, newStreamScope(ns, msg.GetApplication())); err != nil {
		return nil, err
	}
	eng := s.ensureStreamEngine()
	if msg.GetTrip() {
		clusters := eng.Stats().ObservedClusters
		wb := eng.WaveBreakers().ManualTrip(ns, strings.TrimSpace(msg.GetApplication()), strings.TrimSpace(msg.GetPipeline()), strings.TrimSpace(msg.GetReason()), clusters)
		return connect.NewResponse(&streamv1.OverrideWaveBreakerResponse{Breaker: streamWaveBreakerToProto(&wb)}), nil
	}
	id := strings.TrimSpace(msg.GetBreakerId())
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("breaker_id is required to reset a wave circuit-breaker"))
	}
	if err := s.authorizeBreakerReset(ctx, eng.WaveBreakers().List(), id); err != nil {
		return nil, err
	}
	actor := "operator"
	if p := auth.PrincipalFromContext(ctx); p != nil && p.Subject != "" {
		actor = p.Subject
	}
	wb, ok := eng.WaveBreakers().Reset(id, actor, strings.TrimSpace(msg.GetReason()))
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("wave breaker %q not found", id))
	}
	return connect.NewResponse(&streamv1.OverrideWaveBreakerResponse{Breaker: streamWaveBreakerToProto(&wb)}), nil
}

// authorizeBreakerReset authorizes a reset where the breaker is, whatever
// namespace and application the request names.
func (s *StreamServer) authorizeBreakerReset(ctx context.Context, breakers []stream.WaveBreaker, id string) error {
	for i := range breakers {
		if breakers[i].ID != id {
			continue
		}
		scope := newStreamScope(breakers[i].Namespace, breakers[i].Application)
		if err := s.authorizeStreamProcedure(ctx, streamv1connect.StreamServiceOverrideWaveBreakerProcedure, scope); err != nil {
			return err
		}
	}
	return nil
}

// ListRecordingTriggers returns configured CEL-based recording trigger rules
// scoped to the caller's authorized namespaces and optional query filters.
func (s *StreamServer) ListRecordingTriggers(
	ctx context.Context,
	req *connect.Request[streamv1.ListRecordingTriggersRequest],
) (*connect.Response[streamv1.ListRecordingTriggersResponse], error) {
	rules := s.ensureStreamEngine().RecordingTriggers().List()
	var msg *streamv1.ListRecordingTriggersRequest
	if req != nil {
		msg = req.Msg
	}
	cluster := strings.TrimSpace(msg.GetCluster())
	ns := strings.TrimSpace(msg.GetNamespace())
	app := strings.TrimSpace(msg.GetApplication())
	out := make([]*streamv1.RecordingTriggerRule, 0, len(rules))
	viewer := s.newStreamViewer()
	for i := range rules {
		r := &rules[i]
		if !viewer.canSee(ctx, r.Namespace, r.Application) {
			continue
		}
		if !matchesTriggerListFilter(r, cluster, ns, app) {
			continue
		}
		out = append(out, streamRecordingTriggerToProto(r))
	}
	return connect.NewResponse(&streamv1.ListRecordingTriggersResponse{Triggers: out}), nil
}

func matchesTriggerListFilter(r *stream.RecordingTriggerRule, cluster, ns, app string) bool {
	if cluster != "" && r.Cluster != "" && !strings.EqualFold(r.Cluster, cluster) {
		return false
	}
	if ns != "" && r.Namespace != "" && !strings.EqualFold(r.Namespace, ns) {
		return false
	}
	if app != "" && r.Application != "" && !strings.EqualFold(r.Application, app) {
		return false
	}
	return true
}

// UpsertRecordingTrigger compiles and persists a CEL recording trigger rule.
func (s *StreamServer) UpsertRecordingTrigger(
	ctx context.Context,
	req *connect.Request[streamv1.UpsertRecordingTriggerRequest],
) (*connect.Response[streamv1.UpsertRecordingTriggerResponse], error) {
	protoRule := req.Msg.GetTrigger()
	if protoRule == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("trigger is required"))
	}
	eng := s.ensureStreamEngine()
	if err := s.authorizeTriggerWrite(ctx, eng, protoRule.GetId(), newStreamScope(protoRule.GetNamespace(), protoRule.GetApplication()), streamv1connect.StreamServiceUpsertRecordingTriggerProcedure); err != nil {
		return nil, err
	}
	saved, err := eng.RecordingTriggers().Upsert(protoRecordingTriggerToStream(protoRule))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return connect.NewResponse(&streamv1.UpsertRecordingTriggerResponse{
		Trigger: streamRecordingTriggerToProto(&saved),
	}), nil
}

// DeleteRecordingTrigger removes a CEL recording trigger rule by ID.
func (s *StreamServer) DeleteRecordingTrigger(
	ctx context.Context,
	req *connect.Request[streamv1.DeleteRecordingTriggerRequest],
) (*connect.Response[streamv1.DeleteRecordingTriggerResponse], error) {
	id := strings.TrimSpace(req.Msg.GetTriggerId())
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("trigger_id is required"))
	}
	eng := s.ensureStreamEngine()
	if err := s.authorizeTriggerWrite(ctx, eng, id, streamScope{}, streamv1connect.StreamServiceDeleteRecordingTriggerProcedure); err != nil {
		return nil, err
	}
	deleted := eng.RecordingTriggers().Delete(id)
	if !deleted {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("recording trigger %q not found", id))
	}
	return connect.NewResponse(&streamv1.DeleteRecordingTriggerResponse{Deleted: true}), nil
}

// authorizeTriggerWrite authorizes a change to a trigger both where it is now
// and where the request puts it.
func (s *StreamServer) authorizeTriggerWrite(ctx context.Context, eng *stream.Engine, id string, target streamScope, proc string) error {
	if err := s.authorizeStreamProcedure(ctx, proc, target); err != nil {
		return err
	}
	existing, ok := eng.RecordingTriggers().Get(strings.TrimSpace(id))
	if !ok {
		return nil
	}
	return s.authorizeStreamProcedure(ctx, proc, newStreamScope(existing.Namespace, existing.Application))
}

// TestRecordingTrigger validates a CEL expression and dry-run evaluates it
// against recent buffered Query Horizon records without opening captures.
func (s *StreamServer) TestRecordingTrigger(
	ctx context.Context,
	req *connect.Request[streamv1.TestRecordingTriggerRequest],
) (*connect.Response[streamv1.TestRecordingTriggerResponse], error) {
	msg := req.Msg
	ns := strings.TrimSpace(msg.GetNamespace())
	if !s.newStreamViewer().canSee(ctx, ns, msg.GetApplication()) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("permission denied for namespace"))
	}
	eng := s.ensureStreamEngine()
	res := eng.RecordingTriggers().Test(&stream.TriggerTestRequest{
		Expression:  msg.GetExpression(),
		Cluster:     strings.TrimSpace(msg.GetCluster()),
		Namespace:   ns,
		Application: strings.TrimSpace(msg.GetApplication()),
		Limit:       int(msg.GetLimit()),
	})
	var diag stream.CELSchemaDiagnostics
	if res.Valid {
		diag = eng.DiagnoseTriggerExpression(ctx, msg.GetExpression())
	}
	matchedProto := s.filterRecordsToProto(ctx, res.MatchedRecords)
	matchedCount := res.MatchedCount
	if s.authorizer != nil && len(matchedProto) < len(res.MatchedRecords) {
		matchedCount = len(matchedProto)
	}
	return connect.NewResponse(&streamv1.TestRecordingTriggerResponse{
		Valid:              res.Valid,
		Error:              res.Error,
		EvaluatedCount:     clampInt32(res.EvaluatedCount),
		MatchedCount:       clampInt32(matchedCount),
		EvalDurationMicros: res.EvalDurationMicros,
		MatchedRecords:     matchedProto,
		FastPathGuards:     diag.FastPathGuards,
		ReferencedKinds:    diag.ReferencedKinds,
		Warnings:           diag.Warnings,
		ResolvedResources:  streamResolvedKindsToProto(diag.ResolvedResources),
	}), nil
}

// GetRecordingTriggerSchema returns discovered cluster CRDs, built-in K8s
// kinds, telemetry signal schemas, and live observed Horizon runtime values
// filtered to the caller's authorized namespaces and optional query filters.
func (s *StreamServer) GetRecordingTriggerSchema(
	ctx context.Context,
	req *connect.Request[streamv1.GetRecordingTriggerSchemaRequest],
) (*connect.Response[streamv1.GetRecordingTriggerSchemaResponse], error) {
	var msg *streamv1.GetRecordingTriggerSchemaRequest
	if req != nil {
		msg = req.Msg
	}
	opts := stream.SchemaFilterOptions{}
	if msg != nil {
		opts = stream.SchemaFilterOptions{
			Kind:        msg.GetKind(),
			Category:    msg.GetCategory(),
			Search:      msg.GetSearch(),
			FieldSearch: msg.GetFieldSearch(),
			OmitFields:  msg.GetOmitFields(),
		}
	}
	snap := s.ensureStreamEngine().SchemaCatalog().SnapshotFiltered(ctx, msg.GetRefresh(), opts)
	protoResp := streamTriggerSchemaToProto(&snap)
	s.filterSchemaResponseNamespaces(ctx, protoResp)
	return connect.NewResponse(protoResp), nil
}

func (s *StreamServer) filterSchemaResponseNamespaces(ctx context.Context, resp *streamv1.GetRecordingTriggerSchemaResponse) {
	values := resp.GetRuntimeValues()
	if s.authorizer == nil || values == nil {
		return
	}
	viewer := s.newStreamViewer()
	values.Applications = slices.DeleteFunc(values.GetApplications(), func(app string) bool { return !viewer.canSeeAny(ctx, values.GetNamespaces(), app) })
	values.Namespaces = slices.DeleteFunc(values.GetNamespaces(), func(ns string) bool { return !viewer.canSee(ctx, ns, "") })
}

// ListSavedQueries returns reusable named stream filters/views authorized for
// the caller, with optional tag, pinned_only, and search filtering.
func (s *StreamServer) ListSavedQueries(
	ctx context.Context,
	req *connect.Request[streamv1.ListSavedQueriesRequest],
) (*connect.Response[streamv1.ListSavedQueriesResponse], error) {
	var msg *streamv1.ListSavedQueriesRequest
	if req != nil {
		msg = req.Msg
	}
	tagFilter := strings.ToLower(strings.TrimSpace(msg.GetTag()))
	searchFilter := strings.ToLower(strings.TrimSpace(msg.GetSearch()))
	pinnedOnly := msg.GetPinnedOnly()

	all := s.ensureStreamEngine().SavedQueries().List()
	matched := make([]stream.SavedStreamQuery, 0, len(all))
	for i := range all {
		q := &all[i]
		if pinnedOnly && !q.Pinned {
			continue
		}
		if tagFilter != "" && !savedQueryHasTag(q.Tags, tagFilter) {
			continue
		}
		if searchFilter != "" && !savedQueryMatchesSearch(q, searchFilter) {
			continue
		}
		matched = append(matched, *q)
	}
	return connect.NewResponse(&streamv1.ListSavedQueriesResponse{
		Queries: s.filterSavedQueriesToProto(ctx, matched),
	}), nil
}

// UpsertSavedQuery validates, authorizes, and saves a reusable stream query.
func (s *StreamServer) UpsertSavedQuery(
	ctx context.Context,
	req *connect.Request[streamv1.UpsertSavedQueryRequest],
) (*connect.Response[streamv1.UpsertSavedQueryResponse], error) {
	if req == nil || req.Msg == nil || req.Msg.GetQuery() == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("query is required"))
	}
	q := protoToSavedQuery(req.Msg.GetQuery())
	if err := s.authorizeSavedQueryWrite(ctx, q.Filter.Namespaces, streamv1connect.StreamServiceUpsertSavedQueryProcedure); err != nil {
		return nil, err
	}
	store := s.ensureStreamEngine().SavedQueries()
	if err := s.authorizeExistingSavedQueryWrite(ctx, store, q.ID, streamv1connect.StreamServiceUpsertSavedQueryProcedure); err != nil {
		return nil, err
	}
	if q.CreatedBy == "" {
		if p := auth.PrincipalFromContext(ctx); p != nil {
			q.CreatedBy = firstNonEmptyStr(p.Email, p.Name, p.Subject)
		}
	}
	saved, err := store.Upsert(&q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return connect.NewResponse(&streamv1.UpsertSavedQueryResponse{
		Query: streamSavedQueryToProto(&saved),
	}), nil
}

func (s *StreamServer) authorizeExistingSavedQueryWrite(ctx context.Context, store *stream.SavedQueryStore, id, proc string) error {
	if id == "" {
		return nil
	}
	if existing, ok := store.Get(id); ok {
		return s.authorizeSavedQueryWrite(ctx, existing.Filter.Namespaces, proc)
	}
	return nil
}

// DeleteSavedQuery removes a reusable saved stream query by ID.
func (s *StreamServer) DeleteSavedQuery(
	ctx context.Context,
	req *connect.Request[streamv1.DeleteSavedQueryRequest],
) (*connect.Response[streamv1.DeleteSavedQueryResponse], error) {
	id := strings.TrimSpace(req.Msg.GetQueryId())
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("query_id is required"))
	}
	store := s.ensureStreamEngine().SavedQueries()
	if existing, ok := store.Get(id); ok {
		if err := s.authorizeSavedQueryWrite(ctx, existing.Filter.Namespaces, streamv1connect.StreamServiceDeleteSavedQueryProcedure); err != nil {
			return nil, err
		}
	}
	return connect.NewResponse(&streamv1.DeleteSavedQueryResponse{
		Deleted: store.Delete(id),
	}), nil
}

// TailStream performs a bounded, cursor-resumable live stream read (supporting
// saved_query_id and inline filter overrides) over a unary RPC so MCP agents,
// CLI tailers, and stateless HTTP clients can stream live events reliably.
func (s *StreamServer) TailStream(
	ctx context.Context,
	req *connect.Request[streamv1.TailStreamRequest],
) (*connect.Response[streamv1.TailStreamResponse], error) {
	var msg *streamv1.TailStreamRequest
	if req != nil {
		msg = req.Msg
	}
	eng := s.ensureStreamEngine()
	override := protoFilterToStream(msg.GetFilter())
	filter, _, err := eng.PeekEffectiveFilter(msg.GetSavedQueryId(), &override)
	if err != nil {
		if errors.Is(err, stream.ErrSavedQueryNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if authErr := s.authorizeReadNamespaces(ctx, filterNamespaceList(&filter)); authErr != nil {
		return nil, authErr
	}
	release, ok := s.acquireWatchStream(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeResourceExhausted,
			fmt.Errorf("too many live streams are open for this caller (limit %d)", s.logStreamLimitOrDefault()))
	}
	defer release()

	waitSec := msg.GetWaitSeconds()
	if waitSec < 0 {
		waitSec = 0
	}
	if waitSec > 25 {
		waitSec = 25
	}
	tailRes, err := eng.Tail(ctx, &stream.TailRequest{
		SavedQueryID:    strings.TrimSpace(msg.GetSavedQueryId()),
		Filter:          &override,
		AfterSequence:   msg.GetAfterSequence(),
		Wait:            time.Duration(waitSec) * time.Second,
		MaxRecords:      int(msg.GetMaxRecords()),
		IncludeSnapshot: msg.GetIncludeSnapshot(),
	})
	if err != nil {
		if errors.Is(err, stream.ErrSavedQueryNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	viewer := s.newStreamViewer()
	return connect.NewResponse(&streamv1.TailStreamResponse{
		Records:        s.filterRecordsWithViewer(ctx, viewer, tailRes.Records),
		Anomalies:      s.filterAnomaliesWithViewer(ctx, viewer, tailRes.Anomalies),
		NextSequence:   tailRes.NextSequence,
		OldestSequence: tailRes.OldestSequence,
		ResyncRequired: tailRes.ResyncRequired,
		WaitedMs:       tailRes.WaitedMs,
		DroppedCount:   tailRes.DroppedCount,
		SavedQuery:     streamSavedQueryToProto(tailRes.SavedQuery),
		EffectiveQuery: tailRes.EffectiveQuery,
		Horizon:        s.filterHorizonStatsWithViewer(ctx, viewer, &tailRes.HorizonStats),
	}), nil
}

func (s *StreamServer) authorizeReadNamespaces(ctx context.Context, namespaces []string) error {
	if s.authorizer == nil {
		return nil
	}
	for _, ns := range namespaces {
		if !s.canSeeStreamNamespace(ctx, ns) {
			return connect.NewError(connect.CodePermissionDenied, fmt.Errorf("permission denied for namespace %q", ns))
		}
	}
	return nil
}

func (s *StreamServer) authorizeSavedQueryWrite(ctx context.Context, namespaces []string, proc string) error {
	if s.authorizer == nil {
		return nil
	}
	action, resource := auth.ActionFor(proc)
	checked := 0
	for _, ns := range namespaces {
		clean := strings.TrimSpace(ns)
		if clean == "" {
			continue
		}
		checked++
		if err := s.authorizeProject(ctx, action, resource, clean, ""); err != nil {
			return streamAuthzError(err)
		}
	}
	if checked == 0 {
		// An unscoped (cluster-wide) saved query affects every namespace, so it
		// requires install-wide write authorization rather than silently passing.
		if err := s.authorizeProject(ctx, action, resource, "", ""); err != nil {
			return streamAuthzError(err)
		}
	}
	return nil
}

func (s *StreamServer) filterSavedQueriesToProto(ctx context.Context, queries []stream.SavedStreamQuery) []*streamv1.SavedStreamQuery {
	if len(queries) == 0 {
		return nil
	}
	out := make([]*streamv1.SavedStreamQuery, 0, len(queries))
	for i := range queries {
		if !s.canSeeAllNamespaces(ctx, queries[i].Filter.Namespaces) {
			continue
		}
		out = append(out, streamSavedQueryToProto(&queries[i]))
	}
	return out
}

func (s *StreamServer) canSeeAllNamespaces(ctx context.Context, namespaces []string) bool {
	if s.authorizer == nil || len(namespaces) == 0 {
		return true
	}
	for _, ns := range namespaces {
		if !s.canSeeStreamNamespace(ctx, ns) {
			return false
		}
	}
	return true
}

func filterNamespaceList(f *stream.Filter) []string {
	if f == nil || len(f.Namespaces) == 0 {
		return nil
	}
	out := make([]string, 0, len(f.Namespaces))
	for ns, ok := range f.Namespaces {
		if ok && strings.TrimSpace(ns) != "" {
			out = append(out, strings.TrimSpace(ns))
		}
	}
	return out
}

func savedQueryHasTag(tags []string, want string) bool {
	for _, t := range tags {
		if strings.EqualFold(t, want) {
			return true
		}
	}
	return false
}

func savedQueryMatchesSearch(q *stream.SavedStreamQuery, needle string) bool {
	if strings.Contains(strings.ToLower(q.ID), needle) ||
		strings.Contains(strings.ToLower(q.Name), needle) ||
		strings.Contains(strings.ToLower(q.Description), needle) ||
		strings.Contains(strings.ToLower(q.Filter.Search), needle) {
		return true
	}
	for _, tag := range q.Tags {
		if strings.Contains(strings.ToLower(tag), needle) {
			return true
		}
	}
	for _, kind := range q.Filter.Kinds {
		if strings.Contains(strings.ToLower(kind), needle) {
			return true
		}
	}
	return false
}

func (s *StreamServer) acquireWatchStream(ctx context.Context) (func(), bool) {
	subject := ""
	if p := auth.PrincipalFromContext(ctx); p != nil {
		subject = p.Subject
	}
	return s.watchStreams.acquire(subject, s.logStreamLimitOrDefault())
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func (s *StreamServer) ensureStreamEngine() *stream.Engine {
	s.streamEngineOnce.Do(func() {
		if s.streamEngine == nil {
			s.streamEngine = stream.NewEngine(nil)
		}
	})
	return s.streamEngine
}

func (s *StreamServer) authorizeStreamNamespaces(ctx context.Context, namespaces []string, proc string) error {
	if s.authorizer == nil {
		return nil
	}
	if auth.PrincipalFromContext(ctx) == nil || auth.StreamReauthenticatorFromContext(ctx) == nil {
		return connect.NewError(connect.CodeUnauthenticated, auth.ErrUnauthenticated)
	}
	action, resource := auth.ActionFor(proc)
	for _, ns := range namespaces {
		clean := strings.TrimSpace(ns)
		if clean == "" {
			continue
		}
		// Each record is checked on its own before it is sent.
		if err := s.authorizeProject(auth.WithFirstCheck(ctx), action, resource, clean, ""); err != nil {
			return streamAuthzError(err)
		}
	}
	return nil
}

func (s *StreamServer) recheckStreamAuth(ctx context.Context, namespaces []string) error {
	if s.authorizer == nil {
		return nil
	}
	reauth := auth.StreamReauthenticatorFromContext(ctx)
	if reauth == nil {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("stream has no re-authenticator"))
	}
	principal, err := reauth(ctx)
	if err != nil {
		return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("stream re-authentication: %w", err))
	}
	ctx = auth.WithPrincipal(ctx, principal)
	action, resource := auth.ActionFor(streamv1connect.StreamServiceWatchStreamProcedure)
	for _, ns := range namespaces {
		clean := strings.TrimSpace(ns)
		if clean == "" {
			continue
		}
		// Each record is checked on its own before it is sent.
		if err := s.authorizeProject(auth.WithFirstCheck(ctx), action, resource, clean, ""); err != nil {
			return streamAuthzError(err)
		}
	}
	return nil
}

func (s *StreamServer) canSeeStreamNamespace(ctx context.Context, namespace string) bool {
	if s.authorizer == nil || namespace == "" {
		return true
	}
	return s.authorizeProject(ctx, auth.ActionRead, auth.ResourceApplications, namespace, "") == nil
}

// watchViewer is a streamViewer that forgets its answers each time the stream's
// caller is checked again.
type watchViewer struct {
	*streamViewer
	epoch uint64
}

func (v *watchViewer) canSee(ctx context.Context, epoch *atomic.Uint64, entity *stream.EntityKey) bool {
	if epoch != nil {
		if current := epoch.Load(); current != v.epoch {
			v.forget()
			v.epoch = current
		}
	}
	return v.streamViewer.canSee(ctx, entity.Namespace, entity.Application)
}

func (s *StreamServer) runWatchStreamLoop(
	ctx context.Context,
	eng *stream.Engine,
	sub *stream.Subscription,
	query *stream.CompiledQuery,
	heartbeat time.Duration,
	authEpoch *atomic.Uint64,
	sink streamResponseSink,
) error {
	lastSeq, err := s.sendStreamHandshakeAndReplay(ctx, eng, sub, sink)
	if err != nil {
		return err
	}

	hbTicker := time.NewTicker(heartbeat)
	defer hbTicker.Stop()
	telTicker := time.NewTicker(streamTelemetryInterval)
	defer telTicker.Stop()
	flushTicker := time.NewTicker(streamBatchFlushInterval)
	defer flushTicker.Stop()

	viewer := &watchViewer{streamViewer: s.newStreamViewer()}
	batch := make([]*streamv1.StreamRecord, 0, streamBatchMaxSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := sink.Send(&streamv1.WatchStreamResponse{
			Payload: &streamv1.WatchStreamResponse_Batch{
				Batch: &streamv1.StreamRecordBatch{
					Records:        batch,
					LatestSequence: lastSeq,
				},
			},
		})
		batch = make([]*streamv1.StreamRecord, 0, streamBatchMaxSize)
		if err != nil {
			return fmt.Errorf("send stream record batch: %w", err)
		}
		return nil
	}

	for {
		done, loopErr := s.stepWatchStream(ctx, eng, sub, query, hbTicker.C, telTicker.C, flushTicker.C, &batch, &lastSeq, viewer, authEpoch, flush, sink)
		if loopErr != nil || done {
			return loopErr
		}
	}
}

func flushAndRun(flush, next func() error) (bool, error) {
	if err := flush(); err != nil {
		return true, err
	}
	return false, next()
}

func (s *StreamServer) stepWatchStream(
	ctx context.Context,
	eng *stream.Engine,
	sub *stream.Subscription,
	query *stream.CompiledQuery,
	hbC, telC, flushC <-chan time.Time,
	batch *[]*streamv1.StreamRecord,
	lastSeq *uint64,
	viewer *watchViewer,
	authEpoch *atomic.Uint64,
	flush func() error,
	sink streamResponseSink,
) (done bool, err error) {
	select {
	case <-ctx.Done():
		return true, nil
	case <-sub.Overflow:
		return flushAndRun(flush, func() error { return s.sendStreamHeartbeat(sink, *lastSeq, true) })
	case <-hbC:
		return flushAndRun(flush, func() error { return s.sendStreamHeartbeat(sink, *lastSeq, false) })
	case <-telC:
		return flushAndRun(flush, func() error { return s.sendFocusTelemetry(ctx, eng, query, sink) })
	case <-flushC:
		return false, flush()
	case anom, ok := <-sub.Anomalies:
		if !ok {
			return true, flush()
		}
		return flushAndRun(flush, func() error { return s.maybeSendAnomaly(ctx, viewer, authEpoch, &anom, sink) })
	case rec, ok := <-sub.Records:
		if !ok {
			return true, flush()
		}
		return s.enqueueStreamRecord(ctx, &rec, batch, lastSeq, viewer, authEpoch, flush)
	}
}

func (s *StreamServer) enqueueStreamRecord(
	ctx context.Context,
	rec *stream.Record,
	batch *[]*streamv1.StreamRecord,
	lastSeq *uint64,
	viewer *watchViewer,
	authEpoch *atomic.Uint64,
	flush func() error,
) (bool, error) {
	if rec.Sequence > 0 && rec.Sequence <= *lastSeq {
		return false, nil
	}
	if rec.Sequence > *lastSeq {
		*lastSeq = rec.Sequence
	}
	if !viewer.canSee(ctx, authEpoch, &rec.Entity) {
		return false, nil
	}
	*batch = append(*batch, streamRecordToProto(rec))
	if len(*batch) >= streamBatchMaxSize {
		if err := flush(); err != nil {
			return true, err
		}
	}
	return false, nil
}

func (s *StreamServer) sendStreamHandshakeAndReplay(
	ctx context.Context,
	eng *stream.Engine,
	sub *stream.Subscription,
	sink streamResponseSink,
) (uint64, error) {
	recStats := eng.FlightRecorder().Stats()
	contagions := eng.Contagion().Active()
	capsules := eng.FlightRecorder().List(nil, 24)
	viewer := s.newStreamViewer()
	if err := sink.Send(&streamv1.WatchStreamResponse{
		Payload: &streamv1.WatchStreamResponse_Handshake{
			Handshake: &streamv1.StreamHandshake{
				CurrentSequence:   sub.CurrentSeq,
				OldestSequence:    sub.OldestSeq,
				ResyncRequired:    sub.ResyncRequired,
				Horizon:           s.filterHorizonStatsWithViewer(ctx, viewer, &sub.HorizonStats),
				FocusTargets:      s.filterFocusTargetsWithViewer(ctx, viewer, sub.FocusTargets),
				Anomalies:         s.filterAnomaliesWithViewer(ctx, viewer, sub.ActiveAnom),
				SnapshotRecords:   s.filterRecordsWithViewer(ctx, viewer, sub.Snapshot),
				RecorderStats:     streamFlightRecorderStatsToProto(&recStats),
				Contagions:        s.filterContagionsWithViewer(ctx, viewer, contagions),
				Capsules:          s.filterCapsulesWithViewer(ctx, viewer, capsules),
				RolloutGuards:     s.filterRolloutGuardsWithViewer(ctx, viewer, eng.RolloutGuardian().Active()),
				WaveBreakers:      s.filterWaveBreakersWithViewer(ctx, viewer, eng.WaveBreakers().List()),
				RecordingTriggers: s.filterRecordingTriggersWithViewer(ctx, viewer, eng.RecordingTriggers().List()),
				SavedQueries:      s.filterSavedQueriesToProto(ctx, eng.SavedQueries().List()),
			},
		},
	}); err != nil {
		return sub.CurrentSeq, fmt.Errorf("send stream handshake: %w", err)
	}

	lastSeq := sub.CurrentSeq
	if len(sub.Replayed) == 0 {
		return lastSeq, nil
	}
	replayed := s.filterRecordsWithViewer(ctx, viewer, sub.Replayed)
	if len(replayed) == 0 {
		return lastSeq, nil
	}
	for _, r := range replayed {
		if r.GetSequence() > lastSeq {
			lastSeq = r.GetSequence()
		}
	}
	if err := sink.Send(&streamv1.WatchStreamResponse{
		Payload: &streamv1.WatchStreamResponse_Batch{
			Batch: &streamv1.StreamRecordBatch{
				Records:        replayed,
				LatestSequence: lastSeq,
			},
		},
	}); err != nil {
		return lastSeq, fmt.Errorf("send stream replay batch: %w", err)
	}
	return lastSeq, nil
}

func (s *StreamServer) sendStreamHeartbeat(sink streamResponseSink, seq uint64, resync bool) error {
	if err := sink.Send(&streamv1.WatchStreamResponse{
		Payload: &streamv1.WatchStreamResponse_Heartbeat{
			Heartbeat: &streamv1.StreamHeartbeat{
				Sequence:       seq,
				TimestampMs:    s.now().UnixMilli(),
				ResyncRequired: resync,
			},
		},
	}); err != nil {
		return fmt.Errorf("send stream heartbeat: %w", err)
	}
	return nil
}

func (s *StreamServer) sendFocusTelemetry(
	ctx context.Context,
	eng *stream.Engine,
	query *stream.CompiledQuery,
	sink streamResponseSink,
) error {
	stats := eng.Stats()
	targets := eng.FocusTargetsForQuery(query)
	recStats := eng.FlightRecorder().Stats()
	contagions := eng.Contagion().Active()
	capsules := eng.FlightRecorder().List(nil, 24)
	viewer := s.newStreamViewer()
	if err := sink.Send(&streamv1.WatchStreamResponse{
		Payload: &streamv1.WatchStreamResponse_Telemetry{
			Telemetry: &streamv1.FocusTelemetryUpdate{
				Horizon:           s.filterHorizonStatsWithViewer(ctx, viewer, &stats),
				FocusTargets:      s.filterFocusTargetsWithViewer(ctx, viewer, targets),
				RecorderStats:     streamFlightRecorderStatsToProto(&recStats),
				Contagions:        s.filterContagionsWithViewer(ctx, viewer, contagions),
				Capsules:          s.filterCapsulesWithViewer(ctx, viewer, capsules),
				RolloutGuards:     s.filterRolloutGuardsWithViewer(ctx, viewer, eng.RolloutGuardian().Active()),
				WaveBreakers:      s.filterWaveBreakersWithViewer(ctx, viewer, eng.WaveBreakers().List()),
				RecordingTriggers: s.filterRecordingTriggersWithViewer(ctx, viewer, eng.RecordingTriggers().List()),
				SavedQueries:      s.filterSavedQueriesToProto(ctx, eng.SavedQueries().List()),
			},
		},
	}); err != nil {
		return fmt.Errorf("send stream focus telemetry: %w", err)
	}
	return nil
}

func (s *StreamServer) filterHorizonStatsWithViewer(ctx context.Context, viewer *streamViewer, stats *stream.HorizonStats) *streamv1.HorizonStats {
	protoStats := streamHorizonStatsToProto(stats)
	if s.authorizer == nil || len(protoStats.GetObservedNamespaces()) == 0 {
		return protoStats
	}
	allowed := make([]string, 0, len(protoStats.GetObservedNamespaces()))
	for _, ns := range protoStats.GetObservedNamespaces() {
		if viewer.canSee(ctx, ns, "") {
			allowed = append(allowed, ns)
		}
	}
	protoStats.ObservedNamespaces = allowed
	return protoStats
}

func (s *StreamServer) maybeSendAnomaly(ctx context.Context, viewer *watchViewer, authEpoch *atomic.Uint64, ev *stream.AnomalyEvent, sink streamResponseSink) error {
	if !viewer.canSee(ctx, authEpoch, &ev.Entity) {
		return nil
	}
	if err := sink.Send(&streamv1.WatchStreamResponse{
		Payload: &streamv1.WatchStreamResponse_Anomaly{
			Anomaly: &streamv1.AnomalyEventUpdate{
				Event: streamAnomalyToProto(ev),
			},
		},
	}); err != nil {
		return fmt.Errorf("send stream anomaly update: %w", err)
	}
	return nil
}

func (s *StreamServer) filterRecordsToProto(ctx context.Context, records []stream.Record) []*streamv1.StreamRecord {
	return s.filterRecordsWithViewer(ctx, s.newStreamViewer(), records)
}

func (s *StreamServer) filterRecordsWithViewer(ctx context.Context, viewer *streamViewer, records []stream.Record) []*streamv1.StreamRecord {
	out := make([]*streamv1.StreamRecord, 0, len(records))
	for i := range records {
		if viewer.canSee(ctx, records[i].Entity.Namespace, records[i].Entity.Application) {
			out = append(out, streamRecordToProto(&records[i]))
		}
	}
	return out
}

func (s *StreamServer) filterAnomaliesWithViewer(ctx context.Context, viewer *streamViewer, anomalies []stream.AnomalyEvent) []*streamv1.AnomalyEvent {
	out := make([]*streamv1.AnomalyEvent, 0, len(anomalies))
	for i := range anomalies {
		if viewer.canSee(ctx, anomalies[i].Entity.Namespace, anomalies[i].Entity.Application) {
			out = append(out, streamAnomalyToProto(&anomalies[i]))
		}
	}
	return out
}

func (s *StreamServer) filterFocusTargetsWithViewer(ctx context.Context, viewer *streamViewer, targets []stream.FocusTarget) []*streamv1.FocusTarget {
	out := make([]*streamv1.FocusTarget, 0, len(targets))
	for i := range targets {
		if viewer.canSee(ctx, targets[i].Namespace, targets[i].Application) {
			out = append(out, streamFocusTargetToProto(&targets[i]))
		}
	}
	return out
}

func (s *StreamServer) filterCapsulesWithViewer(ctx context.Context, viewer *streamViewer, capsules []stream.IncidentCapsuleSummary) []*streamv1.IncidentCapsuleSummary {
	out := make([]*streamv1.IncidentCapsuleSummary, 0, len(capsules))
	for i := range capsules {
		if viewer.canSee(ctx, capsules[i].Entity.Namespace, capsules[i].Entity.Application) {
			out = append(out, streamCapsuleSummaryToProto(&capsules[i]))
		}
	}
	return out
}

// filterContagionsToProto leaves out the clusters, namespaces and applications
// of an alert the caller can't see, and an alert with nothing left.
func (s *StreamServer) filterContagionsToProto(ctx context.Context, alerts []stream.ContagionAlert) []*streamv1.ContagionAlert {
	return s.filterContagionsWithViewer(ctx, s.newStreamViewer(), alerts)
}

func (s *StreamServer) filterContagionsWithViewer(ctx context.Context, viewer *streamViewer, alerts []stream.ContagionAlert) []*streamv1.ContagionAlert {
	out := make([]*streamv1.ContagionAlert, 0, len(alerts))
	for i := range alerts {
		a := alerts[i].Clone()
		if s.authorizer != nil {
			a.AffectedClusters = slices.DeleteFunc(a.AffectedClusters, func(hit stream.ContagionClusterHit) bool {
				return !viewer.canSeeHit(ctx, &hit)
			})
			for j := range a.AffectedClusters {
				hit := &a.AffectedClusters[j]
				hit.Apps = slices.DeleteFunc(hit.Apps, func(app string) bool { return !viewer.canSeeAny(ctx, hit.Namespaces, app) })
				hit.Namespaces = slices.DeleteFunc(hit.Namespaces, func(ns string) bool { return !viewer.canSee(ctx, ns, "") })
			}
			if len(a.AffectedClusters) == 0 {
				continue
			}
		}
		out = append(out, streamContagionToProto(&a))
	}
	return out
}

func (s *StreamServer) filterRolloutGuardsWithViewer(ctx context.Context, viewer *streamViewer, guards []stream.RolloutGuardStatus) []*streamv1.RolloutGuardStatus {
	out := make([]*streamv1.RolloutGuardStatus, 0, len(guards))
	for i := range guards {
		if viewer.canSee(ctx, guards[i].Namespace, guards[i].Application) {
			out = append(out, streamRolloutGuardToProto(&guards[i]))
		}
	}
	return out
}

func (s *StreamServer) filterWaveBreakersWithViewer(ctx context.Context, viewer *streamViewer, breakers []stream.WaveBreaker) []*streamv1.WaveBreaker {
	out := make([]*streamv1.WaveBreaker, 0, len(breakers))
	for i := range breakers {
		if viewer.canSee(ctx, breakers[i].Namespace, breakers[i].Application) {
			out = append(out, streamWaveBreakerToProto(&breakers[i]))
		}
	}
	return out
}

func (s *StreamServer) filterRecordingTriggersWithViewer(ctx context.Context, viewer *streamViewer, triggers []stream.RecordingTriggerRule) []*streamv1.RecordingTriggerRule {
	out := make([]*streamv1.RecordingTriggerRule, 0, len(triggers))
	for i := range triggers {
		if viewer.canSee(ctx, triggers[i].Namespace, triggers[i].Application) {
			out = append(out, streamRecordingTriggerToProto(&triggers[i]))
		}
	}
	return out
}

func resolveSnapshotLimit(requested int32) int {
	if requested <= 0 {
		return defaultStreamSnapshotLimit
	}
	if requested > maxStreamSnapshotLimit {
		return maxStreamSnapshotLimit
	}
	return int(requested)
}
