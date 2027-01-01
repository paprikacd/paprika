package insights

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/benebsworth/paprika/internal/dataframe"
)

const (
	maxResponseBytes = 8 << 20
	maxSeries        = 100
	maxPoints        = 5000
	maxTotalPoints   = 100000
	maxTraces        = 100
)

var validID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$`)
var validHeaderName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")
var validTempoTraceID = regexp.MustCompile(`^[a-fA-F0-9]{32}$`)
var validTempoSearchTraceID = regexp.MustCompile(`^[a-fA-F0-9]{1,32}$`)

var errUpstream = errors.New("provider query failed; check the query and provider configuration")

// Status is retained only for safe internal retry decisions; Error never
// exposes a provider response, URL, or status detail to a caller.
type providerHTTPError struct {
	status    int
	errorType string // a bounded Prometheus errorType, or empty; never provider text
}

func (e *providerHTTPError) Error() string { return errUpstream.Error() }
func (e *providerHTTPError) Unwrap() error { return errUpstream }

type providerClient struct {
	public        Provider
	remote        *observeProvider
	baseURL       *url.URL
	headers       http.Header
	client        *http.Client
	metadataMu    sync.Mutex
	metadataCache map[string]metadataCacheEntry
}

// defaultPrometheusMinStepSeconds is the finest metrics step Insights asks a
// Prometheus provider for when its configuration names none. It is a common
// scrape interval; a finer step only returns the same sample several times.
const defaultPrometheusMinStepSeconds = 15

// providerMinStepSeconds is the lowest metrics step Insights sends to a provider:
// the configured minimum when there is one, otherwise the type's default. Only
// Prometheus takes a step from the query today, so other types have none.
func providerMinStepSeconds(providerType string, configured float64) float64 {
	switch {
	case configured > 0:
		return configured
	case providerType == "prometheus":
		return defaultPrometheusMinStepSeconds
	default:
		return 0
	}
}

func newProvider(config *ProviderConfig) (*providerClient, error) {
	if err := validateProviderConfigBounds(config); err != nil {
		return nil, err
	}
	capability := "metrics"
	switch config.Type {
	case "prometheus":
	case "tempo":
		capability = "traces"
	default:
		return nil, fmt.Errorf("provider %s has unsupported type", config.ID)
	}
	u, err := url.Parse(config.URL)
	if err != nil || !validProviderBaseURL(u) {
		return nil, fmt.Errorf("provider %s requires an HTTP(S) URL without credentials, query, or fragment", config.ID)
	}
	headers, err := providerHeaders(config)
	if err != nil {
		return nil, err
	}
	transport, err := providerTransport()
	if err != nil {
		return nil, err
	}
	transport.MaxIdleConnsPerHost = 8
	transport.ResponseHeaderTimeout = 15 * time.Second
	return &providerClient{
		public: Provider{ID: config.ID, Name: config.Name, Type: config.Type, Capabilities: []string{capability},
			MinStepSeconds: providerMinStepSeconds(config.Type, config.MinStepSeconds)},
		baseURL: u, headers: headers,
		metadataCache: make(map[string]metadataCacheEntry),
		client: &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			// Provider credentials must never follow an upstream redirect.
			return http.ErrUseLastResponse
		}},
	}, nil
}

func validateQuery(q *Query) error {
	if !validID.MatchString(q.ProviderID) {
		return errors.New("providerId must be a valid provider id")
	}
	if q.Kind != "metrics" && q.Kind != "traces" && q.Kind != "records" {
		return errors.New("query kind must be metrics, traces or records")
	}
	if q.TraceID != "" && (q.Kind != "traces" || !validTempoTraceID.MatchString(q.TraceID)) {
		return errors.New("traceId requires a 32-character hexadecimal trace ID and traces kind")
	}
	if strings.TrimSpace(q.Query) == "" || len(q.Query) > 16384 {
		return errors.New("query must contain between 1 and 16384 bytes")
	}
	return validateQueryRange(q)
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func (p *providerClient) query(ctx context.Context, q *Query) (QueryResult, error) {
	return p.queryMeasured(ctx, q, nil)
}

func (p *providerClient) queryMeasured(ctx context.Context, q *Query, measurement *queryMeasurement) (QueryResult, error) {
	if !p.public.supports(q.Kind) {
		return QueryResult{}, errors.New("provider does not support this query kind")
	}
	if q.TraceID != "" && p.public.Type != "tempo" {
		return QueryResult{}, errors.New("trace detail is not available for this provider type")
	}
	q = p.raiseToMinimumStep(q, measurement)
	if p.remote != nil {
		return p.queryRemote(ctx, q, measurement)
	}
	return p.queryLocal(ctx, q, measurement)
}

// raiseToMinimumStep returns the query to dispatch. A metrics step finer than
// the provider's minimum is raised to it, so the provider never receives a finer
// step than it can serve. A raised step is recorded on the measurement, which
// the receipt reports as the effective step. The caller's query is not changed.
func (p *providerClient) raiseToMinimumStep(q *Query, measurement *queryMeasurement) *Query {
	minStep := p.public.MinStepSeconds
	if q.Kind != "metrics" || minStep <= 0 || q.Step >= minStep {
		return q
	}
	raised := *q
	raised.Step = minStep
	measurement.raiseStep(minStep)
	return &raised
}

func (p *providerClient) queryRemote(ctx context.Context, q *Query, measurement *queryMeasurement) (QueryResult, error) {
	body, err := p.remote.query(ctx, q, measurement)
	if err != nil {
		return QueryResult{}, err
	}
	measurement.normalize()
	if q.TraceID != "" {
		return decodeTempoDetail(body, q.TraceID)
	}
	return decodeObserveQuery(q.Kind, body)
}

func providerQueryParameters(q *Query) (string, url.Values) {
	params := url.Values{"start": {strconv.FormatFloat(q.Start, 'f', -1, 64)}, "end": {strconv.FormatFloat(q.End, 'f', -1, 64)}}
	path := "/api/v1/query_range"
	if q.Kind == "metrics" {
		params.Set("query", q.Query)
		params.Set("step", strconv.FormatFloat(q.Step, 'f', -1, 64))
		params.Set("timeout", "15s")
		// Ask for one more than the bounded result, as Tempo does, so an
		// over-limit response is detected rather than silently capped.
		params.Set("limit", strconv.Itoa(maxSeries+1))
	} else {
		if q.TraceID != "" {
			path = "/api/traces/" + q.TraceID
			// Fetch the complete trace: Tempo's optional start/end narrow the
			// lookup and can omit spans outside the dashboard search window.
			params = url.Values{}
		} else {
			path = "/api/search"
			params.Set("q", q.Query)
			// Ask for one more than the bounded result to detect omissions.
			params.Set("limit", strconv.Itoa(maxTraces+1))
			// Tempo accepts integer Unix seconds.
			params.Set("start", strconv.FormatInt(int64(q.Start), 10))
			params.Set("end", strconv.FormatInt(int64(q.End), 10))
		}
	}
	return path, params
}

func (p *providerClient) queryLocal(ctx context.Context, q *Query, measurement *queryMeasurement) (QueryResult, error) {
	path, params := providerQueryParameters(q)
	var (
		body []byte
		err  error
	)
	if q.Kind == "metrics" {
		body, err = p.fetchPrometheusWithLimitFallback(ctx, path, params, maxResponseBytes, measurement)
	} else {
		body, err = p.fetchMeasured(ctx, path, params, maxResponseBytes, measurement)
	}
	fallback := retryTempoSearchLimit(ctx, q, err)
	if fallback {
		// Some Tempo installations reject a search limit above their own cap.
		// Retry at our normal bound. A full fallback page is potentially partial.
		params.Set("limit", strconv.Itoa(maxTraces))
		body, err = p.fetchMeasured(ctx, path, params, maxResponseBytes, measurement)
	}
	if err != nil {
		return QueryResult{}, err
	}
	measurement.normalize()
	if q.Kind == "metrics" {
		// The direct request asked for maxSeries+1 (see providerQueryParameters).
		return decodePrometheus(body, maxSeries+1)
	}
	if q.TraceID != "" {
		return decodeTempoDetail(body, q.TraceID)
	}
	// The direct search asked for maxTraces+1; the fallback asked for maxTraces.
	requested := maxTraces + 1
	if fallback {
		requested = maxTraces
	}
	result, err := decodeTempo(body, requested)
	if fallback && len(result.Traces) == maxTraces {
		result.Truncated = true
		result.Truncation = &QueryTruncation{Reason: truncationRowLimit, Limit: maxTraces, Unit: "traces"}
	}
	return result, err
}

func retryTempoSearchLimit(ctx context.Context, q *Query, err error) bool {
	var httpErr *providerHTTPError
	return errors.As(err, &httpErr) && httpErr.status == http.StatusBadRequest && q.Kind == "traces" && q.TraceID == "" && ctx.Err() == nil
}

// fetchPrometheusWithLimitFallback sends a Prometheus HTTP API request and
// retries once without Prometheus v3's optional limit parameter when a
// compatible backend (such as Google Managed Prometheus) rejects it with
// HTTP 400 Bad Request. Callers still enforce their own size and item bounds.
func (p *providerClient) fetchPrometheusWithLimitFallback(ctx context.Context, path string, params url.Values, limit int64, measurement *queryMeasurement) ([]byte, error) {
	body, err := p.fetchMeasured(ctx, path, params, limit, measurement)
	if err != nil && p.public.Type == "prometheus" && retryPrometheusWithoutLimit(ctx, err, params) {
		fallback := maps.Clone(params)
		fallback.Del("limit")
		body, err = p.fetchMeasured(ctx, path, fallback, limit, measurement)
	}
	return body, err
}

func retryPrometheusWithoutLimit(ctx context.Context, err error, params url.Values) bool {
	var httpErr *providerHTTPError
	return errors.As(err, &httpErr) && httpErr.status == http.StatusBadRequest && params.Has("limit") && ctx.Err() == nil
}

func decodeObserveQuery(kind string, body []byte) (QueryResult, error) {
	switch kind {
	case "metrics":
		// The shared path asks the gateway for maxSeries.
		return decodePrometheus(body, maxSeries)
	case "records":
		frame, err := dataframe.Decode(body)
		if err != nil {
			return QueryResult{}, errUpstream
		}
		result := QueryResult{Records: frame, Truncated: frame.Truncated}
		if frame.Truncated {
			result.Truncation = recordsTruncation(len(frame.Rows))
		}
		return result, nil
	default:
		// The shared path asks the gateway for maxTraces.
		return decodeTempo(body, maxTraces)
	}
}

// recordsTruncation names a truncated records frame. Only a full dataframe.MaxRows
// page is a known row limit. A records connector also caps at its own query
// limit (100 by default), and a source can truncate a frame by downsampling it or
// cutting a cell, so a shorter truncated frame has no known reason. It returns
// nil, which the UI shows with the general "may be incomplete" notice. Naming it
// partial would claim a source fault for an ordinary row cap.
func recordsTruncation(rows int) *QueryTruncation {
	if rows >= dataframe.MaxRows {
		return &QueryTruncation{Reason: truncationRowLimit, Limit: dataframe.MaxRows, Unit: "rows"}
	}
	return nil
}

func (p *providerClient) fetch(ctx context.Context, path string, params url.Values, limit int64) ([]byte, error) {
	return p.fetchMeasured(ctx, path, params, limit, nil)
}

func (p *providerClient) fetchMeasured(ctx context.Context, path string, params url.Values, limit int64, measurement *queryMeasurement) ([]byte, error) {
	if p.remote != nil {
		return p.remote.metadata(ctx, path, params, limit)
	}
	u := *p.baseURL
	u.Path = strings.TrimSuffix(u.Path, "/") + path
	u.RawPath = ""
	u.RawQuery = params.Encode()
	// #nosec G704 -- Provider origins are validated operator configuration; path is internal and redirects are disabled.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return nil, errUpstream
	}
	req.Header = p.headers.Clone()
	req.Header.Set("Accept", "application/json")
	// A request whose context is already done never dispatches, so it is not
	// measured as a provider call. Callers that need the context's cause read it
	// from ctx, so the error stays the shared upstream failure.
	if ctx.Err() != nil {
		return nil, errUpstream
	}
	measurement.dispatch()
	resp, err := p.client.Do(req) // #nosec G704 -- Local provider endpoints are explicitly operator-configured and redirects are disabled.
	if err != nil {
		return nil, transportFailure(ctx, err)
	}
	defer closeReadBody(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, &providerHTTPError{status: resp.StatusCode, errorType: providerErrorType(resp.Body)}
	}
	body, err := readBoundedProviderBody(resp.Body, resp.ContentLength, limit)
	if err != nil {
		return nil, errUpstream
	}
	if int64(len(body)) > limit {
		return nil, errUpstream
	}
	return body, nil
}

func readBoundedProviderBody(r io.Reader, contentLength, limit int64) ([]byte, error) {
	initCap := 8192
	if contentLength > 0 {
		// Reserve bytes.MinRead extra headroom so bytes.Buffer.ReadFrom does not
		// double the entire buffer on the final EOF probe.
		initCap = int(min(contentLength, limit)) + bytes.MinRead + 1
	}
	buf := bytes.NewBuffer(make([]byte, 0, initCap))
	if _, err := buf.ReadFrom(io.LimitReader(r, limit+1)); err != nil {
		return nil, fmt.Errorf("read provider response body: %w", err)
	}
	return buf.Bytes(), nil
}

// decodePrometheus decodes a matrix response. requested is the series limit the
// request asked for; a result that fills it with warnings is still a row cap.
func decodePrometheus(body []byte, requested int) (QueryResult, error) {
	response, err := parsePrometheusMatrix(body)
	if err != nil {
		return QueryResult{}, err
	}
	result := QueryResult{Series: make([]Series, 0, min(len(response.Data.Result), maxSeries))}
	facts := truncationFacts{limit: maxSeries, requested: requested, unit: "series", partial: response.Truncated, warned: len(response.Warnings) > 0}
	total := 0
	for _, row := range response.Data.Result {
		if len(result.Series) >= maxSeries {
			facts.overflow(maxSeries, "series")
			break
		}
		if total >= maxTotalPoints {
			facts.overflow(maxTotalPoints, "points")
			break
		}
		points, err := decodePrometheusValues(row.Values, &facts, &total)
		if err != nil {
			return QueryResult{}, err
		}
		result.Series = append(result.Series, Series{
			Name:   seriesName(row.Metric),
			Labels: row.Metric,
			Points: points,
		})
	}
	facts.rows = len(result.Series)
	result.Truncated = facts.truncated()
	result.Truncation = facts.classify()
	return result, nil
}

func decodePrometheusValues(raw []byte, facts *truncationFacts, total *int) ([]Point, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []Point{}, nil
	}
	if points, ok, err := decodePrometheusValuesFast(trimmed, facts, total); err != nil {
		return nil, err
	} else if ok {
		return points, nil
	}
	return decodePrometheusValuesSlow(trimmed, facts, total)
}

func decodePrometheusValuesSlow(raw []byte, facts *truncationFacts, total *int) ([]Point, error) {
	var pairs [][2]json.RawMessage
	if json.Unmarshal(raw, &pairs) != nil {
		return nil, errUpstream
	}
	capPts := min(len(pairs), maxPoints, maxTotalPoints-*total)
	points := make([]Point, 0, max(capPts, 0))
	vals := make([]float64, max(capPts, 0))
	vi := 0
	for _, pair := range pairs {
		if len(points) >= maxPoints || *total >= maxTotalPoints {
			recordPointOverflow(facts, len(points))
			break
		}
		point, err := decodePrometheusPoint(pair)
		if err != nil {
			return nil, err
		}
		if point.Value != nil {
			vals[vi] = *point.Value
			point.Value = &vals[vi]
			vi++
		}
		points = append(points, point)
		*total++
	}
	return points, nil
}

type fastPromPair struct {
	ts     float64
	val    float64
	hasVal bool
}

func decodePrometheusValuesFast(raw []byte, facts *truncationFacts, total *int) (points []Point, ok bool, err error) {
	if len(raw) < 2 || raw[0] != '[' {
		return nil, false, nil
	}
	pos := skipJSONWS(raw, 1)
	if empty, emptyErr := checkEmptyJSONArray(raw, pos); emptyErr != nil {
		return nil, false, emptyErr
	} else if empty {
		return []Point{}, true, nil
	}
	return scanPrometheusFastArray(raw, pos, facts, total)
}

func checkEmptyJSONArray(raw []byte, pos int) (bool, error) {
	if pos >= len(raw) || raw[pos] != ']' {
		return false, nil
	}
	if skipJSONWS(raw, pos+1) != len(raw) {
		return false, errUpstream
	}
	return true, nil
}

func scanPrometheusFastArray(raw []byte, pos int, facts *truncationFacts, total *int) (points []Point, ok bool, err error) {
	capPts := max(min(max(bytes.Count(raw[pos:], []byte{'['}), 1), maxPoints, maxTotalPoints-*total), 0)
	points = make([]Point, 0, capPts)
	vals := make([]float64, capPts)
	vi := 0
	for pos < len(raw) {
		if len(points) >= maxPoints || *total >= maxTotalPoints {
			recordPointOverflow(facts, len(points))
			return points, true, nil
		}
		pair, nextPos, pairOK, pairErr := parsePrometheusFastPair(raw, pos)
		if pairErr != nil || !pairOK {
			return nil, pairOK, pairErr
		}
		pt := Point{Timestamp: pair.ts * 1000}
		if pair.hasVal {
			vals[vi] = pair.val
			pt.Value = &vals[vi]
			vi++
		}
		points = append(points, pt)
		*total++
		var done bool
		pos, done, err = advanceJSONArrayDelimiter(raw, nextPos)
		if err != nil || done {
			return points, done, err
		}
	}
	return nil, false, errUpstream
}

func advanceJSONArrayDelimiter(raw []byte, pos int) (nextPos int, done bool, err error) {
	pos = skipJSONWS(raw, pos)
	if pos >= len(raw) {
		return pos, false, errUpstream
	}
	if raw[pos] == ',' {
		return skipJSONWS(raw, pos+1), false, nil
	}
	if raw[pos] == ']' && skipJSONWS(raw, pos+1) == len(raw) {
		return len(raw), true, nil
	}
	return pos, false, errUpstream
}

func recordPointOverflow(facts *truncationFacts, seriesLen int) {
	if seriesLen >= maxPoints {
		facts.overflow(maxPoints, "points")
	} else {
		facts.overflow(maxTotalPoints, "points")
	}
}

func parsePrometheusFastPair(raw []byte, pos int) (pair fastPromPair, nextPos int, ok bool, err error) {
	numBytes, valBytes, endPos, scanned := scanPrometheusFastPairTokens(raw, pos)
	if !scanned {
		return fastPromPair{}, pos, false, nil
	}
	ts, parseErr := parseFastPrometheusFloat(numBytes)
	if parseErr != nil || !finite(ts) || !finite(ts*1000) {
		return fastPromPair{}, endPos, true, errUpstream
	}
	v, parseErr := parseFastPrometheusFloat(valBytes)
	if parseErr != nil {
		return fastPromPair{}, endPos, true, errUpstream
	}
	return fastPromPair{ts: ts, val: v, hasVal: finite(v)}, endPos, true, nil
}

var pow10Fast = [10]float64{1, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9}

// parseFastPrometheusFloat parses simple ASCII decimal/integer numbers without
// string conversion or strconv.readFloat overhead. Both mantissa (< 10^15 < 2^53)
// and divisor (<= 10^9 < 2^53) are exact in IEEE-754 float64, so the single
// division is guaranteed correctly rounded. Any exponent, non-finite literal,
// or >15-digit value falls back to strconv.ParseFloat.
func parseFastPrometheusFloat(b []byte) (float64, error) {
	if v, ok := parseSimpleDecimalBytes(b); ok {
		return v, nil
	}
	v, err := strconv.ParseFloat(string(b), 64)
	if err != nil {
		return 0, fmt.Errorf("parse prometheus float: %w", err)
	}
	return v, nil
}

func parseSimpleDecimalBytes(b []byte) (float64, bool) {
	if len(b) == 0 || len(b) > 18 {
		return 0, false
	}
	neg := b[0] == '-'
	if neg {
		b = b[1:]
	}
	mantissa, digits, frac, ok := scanSimpleDecimalMantissa(b)
	if !ok || digits == 0 || digits > 15 || frac > 9 {
		return 0, false
	}
	v := float64(mantissa) / pow10Fast[frac]
	if neg {
		return -v, true
	}
	return v, true
}

func scanSimpleDecimalMantissa(b []byte) (mantissa uint64, digits, frac int, ok bool) {
	seenDot := false
	for _, c := range b {
		if c >= '0' && c <= '9' {
			mantissa = mantissa*10 + uint64(c-'0')
			digits++
			if seenDot {
				frac++
			}
			continue
		}
		if c == '.' && !seenDot {
			seenDot = true
			continue
		}
		return 0, 0, 0, false
	}
	return mantissa, digits, frac, true
}

func scanPrometheusFastPairTokens(raw []byte, pos int) (numBytes, valBytes []byte, nextPos int, ok bool) {
	if pos >= len(raw) || raw[pos] != '[' {
		return nil, nil, pos, false
	}
	pos = skipJSONWS(raw, pos+1)
	numBytes, pos, ok = scanJSONNumberToken(raw, pos)
	if !ok {
		return nil, nil, pos, false
	}
	pos = skipJSONWS(raw, pos)
	if pos >= len(raw) || raw[pos] != ',' {
		return nil, nil, pos, false
	}
	pos = skipJSONWS(raw, pos+1)
	valBytes, pos, ok = scanSimpleJSONStringToken(raw, pos)
	if !ok {
		return nil, nil, pos, false
	}
	pos = skipJSONWS(raw, pos)
	if pos >= len(raw) || raw[pos] != ']' {
		return nil, nil, pos, false
	}
	return numBytes, valBytes, pos + 1, true
}

func skipJSONWS(raw []byte, pos int) int {
	for pos < len(raw) {
		switch raw[pos] {
		case ' ', '\t', '\n', '\r':
			pos++
		default:
			return pos
		}
	}
	return pos
}

func scanJSONDigits(raw []byte, pos int) int {
	for pos < len(raw) && raw[pos] >= '0' && raw[pos] <= '9' {
		pos++
	}
	return pos
}

func scanJSONFraction(raw []byte, pos int) (nextPos int, ok bool) {
	if pos >= len(raw) || raw[pos] != '.' {
		return pos, true
	}
	next := scanJSONDigits(raw, pos+1)
	return next, next > pos+1
}

func scanJSONExponent(raw []byte, pos int) (nextPos int, ok bool) {
	if pos >= len(raw) || (raw[pos] != 'e' && raw[pos] != 'E') {
		return pos, true
	}
	pos++
	if pos < len(raw) && (raw[pos] == '+' || raw[pos] == '-') {
		pos++
	}
	next := scanJSONDigits(raw, pos)
	return next, next > pos
}

func scanJSONNumberToken(raw []byte, pos int) (token []byte, nextPos int, ok bool) {
	start := pos
	if pos < len(raw) && raw[pos] == '-' {
		pos++
	}
	if pos >= len(raw) || raw[pos] < '0' || raw[pos] > '9' {
		return nil, pos, false
	}
	if raw[pos] == '0' {
		pos++
	} else {
		pos = scanJSONDigits(raw, pos)
	}
	pos, ok = scanJSONFraction(raw, pos)
	if !ok {
		return nil, pos, false
	}
	pos, ok = scanJSONExponent(raw, pos)
	if !ok {
		return nil, pos, false
	}
	return raw[start:pos], pos, true
}

func scanSimpleJSONStringToken(raw []byte, pos int) (token []byte, nextPos int, ok bool) {
	if pos >= len(raw) || raw[pos] != '"' {
		return nil, pos, false
	}
	start := pos + 1
	for i := start; i < len(raw); i++ {
		b := raw[i]
		if b == '"' {
			return raw[start:i], i + 1, true
		}
		if b == '\\' || b < 0x20 {
			return nil, pos, false
		}
	}
	return nil, pos, false
}

func fallbackSeriesName(name string) string {
	if name == "" {
		return "Value"
	}
	return name
}

func seriesName(labels map[string]string) string {
	name := labels["__name__"]
	if len(labels) == 0 || (len(labels) == 1 && name != "") {
		return fallbackSeriesName(name)
	}
	var stackKeys [8]string
	keys := stackKeys[:0]
	if len(labels) > len(stackKeys) {
		keys = make([]string, 0, len(labels))
	}
	for key := range labels {
		if key != "__name__" {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return fallbackSeriesName(name)
	}
	sort.Strings(keys)
	var sb strings.Builder
	sb.Grow(len(name) + len(keys)*16 + 2)
	sb.WriteString(name)
	sb.WriteByte('{')
	var qbuf [64]byte
	for i, key := range keys {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(key)
		sb.WriteByte('=')
		sb.Write(strconv.AppendQuote(qbuf[:0], labels[key]))
	}
	sb.WriteByte('}')
	return sb.String()
}

// decodeTempo decodes a search response. requested is the trace limit the
// request asked for, used to classify a page that fills it.
func decodeTempo(body []byte, requested int) (QueryResult, error) {
	var response struct {
		Warnings  []string `json:"warnings"`
		Truncated bool     `json:"truncated"`
		Metrics   struct {
			CompletedJobs int `json:"completedJobs"`
			TotalJobs     int `json:"totalJobs"`
		} `json:"metrics"`
		Traces []tempoTrace `json:"traces"`
	}
	if json.Unmarshal(body, &response) != nil {
		return QueryResult{}, errUpstream
	}
	result := QueryResult{Traces: make([]Trace, 0, min(len(response.Traces), maxTraces))}
	facts := truncationFacts{limit: maxTraces, requested: requested, unit: "traces", partial: response.Truncated || response.Metrics.TotalJobs > response.Metrics.CompletedJobs, warned: len(response.Warnings) > 0}
	for _, row := range response.Traces {
		if len(result.Traces) >= maxTraces {
			facts.overflow(maxTraces, "traces")
			break
		}
		trace, err := decodeTempoTrace(row)
		if err != nil {
			return QueryResult{}, err
		}
		result.Traces = append(result.Traces, trace)
	}
	facts.rows = len(result.Traces)
	result.Truncated = facts.truncated()
	result.Truncation = facts.classify()
	return result, nil
}

// Truncation reasons on QueryTruncation.Reason.
const (
	truncationRowLimit        = "row_limit"
	truncationPartial         = "partial"
	truncationProviderWarning = "provider_warning"
)

// truncationFacts collects what a decoder saw. classify turns it into the
// single reason shown to a viewer.
type truncationFacts struct {
	rows      int    // rows returned after the cap
	limit     int    // the row cap the decoder enforces for unit
	requested int    // the limit the request asked for; a page that fills it is a row cap
	unit      string // series, traces, points or rows
	partial   bool   // the source reported an incomplete response
	warned    bool   // the source reported warnings
	capHit    bool   // more rows or points existed than the cap allowed
	capLimit  int    // the cap that was hit, when it differs from limit
	capUnit   string
}

// overflow records that a cap was reached. The first cap hit names the unit.
func (f *truncationFacts) overflow(limit int, unit string) {
	if !f.capHit {
		f.capLimit, f.capUnit = limit, unit
	}
	f.capHit = true
}

func (f truncationFacts) truncated() bool {
	return f.capHit || f.partial || f.warned
}

// classify gives row_limit whenever a cap is reached. A page that fills the
// requested limit while the source also warned or reported partial jobs is
// also a row cap: the viewer is shown the first N, whatever else the source
// said. A direct request asks for one more than the decoder keeps, so a
// warned page of exactly the kept rows is a warning, not a cap.
func (f truncationFacts) classify() *QueryTruncation {
	switch {
	case f.capHit:
		return &QueryTruncation{Reason: truncationRowLimit, Limit: f.capLimit, Unit: f.capUnit}
	case f.requested > 0 && f.rows >= f.requested && (f.partial || f.warned):
		return &QueryTruncation{Reason: truncationRowLimit, Limit: f.requested, Unit: f.unit}
	case f.partial:
		return &QueryTruncation{Reason: truncationPartial, Unit: f.unit}
	case f.warned:
		return &QueryTruncation{Reason: truncationProviderWarning, Unit: f.unit}
	}
	return nil
}

func providerHeaders(config *ProviderConfig) (http.Header, error) {
	headers := make(http.Header)
	if config.BearerTokenEnv != "" {
		token, ok := os.LookupEnv(config.BearerTokenEnv)
		if !ok || strings.TrimSpace(token) == "" || strings.ContainsAny(token, "\r\n") {
			return nil, fmt.Errorf("provider %s bearer-token environment variable is missing or invalid", config.ID)
		}
		headers.Set("Authorization", "Bearer "+token)
	}
	if err := addProviderHeaders(headers, config); err != nil {
		return nil, err
	}
	return headers, nil
}

func addProviderHeaders(headers http.Header, config *ProviderConfig) error {
	seenHeaders := make(map[string]bool)
	for name, env := range config.HeadersEnv {
		canonical := http.CanonicalHeaderKey(name)
		if !validProviderHeader(name, env, canonical) || seenHeaders[canonical] {
			return fmt.Errorf("provider %s has an invalid custom header", config.ID)
		}
		seenHeaders[canonical] = true
		value, ok := os.LookupEnv(env)
		if !ok || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("provider %s header environment variable is missing or invalid", config.ID)
		}
		headers.Set(canonical, value)
	}
	return nil
}

func validProviderHeader(name, env, canonical string) bool {
	if !validHeaderName.MatchString(name) || len(name) > 128 || len(env) > 128 {
		return false
	}
	switch canonical {
	case "Host", "Connection", "Content-Length", "Transfer-Encoding":
		return false
	}
	return true
}

func providerTransport() (*http.Transport, error) {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("default HTTP transport must support cloning")
	}
	return base.Clone(), nil
}

func validateQueryRange(q *Query) error {
	if !finite(q.Start) || !finite(q.End) || q.Start <= 0 || q.End <= q.Start || q.End-q.Start > 31*24*60*60 {
		return errors.New("query requires an increasing Unix-second range of at most 31 days")
	}
	if q.Kind == "metrics" && (!finite(q.Step) || q.Step < 1 || math.Floor((q.End-q.Start)/q.Step) >= maxPoints) {
		return errors.New("step must be at least 1 second and produce at most 5000 points per series")
	}
	return nil
}

func decodePrometheusPoint(pair [2]json.RawMessage) (Point, error) {
	var timestamp float64
	var value string
	if json.Unmarshal(pair[0], &timestamp) != nil || json.Unmarshal(pair[1], &value) != nil || !finite(timestamp) || !finite(timestamp*1000) {
		return Point{}, errUpstream
	}
	v, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return Point{}, errUpstream
	}
	point := Point{Timestamp: timestamp * 1000}
	// Prometheus legitimately returns NaN/Inf. Null preserves the gap;
	// replacing it with zero would fabricate an observation.
	if finite(v) {
		point.Value = &v
	}
	return point, nil
}

type tempoTrace struct {
	TraceID           string  `json:"traceID"` //nolint:tagliatelle // Tempo search uses this exact upstream field name.
	RootServiceName   string  `json:"rootServiceName"`
	RootTraceName     string  `json:"rootTraceName"`
	StartTimeUnixNano string  `json:"startTimeUnixNano"`
	DurationMs        float64 `json:"durationMs"`
}

func decodeTempoTrace(row tempoTrace) (Trace, error) {
	start, err := strconv.ParseInt(row.StartTimeUnixNano, 10, 64)
	if err != nil || start < 0 || !validTempoSearchTraceID.MatchString(row.TraceID) || !finite(row.DurationMs) || row.DurationMs < 0 {
		return Trace{}, errUpstream
	}
	traceID := strings.Repeat("0", 32-len(row.TraceID)) + strings.ToLower(row.TraceID)
	return Trace{TraceID: traceID, Service: row.RootServiceName, Operation: row.RootTraceName,
		DurationMs: row.DurationMs, StartTime: float64(start) / 1e6,
		// Search metadata does not report a trace-wide status.
		Status: "unknown",
	}, nil
}

func validateProviderConfigBounds(config *ProviderConfig) error {
	if !validID.MatchString(config.ID) || trimJS(config.Name) == "" || stringUnits(trimJS(config.Name)) > 120 {
		return errors.New("provider needs a valid id and name")
	}
	if len(config.URL) > 2048 || len(config.BearerTokenEnv) > 128 || len(config.HeadersEnv) > 16 {
		return errors.New("provider configuration exceeds field limits")
	}
	if config.MinStepSeconds != 0 && !validMinStepSeconds(config.MinStepSeconds) {
		return errors.New("provider minStepSeconds must be greater than 0 and at most 3600")
	}
	return nil
}

// validMinStepSeconds reports whether a configured minimum step is in (0, 3600].
func validMinStepSeconds(seconds float64) bool {
	return finite(seconds) && seconds > 0 && seconds <= maxMinStepSeconds
}

// maxMinStepSeconds bounds a provider's minimum step to one hour, the coarsest
// step the gateway accepts for a Prometheus configuration.
const maxMinStepSeconds = 3600

func validProviderBaseURL(u *url.URL) bool {
	return u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

// rawJSONView captures a zero-copy slice of the input JSON buffer during
// json.Unmarshal. Safe for transient decoders whose result does not retain the
// raw slice past Unmarshal's caller.
type rawJSONView []byte

func (r *rawJSONView) UnmarshalJSON(data []byte) error {
	*r = data
	return nil
}

type prometheusMatrixResponse struct {
	Status    string   `json:"status"`
	ErrorType string   `json:"errorType"`
	Warnings  []string `json:"warnings"`
	Truncated bool     `json:"truncated"`
	Data      struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Values rawJSONView       `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

func parsePrometheusMatrix(body []byte) (prometheusMatrixResponse, error) {
	var response prometheusMatrixResponse
	if err := json.Unmarshal(body, &response); err != nil {
		var errEnv struct {
			Status    string `json:"status"`
			ErrorType string `json:"errorType"`
		}
		if json.Unmarshal(body, &errEnv) == nil && errEnv.Status == "error" {
			return response, prometheusErrorResponse(errEnv.ErrorType)
		}
		return response, errUpstream
	}
	if response.Status == "error" {
		// A rejected query answers 200 with status:error. Keep only its class.
		return response, prometheusErrorResponse(response.ErrorType)
	}
	if response.Status != "success" || response.Data.ResultType != "matrix" {
		return response, errUpstream
	}
	return response, nil
}

func prometheusErrorResponse(errorType string) error {
	if !providerErrorTypes[errorType] {
		errorType = ""
	}
	return &providerHTTPError{status: http.StatusOK, errorType: errorType}
}
