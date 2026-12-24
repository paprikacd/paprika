package stream

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxExtractedLabels   = 18
	maxExtractedValueLen = 96
)

var (
	reHTTPMethodPath = regexp.MustCompile(`\b(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s+(/[A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=%-]{1,80})`)
	reHTTPStatusText = regexp.MustCompile(`(?i)\b(?:http(?:/\d(?:\.\d)?)?\s+|status[=:\s]+|code[=:\s]+|error\s+)([1-5]\d{2})\b`)
	reInlinePath     = regexp.MustCompile(`\bon\s+(/[A-Za-z0-9._~:/-]{2,72})`)
	reLatencyMs      = regexp.MustCompile(`(?i)(?:\(|\b(?:after|in|took|latency|duration)\s+)(\d+(?:\.\d+)?)\s*(ms|s)\b`)
	reUpstreamHost   = regexp.MustCompile(`\b([a-z0-9][a-z0-9.-]{2,48}:[1-9]\d{1,4})\b`)
	reSemverTag      = regexp.MustCompile(`\b(v\d+\.\d+\.\d+(?:-[A-Za-z0-9.-]+)?)\b`)
	reCanaryWeight   = regexp.MustCompile(`(?i)\bcanary\s+(\d{1,3}%)`)
	reLogfmtPair     = regexp.MustCompile(`(?:^|[\s(,;\[])([A-Za-z][A-Za-z0-9_.-]{1,31})=("(?:[^"\\]|\\.){1,96}"|[A-Za-z0-9_./:%+-]{1,72})`)
)

var knownK8sReasons = []string{
	"OOMKilled",
	"CrashLoopBackOff",
	"ImagePullBackOff",
	"ErrImagePull",
	"CreateContainerConfigError",
	"FailedScheduling",
	"NodeNotReady",
	"FailedMount",
	"DeadlineExceeded",
	"Evicted",
	"Unhealthy",
	"BackOff",
	"ProbeFailed",
}

// canonicalJSONFieldMap maps common structured logging keys (slog, zap, zerolog,
// pino, OTel, Envoy, Kubernetes) to normalized Paprika stream label keys.
var canonicalJSONFieldMap = map[string]string{
	"method":           "http.method",
	"http_method":      "http.method",
	"http.method":      "http.method",
	"req_method":       "http.method",
	"path":             "http.path",
	"route":            "http.path",
	"http_path":        "http.path",
	"http.path":        "http.path",
	"http.route":       "http.path",
	"http.target":      "http.path",
	"status":           "http.status",
	"status_code":      "http.status",
	"http_status":      "http.status",
	"http.status":      "http.status",
	"http.status_code": "http.status",
	"latency_ms":       "latency_ms",
	"duration_ms":      "latency_ms",
	"elapsed_ms":       "latency_ms",
	"response_time_ms": "latency_ms",
	"span_id":          "span_id",
	"spanId":           "span_id",
	"otel.span_id":     "span_id",
	"request_id":       "request_id",
	"requestId":        "request_id",
	"req_id":           "request_id",
	"correlation_id":   "request_id",
	"image":            "image",
	"revision":         "revision",
	"version":          "revision",
	"release":          "revision",
	"role":             "role",
	"track":            "role",
	"reason":           "reason",
	"error_code":       "reason",
	"err_code":         "reason",
	"exit_code":        "exit_code",
	"exitCode":         "exit_code",
	"db_pool":          "db_pool",
	"pool_active":      "pool_active",
	"max_conns":        "max_conns",
	"active":           "active_conns",
	"waiting":          "waiting_conns",
	"upstream":         "upstream",
	"host":             "host",
	"peer":             "upstream",
	"component":        "component",
	"logger":           "component",
	"subsystem":        "component",
	"phase":            "phase",
	"health":           "health",
	"weight":           "weight",
	"restarts":         "restarts",
	"dashboard_id":     "dashboard_id",
	"alert_rule_id":    "alert_rule_id",
	"alert_id":         "alert_id",
	"error":            "error",
	"err":              "error",
}

// ignoredJSONFields are redundant envelope fields already captured on the Record.
var ignoredJSONFields = map[string]struct{}{
	"ts": {}, "time": {}, "timestamp": {}, "@timestamp": {},
	"level": {}, "lvl": {}, "severity": {},
	"msg": {}, "message": {},
	"service": {}, "app": {}, "application": {}, "namespace": {}, "pod": {}, "container": {},
	"trace_id": {}, "traceId": {}, "otel.trace_id": {},
}

// enrichRecordMetadata intelligently extracts structured operational metadata
// from JSON logs, logfmt key=value pairs, semi-structured event text, and
// promoted Kubernetes/CRD Object maps without blowing memory or label budgets.
func enrichRecordMetadata(rec *Record) {
	if rec == nil {
		return
	}
	if rec.Object != nil {
		extractObjectMetadata(rec)
	}
	summary := strings.TrimSpace(rec.Summary)
	body := strings.TrimSpace(rec.Body)
	extractStructuredOrLogfmt(rec, summary, body)
	extractTextSignalsIntoRecord(rec, summary, body)
	extractImageTagFromLabels(rec)
	rec.metadataEnriched = true
}

func extractStructuredOrLogfmt(rec *Record, summary, body string) {
	if strings.HasPrefix(body, "{") && extractJSONPayloadIntoRecord(rec, body) {
		return
	}
	if strings.HasPrefix(summary, "{") && extractJSONPayloadIntoRecord(rec, summary) {
		return
	}
	extractLogfmtIntoRecord(rec, summary)
	if body != "" && body != summary {
		extractLogfmtIntoRecord(rec, body)
	}
}

func extractImageTagFromLabels(rec *Record) {
	if rec.Labels == nil {
		return
	}
	if tag := extractImageTag(rec.Labels["image"]); tag != "" {
		setExtractedLabel(rec, "image_tag", tag)
	}
}

func extractJSONPayloadIntoRecord(rec *Record, raw string) bool {
	if !strings.HasPrefix(raw, "{") || !strings.HasSuffix(raw, "}") {
		return false
	}
	var fields map[string]any
	if json.Unmarshal([]byte(raw), &fields) != nil || len(fields) == 0 {
		return false
	}
	if lvl := firstNonEmpty(stringField(fields, "level"), stringField(fields, "lvl"), stringField(fields, "severity")); lvl != "" {
		rec.Severity = max(rec.Severity, classifyLogSeverity(lvl))
	}
	if tid := firstNonEmpty(stringField(fields, "trace_id"), stringField(fields, "traceId"), nestedStringField(fields, "otel", "trace_id")); tid != "" && rec.TraceID == "" {
		rec.TraceID = tid
	}

	applyJSONFieldMap(rec, fields, "")
	normalizeSummaryFromJSON(rec, fields)
	return true
}

func applyJSONFieldMap(rec *Record, fields map[string]any, prefix string) {
	for rawKey, rawVal := range fields {
		if rawVal == nil {
			continue
		}
		fullKey := rawKey
		if prefix != "" {
			fullKey = prefix + "." + rawKey
		}
		if _, skip := ignoredJSONFields[fullKey]; skip {
			continue
		}
		if nested, ok := rawVal.(map[string]any); ok {
			if prefix == "" {
				applyJSONFieldMap(rec, nested, rawKey)
			}
			continue
		}
		applyJSONScalar(rec, fullKey, rawVal)
	}
}

func applyJSONScalar(rec *Record, fullKey string, rawVal any) {
	canonKey, known := canonicalJSONFieldMap[fullKey]
	if !known {
		applyUnknownJSONScalar(rec, fullKey, rawVal)
		return
	}
	if canonKey == "latency_ms" {
		applyLatencyScalar(rec, rawVal)
		return
	}
	if canonKey == "http.status" {
		applyHTTPStatusScalar(rec, rawVal)
		return
	}
	if s := formatScalarValue(rawVal); s != "" {
		setExtractedLabel(rec, canonKey, s)
	}
}

func applyUnknownJSONScalar(rec *Record, fullKey string, rawVal any) {
	if fullKey == "canary" {
		if b, ok := rawVal.(bool); ok && b {
			setExtractedLabel(rec, "role", "canary")
		}
		return
	}
	if isSafeExtraScalarKey(fullKey) {
		if s := formatScalarValue(rawVal); s != "" {
			setExtractedLabel(rec, fullKey, s)
		}
	}
}

func applyLatencyScalar(rec *Record, rawVal any) {
	if ms, ok := asPositiveFloat(rawVal); ok {
		if rec.SpanDurationMs <= 0 {
			rec.SpanDurationMs = ms
		}
		setExtractedLabel(rec, "latency_ms", formatLatencyLabel(ms))
	}
}

func applyHTTPStatusScalar(rec *Record, rawVal any) {
	if code, ok := asHTTPStatusCode(rawVal); ok {
		setExtractedLabel(rec, "http.status", strconv.Itoa(code))
		if code >= 500 {
			rec.Severity = max(rec.Severity, SeverityError)
		}
	}
}

func normalizeSummaryFromJSON(rec *Record, fields map[string]any) {
	msg := firstNonEmpty(
		stringField(fields, "msg"),
		stringField(fields, "message"),
		stringField(fields, "error"),
		stringField(fields, "err"),
	)
	if msg != "" && (rec.Summary == "" || strings.HasPrefix(strings.TrimSpace(rec.Summary), "{")) {
		rec.Summary = truncateText(msg, 180)
		return
	}
	if rec.Summary == "" || strings.HasPrefix(strings.TrimSpace(rec.Summary), "{") {
		if synthesized := synthesizeHTTPSummary(rec); synthesized != "" {
			rec.Summary = synthesized
		}
	}
}

func synthesizeHTTPSummary(rec *Record) string {
	if rec.Labels == nil {
		return ""
	}
	method := rec.Labels["http.method"]
	path := rec.Labels["http.path"]
	status := rec.Labels["http.status"]
	if method == "" && path == "" && status == "" {
		return ""
	}
	var b strings.Builder
	if method != "" {
		b.WriteString(method)
		b.WriteByte(' ')
	}
	if path != "" {
		b.WriteString(path)
	}
	if status != "" {
		if b.Len() > 0 {
			b.WriteString(" → ")
		}
		b.WriteString("HTTP ")
		b.WriteString(status)
	}
	if rec.SpanDurationMs > 0 {
		fmt.Fprintf(&b, " (%s)", formatLatencyLabel(rec.SpanDurationMs))
	}
	return b.String()
}

func extractLogfmtIntoRecord(rec *Record, text string) {
	if text == "" || strings.IndexByte(text, '=') < 0 {
		return
	}
	for _, m := range reLogfmtPair.FindAllStringSubmatch(text, 12) {
		if len(m) == 3 {
			applyLogfmtMatch(rec, m[1], strings.Trim(m[2], `"`))
		}
	}
}

func applyLogfmtMatch(rec *Record, key, val string) {
	if val == "" || strings.Contains(val, "://") {
		return
	}
	lowerKey := strings.ToLower(key)
	if lowerKey == "trace" || lowerKey == "trace_id" || lowerKey == "traceid" {
		if rec.TraceID == "" {
			rec.TraceID = val
		}
		return
	}
	if canon, ok := lookupCanonicalKey(key, lowerKey); ok {
		applyCanonicalLogfmt(rec, canon, val)
		return
	}
	if isSafeExtraScalarKey(lowerKey) {
		setExtractedLabel(rec, lowerKey, val)
	}
}

func lookupCanonicalKey(key, lowerKey string) (string, bool) {
	if canon, ok := canonicalJSONFieldMap[key]; ok {
		return canon, true
	}
	canon, ok := canonicalJSONFieldMap[lowerKey]
	return canon, ok
}

func applyCanonicalLogfmt(rec *Record, canon, val string) {
	if canon == "latency_ms" {
		if ms, ok := parseDurationMillis(val); ok {
			if rec.SpanDurationMs <= 0 {
				rec.SpanDurationMs = ms
			}
			setExtractedLabel(rec, "latency_ms", formatLatencyLabel(ms))
		}
		return
	}
	if canon == "http.status" {
		if code, err := strconv.Atoi(val); err == nil && code >= 100 && code <= 599 {
			setExtractedLabel(rec, "http.status", strconv.Itoa(code))
		}
		return
	}
	setExtractedLabel(rec, canon, val)
}

func extractTextSignalsIntoRecord(rec *Record, summary, body string) {
	combined := summary
	if body != "" && body != summary && !strings.HasPrefix(body, "{") {
		combined = summary + " " + body
	}
	if combined == "" {
		return
	}
	if rec.TraceID == "" && containsFoldASCII(combined, "trace") {
		if tid := extractTraceID(combined); tid != "" {
			rec.TraceID = tid
		}
	}
	extractHTTPFromText(rec, combined)
	extractLatencyFromText(rec, combined)
	extractOperationalTokensFromText(rec, combined)
}

func extractHTTPFromText(rec *Record, text string) {
	if strings.IndexByte(text, '/') >= 0 {
		extractHTTPPathFromText(rec, text)
	}
	if hasHTTPStatusCandidate(text) {
		if m := reHTTPStatusText.FindStringSubmatch(text); len(m) == 2 {
			setExtractedLabel(rec, "http.status", m[1])
		}
	}
}

func extractHTTPPathFromText(rec *Record, text string) {
	if hasHTTPMethodCandidate(text) {
		if m := reHTTPMethodPath.FindStringSubmatch(text); len(m) == 3 {
			setExtractedLabel(rec, "http.method", m[1])
			setExtractedLabel(rec, "http.path", m[2])
			return
		}
	}
	if strings.Contains(text, "on /") {
		if m := reInlinePath.FindStringSubmatch(text); len(m) == 2 {
			setExtractedLabel(rec, "http.path", m[1])
		}
	}
}

func extractLatencyFromText(rec *Record, text string) {
	if rec.SpanDurationMs > 0 {
		setExtractedLabel(rec, "latency_ms", formatLatencyLabel(rec.SpanDurationMs))
		return
	}
	if !hasLatencyCandidate(text) {
		return
	}
	m := reLatencyMs.FindStringSubmatch(text)
	if len(m) != 3 {
		return
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil || v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	if strings.EqualFold(m[2], "s") {
		v *= 1000
	}
	rec.SpanDurationMs = v
	setExtractedLabel(rec, "latency_ms", formatLatencyLabel(v))
}

func extractOperationalTokensFromText(rec *Record, text string) {
	if hasASCIIUpper(text) {
		for _, reason := range knownK8sReasons {
			if strings.Contains(text, reason) {
				setExtractedLabel(rec, "reason", reason)
				break
			}
		}
	}
	extractOperationalRegexTokens(rec, text)
	if containsFoldASCII(text, "canary") {
		setExtractedLabel(rec, "role", "canary")
	} else if containsFoldASCII(text, "stable") {
		setExtractedLabel(rec, "role", "stable")
	}
}

func extractOperationalRegexTokens(rec *Record, text string) {
	if hasColonPortCandidate(text) {
		if m := reUpstreamHost.FindStringSubmatch(text); len(m) == 2 && !strings.Contains(m[1], "00:") {
			setExtractedLabel(rec, "upstream", m[1])
		}
	}
	if hasSemverCandidate(text) {
		if m := reSemverTag.FindStringSubmatch(text); len(m) == 2 {
			setExtractedLabel(rec, "revision", m[1])
		}
	}
	if strings.IndexByte(text, '%') >= 0 {
		if m := reCanaryWeight.FindStringSubmatch(text); len(m) == 2 {
			setExtractedLabel(rec, "weight", m[1])
			setExtractedLabel(rec, "role", "canary")
		}
	}
}

func hasASCIIUpper(s string) bool {
	for i := range len(s) {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return true
		}
	}
	return false
}

func hasHTTPStatusCandidate(s string) bool {
	for i := 0; i+2 < len(s); i++ {
		if s[i] < '1' || s[i] > '5' || !isDigitByte(s[i+1]) || !isDigitByte(s[i+2]) {
			continue
		}
		if (i == 0 || !isWordByte(s[i-1])) && isWordBoundary(s, i+3) {
			return true
		}
	}
	return false
}

var httpMethodPrefixes = []string{"GET ", "POST ", "PUT ", "PATCH ", "DELETE ", "HEAD ", "OPTIONS "}

func hasHTTPMethodCandidate(s string) bool {
	for _, prefix := range httpMethodPrefixes {
		if strings.Contains(s, prefix) {
			return true
		}
	}
	return false
}

func hasLatencyCandidate(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isDigitByte(s[i]) {
			continue
		}
		j := skipNumberAndSpace(s, i)
		if hasLatencyUnitAt(s, j) {
			return true
		}
		i = j
	}
	return false
}

func skipNumberAndSpace(s string, i int) int {
	j := scanDigits(s, i, 0)
	if j < len(s) && s[j] == '.' {
		j = scanDigits(s, j+1, 0)
	}
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	return j
}

func hasLatencyUnitAt(s string, j int) bool {
	if j >= len(s) {
		return false
	}
	if s[j] == 's' || s[j] == 'S' {
		return isWordBoundary(s, j+1)
	}
	if (s[j] == 'm' || s[j] == 'M') && j+1 < len(s) && (s[j+1] == 's' || s[j+1] == 'S') {
		return isWordBoundary(s, j+2)
	}
	return false
}

func hasColonPortCandidate(s string) bool {
	for i := 3; i+1 < len(s); i++ {
		if s[i] != ':' || s[i+1] < '1' || s[i+1] > '9' {
			continue
		}
		// Skip wall-clock timestamps like 16:52:30 where a second colon sits 3 bytes away.
		if (i+3 < len(s) && s[i+3] == ':') || s[i-3] == ':' {
			continue
		}
		return true
	}
	return false
}

func hasSemverCandidate(s string) bool {
	for i := 0; i+4 < len(s); i++ {
		if s[i] == 'v' && s[i+1] >= '0' && s[i+1] <= '9' && strings.IndexByte(s[i+2:], '.') >= 0 {
			return true
		}
	}
	return false
}

func extractObjectMetadata(rec *Record) {
	obj := rec.Object
	if status, ok := obj["status"].(map[string]any); ok {
		if phase := stringField(status, "phase"); phase != "" {
			setExtractedLabel(rec, "phase", phase)
		}
		if w, okW := asPositiveFloat(status["currentStepWeight"]); okW {
			setExtractedLabel(rec, "weight", fmt.Sprintf("%.0f%%", w))
		}
		extractReplicaCounts(rec, obj, status)
		extractFailingCondition(rec, status)
	}
	if meta, ok := obj["metadata"].(map[string]any); ok {
		extractObjectAnnotations(rec, meta)
	}
}

func extractReplicaCounts(rec *Record, obj, status map[string]any) {
	ready, hasReady := asNonNegativeInt(status["readyReplicas"])
	if !hasReady {
		return
	}
	if spec, ok := obj["spec"].(map[string]any); ok {
		if desired, hasDesired := asNonNegativeInt(spec["replicas"]); hasDesired && desired > 0 {
			setExtractedLabel(rec, "replicas", fmt.Sprintf("%d/%d", ready, desired))
			return
		}
	}
	setExtractedLabel(rec, "ready_replicas", strconv.FormatInt(ready, 10))
}

func extractFailingCondition(rec *Record, status map[string]any) {
	conds, ok := status["conditions"].([]any)
	if !ok {
		return
	}
	for _, raw := range conds {
		cm, okMap := raw.(map[string]any)
		if !okMap {
			continue
		}
		if strings.EqualFold(stringField(cm, "status"), "False") {
			if reason := stringField(cm, "reason"); reason != "" {
				setExtractedLabel(rec, "reason", reason)
			}
			if ctype := stringField(cm, "type"); ctype != "" {
				setExtractedLabel(rec, "condition", ctype+"=False")
			}
			return
		}
	}
}

func extractObjectAnnotations(rec *Record, meta map[string]any) {
	switch ann := meta["annotations"].(type) {
	case map[string]string:
		if v := ann["owner"]; v != "" {
			setExtractedLabel(rec, "owner", v)
		}
		if v := ann["paprika.io/tier"]; v != "" {
			setExtractedLabel(rec, "tier", v)
		}
	case map[string]any:
		if v := stringField(ann, "owner"); v != "" {
			setExtractedLabel(rec, "owner", v)
		}
		if v := stringField(ann, "paprika.io/tier"); v != "" {
			setExtractedLabel(rec, "tier", v)
		}
	}
}

func setExtractedLabel(rec *Record, key, val string) {
	if key == "" || val == "" {
		return
	}
	if rec.Labels == nil {
		rec.Labels = make(map[string]string, 6)
	}
	if _, exists := rec.Labels[key]; exists {
		return
	}
	if len(rec.Labels) >= maxExtractedLabels {
		return
	}
	rec.Labels[key] = truncateText(strings.TrimSpace(val), maxExtractedValueLen)
}

func extractImageTag(image string) string {
	idx := strings.LastIndexByte(image, ':')
	if idx < 0 || idx+1 >= len(image) {
		return ""
	}
	tag := image[idx+1:]
	if strings.Contains(tag, "/") || strings.HasPrefix(tag, "sha256:") {
		return ""
	}
	return tag
}

func nestedStringField(m map[string]any, outer, inner string) string {
	sub, ok := m[outer].(map[string]any)
	if !ok {
		return ""
	}
	return stringField(sub, inner)
}

func formatScalarValue(v any) string {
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
	case int:
		return strconv.Itoa(val)
	case int64:
		return strconv.FormatInt(val, 10)
	default:
		return ""
	}
}

func asPositiveFloat(v any) (float64, bool) {
	switch val := v.(type) {
	case float64:
		return val, val > 0 && !math.IsNaN(val) && !math.IsInf(val, 0)
	case int:
		return float64(val), val > 0
	case int64:
		return float64(val), val > 0
	case string:
		return parseDurationMillis(val)
	default:
		return 0, false
	}
}

func asNonNegativeInt(v any) (int64, bool) {
	switch val := v.(type) {
	case int64:
		return val, val >= 0
	case int:
		return int64(val), val >= 0
	case float64:
		if val < 0 || math.IsNaN(val) || math.IsInf(val, 0) {
			return 0, false
		}
		return int64(val), true
	default:
		return 0, false
	}
}

func asHTTPStatusCode(v any) (int, bool) {
	code, ok := asExactInt(v)
	return code, ok && code >= 100 && code <= 599
}

func asExactInt(v any) (int, bool) {
	switch val := v.(type) {
	case float64:
		code := int(val)
		return code, val == float64(code)
	case int:
		return val, true
	case int64:
		return int(val), true
	case string:
		code, err := strconv.Atoi(strings.TrimSpace(val))
		return code, err == nil
	default:
		return 0, false
	}
}

func parseDurationMillis(raw string) (float64, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, false
	}
	if strings.HasSuffix(s, "ms") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "ms"), 64)
		return v, err == nil && v > 0
	}
	if strings.HasSuffix(s, "s") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "s"), 64)
		return v * 1000, err == nil && v > 0
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && v > 0
}

func formatLatencyLabel(ms float64) string {
	if ms >= 1000 {
		return fmt.Sprintf("%.2fs", ms/1000)
	}
	if ms == math.Trunc(ms) {
		return fmt.Sprintf("%.0fms", ms)
	}
	return fmt.Sprintf("%.1fms", ms)
}

func isSafeExtraScalarKey(key string) bool {
	if len(key) < 2 || len(key) > 28 {
		return false
	}
	if _, skip := reservedScalarKeys[key]; skip {
		return false
	}
	for i := 0; i < len(key); i++ {
		if !isASCIIKeyByte(key[i]) {
			return false
		}
	}
	return true
}

var reservedScalarKeys = map[string]struct{}{
	"http": {}, "https": {}, "true": {}, "false": {}, "null": {}, "nil": {}, "none": {},
}

func isASCIIKeyByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-'
}
