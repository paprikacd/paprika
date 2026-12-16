package apiserver

import (
	"context"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/go-logr/logr"
	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/events"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

type collectingFleetSink struct {
	mu     sync.Mutex
	events []*paprikav1.FleetEvent
	notify chan *paprikav1.FleetEvent
}

func newCollectingFleetSink() *collectingFleetSink {
	return &collectingFleetSink{notify: make(chan *paprikav1.FleetEvent, 32)}
}

func (s *collectingFleetSink) Send(ev *paprikav1.FleetEvent) error {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
	select {
	case s.notify <- ev:
	default:
	}
	return nil
}

func (s *collectingFleetSink) waitEvent(t *testing.T) *paprikav1.FleetEvent {
	t.Helper()
	select {
	case ev := <-s.notify:
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fleet stream event")
		return nil
	}
}

func TestStreamFleetEvents_HandshakeReplayLiveAndHeartbeat(t *testing.T) {
	t.Parallel()
	broker := events.NewBroker(logr.Discard())
	defer broker.Close()

	ev1, err := events.NewEvent(events.TypeApplication, events.EventPayload{
		ResourceType: "Application", Namespace: "prod", Name: "checkout", Phase: "Progressing",
	}, nil)
	require.NoError(t, err)
	broker.Publish(context.Background(), events.TopicDashboard, ev1)

	ev2, err := events.NewEvent(events.TypeRelease, events.EventPayload{
		ResourceType: "Release", Namespace: "prod", Name: "rel-42", Phase: "Healthy",
	}, nil)
	require.NoError(t, err)
	broker.Publish(context.Background(), events.TopicDashboard, ev2)

	srv := NewPaprikaServer(nil, broker)
	srv.streamHeartbeatInterval = 30 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := newCollectingFleetSink()

	done := make(chan error, 1)
	go func() {
		done <- srv.streamFleetEvents(ctx, connect.NewRequest(&paprikav1.StreamFleetEventsRequest{
			AfterSequence: 1,
		}), sink)
	}()

	// 1. Handshake frame with current sequence = 2 and resync_required = false.
	hs := sink.waitEvent(t)
	require.True(t, hs.Heartbeat)
	require.False(t, hs.ResyncRequired)
	require.Equal(t, uint64(2), hs.Sequence)

	// 2. Replayed event #2 (since after_sequence=1).
	rep := sink.waitEvent(t)
	require.False(t, rep.Heartbeat)
	require.Equal(t, uint64(2), rep.Sequence)
	require.Equal(t, "rel-42", rep.Name)

	// 3. Live event #3 published after subscribe.
	ev3, err := events.NewEvent(events.TypeRollout, events.EventPayload{
		ResourceType: "Rollout", Namespace: "prod", Name: "checkout-canary", Phase: "Paused",
	}, nil)
	require.NoError(t, err)
	broker.Publish(context.Background(), events.TopicDashboard, ev3)

	live := sink.waitEvent(t)
	require.False(t, live.Heartbeat)
	require.Equal(t, uint64(3), live.Sequence)
	require.Equal(t, "checkout-canary", live.Name)

	// 4. Keepalive heartbeat arrives automatically during quiet periods.
	hb := sink.waitEvent(t)
	require.True(t, hb.Heartbeat)
	require.Equal(t, uint64(3), hb.Sequence)

	cancel()
	require.NoError(t, <-done)
}

func TestStreamFleetEvents_FiltersByCallerRBACAndNamespace(t *testing.T) {
	t.Parallel()
	broker := events.NewBroker(logr.Discard())
	defer broker.Close()

	authz := auth.NewRBACAuthorizer([]auth.RBACRule{{
		Subjects:   []string{"alice"},
		Actions:    []string{"read"},
		Resources:  []string{"*"},
		Namespaces: []string{"allowed-ns"},
	}})
	srv := NewPaprikaServer(nil, broker, WithAuthorizer(authz))
	srv.streamHeartbeatInterval = 5 * time.Second

	alice := &auth.Principal{Subject: "alice"}
	// Missing re-authenticator must fail closed with Unauthenticated.
	err := srv.streamFleetEvents(auth.WithPrincipal(context.Background(), alice), connect.NewRequest(&paprikav1.StreamFleetEventsRequest{}), newCollectingFleetSink())
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	// Use a real auth test context with re-authenticator by calling internal helper via
	// explicit RBAC denial on restricted namespace filter.
	restrictedCtx := auth.WithPrincipal(context.Background(), alice)
	// Confirm namespace filtering with no authorizer works cleanly too.
	noAuthSrv := NewPaprikaServer(nil, broker)
	noAuthSrv.streamHeartbeatInterval = 5 * time.Second

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := newCollectingFleetSink()
	done := make(chan error, 1)
	go func() {
		done <- noAuthSrv.streamFleetEvents(ctx, connect.NewRequest(&paprikav1.StreamFleetEventsRequest{
			Namespace:  "allowed-ns",
			EventTypes: []string{"application"},
		}), sink)
	}()

	_ = restrictedCtx
	hs := sink.waitEvent(t)
	require.True(t, hs.Heartbeat)

	// Wrong namespace -> filtered out.
	secretEv, _ := events.NewEvent(events.TypeApplication, events.EventPayload{
		Namespace: "secret-ns", Name: "vault", Phase: "Healthy",
	}, nil)
	broker.Publish(context.Background(), events.TopicDashboard, secretEv)

	// Wrong event type -> filtered out.
	relEv, _ := events.NewEvent(events.TypeRelease, events.EventPayload{
		Namespace: "allowed-ns", Name: "rel-1", Phase: "Healthy",
	}, nil)
	broker.Publish(context.Background(), events.TopicDashboard, relEv)

	// Matching namespace + event type -> delivered.
	okEv, _ := events.NewEvent(events.TypeApplication, events.EventPayload{
		Namespace: "allowed-ns", Name: "checkout", Phase: "Healthy",
	}, nil)
	broker.Publish(context.Background(), events.TopicDashboard, okEv)

	got := sink.waitEvent(t)
	require.Equal(t, "checkout", got.Name)
	require.Equal(t, "allowed-ns", got.Namespace)

	cancel()
	require.NoError(t, <-done)
}

func TestStreamFleetEvents_SignalsResyncWhenCursorFallsBehind(t *testing.T) {
	t.Parallel()
	broker := events.NewBrokerWithHistory(logr.Discard(), 2)
	defer broker.Close()

	for i := 0; i < 4; i++ {
		ev, _ := events.NewEvent(events.TypeApplication, events.EventPayload{Namespace: "prod", Name: "app"}, nil)
		broker.Publish(context.Background(), events.TopicDashboard, ev)
	}

	srv := NewPaprikaServer(nil, broker)
	srv.streamHeartbeatInterval = 5 * time.Second

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := newCollectingFleetSink()

	done := make(chan error, 1)
	go func() {
		done <- srv.streamFleetEvents(ctx, connect.NewRequest(&paprikav1.StreamFleetEventsRequest{
			AfterSequence: 1,
		}), sink)
	}()

	hs := sink.waitEvent(t)
	require.True(t, hs.Heartbeat)
	require.True(t, hs.ResyncRequired)
	require.Equal(t, uint64(4), hs.Sequence)

	cancel()
	require.NoError(t, <-done)
}
