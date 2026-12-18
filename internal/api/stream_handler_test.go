package apiserver

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/stream"
)

type collectingStreamSink struct {
	mu     sync.Mutex
	frames []*streamv1.WatchStreamResponse
	notify chan struct{}
}

func newCollectingStreamSink() *collectingStreamSink {
	return &collectingStreamSink{notify: make(chan struct{}, 64)}
}

func (c *collectingStreamSink) Send(msg *streamv1.WatchStreamResponse) error {
	c.mu.Lock()
	c.frames = append(c.frames, msg)
	c.mu.Unlock()
	select {
	case c.notify <- struct{}{}:
	default:
	}
	return nil
}

func (c *collectingStreamSink) snapshot() []*streamv1.WatchStreamResponse {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*streamv1.WatchStreamResponse, len(c.frames))
	copy(out, c.frames)
	return out
}

func TestStreamService_WatchSnapshotFocusAndAcknowledge(t *testing.T) {
	t.Parallel()
	eng := stream.NewEngine(nil)
	defer eng.Close()

	base := NewPaprikaServer(nil, nil, WithStreamEngine(eng))
	srv := NewStreamServer(base)

	// Seed one initial record before opening WatchStream.
	eng.Ingest(&stream.Record{
		Signal:       stream.SignalK8sEvent,
		Severity:     stream.SeverityWarning,
		Entity:       stream.EntityKey{Cluster: "prod", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-0", Pod: "checkout-0"},
		Source:       "k8s/events",
		WireEncoding: stream.WireK8sProtobuf,
		Summary:      "[Unhealthy] Readiness probe failed: HTTP 503",
		Labels:       map[string]string{"reason": "Unhealthy"},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := newCollectingStreamSink()
	done := make(chan error, 1)
	go func() {
		done <- srv.watchStream(ctx, connect.NewRequest(&streamv1.WatchStreamRequest{
			IncludeSnapshot: true,
			SnapshotLimit:   50,
		}), sink)
	}()

	// Wait for handshake frame.
	require.Eventually(t, func() bool {
		return len(sink.snapshot()) >= 1
	}, 2*time.Second, 10*time.Millisecond)
	hs := sink.snapshot()[0].GetHandshake()
	require.NotNil(t, hs)
	require.NotEmpty(t, hs.GetSnapshotRecords())
	require.NotEmpty(t, hs.GetAnomalies())
	anomID := hs.GetAnomalies()[0].GetId()

	// Ingest a live critical event and verify batched live delivery + anomaly update.
	eng.Ingest(&stream.Record{
		Signal:       stream.SignalK8sEvent,
		Severity:     stream.SeverityCritical,
		Entity:       stream.EntityKey{Cluster: "prod", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-0", Pod: "checkout-0"},
		Source:       "k8s/events",
		WireEncoding: stream.WireK8sProtobuf,
		Summary:      "[OOMKilled] Container checkout killed (exit code 137)",
		Labels:       map[string]string{"reason": "OOMKilled"},
	})

	require.Eventually(t, func() bool {
		var sawBatch, sawAnom bool
		for _, f := range sink.snapshot()[1:] {
			if f.GetBatch() != nil {
				sawBatch = true
			}
			if f.GetAnomaly() != nil {
				sawAnom = true
			}
		}
		return sawBatch && sawAnom
	}, 2*time.Second, 20*time.Millisecond)

	// Steer focus pin + hot window via unary RPC.
	focusResp, err := srv.SetStreamFocus(context.Background(), connect.NewRequest(&streamv1.SetStreamFocusRequest{
		Cluster:          "prod",
		Namespace:        "commerce",
		Application:      "checkout-api",
		Pinned:           true,
		HotWindowSeconds: 180,
	}))
	require.NoError(t, err)
	require.Equal(t, int32(180), focusResp.Msg.GetHorizon().GetHotWindowSeconds())
	require.NotEmpty(t, focusResp.Msg.GetFocusTargets())
	require.True(t, focusResp.Msg.GetFocusTargets()[0].GetPinned())

	// Acknowledge anomaly via unary RPC.
	ackResp, err := srv.AcknowledgeAnomaly(context.Background(), connect.NewRequest(&streamv1.AcknowledgeAnomalyRequest{
		AnomalyId: anomID,
		Resolve:   false,
	}))
	require.NoError(t, err)
	require.Equal(t, streamv1.AnomalyStatus_ANOMALY_STATUS_ACKNOWLEDGED, ackResp.Msg.GetEvent().GetStatus())

	// Snapshot unary RPC reflects state cleanly.
	snapResp, err := srv.GetStreamSnapshot(context.Background(), connect.NewRequest(&streamv1.GetStreamSnapshotRequest{Limit: 20}))
	require.NoError(t, err)
	require.NotEmpty(t, snapResp.Msg.GetRecords())

	cancel()
	require.NoError(t, <-done)
}

func TestStreamService_MultiClusterNamespaceAndDSLFiltering(t *testing.T) {
	t.Parallel()
	eng := stream.NewEngine(nil)
	defer eng.Close()

	base := NewPaprikaServer(nil, nil, WithStreamEngine(eng))
	srv := NewStreamServer(base)

	eng.Ingest(&stream.Record{
		Signal:       stream.SignalK8sEvent,
		Severity:     stream.SeverityCritical,
		Entity:       stream.EntityKey{Cluster: "prod-us-east", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-us-0", Pod: "checkout-us-0"},
		Source:       "k8s/events",
		WireEncoding: stream.WireK8sProtobuf,
		Summary:      "[OOMKilled] Container checkout killed",
		Labels:       map[string]string{"reason": "OOMKilled", "tier": "frontend"},
	})
	eng.Ingest(&stream.Record{
		Signal:       stream.SignalK8sEvent,
		Severity:     stream.SeverityWarning,
		Entity:       stream.EntityKey{Cluster: "prod-eu-west", Namespace: "payments", Application: "payments-api", Kind: "Pod", Name: "payments-eu-0", Pod: "payments-eu-0"},
		Source:       "k8s/events",
		WireEncoding: stream.WireK8sProtobuf,
		Summary:      "[Unhealthy] Readiness probe failed",
		Labels:       map[string]string{"reason": "Unhealthy", "tier": "backend"},
	})
	eng.Ingest(&stream.Record{
		Signal:       stream.SignalK8sResource,
		Severity:     stream.SeverityInfo,
		Entity:       stream.EntityKey{Cluster: "prod-eu-west", Namespace: "kube-system", Application: "coredns", Kind: "Pod", Name: "coredns-0", Pod: "coredns-0"},
		Source:       "k8s/pods",
		WireEncoding: stream.WireK8sProtobuf,
		Summary:      "Pod kube-system/coredns-0 Ready",
	})

	// 1. Cluster + ExcludeNamespaces filter via GetStreamSnapshot.
	euSnap, err := srv.GetStreamSnapshot(context.Background(), connect.NewRequest(&streamv1.GetStreamSnapshotRequest{
		Limit: 50,
		Filter: &streamv1.StreamFilter{
			Clusters:          []string{"prod-eu-west"},
			ExcludeNamespaces: []string{"kube-system"},
		},
	}))
	require.NoError(t, err)
	require.NotEmpty(t, euSnap.Msg.GetRecords())
	for _, r := range euSnap.Msg.GetRecords() {
		require.Equal(t, "prod-eu-west", r.GetEntity().GetCluster())
		require.NotEqual(t, "kube-system", r.GetEntity().GetNamespace())
	}
	for _, ft := range euSnap.Msg.GetFocusTargets() {
		require.Equal(t, "prod-eu-west", ft.GetCluster())
		require.NotEqual(t, "kube-system", ft.GetNamespace())
	}
	require.ElementsMatch(t, []string{"prod-eu-west", "prod-us-east"}, euSnap.Msg.GetHorizon().GetObservedClusters())
	require.Contains(t, euSnap.Msg.GetHorizon().GetObservedNamespaces(), "payments")

	// 2. Live WatchStream scoped by structured DSL (`cluster:prod-eu-west label:tier=backend`).
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := newCollectingStreamSink()
	done := make(chan error, 1)
	go func() {
		done <- srv.watchStream(ctx, connect.NewRequest(&streamv1.WatchStreamRequest{
			IncludeSnapshot: true,
			SnapshotLimit:   50,
			Filter: &streamv1.StreamFilter{
				Search: "cluster:prod-eu-west label:tier=backend -signal:anomaly",
			},
		}), sink)
	}()

	require.Eventually(t, func() bool { return len(sink.snapshot()) >= 1 }, 2*time.Second, 15*time.Millisecond)
	hs := sink.snapshot()[0].GetHandshake()
	require.NotNil(t, hs)
	require.Equal(t, int32(1), hs.GetHorizon().GetActiveSubscriptions())
	require.Len(t, hs.GetSnapshotRecords(), 1)
	require.Equal(t, "payments-api", hs.GetSnapshotRecords()[0].GetEntity().GetApplication())

	// Ingest one non-matching cluster record and one matching cluster+label record.
	eng.Ingest(&stream.Record{
		Signal: stream.SignalLog, Severity: stream.SeverityError,
		Entity:  stream.EntityKey{Cluster: "prod-us-east", Namespace: "payments", Application: "payments-api"},
		Summary: "wrong cluster", Labels: map[string]string{"tier": "backend"},
	})
	eng.Ingest(&stream.Record{
		Signal: stream.SignalLog, Severity: stream.SeverityError,
		Entity:  stream.EntityKey{Cluster: "prod-eu-west", Namespace: "payments", Application: "payments-api"},
		Summary: "eu backend timeout", Labels: map[string]string{"tier": "backend"},
	})

	require.Eventually(t, func() bool {
		for _, frame := range sink.snapshot()[1:] {
			if batch := frame.GetBatch(); batch != nil {
				for _, r := range batch.GetRecords() {
					require.Equal(t, "prod-eu-west", r.GetEntity().GetCluster())
					if r.GetSummary() == "eu backend timeout" {
						return true
					}
				}
			}
		}
		return false
	}, 2*time.Second, 20*time.Millisecond)

	cancel()
	require.NoError(t, <-done)
}

func TestStreamService_FlightRecorderRPCsAndContagion(t *testing.T) {
	t.Parallel()
	eng := stream.NewEngine(&stream.Config{
		DisableMetrics: true,
		FlightRecorder: stream.FlightRecorderConfig{
			Dir:          t.TempDir(),
			MaxDiskBytes: 2 << 20,
			MaxCapsules:  16,
		},
	})
	defer eng.Close()

	base := NewPaprikaServer(nil, nil, WithStreamEngine(eng))
	srv := NewStreamServer(base)

	// Trigger cross-cluster OOMKill contagion across 2 clusters.
	for _, cl := range []string{"staging-apac", "prod-eu-west"} {
		eng.Ingest(&stream.Record{
			Signal: stream.SignalK8sEvent, Severity: stream.SeverityCritical,
			Entity: stream.EntityKey{Cluster: cl, Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-0"},
			Source: "k8s/events", WireEncoding: stream.WireK8sProtobuf,
			Summary: "[OOMKilled] container killed (exit code 137)",
			Labels:  map[string]string{"reason": "OOMKilled"},
		})
	}

	// 1. TriggerFlightCapture unary RPC.
	trigResp, err := srv.TriggerFlightCapture(context.Background(), connect.NewRequest(&streamv1.TriggerFlightCaptureRequest{
		Cluster:         "prod-eu-west",
		Namespace:       "payments",
		Application:     "billing-api",
		Reason:          "Manual incident black-box capture",
		Severity:        streamv1.StreamSeverity_STREAM_SEVERITY_ERROR,
		SealImmediately: true,
	}))
	require.NoError(t, err)
	capID := trigResp.Msg.GetCapsule().GetId()
	require.NotEmpty(t, capID)
	require.True(t, trigResp.Msg.GetStats().GetStore().GetPersistent())

	// 2. ListIncidentCapsules returns capsules + cross-cluster contagion alert!
	listResp, err := srv.ListIncidentCapsules(context.Background(), connect.NewRequest(&streamv1.ListIncidentCapsulesRequest{Limit: 20}))
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(listResp.Msg.GetCapsules()), 3)
	require.Len(t, listResp.Msg.GetContagions(), 1)
	require.Len(t, listResp.Msg.GetContagions()[0].GetAffectedClusters(), 2)

	// 3. SetCapsulePin persists pin flag.
	pinResp, err := srv.SetCapsulePin(context.Background(), connect.NewRequest(&streamv1.SetCapsulePinRequest{
		CapsuleId: capID,
		Pinned:    true,
	}))
	require.NoError(t, err)
	require.True(t, pinResp.Msg.GetCapsule().GetPinned())

	// 4. GetIncidentCapsule fetches full capsule & preserves pin flag.
	getResp, err := srv.GetIncidentCapsule(context.Background(), connect.NewRequest(&streamv1.GetIncidentCapsuleRequest{
		CapsuleId: capID,
	}))
	require.NoError(t, err)
	require.Equal(t, capID, getResp.Msg.GetCapsule().GetSummary().GetId())
	require.True(t, getResp.Msg.GetCapsule().GetSummary().GetPinned())

	// 5. StartRolloutGuard + GetRolloutGuardian + OverrideWaveBreaker RPCs.
	startResp, err := srv.StartRolloutGuard(context.Background(), connect.NewRequest(&streamv1.StartRolloutGuardRequest{
		Cluster:        "prod-eu-west",
		Namespace:      "commerce",
		RolloutName:    "checkout-api",
		Application:    "checkout-api",
		CanaryRevision: "rev-42",
		CanaryWeight:   25,
	}))
	require.NoError(t, err)
	require.Equal(t, streamv1.RolloutVerdict_ROLLOUT_VERDICT_HEALTHY, startResp.Msg.GetGuard().GetVerdict())

	guardResp, err := srv.GetRolloutGuardian(context.Background(), connect.NewRequest(&streamv1.GetRolloutGuardianRequest{}))
	require.NoError(t, err)
	require.NotEmpty(t, guardResp.Msg.GetRolloutGuards())
	require.NotEmpty(t, guardResp.Msg.GetWaveBreakers(), "cross-cluster contagion should have auto-tripped a wave breaker")

	breakerID := guardResp.Msg.GetWaveBreakers()[0].GetId()
	clearResp, err := srv.OverrideWaveBreaker(context.Background(), connect.NewRequest(&streamv1.OverrideWaveBreakerRequest{
		BreakerId: breakerID,
		Trip:      false,
		Reason:    "verified safe to resume",
	}))
	require.NoError(t, err)
	require.Equal(t, streamv1.WaveBreakerState_WAVE_BREAKER_STATE_OVERRIDDEN, clearResp.Msg.GetBreaker().GetState())
}

func TestWatchStream_IsolatedFromFleetEventSlots(t *testing.T) {
	t.Parallel()

	eng := stream.NewEngine(nil)
	t.Cleanup(eng.Close)
	base := NewPaprikaServer(nil, nil, WithStreamEngine(eng), WithLogStreamLimit(1))
	srv := NewStreamServer(base)

	// Exhaust the fleetStreams bucket for the anonymous subject.
	releaseFleet, ok := base.acquireFleetStream(context.Background())
	require.True(t, ok)
	defer releaseFleet()

	// WatchStream uses its own watchStreams pool and must still succeed.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := newCollectingStreamSink()
	done := make(chan error, 1)
	go func() {
		done <- srv.watchStream(ctx, connect.NewRequest(&streamv1.WatchStreamRequest{IncludeSnapshot: true}), sink)
	}()

	require.Eventually(t, func() bool {
		return len(sink.snapshot()) >= 1
	}, 2*time.Second, 20*time.Millisecond)
	cancel()
	require.NoError(t, <-done)
}

func TestRecordingTriggers_CRUDDryRunAndStreamHandshake(t *testing.T) {
	t.Parallel()

	eng := stream.NewEngine(&stream.Config{DisableMetrics: true})
	t.Cleanup(eng.Close)
	srv := NewStreamServer(NewPaprikaServer(nil, nil, WithStreamEngine(eng)))

	// Invalid CEL expression returns CodeInvalidArgument.
	_, err := srv.UpsertRecordingTrigger(context.Background(), connect.NewRequest(&streamv1.UpsertRecordingTriggerRequest{
		Trigger: &streamv1.RecordingTriggerRule{
			Name:       "Bad rule",
			Expression: `signal + "not-a-bool"`,
			Enabled:    true,
		},
	}))
	require.Error(t, err)
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

	// Valid CEL trigger compiles, saves, and fires on matching ingested records.
	upsertResp, err := srv.UpsertRecordingTrigger(context.Background(), connect.NewRequest(&streamv1.UpsertRecordingTriggerRequest{
		Trigger: &streamv1.RecordingTriggerRule{
			Name:            "High p99 latency trace",
			Expression:      `signal == "trace" && span_duration_ms >= 450.0`,
			Enabled:         true,
			Namespace:       "search",
			CooldownSeconds: 30,
			SealImmediately: true,
		},
	}))
	require.NoError(t, err)
	ruleID := upsertResp.Msg.GetTrigger().GetId()
	require.NotEmpty(t, ruleID)

	eng.Ingest(&stream.Record{
		Signal:         stream.SignalTrace,
		Severity:       stream.SeverityWarning,
		Entity:         stream.EntityKey{Cluster: "local-k8s", Namespace: "search", Application: "search-indexer"},
		Summary:        "Trace GET /search shard stall (540ms)",
		SpanDurationMs: 540,
	})

	listResp, err := srv.ListRecordingTriggers(context.Background(), connect.NewRequest(&streamv1.ListRecordingTriggersRequest{
		Namespace: "search",
	}))
	require.NoError(t, err)
	require.Len(t, listResp.Msg.GetTriggers(), 1)
	require.Equal(t, uint64(1), listResp.Msg.GetTriggers()[0].GetHitCount())
	require.NotEmpty(t, listResp.Msg.GetTriggers()[0].GetLastCapsuleId())

	// Dry-run test returns matched records cleanly.
	testResp, err := srv.TestRecordingTrigger(context.Background(), connect.NewRequest(&streamv1.TestRecordingTriggerRequest{
		Expression: `signal == "trace" && span_duration_ms >= 450.0`,
		Namespace:  "search",
	}))
	require.NoError(t, err)
	require.True(t, testResp.Msg.GetValid())
	require.Equal(t, int32(1), testResp.Msg.GetMatchedCount())
	require.Len(t, testResp.Msg.GetMatchedRecords(), 1)

	// WatchStream handshake includes configured recording triggers.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := newCollectingStreamSink()
	done := make(chan error, 1)
	go func() {
		done <- srv.watchStream(ctx, connect.NewRequest(&streamv1.WatchStreamRequest{IncludeSnapshot: true}), sink)
	}()
	require.Eventually(t, func() bool {
		return len(sink.snapshot()) >= 1
	}, 2*time.Second, 20*time.Millisecond)
	cancel()
	require.NoError(t, <-done)
	hs := sink.snapshot()[0].GetHandshake()
	require.NotNil(t, hs)
	require.Len(t, hs.GetRecordingTriggers(), 1)
	require.Equal(t, ruleID, hs.GetRecordingTriggers()[0].GetId())

	// Delete removes the trigger cleanly.
	delResp, err := srv.DeleteRecordingTrigger(context.Background(), connect.NewRequest(&streamv1.DeleteRecordingTriggerRequest{
		TriggerId: ruleID,
	}))
	require.NoError(t, err)
	require.True(t, delResp.Msg.GetDeleted())

	// Schema catalog RPC returns built-in K8s kinds, signals, and live runtime values.
	schemaResp, err := srv.GetRecordingTriggerSchema(context.Background(), connect.NewRequest(&streamv1.GetRecordingTriggerSchemaRequest{
		Refresh: true,
	}))
	require.NoError(t, err)
	require.NotEmpty(t, schemaResp.Msg.GetTypes())
	require.Contains(t, schemaResp.Msg.GetRuntimeValues().GetNamespaces(), "search")
}

func TestStreamService_WatchStreamBinaryGzipEnvelopes(t *testing.T) {
	t.Parallel()
	eng := stream.NewEngine(&stream.Config{DisableMetrics: true})
	defer eng.Close()

	for i := range 30 {
		eng.Ingest(&stream.Record{
			Signal:       stream.SignalLog,
			Severity:     stream.SeverityWarning,
			Entity:       stream.EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-0"},
			Source:       "pod-log-tailer",
			WireEncoding: stream.WireK8sProtobuf,
			Summary:      fmt.Sprintf("HTTP 503 upstream pgxpool acquire timeout on shard-%d", i),
			Labels:       map[string]string{"reason": "PoolExhausted", "tier": "critical"},
		})
	}

	mux := http.NewServeMux()
	base := NewPaprikaServer(nil, nil, WithStreamEngine(eng))
	StreamMuxRegistrar(base)(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	reqBytes, err := proto.Marshal(&streamv1.WatchStreamRequest{
		IncludeSnapshot: true,
		SnapshotLimit:   50,
	})
	require.NoError(t, err)
	require.Less(t, len(reqBytes), 1<<20)
	envelope := make([]byte, 5+len(reqBytes))
	envelope[0] = 0x00
	binary.BigEndian.PutUint32(envelope[1:5], uint32(len(reqBytes))) //nolint:gosec // Bounded above by < 1 MiB.
	copy(envelope[5:], reqBytes)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+streamv1connect.StreamServiceWatchStreamProcedure, bytes.NewReader(envelope))
	require.NoError(t, err)
	httpReq.Header.Set("Content-Type", "application/connect+proto")
	httpReq.Header.Set("Connect-Protocol-Version", "1")
	httpReq.Header.Set("Connect-Accept-Encoding", "gzip")

	resp, err := ts.Client().Do(httpReq)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "application/connect+proto", resp.Header.Get("Content-Type"))
	require.Equal(t, "gzip", resp.Header.Get("Connect-Content-Encoding"))

	// Read the first Connect envelope (handshake frame) — must be gzip-compressed (flags & 0x01 == 1).
	var hdr [5]byte
	_, err = io.ReadFull(resp.Body, hdr[:])
	require.NoError(t, err)
	flags := hdr[0]
	frameLen := binary.BigEndian.Uint32(hdr[1:5])
	require.Equal(t, byte(0x01), flags&0x01, "expected Connect envelope gzip compression flag")
	require.Greater(t, frameLen, uint32(0))

	compressed := make([]byte, frameLen)
	_, err = io.ReadFull(resp.Body, compressed)
	require.NoError(t, err)

	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	require.NoError(t, err)
	rawProto, err := io.ReadAll(gz)
	require.NoError(t, gz.Close())
	require.NoError(t, err)
	require.Less(t, len(compressed), len(rawProto)/2, "expected >2x gzip compression ratio on binary protobuf handshake")

	var msg streamv1.WatchStreamResponse
	require.NoError(t, proto.Unmarshal(rawProto, &msg))
	hs := msg.GetHandshake()
	require.NotNil(t, hs)
	require.Len(t, hs.GetSnapshotRecords(), 30)
}
