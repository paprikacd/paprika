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
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"

	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
)

type tuiMetaField struct {
	key   string
	label string
	value string
}

type tuiExtractedMeta struct {
	cleanSummary string
	fields       map[string]string
	httpFields   []tuiMetaField
	k8sFields    []tuiMetaField
	runFields    []tuiMetaField
	extraFields  []tuiMetaField
	bodyJSON     map[string]string
}

var tuiMetaAliases = map[string]string{
	"method":      "http.method",
	"http_method": "http.method",
	"path":        "http.path",
	"route":       "http.path",
	"status":      "http.status",
	"status_code": "http.status",
	"http_status": "http.status",
	"latency_ms":  "latency_ms",
	"duration_ms": "latency_ms",
	"span_id":     "span_id",
	"spanId":      "span_id",
	"request_id":  "request_id",
	"requestId":   "request_id",
	"trace_id":    "trace_id",
	"traceId":     "trace_id",
	"version":     "revision",
	"release":     "revision",
	"exitCode":    "exit_code",
	"err":         "error",
}

var tuiMetaGroupByKey = map[string]string{
	"http.method":   "http",
	"http.path":     "http",
	"http.status":   "http",
	"latency_ms":    "http",
	"upstream":      "http",
	"host":          "http",
	"trace_id":      "http",
	"span_id":       "http",
	"request_id":    "http",
	"phase":         "k8s",
	"health":        "k8s",
	"reason":        "k8s",
	"condition":     "k8s",
	"weight":        "k8s",
	"replicas":      "k8s",
	"restarts":      "k8s",
	"exit_code":     "k8s",
	"role":          "k8s",
	"revision":      "k8s",
	"image_tag":     "k8s",
	"owner":         "k8s",
	"tier":          "k8s",
	"db_pool":       "run",
	"pool_active":   "run",
	"max_conns":     "run",
	"active_conns":  "run",
	"waiting_conns": "run",
	"component":     "run",
	"error":         "run",
}

func extractTUIRecordMeta(rec *streamv1.StreamRecord) tuiExtractedMeta {
	out := tuiExtractedMeta{
		fields: make(map[string]string, len(rec.GetLabels())+4),
	}
	for k, v := range rec.GetLabels() {
		canon := canonicalTUIMetaKey(k)
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			out.fields[canon] = trimmed
		}
	}
	if rec.GetTraceId() != "" {
		out.fields["trace_id"] = rec.GetTraceId()
	}
	if rec.GetSpanDurationMs() > 0 && out.fields["latency_ms"] == "" {
		out.fields["latency_ms"] = formatTUILatency(rec.GetSpanDurationMs())
	}

	rawBody := strings.TrimSpace(rec.GetBody())
	rawSummary := strings.TrimSpace(rec.GetSummary())
	if parsed := parseFlatJSONStrings(rawBody); len(parsed) > 0 {
		out.bodyJSON = parsed
		mergeJSONIntoTUIFields(out.fields, parsed)
	} else if parsed := parseFlatJSONStrings(rawSummary); len(parsed) > 0 {
		out.bodyJSON = parsed
		mergeJSONIntoTUIFields(out.fields, parsed)
	}

	out.cleanSummary = resolveCleanTUISummary(rawSummary, rawBody, out.bodyJSON)
	categorizeTUIMetaFields(&out)
	return out
}

func canonicalTUIMetaKey(k string) string {
	if mapped, ok := tuiMetaAliases[k]; ok {
		return mapped
	}
	return k
}

func parseFlatJSONStrings(raw string) map[string]string {
	if !strings.HasPrefix(raw, "{") || !strings.HasSuffix(raw, "}") {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) != nil || len(obj) == 0 {
		return nil
	}
	out := make(map[string]string, len(obj))
	for k, v := range obj {
		if s := formatTUIScalar(v); s != "" {
			out[k] = s
		}
	}
	return out
}

func formatTUIScalar(v any) string {
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case bool:
		return strconv.FormatBool(val)
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) {
			return ""
		}
		if val == math.Trunc(val) {
			return strconv.FormatInt(int64(val), 10)
		}
		return strconv.FormatFloat(val, 'f', -1, 64)
	default:
		return ""
	}
}

func mergeJSONIntoTUIFields(dst, parsed map[string]string) {
	for k, v := range parsed {
		switch k {
		case "ts", "time", "timestamp", "level", "lvl", "msg", "message", "service", "pod", "namespace", "container":
			continue
		}
		canon := canonicalTUIMetaKey(k)
		if dst[canon] == "" {
			dst[canon] = v
		}
	}
}

func resolveCleanTUISummary(summary, body string, parsed map[string]string) string {
	if parsed != nil && (summary == "" || strings.HasPrefix(summary, "{")) {
		if msg := firstNonEmptyCLI(parsed["msg"], parsed["message"], parsed["error"], parsed["err"]); msg != "" {
			return msg
		}
	}
	if summary != "" {
		return summary
	}
	return body
}

func categorizeTUIMetaFields(meta *tuiExtractedMeta) {
	keys := make([]string, 0, len(meta.fields))
	for k := range meta.fields {
		if k == "pod" || k == "container" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		f := tuiMetaField{key: k, label: prettyTUIMetaLabel(k), value: meta.fields[k]}
		switch tuiMetaGroupByKey[k] {
		case "http":
			meta.httpFields = append(meta.httpFields, f)
		case "k8s":
			meta.k8sFields = append(meta.k8sFields, f)
		case "run":
			meta.runFields = append(meta.runFields, f)
		default:
			meta.extraFields = append(meta.extraFields, f)
		}
	}
}

var tuiMetaLabelNames = map[string]string{
	"http.method": "Method",
	"http.path":   "Path",
	"http.status": "HTTP",
	"latency_ms":  "Latency",
	"trace_id":    "Trace",
	"span_id":     "Span",
	"image_tag":   "ImageTag",
	"pool_active": "Pool",
	"db_pool":     "DBPool",
	"exit_code":   "ExitCode",
}

func prettyTUIMetaLabel(key string) string {
	if label, ok := tuiMetaLabelNames[key]; ok {
		return label
	}
	return strings.ReplaceAll(key, "_", " ")
}

func formatTUILatency(ms float64) string {
	if ms >= 1000 {
		return fmt.Sprintf("%.2fs", ms/1000)
	}
	if ms == math.Trunc(ms) {
		return fmt.Sprintf("%.0fms", ms)
	}
	return fmt.Sprintf("%.1fms", ms)
}

func (th *streamTUITheme) styleMetaValue(key, val string) lipgloss.Style {
	switch key {
	case "http.status":
		return th.styleHTTPStatusValue(val)
	case "latency_ms":
		return th.metricNum
	case "role":
		if strings.EqualFold(val, "canary") {
			return th.sigAnom
		}
		return th.paneSub
	case "revision", "image_tag":
		return th.crdKindStyle
	case "reason", "phase", "health", "db_pool", "error":
		return th.styleSemanticValue(val)
	default:
		return th.objStyle
	}
}

func (th *streamTUITheme) styleHTTPStatusValue(val string) lipgloss.Style {
	code, err := strconv.Atoi(val)
	if err != nil {
		return th.objStyle
	}
	if code >= 500 {
		return th.sevErr
	}
	if code >= 400 {
		return th.sevWarn
	}
	if code >= 200 && code < 300 {
		return th.liveBadge
	}
	return th.paneSub
}

func (th *streamTUITheme) styleSemanticValue(val string) lipgloss.Style {
	lower := strings.ToLower(val)
	if containsAnySubstring(lower, "oom", "crash", "fail", "degraded", "exhausted", "error", "unhealthy") {
		return th.sevErr
	}
	if containsAnySubstring(lower, "pause", "warn", "backoff", "pending", "retry") {
		return th.sevWarn
	}
	if containsAnySubstring(lower, "healthy", "ok", "ready", "synced") {
		return th.liveBadge
	}
	return th.objStyle
}

type tuiInlineChip struct {
	plain  string
	styled string
}

// buildInlineRowMetaChips builds compact colored tags appended to Stream rows
// when space permits (e.g. [503] [640ms] [v2.15.0-rc2] [OOMKilled]).
func (th *streamTUITheme) buildInlineRowMetaChips(meta *tuiExtractedMeta, maxPlainChars int) (rendered string, plainWidth int) {
	if maxPlainChars < 10 {
		return "", 0
	}
	return joinFittedMetaChips(th.collectInlineMetaChips(meta), maxPlainChars)
}

func (th *streamTUITheme) collectInlineMetaChips(meta *tuiExtractedMeta) []tuiInlineChip {
	chips := make([]tuiInlineChip, 0, 3)
	add := func(plain string, style *lipgloss.Style) {
		if plain != "" && len(chips) < 3 {
			chips = append(chips, tuiInlineChip{plain: plain, styled: style.Render(plain)})
		}
	}
	if st := meta.fields["http.status"]; st != "" {
		stStyle := th.styleMetaValue("http.status", st)
		add("["+st+"]", &stStyle)
	}
	if lat := meta.fields["latency_ms"]; lat != "" {
		add("["+lat+"]", &th.metricNum)
	}
	if label, style := th.statusOrReasonChip(meta); label != "" {
		add("["+tuiClipText(label, 16)+"]", &style)
	}
	if rev := firstNonEmptyCLI(meta.fields["revision"], meta.fields["image_tag"]); rev != "" {
		add("["+tuiClipText(rev, 14)+"]", &th.crdKindStyle)
	}
	return chips
}

func (th *streamTUITheme) statusOrReasonChip(meta *tuiExtractedMeta) (string, lipgloss.Style) {
	if reason := meta.fields["reason"]; reason != "" {
		return reason, th.styleMetaValue("reason", reason)
	}
	if phase := meta.fields["phase"]; phase != "" {
		label := phase
		if w := meta.fields["weight"]; w != "" {
			label += " " + w
		}
		return label, th.styleMetaValue("phase", phase)
	}
	return "", th.objStyle
}

func joinFittedMetaChips(chips []tuiInlineChip, maxPlainChars int) (rendered string, plainWidth int) {
	out := make([]string, 0, len(chips))
	used := 0
	for _, c := range chips {
		w := utf8.RuneCountInString(c.plain)
		extra := w
		if len(out) > 0 {
			extra++
		}
		if used+extra > maxPlainChars {
			break
		}
		out = append(out, c.styled)
		used += extra
	}
	return strings.Join(out, " "), used
}

func appendCategorizedInspectorSections(lines []string, th *streamTUITheme, meta *tuiExtractedMeta, innerW, maxLines int) []string {
	sections := []struct {
		title  string
		fields []tuiMetaField
	}{
		{"HTTP & TRACE", meta.httpFields},
		{"K8S & ROLLOUT", meta.k8sFields},
		{"RUNTIME & POOLS", meta.runFields},
		{"ATTRIBUTES", meta.extraFields},
	}
	for _, sec := range sections {
		if len(sec.fields) == 0 || len(lines) >= maxLines-3 {
			continue
		}
		lines = append(lines, th.paneSub.Render("▸ "+sec.title))
		for _, f := range sec.fields {
			if len(lines) >= maxLines-2 {
				break
			}
			val := f.value
			if f.key == "trace_id" && len(val) > 16 {
				val = val[:16] + "…"
			}
			st := th.styleMetaValue(f.key, f.value)
			lines = appendStyledKVLine(lines, th, f.label, val, &st, innerW)
		}
	}
	return lines
}

// formatTUIPodLogLine intelligently parses JSON structured container log lines
// into crisp, scannable, colorized terminal rows (unless rawJSON is enabled).
func (th *streamTUITheme) formatTUIPodLogLine(raw string, width int, rawJSON bool) string {
	if rawJSON {
		return th.colorizeLogLine(raw, width)
	}
	parsed := parseFlatJSONStrings(strings.TrimSpace(raw))
	if len(parsed) == 0 {
		return th.colorizeLogLine(raw, width)
	}
	ts := extractShortLogClock(firstNonEmptyCLI(parsed["ts"], parsed["time"], parsed["timestamp"]))
	lvl := strings.ToUpper(firstNonEmptyCLI(parsed["level"], parsed["lvl"], "INFO"))
	tagStr, tagLen := th.buildPodLogTags(parsed, width)

	msg := firstNonEmptyCLI(parsed["msg"], parsed["message"], parsed["error"], parsed["err"])
	used := len(ts) + 1 + 4 + 1 + tagLen + 1
	msgStyle := th.logMsgStyle(lvl)
	prefix := th.subtle.Render(ts) + " " + th.logLevelBadge(lvl)
	if tagStr != "" {
		prefix += " " + tagStr
	}
	return prefix + " " + msgStyle.Render(tuiClipText(msg, max(10, width-used)))
}

func (th *streamTUITheme) buildPodLogTags(parsed map[string]string, width int) (rendered string, plainWidth int) {
	tags := make([]string, 0, 5)
	addTag := func(plain string, st *lipgloss.Style) {
		if plain != "" {
			tags = append(tags, st.Render(plain))
			plainWidth += utf8.RuneCountInString(plain) + 1
		}
	}
	if status := firstNonEmptyCLI(parsed["status"], parsed["status_code"]); status != "" {
		st := th.styleMetaValue("http.status", status)
		addTag(status, &st)
	}
	addTag(parsed["method"], &th.paneSub)
	if path := parsed["path"]; path != "" {
		addTag(tuiClipText(path, 22), &th.crdKindStyle)
	}
	if lat := firstNonEmptyCLI(parsed["latency_ms"], parsed["duration_ms"]); lat != "" {
		addTag(lat+"ms", &th.metricNum)
	}
	if tid := firstNonEmptyCLI(parsed["trace_id"], parsed["traceId"]); tid != "" && width >= 72 {
		addTag("tr:"+tuiClipText(tid, 8), &th.subtle)
	}
	return strings.Join(tags, " "), plainWidth
}

func extractShortLogClock(ts string) string {
	if idx := strings.IndexByte(ts, 'T'); idx >= 0 && idx+9 <= len(ts) {
		return ts[idx+1 : idx+9]
	}
	if len(ts) >= 8 {
		return ts[:8]
	}
	return "--:--:--"
}

func (th *streamTUITheme) logLevelBadge(lvl string) string {
	switch {
	case strings.HasPrefix(lvl, "FAT"), strings.HasPrefix(lvl, "CRIT"):
		return th.sevCrit.Render("CRIT")
	case strings.HasPrefix(lvl, "ERR"):
		return th.sevErr.Render("ERR ")
	case strings.HasPrefix(lvl, "WARN"):
		return th.sevWarn.Render("WARN")
	default:
		return th.liveBadge.Render("INFO")
	}
}

func (th *streamTUITheme) logMsgStyle(lvl string) lipgloss.Style {
	switch {
	case strings.HasPrefix(lvl, "FAT"), strings.HasPrefix(lvl, "CRIT"):
		return th.sumCrit
	case strings.HasPrefix(lvl, "ERR"):
		return th.sumErr
	case strings.HasPrefix(lvl, "WARN"):
		return th.sumWarn
	default:
		return th.sumInfo
	}
}
