package pipelines

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/metrics"
)

func TestRecordStepMetricsIfTerminal_RecordsOncePerTerminalTransition(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	prevProvider := otel.GetMeterProvider()
	otel.SetMeterProvider(provider)
	t.Cleanup(func() {
		otel.SetMeterProvider(prevProvider)
		_ = provider.Shutdown(context.Background())
	})

	// Bind fresh instruments against the test meter provider so assertions read
	// deterministic deltas independent of global provider init order.
	meter := provider.Meter("paprika")
	origExec := metrics.PipelineStepExecutions
	origDur := metrics.PipelineStepDuration
	execCounter, err := meter.Int64Counter("paprika.pipeline.step.executions")
	require.NoError(t, err)
	durHist, err := meter.Float64Histogram("paprika.pipeline.step.duration")
	require.NoError(t, err)
	metrics.PipelineStepExecutions = execCounter
	metrics.PipelineStepDuration = durHist
	t.Cleanup(func() {
		metrics.PipelineStepExecutions = origExec
		metrics.PipelineStepDuration = origDur
	})

	p := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{Name: "build-web", Namespace: "prod"},
	}
	started := metav1.NewTime(time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC))
	completed := metav1.NewTime(started.Add(12 * time.Second))

	// Non-terminal transition records nothing.
	recordStepMetricsIfTerminal(t.Context(), p, "", pipelinesv1alpha1.StepStatus{
		Name:      "test",
		Phase:     pipelinesv1alpha1.StepRunning,
		StartedAt: &started,
	})
	// First terminal transition records 1 execution + 12s duration.
	terminal := pipelinesv1alpha1.StepStatus{
		Name:        "test",
		Phase:       pipelinesv1alpha1.StepSucceeded,
		StartedAt:   &started,
		CompletedAt: &completed,
	}
	recordStepMetricsIfTerminal(t.Context(), p, pipelinesv1alpha1.StepRunning, terminal)
	// Repeated terminal status must not double-count.
	recordStepMetricsIfTerminal(t.Context(), p, pipelinesv1alpha1.StepSucceeded, terminal)

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(t.Context(), &rm))

	var execTotal int64
	var durCount uint64
	var durSum float64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			switch m.Name {
			case "paprika.pipeline.step.executions":
				sum, ok := m.Data.(metricdata.Sum[int64])
				require.True(t, ok)
				for _, dp := range sum.DataPoints {
					execTotal += dp.Value
				}
			case "paprika.pipeline.step.duration":
				hist, ok := m.Data.(metricdata.Histogram[float64])
				require.True(t, ok)
				for _, dp := range hist.DataPoints {
					durCount += dp.Count
					durSum += dp.Sum
				}
			}
		}
	}
	assert.Equal(t, int64(1), execTotal)
	assert.Equal(t, uint64(1), durCount)
	assert.InDelta(t, 12.0, durSum, 0.001)
}
