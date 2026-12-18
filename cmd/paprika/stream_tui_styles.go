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
	"math"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
)

type streamTUITheme struct {
	brand       lipgloss.Style
	liveBadge   lipgloss.Style
	pauseBadge  lipgloss.Style
	reconnBadge lipgloss.Style
	tabActive   lipgloss.Style
	tabInactive lipgloss.Style
	viewActive  lipgloss.Style
	viewPill    lipgloss.Style
	viewCRDBadg lipgloss.Style
	subtle      lipgloss.Style
	strong      lipgloss.Style
	keyHint     lipgloss.Style
	headerRule  lipgloss.Style
	pane        lipgloss.Style
	paneFocused lipgloss.Style
	paneTitle   lipgloss.Style
	tableHeader lipgloss.Style
	rowSelected lipgloss.Style
	modalBox    lipgloss.Style
	toastOK     lipgloss.Style
	toastErr    lipgloss.Style

	sevCrit lipgloss.Style
	sevErr  lipgloss.Style
	sevWarn lipgloss.Style
	sevInfo lipgloss.Style

	sigAnom lipgloss.Style
	sigK8s  lipgloss.Style
	sigLog  lipgloss.Style
	sigMet  lipgloss.Style
	sigTrc  lipgloss.Style
	sigAlrt lipgloss.Style
	sigRoll lipgloss.Style

	barOK   lipgloss.Style
	barWarn lipgloss.Style
	barCrit lipgloss.Style
	barBg   lipgloss.Style
	spark   lipgloss.Style
}

func newStreamTUITheme() streamTUITheme {
	paprika := lipgloss.AdaptiveColor{Light: "#C43C22", Dark: "#E85D3F"}
	steel := lipgloss.AdaptiveColor{Light: "#2563EB", Dark: "#60A5FA"}
	emerald := lipgloss.AdaptiveColor{Light: "#047857", Dark: "#34D399"}
	amber := lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"}
	crimson := lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F87171"}
	violet := lipgloss.AdaptiveColor{Light: "#6D28D9", Dark: "#A78BFA"}
	cyan := lipgloss.AdaptiveColor{Light: "#0E7490", Dark: "#22D3EE"}
	muted := lipgloss.AdaptiveColor{Light: "#64748B", Dark: "#94A3B8"}
	border := lipgloss.AdaptiveColor{Light: "#CBD5E1", Dark: "#334155"}
	fg := lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#E2E8F0"}
	selBg := lipgloss.AdaptiveColor{Light: "#E2E8F0", Dark: "#1E293B"}
	pillBg := lipgloss.AdaptiveColor{Light: "#F1F5F9", Dark: "#162032"}
	onBrand := lipgloss.Color("#FFFFFF")

	return streamTUITheme{
		brand:       lipgloss.NewStyle().Bold(true).Foreground(onBrand).Background(paprika).Padding(0, 1),
		liveBadge:   lipgloss.NewStyle().Bold(true).Foreground(emerald),
		pauseBadge:  lipgloss.NewStyle().Bold(true).Foreground(amber),
		reconnBadge: lipgloss.NewStyle().Bold(true).Foreground(crimson),
		tabActive:   lipgloss.NewStyle().Bold(true).Foreground(onBrand).Background(steel).Padding(0, 1),
		tabInactive: lipgloss.NewStyle().Foreground(muted).Padding(0, 1),
		viewActive:  lipgloss.NewStyle().Bold(true).Foreground(onBrand).Background(paprika).Padding(0, 1),
		viewPill:    lipgloss.NewStyle().Foreground(fg).Background(pillBg).Padding(0, 1),
		viewCRDBadg: lipgloss.NewStyle().Bold(true).Foreground(cyan),
		subtle:      lipgloss.NewStyle().Foreground(muted),
		strong:      lipgloss.NewStyle().Bold(true).Foreground(fg),
		keyHint:     lipgloss.NewStyle().Bold(true).Foreground(steel),
		headerRule:  lipgloss.NewStyle().Foreground(border),
		pane:        lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).Padding(0, 1),
		paneFocused: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(paprika).Padding(0, 1),
		paneTitle:   lipgloss.NewStyle().Bold(true).Foreground(paprika),
		tableHeader: lipgloss.NewStyle().Bold(true).Foreground(muted).Underline(true),
		rowSelected: lipgloss.NewStyle().Bold(true).Background(selBg).Foreground(fg),
		modalBox:    lipgloss.NewStyle().Border(lipgloss.DoubleBorder()).BorderForeground(paprika).Padding(1, 2),
		toastOK:     lipgloss.NewStyle().Bold(true).Foreground(emerald),
		toastErr:    lipgloss.NewStyle().Bold(true).Foreground(crimson),

		sevCrit: lipgloss.NewStyle().Bold(true).Foreground(onBrand).Background(crimson),
		sevErr:  lipgloss.NewStyle().Bold(true).Foreground(crimson),
		sevWarn: lipgloss.NewStyle().Bold(true).Foreground(amber),
		sevInfo: lipgloss.NewStyle().Foreground(emerald),

		sigAnom: lipgloss.NewStyle().Bold(true).Foreground(paprika),
		sigK8s:  lipgloss.NewStyle().Foreground(steel),
		sigLog:  lipgloss.NewStyle().Foreground(fg),
		sigMet:  lipgloss.NewStyle().Foreground(cyan),
		sigTrc:  lipgloss.NewStyle().Foreground(violet),
		sigAlrt: lipgloss.NewStyle().Bold(true).Foreground(crimson),
		sigRoll: lipgloss.NewStyle().Foreground(amber),

		barOK:   lipgloss.NewStyle().Foreground(emerald),
		barWarn: lipgloss.NewStyle().Foreground(amber),
		barCrit: lipgloss.NewStyle().Foreground(crimson),
		barBg:   lipgloss.NewStyle().Foreground(border),
		spark:   lipgloss.NewStyle().Foreground(cyan),
	}
}

func (th *streamTUITheme) severityBadge(sev streamv1.StreamSeverity) string {
	switch sev {
	case streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL:
		return th.sevCrit.Render("CRIT")
	case streamv1.StreamSeverity_STREAM_SEVERITY_ERROR:
		return th.sevErr.Render("ERR ")
	case streamv1.StreamSeverity_STREAM_SEVERITY_WARNING:
		return th.sevWarn.Render("WARN")
	case streamv1.StreamSeverity_STREAM_SEVERITY_INFO:
		return th.sevInfo.Render("INFO")
	case streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED:
		return th.subtle.Render("----")
	default:
		return th.subtle.Render("----")
	}
}

func (th *streamTUITheme) signalBadge(sig streamv1.StreamSignalKind, enc streamv1.StreamWireEncoding) string {
	if sig == streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE &&
		(enc == streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_CRD_METADATA_PROTOBUF ||
			enc == streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_CRD_FULL_JSON) {
		return th.sigMet.Render("CRD ")
	}
	type badgeSpec struct {
		label string
		style lipgloss.Style
	}
	specs := map[streamv1.StreamSignalKind]badgeSpec{
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ANOMALY:      {"ANOM", th.sigAnom},
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_EVENT:    {"EVNT", th.sigK8s},
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE: {"K8S ", th.sigK8s},
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_LOG:          {"LOG ", th.sigLog},
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_METRIC:       {"METR", th.sigMet},
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_TRACE:        {"TRCE", th.sigTrc},
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ALERT:        {"ALRT", th.sigAlrt},
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ROLLOUT:      {"ROLL", th.sigRoll},
	}
	if sp, ok := specs[sig]; ok {
		return sp.style.Render(sp.label)
	}
	return th.subtle.Render("----")
}

func (th *streamTUITheme) renderBar(ratio float64, width int) string {
	if width <= 0 {
		return ""
	}
	clamped := max(0.0, min(1.0, ratio))
	filled := int(math.Round(clamped * float64(width)))
	empty := width - filled
	barStyle := th.barOK
	if clamped >= 0.85 {
		barStyle = th.barCrit
	} else if clamped >= 0.65 {
		barStyle = th.barWarn
	}
	return barStyle.Render(strings.Repeat("█", filled)) + th.barBg.Render(strings.Repeat("░", empty))
}

var sparkGlyphs = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

func (th *streamTUITheme) renderSparkline(samples []float64) string {
	if len(samples) == 0 {
		return th.subtle.Render("────────")
	}
	peak := 1.0
	for _, v := range samples {
		if v > peak {
			peak = v
		}
	}
	var b strings.Builder
	b.Grow(len(samples) * 3)
	for _, v := range samples {
		norm := max(0.0, min(1.0, v/peak))
		idx := int(math.Round(norm * float64(len(sparkGlyphs)-1)))
		b.WriteRune(sparkGlyphs[idx])
	}
	return th.spark.Render(b.String())
}

func tuiClipText(raw string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	clean := sanitizeTerminalDisplay(strings.ReplaceAll(raw, "\n", " "), maxWidth*4)
	if utf8.RuneCountInString(clean) <= maxWidth {
		return clean
	}
	if maxWidth == 1 {
		return "…"
	}
	runes := []rune(clean)
	return string(runes[:maxWidth-1]) + "…"
}

func tuiPadRight(raw string, width int) string {
	clipped := tuiClipText(raw, width)
	n := utf8.RuneCountInString(clipped)
	if n >= width {
		return clipped
	}
	return clipped + strings.Repeat(" ", width-n)
}

func formatTUIBytes(bytes int64) string {
	if bytes < 0 {
		return "0 B"
	}
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	return fmt.Sprintf("%.1f %s", float64(bytes)/float64(div), suffixes[exp])
}

func formatTUIAge(ms int64, now time.Time) string {
	if ms <= 0 {
		return "-"
	}
	d := max(0, now.Sub(time.UnixMilli(ms)))
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

type tuiTextInput struct {
	value       []rune
	cursor      int
	placeholder string
	charLimit   int
	width       int
	focused     bool
}

func newTUITextInput(placeholder string, width, charLimit int) tuiTextInput {
	return tuiTextInput{
		placeholder: placeholder,
		width:       width,
		charLimit:   charLimit,
	}
}

func (ti *tuiTextInput) Focus()        { ti.focused = true }
func (ti *tuiTextInput) Blur()         { ti.focused = false }
func (ti *tuiTextInput) Value() string { return string(ti.value) }

func (ti *tuiTextInput) SetValue(v string) {
	ti.value = []rune(v)
	if ti.charLimit > 0 && len(ti.value) > ti.charLimit {
		ti.value = ti.value[:ti.charLimit]
	}
	ti.cursor = len(ti.value)
}

func (ti *tuiTextInput) UpdateKey(msg tea.KeyMsg) {
	if ti.applyEditKey(msg.String()) {
		return
	}
	if msg.Type == tea.KeySpace {
		ti.insertRunes([]rune{' '})
		return
	}
	if msg.Type == tea.KeyRunes {
		ti.insertRunes(msg.Runes)
	}
}

func (ti *tuiTextInput) applyEditKey(key string) bool {
	switch key {
	case "backspace":
		ti.deleteAtCursor(false)
	case "delete":
		ti.deleteAtCursor(true)
	case "left":
		ti.cursor = max(0, ti.cursor-1)
	case "right":
		ti.cursor = min(len(ti.value), ti.cursor+1)
	case "home", "ctrl+a":
		ti.cursor = 0
	case "end", "ctrl+e":
		ti.cursor = len(ti.value)
	case "ctrl+u":
		ti.value = nil
		ti.cursor = 0
	default:
		return false
	}
	return true
}

func (ti *tuiTextInput) deleteAtCursor(forward bool) {
	if !forward {
		if ti.cursor > 0 {
			ti.value = append(ti.value[:ti.cursor-1], ti.value[ti.cursor:]...)
			ti.cursor--
		}
		return
	}
	if ti.cursor < len(ti.value) {
		ti.value = append(ti.value[:ti.cursor], ti.value[ti.cursor+1:]...)
	}
}

func (ti *tuiTextInput) insertRunes(runes []rune) {
	for _, r := range runes {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if ti.charLimit > 0 && len(ti.value) >= ti.charLimit {
			return
		}
		ti.value = append(ti.value, 0)
		copy(ti.value[ti.cursor+1:], ti.value[ti.cursor:])
		ti.value[ti.cursor] = r
		ti.cursor++
	}
}

func (ti *tuiTextInput) View(th *streamTUITheme) string {
	if len(ti.value) == 0 && !ti.focused {
		return th.subtle.Render(tuiClipText(ti.placeholder, ti.width))
	}
	if len(ti.value) == 0 {
		return th.strong.Render("▌") + th.subtle.Render(tuiClipText(ti.placeholder, max(4, ti.width-1)))
	}
	if !ti.focused {
		return th.strong.Render(tuiClipText(string(ti.value), ti.width))
	}
	before := string(ti.value[:ti.cursor])
	after := string(ti.value[ti.cursor:])
	return th.strong.Render(tuiClipText(before+"▌"+after, ti.width))
}
