package stream

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

type jsonValKind uint8

const (
	jsonValString jsonValKind = iota + 1
	jsonValNumber
	jsonValBool
)

type scannedJSONField struct {
	prefix  string
	key     string
	val     string
	kind    jsonValKind
	boolVal bool
}

const (
	maxScannedJSONFields = 64
	maxJSONSkipDepth     = 32
)

// scanJSONLogObject parses a JSON log object in a single zero-reflection pass
// without allocating a map[string]any or copying the input string to []byte.
// Returns true if raw is a valid non-empty JSON object and populates rec.
// On malformed JSON, rec is left untouched and false is returned.
func scanJSONLogObject(raw string, rec *Record, isPrimaryLog bool) bool {
	trimmed := trimASCIISpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return false
	}

	p := jsonObjectScanner{s: trimmed}
	totalPairs, ok := p.parseObject("")
	if !ok || totalPairs == 0 {
		return false
	}
	p.skipWS()
	if p.i != len(p.s) {
		return false
	}

	applyScannedJSONFields(rec, p.buf[:p.n], p.extra, isPrimaryLog)
	return true
}

type jsonObjectScanner struct {
	s     string
	i     int
	buf   [24]scannedJSONField
	n     int
	extra []scannedJSONField
}

func (p *jsonObjectScanner) addField(f scannedJSONField) {
	if p.n < len(p.buf) {
		p.buf[p.n] = f
		p.n++
		return
	}
	if p.n+len(p.extra) < maxScannedJSONFields {
		p.extra = append(p.extra, f)
	}
}

func (p *jsonObjectScanner) skipWS() {
	for p.i < len(p.s) && isASCIISpace(p.s[p.i]) {
		p.i++
	}
}

func (p *jsonObjectScanner) consumeByte(ch byte) bool {
	if p.i < len(p.s) && p.s[p.i] == ch {
		p.i++
		return true
	}
	return false
}

func (p *jsonObjectScanner) consumeLiteral(lit string) bool {
	if strings.HasPrefix(p.s[p.i:], lit) {
		p.i += len(lit)
		return true
	}
	return false
}

// consumeContainerStep advances past either the closing delimiter (done=true)
// or a separating comma (done=false) inside a JSON object or array.
func (p *jsonObjectScanner) consumeContainerStep(closeByte byte) (done, ok bool) {
	p.skipWS()
	if p.consumeByte(closeByte) {
		return true, true
	}
	if !p.consumeByte(',') {
		return false, false
	}
	p.skipWS()
	return false, true
}

func (p *jsonObjectScanner) parseObject(prefix string) (int, bool) {
	p.skipWS()
	if !p.consumeByte('{') {
		return 0, false
	}
	p.skipWS()
	if p.consumeByte('}') {
		return 0, true
	}

	pairs := 0
	for {
		if !p.parseObjectPair(prefix) {
			return 0, false
		}
		pairs++
		done, ok := p.consumeContainerStep('}')
		if !ok {
			return 0, false
		}
		if done {
			return pairs, true
		}
	}
}

func (p *jsonObjectScanner) parseObjectPair(prefix string) bool {
	key, ok := p.parseString()
	if !ok {
		return false
	}
	p.skipWS()
	if !p.consumeByte(':') {
		return false
	}
	p.skipWS()
	return p.parseValue(prefix, key)
}

func (p *jsonObjectScanner) parseValue(prefix, key string) bool {
	if p.i >= len(p.s) {
		return false
	}
	switch p.s[p.i] {
	case '"':
		return p.parseStringField(prefix, key)
	case '{':
		return p.parseNestedObject(prefix, key)
	case '[':
		return p.skipValue(0)
	case 't', 'f', 'n':
		return p.parseLiteralField(prefix, key)
	default:
		return p.parseNumberField(prefix, key)
	}
}

func (p *jsonObjectScanner) parseStringField(prefix, key string) bool {
	val, ok := p.parseString()
	if !ok {
		return false
	}
	p.addField(scannedJSONField{prefix: prefix, key: key, val: val, kind: jsonValString})
	return true
}

func (p *jsonObjectScanner) parseNestedObject(prefix, key string) bool {
	if prefix == "" {
		_, ok := p.parseObject(key)
		return ok
	}
	return p.skipValue(0)
}

func (p *jsonObjectScanner) parseLiteralField(prefix, key string) bool {
	if p.consumeLiteral("true") {
		p.addField(scannedJSONField{prefix: prefix, key: key, kind: jsonValBool, boolVal: true})
		return true
	}
	if p.consumeLiteral("false") {
		p.addField(scannedJSONField{prefix: prefix, key: key, kind: jsonValBool, boolVal: false})
		return true
	}
	return p.consumeLiteral("null")
}

func (p *jsonObjectScanner) parseNumberField(prefix, key string) bool {
	num, ok := p.parseNumber()
	if !ok {
		return false
	}
	p.addField(scannedJSONField{prefix: prefix, key: key, val: num, kind: jsonValNumber})
	return true
}

func (p *jsonObjectScanner) parseString() (string, bool) {
	if !p.consumeByte('"') {
		return "", false
	}
	start := p.i - 1
	hasEscape := false
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == '"' {
			end := p.i
			p.i++
			return finishJSONString(p.s, start, end, hasEscape)
		}
		if c == '\\' {
			hasEscape = true
			p.i += 2
			if p.i > len(p.s) {
				return "", false
			}
			continue
		}
		if c < 0x20 {
			return "", false
		}
		p.i++
	}
	return "", false
}

func finishJSONString(s string, start, end int, hasEscape bool) (string, bool) {
	if !hasEscape {
		return s[start+1 : end], true
	}
	var unescaped string
	if err := json.Unmarshal([]byte(s[start:end+1]), &unescaped); err != nil {
		return "", false
	}
	return unescaped, true
}

func (p *jsonObjectScanner) parseNumber() (string, bool) {
	start := p.i
	p.consumeByte('-')
	if !p.skipNumberIntPart() {
		return "", false
	}
	if !p.skipOptionalFraction() || !p.skipOptionalExponent() {
		return "", false
	}
	return p.s[start:p.i], true
}

func (p *jsonObjectScanner) skipNumberIntPart() bool {
	if p.i >= len(p.s) {
		return false
	}
	if p.consumeByte('0') {
		return true
	}
	if p.s[p.i] < '1' || p.s[p.i] > '9' {
		return false
	}
	p.skipDigits()
	return true
}

func (p *jsonObjectScanner) skipOptionalFraction() bool {
	if !p.consumeByte('.') {
		return true
	}
	return p.skipDigits() > 0
}

func (p *jsonObjectScanner) skipOptionalExponent() bool {
	if p.i >= len(p.s) || (p.s[p.i] != 'e' && p.s[p.i] != 'E') {
		return true
	}
	p.i++
	if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
		p.i++
	}
	return p.skipDigits() > 0
}

func (p *jsonObjectScanner) skipDigits() int {
	start := p.i
	for p.i < len(p.s) && isDigitByte(p.s[p.i]) {
		p.i++
	}
	return p.i - start
}

func (p *jsonObjectScanner) skipValue(depth int) bool {
	if depth > maxJSONSkipDepth {
		return false
	}
	p.skipWS()
	if p.i >= len(p.s) {
		return false
	}
	switch p.s[p.i] {
	case '"':
		_, ok := p.parseString()
		return ok
	case '{':
		return p.skipObject(depth + 1)
	case '[':
		return p.skipArray(depth + 1)
	case 't', 'f', 'n':
		return p.consumeLiteral("true") || p.consumeLiteral("false") || p.consumeLiteral("null")
	default:
		_, ok := p.parseNumber()
		return ok
	}
}

func (p *jsonObjectScanner) skipObject(depth int) bool {
	p.i++ // '{'
	p.skipWS()
	if p.consumeByte('}') {
		return true
	}
	for {
		if !p.skipObjectPair(depth) {
			return false
		}
		done, ok := p.consumeContainerStep('}')
		if !ok {
			return false
		}
		if done {
			return true
		}
	}
}

func (p *jsonObjectScanner) skipObjectPair(depth int) bool {
	if _, ok := p.parseString(); !ok {
		return false
	}
	p.skipWS()
	if !p.consumeByte(':') {
		return false
	}
	return p.skipValue(depth)
}

func (p *jsonObjectScanner) skipArray(depth int) bool {
	p.i++ // '['
	p.skipWS()
	if p.consumeByte(']') {
		return true
	}
	for {
		if !p.skipValue(depth) {
			return false
		}
		done, ok := p.consumeContainerStep(']')
		if !ok {
			return false
		}
		if done {
			return true
		}
	}
}

type jsonEnvelopeFields struct {
	level, lvl, severity    string
	msg, message, errA, err string
	traceA, traceB, otelTID string
}

func (e *jsonEnvelopeFields) capture(f scannedJSONField) {
	if f.kind != jsonValString || f.val == "" {
		return
	}
	if f.prefix != "" {
		if f.prefix == "otel" && f.key == "trace_id" {
			e.otelTID = f.val
		}
		return
	}
	e.captureTopLevel(f.key, f.val)
}

func (e *jsonEnvelopeFields) captureTopLevel(key, val string) {
	switch key {
	case "level":
		e.level = val
	case "lvl":
		e.lvl = val
	case "severity":
		e.severity = val
	case "msg":
		e.msg = val
	case "message":
		e.message = val
	case "error":
		e.errA = val
	case "err":
		e.err = val
	case "trace_id":
		e.traceA = val
	case "traceId":
		e.traceB = val
	}
}

func applyScannedJSONFields(rec *Record, head, extra []scannedJSONField, isPrimaryLog bool) {
	var env jsonEnvelopeFields
	for i := range head {
		env.capture(head[i])
		applyScannedJSONField(rec, head[i])
	}
	for i := range extra {
		env.capture(extra[i])
		applyScannedJSONField(rec, extra[i])
	}

	if lvl := firstNonEmpty(env.level, env.lvl, env.severity); lvl != "" {
		rec.Severity = max(rec.Severity, classifyLogSeverity(lvl))
	}
	if rec.TraceID == "" {
		if tid := firstNonEmpty(env.traceA, env.traceB, env.otelTID); tid != "" {
			rec.TraceID = tid
		}
	}
	applyScannedSummary(rec, &env, isPrimaryLog)
}

func applyScannedSummary(rec *Record, env *jsonEnvelopeFields, isPrimaryLog bool) {
	if isPrimaryLog {
		if jMsg := firstNonEmpty(env.msg, env.message); jMsg != "" {
			rec.Summary = truncateText(jMsg, 180)
		}
	}
	if !summaryNeedsJSONNormalization(rec.Summary) {
		return
	}
	if msg := firstNonEmpty(env.msg, env.message, env.errA, env.err); msg != "" {
		rec.Summary = truncateText(msg, 180)
		return
	}
	if synthesized := synthesizeHTTPSummary(rec); synthesized != "" {
		rec.Summary = synthesized
	}
}

func summaryNeedsJSONNormalization(summary string) bool {
	return summary == "" || strings.HasPrefix(trimASCIISpace(summary), "{")
}

func applyScannedJSONField(rec *Record, f scannedJSONField) {
	fullKey, ok := resolveScannedKey(f)
	if !ok {
		return
	}
	if canonKey, known := canonicalJSONFieldMap[fullKey]; known {
		applyCanonicalScannedField(rec, canonKey, f)
		return
	}
	applyUnknownScannedField(rec, fullKey, f)
}

func resolveScannedKey(f scannedJSONField) (string, bool) {
	fullKey := f.key
	if f.prefix != "" {
		if f.prefix == "otel" && f.key == "trace_id" {
			return "", false
		}
		fullKey = f.prefix + "." + f.key
	}
	if _, skip := ignoredJSONFields[fullKey]; skip {
		return "", false
	}
	return fullKey, true
}

func applyCanonicalScannedField(rec *Record, canonKey string, f scannedJSONField) {
	switch canonKey {
	case "latency_ms":
		if ms, ok := scannedPositiveFloat(f); ok {
			if rec.SpanDurationMs <= 0 {
				rec.SpanDurationMs = ms
			}
			setExtractedLabel(rec, "latency_ms", formatLatencyLabel(ms))
		}
	case "http.status":
		if code, ok := scannedHTTPStatusCode(f); ok {
			setExtractedLabel(rec, "http.status", strconv.Itoa(code))
			if code >= 500 {
				rec.Severity = max(rec.Severity, SeverityError)
			}
		}
	default:
		if s := formatScannedScalar(f); s != "" {
			setExtractedLabel(rec, canonKey, s)
		}
	}
}

func applyUnknownScannedField(rec *Record, fullKey string, f scannedJSONField) {
	if fullKey == "canary" {
		if f.kind == jsonValBool && f.boolVal {
			setExtractedLabel(rec, "role", "canary")
		}
		return
	}
	if isSafeExtraScalarKey(fullKey) {
		if s := formatScannedScalar(f); s != "" {
			setExtractedLabel(rec, fullKey, s)
		}
	}
}

func formatScannedScalar(f scannedJSONField) string {
	switch f.kind {
	case jsonValString:
		return strings.TrimSpace(f.val)
	case jsonValBool:
		return strconv.FormatBool(f.boolVal)
	case jsonValNumber:
		return formatJSONNumber(f.val)
	default:
		return ""
	}
}

func formatJSONNumber(raw string) string {
	if !strings.ContainsAny(raw, ".eE") {
		return raw
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	if v == math.Trunc(v) {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func scannedPositiveFloat(f scannedJSONField) (float64, bool) {
	switch f.kind {
	case jsonValNumber:
		v, err := strconv.ParseFloat(f.val, 64)
		return v, err == nil && v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0)
	case jsonValString:
		return parseDurationMillis(f.val)
	case jsonValBool:
		return 0, false
	default:
		return 0, false
	}
}

func scannedHTTPStatusCode(f scannedJSONField) (int, bool) {
	switch f.kind {
	case jsonValNumber:
		return parseHTTPStatusNumber(f.val)
	case jsonValString:
		code, err := strconv.Atoi(strings.TrimSpace(f.val))
		return code, err == nil && code >= 100 && code <= 599
	case jsonValBool:
		return 0, false
	default:
		return 0, false
	}
}

func parseHTTPStatusNumber(raw string) (int, bool) {
	if !strings.ContainsAny(raw, ".eE") {
		code, err := strconv.Atoi(raw)
		return code, err == nil && code >= 100 && code <= 599
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false
	}
	code := int(v)
	return code, v == float64(code) && code >= 100 && code <= 599
}

func isASCIISpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func trimASCIISpace(s string) string {
	start := 0
	for start < len(s) && isASCIISpace(s[start]) {
		start++
	}
	end := len(s)
	for end > start && isASCIISpace(s[end-1]) {
		end--
	}
	return s[start:end]
}

// asciiLowerStack lowercases an ASCII string into dst in one pass without heap
// allocations. Returns (lowered, true) when s is pure ASCII and fits in dst.
func asciiLowerStack(s string, dst []byte) ([]byte, bool) {
	if len(s) > len(dst) {
		return nil, false
	}
	out := dst[:len(s)]
	for i := range len(s) {
		c := s[i]
		if c >= 0x80 {
			return nil, false
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return out, true
}

// bytesContainsAnyFoldASCII checks whether s contains any pre-lowercased token
// using a single stack-buffered ASCII lowercase pass and SIMD bytes.Contains.
func bytesContainsAnyFoldASCII(s string, lowerTokens [][]byte) bool {
	if s == "" || len(lowerTokens) == 0 {
		return false
	}
	var stack [512]byte
	if lower, ok := asciiLowerStack(s, stack[:]); ok {
		for _, tok := range lowerTokens {
			if bytes.Contains(lower, tok) {
				return true
			}
		}
		return false
	}
	lowerStr := strings.ToLower(s)
	for _, tok := range lowerTokens {
		if strings.Contains(lowerStr, string(tok)) {
			return true
		}
	}
	return false
}
