/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/require"

	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/stream"
)

func execCmdWithTimeout(t *testing.T, cmd tea.Cmd, timeout time.Duration) tea.Msg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() {
		ch <- cmd()
	}()
	select {
	case msg := <-ch:
		return msg
	case <-time.After(timeout):
		t.Fatalf("timed out waiting %s for tea.Cmd", timeout)
		return nil
	}
}

func sendKeyRune(m *streamTUIModel, r rune) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	return cmd
}

func sendKeyType(m *streamTUIModel, kt tea.KeyType) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: kt})
	return cmd
}

func TestStreamTUI_LiveWatchStreamAndRPCActions(t *testing.T) {
	eng, client := newTestStreamCLIServer(t)

	// Seed a saved query and trigger a black-box incident capsule so every tab has live data.
	_, err := eng.SavedQueries().Upsert(&stream.SavedStreamQuery{
		ID:              "cert-warnings",
		Name:            "Cert Warnings",
		Pinned:          true,
		WatchBackground: true,
		Tags:            []string{"crd", "tls"},
		Filter: stream.SavedQueryFilter{
			Kinds:       []string{"Certificate"},
			APIVersions: []string{"cert-manager.io/v1"},
			MinSeverity: stream.SeverityWarning,
		},
	})
	require.NoError(t, err)

	capSummary, err := eng.TriggerCapture(&stream.CaptureTriggerRequest{
		TriggerKind:   stream.TriggerManual,
		TriggerReason: "test capture",
		Entity: stream.EntityKey{
			Cluster: "prod-eu", Namespace: "edge", Application: "edge-gw", Kind: "Pod", Name: "edge-gw-1",
		},
		Severity:      stream.SeverityError,
		PreWindow:     60 * time.Second,
		PostWindow:    30 * time.Second,
		SealImmediate: true,
	})
	require.NoError(t, err)
	require.NotEmpty(t, capSummary.ID)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	m := newStreamTUIModel(ctx, client, client, &streamUIConfig{snapshotLimit: 50})
	defer m.closeStream()

	// Start live WatchStream and receive initial StreamHandshake frame.
	cmd := m.restartStream(false)
	require.NotNil(t, cmd)
	msg := execCmdWithTimeout(t, cmd, 5*time.Second)
	_, nextCmd := m.Update(msg)
	require.Equal(t, connLive, m.connState)
	require.NotEmpty(t, m.records)
	require.NotEmpty(t, m.savedQueries)
	require.NotEmpty(t, m.capsules)
	require.NotEmpty(t, m.triggers)
	require.NotNil(t, m.horizon)

	// Pause live scrolling, ingest a live event, verify it queues in pendingRecords without mutating records.
	beforeCount := len(m.records)
	sendKeyRune(m, 'p')
	require.True(t, m.paused)

	eng.Ingest(&stream.Record{
		Signal:   stream.SignalLog,
		Severity: stream.SeverityError,
		Entity: stream.EntityKey{
			Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-1",
		},
		Summary: "HTTP 503 pgxpool timeout during checkout",
	})

	// Drain frames until our batch arrives in pendingRecords.
	deadline := time.Now().Add(4 * time.Second)
	for len(m.pendingRecords) == 0 && time.Now().Before(deadline) {
		frameMsg := execCmdWithTimeout(t, nextCmd, 3*time.Second)
		_, nextCmd = m.Update(frameMsg)
	}
	require.NotEmpty(t, m.pendingRecords, "expected live event to queue while paused")
	require.Equal(t, beforeCount, len(m.records), "visible records should stay frozen while paused")

	// Resume pause and verify queued records flush to the top of the stream.
	sendKeyRune(m, 'p')
	require.False(t, m.paused)
	require.Empty(t, m.pendingRecords)
	require.Greater(t, len(m.records), beforeCount)
	flushedTop := make([]string, 0, len(m.records)-beforeCount)
	for _, rec := range m.records[:len(m.records)-beforeCount] {
		flushedTop = append(flushedTop, rec.GetSummary())
	}
	require.Condition(t, func() bool {
		for _, s := range flushedTop {
			if s == "HTTP 503 pgxpool timeout during checkout" {
				return true
			}
		}
		return false
	}, "expected flushed live log record at top of stream, got %v", flushedTop)

	// Save a new reusable view via the S modal and verify control-plane persistence.
	sendKeyRune(m, 'S')
	require.Equal(t, modalSaveView, m.modal)
	for _, r := range "Checkout Live TUI" {
		sendKeyRune(m, r)
	}
	saveCmd := sendKeyType(m, tea.KeyEnter)
	require.NotNil(t, saveCmd)
	savedMsg := execCmdWithTimeout(t, saveCmd, 3*time.Second)
	_, restartCmd := m.Update(savedMsg)
	require.Equal(t, modalNone, m.modal)
	_, found := eng.SavedQueries().Get("checkout-live-tui")
	require.True(t, found, "expected view saved from TUI to persist in SavedQueryStore")

	// Drain the restarted WatchStream handshake for the newly saved view so records re-hydrate.
	if restartCmd != nil {
		rehydrated := execCmdWithTimeout(t, restartCmd, 3*time.Second)
		_, _ = m.Update(rehydrated)
	}
	require.NotEmpty(t, m.records)

	// Open Views Picker modal (v), select first saved view, and close.
	sendKeyRune(m, 'v')
	require.Equal(t, modalViews, m.modal)
	sendKeyType(m, tea.KeyEsc)
	require.Equal(t, modalNone, m.modal)

	// Trigger Pin Focus (P) and Manual Capture (R) RPC actions.
	pinCmd := sendKeyRune(m, 'P')
	require.NotNil(t, pinCmd)
	pinMsg := execCmdWithTimeout(t, pinCmd, 3*time.Second)
	_, _ = m.Update(pinMsg)
	require.Contains(t, m.toast, "Pinned focus")

	capCmd := sendKeyRune(m, 'R')
	require.NotNil(t, capCmd)
	capMsg := execCmdWithTimeout(t, capCmd, 3*time.Second)
	_, _ = m.Update(capMsg)
	require.Contains(t, m.toast, "Black-box capture started")

	// Switch to Recorder tab (3), load full capsule forensics over GetIncidentCapsule, toggle Triggers (T).
	loadCapCmd := sendKeyRune(m, '3')
	require.Equal(t, tabRecorder, m.tab)
	require.NotNil(t, loadCapCmd)
	loadedMsg := execCmdWithTimeout(t, loadCapCmd, 3*time.Second)
	_, _ = m.Update(loadedMsg)
	require.NotNil(t, m.loadedCapsule)

	sendKeyRune(m, 'T')
	require.True(t, m.showTriggers)
}

func TestStreamTUI_RendersCleanlyAcrossTerminalSizesAndModals(t *testing.T) {
	m := newStreamTUIModel(context.Background(), nil, nil, &streamUIConfig{})
	m.connState = connLive
	m.latestSeq = 420
	m.applyHandshake(&streamv1.StreamHandshake{
		CurrentSequence: 420,
		Horizon: &streamv1.HorizonStats{
			MaxBytes:            64 << 20,
			UsedBytes:           18 << 20,
			MaxRecords:          10000,
			BufferedRecords:     1420,
			HotWindowSeconds:    300,
			IngestRatePerSec:    48.6,
			ProtobufWatchers:    12,
			CrdMetadataWatchers: 4,
			CrdFullPromotions:   2,
			ActiveLogTails:      5,
			MaxLogTails:         16,
			ActiveSubscriptions: 3,
			CacheHitRatio:       0.94,
			ObservedClusters:    []string{"prod-eu", "prod-us"},
		},
		SavedQueries: []*streamv1.SavedStreamQuery{
			{
				Id:              "cert-manager-crds",
				Name:            "Cert-Manager CRDs",
				Pinned:          true,
				WatchBackground: true,
				Filter: &streamv1.StreamFilter{
					Kinds:       []string{"Certificate"},
					ApiVersions: []string{"cert-manager.io/v1"},
					MinSeverity: streamv1.StreamSeverity_STREAM_SEVERITY_WARNING,
				},
			},
		},
		SnapshotRecords: []*streamv1.StreamRecord{
			{
				Sequence:     420,
				TimestampMs:  time.Now().UnixMilli(),
				Signal:       streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE,
				Severity:     streamv1.StreamSeverity_STREAM_SEVERITY_ERROR,
				WireEncoding: streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_CRD_METADATA_PROTOBUF,
				Entity: &streamv1.StreamEntity{
					Cluster: "prod-eu", Namespace: "edge", Application: "edge-gw",
					Kind: "Certificate", ApiVersion: "cert-manager.io/v1", Name: "edge-tls",
				},
				Summary: "Certificate edge/edge-tls issuance failed",
				Labels:  map[string]string{"issuer": "letsencrypt-prod"},
			},
		},
		Anomalies: []*streamv1.AnomalyEvent{
			{
				Id:              "anom-1",
				Title:           "Canary HTTP 5xx burst",
				Summary:         "checkout-api canary error rate exceeded 8%",
				Detector:        "metric-zscore",
				Severity:        streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL,
				Confidence:      0.92,
				Status:          streamv1.AnomalyStatus_ANOMALY_STATUS_ACTIVE,
				OccurrenceCount: 4,
				Entity:          &streamv1.StreamEntity{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api"},
			},
		},
		Capsules: []*streamv1.IncidentCapsuleSummary{
			{
				Id:               "cap-1",
				Title:            "checkout-api OOMKill capsule",
				Status:           streamv1.CapsuleStatus_CAPSULE_STATUS_SEALED,
				Severity:         streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL,
				Pinned:           true,
				CompressedBytes:  48 << 10,
				RecordCount:      142,
				PreTriggerCount:  98,
				PostTriggerCount: 44,
				Entity:           &streamv1.StreamEntity{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api"},
			},
		},
		RecorderStats: &streamv1.FlightRecorderStats{
			Enabled:        true,
			TotalTriggered: 4,
			TotalSealed:    4,
			Store: &streamv1.PersistentStoreStats{
				StoredCapsules:   4,
				MaxCapsules:      64,
				UsedDiskBytes:    2 << 20,
				MaxDiskBytes:     32 << 20,
				CompressionRatio: 5.4,
			},
		},
		RecordingTriggers: []*streamv1.RecordingTriggerRule{
			{
				Id:         "trig-cert",
				Name:       "Certificate degraded",
				Expression: `kind == "Certificate" && severity_level >= 2`,
				Enabled:    true,
				HitCount:   7,
			},
		},
		FocusTargets: []*streamv1.FocusTarget{
			{
				Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api",
				Tier: streamv1.FocusTier_FOCUS_TIER_PINNED, Score: 96.4, Pinned: true, TopReason: "5xx surge",
			},
		},
		RolloutGuards: []*streamv1.RolloutGuardStatus{
			{
				Namespace: "commerce", RolloutName: "checkout-api", CanaryWeight: 20,
				Verdict: streamv1.RolloutVerdict_ROLLOUT_VERDICT_HOLD, Reasons: []string{"canary 5xx delta +6.1%"},
			},
		},
	})

	sizes := []struct{ w, h int }{{80, 24}, {128, 36}, {180, 48}}
	for _, sz := range sizes {
		m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		for _, tab := range []streamTUITab{tabStream, tabAnomalies, tabRecorder, tabHorizon} {
			m.tab = tab
			m.modal = modalNone
			out := m.View()
			require.Contains(t, out, "PAPRIKA STREAM")
			require.Contains(t, out, "LIVE")
		}
		m.tab = tabRecorder
		m.showTriggers = true
		require.Contains(t, m.View(), "CEL FLIGHT RECORDER TRIGGERS")
		m.showTriggers = false

		for _, modal := range []streamTUIModal{modalSearch, modalViews, modalSaveView, modalHelp} {
			m.tab = tabStream
			m.modal = modal
			require.NotEmpty(t, m.View())
		}
	}
}

func TestStreamTUI_CommandRegistrationAndTabValidation(t *testing.T) {
	preserveCLIFlagState(t)
	root := newRootCmd(context.Background())
	for _, alias := range []string{"ui", "tui", "watch", "live"} {
		cmd, _, err := root.Find([]string{"stream", alias})
		require.NoError(t, err)
		require.Equal(t, "ui", cmd.Name())
	}
	tab, err := parseStreamTUITab("app")
	require.NoError(t, err)
	require.Equal(t, tabApp, tab)
	_, err = parseStreamTUITab("bogus")
	require.ErrorContains(t, err, "unknown --tab value")
}

type fakeStreamTUIAppClient struct {
	v1connect.PaprikaServiceClient
	lastLogReq *paprikav1.GetResourceLogsRequest
}

func (f *fakeStreamTUIAppClient) GetApplication(_ context.Context, req *connect.Request[paprikav1.GetApplicationRequest]) (*connect.Response[paprikav1.GetApplicationResponse], error) {
	return connect.NewResponse(&paprikav1.GetApplicationResponse{
		Application: &paprikav1.Application{
			Name:         req.Msg.GetName(),
			Namespace:    req.Msg.GetNamespace(),
			Phase:        "Degraded",
			Health:       "Degraded",
			Synced:       true,
			CurrentStage: "prod",
			Revision:     "a1b2c3d4",
			Stages: []*paprikav1.ApplicationStage{
				{Name: "staging", Phase: "Healthy"},
				{Name: "prod", Phase: "Degraded"},
			},
		},
	}), nil
}

func (f *fakeStreamTUIAppClient) GetResourceTreeDetailed(_ context.Context, req *connect.Request[paprikav1.GetResourceTreeDetailedRequest]) (*connect.Response[paprikav1.GetResourceTreeDetailedResponse], error) {
	ns := req.Msg.GetApplicationNamespace()
	app := req.Msg.GetApplicationName()
	return connect.NewResponse(&paprikav1.GetResourceTreeDetailedResponse{
		Nodes: []*paprikav1.ResourceTreeNode{
			{Kind: "Deployment", Namespace: ns, Name: app, SyncStatus: "Synced", Health: "Degraded", Ready: 1, Total: 2},
			{Kind: "Pod", Namespace: ns, Name: app + "-canary-1", SyncStatus: "Synced", Health: "Degraded", Ready: 0, Total: 1, ParentKind: "Deployment", ParentName: app},
		},
	}), nil
}

func (f *fakeStreamTUIAppClient) GetResourceLogs(_ context.Context, req *connect.Request[paprikav1.GetResourceLogsRequest]) (*connect.Response[paprikav1.GetResourceLogsResponse], error) {
	f.lastLogReq = req.Msg
	return connect.NewResponse(&paprikav1.GetResourceLogsResponse{
		Logs: "2026-12-18T04:00:01Z INFO starting checkout handler\n2026-12-18T04:00:02Z ERROR HTTP 503 pgxpool timeout\n",
	}), nil
}

func TestStreamTUI_AppViewResourceTreePodLogsAndDrilldowns(t *testing.T) {
	appClient := &fakeStreamTUIAppClient{}
	var openedURLs []string

	m := newStreamTUIModel(context.Background(), nil, nil, &streamUIConfig{
		serverBaseURL: "http://127.0.0.1:3100",
		paprikaClient: appClient,
		openBrowser: func(_ context.Context, rawURL string) error {
			openedURLs = append(openedURLs, rawURL)
			return nil
		},
	})
	m.connState = connLive
	m.applyHandshake(&streamv1.StreamHandshake{
		CurrentSequence: 99,
		SnapshotRecords: []*streamv1.StreamRecord{
			{
				Sequence:     99,
				TimestampMs:  time.Now().UnixMilli(),
				Signal:       streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_LOG,
				Severity:     streamv1.StreamSeverity_STREAM_SEVERITY_ERROR,
				WireEncoding: streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_TELEMETRY,
				Entity: &streamv1.StreamEntity{
					Cluster: "local-k8s", Namespace: "commerce", Application: "checkout-api",
					Kind: "Pod", Name: "checkout-api-canary-1", Pod: "checkout-api-canary-1",
				},
				Summary:   "HTTP 503 pgxpool timeout",
				TraceId:   "abc123def456",
				AnomalyId: "anom-checkout",
			},
		},
		Anomalies: []*streamv1.AnomalyEvent{
			{
				Id:       "anom-checkout",
				Title:    "Canary 5xx spike",
				Severity: streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL,
				Status:   streamv1.AnomalyStatus_ANOMALY_STATUS_ACTIVE,
				Entity:   &streamv1.StreamEntity{Cluster: "local-k8s", Namespace: "commerce", Application: "checkout-api"},
				Drilldowns: []*streamv1.DrilldownLink{
					{Kind: streamv1.DrilldownKind_DRILLDOWN_KIND_DASHBOARD, Label: "Checkout Overview", Href: "/dashboard/insights/?dashboard=checkout-api-overview"},
					{Kind: streamv1.DrilldownKind_DRILLDOWN_KIND_ALERTS, Label: "Alerts", Href: "/dashboard/insights/?panel=alerts&app=commerce/checkout-api"},
				},
			},
		},
	})

	// 1. Press 'A' from Stream record -> loads live App View + K8s Resource Tree
	appCmd := sendKeyRune(m, 'A')
	require.Equal(t, tabApp, m.tab)
	require.Equal(t, "commerce", m.appNS)
	require.Equal(t, "checkout-api", m.appName)
	require.NotNil(t, appCmd)
	for _, msg := range drainBatchCmd(t, appCmd) {
		_, _ = m.Update(msg)
	}
	require.NotNil(t, m.appData)
	require.Len(t, m.appTree, 2)
	appViewOut := m.View()
	require.Contains(t, appViewOut, "checkout-api")
	require.Contains(t, appViewOut, "SYNCED")
	require.Contains(t, appViewOut, "checkout-api-canary-1")

	// 2. Move down to the Pod in the resource tree and press Enter -> fetches live Pod Logs
	sendKeyRune(m, 'j')
	logCmd := sendKeyType(m, tea.KeyEnter)
	require.NotNil(t, logCmd)
	logMsg := execCmdWithTimeout(t, logCmd, 3*time.Second)
	_, _ = m.Update(logMsg)
	require.True(t, m.appShowLogs)
	require.NotNil(t, appClient.lastLogReq)
	require.Equal(t, "Pod", appClient.lastLogReq.GetResourceKind())
	require.Equal(t, "checkout-api-canary-1", appClient.lastLogReq.GetResourceName())
	require.Contains(t, m.View(), "pgxpool timeout")

	// 3. Open Drilldowns Launcher (d) -> verify native TUI + Web Dashboard/Alerts drilldowns
	sendKeyRune(m, 'd')
	require.Equal(t, modalDrilldown, m.modal)
	modalView := m.View()
	require.Contains(t, modalView, "DRILLDOWNS & JUMP TARGETS")
	require.Contains(t, modalView, "Checkout Overview")
	require.Contains(t, modalView, "http://127.0.0.1:3100/dashboard/insights/?dashboard=checkout-api-overview")
	sendKeyType(m, tea.KeyEsc)
	require.Equal(t, modalNone, m.modal)

	// 4. Press 'o' -> opens primary Web Console drilldown URL in browser
	openCmd := sendKeyRune(m, 'o')
	require.NotNil(t, openCmd)
	openMsg := execCmdWithTimeout(t, openCmd, 3*time.Second)
	_, _ = m.Update(openMsg)
	require.Len(t, openedURLs, 1)
	require.Equal(t, "http://127.0.0.1:3100/dashboard/insights/?dashboard=checkout-api-overview", openedURLs[0])

	// 5. Press 'b' -> returns cleanly to previous tab (Stream)
	sendKeyRune(m, 'b')
	require.Equal(t, tabStream, m.tab)

	// 6. Press 'f' -> filters live stream to commerce/checkout-api
	_ = sendKeyRune(m, 'f')
	require.NotNil(t, m.baseFilter)
	require.Equal(t, []string{"commerce"}, m.baseFilter.GetNamespaces())
	require.Equal(t, []string{"checkout-api"}, m.baseFilter.GetApplications())
}

func TestStreamTUI_IntelligentMetadataExtractionAndJSONLogs(t *testing.T) {
	m := newStreamTUIModel(context.Background(), nil, nil, &streamUIConfig{})
	m.connState = connLive
	m.width = 160
	m.height = 40
	m.applyHandshake(&streamv1.StreamHandshake{
		CurrentSequence: 77,
		SnapshotRecords: []*streamv1.StreamRecord{
			{
				Sequence:       77,
				TimestampMs:    time.Now().UnixMilli(),
				Signal:         streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_LOG,
				Severity:       streamv1.StreamSeverity_STREAM_SEVERITY_ERROR,
				SpanDurationMs: 640,
				TraceId:        "4bf92f3577b34da6a3ce929d6b24b430",
				Entity: &streamv1.StreamEntity{
					Cluster: "local-k8s", Namespace: "commerce", Application: "checkout-api",
					Kind: "Pod", Name: "checkout-api-canary-1",
				},
				Summary: `{"ts":"2026-12-18T04:18:52Z","level":"error","method":"POST","path":"/api/v2/checkout","status":503,"latency_ms":640,"db_pool":"exhausted","msg":"pgxpool acquire timeout"}`,
				Body:    `{"ts":"2026-12-18T04:18:52Z","level":"error","method":"POST","path":"/api/v2/checkout","status":503,"latency_ms":640,"db_pool":"exhausted","msg":"pgxpool acquire timeout"}`,
				Labels:  map[string]string{"role": "canary", "revision": "v2.15.0-rc2"},
			},
		},
	})

	out := m.View()
	require.Contains(t, out, "pgxpool acquire timeout")
	require.Contains(t, out, "HTTP & TRACE")
	require.Contains(t, out, "K8S & ROLLOUT")
	require.Contains(t, out, "RUNTIME & POOLS")
	require.Contains(t, out, "v2.15.0-rc2")
	require.Contains(t, out, "503")

	// Smart JSON pod log formatter vs Raw JSON toggle
	rawJSONLog := `{"ts":"2026-12-18T04:18:52.563942Z","level":"error","method":"POST","path":"/api/v2/checkout","status":503,"latency_ms":640,"msg":"pgxpool acquire timeout","trace_id":"4bf92f3577b34da6"}`
	parsedLine := m.theme.formatTUIPodLogLine(rawJSONLog, 110, false)
	require.Contains(t, parsedLine, "04:18:52")
	require.Contains(t, parsedLine, "503")
	require.Contains(t, parsedLine, "/api/v2/checkout")
	require.Contains(t, parsedLine, "pgxpool acquire timeout")
	require.NotContains(t, parsedLine, `{"ts":`)

	rawLine := m.theme.formatTUIPodLogLine(rawJSONLog, 110, true)
	require.Contains(t, rawLine, `{"ts":`)
}

func drainBatchCmd(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	msg := execCmdWithTimeout(t, cmd, 3*time.Second)
	if batch, ok := msg.(tea.BatchMsg); ok {
		out := make([]tea.Msg, 0, len(batch))
		for _, sub := range batch {
			if sub != nil {
				out = append(out, execCmdWithTimeout(t, sub, 3*time.Second))
			}
		}
		return out
	}
	return []tea.Msg{msg}
}
