package metrics

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestReadRuntimeFootprintAndOTelExport(t *testing.T) {
	t.Parallel()
	fp := ReadRuntimeFootprint()
	require.Greater(t, fp.HeapInuseBytes, uint64(0))
	require.Greater(t, fp.Goroutines, uint64(0))
	require.Greater(t, fp.GOMAXPROCSCount, uint64(0))
	require.GreaterOrEqual(t, fp.HeapPressure, 0.0)

	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })

	reg, err := RegisterRuntimeMetrics(mp.Meter("paprika-test"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = reg.Unregister() })

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))

	names := make(map[string]bool)
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			names[m.Name] = true
		}
	}
	for _, want := range []string{
		"paprika.runtime.heap.live",
		"paprika.runtime.heap.inuse",
		"paprika.runtime.heap.limit",
		"paprika.runtime.heap.pressure",
		"paprika.runtime.goroutines",
		"paprika.runtime.gc.cycles",
	} {
		require.True(t, names[want], "expected OTel runtime metric %s", want)
	}
}
