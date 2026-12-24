package metrics

import (
	"context"
	"fmt"
	"math"
	"runtime/metrics"
	"sync"

	"go.opentelemetry.io/otel/metric"
)

// RuntimeFootprint captures a zero-STW snapshot of the Go process's live heap,
// memory limit pressure, goroutines, GC cycles, and scheduler configuration
// using Go's runtime/metrics package.
type RuntimeFootprint struct {
	HeapLiveBytes   uint64  `json:"heapLiveBytes"`
	HeapInuseBytes  uint64  `json:"heapInuseBytes"`
	HeapLimitBytes  uint64  `json:"heapLimitBytes"`
	HeapPressure    float64 `json:"heapPressure"`
	Goroutines      uint64  `json:"goroutines"`
	GCCycles        uint64  `json:"gcCycles"`
	GOGCPercent     uint64  `json:"gogcPercent"`
	GOMAXPROCSCount uint64  `json:"gomaxprocs"`
}

const (
	metricRuntimeHeapLive   = "/gc/heap/live:bytes"
	metricRuntimeHeapInuse  = "/memory/classes/heap/objects:bytes"
	metricRuntimeHeapLimit  = "/gc/gomemlimit:bytes"
	metricRuntimeGoroutines = "/sched/goroutines:goroutines"
	metricRuntimeGCCycles   = "/gc/cycles/total:gc-cycles"
	metricRuntimeGOGC       = "/gc/gogc:percent"
	metricRuntimeGOMAXPROCS = "/sched/gomaxprocs:threads"
)

// ReadRuntimeFootprint reads live Go runtime memory and scheduler telemetry
// without triggering a stop-the-world ReadMemStats pause.
func ReadRuntimeFootprint() RuntimeFootprint {
	samples := [7]metrics.Sample{
		{Name: metricRuntimeHeapLive},
		{Name: metricRuntimeHeapInuse},
		{Name: metricRuntimeHeapLimit},
		{Name: metricRuntimeGoroutines},
		{Name: metricRuntimeGCCycles},
		{Name: metricRuntimeGOGC},
		{Name: metricRuntimeGOMAXPROCS},
	}
	metrics.Read(samples[:])

	fp := RuntimeFootprint{
		HeapLiveBytes:   sampleUint64(samples[0]),
		HeapInuseBytes:  sampleUint64(samples[1]),
		HeapLimitBytes:  sampleUint64(samples[2]),
		Goroutines:      sampleUint64(samples[3]),
		GCCycles:        sampleUint64(samples[4]),
		GOGCPercent:     sampleUint64(samples[5]),
		GOMAXPROCSCount: sampleUint64(samples[6]),
	}
	// Go reports math.MaxInt64 when GOMEMLIMIT is unset; normalize to 0 so
	// dashboards and pressure ratios stay well-defined.
	if fp.HeapLimitBytes == uint64(math.MaxInt64) {
		fp.HeapLimitBytes = 0
	}
	if fp.HeapLimitBytes > 0 {
		fp.HeapPressure = float64(fp.HeapLiveBytes) / float64(fp.HeapLimitBytes)
	}
	return fp
}

func sampleUint64(s metrics.Sample) uint64 {
	if s.Value.Kind() == metrics.KindUint64 {
		return s.Value.Uint64()
	}
	return 0
}

func clampInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

var defaultRuntimeMetricsOnce sync.Once

// RegisterRuntimeMetrics registers zero-STW Go runtime memory, pressure,
// goroutine, and GC observable gauges on m (defaulting to the global paprika
// OTel meter when m is nil).
func RegisterRuntimeMetrics(m metric.Meter) (metric.Registration, error) {
	if m == nil {
		m = meter
	}
	heapLive, err := m.Int64ObservableGauge("paprika.runtime.heap.live",
		metric.WithUnit("By"),
		metric.WithDescription("Live heap bytes retained after the most recent GC cycle"))
	if err != nil {
		return nil, fmt.Errorf("create paprika.runtime.heap.live gauge: %w", err)
	}
	heapInuse, err := m.Int64ObservableGauge("paprika.runtime.heap.inuse",
		metric.WithUnit("By"),
		metric.WithDescription("Heap bytes occupied by live and not-yet-freed objects"))
	if err != nil {
		return nil, fmt.Errorf("create paprika.runtime.heap.inuse gauge: %w", err)
	}
	heapLimit, err := m.Int64ObservableGauge("paprika.runtime.heap.limit",
		metric.WithUnit("By"),
		metric.WithDescription("Configured Go soft memory limit (GOMEMLIMIT) in bytes, or 0 when unset"))
	if err != nil {
		return nil, fmt.Errorf("create paprika.runtime.heap.limit gauge: %w", err)
	}
	heapPressure, err := m.Float64ObservableGauge("paprika.runtime.heap.pressure",
		metric.WithUnit("1"),
		metric.WithDescription("Ratio of live Go heap bytes to GOMEMLIMIT (0 when GOMEMLIMIT is unset)"))
	if err != nil {
		return nil, fmt.Errorf("create paprika.runtime.heap.pressure gauge: %w", err)
	}
	goroutines, err := m.Int64ObservableGauge("paprika.runtime.goroutines",
		metric.WithUnit("{goroutine}"),
		metric.WithDescription("Current number of live goroutines"))
	if err != nil {
		return nil, fmt.Errorf("create paprika.runtime.goroutines gauge: %w", err)
	}
	gcCycles, err := m.Int64ObservableGauge("paprika.runtime.gc.cycles",
		metric.WithUnit("{cycle}"),
		metric.WithDescription("Cumulative number of completed Go garbage collection cycles"))
	if err != nil {
		return nil, fmt.Errorf("create paprika.runtime.gc.cycles gauge: %w", err)
	}

	reg, err := m.RegisterCallback(func(_ context.Context, obs metric.Observer) error {
		fp := ReadRuntimeFootprint()
		obs.ObserveInt64(heapLive, clampInt64(fp.HeapLiveBytes))
		obs.ObserveInt64(heapInuse, clampInt64(fp.HeapInuseBytes))
		obs.ObserveInt64(heapLimit, clampInt64(fp.HeapLimitBytes))
		obs.ObserveFloat64(heapPressure, fp.HeapPressure)
		obs.ObserveInt64(goroutines, clampInt64(fp.Goroutines))
		obs.ObserveInt64(gcCycles, clampInt64(fp.GCCycles))
		return nil
	}, heapLive, heapInuse, heapLimit, heapPressure, goroutines, gcCycles)
	if err != nil {
		return nil, fmt.Errorf("register runtime metrics callback: %w", err)
	}
	return reg, nil
}
