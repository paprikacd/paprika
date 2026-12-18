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

	tabLabels := []struct {
		tab   streamTUITab
		label string
	}{
		{tabStream, fmt.Sprintf("1 Stream (%d)", len(m.records))},
		{tabAnomalies, fmt.Sprintf("2 Anomalies (%d)", len(m.anomalies))},
		{tabRecorder, fmt.Sprintf("3 Recorder (%d)", len(m.capsules))},
		{tabHorizon, "4 Horizon"},
	}
	tabs := make([]string, 0, len(tabLabels))
	for _, item := range tabLabels {
		if m.tab == item.tab {
			tabs = append(tabs, m.theme.tabActive.Render(item.label))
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
	ent := tuiPadRight(formatStreamEntity(rec.GetEntity()), entityW)
	sum := tuiPadRight(rec.GetSummary(), summaryW)
	if selected {
		plain := fmt.Sprintf("%s %-4s %-4s %s  %s",
			ts,
			tuiClipText(formatStreamSeverity(rec.GetSeverity()), 4),
			tuiClipText(strings.ToUpper(formatStreamSignal(rec.GetSignal())), 4),
			ent,
			sum,
		)
		return m.theme.rowSelected.Render(plain)
	}
	return fmt.Sprintf("%s %s %s %s  %s", m.theme.subtle.Render(ts), sev, sig, ent, sum)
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
	lines = append(lines, m.theme.keyHint.Render("P")+" pin focus  "+m.theme.keyHint.Render("R")+" capture  "+m.theme.keyHint.Render("i")+" toggle")
	return m.theme.pane.Width(paneW - 2).Height(paneH - 2).Render(strings.Join(lines, "\n"))
}

func appendInspectorEntityLines(lines []string, th *streamTUITheme, rec *streamv1.StreamRecord, innerW int) []string {
	ent := rec.GetEntity()
	lines = appendKVLine(lines, th, "Cluster", ent.GetCluster(), innerW)
	lines = appendKVLine(lines, th, "Namespace", ent.GetNamespace(), innerW)
	lines = appendKVLine(lines, th, "App", ent.GetApplication(), innerW)
	kindVal := ent.GetKind()
	if ent.GetApiVersion() != "" {
		kindVal += " (" + ent.GetApiVersion() + ")"
	}
	lines = appendKVLine(lines, th, "Kind", kindVal, innerW)
	lines = appendKVLine(lines, th, "Object", ent.GetName(), innerW)
	lines = appendKVLine(lines, th, "Source", rec.GetSource(), innerW)
	return appendKVLine(lines, th, "Wire", formatWireEncoding(rec.GetWireEncoding()), innerW)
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
			scope := tuiPadRight(formatStreamEntity(ev.GetEntity()), 22)
			title := tuiPadRight(ev.GetTitle(), titleW)
			conf := fmt.Sprintf("%3.0f%%", ev.GetConfidence()*100)
			status := tuiPadRight(formatAnomalyStatusShort(ev.GetStatus()), 6)
			if i == m.anomalyCursor {
				row := fmt.Sprintf("%-4s %s %s %s  %s", tuiClipText(formatStreamSeverity(ev.GetSeverity()), 4), status, conf, scope, title)
				lines = append(lines, m.theme.rowSelected.Render(row))
			} else {
				row := fmt.Sprintf("%s %s %s %s  %s", m.theme.severityBadge(ev.GetSeverity()), status, m.theme.subtle.Render(conf), scope, title)
				lines = append(lines, row)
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
		fmt.Sprintf("%s  %s  conf=%.0f%%  hits=%d  seen=%s",
			m.theme.severityBadge(ev.GetSeverity()),
			m.theme.strong.Render(formatAnomalyStatusShort(ev.GetStatus())),
			ev.GetConfidence()*100,
			ev.GetOccurrenceCount(),
			formatTUIAge(ev.GetLastSeenMs(), m.now),
		),
		m.theme.strong.Render(tuiClipText(ev.GetTitle(), innerW)),
		tuiClipText(ev.GetSummary(), innerW),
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
		lines = append(lines, m.theme.subtle.Render("Drilldowns:"))
		for _, dl := range ev.GetDrilldowns() {
			if len(lines) >= maxLines-1 {
				break
			}
			lines = append(lines, "  → "+tuiClipText(dl.GetLabel()+": "+dl.GetHref(), max(8, innerW-4)))
		}
	}
	if len(lines) > maxLines-1 {
		lines = lines[:maxLines-1]
	}
	lines = append(lines, m.theme.keyHint.Render("a")+" ack  "+m.theme.keyHint.Render("x")+" resolve  "+m.theme.keyHint.Render("R")+" capture  "+m.theme.keyHint.Render("P")+" pin")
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
			pin := " · "
			if c.GetPinned() {
				pin = " ★ "
			}
			status := tuiPadRight(formatCapsuleStatusShort(c.GetStatus()), 7)
			sz := tuiPadRight(formatTUIBytes(c.GetCompressedBytes()), 6)
			scope := tuiPadRight(formatStreamEntity(c.GetEntity()), 22)
			title := tuiPadRight(c.GetTitle(), titleW)
			row := fmt.Sprintf("%s %s %s %s  %s", pin, status, sz, scope, title)
			if i == m.capsuleCursor {
				lines = append(lines, m.theme.rowSelected.Render(row))
			} else {
				lines = append(lines, row)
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
	lines = append(lines, m.theme.keyHint.Render("Enter")+" inspect  "+m.theme.keyHint.Render("p")+" pin/unpin  "+m.theme.keyHint.Render("T")+" triggers")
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
			scope := ft.GetCluster() + "/" + ft.GetNamespace() + "/" + ft.GetApplication()
			lines = append(lines, fmt.Sprintf("%-6s %5.1f %s  %s",
				formatFocusTierShort(ft.GetTier()),
				ft.GetScore(),
				tuiPadRight(scope, 24),
				tuiClipText(ft.GetTopReason(), reasonW),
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
		lines = append(lines, fmt.Sprintf("  %-8s %3d%%  %s/%s  %s",
			formatRolloutVerdictShort(rg.GetVerdict()),
			rg.GetCanaryWeight(),
			rg.GetNamespace(),
			rg.GetRolloutName(),
			tuiClipText(strings.Join(rg.GetReasons(), "; "), max(8, innerW-36)),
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
		m.theme.strong.Render("Navigation"),
		"  1 / 2 / 3 / 4    Switch workspace (Stream / Anomalies / Recorder / Horizon)",
		"  Tab / Shift+Tab  Cycle workspace tabs",
		"  j / k / ↑ / ↓    Move selection (mouse wheel supported)",
		"  g / G            Jump to top / resume live tail",
		"  Enter / i        Toggle split Inspector (or load Capsule / toggle Trigger)",
		"",
		m.theme.strong.Render("Saved Views & Filtering"),
		"  v                Open Saved Views picker (apply or delete)",
		"  [ / ]            Cycle through saved views",
		"  S                Save current filter as a reusable view (Console + CLI + MCP)",
		"  /                Search text or field DSL (e.g. kind:Certificate status:Degraded)",
		"  s / t            Cycle Severity (ALL→WARN→ERR→CRIT) / Signal kind",
		"  c                Clear active saved view & all filters",
		"",
		m.theme.strong.Render("Live Operations"),
		"  p                Pause/resume stream (or pin Capsule on Recorder tab)",
		"  P                Pin/unpin selected workload in Attention Controller",
		"  R                Trigger Black-Box Flight Recorder capture for selected scope",
		"  a / x            Acknowledge / Resolve anomaly (Anomalies tab)",
		"  T                Switch Capsules ↔ CEL Triggers (Recorder tab)",
		"  + / -            Tune Hot Horizon window ±60s (Horizon tab)",
		"  ? / q            Toggle help / Quit",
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
		return fmt.Sprintf("%s move  %s ack  %s resolve  %s capture  %s views  %s help  %s quit",
			k("j/k"), k("a"), k("x"), k("R"), k("v"), k("?"), k("q"))
	case tabRecorder:
		return fmt.Sprintf("%s move  %s inspect/toggle  %s pin  %s capsules/triggers  %s help  %s quit",
			k("j/k"), k("enter"), k("p"), k("T"), k("?"), k("q"))
	case tabHorizon:
		return fmt.Sprintf("%s tune hot window  %s tabs  %s views  %s help  %s quit",
			k("-/+"), k("1-4"), k("v"), k("?"), k("q"))
	case tabStream:
		return fmt.Sprintf("%s move  %s inspect  %s search  %s sev  %s sig  %s views  %s save  %s pause  %s pin  %s capture  %s help  %s quit",
			k("j/k"), k("i"), k("/"), k("s"), k("t"), k("v"), k("S"), k("p"), k("P"), k("R"), k("?"), k("q"))
	default:
		return ""
	}
}

func appendKVLine(lines []string, th *streamTUITheme, label, value string, maxW int) []string {
	if strings.TrimSpace(value) == "" {
		return lines
	}
	valW := max(8, maxW-len(label)-3)
	return append(lines, th.subtle.Render(fmt.Sprintf("%-9s ", label+":"))+tuiClipText(value, valW))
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

func formatAnomalyStatusShort(st streamv1.AnomalyStatus) string {
	switch st {
	case streamv1.AnomalyStatus_ANOMALY_STATUS_ACTIVE:
		return "ACTIVE"
	case streamv1.AnomalyStatus_ANOMALY_STATUS_ESCALATING:
		return "ESCAL"
	case streamv1.AnomalyStatus_ANOMALY_STATUS_MITIGATING:
		return "MITIG"
	case streamv1.AnomalyStatus_ANOMALY_STATUS_ACKNOWLEDGED:
		return "ACKED"
	case streamv1.AnomalyStatus_ANOMALY_STATUS_RESOLVED:
		return "RESOLV"
	case streamv1.AnomalyStatus_ANOMALY_STATUS_UNSPECIFIED:
		return "-"
	default:
		return "-"
	}
}

func formatCapsuleStatusShort(st streamv1.CapsuleStatus) string {
	switch st {
	case streamv1.CapsuleStatus_CAPSULE_STATUS_CAPTURING:
		return "RECORD"
	case streamv1.CapsuleStatus_CAPSULE_STATUS_SEALED:
		return "SEALED"
	case streamv1.CapsuleStatus_CAPSULE_STATUS_UNSPECIFIED:
		return "-"
	default:
		return "-"
	}
}

func formatFocusTierShort(t streamv1.FocusTier) string {
	switch t {
	case streamv1.FocusTier_FOCUS_TIER_PINNED:
		return "PINNED"
	case streamv1.FocusTier_FOCUS_TIER_HOT:
		return "HOT"
	case streamv1.FocusTier_FOCUS_TIER_WARM:
		return "WARM"
	case streamv1.FocusTier_FOCUS_TIER_COOL:
		return "COOL"
	case streamv1.FocusTier_FOCUS_TIER_UNSPECIFIED:
		return "-"
	default:
		return "-"
	}
}

func formatRolloutVerdictShort(v streamv1.RolloutVerdict) string {
	switch v {
	case streamv1.RolloutVerdict_ROLLOUT_VERDICT_HEALTHY:
		return "HEALTHY"
	case streamv1.RolloutVerdict_ROLLOUT_VERDICT_HOLD:
		return "HOLD"
	case streamv1.RolloutVerdict_ROLLOUT_VERDICT_ROLLBACK:
		return "ROLLBACK"
	case streamv1.RolloutVerdict_ROLLOUT_VERDICT_UNSPECIFIED:
		return "-"
	default:
		return "-"
	}
}
