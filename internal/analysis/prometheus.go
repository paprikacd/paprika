package analysis

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/interpreter"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

const (
	maxPromResponseBytes    = 4 << 20 // 4 MiB ceiling prevents runaway Prometheus vectors from OOMing the controller
	promConditionCacheLimit = 512
)

type compiledPromCondition struct {
	prg cel.Program
	err error
}

var (
	promCELEnvOnce sync.Once
	promCELEnvInst *cel.Env
	promCELEnvErr  error

	promConditionCacheMu sync.RWMutex
	promConditionCache   = make(map[string]*compiledPromCondition, 32)
)

func sharedPromCELEnv() (*cel.Env, error) {
	promCELEnvOnce.Do(func() {
		env, err := cel.NewEnv(cel.Variable("result", cel.DynType))
		if err != nil {
			promCELEnvErr = fmt.Errorf("create prometheus CEL env: %w", err)
			return
		}
		promCELEnvInst = env
	})
	return promCELEnvInst, promCELEnvErr
}

func compilePromCondition(expr string) *compiledPromCondition {
	promConditionCacheMu.RLock()
	cached, ok := promConditionCache[expr]
	promConditionCacheMu.RUnlock()
	if ok {
		return cached
	}

	compiled := buildPromCondition(expr)
	promConditionCacheMu.Lock()
	if len(promConditionCache) >= promConditionCacheLimit {
		promConditionCache = make(map[string]*compiledPromCondition, 32)
	}
	promConditionCache[expr] = compiled
	promConditionCacheMu.Unlock()
	return compiled
}

func buildPromCondition(expr string) *compiledPromCondition {
	env, err := sharedPromCELEnv()
	if err != nil {
		return &compiledPromCondition{err: fmt.Errorf("cel env: %w", err)}
	}
	ast, iss := env.Compile(expr)
	if iss.Err() != nil {
		return &compiledPromCondition{err: fmt.Errorf("compile: %w", iss.Err())}
	}
	if ast.OutputType() != cel.BoolType {
		return &compiledPromCondition{err: fmt.Errorf("expression must evaluate to bool, got %v", ast.OutputType())}
	}
	prg, err := env.Program(ast)
	if err != nil {
		return &compiledPromCondition{err: fmt.Errorf("program: %w", err)}
	}
	return &compiledPromCondition{prg: prg}
}

type resultActivation struct {
	result []any
}

func (a resultActivation) ResolveName(name string) (any, bool) {
	if name == "result" {
		return a.result, true
	}
	return nil, false
}

func (a resultActivation) Parent() interpreter.Activation { return nil }

// promQueryResponse is the subset of the Prometheus /api/v1/query response we
// consume: an instant vector of {metric, value:[timestamp,"value"]} samples.
type promQueryResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Value  [2]any            `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

// promSample is one instant-vector sample with the string value pre-parsed to
// float64 for ergonomic CEL conditions (result[i].value < 0.05).
type promSample struct {
	Metric    map[string]string
	Value     float64
	Timestamp time.Time
}

// runPrometheusCheck evaluates a PromQL instant query and applies CEL
// success/failure conditions over the returned samples. `result` is exposed
// to the conditions as a list of {metric: map, value: float64}.
//
// Evaluation order: query → failureCondition → successCondition → default
// (non-empty result passes). Any transport, parse, or condition error fails
// the check — analysis must fail closed.
func (a *CELAnalyzer) runPrometheusCheck(ctx context.Context, check *pipelinesv1alpha1.AnalysisCheck) Result {
	now := a.now()
	if check.Address == "" {
		return Result{
			Passed:  false,
			Message: "prometheus check requires address",
			Evidence: &TypedEvidence{
				Metric:           check.Query,
				Outcome:          OutcomeError,
				Eligible:         false,
				IneligibleReason: "prometheus check requires address",
				ObservedAt:       now,
			},
		}
	}
	if check.Query == "" {
		return Result{
			Passed:  false,
			Message: "prometheus check requires query",
			Evidence: &TypedEvidence{
				Source:           check.Address,
				Outcome:          OutcomeError,
				Eligible:         false,
				IneligibleReason: "prometheus check requires query",
				ObservedAt:       now,
			},
		}
	}
	timeout := check.TimeoutSeconds
	if timeout <= 0 {
		timeout = 30
	}

	samples, err := a.queryPrometheus(ctx, check, timeout)
	if err != nil {
		return Result{
			Passed:  false,
			Message: fmt.Sprintf("prometheus query failed: %v", err),
			Detail:  fmt.Sprintf("address=%s query=%q", check.Address, check.Query),
			Evidence: &TypedEvidence{
				Metric:           check.Query,
				Source:           check.Address,
				ThresholdDisplay: promThresholdDisplay(check),
				Outcome:          OutcomeError,
				Eligible:         false,
				IneligibleReason: fmt.Sprintf("prometheus query failed: %v", err),
				ObservedAt:       now,
			},
		}
	}
	res := evaluateConditions(check, samples, now)
	return applyEligibilityBounds(&res, check, now)
}

// evaluateConditions applies failureCondition, then successCondition, then
// the default non-empty-result rule.
func evaluateConditions(check *pipelinesv1alpha1.AnalysisCheck, samples []promSample, now time.Time) Result {
	result := make([]any, 0, len(samples))
	for _, s := range samples {
		result = append(result, map[string]any{"metric": s.Metric, "value": s.Value})
	}
	detail := fmt.Sprintf("samples=%d query=%q", len(samples), check.Query)
	ev := buildPromBaseEvidence(check, samples, now)

	if check.FailureCondition != "" {
		fired, err := evalCondition(check.FailureCondition, result)
		if err != nil {
			ev.Outcome = OutcomeError
			ev.Eligible = false
			ev.IneligibleReason = fmt.Sprintf("failureCondition error: %v", err)
			return Result{Passed: false, Message: fmt.Sprintf("failureCondition error: %v", err), Detail: detail, Evidence: ev}
		}
		if fired {
			ev.Outcome = OutcomeFail
			ev.Eligible = true
			return Result{Passed: false, Message: "failureCondition matched: " + check.FailureCondition, Detail: detail, Evidence: ev}
		}
	}
	if check.SuccessCondition != "" {
		passed, err := evalCondition(check.SuccessCondition, result)
		if err != nil {
			ev.Outcome = OutcomeError
			ev.Eligible = false
			ev.IneligibleReason = fmt.Sprintf("successCondition error: %v", err)
			return Result{Passed: false, Message: fmt.Sprintf("successCondition error: %v", err), Detail: detail, Evidence: ev}
		}
		if len(samples) == 0 {
			ev.Outcome = OutcomeMissing
			ev.Eligible = false
			ev.IneligibleReason = "prometheus query returned zero samples"
			return Result{
				Passed:   false,
				Message:  "successCondition not met (no samples): " + check.SuccessCondition,
				Detail:   detail,
				Evidence: ev,
			}
		}
		if passed {
			ev.Outcome = OutcomePass
		} else {
			ev.Outcome = OutcomeFail
		}
		ev.Eligible = true
		return Result{
			Passed:   passed,
			Message:  fmt.Sprintf("successCondition %s: %s", map[bool]string{true: "met", false: "not met"}[passed], check.SuccessCondition),
			Detail:   detail,
			Evidence: ev,
		}
	}
	if len(samples) == 0 {
		ev.Outcome = OutcomeMissing
		ev.Eligible = false
		ev.IneligibleReason = "prometheus query returned zero samples"
		return Result{
			Passed:   false,
			Message:  "prometheus query returned 0 samples",
			Detail:   detail,
			Evidence: ev,
		}
	}
	ev.Outcome = OutcomePass
	ev.Eligible = true
	return Result{
		Passed:   true,
		Message:  fmt.Sprintf("prometheus query returned %d samples", len(samples)),
		Detail:   detail,
		Evidence: ev,
	}
}

func buildPromBaseEvidence(check *pipelinesv1alpha1.AnalysisCheck, samples []promSample, now time.Time) *TypedEvidence {
	metricName := check.Metric
	if metricName == "" {
		metricName = check.Query
	}
	ev := &TypedEvidence{
		Metric:           metricName,
		Unit:             check.Unit,
		ThresholdDisplay: promThresholdDisplay(check),
		Samples:          int64(len(samples)),
		Source:           check.Address,
		ObservedAt:       now,
	}
	if check.Threshold != "" {
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(check.Threshold), 64); err == nil {
			ev.ThresholdValue = float64Ptr(parsed)
			ev.ThresholdOperator = "<="
		}
	}
	if len(samples) == 0 {
		ev.CoveragePercent = float64Ptr(0)
		return ev
	}
	ev.ObservedValue = float64Ptr(samples[0].Value)
	ev.CoveragePercent = float64Ptr(100)
	if latest := latestPromTimestamp(samples); !latest.IsZero() {
		ev.ObservedAt = latest
		age := int64(math.Round(now.Sub(latest).Seconds()))
		if age < 0 {
			age = 0
		}
		ev.FreshnessSeconds = int64Ptr(age)
	}
	return ev
}

func latestPromTimestamp(samples []promSample) time.Time {
	latest := samples[0].Timestamp
	for _, s := range samples[1:] {
		if s.Timestamp.After(latest) {
			latest = s.Timestamp
		}
	}
	return latest
}

func promThresholdDisplay(check *pipelinesv1alpha1.AnalysisCheck) string {
	switch {
	case check.SuccessCondition != "" && check.FailureCondition != "":
		return check.SuccessCondition + " (fail: " + check.FailureCondition + ")"
	case check.SuccessCondition != "":
		return check.SuccessCondition
	case check.FailureCondition != "":
		return "not (" + check.FailureCondition + ")"
	case check.Threshold != "":
		return "<= " + check.Threshold
	default:
		return "samples > 0"
	}
}

// queryPrometheus runs an instant query against check.Address and returns the
// vector samples. HTTPHeaders on the check are forwarded (bearer auth etc.).
func (a *CELAnalyzer) queryPrometheus(ctx context.Context, check *pipelinesv1alpha1.AnalysisCheck, timeout int) ([]promSample, error) {
	q := url.Values{}
	q.Set("query", check.Query)
	q.Set("timeout", strconv.Itoa(timeout)+"s")
	endpoint := check.Address + "/api/v1/query?" + q.Encode()

	client := a.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	for k, v := range check.HTTPHeaders {
		req.Header.Set(k, v)
	}
	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	req = req.WithContext(reqCtx)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // best-effort body close

	return decodePromResponse(resp)
}

func decodePromResponse(resp *http.Response) ([]promSample, error) {
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prometheus returned HTTP %d", resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, maxPromResponseBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if len(raw) > maxPromResponseBytes {
		return nil, fmt.Errorf("prometheus response exceeded %d bytes", maxPromResponseBytes)
	}
	var pr promQueryResponse
	if err := json.Unmarshal(raw, &pr); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if pr.Status != "success" {
		if pr.Error != "" {
			return nil, fmt.Errorf("prometheus error: %s", pr.Error)
		}
		return nil, fmt.Errorf("prometheus status %q", pr.Status)
	}
	if pr.Data.ResultType != "vector" {
		return nil, fmt.Errorf("unsupported resultType %q (want vector)", pr.Data.ResultType)
	}
	return parsePromSamples(pr)
}

func parsePromSamples(pr promQueryResponse) ([]promSample, error) {
	samples := make([]promSample, 0, len(pr.Data.Result))
	for _, r := range pr.Data.Result {
		raw, ok := r.Value[1].(string)
		if !ok {
			return nil, fmt.Errorf("non-string sample value for %v", r.Metric)
		}
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, fmt.Errorf("parse sample value %q: %w", raw, err)
		}
		var ts time.Time
		if rawTS, ok := r.Value[0].(float64); ok && rawTS > 0 {
			sec, frac := math.Modf(rawTS)
			ts = time.Unix(int64(sec), int64(frac*1e9)).UTC()
		}
		samples = append(samples, promSample{Metric: r.Metric, Value: f, Timestamp: ts})
	}
	return samples, nil
}

// evalCondition evaluates a cached CEL boolean expression with `result` bound
// to the sample list via a zero-map activation.
func evalCondition(expr string, result []any) (bool, error) {
	compiled := compilePromCondition(expr)
	if compiled.err != nil {
		return false, compiled.err
	}
	out, _, err := compiled.prg.Eval(resultActivation{result: result})
	if err != nil {
		return false, fmt.Errorf("eval: %w", err)
	}
	b, ok := out.Value().(bool)
	if !ok {
		return false, fmt.Errorf("expression returned %T, want bool", out.Value())
	}
	return b, nil
}
