package apiserver

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	"github.com/benebsworth/paprika/internal/stream"
)

type countingStreamAuthorizer struct {
	auth.Authorizer
	calls atomic.Int64
}

func (c *countingStreamAuthorizer) Authorize(ctx context.Context, principal *auth.Principal, action auth.Action, resource auth.Resource, namespace, name string) error {
	c.calls.Add(1)
	if c.Authorizer == nil {
		return nil
	}
	return c.Authorizer.Authorize(ctx, principal, action, resource, namespace, name)
}

type noopStreamSink struct {
	sent int
}

func (s *noopStreamSink) Send(*streamv1.WatchStreamResponse) error {
	s.sent++
	return nil
}

// TestStreamHandlersShareViewerAcrossResponseSections ensures composite stream
// responses (GetStreamSnapshot, sendFocusTelemetry, GetRolloutGuardian,
// ListIncidentCapsules) authorize each (namespace, application) scope once per
// response instead of once per section.
func TestStreamHandlersShareViewerAcrossResponseSections(t *testing.T) {
	t.Parallel()
	c, srv, eng := newStreamRoleCase(t, nil)
	counter := &countingStreamAuthorizer{Authorizer: srv.authorizer}
	srv.authorizer = counter

	// Populate records, anomalies, wave breakers, rollout guards, capsules, and
	// recording triggers all referencing the same (roleTestNamespace, "web") and
	// (roleTestNamespace, "ledger") scopes.
	for range 5 {
		ingest(eng, "web", "ledger")
	}
	for _, app := range []string{"web", "ledger"} {
		eng.WaveBreakers().ManualTrip(roleTestNamespace, app, "", "bad canary", nil)
		eng.RolloutGuardian().StartWatch(&stream.RolloutWatchRequest{
			Namespace:   roleTestNamespace,
			Application: app,
			RolloutName: app,
			TTL:         time.Minute,
		})
		_, err := eng.TriggerCapture(&stream.CaptureTriggerRequest{
			TriggerKind:   stream.TriggerManual,
			Entity:        stream.EntityKey{Namespace: roleTestNamespace, Application: app, Kind: "Application", Name: app},
			SealImmediate: true,
		})
		require.NoError(t, err)
		_, err = eng.RecordingTriggers().Upsert(&stream.RecordingTriggerRule{
			ID:          app,
			Name:        app,
			Expression:  "true",
			Namespace:   roleTestNamespace,
			Application: app,
			Enabled:     true,
		})
		require.NoError(t, err)
	}

	// There are at most 3 distinct scopes: (ns, ""), (ns, "web"), (ns, "ledger").
	// Sharing one viewer per response keeps authorizer calls <= 3 instead of multiplying
	// by the number of sections (4 in GetStreamSnapshot, 7 in sendFocusTelemetry).
	counter.calls.Store(0)
	snap, err := srv.GetStreamSnapshot(c.ctx, connect.NewRequest(&streamv1.GetStreamSnapshotRequest{}))
	require.NoError(t, err)
	require.NotEmpty(t, snap.Msg.GetRecords())
	require.LessOrEqual(t, counter.calls.Load(), int64(3), "GetStreamSnapshot should share one viewer across Horizon, FocusTargets, Anomalies, and Records")

	counter.calls.Store(0)
	sink := &noopStreamSink{}
	require.NoError(t, srv.sendFocusTelemetry(c.ctx, eng, nil, sink))
	require.Equal(t, 1, sink.sent)
	require.LessOrEqual(t, counter.calls.Load(), int64(3), "sendFocusTelemetry should share one viewer across all telemetry sections")

	counter.calls.Store(0)
	_, err = srv.GetRolloutGuardian(c.ctx, connect.NewRequest(&streamv1.GetRolloutGuardianRequest{}))
	require.NoError(t, err)
	require.LessOrEqual(t, counter.calls.Load(), int64(2), "GetRolloutGuardian should share one viewer across RolloutGuards and WaveBreakers")

	counter.calls.Store(0)
	_, err = srv.ListIncidentCapsules(c.ctx, connect.NewRequest(&streamv1.ListIncidentCapsulesRequest{}))
	require.NoError(t, err)
	require.LessOrEqual(t, counter.calls.Load(), int64(3), "ListIncidentCapsules should share one viewer across Capsules and Contagions")
}
