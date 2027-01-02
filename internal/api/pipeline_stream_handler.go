package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/events"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type pipelineEventSink interface {
	Send(*paprikav1.PipelineEvent) error
}

// StreamPipelineEvents opens an authorized server stream for one Pipeline's
// live DAG execution progress. It emits the current pipeline and step snapshot
// immediately and then forwards broker events for topic
// "pipeline/<namespace>/<name>" until the pipeline reaches a terminal phase,
// authorization changes, or the caller disconnects.
func (s *PaprikaServer) StreamPipelineEvents(
	ctx context.Context,
	req *connect.Request[paprikav1.StreamPipelineEventsRequest],
	stream *connect.ServerStream[paprikav1.PipelineEvent],
) error {
	return s.streamPipelineEvents(ctx, req, stream)
}

func (s *PaprikaServer) streamPipelineEvents(
	ctx context.Context,
	req *connect.Request[paprikav1.StreamPipelineEventsRequest],
	sink pipelineEventSink,
) error {
	pipeline, err := s.authorizePipelineStreamTarget(ctx, req)
	if err != nil {
		return err
	}
	release, ok := s.acquireLogStream(ctx)
	if !ok {
		return connect.NewError(connect.CodeResourceExhausted,
			fmt.Errorf("too many event streams are open for this caller (limit %d)", s.logStreamLimitOrDefault()))
	}
	defer release()

	// Subscribe before sending the initial snapshot so live events published
	// while the snapshot is in flight are buffered instead of dropped.
	ch, unsubscribe := s.subscribePipelineEvents(ctx, pipeline)
	defer unsubscribe()

	if err := s.sendInitialPipelineSnapshot(pipeline, sink); err != nil {
		return err
	}
	if ch == nil {
		return nil
	}

	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()

	key := client.ObjectKey{Namespace: pipeline.Namespace, Name: pipeline.Name}
	uid := pipeline.UID
	stopRecheck := s.startFollowRecheck(ctx, cancelStream, func(checkCtx context.Context) error {
		return s.recheckPipelineStream(checkCtx, key, uid)
	})

	forwardErr := s.forwardPipelineBrokerEvents(streamCtx, pipeline.Namespace, pipeline.Name, ch, sink)
	if checkErr := stopRecheck(); checkErr != nil {
		return checkErr
	}
	return forwardErr
}

func (s *PaprikaServer) subscribePipelineEvents(
	ctx context.Context,
	pipeline *pipelinesv1alpha1.Pipeline,
) (ch <-chan *events.Event, unsubscribe func()) {
	if checkTerminalPipelinePhase(pipeline.Status.Phase) || s.broker == nil {
		return nil, func() {}
	}
	topic := fmt.Sprintf("pipeline/%s/%s", pipeline.Namespace, pipeline.Name)
	ch = s.broker.Subscribe(ctx, topic)
	if ch == nil {
		return nil, func() {}
	}
	return ch, func() {
		s.broker.Unsubscribe(ctx, topic, ch)
	}
}

func parsePipelineStreamTarget(req *connect.Request[paprikav1.StreamPipelineEventsRequest]) (ns, name string, err error) {
	if req == nil || req.Msg == nil {
		return "", "", connect.NewError(connect.CodeInvalidArgument, errors.New("request is required"))
	}
	ns = strings.TrimSpace(req.Msg.Namespace)
	name = strings.TrimSpace(req.Msg.Name)
	if ns == "" || name == "" {
		return "", "", connect.NewError(connect.CodeInvalidArgument, errors.New("namespace and name are required"))
	}
	return ns, name, nil
}

func (s *PaprikaServer) authorizePipelineStreamTarget(
	ctx context.Context,
	req *connect.Request[paprikav1.StreamPipelineEventsRequest],
) (*pipelinesv1alpha1.Pipeline, error) {
	ns, name, err := parsePipelineStreamTarget(req)
	if err != nil {
		return nil, err
	}
	action, resource := auth.ActionFor(v1connect.PaprikaServiceStreamPipelineEventsProcedure)
	if s.authorizer != nil && auth.PrincipalFromContext(ctx) == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, auth.ErrUnauthenticated)
	}
	var pipeline pipelinesv1alpha1.Pipeline
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &pipeline); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("pipeline %s/%s not found", ns, name))
		}
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("getting pipeline: %w", err))
	}
	project := pipeline.GetLabels()[projectLabelKey]
	if project == "" {
		project = defaultProjectName
	}
	if err := s.authorizeProject(ctx, action, resource, pipeline.Namespace, project); err != nil {
		return nil, streamAuthzError(err)
	}
	return &pipeline, nil
}

func (s *PaprikaServer) recheckPipelineStream(ctx context.Context, key client.ObjectKey, uid types.UID) error {
	switch reauth := auth.StreamReauthenticatorFromContext(ctx); {
	case reauth != nil:
		principal, err := reauth(ctx)
		if err != nil {
			return connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("pipeline stream re-authentication: %w", err))
		}
		ctx = auth.WithPrincipal(ctx, principal)
	case s.authorizer != nil:
		return connect.NewError(connect.CodeUnauthenticated, errors.New("pipeline stream has no re-authenticator"))
	}
	var pipeline pipelinesv1alpha1.Pipeline
	if err := s.client.Get(ctx, key, &pipeline); err != nil {
		if apierrors.IsNotFound(err) {
			return connect.NewError(connect.CodeNotFound, fmt.Errorf("pipeline %s/%s no longer exists", key.Namespace, key.Name))
		}
		return connect.NewError(connect.CodeUnavailable, fmt.Errorf("re-reading pipeline: %w", err))
	}
	if pipeline.UID != uid {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("pipeline %s/%s was replaced", key.Namespace, key.Name))
	}
	if !s.authorizeProjectFromLabels(ctx, &pipeline, auth.ResourcePipelines) {
		return connect.NewError(connect.CodePermissionDenied, auth.ErrUnauthorized)
	}
	return nil
}

func (s *PaprikaServer) sendInitialPipelineSnapshot(pipeline *pipelinesv1alpha1.Pipeline, sink pipelineEventSink) error {
	nowMs := s.now().UnixMilli()
	if err := sink.Send(&paprikav1.PipelineEvent{
		PipelineName:      pipeline.Name,
		PipelineNamespace: pipeline.Namespace,
		PipelinePhase:     string(pipeline.Status.Phase),
		TimestampUnixMs:   nowMs,
	}); err != nil {
		return fmt.Errorf("send initial pipeline event: %w", err)
	}
	for _, st := range pipeline.Status.StepStatuses {
		ev := &paprikav1.PipelineEvent{
			PipelineName:      pipeline.Name,
			PipelineNamespace: pipeline.Namespace,
			PipelinePhase:     string(pipeline.Status.Phase),
			StepName:          st.Name,
			StepPhase:         string(st.Phase),
			TimestampUnixMs:   nowMs,
		}
		if st.StartedAt != nil {
			v := st.StartedAt.Unix()
			ev.StartedAt = &v
		}
		if st.CompletedAt != nil {
			v := st.CompletedAt.Unix()
			ev.CompletedAt = &v
		}
		if err := sink.Send(ev); err != nil {
			return fmt.Errorf("send initial step event: %w", err)
		}
	}
	return nil
}

func (s *PaprikaServer) sendPipelineBrokerEvent(
	raw *events.Event,
	namespace, name string,
	sink pipelineEventSink,
) (bool, error) {
	ev, terminal, ok := convertBrokerPipelineEvent(raw, namespace, name, s.now().UnixMilli())
	if !ok {
		return false, nil
	}
	if err := sink.Send(ev); err != nil {
		return false, fmt.Errorf("send live pipeline event: %w", err)
	}
	return terminal, nil
}

func (s *PaprikaServer) forwardPipelineBrokerEvents(
	ctx context.Context,
	namespace, name string,
	ch <-chan *events.Event,
	sink pipelineEventSink,
) error {
	ticker := time.NewTicker(s.resolveHeartbeatInterval(0))
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := sink.Send(&paprikav1.PipelineEvent{
				PipelineName:      name,
				PipelineNamespace: namespace,
				TimestampUnixMs:   s.now().UnixMilli(),
				Heartbeat:         true,
			}); err != nil {
				return fmt.Errorf("send pipeline heartbeat: %w", err)
			}
		case raw, ok := <-ch:
			if !ok {
				return nil
			}
			terminal, err := s.sendPipelineBrokerEvent(raw, namespace, name, sink)
			if err != nil || terminal {
				return err
			}
		}
	}
}

func convertBrokerPipelineEvent(
	raw *events.Event,
	namespace, pipelineName string,
	fallbackMs int64,
) (*paprikav1.PipelineEvent, bool, bool) {
	if raw == nil || raw.Type != events.TypePipeline {
		return nil, false, false
	}
	var payload events.EventPayload
	if err := json.Unmarshal(raw.Payload, &payload); err != nil {
		return nil, false, false
	}
	tsMs := fallbackMs
	if !raw.Timestamp.IsZero() {
		tsMs = raw.Timestamp.UnixMilli()
	}
	if payload.Name == "" || payload.Name == pipelineName {
		phase := payload.Phase
		return &paprikav1.PipelineEvent{
			PipelineName:      pipelineName,
			PipelineNamespace: namespace,
			PipelinePhase:     phase,
			TimestampUnixMs:   tsMs,
		}, checkTerminalPipelinePhase(pipelinesv1alpha1.PipelinePhase(phase)), true
	}
	return &paprikav1.PipelineEvent{
		PipelineName:      pipelineName,
		PipelineNamespace: namespace,
		StepName:          payload.Name,
		StepPhase:         payload.Phase,
		StartedAt:         payload.StartedAt,
		CompletedAt:       payload.CompletedAt,
		TimestampUnixMs:   tsMs,
	}, false, true
}
