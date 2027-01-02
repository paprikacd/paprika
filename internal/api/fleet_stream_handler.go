package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/events"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

const (
	defaultStreamHeartbeatInterval = 20 * time.Second
	minStreamHeartbeatSeconds      = 5
	maxStreamHeartbeatSeconds      = 60
)

type fleetEventSink interface {
	Send(*paprikav1.FleetEvent) error
}

type fleetStreamFilter struct {
	namespace  string
	eventTypes map[string]bool
	heartbeat  time.Duration
	afterSeq   uint64
}

// StreamFleetEvents opens an authorized, resumable, heartbeated server stream
// for live fleet updates. Every replayed and live event is filtered against the
// caller's namespace/project RBAC before leaving the server.
func (s *PaprikaServer) StreamFleetEvents(
	ctx context.Context,
	req *connect.Request[paprikav1.StreamFleetEventsRequest],
	stream *connect.ServerStream[paprikav1.FleetEvent],
) error {
	return s.streamFleetEvents(ctx, req, stream)
}

func (s *PaprikaServer) streamFleetEvents(
	ctx context.Context,
	req *connect.Request[paprikav1.StreamFleetEventsRequest],
	sink fleetEventSink,
) error {
	filter := s.parseFleetStreamFilter(req)
	if err := s.authorizeFleetStreamOpen(ctx, filter.namespace); err != nil {
		return err
	}
	release, ok := s.acquireFleetStream(ctx)
	if !ok {
		return connect.NewError(connect.CodeResourceExhausted,
			fmt.Errorf("too many fleet streams are open for this caller (limit %d)", s.logStreamLimitOrDefault()))
	}
	defer release()

	if s.broker == nil {
		if err := sink.Send(&paprikav1.FleetEvent{
			TimestampMs: s.now().UnixMilli(),
			Heartbeat:   true,
		}); err != nil {
			return fmt.Errorf("send fleet stream heartbeat: %w", err)
		}
		return nil
	}

	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()

	sub := s.broker.SubscribeSince(streamCtx, events.TopicDashboard, filter.afterSeq)
	if sub == nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("event broker is closed"))
	}
	defer sub.Close(context.WithoutCancel(ctx))

	stopRecheck := s.startFollowRecheck(ctx, cancelStream, func(checkCtx context.Context) error {
		return s.recheckFleetStream(checkCtx, filter.namespace)
	})

	forwardErr := s.runFleetStreamLoop(streamCtx, filter, sub, sink)
	if checkErr := stopRecheck(); checkErr != nil {
		return checkErr
	}
	return forwardErr
}

func (s *PaprikaServer) parseFleetStreamFilter(req *connect.Request[paprikav1.StreamFleetEventsRequest]) fleetStreamFilter {
	f := fleetStreamFilter{heartbeat: s.resolveHeartbeatInterval(0)}
	if req == nil || req.Msg == nil {
		return f
	}
	f.namespace = strings.TrimSpace(req.Msg.Namespace)
	f.afterSeq = req.Msg.AfterSequence
	f.heartbeat = s.resolveHeartbeatInterval(req.Msg.HeartbeatIntervalSeconds)
	if len(req.Msg.EventTypes) > 0 {
		f.eventTypes = make(map[string]bool, len(req.Msg.EventTypes))
		for _, t := range req.Msg.EventTypes {
			if clean := strings.ToLower(strings.TrimSpace(t)); clean != "" {
				f.eventTypes[clean] = true
			}
		}
	}
	return f
}

func (s *PaprikaServer) resolveHeartbeatInterval(requestedSeconds int32) time.Duration {
	if s.streamHeartbeatInterval > 0 {
		return s.streamHeartbeatInterval
	}
	if requestedSeconds <= 0 {
		return defaultStreamHeartbeatInterval
	}
	if requestedSeconds < minStreamHeartbeatSeconds {
		requestedSeconds = minStreamHeartbeatSeconds
	}
	if requestedSeconds > maxStreamHeartbeatSeconds {
		requestedSeconds = maxStreamHeartbeatSeconds
	}
	return time.Duration(requestedSeconds) * time.Second
}

func (s *PaprikaServer) acquireFleetStream(ctx context.Context) (func(), bool) {
	subject := ""
	if p := auth.PrincipalFromContext(ctx); p != nil {
		subject = p.Subject
	}
	return s.fleetStreams.acquire(subject, s.logStreamLimitOrDefault())
}

func (s *PaprikaServer) authorizeFleetStreamOpen(ctx context.Context, namespace string) error {
	if s.authorizer == nil {
		return nil
	}
	if auth.PrincipalFromContext(ctx) == nil || auth.StreamReauthenticatorFromContext(ctx) == nil {
		return connect.NewError(connect.CodeUnauthenticated, auth.ErrUnauthenticated)
	}
	if namespace != "" {
		action, resource := auth.ActionFor(v1connect.PaprikaServiceStreamFleetEventsProcedure)
		// Each event is checked on its own before it is sent.
		if err := s.authorizeProject(auth.WithFirstCheck(ctx), action, resource, namespace, ""); err != nil {
			return streamAuthzError(err)
		}
	}
	return nil
}

func (s *PaprikaServer) recheckFleetStream(ctx context.Context, namespace string) error {
	if s.authorizer == nil {
		return nil
	}
	reauth := auth.StreamReauthenticatorFromContext(ctx)
	if reauth == nil {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("fleet stream has no re-authenticator"))
	}
	principal, err := reauth(ctx)
	if err != nil {
		return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("fleet stream re-authentication: %w", err))
	}
	ctx = auth.WithPrincipal(ctx, principal)
	if namespace != "" {
		action, resource := auth.ActionFor(v1connect.PaprikaServiceStreamFleetEventsProcedure)
		// Each event is checked on its own before it is sent.
		if err := s.authorizeProject(auth.WithFirstCheck(ctx), action, resource, namespace, ""); err != nil {
			return streamAuthzError(err)
		}
	}
	return nil
}

func (s *PaprikaServer) sendFleetHandshakeAndReplay(
	ctx context.Context,
	filter fleetStreamFilter,
	sub *events.Subscription,
	sink fleetEventSink,
) (uint64, error) {
	lastSeq := filter.afterSeq
	// Initial handshake frame flushes proxy buffers immediately and delivers
	// the live sequence cursor + any replay-gap resync signal.
	if err := sink.Send(&paprikav1.FleetEvent{
		Sequence:       sub.CurrentSeq,
		TimestampMs:    s.now().UnixMilli(),
		Heartbeat:      true,
		ResyncRequired: sub.ResyncRequired,
	}); err != nil {
		return lastSeq, fmt.Errorf("send fleet stream handshake: %w", err)
	}

	for _, ev := range sub.Replayed {
		sentSeq, err := s.maybeSendFleetEvent(ctx, filter, ev, lastSeq, sink)
		if err != nil {
			return lastSeq, err
		}
		if sentSeq > lastSeq {
			lastSeq = sentSeq
		}
	}
	if sub.CurrentSeq > lastSeq {
		lastSeq = sub.CurrentSeq
	}
	return lastSeq, nil
}

func (s *PaprikaServer) sendFleetControlFrame(sink fleetEventSink, lastSeq uint64, resync bool) error {
	if err := sink.Send(&paprikav1.FleetEvent{
		Sequence:       lastSeq,
		TimestampMs:    s.now().UnixMilli(),
		Heartbeat:      true,
		ResyncRequired: resync,
	}); err != nil {
		return fmt.Errorf("send fleet control frame: %w", err)
	}
	return nil
}

func (s *PaprikaServer) stepFleetStream(
	ctx context.Context,
	filter fleetStreamFilter,
	sub *events.Subscription,
	tickerC <-chan time.Time,
	lastSeq uint64,
	sink fleetEventSink,
) (nextSeq uint64, done bool, err error) {
	select {
	case <-ctx.Done():
		return lastSeq, true, nil
	case <-sub.Overflow:
		return lastSeq, false, s.sendFleetControlFrame(sink, lastSeq, true)
	case <-tickerC:
		return lastSeq, false, s.sendFleetControlFrame(sink, lastSeq, false)
	case ev, ok := <-sub.Events:
		if !ok {
			return lastSeq, true, nil
		}
		sentSeq, sendErr := s.maybeSendFleetEvent(ctx, filter, ev, lastSeq, sink)
		if sendErr != nil {
			return lastSeq, true, sendErr
		}
		if sentSeq > lastSeq {
			lastSeq = sentSeq
		}
		return lastSeq, false, nil
	}
}

func (s *PaprikaServer) runFleetStreamLoop(
	ctx context.Context,
	filter fleetStreamFilter,
	sub *events.Subscription,
	sink fleetEventSink,
) error {
	lastSeq, err := s.sendFleetHandshakeAndReplay(ctx, filter, sub, sink)
	if err != nil {
		return err
	}

	ticker := time.NewTicker(filter.heartbeat)
	defer ticker.Stop()

	for {
		var done bool
		lastSeq, done, err = s.stepFleetStream(ctx, filter, sub, ticker.C, lastSeq, sink)
		if err != nil || done {
			return err
		}
	}
}

func (s *PaprikaServer) maybeSendFleetEvent(
	ctx context.Context,
	filter fleetStreamFilter,
	ev *events.Event,
	lastSeq uint64,
	sink fleetEventSink,
) (uint64, error) {
	if ev == nil || (ev.Seq > 0 && ev.Seq <= lastSeq) {
		return lastSeq, nil
	}
	// Short-circuit event type filtering before decoding JSON or allocating
	// the protobuf payload.
	if !matchesFleetEventType(filter.eventTypes, ev.Type) {
		return ev.Seq, nil
	}
	msg, auditPrincipal, auditValid := buildFleetEventProto(ev, s.now().UnixMilli())
	if filter.namespace != "" && msg.Namespace != filter.namespace {
		return ev.Seq, nil
	}
	if !s.canSeeFleetEvent(ctx, msg, auditPrincipal, auditValid) {
		return ev.Seq, nil
	}
	if err := sink.Send(msg); err != nil {
		return lastSeq, fmt.Errorf("send fleet event: %w", err)
	}
	return ev.Seq, nil
}

func matchesFleetEventType(allowed map[string]bool, eventType string) bool {
	if len(allowed) == 0 {
		return true
	}
	if allowed[eventType] {
		return true
	}
	return allowed[strings.ToLower(eventType)]
}

func (s *PaprikaServer) canSeeFleetEvent(
	ctx context.Context,
	msg *paprikav1.FleetEvent,
	auditPrincipal string,
	auditValid bool,
) bool {
	if s.authorizer == nil {
		return true
	}
	if msg.EventType == events.TypeAudit {
		return s.canSeeAuditEvent(ctx, msg.Namespace, auditPrincipal, auditValid)
	}
	res := fleetEventAuthResource(msg.EventType)
	if msg.EventType == events.TypeApplication && msg.Namespace != "" && msg.Name != "" && s.client != nil {
		var app pipelinesv1alpha1.Application
		if err := s.client.Get(ctx, client.ObjectKey{Namespace: msg.Namespace, Name: msg.Name}, &app); err == nil {
			return s.authorizeApplication(ctx, auth.ActionRead, &app) == nil
		}
	}
	return s.authorizeProject(ctx, auth.ActionRead, res, msg.Namespace, "") == nil
}

func (s *PaprikaServer) canSeeAuditEvent(ctx context.Context, namespace, auditPrincipal string, auditValid bool) bool {
	if !auditValid {
		return false
	}
	if p := auth.PrincipalFromContext(ctx); p != nil && auditPrincipal == p.Subject {
		return true
	}
	return s.authorizeProject(ctx, auth.ActionAdmin, auth.ResourceApplications, namespace, "") == nil
}

func fleetEventAuthResource(eventType string) auth.Resource {
	switch eventType {
	case events.TypeRelease:
		return auth.ResourceReleases
	case events.TypeRollout:
		return auth.ResourceRollouts
	case events.TypePipeline, events.TypePipelineArtifact:
		return auth.ResourcePipelines
	default:
		return auth.ResourceApplications
	}
}

func buildFleetEventProto(ev *events.Event, fallbackMs int64) (msg *paprikav1.FleetEvent, auditPrincipal string, auditValid bool) {
	tsMs := fallbackMs
	if !ev.Timestamp.IsZero() {
		tsMs = ev.Timestamp.UnixMilli()
	}
	out := &paprikav1.FleetEvent{
		Sequence:    ev.Seq,
		EventType:   ev.Type,
		TimestampMs: tsMs,
		PayloadJson: string(ev.Payload),
	}
	if ev.Type == events.TypeAudit {
		var ap events.AuditPayload
		if json.Unmarshal(ev.Payload, &ap) == nil {
			out.ResourceType = ap.Resource
			out.Namespace = ap.Namespace
			out.Name = ap.Name
			out.Reason = ap.Action
			out.Message = ap.Error
			return out, ap.Principal, true
		}
		return out, "", false
	}
	var payload events.EventPayload
	if json.Unmarshal(ev.Payload, &payload) == nil {
		out.ResourceType = payload.ResourceType
		out.Namespace = payload.Namespace
		out.Name = payload.Name
		out.Phase = payload.Phase
		out.PreviousPhase = payload.PreviousPhase
		out.Reason = payload.Reason
		out.Message = payload.Message
	}
	return out, "", false
}
