package analysis

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestTypedEvidence_PrometheusStalenessAndMinSamplesNeverPass(t *testing.T) {
	t.Parallel()

	fixedNow := time.Unix(1700000600, 0).UTC() // 600s after vectorBody timestamp 1700000000
	srv := promServer(t, vectorBody("0.002"), http.StatusOK)

	a := NewCELAnalyzer(nil, "default", nil, srv.Client())
	a.Now = func() time.Time { return fixedNow }

	t.Run("stale observation fails closed as Stale", func(t *testing.T) {
		res := a.RunChecks(context.Background(), "default", []pipelinesv1alpha1.AnalysisCheck{
			{
				Name:                "Error ratio",
				Type:                "prometheus",
				Address:             srv.URL,
				Query:               "error_rate",
				SuccessCondition:    "result[0].value < 0.01",
				Unit:                "%",
				MaxStalenessSeconds: ptr.To(int32(300)),
			},
		})
		require.Len(t, res, 1)
		require.False(t, res[0].Passed)
		require.NotNil(t, res[0].Evidence)
		require.Equal(t, OutcomeStale, res[0].Evidence.Outcome)
		require.False(t, res[0].Evidence.Eligible)
		require.NotNil(t, res[0].Evidence.FreshnessSeconds)
		require.Equal(t, int64(600), *res[0].Evidence.FreshnessSeconds)
		require.Equal(t, "%", res[0].Evidence.Unit)
		require.NotNil(t, res[0].Evidence.ObservedValue)
		require.InDelta(t, 0.002, *res[0].Evidence.ObservedValue, 1e-9)
	})

	t.Run("insufficient samples fail closed as Partial", func(t *testing.T) {
		res := a.RunChecks(context.Background(), "default", []pipelinesv1alpha1.AnalysisCheck{
			{
				Name:             "Latency p95",
				Type:             "prometheus",
				Address:          srv.URL,
				Query:            "latency_p95",
				SuccessCondition: "result[0].value < 0.01",
				Unit:             "ms",
				MinSamples:       ptr.To(int32(5)),
			},
		})
		require.Len(t, res, 1)
		require.False(t, res[0].Passed)
		require.NotNil(t, res[0].Evidence)
		require.Equal(t, OutcomePartial, res[0].Evidence.Outcome)
		require.False(t, res[0].Evidence.Eligible)
		require.Equal(t, int64(1), res[0].Evidence.Samples)
		require.Equal(t, int64(5), res[0].Evidence.MinSamples)
	})

	t.Run("fresh eligible observation passes with typed evidence", func(t *testing.T) {
		freshAnalyzer := NewCELAnalyzer(nil, "default", nil, srv.Client())
		freshAnalyzer.Now = func() time.Time { return time.Unix(1700000030, 0).UTC() }
		res := freshAnalyzer.RunChecks(context.Background(), "default", []pipelinesv1alpha1.AnalysisCheck{
			{
				Name:                "Error ratio",
				Type:                "prometheus",
				Address:             srv.URL,
				Query:               "error_rate",
				SuccessCondition:    "result[0].value < 0.01",
				Unit:                "%",
				MinSamples:          ptr.To(int32(1)),
				MaxStalenessSeconds: ptr.To(int32(60)),
				DryRun:              true,
			},
		})
		require.Len(t, res, 1)
		require.True(t, res[0].Passed)
		require.NotNil(t, res[0].Evidence)
		require.Equal(t, OutcomePass, res[0].Evidence.Outcome)
		require.True(t, res[0].Evidence.Eligible)
		require.True(t, res[0].Evidence.DryRun)
		require.Equal(t, int64(30), *res[0].Evidence.FreshnessSeconds)
	})
}

func TestTypedEvidence_PodMetricsAndHTTP(t *testing.T) {
	t.Parallel()

	fixedNow := time.Unix(1700001000, 0).UTC()
	clientset := fake.NewClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout-1",
			Namespace: "payments",
			Labels:    map[string]string{"app": "checkout"},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "app", RestartCount: 1},
			},
		},
	})
	a := NewCELAnalyzer(clientset, "payments", nil, nil)
	a.Now = func() time.Time { return fixedNow }

	results := a.RunChecks(context.Background(), "payments", []pipelinesv1alpha1.AnalysisCheck{
		{
			Name:        "Restart rate",
			Type:        "podMetrics",
			Metric:      "restartRate",
			PodSelector: "app=checkout",
			Threshold:   "2",
		},
		{
			Name:        "Missing pods",
			Type:        "podMetrics",
			Metric:      "errorRate",
			PodSelector: "app=absent",
			Threshold:   "0.01",
		},
		{
			Name:        "Latency p99",
			Type:        "podMetrics",
			Metric:      "latencyP99",
			PodSelector: "app=checkout",
			Threshold:   "300",
		},
	})
	require.Len(t, results, 3)

	require.True(t, results[0].Passed)
	require.Equal(t, OutcomePass, results[0].Evidence.Outcome)
	require.Equal(t, "restarts/pod", results[0].Evidence.Unit)
	require.Equal(t, "<=", results[0].Evidence.ThresholdOperator)
	require.InDelta(t, 2.0, *results[0].Evidence.ThresholdValue, 1e-9)
	require.InDelta(t, 1.0, *results[0].Evidence.ObservedValue, 1e-9)

	require.False(t, results[1].Passed)
	require.Equal(t, OutcomeMissing, results[1].Evidence.Outcome)
	require.False(t, results[1].Evidence.Eligible)

	require.False(t, results[2].Passed)
	require.Equal(t, OutcomeMissing, results[2].Evidence.Outcome)
	require.Equal(t, "ms", results[2].Evidence.Unit)
	require.False(t, results[2].Evidence.Eligible)
}
