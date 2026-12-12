// Package analysis provides analysis checks for pipeline verification gates.
package analysis

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

// Result holds the outcome of a single analysis check.
type Result struct {
	Name     string
	Type     string
	Passed   bool
	Message  string
	Detail   string
	Evidence *TypedEvidence
}

// CELAnalyzer runs analysis checks against Kubernetes resources and HTTP endpoints.
type CELAnalyzer struct {
	K8sClient  kubernetes.Interface
	Namespace  string
	RESTConfig *rest.Config
	HTTPClient *http.Client
	Now        func() time.Time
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
	}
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
			var r Result
			switch c.Type {
			case "http":
				r = a.runHTTPCheck(gCtx, c)
			case "podMetrics":
				r = a.runPodMetricsCheck(gCtx, c, namespace)
			case "prometheus":
				r = a.runPrometheusCheck(gCtx, c)
			default:
				r = Result{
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
	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // best-effort body close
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
	if check.PodSelector == "" {
		return Result{
			Passed:  false,
			Message: "podMetrics check requires podSelector",
			Evidence: &TypedEvidence{
				Metric:           check.Metric,
				Outcome:          OutcomeError,
				Eligible:         false,
				IneligibleReason: "podMetrics check requires podSelector",
				ObservedAt:       now,
			},
		}
	}
	if namespace == "" {
		return Result{
			Passed:  false,
			Message: "podMetrics check requires a namespace",
			Evidence: &TypedEvidence{
				Metric:           check.Metric,
				Source:           "pods:" + check.PodSelector,
				Outcome:          OutcomeError,
				Eligible:         false,
				IneligibleReason: "podMetrics check requires a namespace",
				ObservedAt:       now,
			},
		}
	}
	threshold, err := strconv.ParseFloat(check.Threshold, 64)
	if err != nil {
		return Result{
			Passed:  false,
			Message: fmt.Sprintf("invalid pod metric threshold %q: %v", check.Threshold, err),
			Evidence: &TypedEvidence{
				Metric:           check.Metric,
				Source:           "pods:" + check.PodSelector,
				Outcome:          OutcomeError,
				Eligible:         false,
				IneligibleReason: fmt.Sprintf("invalid pod metric threshold %q", check.Threshold),
				ObservedAt:       now,
			},
		}
	}
	// TODO: check.WindowSeconds is parsed but not yet wired into the pod
	// metric checks below — restartRate/errorRate currently evaluate the
	// unfiltered pod event history.
	switch check.Metric {
	case "restartRate":
		return a.checkRestartRate(ctx, check.PodSelector, namespace, threshold)
	case "errorRate":
		return a.checkPodStatusRate(ctx, check.PodSelector, namespace, threshold)
	case "latencyP99":
		return Result{
			Passed:  false,
			Message: "latencyP99 requires a metrics backend; none is configured — failing closed",
			Detail:  "metric=latencyP99 threshold=" + check.Threshold,
			Evidence: &TypedEvidence{
				Metric:            "latencyP99",
				Unit:              "ms",
				ThresholdOperator: "<=",
				ThresholdValue:    float64Ptr(threshold),
				Source:            "pods:" + check.PodSelector,
				Outcome:           OutcomeMissing,
				Eligible:          false,
				IneligibleReason:  "metrics backend is not configured for latencyP99",
				ObservedAt:        now,
			},
		}
	default:
		return Result{
			Passed:  false,
			Message: "unknown pod metric: " + check.Metric,
			Evidence: &TypedEvidence{
				Metric:           check.Metric,
				Source:           "pods:" + check.PodSelector,
				Outcome:          OutcomeError,
				Eligible:         false,
				IneligibleReason: "unknown pod metric: " + check.Metric,
				ObservedAt:       now,
			},
		}
	}
}

func (a *CELAnalyzer) checkRestartRate(ctx context.Context, podSelector, namespace string, threshold float64) Result {
	now := a.now()
	source := "pods:" + podSelector
	pods, err := a.K8sClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: podSelector,
	})
	if err != nil {
		return Result{
			Passed:  false,
			Message: fmt.Sprintf("failed to list pods: %v", err),
			Evidence: &TypedEvidence{
				Metric:            "restartRate",
				Unit:              "restarts/pod",
				ThresholdOperator: "<=",
				ThresholdValue:    float64Ptr(threshold),
				Source:            source,
				Outcome:           OutcomeError,
				Eligible:          false,
				IneligibleReason:  fmt.Sprintf("failed to list pods: %v", err),
				ObservedAt:        now,
			},
		}
	}

	if len(pods.Items) == 0 {
		return Result{
			Passed:  false,
			Message: fmt.Sprintf("no pods matched selector %q in namespace %q", podSelector, namespace),
			Evidence: &TypedEvidence{
				Metric:            "restartRate",
				Unit:              "restarts/pod",
				ThresholdOperator: "<=",
				ThresholdValue:    float64Ptr(threshold),
				Samples:           0,
				CoveragePercent:   float64Ptr(0),
				Source:            source,
				Outcome:           OutcomeMissing,
				Eligible:          false,
				IneligibleReason:  fmt.Sprintf("no pods matched selector %q", podSelector),
				ObservedAt:        now,
			},
		}
	}

	var totalRestarts int32
	for i := range pods.Items {
		for j := range pods.Items[i].Status.ContainerStatuses {
			totalRestarts += pods.Items[i].Status.ContainerStatuses[j].RestartCount
		}
	}

	avgRestarts := float64(totalRestarts) / float64(len(pods.Items))
	passed := avgRestarts <= threshold
	outcome := OutcomeFail
	if passed {
		outcome = OutcomePass
	}

	return Result{
		Passed:  passed,
		Message: fmt.Sprintf("restart rate: %.1f restarts/pod (threshold %.1f)", avgRestarts, threshold),
		Detail:  fmt.Sprintf("pods=%d totalRestarts=%d", len(pods.Items), totalRestarts),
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

func (a *CELAnalyzer) checkPodStatusRate(ctx context.Context, podSelector, namespace string, threshold float64) Result {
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

	var failed, total int
	for i := range pods.Items {
		for j := range pods.Items[i].Status.ContainerStatuses {
			total++
			cs := pods.Items[i].Status.ContainerStatuses[j]
			if cs.State.Terminated != nil && cs.State.Terminated.ExitCode != 0 {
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

	return Result{
		Passed:  passed,
		Message: fmt.Sprintf("error rate: %.2f (threshold %.2f)", errorRate, threshold),
		Detail:  fmt.Sprintf("total=%d failed=%d", total, failed),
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
