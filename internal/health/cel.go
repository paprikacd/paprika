// Package health provides CEL-based health evaluation with HTTP probe support.
package health

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/cel-go/cel"
	celast "github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/types/ref"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

const (
	maxHealthProbeBodyBytes = 64 * 1024
	healthProgramCacheMax   = 512
)

type compiledHealthExpr struct {
	prg          cel.Program
	usesApp      bool
	usesStatus   bool
	usesHTTP     bool
	usesHTTPJSON bool
	errMsg       string
}

type healthExprUsage struct {
	usesApp      bool
	usesStatus   bool
	usesHTTP     bool
	usesHTTPJSON bool
}

var (
	healthEnvOnce sync.Once
	healthEnvInst *cel.Env
	healthEnvErr  error

	defaultProbeClientOnce sync.Once
	defaultProbeClientInst *http.Client

	healthProgramCacheMu sync.RWMutex
	healthProgramCache   = make(map[string]*compiledHealthExpr, 64)
)

func sharedHealthCELEnv() (*cel.Env, error) {
	healthEnvOnce.Do(func() {
		env, err := cel.NewEnv(
			cel.Variable("app", cel.AnyType),
			cel.Variable("status", cel.AnyType),
			cel.Variable("http", cel.AnyType),
		)
		if err != nil {
			healthEnvErr = fmt.Errorf("create health CEL environment: %w", err)
			return
		}
		healthEnvInst = env
	})
	return healthEnvInst, healthEnvErr
}

func sharedDefaultProbeClient() *http.Client {
	defaultProbeClientOnce.Do(func() {
		defaultProbeClientInst = &http.Client{
			Transport: otelhttp.NewTransport(http.DefaultTransport),
		}
	})
	return defaultProbeClientInst
}

// CELEvaluator evaluates CEL expressions for health checks.
type CELEvaluator struct {
	httpClient *http.Client
}

// NewCELEvaluator creates a new CEL health evaluator.
func NewCELEvaluator() *CELEvaluator {
	return &CELEvaluator{
		httpClient: &http.Client{
			Transport: otelhttp.NewTransport(http.DefaultTransport),
		},
	}
}

func (e *CELEvaluator) probeClient() *http.Client {
	if e != nil && e.httpClient != nil {
		return e.httpClient
	}
	return sharedDefaultProbeClient()
}

// HTTPResult contains the result of an HTTP probe.
type HTTPResult struct {
	Reason     string            `json:"-"`
	StatusCode int               `json:"statusCode"`
	Body       string            `json:"body"`
	Headers    map[string]string `json:"headers"`
}

// EvalResult contains the result of a health check evaluation.
type EvalResult struct {
	Name       string
	Status     paprikav1.HealthStatus
	Message    string
	HTTPResult *HTTPResult
}

// Evaluate runs a health check and returns the result.
func (e *CELEvaluator) Evaluate(ctx context.Context, check paprikav1.HealthCheck, app *paprikav1.Application) EvalResult {
	result := EvalResult{Name: check.Name}

	var httpResult *HTTPResult
	if check.HTTPProbe != nil {
		httpResult = e.doHTTPProbe(ctx, check.HTTPProbe)
		result.HTTPResult = httpResult
		if httpResult.Reason != "" {
			result.Status = paprikav1.HealthDegraded
			result.Message = httpResult.Body
			return result
		}
	}

	status, message := e.evalExpression(check.Expression, app, httpResult)
	result.Status = status
	result.Message = message

	return result
}

// doHTTPProbe executes an HTTP probe and returns the result.
func (e *CELEvaluator) doHTTPProbe(ctx context.Context, probe *paprikav1.HTTPProbe) *HTTPResult {
	timeout := time.Duration(probe.Timeout) * time.Second
	if timeout == 0 {
		timeout = 5 * time.Second
	}

	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	method := strings.ToUpper(probe.Method)
	if method == "" {
		method = http.MethodGet
	}

	var body io.Reader
	if probe.Body != "" {
		body = strings.NewReader(probe.Body)
	}

	req, err := http.NewRequestWithContext(probeCtx, method, probe.URL, body)
	if err != nil {
		return &HTTPResult{Reason: "InvalidRequest", Body: "The HTTP probe request could not be constructed."}
	}

	for k, v := range probe.Headers {
		req.Header.Set(k, v)
	}

	resp, err := e.probeClient().Do(req)
	if err != nil {
		return probeTransportFailure(err)
	}
	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // best-effort body close

	return readProbeResponse(resp)
}

func readProbeResponse(resp *http.Response) *HTTPResult {
	respBody, err := readBoundedProbeBody(resp.Body, resp.ContentLength)
	if len(respBody) > maxHealthProbeBodyBytes {
		return &HTTPResult{StatusCode: resp.StatusCode, Reason: "ResponseTooLarge", Body: "Health response exceeds 64 KiB."}
	}
	headers := make(map[string]string, len(resp.Header))
	for k, v := range resp.Header {
		if len(v) > 0 {
			headers[k] = v[0]
		}
	}
	if err != nil {
		return &HTTPResult{StatusCode: resp.StatusCode, Reason: "ResponseReadError", Body: "The HTTP response body could not be read completely."}
	}

	return &HTTPResult{
		StatusCode: resp.StatusCode,
		Body:       string(respBody),
		Headers:    headers,
	}
}

func readBoundedProbeBody(body io.Reader, contentLength int64) ([]byte, error) {
	limit := int64(maxHealthProbeBodyBytes + 1)
	if contentLength > 0 && contentLength <= maxHealthProbeBodyBytes {
		var buf bytes.Buffer
		buf.Grow(int(contentLength))
		_, err := io.Copy(&buf, io.LimitReader(body, limit))
		if err != nil {
			return buf.Bytes(), fmt.Errorf("read probe response body: %w", err)
		}
		return buf.Bytes(), nil
	}
	data, err := io.ReadAll(io.LimitReader(body, limit))
	if err != nil {
		return data, fmt.Errorf("read probe response body: %w", err)
	}
	return data, nil
}

func compileHealthExpr(expr string) *compiledHealthExpr {
	healthProgramCacheMu.RLock()
	cached, ok := healthProgramCache[expr]
	healthProgramCacheMu.RUnlock()
	if ok {
		return cached
	}

	compiled := buildCompiledHealthExpr(expr)

	healthProgramCacheMu.Lock()
	if len(healthProgramCache) >= healthProgramCacheMax {
		healthProgramCache = make(map[string]*compiledHealthExpr, 64)
	}
	healthProgramCache[expr] = compiled
	healthProgramCacheMu.Unlock()
	return compiled
}

func buildCompiledHealthExpr(expr string) *compiledHealthExpr {
	env, err := sharedHealthCELEnv()
	if err != nil {
		return &compiledHealthExpr{errMsg: fmt.Sprintf("env error: %s", err)}
	}
	ast, iss := env.Compile(expr)
	if iss != nil {
		return &compiledHealthExpr{errMsg: fmt.Sprintf("compile error: %s", iss.Err())}
	}
	prg, err := env.Program(ast)
	if err != nil {
		return &compiledHealthExpr{errMsg: fmt.Sprintf("program error: %s", err)}
	}
	var usage healthExprUsage
	if native := ast.NativeRep(); native != nil {
		walkHealthExprUsage(native.Expr(), &usage)
	} else {
		usage = healthExprUsage{usesApp: true, usesStatus: true, usesHTTP: true, usesHTTPJSON: true}
	}
	return &compiledHealthExpr{
		prg:          prg,
		usesApp:      usage.usesApp,
		usesStatus:   usage.usesStatus,
		usesHTTP:     usage.usesHTTP,
		usesHTTPJSON: usage.usesHTTPJSON,
	}
}

// walkHealthExprUsage inspects a checked CEL AST to determine which top-level
// activation variables (app, status, http, http.json/bodyJson) the expression
// references. Any non-select usage of "http" conservatively marks usesHTTPJSON.
func walkHealthExprUsage(e celast.Expr, usage *healthExprUsage) {
	if e == nil {
		return
	}
	switch e.Kind() {
	case celast.IdentKind:
		recordIdentUsage(e.AsIdent(), usage)
	case celast.SelectKind:
		walkSelectUsage(e.AsSelect(), usage)
	case celast.CallKind:
		walkCallUsage(e.AsCall(), usage)
	case celast.ListKind:
		for _, elem := range e.AsList().Elements() {
			walkHealthExprUsage(elem, usage)
		}
	case celast.MapKind, celast.StructKind, celast.ComprehensionKind:
		walkCompositeUsage(e, usage)
	case celast.LiteralKind, celast.UnspecifiedExprKind:
	}
}

func recordIdentUsage(name string, usage *healthExprUsage) {
	switch name {
	case "app":
		usage.usesApp = true
	case "status":
		usage.usesStatus = true
	case "http":
		usage.usesHTTP = true
		usage.usesHTTPJSON = true
	}
}

func walkSelectUsage(sel celast.SelectExpr, usage *healthExprUsage) {
	op := sel.Operand()
	if op != nil && op.Kind() == celast.IdentKind && op.AsIdent() == "http" {
		usage.usesHTTP = true
		switch sel.FieldName() {
		case "statusCode", "body", "headers":
		default:
			usage.usesHTTPJSON = true
		}
		return
	}
	walkHealthExprUsage(op, usage)
}

func walkCallUsage(call celast.CallExpr, usage *healthExprUsage) {
	if call.IsMemberFunction() {
		walkHealthExprUsage(call.Target(), usage)
	}
	for _, arg := range call.Args() {
		walkHealthExprUsage(arg, usage)
	}
}

func walkCompositeUsage(e celast.Expr, usage *healthExprUsage) {
	switch e.Kind() {
	case celast.MapKind:
		for _, entry := range e.AsMap().Entries() {
			me := entry.AsMapEntry()
			walkHealthExprUsage(me.Key(), usage)
			walkHealthExprUsage(me.Value(), usage)
		}
	case celast.StructKind:
		for _, field := range e.AsStruct().Fields() {
			walkHealthExprUsage(field.AsStructField().Value(), usage)
		}
	case celast.ComprehensionKind:
		comp := e.AsComprehension()
		walkHealthExprUsage(comp.IterRange(), usage)
		walkHealthExprUsage(comp.AccuInit(), usage)
		walkHealthExprUsage(comp.LoopCondition(), usage)
		walkHealthExprUsage(comp.LoopStep(), usage)
		walkHealthExprUsage(comp.Result(), usage)
	case celast.IdentKind, celast.SelectKind, celast.CallKind, celast.ListKind, celast.LiteralKind, celast.UnspecifiedExprKind:
	}
}

// evalExpression evaluates a CEL expression and returns the health status.
func (e *CELEvaluator) evalExpression(expr string, app *paprikav1.Application, httpResult *HTTPResult) (status paprikav1.HealthStatus, message string) {
	compiled := compileHealthExpr(expr)
	if compiled.errMsg != "" {
		return paprikav1.HealthUnknown, compiled.errMsg
	}

	vars := make(map[string]interface{}, 3)
	if compiled.usesApp && app != nil {
		vars["app"] = structToMap(app.Spec)
	}
	if compiled.usesStatus && app != nil {
		vars["status"] = structToMap(app.Status)
	}
	if compiled.usesHTTP && httpResult != nil {
		httpVars := map[string]interface{}{
			"statusCode": httpResult.StatusCode,
			"body":       httpResult.Body,
			"headers":    httpResult.Headers,
		}
		if compiled.usesHTTPJSON {
			bodyJSON := parseJSONBody(httpResult.Body)
			httpVars["bodyJson"] = bodyJSON
			httpVars["json"] = bodyJSON
		}
		vars["http"] = httpVars
	}

	out, _, err := compiled.prg.Eval(vars)
	if err != nil {
		return paprikav1.HealthUnknown, fmt.Sprintf("eval error: %s", err)
	}

	return interpretResult(out)
}

func parseJSONBody(body string) interface{} {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	var decoded interface{}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		return nil
	}
	return decoded
}

// interpretResult converts a CEL result value to a health status.
func interpretResult(out ref.Val) (status paprikav1.HealthStatus, message string) {
	val := out.Value()

	switch v := val.(type) {
	case bool:
		if v {
			return paprikav1.HealthHealthy, "check passed"
		}
		return paprikav1.HealthDegraded, "check failed"
	case string:
		switch paprikav1.HealthStatus(v) {
		case paprikav1.HealthHealthy:
			return paprikav1.HealthHealthy, v
		case paprikav1.HealthDegraded:
			return paprikav1.HealthDegraded, v
		case paprikav1.HealthProgressing:
			return paprikav1.HealthProgressing, v
		case paprikav1.HealthUnknown:
			return paprikav1.HealthUnknown, v
		default:
			return paprikav1.HealthUnknown, v
		}
	default:
		return paprikav1.HealthUnknown, fmt.Sprintf("unexpected result type: %T", val)
	}
}

// AggregateHealth computes the overall health from multiple check results.
func AggregateHealth(results []EvalResult) paprikav1.HealthStatus {
	if len(results) == 0 {
		return paprikav1.HealthUnknown
	}
	for _, r := range results {
		if r.Status == paprikav1.HealthDegraded {
			return paprikav1.HealthDegraded
		}
	}
	hasProgressing := false
	hasUnknown := false
	for _, r := range results {
		switch r.Status {
		case paprikav1.HealthHealthy, paprikav1.HealthDegraded:
		case paprikav1.HealthUnknown:
			hasUnknown = true
		case paprikav1.HealthProgressing:
			hasProgressing = true
		}
	}
	if hasUnknown {
		return paprikav1.HealthUnknown
	}
	if hasProgressing {
		return paprikav1.HealthProgressing
	}
	return paprikav1.HealthHealthy
}

// structToMap converts a struct to a map using JSON marshaling.
func structToMap(v interface{}) map[string]interface{} {
	if v == nil {
		return nil
	}

	if m, ok := v.(map[string]interface{}); ok {
		return m
	}

	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}

	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil
	}

	return result
}
