package sandboxes

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const sandboxMeterName = "paprika.sandboxes"

// TelemetrySnapshot holds deterministic atomic counters for tests and status reporting (#286).
type TelemetrySnapshot struct {
	ProvisionCount int64
	ExecCount      int64
	Retries        int64
	Orphans        int64
	QuotaDenials   int64
	CostMicros     int64
}

// Telemetry records OpenTelemetry SDK sandbox lifecycle, latency, orphan, quota, and cost metrics (#286).
type Telemetry struct {
	provisionDuration metric.Float64Histogram
	execDuration      metric.Float64Histogram
	retries           metric.Int64Counter
	orphans           metric.Int64Gauge
	heartbeatAge      metric.Float64Gauge
	quotaDenials      metric.Int64Counter
	costMicros        metric.Int64Counter

	provisionCount atomic.Int64
	execCount      atomic.Int64
	retryCount     atomic.Int64
	orphanCount    atomic.Int64
	denialCount    atomic.Int64
	costCount      atomic.Int64
}

// NewTelemetry constructs OTel SDK instruments for sandbox control-plane observability (#286).
// When meter is nil, it uses the global OpenTelemetry meter.
func NewTelemetry(meter metric.Meter) (*Telemetry, error) {
	if meter == nil {
		meter = otel.Meter(sandboxMeterName)
	}
	provDur, err := meter.Float64Histogram(
		"paprika.sandbox.provision.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of sandbox provisioning operations"),
	)
	if err != nil {
		return nil, fmt.Errorf("create provision duration histogram: %w", err)
	}
	execDur, err := meter.Float64Histogram(
		"paprika.sandbox.exec.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of sandbox command executions"),
	)
	if err != nil {
		return nil, fmt.Errorf("create exec duration histogram: %w", err)
	}
	retries, err := meter.Int64Counter(
		"paprika.sandbox.retries",
		metric.WithUnit("1"),
		metric.WithDescription("Number of retried sandbox lifecycle or execution operations"),
	)
	if err != nil {
		return nil, fmt.Errorf("create retries counter: %w", err)
	}
	orphans, err := meter.Int64Gauge(
		"paprika.sandbox.orphans",
		metric.WithUnit("{sandbox}"),
		metric.WithDescription("Orphaned external sandbox instances observed during sweep"),
	)
	if err != nil {
		return nil, fmt.Errorf("create orphans gauge: %w", err)
	}
	hbAge, err := meter.Float64Gauge(
		"paprika.sandbox.heartbeat.age",
		metric.WithUnit("s"),
		metric.WithDescription("Seconds since the last observed provider heartbeat for a sandbox"),
	)
	if err != nil {
		return nil, fmt.Errorf("create heartbeat age gauge: %w", err)
	}
	denials, err := meter.Int64Counter(
		"paprika.sandbox.quota.denials",
		metric.WithUnit("1"),
		metric.WithDescription("Number of sandbox admissions denied by AppProject policy or quota"),
	)
	if err != nil {
		return nil, fmt.Errorf("create quota denials counter: %w", err)
	}
	cost, err := meter.Int64Counter(
		"paprika.sandbox.cost.micros",
		metric.WithUnit("1"),
		metric.WithDescription("Observed sandbox spend increments in currency micro-units"),
	)
	if err != nil {
		return nil, fmt.Errorf("create cost micros counter: %w", err)
	}
	return &Telemetry{
		provisionDuration: provDur,
		execDuration:      execDur,
		retries:           retries,
		orphans:           orphans,
		heartbeatAge:      hbAge,
		quotaDenials:      denials,
		costMicros:        cost,
	}, nil
}

// RecordProvision records provisioning latency and increments the provision observation counter.
func (t *Telemetry) RecordProvision(ctx context.Context, adapter, outcome string, d time.Duration) {
	if t == nil {
		return
	}
	t.provisionCount.Add(1)
	t.provisionDuration.Record(ctx, d.Seconds(), metric.WithAttributes(
		attribute.String("adapter", adapter),
		attribute.String("outcome", outcome),
	))
}

// RecordExec records execution duration by adapter and final phase.
func (t *Telemetry) RecordExec(ctx context.Context, adapter, phase string, d time.Duration) {
	if t == nil {
		return
	}
	t.execCount.Add(1)
	t.execDuration.Record(ctx, d.Seconds(), metric.WithAttributes(
		attribute.String("adapter", adapter),
		attribute.String("phase", phase),
	))
}

// RecordRetry increments retry counts by controller operation.
func (t *Telemetry) RecordRetry(ctx context.Context, adapter, operation string) {
	if t == nil {
		return
	}
	t.retryCount.Add(1)
	t.retries.Add(ctx, 1, metric.WithAttributes(
		attribute.String("adapter", adapter),
		attribute.String("operation", operation),
	))
}

// RecordOrphans records the latest orphan sweep count for an adapter.
func (t *Telemetry) RecordOrphans(ctx context.Context, adapter string, count int64) {
	if t == nil {
		return
	}
	t.orphanCount.Store(count)
	t.orphans.Record(ctx, count, metric.WithAttributes(attribute.String("adapter", adapter)))
}

// RecordHeartbeatAge records the age of the last provider heartbeat in seconds.
func (t *Telemetry) RecordHeartbeatAge(ctx context.Context, adapter, project string, age time.Duration) {
	if t == nil {
		return
	}
	if age < 0 {
		age = 0
	}
	t.heartbeatAge.Record(ctx, age.Seconds(), metric.WithAttributes(
		attribute.String("adapter", adapter),
		attribute.String("project", project),
	))
}

// RecordQuotaDenial records an AppProject policy/quota/budget denial.
func (t *Telemetry) RecordQuotaDenial(ctx context.Context, project, reason string) {
	if t == nil {
		return
	}
	t.denialCount.Add(1)
	t.quotaDenials.Add(ctx, 1, metric.WithAttributes(
		attribute.String("project", project),
		attribute.String("reason", reason),
	))
}

// RecordCostMicros records observed incremental sandbox spend in micro-units.
func (t *Telemetry) RecordCostMicros(ctx context.Context, adapter, project, currency string, deltaMicros int64) {
	if t == nil || deltaMicros <= 0 {
		return
	}
	t.costCount.Add(deltaMicros)
	t.costMicros.Add(ctx, deltaMicros, metric.WithAttributes(
		attribute.String("adapter", adapter),
		attribute.String("project", project),
		attribute.String("currency", currency),
	))
}

// Snapshot returns an atomic copy of observed counters for deterministic assertions.
func (t *Telemetry) Snapshot() TelemetrySnapshot {
	if t == nil {
		return TelemetrySnapshot{}
	}
	return TelemetrySnapshot{
		ProvisionCount: t.provisionCount.Load(),
		ExecCount:      t.execCount.Load(),
		Retries:        t.retryCount.Load(),
		Orphans:        t.orphanCount.Load(),
		QuotaDenials:   t.denialCount.Load(),
		CostMicros:     t.costCount.Load(),
	}
}
