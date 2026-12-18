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
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

const (
	maxStreamTUIRecords = 2000
	maxRateSamples      = 24
	tuiDefaultWidth     = 128
	tuiDefaultHeight    = 36
	tuiWideSplitMinCols = 112
)

type streamTUITab int

const (
	tabStream streamTUITab = iota
	tabAnomalies
	tabRecorder
	tabHorizon
	tabApp
)

const streamTUITabCount = 5

type streamTUIModal int

const (
	modalNone streamTUIModal = iota
	modalSearch
	modalViews
	modalSaveView
	modalDrilldown
	modalHelp
)

type streamConnState int

const (
	connConnecting streamConnState = iota
	connLive
	connReconnecting
)

type streamFrameMsg struct {
	gen uint64
	msg *streamv1.WatchStreamResponse
}

type streamErrMsg struct {
	gen uint64
	err error
}

type streamReconnectMsg struct {
	gen uint64
}

type streamActionToastMsg struct {
	text  string
	isErr bool
}

type streamCapsuleLoadedMsg struct {
	capsule *streamv1.IncidentCapsule
	err     error
}

type streamSavedViewMutatedMsg struct {
	saved   *streamv1.SavedStreamQuery
	deleted string
	err     error
}

type streamTickMsg time.Time

type streamUIConfig struct {
	savedQueryID  string
	initialTab    streamTUITab
	snapshotLimit int32
	baseFilter    *streamv1.StreamFilter
	serverBaseURL string
	paprikaClient v1connect.PaprikaServiceClient
	openBrowser   func(context.Context, string) error
}

func streamUICmd(
	ctx context.Context,
	paprikaClientFn func() (v1connect.PaprikaServiceClient, error),
	clientFn func() (streamv1connect.StreamServiceClient, error),
	watchClientFn func() (streamv1connect.StreamServiceClient, error),
	serverURLFn func() string,
) *cobra.Command {
	var (
		savedQueryID  string
		tabName       string
		snapshotLimit int32
		filters       streamFilterFlags
	)
	cmd := &cobra.Command{
		Use:     "ui",
		Aliases: []string{"tui", "watch", "live", "console"},
		Short:   "Launch the interactive full-screen Paprika Stream TUI",
		Long: `Launch the interactive terminal interface for Paprika Stream.

Features live WatchStream server streaming with automatic cursor resumption,
saved view switching & creation, split record inspector, in-TUI App & Pod Logs
view, interactive drilldowns to Web Dashboards/Alerts/Traces, anomaly triage,
Black-Box Flight Recorder capsule forensics, CEL triggers, and Horizon telemetry.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			tab, err := parseStreamTUITab(tabName)
			if err != nil {
				return err
			}
			filter, err := filters.toProto()
			if err != nil {
				return err
			}
			unaryClient, err := clientFn()
			if err != nil {
				return fmt.Errorf("create stream client: %w", err)
			}
			watchClient, err := watchClientFn()
			if err != nil {
				return fmt.Errorf("create stream watch client: %w", err)
			}
			var pClient v1connect.PaprikaServiceClient
			if paprikaClientFn != nil {
				if pc, pcErr := paprikaClientFn(); pcErr == nil {
					pClient = pc
				}
			}
			var serverURL string
			if serverURLFn != nil {
				serverURL = strings.TrimSpace(serverURLFn())
			}
			model := newStreamTUIModel(ctx, unaryClient, watchClient, &streamUIConfig{
				savedQueryID:  strings.TrimSpace(savedQueryID),
				initialTab:    tab,
				snapshotLimit: snapshotLimit,
				baseFilter:    filter,
				serverBaseURL: serverURL,
				paprikaClient: pClient,
			})
			defer model.closeStream()
			prog := tea.NewProgram(model, tea.WithContext(ctx), tea.WithAltScreen(), tea.WithMouseCellMotion())
			if _, err := prog.Run(); err != nil {
				return fmt.Errorf("run stream TUI: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&savedQueryID, "saved", "", "Start with a saved stream view ID active")
	cmd.Flags().StringVar(&tabName, "tab", "stream", "Initial tab: stream, anomalies, recorder, horizon, app")
	cmd.Flags().Int32Var(&snapshotLimit, "limit", 250, "Initial hot-horizon snapshot record limit")
	filters.register(cmd)
	return cmd
}

func parseStreamTUITab(raw string) (streamTUITab, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "stream", "live":
		return tabStream, nil
	case "anomalies", "anomaly":
		return tabAnomalies, nil
	case "recorder", "capsules", "triggers":
		return tabRecorder, nil
	case "horizon", "focus", "rollouts":
		return tabHorizon, nil
	case "app", "application", "apps":
		return tabApp, nil
	default:
		return tabStream, fmt.Errorf("unknown --tab value %q (valid: stream, anomalies, recorder, horizon, app)", raw)
	}
}

type streamTUIModel struct {
	rootCtx       context.Context
	paprikaClient v1connect.PaprikaServiceClient
	unaryClient   streamv1connect.StreamServiceClient
	watchClient   streamv1connect.StreamServiceClient
	serverBaseURL string
	openBrowser   func(context.Context, string) error
	theme         streamTUITheme
	spinner       spinner.Model
	now           time.Time

	width  int
	height int

	tab     streamTUITab
	prevTab streamTUITab
	modal   streamTUIModal

	// Live stream transport state
	connState    streamConnState
	connErr      string
	streamGen    uint64
	streamCancel context.CancelFunc
	streamCh     chan tea.Msg
	reconnects   int
	latestSeq    uint64
	oldestSeq    uint64
	resyncNeeded bool
	paused       bool
	inspectorOn  bool

	// Active filter & saved view state
	savedQueryID  string
	baseFilter    *streamv1.StreamFilter
	minSeverity   streamv1.StreamSeverity
	signalCycle   int
	searchQuery   string
	snapshotLimit int32

	// Ring & live data synced from WatchStream
	records        []*streamv1.StreamRecord
	pendingRecords []*streamv1.StreamRecord
	anomalies      []*streamv1.AnomalyEvent
	capsules       []*streamv1.IncidentCapsuleSummary
	contagions     []*streamv1.ContagionAlert
	triggers       []*streamv1.RecordingTriggerRule
	savedQueries   []*streamv1.SavedStreamQuery
	focusTargets   []*streamv1.FocusTarget
	rolloutGuards  []*streamv1.RolloutGuardStatus
	waveBreakers   []*streamv1.WaveBreaker
	horizon        *streamv1.HorizonStats
	recorderStats  *streamv1.FlightRecorderStats
	rateHistory    []float64

	// Cursor indices per view
	streamCursor   int
	streamScroll   int
	anomalyCursor  int
	capsuleCursor  int
	triggerCursor  int
	showTriggers   bool
	loadedCapsule  *streamv1.IncidentCapsule
	loadingCapsule bool

	// Interactive inputs & modals
	searchInput     tuiTextInput
	viewsCursor     int
	saveNameInput   tuiTextInput
	saveTagsInput   tuiTextInput
	saveFieldIdx    int
	savePinned      bool
	saveBgCRD       bool
	drilldownItems  []tuiDrilldownItem
	drilldownCursor int

	// In-TUI Application View & Live Pod Logs state
	appCluster     string
	appNS          string
	appName        string
	appData        *paprikav1.Application
	appTree        []*paprikav1.ResourceTreeNode
	appTreeCursor  int
	appLoading     bool
	appLoadErr     string
	appShowLogs    bool
	appLogsRawJSON bool
	appLogsLoading bool
	appLogsTarget  string
	appLogLines    []string
	appLogScroll   int

	// Ephemeral feedback toast
	toast      string
	toastIsErr bool
	toastUntil time.Time
}

var tuiSignalCycleOrder = []struct {
	label   string
	signals []streamv1.StreamSignalKind
}{
	{label: "ALL", signals: nil},
	{label: "ANOM", signals: []streamv1.StreamSignalKind{streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ANOMALY}},
	{label: "K8S", signals: []streamv1.StreamSignalKind{
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_EVENT,
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE,
	}},
	{label: "LOG", signals: []streamv1.StreamSignalKind{streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_LOG}},
	{label: "METR", signals: []streamv1.StreamSignalKind{streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_METRIC}},
	{label: "TRCE", signals: []streamv1.StreamSignalKind{streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_TRACE}},
	{label: "ALRT", signals: []streamv1.StreamSignalKind{streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ALERT}},
	{label: "ROLL", signals: []streamv1.StreamSignalKind{streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ROLLOUT}},
}

func newStreamTUIModel(
	ctx context.Context,
	unaryClient, watchClient streamv1connect.StreamServiceClient,
	cfg *streamUIConfig,
) *streamTUIModel {
	if cfg == nil {
		cfg = &streamUIConfig{}
	}
	sp := spinner.New()
	sp.Spinner = spinner.Dot

	si := newTUITextInput("Search text or DSL (e.g. kind:Certificate status:Degraded)", 56, 256)
	saveName := newTUITextInput("e.g. Cert-Manager CRDs", 44, 80)
	saveTags := newTUITextInput("comma-separated tags (e.g. crd, tls)", 44, 80)

	limit := cfg.snapshotLimit
	if limit <= 0 {
		limit = 250
	}
	m := &streamTUIModel{
		rootCtx:       ctx,
		paprikaClient: cfg.paprikaClient,
		unaryClient:   unaryClient,
		watchClient:   watchClient,
		serverBaseURL: cfg.serverBaseURL,
		openBrowser:   cfg.openBrowser,
		theme:         newStreamTUITheme(),
		spinner:       sp,
		now:           time.Now(),
		width:         tuiDefaultWidth,
		height:        tuiDefaultHeight,
		tab:           cfg.initialTab,
		connState:     connConnecting,
		inspectorOn:   true,
		savedQueryID:  cfg.savedQueryID,
		baseFilter:    cfg.baseFilter,
		snapshotLimit: limit,
		searchInput:   si,
		saveNameInput: saveName,
		saveTagsInput: saveTags,
		savePinned:    true,
	}
	if cfg.baseFilter != nil {
		m.minSeverity = cfg.baseFilter.GetMinSeverity()
		m.searchQuery = cfg.baseFilter.GetSearch()
		m.searchInput.SetValue(m.searchQuery)
	}
	return m
}

func (m *streamTUIModel) Init() tea.Cmd {
	return tea.Batch(
		m.spinner.Tick,
		m.clockTickCmd(),
		m.restartStream(false),
	)
}

func (m *streamTUIModel) clockTickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return streamTickMsg(t)
	})
}

func (m *streamTUIModel) closeStream() {
	if m.streamCancel != nil {
		m.streamCancel()
		m.streamCancel = nil
	}
}

func (m *streamTUIModel) effectiveFilter() *streamv1.StreamFilter {
	f := &streamv1.StreamFilter{}
	if m.baseFilter != nil {
		f.Clusters = append([]string(nil), m.baseFilter.GetClusters()...)
		f.Namespaces = append([]string(nil), m.baseFilter.GetNamespaces()...)
		f.Applications = append([]string(nil), m.baseFilter.GetApplications()...)
		f.Kinds = append([]string(nil), m.baseFilter.GetKinds()...)
		f.ApiVersions = append([]string(nil), m.baseFilter.GetApiVersions()...)
		f.ApiGroups = append([]string(nil), m.baseFilter.GetApiGroups()...)
		f.Reasons = append([]string(nil), m.baseFilter.GetReasons()...)
		f.CelExpression = m.baseFilter.GetCelExpression()
	}
	if sigs := tuiSignalCycleOrder[m.signalCycle].signals; len(sigs) > 0 {
		f.Signals = append([]streamv1.StreamSignalKind(nil), sigs...)
	} else if m.baseFilter != nil && len(m.baseFilter.GetSignals()) > 0 {
		f.Signals = append([]streamv1.StreamSignalKind(nil), m.baseFilter.GetSignals()...)
	}
	if m.minSeverity != streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED {
		f.MinSeverity = m.minSeverity
	}
	if trimmed := strings.TrimSpace(m.searchQuery); trimmed != "" {
		f.Search = trimmed
	}
	if isStreamFilterEmpty(f) && f.GetCelExpression() == "" {
		return nil
	}
	return f
}

func (m *streamTUIModel) restartStream(resumeCursor bool) tea.Cmd {
	m.closeStream()
	if m.watchClient == nil {
		return nil
	}
	m.streamGen++
	gen := m.streamGen
	m.connState = connConnecting
	m.connErr = ""
	if !resumeCursor {
		m.records = nil
		m.pendingRecords = nil
		m.streamCursor = 0
		m.streamScroll = 0
		m.latestSeq = 0
	}

	req := &streamv1.WatchStreamRequest{
		SavedQueryId:             m.savedQueryID,
		Filter:                   m.effectiveFilter(),
		HeartbeatIntervalSeconds: 10,
		IncludeSnapshot:          !resumeCursor,
		SnapshotLimit:            m.snapshotLimit,
	}
	if resumeCursor && m.latestSeq > 0 {
		req.AfterSequence = m.latestSeq
	}

	streamCtx, cancel := context.WithCancel(m.rootCtx)
	ch := make(chan tea.Msg, 256)
	m.streamCancel = cancel
	m.streamCh = ch

	go pumpWatchStream(streamCtx, m.watchClient, gen, req, ch)
	return waitForStreamMsg(ch)
}

func pumpWatchStream(
	ctx context.Context,
	client streamv1connect.StreamServiceClient,
	gen uint64,
	req *streamv1.WatchStreamRequest,
	ch chan<- tea.Msg,
) {
	stream, err := client.WatchStream(ctx, connect.NewRequest(req))
	if err != nil {
		sendStreamMsg(ctx, ch, streamErrMsg{gen: gen, err: err})
		return
	}
	defer func() {
		if closeErr := stream.Close(); closeErr != nil {
			slog.Debug("stream watch close error", "error", closeErr)
		}
	}()

	for stream.Receive() {
		if !sendStreamMsg(ctx, ch, streamFrameMsg{gen: gen, msg: stream.Msg()}) {
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	recvErr := stream.Err()
	if recvErr == nil {
		recvErr = errors.New("stream closed by server")
	}
	sendStreamMsg(ctx, ch, streamErrMsg{gen: gen, err: recvErr})
}

func sendStreamMsg(ctx context.Context, ch chan<- tea.Msg, msg tea.Msg) bool {
	select {
	case ch <- msg:
		return true
	case <-ctx.Done():
		return false
	}
}

func waitForStreamMsg(ch <-chan tea.Msg) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}

func (m *streamTUIModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if handled, cmd := m.handleSystemMsg(msg); handled {
		return m, cmd
	}
	return m.handleAsyncMsg(msg)
}

func (m *streamTUIModel) handleSystemMsg(msg tea.Msg) (bool, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(60, msg.Width)
		m.height = max(18, msg.Height)
		return true, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return true, cmd
	case streamTickMsg:
		m.now = time.Time(msg)
		if m.toast != "" && m.now.After(m.toastUntil) {
			m.toast = ""
		}
		return true, m.clockTickCmd()
	case tea.MouseMsg:
		m.handleMouse(msg)
		return true, nil
	case tea.KeyMsg:
		_, cmd := m.handleKey(msg)
		return true, cmd
	default:
		return false, nil
	}
}

func (m *streamTUIModel) handleAsyncMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case streamFrameMsg:
		return m.handleStreamFrame(msg)
	case streamErrMsg:
		return m.handleStreamErr(msg)
	case streamReconnectMsg:
		if msg.gen != m.streamGen {
			return m, nil
		}
		return m, m.restartStream(m.latestSeq > 0)
	case streamActionToastMsg:
		m.setToast(msg.text, msg.isErr)
		return m, nil
	case streamCapsuleLoadedMsg:
		return m.handleCapsuleLoaded(msg), nil
	case streamSavedViewMutatedMsg:
		return m.handleSavedViewMutated(msg)
	default:
		return m.handleDrilldownAsyncMsg(msg)
	}
}

func (m *streamTUIModel) handleDrilldownAsyncMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case streamAppLoadedMsg:
		m.handleAppLoaded(&msg)
		return m, nil
	case streamLogsLoadedMsg:
		m.handleLogsLoaded(msg)
		return m, nil
	case streamBrowserOpenedMsg:
		if msg.err != nil {
			m.setToast("Open browser failed: "+msg.err.Error(), true)
		} else {
			m.setToast("Opened "+msg.url, false)
		}
		return m, nil
	default:
		return m, nil
	}
}

func (m *streamTUIModel) handleStreamFrame(frame streamFrameMsg) (tea.Model, tea.Cmd) {
	if frame.gen != m.streamGen {
		return m, nil
	}
	m.connState = connLive
	m.connErr = ""
	m.reconnects = 0

	switch payload := frame.msg.GetPayload().(type) {
	case *streamv1.WatchStreamResponse_Handshake:
		m.applyHandshake(payload.Handshake)
	case *streamv1.WatchStreamResponse_Batch:
		m.applyRecordBatch(payload.Batch)
	case *streamv1.WatchStreamResponse_Anomaly:
		m.upsertAnomaly(payload.Anomaly.GetEvent())
	case *streamv1.WatchStreamResponse_Telemetry:
		m.applyTelemetry(payload.Telemetry)
	case *streamv1.WatchStreamResponse_Heartbeat:
		if hb := payload.Heartbeat; hb != nil {
			m.latestSeq = max(m.latestSeq, hb.GetSequence())
			m.resyncNeeded = hb.GetResyncRequired()
		}
	}
	return m, waitForStreamMsg(m.streamCh)
}

func (m *streamTUIModel) handleStreamErr(msg streamErrMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.streamGen {
		return m, nil
	}
	m.connState = connReconnecting
	m.connErr = friendlyError(msg.err).Error()
	m.reconnects++
	delay := min(5*time.Second, time.Duration(m.reconnects)*600*time.Millisecond)
	gen := m.streamGen
	return m, tea.Tick(delay, func(time.Time) tea.Msg {
		return streamReconnectMsg{gen: gen}
	})
}

func (m *streamTUIModel) applyHandshake(hs *streamv1.StreamHandshake) {
	if hs == nil {
		return
	}
	m.latestSeq = max(m.latestSeq, hs.GetCurrentSequence())
	m.oldestSeq = hs.GetOldestSequence()
	m.resyncNeeded = hs.GetResyncRequired()
	m.horizon = hs.GetHorizon()
	m.recordRateSample(hs.GetHorizon())
	m.focusTargets = hs.GetFocusTargets()
	m.anomalies = hs.GetAnomalies()
	m.recorderStats = hs.GetRecorderStats()
	m.contagions = hs.GetContagions()
	m.capsules = hs.GetCapsules()
	m.rolloutGuards = hs.GetRolloutGuards()
	m.waveBreakers = hs.GetWaveBreakers()
	m.triggers = hs.GetRecordingTriggers()
	m.savedQueries = hs.GetSavedQueries()

	if snap := hs.GetSnapshotRecords(); len(snap) > 0 {
		m.prependRecords(snap, false)
	}
	m.clampAllCursors()
}

func (m *streamTUIModel) applyRecordBatch(batch *streamv1.StreamRecordBatch) {
	if batch == nil {
		return
	}
	m.latestSeq = max(m.latestSeq, batch.GetLatestSequence())
	recs := batch.GetRecords()
	if len(recs) == 0 {
		return
	}
	if m.paused {
		m.pendingRecords = append(m.pendingRecords, recs...)
		if len(m.pendingRecords) > maxStreamTUIRecords {
			m.pendingRecords = m.pendingRecords[len(m.pendingRecords)-maxStreamTUIRecords:]
		}
		return
	}
	m.prependRecords(recs, true)
}

func (m *streamTUIModel) prependRecords(incoming []*streamv1.StreamRecord, shiftCursor bool) {
	if len(incoming) == 0 {
		return
	}
	seen := make(map[uint64]struct{}, len(m.records)+len(incoming))
	merged := make([]*streamv1.StreamRecord, 0, min(maxStreamTUIRecords, len(m.records)+len(incoming)))
	for i := len(incoming) - 1; i >= 0; i-- {
		merged = m.appendUniqueRecord(merged, seen, incoming[i])
	}
	added := len(merged)
	for _, existing := range m.records {
		if len(merged) >= maxStreamTUIRecords {
			break
		}
		merged = m.appendUniqueRecord(merged, seen, existing)
	}
	m.records = merged
	if shiftCursor && m.streamCursor > 0 {
		m.streamCursor += added
	}
	m.clampAllCursors()
}

func (m *streamTUIModel) appendUniqueRecord(
	dst []*streamv1.StreamRecord,
	seen map[uint64]struct{},
	rec *streamv1.StreamRecord,
) []*streamv1.StreamRecord {
	if rec == nil {
		return dst
	}
	if seq := rec.GetSequence(); seq > 0 {
		if _, dup := seen[seq]; dup {
			return dst
		}
		seen[seq] = struct{}{}
		m.latestSeq = max(m.latestSeq, seq)
	}
	return append(dst, rec)
}

func (m *streamTUIModel) applyTelemetry(tel *streamv1.FocusTelemetryUpdate) {
	if tel == nil {
		return
	}
	if tel.GetHorizon() != nil {
		m.horizon = tel.GetHorizon()
		m.recordRateSample(tel.GetHorizon())
	}
	m.focusTargets = tel.GetFocusTargets()
	if tel.GetRecorderStats() != nil {
		m.recorderStats = tel.GetRecorderStats()
	}
	m.contagions = tel.GetContagions()
	m.capsules = tel.GetCapsules()
	m.rolloutGuards = tel.GetRolloutGuards()
	m.waveBreakers = tel.GetWaveBreakers()
	m.triggers = tel.GetRecordingTriggers()
	m.savedQueries = tel.GetSavedQueries()
	m.clampAllCursors()
}

func (m *streamTUIModel) recordRateSample(h *streamv1.HorizonStats) {
	if h == nil {
		return
	}
	m.rateHistory = append(m.rateHistory, h.GetIngestRatePerSec())
	if len(m.rateHistory) > maxRateSamples {
		m.rateHistory = m.rateHistory[len(m.rateHistory)-maxRateSamples:]
	}
}

func (m *streamTUIModel) upsertAnomaly(ev *streamv1.AnomalyEvent) {
	if ev == nil {
		return
	}
	for i, existing := range m.anomalies {
		if existing.GetId() == ev.GetId() {
			m.anomalies[i] = ev
			return
		}
	}
	m.anomalies = append([]*streamv1.AnomalyEvent{ev}, m.anomalies...)
	m.clampAllCursors()
}

func (m *streamTUIModel) handleCapsuleLoaded(msg streamCapsuleLoadedMsg) *streamTUIModel {
	m.loadingCapsule = false
	if msg.err != nil {
		m.setToast("Load capsule failed: "+friendlyError(msg.err).Error(), true)
		return m
	}
	m.loadedCapsule = msg.capsule
	return m
}

func (m *streamTUIModel) handleSavedViewMutated(msg streamSavedViewMutatedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.setToast("Saved view failed: "+friendlyError(msg.err).Error(), true)
		return m, nil
	}
	if msg.saved != nil {
		m.upsertLocalSavedQuery(msg.saved)
		m.savedQueryID = msg.saved.GetId()
		m.modal = modalNone
		m.setToast(fmt.Sprintf("Saved view %q (%s)", msg.saved.GetId(), msg.saved.GetName()), false)
		return m, m.restartStream(false)
	}
	if msg.deleted != "" {
		m.removeLocalSavedQuery(msg.deleted)
		m.setToast(fmt.Sprintf("Deleted view %q", msg.deleted), false)
		if m.savedQueryID == msg.deleted {
			m.savedQueryID = ""
			return m, m.restartStream(false)
		}
	}
	return m, nil
}

func (m *streamTUIModel) upsertLocalSavedQuery(q *streamv1.SavedStreamQuery) {
	for i, existing := range m.savedQueries {
		if existing.GetId() == q.GetId() {
			m.savedQueries[i] = q
			return
		}
	}
	m.savedQueries = append([]*streamv1.SavedStreamQuery{q}, m.savedQueries...)
}

func (m *streamTUIModel) removeLocalSavedQuery(id string) {
	out := m.savedQueries[:0]
	for _, q := range m.savedQueries {
		if q.GetId() != id {
			out = append(out, q)
		}
	}
	m.savedQueries = out
	m.clampAllCursors()
}

func (m *streamTUIModel) setToast(text string, isErr bool) {
	m.toast = text
	m.toastIsErr = isErr
	m.toastUntil = m.now.Add(4 * time.Second)
}

func (m *streamTUIModel) handleMouse(msg tea.MouseMsg) {
	if m.modal != modalNone {
		return
	}
	if msg.Button == tea.MouseButtonWheelUp {
		m.moveCursor(-3)
		return
	}
	if msg.Button == tea.MouseButtonWheelDown {
		m.moveCursor(3)
	}
}

func (m *streamTUIModel) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		m.closeStream()
		return m, tea.Quit
	}
	if m.modal != modalNone {
		return m.handleModalKey(msg)
	}
	return m.handleMainKey(msg)
}

func (m *streamTUIModel) handleModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.modal {
	case modalSearch:
		return m.handleSearchModalKey(msg)
	case modalViews:
		return m.handleViewsModalKey(msg)
	case modalSaveView:
		return m.handleSaveViewModalKey(msg)
	case modalDrilldown:
		return m.handleDrilldownModalKey(msg)
	case modalHelp:
		if isHelpDismissKey(msg.String()) {
			m.modal = modalNone
		}
		return m, nil
	case modalNone:
		return m, nil
	default:
		return m, nil
	}
}

func (m *streamTUIModel) handleMainKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if handled, cmd := m.handleTabKey(key); handled {
		return m, cmd
	}
	if handled := m.handleScrollKey(key); handled {
		return m, nil
	}
	if handled, cmd := m.handleFilterKey(key); handled {
		return m, cmd
	}
	return m.handleActionKey(key)
}

var directTabKeys = map[string]streamTUITab{
	"1": tabStream,
	"2": tabAnomalies,
	"3": tabRecorder,
	"4": tabHorizon,
	"5": tabApp,
}

func (m *streamTUIModel) handleTabKey(key string) (bool, tea.Cmd) {
	if target, ok := directTabKeys[key]; ok {
		m.tab = target
		return true, m.maybeLoadSelectedCapsuleCmd()
	}
	switch key {
	case "q":
		m.closeStream()
		return true, tea.Quit
	case "?":
		m.modal = modalHelp
		return true, nil
	case "tab":
		m.tab = (m.tab + 1) % streamTUITabCount
		return true, m.maybeLoadSelectedCapsuleCmd()
	case "shift+tab":
		m.tab = (m.tab + streamTUITabCount - 1) % streamTUITabCount
		return true, m.maybeLoadSelectedCapsuleCmd()
	case "b", "esc":
		if m.tab == tabApp {
			m.tab = m.prevTab
			return true, nil
		}
		return false, nil
	default:
		return false, nil
	}
}

func (m *streamTUIModel) handleScrollKey(key string) bool {
	switch key {
	case "j", "down":
		m.moveCursor(1)
	case "k", "up":
		m.moveCursor(-1)
	case "pgdown", "ctrl+d":
		m.moveCursor(10)
	case "pgup", "ctrl+u":
		m.moveCursor(-10)
	case "g", "home":
		m.jumpCursorTop()
	case "G", "end":
		m.jumpLiveOrBottom()
	default:
		return false
	}
	return true
}

func (m *streamTUIModel) handleFilterKey(key string) (bool, tea.Cmd) {
	switch key {
	case "/":
		m.modal = modalSearch
		m.searchInput.SetValue(m.searchQuery)
		m.searchInput.Focus()
		return true, nil
	case "v":
		m.modal = modalViews
		m.viewsCursor = m.activeSavedViewIndex()
		return true, nil
	case "S":
		return true, m.openSaveViewModal()
	case "s":
		m.cycleSeverity()
		return true, m.restartStream(false)
	case "t":
		m.signalCycle = (m.signalCycle + 1) % len(tuiSignalCycleOrder)
		m.setToast("Signal filter: "+tuiSignalCycleOrder[m.signalCycle].label, false)
		return true, m.restartStream(false)
	case "[":
		return true, m.stepSavedView(-1)
	case "]":
		return true, m.stepSavedView(1)
	case "c":
		m.savedQueryID = ""
		m.baseFilter = nil
		m.minSeverity = streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED
		m.signalCycle = 0
		m.searchQuery = ""
		m.searchInput.SetValue("")
		m.setToast("Cleared all filters & active saved view", false)
		return true, m.restartStream(false)
	default:
		return false, nil
	}
}

func (m *streamTUIModel) handleActionKey(key string) (tea.Model, tea.Cmd) {
	if handled, cmd := m.handleDrilldownShortcutKey(key); handled {
		return m, cmd
	}
	switch key {
	case "i":
		m.inspectorOn = !m.inspectorOn
		return m, nil
	case "p":
		if m.tab == tabRecorder && !m.showTriggers {
			return m, m.toggleSelectedCapsulePinCmd()
		}
		m.togglePause()
		return m, nil
	case "enter":
		return m.handleEnterKey()
	case "P":
		return m, m.pinSelectedScopeCmd()
	case "R":
		return m, m.triggerSelectedCaptureCmd()
	default:
		return m, m.handleTabSpecificActionKey(key)
	}
}

func (m *streamTUIModel) handleDrilldownShortcutKey(key string) (bool, tea.Cmd) {
	switch key {
	case "d":
		m.openDrilldownModal()
		return true, nil
	case "A":
		return true, m.openAppViewFromCurrentSelection(false)
	case "L":
		if m.tab == tabApp && m.appShowLogs {
			m.appShowLogs = false
			return true, nil
		}
		if m.tab == tabApp {
			return true, m.loadSelectedTreeNodeLogsCmd()
		}
		return true, m.openAppViewFromCurrentSelection(true)
	case "o":
		return true, m.openPrimaryWebDrilldownCmd()
	case "f":
		return true, m.filterStreamFromSelectionCmd()
	default:
		return false, nil
	}
}

func (m *streamTUIModel) filterStreamFromSelectionCmd() tea.Cmd {
	sc := m.currentDrilldownScope()
	if sc.namespace == "" || sc.application == "" {
		m.setToast("Select a workload record to filter stream", true)
		return nil
	}
	return m.filterStreamToScope(sc.cluster, sc.namespace, sc.application)
}

func isHelpDismissKey(k string) bool {
	return k == "esc" || k == "?" || k == "q" || k == "enter"
}

func (m *streamTUIModel) handleTabSpecificActionKey(key string) tea.Cmd {
	switch m.tab {
	case tabAnomalies:
		return m.handleAnomalyActionKey(key)
	case tabRecorder:
		if key == "T" {
			m.showTriggers = !m.showTriggers
			m.clampAllCursors()
		}
	case tabHorizon:
		return m.handleHorizonActionKey(key)
	case tabApp:
		if key == "r" {
			return m.refreshAppTabCmd()
		}
		if key == "J" {
			m.appLogsRawJSON = !m.appLogsRawJSON
			mode := "Smart parsed JSON logs"
			if m.appLogsRawJSON {
				mode = "Raw JSON pod logs"
			}
			m.setToast("Log view: "+mode, false)
		}
	case tabStream:
	}
	return nil
}

func (m *streamTUIModel) refreshAppTabCmd() tea.Cmd {
	if m.appNS == "" || m.appName == "" {
		return nil
	}
	if m.appShowLogs {
		return m.loadSelectedTreeNodeLogsCmd()
	}
	m.appLoading = true
	return m.loadAppViewCmd(m.appNS, m.appName)
}

func (m *streamTUIModel) handleAnomalyActionKey(key string) tea.Cmd {
	if key == "a" {
		return m.ackSelectedAnomalyCmd(false)
	}
	if key == "x" {
		return m.ackSelectedAnomalyCmd(true)
	}
	return nil
}

func (m *streamTUIModel) handleHorizonActionKey(key string) tea.Cmd {
	if key == "+" || key == "=" {
		return m.adjustHotWindowCmd(60)
	}
	if key == "-" || key == "_" {
		return m.adjustHotWindowCmd(-60)
	}
	return nil
}

func (m *streamTUIModel) handleEnterKey() (tea.Model, tea.Cmd) {
	switch m.tab {
	case tabStream:
		m.inspectorOn = !m.inspectorOn
		return m, nil
	case tabRecorder:
		if m.showTriggers {
			return m, m.toggleSelectedTriggerCmd()
		}
		return m, m.loadSelectedCapsuleCmd()
	case tabApp:
		return m, m.loadSelectedTreeNodeLogsCmd()
	case tabAnomalies, tabHorizon:
		return m, nil
	default:
		return m, nil
	}
}

func (m *streamTUIModel) handleSearchModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.modal = modalNone
		m.searchInput.Blur()
		return m, nil
	case "enter":
		m.searchQuery = strings.TrimSpace(m.searchInput.Value())
		m.modal = modalNone
		m.searchInput.Blur()
		return m, m.restartStream(false)
	default:
		m.searchInput.UpdateKey(msg)
		return m, nil
	}
}

func (m *streamTUIModel) handleViewsModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "v":
		m.modal = modalNone
		return m, nil
	case "j", "down":
		m.viewsCursor = clampInt(m.viewsCursor+1, 0, max(0, len(m.savedQueries)-1))
		return m, nil
	case "k", "up":
		m.viewsCursor = clampInt(m.viewsCursor-1, 0, max(0, len(m.savedQueries)-1))
		return m, nil
	case "enter":
		return m, m.applyHighlightedSavedView()
	case "c":
		m.savedQueryID = ""
		m.modal = modalNone
		m.setToast("Cleared active saved view", false)
		return m, m.restartStream(false)
	case "d":
		return m, m.deleteHighlightedSavedView()
	default:
		return m, nil
	}
}

func (m *streamTUIModel) applyHighlightedSavedView() tea.Cmd {
	if m.viewsCursor < 0 || m.viewsCursor >= len(m.savedQueries) {
		return nil
	}
	m.applySavedView(m.savedQueries[m.viewsCursor])
	m.modal = modalNone
	return m.restartStream(false)
}

func (m *streamTUIModel) deleteHighlightedSavedView() tea.Cmd {
	if m.viewsCursor < 0 || m.viewsCursor >= len(m.savedQueries) {
		return nil
	}
	return m.deleteSavedViewCmd(m.savedQueries[m.viewsCursor].GetId())
}

func (m *streamTUIModel) openSaveViewModal() tea.Cmd {
	m.modal = modalSaveView
	m.saveFieldIdx = 0
	m.saveNameInput.SetValue("")
	m.saveTagsInput.SetValue("")
	m.savePinned = true
	m.saveBgCRD = m.baseFilter != nil && (len(m.baseFilter.GetKinds()) > 0 || len(m.baseFilter.GetApiVersions()) > 0)
	if active := m.activeSavedQuery(); active != nil {
		m.saveNameInput.SetValue(active.GetName())
		m.saveTagsInput.SetValue(strings.Join(active.GetTags(), ", "))
		m.savePinned = active.GetPinned()
		m.saveBgCRD = active.GetWatchBackground()
	}
	m.saveNameInput.Focus()
	m.saveTagsInput.Blur()
	return nil
}

func (m *streamTUIModel) handleSaveViewModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.modal = modalNone
		m.saveNameInput.Blur()
		m.saveTagsInput.Blur()
		return m, nil
	case "tab", "down":
		m.saveFieldIdx = (m.saveFieldIdx + 1) % 4
		m.syncSaveModalFocus()
		return m, nil
	case "shift+tab", "up":
		m.saveFieldIdx = (m.saveFieldIdx + 3) % 4
		m.syncSaveModalFocus()
		return m, nil
	case " ":
		if m.toggleSaveViewCheckbox() {
			return m, nil
		}
	case "enter":
		return m, m.submitSaveViewModal()
	default:
	}
	m.updateSaveViewInput(msg)
	return m, nil
}

func (m *streamTUIModel) toggleSaveViewCheckbox() bool {
	switch m.saveFieldIdx {
	case 2:
		m.savePinned = !m.savePinned
		return true
	case 3:
		m.saveBgCRD = !m.saveBgCRD
		return true
	default:
		return false
	}
}

func (m *streamTUIModel) submitSaveViewModal() tea.Cmd {
	name := strings.TrimSpace(m.saveNameInput.Value())
	if name == "" {
		m.setToast("Saved view name is required", true)
		return nil
	}
	return m.saveCurrentViewCmd(name)
}

func (m *streamTUIModel) updateSaveViewInput(msg tea.KeyMsg) {
	switch m.saveFieldIdx {
	case 0:
		m.saveNameInput.UpdateKey(msg)
	case 1:
		m.saveTagsInput.UpdateKey(msg)
	}
}

func (m *streamTUIModel) syncSaveModalFocus() {
	switch m.saveFieldIdx {
	case 0:
		m.saveNameInput.Focus()
		m.saveTagsInput.Blur()
	case 1:
		m.saveNameInput.Blur()
		m.saveTagsInput.Focus()
	default:
		m.saveNameInput.Blur()
		m.saveTagsInput.Blur()
	}
}

func (m *streamTUIModel) cycleSeverity() {
	switch m.minSeverity {
	case streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED, streamv1.StreamSeverity_STREAM_SEVERITY_INFO:
		m.minSeverity = streamv1.StreamSeverity_STREAM_SEVERITY_WARNING
	case streamv1.StreamSeverity_STREAM_SEVERITY_WARNING:
		m.minSeverity = streamv1.StreamSeverity_STREAM_SEVERITY_ERROR
	case streamv1.StreamSeverity_STREAM_SEVERITY_ERROR:
		m.minSeverity = streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL
	case streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL:
		m.minSeverity = streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED
	}
	label := "ALL"
	if m.minSeverity != streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED {
		label = formatStreamSeverity(m.minSeverity) + "+"
	}
	m.setToast("Severity filter: "+label, false)
}

func (m *streamTUIModel) activeSavedQuery() *streamv1.SavedStreamQuery {
	for _, q := range m.savedQueries {
		if q.GetId() == m.savedQueryID {
			return q
		}
	}
	return nil
}

func (m *streamTUIModel) activeSavedViewIndex() int {
	for i, q := range m.savedQueries {
		if q.GetId() == m.savedQueryID {
			return i
		}
	}
	return 0
}

func (m *streamTUIModel) applySavedView(q *streamv1.SavedStreamQuery) {
	if q == nil {
		return
	}
	m.savedQueryID = q.GetId()
	m.baseFilter = nil
	m.minSeverity = streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED
	m.signalCycle = 0
	m.searchQuery = ""
	m.searchInput.SetValue("")
	m.setToast(fmt.Sprintf("Switched to saved view %q", q.GetName()), false)
}

func (m *streamTUIModel) stepSavedView(delta int) tea.Cmd {
	if len(m.savedQueries) == 0 {
		return nil
	}
	// Index -1 represents "no saved view (all signals)".
	cur := -1
	for i, q := range m.savedQueries {
		if q.GetId() == m.savedQueryID {
			cur = i
			break
		}
	}
	total := len(m.savedQueries) + 1
	next := ((cur+1+delta)%total + total) % total
	if next == 0 {
		m.savedQueryID = ""
		m.setToast("View: All stream signals", false)
		return m.restartStream(false)
	}
	m.applySavedView(m.savedQueries[next-1])
	return m.restartStream(false)
}

func (m *streamTUIModel) togglePause() {
	m.paused = !m.paused
	if !m.paused && len(m.pendingRecords) > 0 {
		pending := m.pendingRecords
		m.pendingRecords = nil
		m.prependRecords(pending, false)
		m.streamCursor = 0
		m.streamScroll = 0
	}
}

func (m *streamTUIModel) moveCursor(delta int) {
	switch m.tab {
	case tabStream:
		m.streamCursor = clampInt(m.streamCursor+delta, 0, max(0, len(m.records)-1))
	case tabAnomalies:
		m.anomalyCursor = clampInt(m.anomalyCursor+delta, 0, max(0, len(m.anomalies)-1))
	case tabRecorder:
		if m.showTriggers {
			m.triggerCursor = clampInt(m.triggerCursor+delta, 0, max(0, len(m.triggers)-1))
		} else {
			m.capsuleCursor = clampInt(m.capsuleCursor+delta, 0, max(0, len(m.capsules)-1))
		}
	case tabApp:
		m.moveAppCursor(delta)
	case tabHorizon:
	}
}

func (m *streamTUIModel) moveAppCursor(delta int) {
	if m.appShowLogs && len(m.appLogLines) > 0 && (delta >= 5 || delta <= -5) {
		m.appLogScroll = clampInt(m.appLogScroll+delta, 0, max(0, len(m.appLogLines)-1))
		return
	}
	m.appTreeCursor = clampInt(m.appTreeCursor+delta, 0, max(0, len(m.appTree)-1))
}

func (m *streamTUIModel) jumpCursorTop() {
	switch m.tab {
	case tabStream:
		m.streamCursor = 0
		m.streamScroll = 0
	case tabAnomalies:
		m.anomalyCursor = 0
	case tabRecorder:
		if m.showTriggers {
			m.triggerCursor = 0
		} else {
			m.capsuleCursor = 0
		}
	case tabApp:
		m.appTreeCursor = 0
		m.appLogScroll = 0
	case tabHorizon:
	}
}

func (m *streamTUIModel) jumpLiveOrBottom() {
	if m.tab == tabStream {
		if m.paused {
			m.togglePause()
		}
		m.streamCursor = 0
		m.streamScroll = 0
		return
	}
	switch m.tab {
	case tabAnomalies:
		m.anomalyCursor = max(0, len(m.anomalies)-1)
	case tabRecorder:
		if m.showTriggers {
			m.triggerCursor = max(0, len(m.triggers)-1)
		} else {
			m.capsuleCursor = max(0, len(m.capsules)-1)
		}
	case tabApp:
		m.appTreeCursor = max(0, len(m.appTree)-1)
		m.appLogScroll = max(0, len(m.appLogLines)-1)
	case tabStream, tabHorizon:
	}
}

func (m *streamTUIModel) clampAllCursors() {
	m.streamCursor = clampInt(m.streamCursor, 0, max(0, len(m.records)-1))
	m.anomalyCursor = clampInt(m.anomalyCursor, 0, max(0, len(m.anomalies)-1))
	m.capsuleCursor = clampInt(m.capsuleCursor, 0, max(0, len(m.capsules)-1))
	m.triggerCursor = clampInt(m.triggerCursor, 0, max(0, len(m.triggers)-1))
	m.viewsCursor = clampInt(m.viewsCursor, 0, max(0, len(m.savedQueries)-1))
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (m *streamTUIModel) selectedRecord() *streamv1.StreamRecord {
	if m.streamCursor >= 0 && m.streamCursor < len(m.records) {
		return m.records[m.streamCursor]
	}
	return nil
}

func (m *streamTUIModel) selectedAnomaly() *streamv1.AnomalyEvent {
	if m.anomalyCursor >= 0 && m.anomalyCursor < len(m.anomalies) {
		return m.anomalies[m.anomalyCursor]
	}
	return nil
}

func (m *streamTUIModel) selectedCapsuleSummary() *streamv1.IncidentCapsuleSummary {
	if m.capsuleCursor >= 0 && m.capsuleCursor < len(m.capsules) {
		return m.capsules[m.capsuleCursor]
	}
	return nil
}

func (m *streamTUIModel) selectedTrigger() *streamv1.RecordingTriggerRule {
	if m.triggerCursor >= 0 && m.triggerCursor < len(m.triggers) {
		return m.triggers[m.triggerCursor]
	}
	return nil
}

func (m *streamTUIModel) maybeLoadSelectedCapsuleCmd() tea.Cmd {
	if m.tab != tabRecorder || m.showTriggers {
		return nil
	}
	sel := m.selectedCapsuleSummary()
	if sel == nil {
		return nil
	}
	if m.loadedCapsule != nil && m.loadedCapsule.GetSummary().GetId() == sel.GetId() {
		return nil
	}
	return m.loadSelectedCapsuleCmd()
}

func (m *streamTUIModel) loadSelectedCapsuleCmd() tea.Cmd {
	sel := m.selectedCapsuleSummary()
	if sel == nil || m.unaryClient == nil {
		return nil
	}
	m.loadingCapsule = true
	id := sel.GetId()
	ctx, client := m.rootCtx, m.unaryClient
	return func() tea.Msg {
		res, err := client.GetIncidentCapsule(ctx, connect.NewRequest(&streamv1.GetIncidentCapsuleRequest{
			CapsuleId: id,
		}))
		if err != nil {
			return streamCapsuleLoadedMsg{err: err}
		}
		return streamCapsuleLoadedMsg{capsule: res.Msg.GetCapsule()}
	}
}

func (m *streamTUIModel) ackSelectedAnomalyCmd(resolve bool) tea.Cmd {
	ev := m.selectedAnomaly()
	if ev == nil || m.unaryClient == nil {
		return nil
	}
	id := ev.GetId()
	ctx, client := m.rootCtx, m.unaryClient
	verb := "Acknowledged"
	if resolve {
		verb = "Resolved"
	}
	return func() tea.Msg {
		_, err := client.AcknowledgeAnomaly(ctx, connect.NewRequest(&streamv1.AcknowledgeAnomalyRequest{
			AnomalyId: id,
			Resolve:   resolve,
		}))
		if err != nil {
			return streamActionToastMsg{text: friendlyError(err).Error(), isErr: true}
		}
		return streamActionToastMsg{text: fmt.Sprintf("%s anomaly %s", verb, id)}
	}
}

func (m *streamTUIModel) pinSelectedScopeCmd() tea.Cmd {
	if m.unaryClient == nil {
		return nil
	}
	ent := m.selectedEntityForAction()
	if ent == nil {
		m.setToast("Select a record or anomaly first to pin focus", true)
		return nil
	}
	cluster, ns, app := ent.GetCluster(), ent.GetNamespace(), ent.GetApplication()
	if app == "" {
		app = ent.GetName()
	}
	pinned := !m.isScopePinned(cluster, ns, app)
	ctx, client := m.rootCtx, m.unaryClient
	return func() tea.Msg {
		_, err := client.SetStreamFocus(ctx, connect.NewRequest(&streamv1.SetStreamFocusRequest{
			Cluster:     cluster,
			Namespace:   ns,
			Application: app,
			Pinned:      pinned,
		}))
		if err != nil {
			return streamActionToastMsg{text: friendlyError(err).Error(), isErr: true}
		}
		verb := "Pinned"
		if !pinned {
			verb = "Unpinned"
		}
		return streamActionToastMsg{text: fmt.Sprintf("%s focus %s/%s/%s", verb, cluster, ns, app)}
	}
}

func (m *streamTUIModel) isScopePinned(cluster, ns, app string) bool {
	for _, ft := range m.focusTargets {
		if ft.GetPinned() && ft.GetCluster() == cluster && ft.GetNamespace() == ns && ft.GetApplication() == app {
			return true
		}
	}
	return false
}

func (m *streamTUIModel) selectedEntityForAction() *streamv1.StreamEntity {
	switch m.tab {
	case tabStream:
		return m.selectedRecord().GetEntity()
	case tabAnomalies:
		return m.selectedAnomaly().GetEntity()
	case tabRecorder:
		return m.selectedCapsuleSummary().GetEntity()
	case tabApp:
		if m.appNS != "" || m.appName != "" {
			return &streamv1.StreamEntity{
				Cluster:     m.appCluster,
				Namespace:   m.appNS,
				Application: m.appName,
				Kind:        "Application",
				Name:        m.appName,
			}
		}
		return nil
	case tabHorizon:
		return nil
	default:
		return nil
	}
}

func (m *streamTUIModel) triggerSelectedCaptureCmd() tea.Cmd {
	ent := m.selectedEntityForAction()
	if ent == nil {
		m.setToast("Select a record or anomaly to capture", true)
		return nil
	}
	app := ent.GetApplication()
	if app == "" {
		app = ent.GetName()
	}
	return m.triggerCaptureForScope(ent.GetCluster(), ent.GetNamespace(), app)
}

func (m *streamTUIModel) triggerCaptureForScope(cluster, ns, app string) tea.Cmd {
	if m.unaryClient == nil {
		return nil
	}
	ctx, client := m.rootCtx, m.unaryClient
	return func() tea.Msg {
		res, err := client.TriggerFlightCapture(ctx, connect.NewRequest(&streamv1.TriggerFlightCaptureRequest{
			Cluster:           cluster,
			Namespace:         ns,
			Application:       app,
			Reason:            "Manual capture from paprika stream ui",
			Severity:          streamv1.StreamSeverity_STREAM_SEVERITY_ERROR,
			PreWindowSeconds:  90,
			PostWindowSeconds: 60,
		}))
		if err != nil {
			return streamActionToastMsg{text: friendlyError(err).Error(), isErr: true}
		}
		return streamActionToastMsg{
			text: "Black-box capture started: " + res.Msg.GetCapsule().GetId(),
		}
	}
}

func (m *streamTUIModel) toggleSelectedCapsulePinCmd() tea.Cmd {
	capSummary := m.selectedCapsuleSummary()
	if capSummary == nil || m.unaryClient == nil {
		return nil
	}
	id := capSummary.GetId()
	nextPin := !capSummary.GetPinned()
	ctx, client := m.rootCtx, m.unaryClient
	return func() tea.Msg {
		_, err := client.SetCapsulePin(ctx, connect.NewRequest(&streamv1.SetCapsulePinRequest{
			CapsuleId: id,
			Pinned:    nextPin,
		}))
		if err != nil {
			return streamActionToastMsg{text: friendlyError(err).Error(), isErr: true}
		}
		verb := "Pinned"
		if !nextPin {
			verb = "Unpinned"
		}
		return streamActionToastMsg{text: fmt.Sprintf("%s capsule %s", verb, id)}
	}
}

func (m *streamTUIModel) toggleSelectedTriggerCmd() tea.Cmd {
	trig := m.selectedTrigger()
	if trig == nil || m.unaryClient == nil {
		return nil
	}
	updated := &streamv1.RecordingTriggerRule{
		Id:                trig.GetId(),
		Name:              trig.GetName(),
		Description:       trig.GetDescription(),
		Expression:        trig.GetExpression(),
		Enabled:           !trig.GetEnabled(),
		Cluster:           trig.GetCluster(),
		Namespace:         trig.GetNamespace(),
		Application:       trig.GetApplication(),
		Severity:          trig.GetSeverity(),
		PreWindowSeconds:  trig.GetPreWindowSeconds(),
		PostWindowSeconds: trig.GetPostWindowSeconds(),
		CooldownSeconds:   trig.GetCooldownSeconds(),
		SealImmediately:   trig.GetSealImmediately(),
	}
	ctx, client := m.rootCtx, m.unaryClient
	return func() tea.Msg {
		_, err := client.UpsertRecordingTrigger(ctx, connect.NewRequest(&streamv1.UpsertRecordingTriggerRequest{
			Trigger: updated,
		}))
		if err != nil {
			return streamActionToastMsg{text: friendlyError(err).Error(), isErr: true}
		}
		state := "Enabled"
		if !updated.GetEnabled() {
			state = "Paused"
		}
		return streamActionToastMsg{text: fmt.Sprintf("%s CEL trigger %s", state, updated.GetId())}
	}
}

func (m *streamTUIModel) adjustHotWindowCmd(deltaSec int32) tea.Cmd {
	if m.unaryClient == nil {
		return nil
	}
	cur := int32(300)
	if m.horizon != nil && m.horizon.GetHotWindowSeconds() > 0 {
		cur = m.horizon.GetHotWindowSeconds()
	}
	next := max(int32(60), min(int32(3600), cur+deltaSec))
	ctx, client := m.rootCtx, m.unaryClient
	return func() tea.Msg {
		_, err := client.SetStreamFocus(ctx, connect.NewRequest(&streamv1.SetStreamFocusRequest{
			HotWindowSeconds: next,
		}))
		if err != nil {
			return streamActionToastMsg{text: friendlyError(err).Error(), isErr: true}
		}
		return streamActionToastMsg{text: fmt.Sprintf("Hot horizon window set to %ds", next)}
	}
}

func (m *streamTUIModel) saveCurrentViewCmd(name string) tea.Cmd {
	if m.unaryClient == nil {
		return nil
	}
	rawTags := strings.Split(m.saveTagsInput.Value(), ",")
	tags := cleanCLIStringSlice(rawTags)
	hotWin := int32(300)
	if m.horizon != nil && m.horizon.GetHotWindowSeconds() > 0 {
		hotWin = m.horizon.GetHotWindowSeconds()
	}
	filter := m.effectiveFilter()
	if filter == nil {
		if active := m.activeSavedQuery(); active != nil {
			filter = active.GetFilter()
		}
	}
	req := &streamv1.UpsertSavedQueryRequest{
		Query: &streamv1.SavedStreamQuery{
			Id:               m.savedQueryID,
			Name:             name,
			Tags:             tags,
			Pinned:           m.savePinned,
			WatchBackground:  m.saveBgCRD,
			HotWindowSeconds: hotWin,
			Filter:           filter,
		},
	}
	ctx, client := m.rootCtx, m.unaryClient
	return func() tea.Msg {
		res, err := client.UpsertSavedQuery(ctx, connect.NewRequest(req))
		if err != nil {
			return streamSavedViewMutatedMsg{err: err}
		}
		return streamSavedViewMutatedMsg{saved: res.Msg.GetQuery()}
	}
}

func (m *streamTUIModel) deleteSavedViewCmd(id string) tea.Cmd {
	if m.unaryClient == nil {
		return nil
	}
	ctx, client := m.rootCtx, m.unaryClient
	return func() tea.Msg {
		_, err := client.DeleteSavedQuery(ctx, connect.NewRequest(&streamv1.DeleteSavedQueryRequest{
			QueryId: id,
		}))
		if err != nil {
			return streamSavedViewMutatedMsg{err: err}
		}
		return streamSavedViewMutatedMsg{deleted: id}
	}
}
