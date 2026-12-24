package analysis

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/testutil"
)

func TestPodMetrics_WindowSecondsFiltersStaleFailures(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	staleTime := metav1.NewTime(now.Add(-2 * time.Hour))
	recentTime := metav1.NewTime(now.Add(-2 * time.Minute))

	clientset := fake.NewClientset(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "api-stale",
				Namespace: "prod",
				Labels:    map[string]string{"app": "api"},
			},
			Status: corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{{
					Name:         "server",
					RestartCount: 5,
					LastTerminationState: corev1.ContainerState{
						Terminated: &corev1.ContainerStateTerminated{ExitCode: 137, FinishedAt: staleTime},
					},
					State: corev1.ContainerState{
						Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, FinishedAt: staleTime},
					},
				}},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "api-recent",
				Namespace: "prod",
				Labels:    map[string]string{"app": "api"},
			},
			Status: corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{{
					Name:         "server",
					RestartCount: 1,
					LastTerminationState: corev1.ContainerState{
						Terminated: &corev1.ContainerStateTerminated{ExitCode: 137, FinishedAt: recentTime},
					},
					State: corev1.ContainerState{
						Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, FinishedAt: recentTime},
					},
				}},
			},
		},
	)

	a := NewCELAnalyzer(clientset, "prod", nil, nil)
	a.Now = func() time.Time { return now }

	// With a 300s window, only api-recent's 1 restart counts across 2 pods (0.5 <= 1.0 -> PASS),
	// whereas unfiltered (WindowSeconds=0) counts all 6 restarts (3.0 > 1.0 -> FAIL).
	windowed := a.RunChecks(context.Background(), "prod", []pipelinesv1alpha1.AnalysisCheck{
		{Name: "windowed-restarts", Type: "podMetrics", Metric: "restartRate", PodSelector: "app=api", Threshold: "1.0", WindowSeconds: 300},
		{Name: "unfiltered-restarts", Type: "podMetrics", Metric: "restartRate", PodSelector: "app=api", Threshold: "1.0"},
		{Name: "windowed-errors", Type: "podMetrics", Metric: "errorRate", PodSelector: "app=api", Threshold: "0.5", WindowSeconds: 300},
		{Name: "unfiltered-errors", Type: "podMetrics", Metric: "errorRate", PodSelector: "app=api", Threshold: "0.5"},
	})
	require.Len(t, windowed, 4)

	require.True(t, windowed[0].Passed, "stale restart outside 300s window must not fail canary")
	require.InDelta(t, 0.5, *windowed[0].Evidence.ObservedValue, 1e-9)
	require.Contains(t, windowed[0].Detail, "window=300s")

	require.False(t, windowed[1].Passed, "unfiltered check retains full restart count")
	require.InDelta(t, 3.0, *windowed[1].Evidence.ObservedValue, 1e-9)

	require.True(t, windowed[2].Passed, "stale terminated failure outside 300s window must not count")
	require.InDelta(t, 0.5, *windowed[2].Evidence.ObservedValue, 1e-9)

	require.False(t, windowed[3].Passed, "unfiltered errorRate counts both terminated containers (1.0 > 0.5)")
	require.InDelta(t, 1.0, *windowed[3].Evidence.ObservedValue, 1e-9)
}

func TestCELAnalyzer_RegisterCustomCheckType(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	a := NewCELAnalyzer(nil, "prod", nil, nil)
	a.Now = func() time.Time { return now }

	a.RegisterCheckType("sloBurn", func(_ context.Context, ns string, check *pipelinesv1alpha1.AnalysisCheck) Result {
		return Result{
			Passed:  true,
			Message: "SLO burn within budget in " + ns,
			Evidence: &TypedEvidence{
				Metric:     check.Metric,
				Outcome:    OutcomePass,
				Eligible:   true,
				ObservedAt: now,
			},
		}
	})

	// Exercise concurrent custom check dispatch + registration under -race.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := a.RunChecks(context.Background(), "prod", []pipelinesv1alpha1.AnalysisCheck{
				{Name: "burn-gate", Type: "sloBurn", Metric: "burn_1h"},
			})
			require.Len(t, res, 1)
			require.True(t, res[0].Passed)
			require.Equal(t, "burn-gate", res[0].Name)
			require.Equal(t, "sloBurn", res[0].Type)
			require.Equal(t, OutcomePass, res[0].Evidence.Outcome)
		}()
	}
	wg.Wait()
}

func TestPrometheusCheck_RejectsOversizedResponse(t *testing.T) {
	t.Parallel()
	oversized := strings.Repeat(" ", maxPromResponseBytes+64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(oversized))
	}))
	t.Cleanup(srv.Close)

	a := NewCELAnalyzer(nil, "prod", nil, srv.Client())
	res := a.RunChecks(context.Background(), "prod", []pipelinesv1alpha1.AnalysisCheck{
		{Name: "huge-vector", Type: "prometheus", Address: srv.URL, Query: "up"},
	})
	require.Len(t, res, 1)
	require.False(t, res[0].Passed)
	require.Contains(t, res[0].Message, "exceeded")
}

func TestEvalCondition_CachedCEL_AllocRegression(t *testing.T) {
	testutil.SkipIfRace(t, "allocation counts are not stable under -race instrumentation")
	expr := "result[0].value < 0.05 && size(result) > 0"
	samples := []any{map[string]any{"metric": map[string]string{"service": "api"}, "value": 0.012}}

	// Warm expression compilation cache.
	ok, err := evalCondition(expr, samples)
	require.NoError(t, err)
	require.True(t, ok)

	testutil.AssertMaxAllocs(t, 50, 12, "cached Prometheus CEL evalCondition", func() {
		matched, evalErr := evalCondition(expr, samples)
		if evalErr != nil || !matched {
			t.Fatalf("unexpected eval result: matched=%v err=%v", matched, evalErr)
		}
	})
}

func BenchmarkEvalCondition_Prometheus(b *testing.B) {
	expr := "result[0].value < 0.05 && size(result) > 0"
	samples := []any{map[string]any{"metric": map[string]string{"service": "api"}, "value": 0.012}}
	ok, err := evalCondition(expr, samples)
	if err != nil || !ok {
		b.Fatalf("warmup failed: ok=%v err=%v", ok, err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		matched, evalErr := evalCondition(expr, samples)
		if evalErr != nil || !matched {
			b.Fatalf("unexpected eval result: matched=%v err=%v", matched, evalErr)
		}
	}
}
