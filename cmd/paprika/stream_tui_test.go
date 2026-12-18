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

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/require"

	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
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

	m := newStreamTUIModel(ctx, client, client, streamUIConfig{snapshotLimit: 50})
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
	m := newStreamTUIModel(context.Background(), nil, nil, streamUIConfig{})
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
	_, err := parseStreamTUITab("bogus")
	require.ErrorContains(t, err, "unknown --tab value")
}
