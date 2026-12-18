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
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"connectrpc.com/connect"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

type drilldownActionKind int

const (
	drillTUIApp drilldownActionKind = iota
	drillTUILogs
	drillTUIStreamFilter
	drillTUICapture
	drillWebURL
)

type tuiDrilldownItem struct {
	kind        drilldownActionKind
	badge       string
	label       string
	subtitle    string
	cluster     string
	namespace   string
	application string
	resKind     string
	resName     string
	href        string
}

type streamAppLoadedMsg struct {
	namespace string
	name      string
	app       *paprikav1.Application
	tree      []*paprikav1.ResourceTreeNode
	err       error
}

type streamLogsLoadedMsg struct {
	target string
	lines  []string
	err    error
}

type streamBrowserOpenedMsg struct {
	url string
	err error
}

type drilldownScope struct {
	cluster     string
	namespace   string
	application string
	kind        string
	name        string
	pod         string
	traceID     string
	links       []*streamv1.DrilldownLink
}

func (m *streamTUIModel) currentDrilldownScope() drilldownScope {
	switch m.tab {
	case tabStream:
		return m.scopeFromRecord(m.selectedRecord())
	case tabAnomalies:
		return scopeFromAnomaly(m.selectedAnomaly())
	case tabRecorder:
		return m.scopeFromCapsule()
	case tabHorizon:
		return m.scopeFromHorizon()
	case tabApp:
		return m.scopeFromAppTab()
	default:
		return drilldownScope{}
	}
}

func (m *streamTUIModel) scopeFromRecord(rec *streamv1.StreamRecord) drilldownScope {
	if rec == nil {
		return drilldownScope{}
	}
	ent := rec.GetEntity()
	sc := drilldownScope{
		cluster:     ent.GetCluster(),
		namespace:   ent.GetNamespace(),
		application: inferTUIAppName(ent),
		kind:        ent.GetKind(),
		name:        ent.GetName(),
		pod:         ent.GetPod(),
		traceID:     rec.GetTraceId(),
	}
	if sc.pod == "" && strings.EqualFold(sc.kind, "Pod") {
		sc.pod = sc.name
	}
	sc.links = m.matchingAnomalyLinks(rec.GetAnomalyId(), sc.namespace, sc.application)
	return sc
}

func scopeFromAnomaly(ev *streamv1.AnomalyEvent) drilldownScope {
	if ev == nil {
		return drilldownScope{}
	}
	ent := ev.GetEntity()
	return drilldownScope{
		cluster:     ent.GetCluster(),
		namespace:   ent.GetNamespace(),
		application: inferTUIAppName(ent),
		kind:        ent.GetKind(),
		name:        ent.GetName(),
		pod:         ent.GetPod(),
		links:       ev.GetDrilldowns(),
	}
}

func (m *streamTUIModel) scopeFromCapsule() drilldownScope {
	sel := m.selectedCapsuleSummary()
	if sel == nil {
		return drilldownScope{}
	}
	ent := sel.GetEntity()
	sc := drilldownScope{
		cluster:     ent.GetCluster(),
		namespace:   ent.GetNamespace(),
		application: inferTUIAppName(ent),
		kind:        ent.GetKind(),
		name:        ent.GetName(),
		pod:         ent.GetPod(),
	}
	if m.loadedCapsule != nil && m.loadedCapsule.GetSummary().GetId() == sel.GetId() {
		sc.links = m.loadedCapsule.GetDrilldowns()
	}
	return sc
}

func (m *streamTUIModel) scopeFromHorizon() drilldownScope {
	if len(m.focusTargets) > 0 {
		ft := m.focusTargets[0]
		return drilldownScope{
			cluster:     ft.GetCluster(),
			namespace:   ft.GetNamespace(),
			application: ft.GetApplication(),
		}
	}
	if len(m.rolloutGuards) > 0 {
		rg := m.rolloutGuards[0]
		app := rg.GetApplication()
		if app == "" {
			app = rg.GetRolloutName()
		}
		return drilldownScope{
			cluster:     rg.GetCluster(),
			namespace:   rg.GetNamespace(),
			application: app,
		}
	}
	return drilldownScope{}
}

func (m *streamTUIModel) scopeFromAppTab() drilldownScope {
	sc := drilldownScope{
		cluster:     m.appCluster,
		namespace:   m.appNS,
		application: m.appName,
		kind:        "Deployment",
		name:        m.appName,
	}
	if node := m.selectedTreeNode(); node != nil {
		sc.kind = node.GetKind()
		sc.name = node.GetName()
		if strings.EqualFold(node.GetKind(), "Pod") {
			sc.pod = node.GetName()
		}
	}
	sc.links = m.matchingAnomalyLinks("", sc.namespace, sc.application)
	return sc
}

func inferTUIAppName(ent *streamv1.StreamEntity) string {
	if ent == nil {
		return ""
	}
	if app := strings.TrimSpace(ent.GetApplication()); app != "" {
		return app
	}
	if strings.EqualFold(ent.GetKind(), "Application") || strings.EqualFold(ent.GetKind(), "Deployment") || strings.EqualFold(ent.GetKind(), "Rollout") {
		return ent.GetName()
	}
	return ""
}

func (m *streamTUIModel) matchingAnomalyLinks(anomalyID, ns, app string) []*streamv1.DrilldownLink {
	if links := m.anomalyLinksByID(anomalyID); len(links) > 0 {
		return links
	}
	return m.anomalyLinksByApp(ns, app)
}

func (m *streamTUIModel) anomalyLinksByID(anomalyID string) []*streamv1.DrilldownLink {
	if anomalyID == "" {
		return nil
	}
	for _, ev := range m.anomalies {
		if ev.GetId() == anomalyID && len(ev.GetDrilldowns()) > 0 {
			return ev.GetDrilldowns()
		}
	}
	return nil
}

func (m *streamTUIModel) anomalyLinksByApp(ns, app string) []*streamv1.DrilldownLink {
	if ns == "" || app == "" {
		return nil
	}
	for _, ev := range m.anomalies {
		e := ev.GetEntity()
		if e.GetNamespace() == ns && e.GetApplication() == app && len(ev.GetDrilldowns()) > 0 {
			return ev.GetDrilldowns()
		}
	}
	return nil
}

func (m *streamTUIModel) buildContextualDrilldowns() []tuiDrilldownItem {
	sc := m.currentDrilldownScope()
	items := make([]tuiDrilldownItem, 0, 10)
	seenHref := make(map[string]struct{}, 8)

	items = appendNativeTUIDrilldowns(items, &sc)
	items = appendServerDrilldownLinks(items, seenHref, sc.links, m.serverBaseURL)
	items = appendSynthesizedWebDrilldowns(items, seenHref, &sc, m.savedQueryID, m.serverBaseURL)
	return items
}

func appendNativeTUIDrilldowns(items []tuiDrilldownItem, sc *drilldownScope) []tuiDrilldownItem {
	if sc == nil || sc.namespace == "" || sc.application == "" {
		return items
	}
	resKind, resName := logTargetForScope(sc)
	return append(items,
		tuiDrilldownItem{
			kind:        drillTUIApp,
			badge:       "TUI·APP",
			label:       fmt.Sprintf("Inspect Application %s/%s", sc.namespace, sc.application),
			subtitle:    "Live phase, health, sync, stages & Kubernetes resource tree in TUI",
			cluster:     sc.cluster,
			namespace:   sc.namespace,
			application: sc.application,
		},
		tuiDrilldownItem{
			kind:        drillTUILogs,
			badge:       "TUI·LOG",
			label:       fmt.Sprintf("View Live Logs (%s/%s)", resKind, resName),
			subtitle:    "Colorized container logs fetched via PaprikaService.GetResourceLogs",
			cluster:     sc.cluster,
			namespace:   sc.namespace,
			application: sc.application,
			resKind:     resKind,
			resName:     resName,
		},
		tuiDrilldownItem{
			kind:        drillTUIStreamFilter,
			badge:       "TUI·STR",
			label:       fmt.Sprintf("Filter Stream to %s/%s", sc.namespace, sc.application),
			subtitle:    "Scope live [1] Stream feed to this workload",
			cluster:     sc.cluster,
			namespace:   sc.namespace,
			application: sc.application,
		},
		tuiDrilldownItem{
			kind:        drillTUICapture,
			badge:       "TUI·CAP",
			label:       fmt.Sprintf("Record Black-Box Capsule (%s/%s)", sc.namespace, sc.application),
			subtitle:    "Freeze pre/post telemetry & suspect changes in persistent LRU",
			cluster:     sc.cluster,
			namespace:   sc.namespace,
			application: sc.application,
		},
	)
}

func logTargetForScope(sc *drilldownScope) (kind, name string) {
	if sc.pod != "" {
		return "Pod", sc.pod
	}
	if strings.EqualFold(sc.kind, "Pod") && sc.name != "" {
		return "Pod", sc.name
	}
	if sc.application != "" {
		return "Deployment", sc.application
	}
	return "Deployment", sc.name
}

func appendServerDrilldownLinks(
	items []tuiDrilldownItem,
	seenHref map[string]struct{},
	links []*streamv1.DrilldownLink,
	baseURL string,
) []tuiDrilldownItem {
	for _, dl := range links {
		full := resolveConsoleURL(baseURL, dl.GetHref())
		if full == "" {
			continue
		}
		if _, dup := seenHref[full]; dup {
			continue
		}
		seenHref[full] = struct{}{}
		items = append(items, tuiDrilldownItem{
			kind:     drillWebURL,
			badge:    drilldownKindBadgeLabel(dl.GetKind()),
			label:    "Open Web: " + dl.GetLabel(),
			subtitle: full,
			href:     full,
		})
	}
	return items
}

func appendSynthesizedWebDrilldowns(
	items []tuiDrilldownItem,
	seenHref map[string]struct{},
	sc *drilldownScope,
	savedQueryID, baseURL string,
) []tuiDrilldownItem {
	addWeb := func(badge, label, relPath string) {
		full := resolveConsoleURL(baseURL, relPath)
		if full == "" {
			return
		}
		if _, dup := seenHref[full]; dup {
			return
		}
		seenHref[full] = struct{}{}
		items = append(items, tuiDrilldownItem{
			kind:     drillWebURL,
			badge:    badge,
			label:    label,
			subtitle: full,
			href:     full,
		})
	}

	if sc != nil && sc.namespace != "" && sc.application != "" {
		appQ := url.Values{"namespace": {sc.namespace}, "name": {sc.application}, "tab": {"health"}}
		addWeb("WEB·APP", fmt.Sprintf("Open Web App Console (%s/%s)", sc.namespace, sc.application), "/dashboard/application/?"+appQ.Encode())

		dashQ := url.Values{"dashboard": {"fleet-golden-signals"}}
		if varsJSON, err := json.Marshal(map[string]string{"namespace": sc.namespace, "service": sc.application}); err == nil {
			dashQ.Set("vars", string(varsJSON))
		}
		addWeb("WEB·DSH", "Open Insights Dashboard (Fleet Golden Signals)", "/dashboard/insights/?"+dashQ.Encode())

		alertQ := url.Values{"panel": {"alerts"}, "app": {sc.namespace + "/" + sc.application}}
		addWeb("WEB·ALR", "Open Correlated Alerts & Incidents", "/dashboard/insights/?"+alertQ.Encode())
	}
	if sc != nil && sc.traceID != "" {
		addWeb("WEB·TRC", "Open Distributed Trace ("+tuiClipText(sc.traceID, 16)+")", "/dashboard/observability/?trace="+url.QueryEscape(sc.traceID))
	}
	streamRel := "/dashboard/stream/"
	if savedQueryID != "" {
		streamRel += "?view=" + url.QueryEscape(savedQueryID)
	}
	addWeb("WEB·STR", "Open Stream Console in Browser", streamRel)
	return items
}

func resolveConsoleURL(baseURL, href string) string {
	trimmed := strings.TrimSpace(href)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return trimmed
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	return base + trimmed
}

var drilldownKindBadges = map[streamv1.DrilldownKind]string{
	streamv1.DrilldownKind_DRILLDOWN_KIND_DASHBOARD:   "WEB·DSH",
	streamv1.DrilldownKind_DRILLDOWN_KIND_APPLICATION: "WEB·APP",
	streamv1.DrilldownKind_DRILLDOWN_KIND_LOGS:        "WEB·LOG",
	streamv1.DrilldownKind_DRILLDOWN_KIND_ALERTS:      "WEB·ALR",
	streamv1.DrilldownKind_DRILLDOWN_KIND_EVENTS:      "WEB·EVT",
	streamv1.DrilldownKind_DRILLDOWN_KIND_ROLLOUT:     "WEB·RLT",
	streamv1.DrilldownKind_DRILLDOWN_KIND_CLUSTER:     "WEB·CLS",
	streamv1.DrilldownKind_DRILLDOWN_KIND_TRACE:       "WEB·TRC",
}

func drilldownKindBadgeLabel(k streamv1.DrilldownKind) string {
	if label, ok := drilldownKindBadges[k]; ok {
		return label
	}
	return "WEB·LNK"
}

func (th *streamTUITheme) drilldownBadge(badge string) string {
	switch badge {
	case "TUI·APP":
		return th.pillPaprika.Render(" " + badge + " ")
	case "TUI·LOG":
		return th.pillCyan.Render(" " + badge + " ")
	case "TUI·STR":
		return th.pillSteel.Render(" " + badge + " ")
	case "TUI·CAP":
		return th.pillAmber.Render(" " + badge + " ")
	case "WEB·DSH":
		return th.pillViolet.Render(" " + badge + " ")
	case "WEB·APP":
		return th.pillEmerald.Render(" " + badge + " ")
	case "WEB·ALR":
		return th.pillCrimson.Render(" " + badge + " ")
	default:
		return th.pillSteel.Render(" " + badge + " ")
	}
}

func (m *streamTUIModel) openDrilldownModal() {
	m.drilldownItems = m.buildContextualDrilldowns()
	m.drilldownCursor = 0
	m.modal = modalDrilldown
}

func (m *streamTUIModel) handleDrilldownModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "d":
		m.modal = modalNone
		return m, nil
	case "j", "down":
		m.drilldownCursor = clampInt(m.drilldownCursor+1, 0, max(0, len(m.drilldownItems)-1))
		return m, nil
	case "k", "up":
		m.drilldownCursor = clampInt(m.drilldownCursor-1, 0, max(0, len(m.drilldownItems)-1))
		return m, nil
	case "enter", "o":
		if m.drilldownCursor >= 0 && m.drilldownCursor < len(m.drilldownItems) {
			item := m.drilldownItems[m.drilldownCursor]
			m.modal = modalNone
			return m, m.executeDrilldown(&item)
		}
		return m, nil
	default:
		return m, nil
	}
}

func (m *streamTUIModel) executeDrilldown(item *tuiDrilldownItem) tea.Cmd {
	switch item.kind {
	case drillTUIApp:
		return m.openAppView(item.cluster, item.namespace, item.application, false, "", "")
	case drillTUILogs:
		return m.openAppView(item.cluster, item.namespace, item.application, true, item.resKind, item.resName)
	case drillTUIStreamFilter:
		return m.filterStreamToScope(item.cluster, item.namespace, item.application)
	case drillTUICapture:
		return m.triggerCaptureForScope(item.cluster, item.namespace, item.application)
	case drillWebURL:
		return m.openWebURLCmd(item.href)
	default:
		return nil
	}
}

func (m *streamTUIModel) openAppViewFromCurrentSelection(wantLogs bool) tea.Cmd {
	sc := m.currentDrilldownScope()
	if sc.namespace == "" || sc.application == "" {
		m.setToast("Select a record, anomaly, or capsule linked to an application first", true)
		return nil
	}
	resKind, resName := logTargetForScope(&sc)
	return m.openAppView(sc.cluster, sc.namespace, sc.application, wantLogs, resKind, resName)
}

func (m *streamTUIModel) openAppView(cluster, ns, app string, showLogs bool, resKind, resName string) tea.Cmd {
	if m.tab != tabApp {
		m.prevTab = m.tab
	}
	m.tab = tabApp
	m.appCluster = cluster
	m.appNS = ns
	m.appName = app
	m.appShowLogs = showLogs
	m.appTreeCursor = 0
	m.appLogScroll = 0
	m.appData = nil
	m.appTree = nil
	m.appLoadErr = ""
	m.appLoading = true

	cmds := []tea.Cmd{m.loadAppViewCmd(ns, app)}
	if showLogs {
		if resKind == "" {
			resKind = "Deployment"
		}
		if resName == "" {
			resName = app
		}
		m.appLogsLoading = true
		m.appLogsTarget = resKind + "/" + resName
		cmds = append(cmds, m.loadResourceLogsCmd(ns, app, resKind, resName, ns))
	}
	return tea.Batch(cmds...)
}

func (m *streamTUIModel) filterStreamToScope(cluster, ns, app string) tea.Cmd {
	m.savedQueryID = ""
	m.baseFilter = &streamv1.StreamFilter{
		Namespaces:   cleanCLIStringSlice([]string{ns}),
		Applications: cleanCLIStringSlice([]string{app}),
	}
	if cluster != "" {
		m.baseFilter.Clusters = []string{cluster}
	}
	m.tab = tabStream
	m.setToast(fmt.Sprintf("Stream filtered to %s/%s (press c to clear)", ns, app), false)
	return m.restartStream(false)
}

func (m *streamTUIModel) openPrimaryWebDrilldownCmd() tea.Cmd {
	items := m.buildContextualDrilldowns()
	for i := range items {
		if items[i].kind == drillWebURL && items[i].href != "" {
			return m.openWebURLCmd(items[i].href)
		}
	}
	m.setToast("No web console URL configured (pass --server http://...)", true)
	return nil
}

func (m *streamTUIModel) openWebURLCmd(rawURL string) tea.Cmd {
	if rawURL == "" {
		m.setToast("Server URL is not configured", true)
		return nil
	}
	opener := m.openBrowser
	if opener == nil {
		opener = openBrowserURL
	}
	ctx := m.rootCtx
	return func() tea.Msg {
		err := opener(ctx, rawURL)
		return streamBrowserOpenedMsg{url: rawURL, err: err}
	}
}

func (m *streamTUIModel) loadAppViewCmd(ns, app string) tea.Cmd {
	if m.paprikaClient == nil {
		return func() tea.Msg {
			return streamAppLoadedMsg{namespace: ns, name: app, err: errors.New("fleet API client unavailable")}
		}
	}
	ctx, client := m.rootCtx, m.paprikaClient
	return func() tea.Msg {
		appRes, appErr := client.GetApplication(ctx, connect.NewRequest(&paprikav1.GetApplicationRequest{
			Namespace: ns,
			Name:      app,
		}))
		treeRes, treeErr := client.GetResourceTreeDetailed(ctx, connect.NewRequest(&paprikav1.GetResourceTreeDetailedRequest{
			ApplicationNamespace: ns,
			ApplicationName:      app,
		}))
		var appObj *paprikav1.Application
		if appErr == nil && appRes != nil {
			appObj = appRes.Msg.GetApplication()
		}
		var nodes []*paprikav1.ResourceTreeNode
		if treeErr == nil && treeRes != nil {
			nodes = treeRes.Msg.GetNodes()
		}
		loadErr := appErr
		if loadErr == nil {
			loadErr = treeErr
		}
		return streamAppLoadedMsg{
			namespace: ns,
			name:      app,
			app:       appObj,
			tree:      nodes,
			err:       loadErr,
		}
	}
}

func (m *streamTUIModel) loadResourceLogsCmd(appNS, appName, kind, resName, resNS string) tea.Cmd {
	if m.paprikaClient == nil {
		return func() tea.Msg {
			return streamLogsLoadedMsg{target: kind + "/" + resName, err: errors.New("fleet API client unavailable")}
		}
	}
	ctx, client := m.rootCtx, m.paprikaClient
	target := kind + "/" + resName
	return func() tea.Msg {
		res, err := client.GetResourceLogs(ctx, connect.NewRequest(&paprikav1.GetResourceLogsRequest{
			ApplicationNamespace: appNS,
			ApplicationName:      appName,
			ResourceKind:         kind,
			ResourceName:         resName,
			ResourceNamespace:    resNS,
			TailLines:            120,
		}))
		if err != nil {
			return streamLogsLoadedMsg{target: target, err: err}
		}
		raw := strings.TrimRight(res.Msg.GetLogs(), "\n")
		var lines []string
		if raw != "" {
			lines = strings.Split(raw, "\n")
		}
		return streamLogsLoadedMsg{target: target, lines: lines}
	}
}

func (m *streamTUIModel) loadSelectedTreeNodeLogsCmd() tea.Cmd {
	if m.appNS == "" || m.appName == "" {
		return nil
	}
	resKind, resName, resNS := "Deployment", m.appName, m.appNS
	if node := m.selectedTreeNode(); node != nil {
		resKind = node.GetKind()
		resName = node.GetName()
		if node.GetNamespace() != "" {
			resNS = node.GetNamespace()
		}
	}
	m.appShowLogs = true
	m.appLogsLoading = true
	m.appLogScroll = 0
	m.appLogsTarget = resKind + "/" + resName
	return m.loadResourceLogsCmd(m.appNS, m.appName, resKind, resName, resNS)
}

func (m *streamTUIModel) selectedTreeNode() *paprikav1.ResourceTreeNode {
	if m.appTreeCursor >= 0 && m.appTreeCursor < len(m.appTree) {
		return m.appTree[m.appTreeCursor]
	}
	return nil
}

func (m *streamTUIModel) handleAppLoaded(msg *streamAppLoadedMsg) {
	if msg.namespace != m.appNS || msg.name != m.appName {
		return
	}
	m.appLoading = false
	m.appData = msg.app
	m.appTree = msg.tree
	m.appTreeCursor = clampInt(m.appTreeCursor, 0, max(0, len(m.appTree)-1))
	if msg.err != nil {
		m.appLoadErr = friendlyError(msg.err).Error()
	} else {
		m.appLoadErr = ""
	}
}

func (m *streamTUIModel) handleLogsLoaded(msg streamLogsLoadedMsg) {
	m.appLogsLoading = false
	m.appLogsTarget = msg.target
	if msg.err != nil {
		m.appLogLines = nil
		m.setToast("Logs error: "+friendlyError(msg.err).Error(), true)
		return
	}
	m.appLogLines = msg.lines
	m.appLogScroll = max(0, len(m.appLogLines)-16)
}

func (m *streamTUIModel) renderAppTab(bodyH int) string {
	if m.appName == "" {
		msg := m.theme.paneTitle.Render("APPLICATION & RESOURCE DRILLDOWN") + "\n\n" +
			m.theme.subtle.Render("Press ") + m.theme.keyHint.Render("A") +
			m.theme.subtle.Render(" on any Stream record, Anomaly, Capsule, or Focus target to inspect its live Application, Resource Tree, and Pod Logs.")
		return m.theme.pane.Width(m.width - 2).Height(bodyH - 2).Render(msg)
	}

	bannerH := 5
	splitH := max(6, bodyH-bannerH)
	banner := m.renderAppHeaderBanner(m.width, bannerH)

	if m.width >= tuiWideSplitMinCols {
		leftW := int(float64(m.width) * 0.46)
		rightW := m.width - leftW
		return lipgloss.JoinVertical(
			lipgloss.Left,
			banner,
			lipgloss.JoinHorizontal(
				lipgloss.Top,
				m.renderAppResourceTreePane(leftW, splitH),
				m.renderAppRightPane(rightW, splitH),
			),
		)
	}
	topH := max(5, splitH/2)
	return lipgloss.JoinVertical(
		lipgloss.Left,
		banner,
		m.renderAppResourceTreePane(m.width, topH),
		m.renderAppRightPane(m.width, splitH-topH),
	)
}

func (m *streamTUIModel) renderAppHeaderBanner(w, h int) string {
	innerW := max(24, w-4)
	title := m.theme.paneTitle.Render("APPLICATION") + "  " +
		m.theme.nsStyle.Render(m.appNS) + m.theme.subtle.Render("/") + m.theme.crdKindStyle.Render(m.appName)
	if m.appCluster != "" {
		title += "  " + m.theme.subtle.Render("@ ") + m.theme.clusterStyle(m.appCluster).Render(m.appCluster)
	}

	var statusLine, stageLine string
	if m.appLoading {
		statusLine = m.theme.pauseBadge.Render(m.spinner.View() + " Loading live Application & Resource Tree…")
	} else if m.appData != nil {
		app := m.appData
		statusLine = fmt.Sprintf("Phase: %s   Health: %s   %s   Stage: %s   Rev: %s",
			m.theme.healthBadge(app.GetPhase()),
			m.theme.healthBadge(app.GetHealth()),
			m.theme.syncBadge(app.GetSynced()),
			m.theme.paneSub.Render(firstNonEmptyCLI(app.GetCurrentStage(), "-")),
			m.theme.metricNum.Render(tuiClipText(firstNonEmptyCLI(app.GetRevision(), "-"), 12)),
		)
		stageLine = m.renderAppStagesLine(app, innerW)
	} else if m.appLoadErr != "" {
		statusLine = m.theme.sevWarn.Render("App CR unavailable: "+tuiClipText(m.appLoadErr, max(12, innerW-22))) +
			"  " + m.theme.subtle.Render("(showing live correlated Stream signals)")
	}

	lines := []string{title, statusLine}
	if stageLine != "" {
		lines = append(lines, stageLine)
	}
	return m.theme.paneFocused.Width(w - 2).Height(h - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderAppStagesLine(app *paprikav1.Application, innerW int) string {
	if app.GetLastReleaseError() != "" {
		return m.theme.sevErr.Render("Last Error: " + tuiClipText(app.GetLastReleaseError(), max(12, innerW-12)))
	}
	if len(app.GetStages()) == 0 {
		return ""
	}
	parts := make([]string, 0, len(app.GetStages()))
	for _, st := range app.GetStages() {
		parts = append(parts, m.theme.strong.Render(st.GetName())+":"+m.theme.healthBadge(st.GetPhase()))
	}
	return m.theme.subtle.Render("Stages: ") + strings.Join(parts, m.theme.subtle.Render(" → "))
}

func (m *streamTUIModel) renderAppResourceTreePane(paneW, paneH int) string {
	innerW := max(24, paneW-4)
	rowsVisible := max(1, paneH-4)
	lines := make([]string, 0, rowsVisible+2)
	lines = append(lines,
		m.theme.paneTitle.Render(fmt.Sprintf("KUBERNETES RESOURCE TREE (%d)", len(m.appTree)))+
			"  "+m.theme.subtle.Render("[Enter/L: Logs]"),
		m.theme.tableHeader.Render(fmt.Sprintf("%-13s %-22s %-8s %-6s", "KIND", "NAME", "HEALTH", "READY")),
	)
	if len(m.appTree) == 0 {
		empty := "No Kubernetes resources reported."
		if m.appLoading {
			empty = m.spinner.View() + " Loading resource tree…"
		}
		lines = append(lines, "", m.theme.subtle.Render("  "+empty))
	} else {
		start := max(0, m.appTreeCursor-rowsVisible+1)
		end := min(len(m.appTree), start+rowsVisible)
		nameW := max(12, innerW-32)
		for i := start; i < end; i++ {
			lines = append(lines, m.renderTreeNodeRow(m.appTree[i], i == m.appTreeCursor, nameW))
		}
	}
	return m.theme.pane.Width(paneW - 2).Height(paneH - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderTreeNodeRow(node *paprikav1.ResourceTreeNode, selected bool, nameW int) string {
	prefix := "  "
	if node.GetParentKind() != "" {
		prefix = "├─"
	}
	readyStr := "-"
	readyStyle := m.theme.subtle
	if node.GetTotal() > 0 {
		readyStr = fmt.Sprintf("%d/%d", node.GetReady(), node.GetTotal())
		if node.GetReady() == node.GetTotal() {
			readyStyle = m.theme.liveBadge
		} else if node.GetReady() == 0 {
			readyStyle = m.theme.sevErr
		} else {
			readyStyle = m.theme.sevWarn
		}
	}
	kindStr := tuiPadRight(prefix+node.GetKind(), 13)
	nameStr := tuiPadRight(node.GetName(), nameW)
	healthStr := m.theme.healthBadge(tuiPadRight(node.GetHealth(), 8))
	if selected {
		return m.theme.selMarker.Render("▌") +
			m.theme.kindStyle.Render(kindStr) + " " +
			m.theme.rowSelected.Render(nameStr) + " " +
			healthStr + " " +
			readyStyle.Render(readyStr)
	}
	return " " + m.theme.kindStyle.Render(kindStr) + " " +
		m.theme.objStyle.Render(nameStr) + " " +
		healthStr + " " +
		readyStyle.Render(readyStr)
}

func (m *streamTUIModel) renderAppRightPane(paneW, paneH int) string {
	if m.appShowLogs {
		return m.renderAppLogsPane(paneW, paneH)
	}
	return m.renderAppCorrelatedPane(paneW, paneH)
}

func (m *streamTUIModel) renderAppLogsPane(paneW, paneH int) string {
	innerW := max(20, paneW-4)
	rowsVisible := max(1, paneH-4)
	lines := make([]string, 0, rowsVisible+2)
	modeHint := "J: Raw JSON"
	if m.appLogsRawJSON {
		modeHint = "J: Smart Parsed"
	}
	lines = append(lines,
		m.theme.paneTitle.Render("LIVE POD LOGS · "+tuiClipText(m.appLogsTarget, 24))+
			"  "+m.theme.subtle.Render("[L: Activity · "+modeHint+" · r: Refresh]"),
	)
	if m.appLogsLoading {
		lines = append(lines, "", m.theme.pauseBadge.Render("  "+m.spinner.View()+" Fetching container logs…"))
	} else if len(m.appLogLines) == 0 {
		lines = append(lines, "", m.theme.subtle.Render("  No logs returned for "+m.appLogsTarget+". Press Enter on a Pod in the Resource Tree."))
	} else {
		start := clampInt(m.appLogScroll, 0, max(0, len(m.appLogLines)-1))
		end := min(len(m.appLogLines), start+rowsVisible)
		for i := start; i < end; i++ {
			lines = append(lines, m.theme.formatTUIPodLogLine(m.appLogLines[i], innerW, m.appLogsRawJSON))
		}
	}
	return m.theme.pane.Width(paneW - 2).Height(paneH - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderAppCorrelatedPane(paneW, paneH int) string {
	innerW := max(20, paneW-4)
	maxLines := max(4, paneH-3)
	lines := make([]string, 0, maxLines)
	lines = append(lines,
		m.theme.paneTitle.Render("CORRELATED SIGNALS & DRILLDOWNS")+
			"  "+m.theme.subtle.Render("[L: Pod Logs · d: All Drilldowns]"),
	)
	lines = m.appendAppCorrelatedAnomalies(lines, innerW, maxLines)
	lines = m.appendAppCorrelatedRecords(lines, innerW, maxLines)
	if len(lines) < maxLines {
		lines = append(lines, "", m.theme.keyHint.Render("L")+" logs  "+m.theme.keyHint.Render("f")+" filter stream  "+m.theme.keyHint.Render("d")+" drilldowns  "+m.theme.keyHint.Render("o")+" open web  "+m.theme.keyHint.Render("b")+" back")
	}
	return m.theme.pane.Width(paneW - 2).Height(paneH - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) appendAppCorrelatedAnomalies(lines []string, innerW, maxLines int) []string {
	var matched []*streamv1.AnomalyEvent
	for _, ev := range m.anomalies {
		e := ev.GetEntity()
		if e.GetNamespace() == m.appNS && (e.GetApplication() == m.appName || e.GetName() == m.appName) {
			matched = append(matched, ev)
		}
	}
	if len(matched) == 0 {
		return lines
	}
	lines = append(lines, m.theme.tableHeader.Render(fmt.Sprintf("Anomalies (%d)", len(matched))))
	for _, ev := range matched {
		if len(lines) >= maxLines-4 {
			break
		}
		lines = append(lines, fmt.Sprintf(" %s %s %s",
			m.theme.severityBadge(ev.GetSeverity()),
			m.theme.anomalyStatusBadge(ev.GetStatus()),
			tuiClipText(ev.GetTitle(), max(10, innerW-14)),
		))
	}
	return lines
}

func (m *streamTUIModel) appendAppCorrelatedRecords(lines []string, innerW, maxLines int) []string {
	var matched []*streamv1.StreamRecord
	for _, rec := range m.records {
		e := rec.GetEntity()
		if e.GetNamespace() == m.appNS && (e.GetApplication() == m.appName || strings.HasPrefix(e.GetName(), m.appName)) {
			matched = append(matched, rec)
		}
		if len(matched) >= 12 {
			break
		}
	}
	lines = append(lines, m.theme.tableHeader.Render(fmt.Sprintf("Recent Stream Signals (%d)", len(matched))))
	if len(matched) == 0 {
		return append(lines, m.theme.subtle.Render("  No recent stream signals matched "+m.appNS+"/"+m.appName+" in current filter."))
	}
	for _, rec := range matched {
		if len(lines) >= maxLines-2 {
			break
		}
		lines = append(lines, fmt.Sprintf(" %s %s %s %s",
			m.theme.subtle.Render(formatTUIShortTime(rec.GetTimestampMs())),
			m.theme.severityBadge(rec.GetSeverity()),
			m.theme.signalBadge(rec.GetSignal(), rec.GetWireEncoding()),
			m.theme.colorizeSummary(rec.GetSummary(), rec.GetSeverity(), max(10, innerW-20)),
		))
	}
	return lines
}

func (m *streamTUIModel) renderDrilldownModal() string {
	boxW := min(max(62, m.width-12), 98)
	innerW := boxW - 6
	sc := m.currentDrilldownScope()
	scopeDesc := "Fleet Stream"
	if sc.namespace != "" && sc.application != "" {
		scopeDesc = sc.namespace + "/" + sc.application
		if sc.cluster != "" {
			scopeDesc = sc.cluster + " · " + scopeDesc
		}
	}

	lines := make([]string, 0, len(m.drilldownItems)*2+6)
	lines = append(lines,
		m.theme.paneTitle.Render("DRILLDOWNS & JUMP TARGETS")+"  "+m.theme.paneSub.Render(scopeDesc),
		m.theme.subtle.Render("Jump into In-TUI App View, Live Pod Logs, or open Web Console Dashboards & Alerts"),
		"",
	)
	if len(m.drilldownItems) == 0 {
		lines = append(lines, m.theme.subtle.Render("No contextual drilldowns available for the current selection."))
	} else {
		limit := min(len(m.drilldownItems), 10)
		for i := 0; i < limit; i++ {
			item := m.drilldownItems[i]
			badge := m.theme.drilldownBadge(item.badge)
			labelW := max(14, innerW-13)
			if i == m.drilldownCursor {
				lines = append(lines, m.theme.selMarker.Render("▌")+badge+" "+m.theme.rowSelected.Render(tuiPadRight(item.label, labelW)))
			} else {
				lines = append(lines, " "+badge+" "+m.theme.strong.Render(tuiClipText(item.label, labelW)))
			}
			subStyle := m.theme.subtle
			if item.kind == drillWebURL {
				subStyle = m.theme.linkURL
			}
			lines = append(lines, "           "+subStyle.Render(tuiClipText(item.subtitle, max(14, innerW-11))))
		}
	}
	lines = append(lines, "",
		m.theme.keyHint.Render("j/k")+" select   "+
			m.theme.keyHint.Render("Enter")+" jump / open   "+
			m.theme.keyHint.Render("Esc")+" close",
	)
	return m.theme.modalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

func firstNonEmptyCLI(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
