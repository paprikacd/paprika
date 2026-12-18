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
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
)

func (m *streamTUIModel) View() string {
	header := m.renderHeader()
	ribbon := m.renderFilterRibbon()
	footer := m.renderFooter()

	chromeLines := lipgloss.Height(header) + lipgloss.Height(ribbon) + lipgloss.Height(footer)
	bodyH := max(8, m.height-chromeLines)

	var body string
	switch m.modal {
	case modalViews:
		body = m.placeModal(m.renderViewsModal(), bodyH)
	case modalSaveView:
		body = m.placeModal(m.renderSaveViewModal(), bodyH)
	case modalDrilldown:
		body = m.placeModal(m.renderDrilldownModal(), bodyH)
	case modalHelp:
		body = m.placeModal(m.renderHelpModal(), bodyH)
	case modalNone, modalSearch:
		body = m.renderActiveTab(bodyH)
	}

	return lipgloss.JoinVertical(lipgloss.Left, header, ribbon, body, footer)
}

func (m *streamTUIModel) placeModal(box string, bodyH int) string {
	return lipgloss.Place(m.width, bodyH, lipgloss.Center, lipgloss.Center, box)
}

func (m *streamTUIModel) renderHeader() string {
	brand := m.theme.brand.Render("PAPRIKA STREAM")

	appLabel := "5 App"
	if m.appName != "" {
		appLabel = "5 " + tuiClipText(m.appName, 14)
	}
	tabLabels := []struct {
		tab   streamTUITab
		label string
	}{
		{tabStream, fmt.Sprintf("1 Stream (%d)", len(m.records))},
		{tabAnomalies, fmt.Sprintf("2 Anom (%d)", len(m.anomalies))},
		{tabRecorder, fmt.Sprintf("3 Rec (%d)", len(m.capsules))},
		{tabHorizon, "4 Horizon"},
		{tabApp, appLabel},
	}
	tabs := make([]string, 0, len(tabLabels))
	for _, item := range tabLabels {
		if m.tab == item.tab {
			if item.tab == tabApp {
				tabs = append(tabs, m.theme.tabAppAct.Render(item.label))
			} else {
				tabs = append(tabs, m.theme.tabActive.Render(item.label))
			}
		} else {
			tabs = append(tabs, m.theme.tabInactive.Render(item.label))
		}
	}
	left := brand + " " + strings.Join(tabs, " ")

	right := m.renderHeaderStatus()
	gap := max(1, m.width-lipgloss.Width(left)-lipgloss.Width(right))
	return left + strings.Repeat(" ", gap) + right
}

func (m *streamTUIModel) renderHeaderStatus() string {
	var parts []string
	switch m.connState {
	case connLive:
		if m.paused {
			label := "‖ PAUSED"
			if len(m.pendingRecords) > 0 {
				label = fmt.Sprintf("‖ PAUSED (+%d)", len(m.pendingRecords))
			}
			parts = append(parts, m.theme.pauseBadge.Render(label))
		} else {
			parts = append(parts, m.theme.liveBadge.Render("● LIVE"))
		}
	case connConnecting:
		parts = append(parts, m.theme.pauseBadge.Render(m.spinner.View()+" CONNECTING"))
	case connReconnecting:
		parts = append(parts, m.theme.reconnBadge.Render(fmt.Sprintf("◐ RECONNECT #%d", m.reconnects)))
	}

	if m.horizon != nil && m.width >= 100 {
		parts = append(parts,
			m.theme.renderSparkline(m.rateHistory),
			m.theme.subtle.Render(fmt.Sprintf("%.1f/s", m.horizon.GetIngestRatePerSec())),
		)
	}
	if m.latestSeq > 0 {
		parts = append(parts, m.theme.subtle.Render(fmt.Sprintf("seq #%d", m.latestSeq)))
	}
	return strings.Join(parts, "  ")
}

func (m *streamTUIModel) renderFilterRibbon() string {
	if m.modal == modalSearch {
		prompt := m.theme.keyHint.Render("SEARCH / DSL: ") + m.searchInput.View(&m.theme) +
			"  " + m.theme.subtle.Render("[Enter apply · Esc cancel]")
		return prompt
	}

	var parts []string
	parts = append(parts, m.theme.subtle.Render("Views:"))
	if m.savedQueryID == "" {
		parts = append(parts, m.theme.viewActive.Render("All"))
	} else {
		parts = append(parts, m.theme.viewPill.Render("All"))
	}
	parts = append(parts, m.renderPinnedViewPills()...)

	sevLabel := "ALL"
	if m.minSeverity != streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED {
		sevLabel = formatStreamSeverity(m.minSeverity) + "+"
	}
	parts = append(parts,
		m.theme.subtle.Render("│"),
		m.theme.keyHint.Render("s:")+sevLabel,
		m.theme.keyHint.Render("t:")+tuiSignalCycleOrder[m.signalCycle].label,
	)
	if m.searchQuery != "" {
		parts = append(parts, m.theme.keyHint.Render("/:")+tuiClipText(m.searchQuery, 26))
	}
	if m.connErr != "" {
		parts = append(parts, m.theme.toastErr.Render("err: "+tuiClipText(m.connErr, 32)))
	}
	line := strings.Join(parts, " ")
	rule := m.theme.headerRule.Render(strings.Repeat("─", max(10, m.width)))
	return line + "\n" + rule
}

func (m *streamTUIModel) renderPinnedViewPills() []string {
	var pills []string
	maxPills := 4
	if m.width < 110 {
		maxPills = 2
	}
	shown := 0
	for _, q := range m.savedQueries {
		if !q.GetPinned() && q.GetId() != m.savedQueryID {
			continue
		}
		if shown >= maxPills && q.GetId() != m.savedQueryID {
			continue
		}
		label := tuiClipText(q.GetName(), 20)
		if q.GetWatchBackground() {
			label += " ◈"
		}
		if q.GetId() == m.savedQueryID {
			pills = append(pills, m.theme.viewActive.Render(label))
		} else {
			pills = append(pills, m.theme.viewPill.Render(label))
		}
		shown++
	}
	if len(m.savedQueries) > shown {
		pills = append(pills, m.theme.subtle.Render(fmt.Sprintf("+%d (v)", len(m.savedQueries)-shown)))
	}
	return pills
}

func (m *streamTUIModel) renderActiveTab(bodyH int) string {
	switch m.tab {
	case tabStream:
		return m.renderStreamTab(bodyH)
	case tabAnomalies:
		return m.renderAnomaliesTab(bodyH)
	case tabRecorder:
		return m.renderRecorderTab(bodyH)
	case tabHorizon:
		return m.renderHorizonTab(bodyH)
	case tabApp:
		return m.renderAppTab(bodyH)
	default:
		return ""
	}
}

func (m *streamTUIModel) renderStreamTab(bodyH int) string {
	if !m.inspectorOn {
		return m.renderStreamTablePane(m.width, bodyH)
	}
	if m.width >= tuiWideSplitMinCols {
		leftW := int(float64(m.width) * 0.62)
		rightW := m.width - leftW
		return lipgloss.JoinHorizontal(
			lipgloss.Top,
			m.renderStreamTablePane(leftW, bodyH),
			m.renderRecordInspectorPane(rightW, bodyH),
		)
	}
	topH := max(6, int(float64(bodyH)*0.58))
	botH := max(5, bodyH-topH)
	return lipgloss.JoinVertical(
		lipgloss.Left,
		m.renderStreamTablePane(m.width, topH),
		m.renderRecordInspectorPane(m.width, botH),
	)
}

func (m *streamTUIModel) renderStreamTablePane(paneW, paneH int) string {
	innerW := max(24, paneW-4)
	innerH := max(3, paneH-2)
	rowsVisible := max(1, innerH-2)

	if m.streamCursor < m.streamScroll {
		m.streamScroll = m.streamCursor
	}
	if m.streamCursor >= m.streamScroll+rowsVisible {
		m.streamScroll = m.streamCursor - rowsVisible + 1
	}

	title := m.theme.paneTitle.Render("LIVE TELEMETRY STREAM")
	if active := m.activeSavedQuery(); active != nil {
		title += " " + m.theme.subtle.Render("· "+active.GetId()+" ("+summarizeProtoStreamFilter(active.GetFilter())+")")
	}

	entityW := clampInt(innerW/4, 18, 34)
	fixedW := 9 + 1 + 4 + 1 + 4 + 1 + entityW + 2
	summaryW := max(12, innerW-fixedW)

	headerRow := m.theme.tableHeader.Render(
		fmt.Sprintf("%-9s %-4s %-4s %-*s  %s", "TIME", "SEV", "SIG", entityW, "ENTITY", "SUMMARY"),
	)

	lines := make([]string, 0, rowsVisible+2)
	lines = append(lines, title, headerRow)

	if len(m.records) == 0 {
		empty := "Waiting for matching stream records…"
		if m.connState == connReconnecting {
			empty = "Reconnecting to Paprika Stream server…"
		}
		lines = append(lines, "", m.theme.subtle.Render("  "+empty))
	} else {
		end := min(len(m.records), m.streamScroll+rowsVisible)
		for i := m.streamScroll; i < end; i++ {
			lines = append(lines, m.renderStreamRow(m.records[i], i == m.streamCursor, entityW, summaryW))
		}
	}

	content := strings.Join(lines, "\n")
	return m.theme.paneFocused.Width(paneW - 2).Height(paneH - 2).Render(content)
}

func (m *streamTUIModel) renderStreamRow(rec *streamv1.StreamRecord, selected bool, entityW, summaryW int) string {
	ts := formatTUIShortTime(rec.GetTimestampMs())
	sev := m.theme.severityBadge(rec.GetSeverity())
	sig := m.theme.signalBadge(rec.GetSignal(), rec.GetWireEncoding())
	ent := m.theme.colorizeEntity(rec.GetEntity(), rec.GetWireEncoding(), entityW)
	if selected {
		sumSel := m.theme.rowSelected.Render(tuiPadRight(rec.GetSummary(), max(8, summaryW-1)))
		return fmt.Sprintf("%s%s %s %s %s %s",
			m.theme.selMarker.Render("▌"),
			m.theme.paneSub.Render(ts),
			sev,
			sig,
			ent,
			sumSel,
		)
	}
	sum := m.theme.colorizeSummary(rec.GetSummary(), rec.GetSeverity(), summaryW)
	return fmt.Sprintf(" %s %s %s %s %s", m.theme.subtle.Render(ts), sev, sig, ent, sum)
}

func (m *streamTUIModel) renderRecordInspectorPane(paneW, paneH int) string {
	innerW := max(20, paneW-4)
	maxLines := max(4, paneH-2)
	rec := m.selectedRecord()
	if rec == nil {
		return m.theme.pane.Width(paneW - 2).Height(paneH - 2).Render(
			m.theme.paneTitle.Render("INSPECTOR") + "\n\n" + m.theme.subtle.Render("Select a stream record to inspect details."),
		)
	}

	lines := []string{
		m.theme.paneTitle.Render(fmt.Sprintf("INSPECTOR  #%d", rec.GetSequence())),
		fmt.Sprintf("%s %s  %s",
			m.theme.severityBadge(rec.GetSeverity()),
			m.theme.signalBadge(rec.GetSignal(), rec.GetWireEncoding()),
			m.theme.subtle.Render(formatStreamTimestampMs(rec.GetTimestampMs())),
		),
		m.theme.strong.Render(tuiClipText(rec.GetSummary(), innerW)),
		m.theme.headerRule.Render(strings.Repeat("─", min(innerW, 48))),
	}

	lines = appendInspectorEntityLines(lines, &m.theme, rec, innerW)
	lines = appendInspectorSignalLines(lines, &m.theme, rec, innerW)
	lines = appendInspectorLabelLines(lines, &m.theme, rec.GetLabels(), innerW, maxLines)
	if len(lines) > maxLines-1 {
		lines = lines[:maxLines-1]
	}
	lines = append(lines,
		m.theme.keyHint.Render("A")+" app  "+
			m.theme.keyHint.Render("L")+" logs  "+
			m.theme.keyHint.Render("d")+" drilldowns  "+
			m.theme.keyHint.Render("o")+" web  "+
			m.theme.keyHint.Render("P")+" pin  "+
			m.theme.keyHint.Render("R")+" capture",
	)
	return m.theme.pane.Width(paneW - 2).Height(paneH - 2).Render(strings.Join(lines, "\n"))
}

func appendInspectorEntityLines(lines []string, th *streamTUITheme, rec *streamv1.StreamRecord, innerW int) []string {
	ent := rec.GetEntity()
	clStyle := th.clusterStyle(ent.GetCluster())
	lines = appendStyledKVLine(lines, th, "Cluster", ent.GetCluster(), &clStyle, innerW)
	lines = appendStyledKVLine(lines, th, "Namespace", ent.GetNamespace(), &th.nsStyle, innerW)
	lines = appendStyledKVLine(lines, th, "App", ent.GetApplication(), &th.crdKindStyle, innerW)
	kindVal := ent.GetKind()
	if ent.GetApiVersion() != "" {
		kindVal += " (" + ent.GetApiVersion() + ")"
	}
	kindStyle := &th.kindStyle
	if isCRDWireEncoding(rec.GetWireEncoding()) || ent.GetApiVersion() != "" {
		kindStyle = &th.crdKindStyle
	}
	lines = appendStyledKVLine(lines, th, "Kind", kindVal, kindStyle, innerW)
	lines = appendStyledKVLine(lines, th, "Object", ent.GetName(), &th.strong, innerW)
	lines = appendKVLine(lines, th, "Source", rec.GetSource(), innerW)
	return appendStyledKVLine(lines, th, "Wire", formatWireEncoding(rec.GetWireEncoding()), &th.paneSub, innerW)
}

func appendInspectorSignalLines(lines []string, th *streamTUITheme, rec *streamv1.StreamRecord, innerW int) []string {
	if met := rec.GetMetric(); met != nil && met.GetMetricName() != "" {
		val := fmt.Sprintf("%s=%.2f%s (base=%.2f z=%.2f)",
			met.GetMetricName(), met.GetValue(), met.GetUnit(), met.GetBaselineMean(), met.GetZScore())
		lines = appendKVLine(lines, th, "Metric", val, innerW)
	}
	if rec.GetTraceId() != "" {
		val := rec.GetTraceId()
		if rec.GetSpanDurationMs() > 0 {
			val += fmt.Sprintf(" (%.1fms)", rec.GetSpanDurationMs())
		}
		lines = appendKVLine(lines, th, "Trace", val, innerW)
	}
	if rec.GetBody() != "" {
		lines = append(lines, th.subtle.Render("Body: ")+tuiClipText(rec.GetBody(), max(10, innerW-6)))
	}
	return lines
}

func appendInspectorLabelLines(lines []string, th *streamTUITheme, labels map[string]string, innerW, maxLines int) []string {
	if len(labels) == 0 {
		return lines
	}
	lines = append(lines, th.subtle.Render("Labels:"))
	for _, k := range sortedMapKeysCLI(labels) {
		if len(lines) >= maxLines-2 {
			break
		}
		lines = append(lines, "  "+th.subtle.Render(k+"=")+tuiClipText(labels[k], max(8, innerW-len(k)-4)))
	}
	return lines
}

func (m *streamTUIModel) renderAnomaliesTab(bodyH int) string {
	leftW := int(float64(m.width) * 0.56)
	rightW := m.width - leftW
	if m.width < tuiWideSplitMinCols {
		topH := max(6, bodyH/2)
		return lipgloss.JoinVertical(
			lipgloss.Left,
			m.renderAnomalyListPane(m.width, topH),
			m.renderAnomalyDetailPane(m.width, bodyH-topH),
		)
	}
	return lipgloss.JoinHorizontal(
		lipgloss.Top,
		m.renderAnomalyListPane(leftW, bodyH),
		m.renderAnomalyDetailPane(rightW, bodyH),
	)
}

func (m *streamTUIModel) renderAnomalyListPane(paneW, paneH int) string {
	innerW := max(24, paneW-4)
	rowsVisible := max(1, paneH-4)
	lines := []string{
		m.theme.paneTitle.Render(fmt.Sprintf("SURFACED ANOMALIES (%d)", len(m.anomalies))),
		m.theme.tableHeader.Render(fmt.Sprintf("%-4s %-6s %-4s %-22s  %s", "SEV", "STATUS", "CONF", "SCOPE", "TITLE")),
	}
	if len(m.anomalies) == 0 {
		lines = append(lines, "", m.theme.subtle.Render("  No active anomalies in current horizon."))
	} else {
		start := max(0, m.anomalyCursor-rowsVisible+1)
		end := min(len(m.anomalies), start+rowsVisible)
		titleW := max(10, innerW-42)
		for i := start; i < end; i++ {
			ev := m.anomalies[i]
			scope := m.theme.colorizeEntity(ev.GetEntity(), 0, 22)
			conf := m.theme.metricNum.Render(fmt.Sprintf("%3.0f%%", ev.GetConfidence()*100))
			status := m.theme.anomalyStatusBadge(ev.GetStatus())
			sev := m.theme.severityBadge(ev.GetSeverity())
			if i == m.anomalyCursor {
				title := m.theme.rowSelected.Render(tuiPadRight(ev.GetTitle(), max(8, titleW-1)))
				lines = append(lines, fmt.Sprintf("%s%s %s %s %s %s", m.theme.selMarker.Render("▌"), sev, status, conf, scope, title))
			} else {
				title := m.theme.colorizeSummary(ev.GetTitle(), ev.GetSeverity(), titleW)
				lines = append(lines, fmt.Sprintf(" %s %s %s %s %s", sev, status, conf, scope, title))
			}
		}
	}
	return m.theme.paneFocused.Width(paneW - 2).Height(paneH - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderAnomalyDetailPane(paneW, paneH int) string {
	innerW := max(20, paneW-4)
	maxLines := max(4, paneH-2)
	ev := m.selectedAnomaly()
	if ev == nil {
		return m.theme.pane.Width(paneW - 2).Height(paneH - 2).Render(
			m.theme.paneTitle.Render("ANOMALY DETAIL") + "\n\n" + m.theme.subtle.Render("Select an anomaly to inspect correlated evidence."),
		)
	}
	lines := []string{
		m.theme.paneTitle.Render("ANOMALY · " + tuiClipText(ev.GetId(), 26)),
		fmt.Sprintf("%s  %s  conf=%s  hits=%s  %s",
			m.theme.severityBadge(ev.GetSeverity()),
			m.theme.anomalyStatusBadge(ev.GetStatus()),
			m.theme.metricNum.Render(fmt.Sprintf("%.0f%%", ev.GetConfidence()*100)),
			m.theme.sevWarn.Render(strconv.FormatUint(uint64(ev.GetOccurrenceCount()), 10)),
			m.theme.subtle.Render(formatTUIAge(ev.GetLastSeenMs(), m.now)),
		),
		m.theme.strong.Render(tuiClipText(ev.GetTitle(), innerW)),
		m.theme.colorizeSummary(ev.GetSummary(), ev.GetSeverity(), innerW),
	}
	lines = appendKVLine(lines, &m.theme, "Detector", ev.GetDetector(), innerW)
	lines = appendKVLine(lines, &m.theme, "Scope", formatStreamEntity(ev.GetEntity()), innerW)
	lines = appendKVLine(lines, &m.theme, "Causality", ev.GetCausalityHint(), innerW)

	if len(ev.GetEvidence()) > 0 {
		lines = append(lines, m.theme.subtle.Render("Correlated Evidence:"))
		for _, item := range ev.GetEvidence() {
			if len(lines) >= maxLines-3 {
				break
			}
			lines = append(lines, "  • "+m.theme.signalBadge(item.GetSignal(), 0)+" "+tuiClipText(item.GetSummary(), max(8, innerW-10)))
		}
	}
	if len(ev.GetDrilldowns()) > 0 && len(lines) < maxLines-2 {
		lines = append(lines, m.theme.subtle.Render("Drilldowns (press d to launch / o to open web):"))
		for _, dl := range ev.GetDrilldowns() {
			if len(lines) >= maxLines-1 {
				break
			}
			lines = append(lines, "  "+m.theme.drilldownBadge(drilldownKindBadgeLabel(dl.GetKind()))+" "+
				m.theme.strong.Render(dl.GetLabel())+" "+
				m.theme.linkURL.Render(tuiClipText(dl.GetHref(), max(8, innerW-len(dl.GetLabel())-14))))
		}
	}
	if len(lines) > maxLines-1 {
		lines = lines[:maxLines-1]
	}
	lines = append(lines,
		m.theme.keyHint.Render("A")+" app  "+
			m.theme.keyHint.Render("d")+" drilldowns  "+
			m.theme.keyHint.Render("o")+" web  "+
			m.theme.keyHint.Render("a")+" ack  "+
			m.theme.keyHint.Render("x")+" resolve  "+
			m.theme.keyHint.Render("R")+" capture",
	)
	return m.theme.pane.Width(paneW - 2).Height(paneH - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderRecorderTab(bodyH int) string {
	if m.showTriggers {
		return m.renderTriggersView(bodyH)
	}
	leftW := int(float64(m.width) * 0.54)
	rightW := m.width - leftW
	if m.width < tuiWideSplitMinCols {
		topH := max(6, bodyH/2)
		return lipgloss.JoinVertical(
			lipgloss.Left,
			m.renderCapsuleListPane(m.width, topH),
			m.renderCapsuleDetailPane(m.width, bodyH-topH),
		)
	}
	return lipgloss.JoinHorizontal(
		lipgloss.Top,
		m.renderCapsuleListPane(leftW, bodyH),
		m.renderCapsuleDetailPane(rightW, bodyH),
	)
}

func (m *streamTUIModel) renderCapsuleListPane(paneW, paneH int) string {
	innerW := max(24, paneW-4)
	rowsVisible := max(1, paneH-5)
	headerLine := m.theme.paneTitle.Render(fmt.Sprintf("FLIGHT RECORDER CAPSULES (%d)", len(m.capsules))) +
		"  " + m.theme.subtle.Render(fmt.Sprintf("[T: CEL Triggers (%d)]", len(m.triggers)))

	diskLine := m.theme.subtle.Render("Disk LRU: not reported yet")
	if st := m.recorderStats.GetStore(); st != nil {
		ratio := safeRatio(float64(st.GetUsedDiskBytes()), float64(st.GetMaxDiskBytes()))
		diskLine = fmt.Sprintf("Disk LRU %s %s/%s  (%d/%d caps · %.1fx gzip)",
			m.theme.renderBar(ratio, 14),
			formatTUIBytes(st.GetUsedDiskBytes()),
			formatTUIBytes(st.GetMaxDiskBytes()),
			st.GetStoredCapsules(),
			st.GetMaxCapsules(),
			st.GetCompressionRatio(),
		)
	}

	lines := []string{
		headerLine,
		diskLine,
		m.theme.tableHeader.Render(fmt.Sprintf("%-3s %-7s %-6s %-22s  %s", "PIN", "STATUS", "SIZE", "SCOPE", "TITLE")),
	}
	if len(m.capsules) == 0 {
		lines = append(lines, "", m.theme.subtle.Render("  No incident capsules recorded yet (press R on a record to capture)."))
	} else {
		start := max(0, m.capsuleCursor-rowsVisible+1)
		end := min(len(m.capsules), start+rowsVisible)
		titleW := max(10, innerW-43)
		for i := start; i < end; i++ {
			c := m.capsules[i]
			pin := m.theme.subtle.Render(" · ")
			if c.GetPinned() {
				pin = m.theme.sevWarn.Render(" ★ ")
			}
			status := m.theme.capsuleStatusBadge(c.GetStatus())
			sz := m.theme.metricNum.Render(tuiPadRight(formatTUIBytes(c.GetCompressedBytes()), 6))
			scope := m.theme.colorizeEntity(c.GetEntity(), 0, 22)
			if i == m.capsuleCursor {
				title := m.theme.rowSelected.Render(tuiPadRight(c.GetTitle(), max(8, titleW-1)))
				lines = append(lines, fmt.Sprintf("%s%s %s %s %s %s", m.theme.selMarker.Render("▌"), pin, status, sz, scope, title))
			} else {
				title := m.theme.colorizeSummary(c.GetTitle(), c.GetSeverity(), titleW)
				lines = append(lines, fmt.Sprintf(" %s %s %s %s %s", pin, status, sz, scope, title))
			}
		}
	}
	return m.theme.paneFocused.Width(paneW - 2).Height(paneH - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderCapsuleDetailPane(paneW, paneH int) string {
	innerW := max(20, paneW-4)
	maxLines := max(4, paneH-2)
	sel := m.selectedCapsuleSummary()
	if sel == nil {
		return m.theme.pane.Width(paneW - 2).Height(paneH - 2).Render(
			m.theme.paneTitle.Render("CAPSULE FORENSICS") + "\n\n" + m.theme.subtle.Render("Select a capsule and press Enter to load forensics."),
		)
	}
	lines := []string{
		m.theme.paneTitle.Render("CAPSULE · " + tuiClipText(sel.GetId(), 26)),
		fmt.Sprintf("%s  pre=%d post=%d total=%d  %s",
			m.theme.severityBadge(sel.GetSeverity()),
			sel.GetPreTriggerCount(),
			sel.GetPostTriggerCount(),
			sel.GetRecordCount(),
			formatTUIAge(sel.GetTriggeredAtMs(), m.now),
		),
		m.theme.strong.Render(tuiClipText(sel.GetTitle(), innerW)),
	}
	lines = appendKVLine(lines, &m.theme, "Trigger", sel.GetTriggerReason(), innerW)
	lines = appendKVLine(lines, &m.theme, "Brief", sel.GetBrief(), innerW)
	lines = appendCapsuleSuspectLines(lines, &m.theme, sel.GetSuspectChanges(), innerW, maxLines)
	lines = m.appendLoadedCapsuleForensics(lines, sel.GetId(), innerW, maxLines)

	if len(lines) > maxLines-1 {
		lines = lines[:maxLines-1]
	}
	lines = append(lines,
		m.theme.keyHint.Render("Enter")+" inspect  "+
			m.theme.keyHint.Render("A")+" app  "+
			m.theme.keyHint.Render("d")+" drilldowns  "+
			m.theme.keyHint.Render("p")+" pin  "+
			m.theme.keyHint.Render("T")+" triggers",
	)
	return m.theme.pane.Width(paneW - 2).Height(paneH - 2).Render(strings.Join(lines, "\n"))
}

func appendCapsuleSuspectLines(lines []string, th *streamTUITheme, changes []*streamv1.SuspectChange, innerW, maxLines int) []string {
	if len(changes) == 0 {
		return lines
	}
	lines = append(lines, th.subtle.Render("What Changed? (Suspect Changes):"))
	for _, sc := range changes {
		if len(lines) >= maxLines-4 {
			break
		}
		lines = append(lines, fmt.Sprintf("  • [%.0f%%] %s",
			sc.GetConfidence()*100, tuiClipText(sc.GetSummary(), max(8, innerW-12))))
	}
	return lines
}

func (m *streamTUIModel) appendLoadedCapsuleForensics(lines []string, selectedID string, innerW, maxLines int) []string {
	if m.loadingCapsule {
		return append(lines, m.theme.pauseBadge.Render(m.spinner.View()+" Loading full capsule forensics…"))
	}
	if m.loadedCapsule == nil || m.loadedCapsule.GetSummary().GetId() != selectedID {
		return lines
	}
	lines = appendCapsuleCausalLines(lines, &m.theme, m.loadedCapsule.GetCausalEdges(), innerW, maxLines)
	return appendCapsuleNovelLogLines(lines, &m.theme, m.loadedCapsule.GetNovelLogTemplates(), innerW, maxLines)
}

func appendCapsuleCausalLines(lines []string, th *streamTUITheme, edges []*streamv1.CausalEdge, innerW, maxLines int) []string {
	if len(edges) == 0 || len(lines) >= maxLines-2 {
		return lines
	}
	lines = append(lines, th.subtle.Render("Causal Chain:"))
	for _, edge := range edges {
		if len(lines) >= maxLines-1 {
			break
		}
		lines = append(lines, "  → "+tuiClipText(edge.GetFromStage()+" → "+edge.GetToStage()+": "+edge.GetDescription(), max(8, innerW-4)))
	}
	return lines
}

func appendCapsuleNovelLogLines(lines []string, th *streamTUITheme, templates []*streamv1.NovelLogSignature, innerW, maxLines int) []string {
	if len(templates) == 0 || len(lines) >= maxLines-2 {
		return lines
	}
	lines = append(lines, th.subtle.Render("Novel Log Templates:"))
	for _, nl := range templates {
		if len(lines) >= maxLines-1 {
			break
		}
		lines = append(lines, fmt.Sprintf("  • (%dx) %s", nl.GetCount(), tuiClipText(nl.GetTemplate(), max(8, innerW-12))))
	}
	return lines
}

func (m *streamTUIModel) renderTriggersView(bodyH int) string {
	innerW := max(30, m.width-4)
	rowsVisible := max(1, bodyH-5)
	rows := m.renderTriggerRows(innerW, rowsVisible)
	lines := make([]string, 0, len(rows)+2)
	lines = append(lines,
		m.theme.paneTitle.Render(fmt.Sprintf("CEL FLIGHT RECORDER TRIGGERS (%d)", len(m.triggers)))+
			"  "+m.theme.subtle.Render("[T: Back to Capsules · Enter: Enable/Pause]"),
		m.theme.tableHeader.Render(fmt.Sprintf("%-6s %-24s %-6s  %s", "STATE", "NAME", "HITS", "CEL EXPRESSION")),
	)
	lines = append(lines, rows...)
	return m.theme.paneFocused.Width(m.width - 2).Height(bodyH - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderTriggerRows(innerW, rowsVisible int) []string {
	if len(m.triggers) == 0 {
		return []string{"", m.theme.subtle.Render("  No CEL recording triggers configured.")}
	}
	exprW := max(14, innerW-40)
	start := max(0, m.triggerCursor-rowsVisible+1)
	end := min(len(m.triggers), start+rowsVisible)
	rows := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		tr := m.triggers[i]
		state := "PAUSED"
		if tr.GetEnabled() {
			state = "ACTIVE"
		}
		row := fmt.Sprintf("%-6s %s %-6d  %s",
			state,
			tuiPadRight(tr.GetName(), 24),
			tr.GetHitCount(),
			tuiPadRight(tr.GetExpression(), exprW),
		)
		rows = append(rows, m.styleTriggerRow(row, i == m.triggerCursor, tr.GetEnabled()))
	}
	return rows
}

func (m *streamTUIModel) styleTriggerRow(row string, selected, enabled bool) string {
	if selected {
		return m.theme.rowSelected.Render(row)
	}
	if enabled {
		return m.theme.liveBadge.Render(row[:6]) + row[6:]
	}
	return m.theme.subtle.Render(row)
}

func (m *streamTUIModel) renderHorizonTab(bodyH int) string {
	kpiH := min(9, max(7, bodyH/2))
	botH := max(6, bodyH-kpiH)

	cardW := m.width / 3
	lastW := m.width - cardW*2
	topRow := lipgloss.JoinHorizontal(
		lipgloss.Top,
		m.renderHorizonRingCard(cardW, kpiH),
		m.renderWatchersCard(cardW, kpiH),
		m.renderRecorderSummaryCard(lastW, kpiH),
	)

	leftW := m.width / 2
	rightW := m.width - leftW
	botRow := lipgloss.JoinHorizontal(
		lipgloss.Top,
		m.renderFocusTargetsPane(leftW, botH),
		m.renderRolloutGuardianPane(rightW, botH),
	)
	return lipgloss.JoinVertical(lipgloss.Left, topRow, botRow)
}

func (m *streamTUIModel) renderHorizonRingCard(w, h int) string {
	hr := m.horizon
	lines := []string{m.theme.paneTitle.Render("QUERY HORIZON")}
	if hr == nil {
		lines = append(lines, m.theme.subtle.Render("Awaiting telemetry…"))
	} else {
		memRatio := safeRatio(float64(hr.GetUsedBytes()), float64(hr.GetMaxBytes()))
		lines = append(lines,
			fmt.Sprintf("Rate: %.1f rec/s  %s", hr.GetIngestRatePerSec(), m.theme.renderSparkline(m.rateHistory)),
			fmt.Sprintf("Ring: %s %.0f%%", m.theme.renderBar(memRatio, 12), memRatio*100),
			fmt.Sprintf("Buff: %d/%d  (%s/%s)", hr.GetBufferedRecords(), hr.GetMaxRecords(), formatTUIBytes(hr.GetUsedBytes()), formatTUIBytes(hr.GetMaxBytes())),
			fmt.Sprintf("Win:  %ds hot (-/+ to tune)  drop=%d", hr.GetHotWindowSeconds(), hr.GetDroppedCount()),
			fmt.Sprintf("Heap: %s  goroutines=%d", formatTUIBytes(hr.GetHeapInuseBytes()), hr.GetGoroutines()),
		)
	}
	return m.theme.pane.Width(w - 2).Height(h - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderWatchersCard(w, h int) string {
	hr := m.horizon
	lines := []string{m.theme.paneTitle.Render("WATCHERS & TAILERS")}
	if hr == nil {
		lines = append(lines, m.theme.subtle.Render("Awaiting telemetry…"))
	} else {
		tailRatio := safeRatio(float64(hr.GetActiveLogTails()), float64(hr.GetMaxLogTails()))
		lines = append(lines,
			fmt.Sprintf("Built-in Protobuf:  %d watchers", hr.GetProtobufWatchers()),
			fmt.Sprintf("CRD PartialMeta:    %d watchers (%d promoted)", hr.GetCrdMetadataWatchers(), hr.GetCrdFullPromotions()),
			fmt.Sprintf("Log Tails: %s %d/%d", m.theme.renderBar(tailRatio, 10), hr.GetActiveLogTails(), hr.GetMaxLogTails()),
			fmt.Sprintf("Clusters/Subs:      %d clusters · %d subs", len(hr.GetObservedClusters()), hr.GetActiveSubscriptions()),
			fmt.Sprintf("Cache Hit Ratio:    %.1f%%", hr.GetCacheHitRatio()*100),
		)
	}
	return m.theme.pane.Width(w - 2).Height(h - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderRecorderSummaryCard(w, h int) string {
	rs := m.recorderStats
	lines := []string{m.theme.paneTitle.Render("FLIGHT RECORDER & FLEET")}
	if rs == nil {
		lines = append(lines, m.theme.subtle.Render("Awaiting recorder telemetry…"))
	} else {
		st := rs.GetStore()
		diskRatio := safeRatio(float64(st.GetUsedDiskBytes()), float64(st.GetMaxDiskBytes()))
		lines = append(lines,
			fmt.Sprintf("Captures: %d active · %d sealed · %d total", rs.GetActiveCaptures(), rs.GetTotalSealed(), rs.GetTotalTriggered()),
			fmt.Sprintf("Disk LRU: %s %s/%s", m.theme.renderBar(diskRatio, 10), formatTUIBytes(st.GetUsedDiskBytes()), formatTUIBytes(st.GetMaxDiskBytes())),
			fmt.Sprintf("Capsules: %d/%d (%d pinned · %.1fx)", st.GetStoredCapsules(), st.GetMaxCapsules(), st.GetPinnedCapsules(), st.GetCompressionRatio()),
			fmt.Sprintf("Contagions: %d active  Triggers: %d", rs.GetActiveContagions(), len(m.triggers)),
			fmt.Sprintf("Saved Views: %d persisted", len(m.savedQueries)),
		)
	}
	return m.theme.pane.Width(w - 2).Height(h - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderFocusTargetsPane(w, h int) string {
	innerW := max(20, w-4)
	rows := max(1, h-4)
	lines := []string{
		m.theme.paneTitle.Render(fmt.Sprintf("ATTENTION FOCUS TARGETS (%d)", len(m.focusTargets))),
		m.theme.tableHeader.Render(fmt.Sprintf("%-6s %-5s %-24s  %s", "TIER", "SCORE", "WORKLOAD", "REASON")),
	}
	if len(m.focusTargets) == 0 {
		lines = append(lines, m.theme.subtle.Render("  No active focus targets yet."))
	} else {
		reasonW := max(8, innerW-39)
		for i := 0; i < min(len(m.focusTargets), rows); i++ {
			ft := m.focusTargets[i]
			scope := m.theme.clusterStyle(ft.GetCluster()).Render(ft.GetCluster()) +
				m.theme.subtle.Render("/") + m.theme.nsStyle.Render(ft.GetNamespace()) +
				m.theme.subtle.Render("/") + m.theme.crdKindStyle.Render(ft.GetApplication())
			lines = append(lines, fmt.Sprintf("%s %s %s  %s",
				m.theme.focusTierBadge(ft.GetTier()),
				m.theme.metricNum.Render(fmt.Sprintf("%5.1f", ft.GetScore())),
				scope,
				m.theme.sumWarn.Render(tuiClipText(ft.GetTopReason(), reasonW)),
			))
		}
	}
	return m.theme.pane.Width(w - 2).Height(h - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderRolloutGuardianPane(w, h int) string {
	innerW := max(20, w-4)
	maxRows := max(1, h-4)
	lines := []string{
		m.theme.paneTitle.Render(fmt.Sprintf("ROLLOUT GUARDIAN (%d) & BREAKERS (%d)", len(m.rolloutGuards), len(m.waveBreakers))),
	}
	if len(m.rolloutGuards) == 0 && len(m.waveBreakers) == 0 {
		lines = append(lines, m.theme.subtle.Render("  No active canary rollout guards or wave breakers."))
	}
	for _, rg := range m.rolloutGuards {
		if len(lines) >= maxRows+1 {
			break
		}
		lines = append(lines, fmt.Sprintf(" %s %s  %s/%s  %s",
			m.theme.rolloutVerdictBadge(rg.GetVerdict()),
			m.theme.metricNum.Render(fmt.Sprintf("%3d%%", rg.GetCanaryWeight())),
			m.theme.nsStyle.Render(rg.GetNamespace()),
			m.theme.strong.Render(rg.GetRolloutName()),
			m.theme.sumWarn.Render(tuiClipText(strings.Join(rg.GetReasons(), "; "), max(8, innerW-38))),
		))
	}
	for _, wb := range m.waveBreakers {
		if len(lines) >= maxRows+1 {
			break
		}
		lines = append(lines, m.theme.toastErr.Render("  BREAKER ")+tuiClipText(wb.GetScopeKey()+": "+wb.GetReason(), max(8, innerW-12)))
	}
	return m.theme.pane.Width(w - 2).Height(h - 2).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderViewsModal() string {
	boxW := min(max(56, m.width-14), 92)
	innerW := boxW - 6
	rows := m.renderViewsModalRows(innerW)
	lines := make([]string, 0, len(rows)+5)
	lines = append(lines,
		m.theme.paneTitle.Render(fmt.Sprintf("SAVED STREAM VIEWS (%d)", len(m.savedQueries))),
		m.theme.subtle.Render("Shared across CLI, Stream Console, and MCP tail_stream"),
		"",
	)
	lines = append(lines, rows...)
	lines = append(lines, "",
		m.theme.keyHint.Render("Enter")+" apply   "+
			m.theme.keyHint.Render("c")+" clear active   "+
			m.theme.keyHint.Render("d")+" delete   "+
			m.theme.keyHint.Render("Esc")+" close",
	)
	return m.theme.modalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderViewsModalRows(innerW int) []string {
	if len(m.savedQueries) == 0 {
		return []string{m.theme.subtle.Render("No saved views yet — press Esc then S to save your current filter.")}
	}
	filterW := max(14, innerW-34)
	limit := min(len(m.savedQueries), 12)
	rows := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		q := m.savedQueries[i]
		mark := "  "
		if q.GetId() == m.savedQueryID {
			mark = "● "
		}
		crdTag := "    "
		if q.GetWatchBackground() {
			crdTag = "[CRD]"
		}
		row := fmt.Sprintf("%s%s %s  %s",
			mark,
			tuiPadRight(q.GetName(), 22),
			crdTag,
			tuiPadRight(summarizeProtoStreamFilter(q.GetFilter()), filterW),
		)
		if i == m.viewsCursor {
			row = m.theme.rowSelected.Render(row)
		}
		rows = append(rows, row)
	}
	return rows
}

func (m *streamTUIModel) renderSaveViewModal() string {
	boxW := min(max(54, m.width-18), 72)
	pinBox := "[ ]"
	if m.savePinned {
		pinBox = "[x]"
	}
	crdBox := "[ ]"
	if m.saveBgCRD {
		crdBox = "[x]"
	}
	focusMark := func(idx int, label string) string {
		if m.saveFieldIdx == idx {
			return m.theme.keyHint.Render("▸ " + label)
		}
		return "  " + label
	}
	lines := []string{
		m.theme.paneTitle.Render("SAVE REUSABLE STREAM VIEW"),
		m.theme.subtle.Render("Persisted on control plane for Console, CLI & MCP"),
		"",
		focusMark(0, "Name:"),
		"  " + m.saveNameInput.View(&m.theme),
		focusMark(1, "Tags:"),
		"  " + m.saveTagsInput.View(&m.theme),
		focusMark(2, pinBox+" Pin to quick-access toolbar"),
		focusMark(3, crdBox+" Keep CRD watched in background (PartialObjectMetadata)"),
		"",
		m.theme.subtle.Render("Filter: " + tuiClipText(summarizeProtoStreamFilter(m.effectiveFilter()), boxW-14)),
		"",
		m.theme.keyHint.Render("Tab") + " next  " +
			m.theme.keyHint.Render("Space") + " toggle  " +
			m.theme.keyHint.Render("Enter") + " save  " +
			m.theme.keyHint.Render("Esc") + " cancel",
	}
	return m.theme.modalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderHelpModal() string {
	boxW := min(max(58, m.width-14), 80)
	lines := []string{
		m.theme.paneTitle.Render("PAPRIKA STREAM TUI — KEYBINDINGS"),
		"",
		m.theme.strong.Render("Navigation & Workspaces"),
		"  1 / 2 / 3 / 4 / 5  Switch tab (Stream / Anomalies / Recorder / Horizon / App)",
		"  Tab / Shift+Tab    Cycle workspace tabs  ·  b / Esc: Back from App View",
		"  j / k / ↑ / ↓      Move selection (mouse wheel supported)",
		"  g / G              Jump to top / resume live tail",
		"  Enter / i          Toggle Inspector (or load Capsule / Pod Logs / toggle Trigger)",
		"",
		m.theme.strong.Render("App View & Drilldowns"),
		"  A                  Jump to In-TUI App View (Health, Sync, K8s Resource Tree)",
		"  L                  Fetch colorized Live Pod Logs for selected workload/pod",
		"  d                  Open Drilldowns Launcher (App, Logs, Dashboards, Alerts, Traces)",
		"  o                  Open primary Web Console drilldown directly in browser",
		"  f                  Filter live Stream to the selected workload (ns/app)",
		"",
		m.theme.strong.Render("Saved Views & Filtering"),
		"  v / [ ] / S / c    Saved Views picker / cycle views / save current view / clear",
		"  /  /  s  /  t      Search & DSL / cycle Severity / cycle Signal kind",
		"",
		m.theme.strong.Render("Live Operations"),
		"  p / P / R          Pause stream (or pin Capsule) / Pin focus / Flight Capture",
		"  a / x / T / - +    Ack/Resolve anomaly / Capsules↔Triggers / tune hot window",
		"  ? / q              Toggle help / Quit",
	}
	return m.theme.modalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

func (m *streamTUIModel) renderFooter() string {
	hints := m.footerHints()
	if m.toast != "" {
		style := m.theme.toastOK
		if m.toastIsErr {
			style = m.theme.toastErr
		}
		toastStr := style.Render("● " + tuiClipText(m.toast, max(16, m.width/2)))
		gap := max(2, m.width-lipgloss.Width(hints)-lipgloss.Width(toastStr))
		if lipgloss.Width(hints)+lipgloss.Width(toastStr)+2 <= m.width {
			return hints + strings.Repeat(" ", gap) + toastStr
		}
		return toastStr
	}
	return hints
}

func (m *streamTUIModel) footerHints() string {
	k := m.theme.keyHint.Render
	switch m.tab {
	case tabAnomalies:
		return fmt.Sprintf("%s app  %s drilldowns  %s web  %s ack  %s resolve  %s capture  %s help  %s quit",
			k("A"), k("d"), k("o"), k("a"), k("x"), k("R"), k("?"), k("q"))
	case tabRecorder:
		return fmt.Sprintf("%s inspect  %s app  %s drilldowns  %s pin  %s triggers  %s help  %s quit",
			k("enter"), k("A"), k("d"), k("p"), k("T"), k("?"), k("q"))
	case tabHorizon:
		return fmt.Sprintf("%s tune window  %s app  %s drilldowns  %s tabs  %s help  %s quit",
			k("-/+"), k("A"), k("d"), k("1-5"), k("?"), k("q"))
	case tabApp:
		return fmt.Sprintf("%s tree  %s logs  %s refresh  %s filter stream  %s drilldowns  %s web  %s back  %s quit",
			k("j/k"), k("L/enter"), k("r"), k("f"), k("d"), k("o"), k("b"), k("q"))
	case tabStream:
		return fmt.Sprintf("%s app  %s logs  %s drill  %s web  %s views  %s save  %s search  %s sev  %s sig  %s pause  %s help  %s quit",
			k("A"), k("L"), k("d"), k("o"), k("v"), k("S"), k("/"), k("s"), k("t"), k("p"), k("?"), k("q"))
	default:
		return ""
	}
}

func appendKVLine(lines []string, th *streamTUITheme, label, value string, maxW int) []string {
	if strings.TrimSpace(value) == "" {
		return lines
	}
	valW := max(8, maxW-len(label)-3)
	return append(lines, th.subtle.Render(fmt.Sprintf("%-9s ", label+":"))+th.objStyle.Render(tuiClipText(value, valW)))
}

func appendStyledKVLine(lines []string, th *streamTUITheme, label, value string, valStyle *lipgloss.Style, maxW int) []string {
	if strings.TrimSpace(value) == "" {
		return lines
	}
	valW := max(8, maxW-len(label)-3)
	return append(lines, th.subtle.Render(fmt.Sprintf("%-9s ", label+":"))+valStyle.Render(tuiClipText(value, valW)))
}

func sortedMapKeysCLI(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func safeRatio(num, den float64) float64 {
	if den <= 0 || num <= 0 {
		return 0
	}
	return num / den
}

func formatTUIShortTime(ms int64) string {
	if ms <= 0 {
		return "--:--:--"
	}
	full := formatStreamTimestampMs(ms)
	if len(full) >= 8 {
		return full[:8]
	}
	return full
}

func formatWireEncoding(enc streamv1.StreamWireEncoding) string {
	switch enc {
	case streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_K8S_PROTOBUF:
		return "k8s-protobuf"
	case streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_CRD_METADATA_PROTOBUF:
		return "crd-partial-meta"
	case streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_CRD_FULL_JSON:
		return "crd-promoted-full"
	case streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_TELEMETRY:
		return "telemetry"
	case streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_DERIVED:
		return "derived"
	case streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_UNSPECIFIED:
		return "-"
	default:
		return "-"
	}
}
