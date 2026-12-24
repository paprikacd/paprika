// Package analysis provides analysis checks for pipeline verification gates.
package analysis

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

// CheckRunner evaluates a custom or built-in analysis check type.
type CheckRunner func(ctx context.Context, namespace string, check *pipelinesv1alpha1.AnalysisCheck) Result

// Result holds the outcome of a single analysis check.
type Result struct {
	Name     string
	Type     string
	Passed   bool
	Message  string
	Detail   string
	Evidence *TypedEvidence
}

type checkRunnerRegistry struct {
	mu      sync.RWMutex
	runners map[string]CheckRunner
}

// CELAnalyzer runs analysis checks against Kubernetes resources, HTTP endpoints,
// Prometheus, and any registered custom CheckRunner extensions.
// CELAnalyzer values are safe to shallow-copy when rebinding K8sClient or
// Namespace for a target cluster; copies share the same CheckRunner registry.
type CELAnalyzer struct {
	K8sClient  kubernetes.Interface
	Namespace  string
	RESTConfig *rest.Config
	HTTPClient *http.Client
	Now        func() time.Time

	registry *checkRunnerRegistry
}

// NewCELAnalyzer creates a new CELAnalyzer with the given Kubernetes client, config, and HTTP client.
// If httpClient is nil, http.DefaultClient is used.
func NewCELAnalyzer(k8sClient kubernetes.Interface, namespace string, config *rest.Config, httpClient *http.Client) *CELAnalyzer {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &CELAnalyzer{
		K8sClient:  k8sClient,
		Namespace:  namespace,
		RESTConfig: config,
		HTTPClient: httpClient,
		registry:   &checkRunnerRegistry{},
	}
}

// RegisterCheckType installs or replaces a pluggable CheckRunner for checkType.
// Custom runners take precedence over built-in check types of the same name.
func (a *CELAnalyzer) RegisterCheckType(checkType string, runner CheckRunner) {
	if a == nil || strings.TrimSpace(checkType) == "" || runner == nil {
		return
	}
	if a.registry == nil {
		a.registry = &checkRunnerRegistry{}
	}
	a.registry.mu.Lock()
	defer a.registry.mu.Unlock()
	if a.registry.runners == nil {
		a.registry.runners = make(map[string]CheckRunner)
	}
	a.registry.runners[checkType] = runner
}

func (a *CELAnalyzer) customRunner(checkType string) CheckRunner {
	if a == nil || a.registry == nil {
		return nil
	}
	a.registry.mu.RLock()
	runner := a.registry.runners[checkType]
	a.registry.mu.RUnlock()
	return runner
}

// RunChecks executes all specified analysis checks concurrently and returns their results.
// namespace is the namespace of the resource under analysis; podMetrics
// checks list pods there.
func (a *CELAnalyzer) RunChecks(ctx context.Context, namespace string, checks []pipelinesv1alpha1.AnalysisCheck) []Result {
	results := make([]Result, len(checks))
	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(8)

	for i := range checks {
		idx := i
		c := &checks[i]
		g.Go(func() error {
			r := a.dispatchCheck(gCtx, namespace, c)
			r = applyEligibilityBounds(&r, c, a.now())
			r.Name = c.Name
			r.Type = c.Type
			results[idx] = r
			return nil
		})
	}
	//nolint:errcheck // all goroutines return nil; the only possible error is context cancellation
	_ = g.Wait()
	return results
}

func (a *CELAnalyzer) dispatchCheck(ctx context.Context, namespace string, c *pipelinesv1alpha1.AnalysisCheck) Result {
	if runner := a.customRunner(c.Type); runner != nil {
		return runner(ctx, namespace, c)
	}
	switch c.Type {
	case "http":
		return a.runHTTPCheck(ctx, c)
	case "podMetrics":
		return a.runPodMetricsCheck(ctx, c, namespace)
	case "prometheus":
		return a.runPrometheusCheck(ctx, c)
	default:
		return Result{
			Passed:  false,
			Message: "unknown check type: " + c.Type,
			Evidence: &TypedEvidence{
				Outcome:          OutcomeError,
				Eligible:         false,
				IneligibleReason: "unknown check type: " + c.Type,
				ObservedAt:       a.now(),
			},
		}
	}
}

func (a *CELAnalyzer) runHTTPCheck(ctx context.Context, check *pipelinesv1alpha1.AnalysisCheck) Result {
	now := a.now()
	count := check.RequestCount
	if count <= 0 {
		count = 5
	}
	timeout := check.TimeoutSeconds
	if timeout <= 0 {
		timeout = 5
	}

	threshold := 100.0
	if check.SuccessThreshold != "" {
		raw := strings.TrimSuffix(strings.TrimSpace(check.SuccessThreshold), "%")
		t, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return Result{
				Passed:  false,
				Message: fmt.Sprintf("invalid success threshold %q: %v", check.SuccessThreshold, err),
				Evidence: &TypedEvidence{
					Metric:           "http_success_rate",
					Unit:             "%",
					Source:           check.URL,
					Outcome:          OutcomeError,
					Eligible:         false,
					IneligibleReason: fmt.Sprintf("invalid success threshold %q", check.SuccessThreshold),
					ObservedAt:       now,
				},
			}
		}
		threshold = t
	}

	transport := http.DefaultTransport
	if a.HTTPClient != nil && a.HTTPClient.Transport != nil {
		transport = a.HTTPClient.Transport
	}
	client := &http.Client{Timeout: time.Duration(timeout) * time.Second, Transport: transport}
	successes, failures := a.executeHTTPChecks(ctx, client, check, count)

	return a.buildHTTPResult(check.URL, successes, failures, count, threshold)
}

func (a *CELAnalyzer) executeHTTPChecks(ctx context.Context, client *http.Client, check *pipelinesv1alpha1.AnalysisCheck, count int) (successes, failures int) {
	for i := 0; i < count; i++ {
		if a.executeSingleHTTPCheck(ctx, client, check) {
			successes++
		} else {
			failures++
		}
	}
	return successes, failures
}

func (a *CELAnalyzer) executeSingleHTTPCheck(ctx context.Context, client *http.Client, check *pipelinesv1alpha1.AnalysisCheck) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, check.URL, http.NoBody)
	if err != nil {
		return false
	}
	for k, v := range check.HTTPHeaders {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer func() {
		// Drain bounded response body so HTTP/1.1 keep-alive connections are reused across probes.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) //nolint:errcheck // best-effort keep-alive drain
		_ = resp.Body.Close()                                       //nolint:errcheck // best-effort body close
	}()
	return resp.StatusCode >= 200 && resp.StatusCode < 400
}

func (a *CELAnalyzer) buildHTTPResult(url string, successes, failures, count int, threshold float64) Result {
	now := a.now()
	attempted := successes + failures
	successRate := float64(0)
	if attempted > 0 {
		successRate = float64(successes) / float64(attempted) * 100
	}
	coverage := float64(0)
	if count > 0 {
		coverage = float64(attempted) / float64(count) * 100
	}
	passed := attempted > 0 && successRate >= threshold
	outcome := OutcomeFail
	if attempted == 0 {
		outcome = OutcomeMissing
	} else if passed {
		outcome = OutcomePass
	}
	return Result{
		Passed:  passed,
		Message: fmt.Sprintf("HTTP check: %d/%d succeeded (%.0f%%, threshold %.0f%%)", successes, count, successRate, threshold),
		Detail:  fmt.Sprintf("url=%s successes=%d failures=%d", url, successes, failures),
		Evidence: &TypedEvidence{
			Metric:            "http_success_rate",
			Unit:              "%",
			ThresholdOperator: ">=",
			ThresholdValue:    float64Ptr(threshold),
			ObservedValue:     float64Ptr(successRate),
			Samples:           int64(attempted),
			Failures:          int64(failures),
			CoveragePercent:   float64Ptr(coverage),
			Source:            url,
			Outcome:           outcome,
			Eligible:          attempted > 0,
			ObservedAt:        now,
		},
	}
}

func (a *CELAnalyzer) runPodMetricsCheck(ctx context.Context, check *pipelinesv1alpha1.AnalysisCheck, namespace string) Result {
	now := a.now()
	source := "pods:" + check.PodSelector
	if check.PodSelector == "" {
		return podMetricErrorResult(check.Metric, "", "", OutcomeError, "podMetrics check requires podSelector", "podMetrics check requires podSelector", now)
	}
	if namespace == "" {
		return podMetricErrorResult(check.Metric, "", source, OutcomeError, "podMetrics check requires a namespace", "podMetrics check requires a namespace", now)
	}
	threshold, err := strconv.ParseFloat(check.Threshold, 64)
	if err != nil {
		msg := fmt.Sprintf("invalid pod metric threshold %q: %v", check.Threshold, err)
		return podMetricErrorResult(check.Metric, "", source, OutcomeError, msg, fmt.Sprintf("invalid pod metric threshold %q", check.Threshold), now)
	}
	switch check.Metric {
	case "restartRate":
		return a.checkRestartRate(ctx, check.PodSelector, namespace, threshold, check.WindowSeconds)
	case "errorRate":
		return a.checkPodStatusRate(ctx, check.PodSelector, namespace, threshold, check.WindowSeconds)
	case "latencyP99":
		res := podMetricIneligibleResult("latencyP99", "ms", source, threshold, OutcomeMissing,
			"latencyP99 requires a metrics backend; none is configured — failing closed",
			"metrics backend is not configured for latencyP99", now)
		res.Evidence.CoveragePercent = nil
		res.Detail = "metric=latencyP99 threshold=" + check.Threshold
		return res
	default:
		return podMetricErrorResult(check.Metric, "", source, OutcomeError, "unknown pod metric: "+check.Metric, "unknown pod metric: "+check.Metric, now)
	}
}

func podMetricErrorResult(metric, unit, source, outcome, message, reason string, now time.Time) Result {
	return Result{
		Passed:  false,
		Message: message,
		Evidence: &TypedEvidence{
			Metric:           metric,
			Unit:             unit,
			Source:           source,
			Outcome:          outcome,
			Eligible:         false,
			IneligibleReason: reason,
			ObservedAt:       now,
		},
	}
}

func (a *CELAnalyzer) checkRestartRate(ctx context.Context, podSelector, namespace string, threshold float64, windowSeconds int) Result {
	now := a.now()
	source := "pods:" + podSelector
	pods, err := a.K8sClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: podSelector,
	})
	if err != nil {
		msg := fmt.Sprintf("failed to list pods: %v", err)
		return podMetricIneligibleResult("restartRate", "restarts/pod", source, threshold, OutcomeError, msg, msg, now)
	}
	if len(pods.Items) == 0 {
		msg := fmt.Sprintf("no pods matched selector %q in namespace %q", podSelector, namespace)
		return podMetricIneligibleResult("restartRate", "restarts/pod", source, threshold, OutcomeMissing, msg, fmt.Sprintf("no pods matched selector %q", podSelector), now)
	}

	cutoff := windowCutoff(now, windowSeconds)
	var totalRestarts int32
	for i := range pods.Items {
		for j := range pods.Items[i].Status.ContainerStatuses {
			totalRestarts += containerRestartsInWindow(&pods.Items[i].Status.ContainerStatuses[j], cutoff)
		}
	}

	avgRestarts := float64(totalRestarts) / float64(len(pods.Items))
	passed := avgRestarts <= threshold
	outcome := OutcomeFail
	if passed {
		outcome = OutcomePass
	}
	detail := fmt.Sprintf("pods=%d totalRestarts=%d", len(pods.Items), totalRestarts)
	if windowSeconds > 0 {
		detail += fmt.Sprintf(" window=%ds", windowSeconds)
	}

	return Result{
		Passed:  passed,
		Message: fmt.Sprintf("restart rate: %.1f restarts/pod (threshold %.1f)", avgRestarts, threshold),
		Detail:  detail,
		Evidence: &TypedEvidence{
			Metric:            "restartRate",
			Unit:              "restarts/pod",
			ThresholdOperator: "<=",
			ThresholdValue:    float64Ptr(threshold),
			ObservedValue:     float64Ptr(avgRestarts),
			Samples:           int64(len(pods.Items)),
			Failures:          int64(totalRestarts),
			CoveragePercent:   float64Ptr(100),
			Source:            source,
			Outcome:           outcome,
			Eligible:          true,
			ObservedAt:        now,
		},
	}
}

func windowCutoff(now time.Time, windowSeconds int) time.Time {
	if windowSeconds <= 0 {
		return time.Time{}
	}
	return now.Add(-time.Duration(windowSeconds) * time.Second)
}

func containerRestartsInWindow(cs *corev1.ContainerStatus, cutoff time.Time) int32 {
	if cs.RestartCount <= 0 {
		return 0
	}
	if !cutoff.IsZero() && cs.LastTerminationState.Terminated != nil && !cs.LastTerminationState.Terminated.FinishedAt.IsZero() {
		if cs.LastTerminationState.Terminated.FinishedAt.Time.Before(cutoff) {
			return 0
		}
	}
	return cs.RestartCount
}

func containerFailedInWindow(cs *corev1.ContainerStatus, cutoff time.Time) bool {
	if cs.State.Terminated == nil || cs.State.Terminated.ExitCode == 0 {
		return false
	}
	if !cutoff.IsZero() && !cs.State.Terminated.FinishedAt.IsZero() && cs.State.Terminated.FinishedAt.Time.Before(cutoff) {
		return false
	}
	return true
}

func podMetricIneligibleResult(metric, unit, source string, threshold float64, outcome, message, reason string, now time.Time) Result {
	return Result{
		Passed:  false,
		Message: message,
		Evidence: &TypedEvidence{
			Metric:            metric,
			Unit:              unit,
			ThresholdOperator: "<=",
			ThresholdValue:    float64Ptr(threshold),
			CoveragePercent:   float64Ptr(0),
			Source:            source,
			Outcome:           outcome,
			Eligible:          false,
			IneligibleReason:  reason,
			ObservedAt:        now,
		},
	}
}

func (a *CELAnalyzer) checkPodStatusRate(ctx context.Context, podSelector, namespace string, threshold float64, windowSeconds int) Result {
	now := a.now()
	source := "pods:" + podSelector
	pods, err := a.K8sClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: podSelector,
	})
	if err != nil {
		msg := fmt.Sprintf("failed to list pods: %v", err)
		return podMetricIneligibleResult("errorRate", "ratio", source, threshold, OutcomeError, msg, msg, now)
	}
	if len(pods.Items) == 0 {
		msg := fmt.Sprintf("no pods matched selector %q in namespace %q", podSelector, namespace)
		return podMetricIneligibleResult("errorRate", "ratio", source, threshold, OutcomeMissing, msg, fmt.Sprintf("no pods matched selector %q", podSelector), now)
	}

	cutoff := windowCutoff(now, windowSeconds)
	var failed, total int
	for i := range pods.Items {
		for j := range pods.Items[i].Status.ContainerStatuses {
			total++
			if containerFailedInWindow(&pods.Items[i].Status.ContainerStatuses[j], cutoff) {
				failed++
			}
		}
	}
	if total == 0 {
		res := podMetricIneligibleResult(
			"errorRate", "ratio", source, threshold, OutcomeMissing,
			fmt.Sprintf("no container statuses observed for selector %q", podSelector),
			"matched pods reported zero container statuses",
			now,
		)
		res.Detail = fmt.Sprintf("pods=%d total=0 failed=0", len(pods.Items))
		return res
	}

	errorRate := float64(failed) / float64(total)
	passed := errorRate <= threshold
	outcome := OutcomeFail
	if passed {
		outcome = OutcomePass
	}
	detail := fmt.Sprintf("total=%d failed=%d", total, failed)
	if windowSeconds > 0 {
		detail += fmt.Sprintf(" window=%ds", windowSeconds)
	}

	return Result{
		Passed:  passed,
		Message: fmt.Sprintf("error rate: %.2f (threshold %.2f)", errorRate, threshold),
		Detail:  detail,
		Evidence: &TypedEvidence{
			Metric:            "errorRate",
			Unit:              "ratio",
			ThresholdOperator: "<=",
			ThresholdValue:    float64Ptr(threshold),
			ObservedValue:     float64Ptr(errorRate),
			Samples:           int64(total),
			Failures:          int64(failed),
			CoveragePercent:   float64Ptr(100),
			Source:            source,
			Outcome:           outcome,
			Eligible:          true,
			ObservedAt:        now,
		},
	}
}
