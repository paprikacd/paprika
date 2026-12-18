// Package prometheus implements connector.Connector for
// Prometheus-compatible query APIs — Prometheus itself and the queriers
// that expose its HTTP API (Mimir, Thanos, VictoriaMetrics). Only the
// metrics signal is served, and queries carry PromQL.
package prometheus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector/httphelp"
	"github.com/benebsworth/paprika/internal/querystep"
)

// Prometheus HTTP API paths and range-query step shaping. A requested step is
// a hint; the step sent is never finer than the configured minimum (see
// configKeyStep). With no requested step, the step is the shared policy's
// choice for the range (querystep.For), never finer than minRangeStep and
// capped at maxRangeStep.
const (
	pathInstantQuery = "/api/v1/query"
	pathRangeQuery   = "/api/v1/query_range"
	minRangeStep     = 10 * time.Second
	maxRangeStep     = time.Hour
	maxRangePoints   = 11000
	defaultLimit     = 100
	maxLimit         = 1000

	// The backend's own query timeout is sent as whole seconds in [1, 30],
	// one second beyond the caller's remaining deadline (see backendTimeout).
	minBackendTimeoutSeconds    = 1
	maxBackendTimeoutSeconds    = 30
	backendTimeoutMarginSeconds = 1

	// errorTypeTimeout is the errorType Prometheus reports when a query
	// exceeds its evaluation timeout.
	errorTypeTimeout = "timeout"
)

// configKeyStep is the prometheus-only configuration key: a Go duration naming
// the finest range-query step the backend is asked for. A requested step finer
// than it is raised to it, and a request without a step uses it as the floor of
// the default. It is validated here, not in httphelp, so the same key stays an
// unknown-key error on every other connector.
const configKeyStep = "step"

// prometheusConfig pairs the shared connector configuration with the
// prometheus-only minimum step; a zero step means the configuration declares
// none.
type prometheusConfig struct {
	httphelp.Config
	step time.Duration
}

// Prometheus is a connector for Prometheus-compatible query APIs. It is a
// stateless struct; per-call state travels in connector.QueryRequest.
type Prometheus struct{}

// New returns a Prometheus connector.
func New() connector.Connector { return Prometheus{} }

// MinStep reports the configured minimum range-query step, false when the
// configuration declares none. An unparsable configuration reports none; the
// query path rejects it.
func (Prometheus) MinStep(config json.RawMessage) (time.Duration, bool) {
	step, err := decodeStep(config)
	if err != nil || step == 0 {
		return 0, false
	}
	return step, true
}

// Descriptor advertises name, signals and network needs.
func (Prometheus) Descriptor() connector.Descriptor {
	return connector.Descriptor{
		Name:        connector.ProviderPrometheus,
		Signals:     []connector.Signal{connector.SignalMetrics},
		NeedsEgress: true,
	}
}

// ValidateConfig checks the strict connector configuration — the shared
// endpoint, headers and insecureSkipTLS keys plus the prometheus-only step
// override — ahead of use.
func (Prometheus) ValidateConfig(config json.RawMessage) error {
	if _, err := parseConfig(config); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}
	return nil
}

// Query runs one PromQL query. A range with both Start and End set is
// answered by /api/v1/query_range with a derived step; anything else is an
// instant query evaluated at Range.End when that is set.
//
//nolint:gocritic // QueryRequest travels by value by design — per-call state belongs in the request, not the connector (clusterprovider contract).
func (Prometheus) Query(ctx context.Context, req connector.QueryRequest) (*connector.QueryResult, error) {
	if req.Signal != connector.SignalMetrics {
		return unsupported("prometheus connector supplies metrics only")
	}
	if req.Query == "" {
		return unsupported("a PromQL query expression is required")
	}
	cfg, err := parseConfig(req.Config)
	if err != nil {
		return nil, fmt.Errorf("prometheus: %w", err)
	}

	path, params, reason := queryRequestShape(&req, cfg.step)
	if reason != "" {
		return unsupported(reason)
	}
	if deadline, ok := ctx.Deadline(); ok {
		params.Set("timeout", backendTimeout(time.Until(deadline)))
	}

	data, err := getWithLimitFallback(ctx, cfg.Config, path, params, req.Credentials)
	if err != nil {
		return queryError(err), nil
	}
	return &connector.QueryResult{State: connector.StateOK, Data: data}, nil
}

func queryRequestShape(req *connector.QueryRequest, floor time.Duration) (path string, params url.Values, reason string) {
	params = url.Values{
		"query": []string{req.Query},
		"limit": []string{strconv.Itoa(httphelp.ClampLimit(req.Limit, defaultLimit, maxLimit))},
	}
	if req.Instant || req.Range.Start.IsZero() || req.Range.End.IsZero() {
		if !req.Range.End.IsZero() {
			params.Set("time", strconv.FormatInt(req.Range.End.Unix(), 10))
		}
		return pathInstantQuery, params, ""
	}
	if reason = queryRangeParams(req, floor, params); reason != "" {
		return "", nil, reason
	}
	return pathRangeQuery, params, ""
}

// queryRangeParams sets the range-query parameters. floor is the configured
// minimum step, zero when none is configured.
func queryRangeParams(req *connector.QueryRequest, floor time.Duration, params url.Values) string {
	if req.Step < 0 || req.Step > 31*24*time.Hour {
		return "query step is outside its supported range"
	}
	step := req.Step
	if step == 0 {
		step = rangeStep(req.Range, floor)
	}
	if step < floor {
		step = floor
	}
	if req.Range.End.Before(req.Range.Start) || req.Range.End.Sub(req.Range.Start)/step >= maxRangePoints {
		return "query range and step exceed the maximum of 11000 points per series"
	}
	params.Set("start", strconv.FormatInt(req.Range.Start.Unix(), 10))
	params.Set("end", strconv.FormatInt(req.Range.End.Unix(), 10))
	// Prometheus accepts fractional seconds as a number; duration strings
	// such as "15.5s" are not supported by every compatible backend.
	params.Set("step", strconv.FormatFloat(step.Seconds(), 'f', -1, 64))
	return ""
}

// parseConfig decodes the prometheus connector configuration: the shared
// strict document with the "step" key additionally allowed, and the minimum
// step itself decoded and validated here.
func parseConfig(config json.RawMessage) (prometheusConfig, error) {
	cfg, err := httphelp.ParseConfigWithKeys(config, []string{configKeyStep})
	if err != nil {
		return prometheusConfig{}, fmt.Errorf("config: %w", err)
	}
	step, err := decodeStep(config)
	if err != nil {
		return prometheusConfig{}, err
	}
	return prometheusConfig{Config: cfg, step: step}, nil
}

// decodeStep reads the prometheus-only "step" key: a Go duration in (0, 1h]
// naming the finest range-query step. An absent key is a zero duration, meaning
// no minimum. The value itself is never echoed — errors name the key only, per
// the shared sanitizing discipline.
func decodeStep(config json.RawMessage) (time.Duration, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(config, &raw); err != nil {
		return 0, fmt.Errorf("config: invalid JSON document: %w", err)
	}
	value, ok := raw[configKeyStep]
	if !ok {
		return 0, nil
	}
	var text string
	if err := json.Unmarshal(value, &text); err != nil {
		return 0, fmt.Errorf("config: key %q must be a string", configKeyStep)
	}
	step, err := time.ParseDuration(text)
	if err != nil || step <= 0 || step > maxRangeStep {
		return 0, fmt.Errorf("config: key %q must be a Go duration greater than 0 and at most 1h", configKeyStep)
	}
	return step, nil
}

// rangeStep is the default Prometheus step for a request that names none: the
// shared policy's step for the requested span, with the configured minimum as
// its floor and the gateway's own minimum when none is configured, capped at
// maxRangeStep.
func rangeStep(r connector.TimeRange, floor time.Duration) time.Duration {
	step := querystep.For(r.End.Sub(r.Start), querystep.DefaultTargetPoints, max(floor, minRangeStep))
	return min(step, maxRangeStep)
}

// unsupported builds the result — and error — for a query shape the
// connector does not serve. The result carries the fixed user-facing
// sentence; the error wraps connector.ErrUnsupported so the caller bug can
// be classified programmatically.
func unsupported(reason string) (*connector.QueryResult, error) {
	return &connector.QueryResult{
		State:  connector.StateNotAvailable,
		Reason: reason,
	}, fmt.Errorf("%w: %s", connector.ErrUnsupported, reason)
}

// backendTimeout renders the timeout query parameter for a query whose caller
// stops waiting at remaining. The backend's own timeout is set one second past
// that point, rounded up to whole seconds, so the gateway's context deadline
// always fires first: the caller then sees the gateway's own DeadlineExceeded
// rather than a backend 503 with errorType "timeout" that would surface as a
// generic query failure. Prometheus-compatible backends accept whole-second
// durations, and 30 is the gateway's own upper bound on a request.
func backendTimeout(remaining time.Duration) string {
	seconds := int(math.Ceil(remaining.Seconds())) + backendTimeoutMarginSeconds
	seconds = min(max(seconds, minBackendTimeoutSeconds), maxBackendTimeoutSeconds)
	return strconv.Itoa(seconds) + "s"
}

// getWithLimitFallback executes a Prometheus HTTP API GET and retries once
// without Prometheus v3's optional limit parameters when a compatible backend
// (such as Google Managed Prometheus) rejects them with HTTP 400 Bad Request.
func getWithLimitFallback(ctx context.Context, cfg httphelp.Config, path string, params url.Values, credentials []byte) (json.RawMessage, error) {
	data, err := httphelp.GetWithRetryVeto(ctx, cfg, path, params, credentials, prometheusRetryVeto)
	if err == nil {
		return data, nil
	}
	if ctx.Err() != nil || (!params.Has("limit") && !params.Has("limit_per_metric")) {
		return nil, fmt.Errorf("prometheus GET %s: %w", path, err)
	}
	var statusErr *httphelp.StatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusBadRequest {
		return nil, fmt.Errorf("prometheus GET %s: %w", path, err)
	}
	fallback := maps.Clone(params)
	fallback.Del("limit")
	fallback.Del("limit_per_metric")
	data, err = httphelp.GetWithRetryVeto(ctx, cfg, path, fallback, credentials, prometheusRetryVeto)
	if err != nil {
		return nil, fmt.Errorf("prometheus GET %s without limit: %w", path, err)
	}
	return data, nil
}

// prometheusRetryVeto keeps a 503 whose body reports the backend's own query
// timeout from being retried. The same query would run into the same timeout
// again, so a retry only adds load to a backend that is already saturated.
func prometheusRetryVeto(status int, body []byte) bool {
	if status != http.StatusServiceUnavailable {
		return false
	}
	var envelope struct {
		ErrorType string `json:"errorType"`
	}
	return json.Unmarshal(body, &envelope) == nil && envelope.ErrorType == errorTypeTimeout
}

// queryError converts a backend failure into its sanitized result: the
// State classifies it and Reason is a fixed sentence, returned with a nil
// error per the connector error contract. Detail for logs travels in the
// handler's logs, not in the result.
func queryError(err error) *connector.QueryResult {
	state := httphelp.ClassifyState(err)
	return &connector.QueryResult{State: state, Reason: httphelp.ReasonFor(state)}
}
