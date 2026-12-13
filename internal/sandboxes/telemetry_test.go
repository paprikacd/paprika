package sandboxes

import (
	"context"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestTelemetryExportsOTelInstrumentsAndTracksSnapshot(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	tel, err := NewTelemetry(mp.Meter("paprika.sandboxes.test"))
	if err != nil {
		t.Fatalf("NewTelemetry: %v", err)
	}

	ctx := context.Background()
	tel.RecordProvision(ctx, "agent37", "ready", 420*time.Millisecond)
	tel.RecordExec(ctx, "agent37", "Succeeded", 1200*time.Millisecond)
	tel.RecordRetry(ctx, "agent37", "ensure")
	tel.RecordOrphans(ctx, "agent37", 2)
	tel.RecordHeartbeatAge(ctx, "agent37", "team-alpha", 15*time.Second)
	tel.RecordQuotaDenial(ctx, "team-alpha", "quota_exceeded")
	tel.RecordCostMicros(ctx, "agent37", "team-alpha", "USD", 4500)

	snap := tel.Snapshot()
	if snap.ProvisionCount != 1 || snap.ExecCount != 1 || snap.Retries != 1 || snap.Orphans != 2 || snap.QuotaDenials != 1 || snap.CostMicros != 4500 {
		t.Fatalf("unexpected telemetry snapshot: %+v", snap)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatalf("collect OTel metrics: %v", err)
	}
	found := map[string]bool{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			found[m.Name] = true
		}
	}
	for _, want := range []string{
		"paprika.sandbox.provision.duration",
		"paprika.sandbox.exec.duration",
		"paprika.sandbox.retries",
		"paprika.sandbox.orphans",
		"paprika.sandbox.heartbeat.age",
		"paprika.sandbox.quota.denials",
		"paprika.sandbox.cost.micros",
	} {
		if !found[want] {
			t.Errorf("expected OTel instrument %q in collected metrics", want)
		}
	}
}

func TestWarmPoolFeatureGateBudgetCapAndBenchmark(t *testing.T) {
	fake := NewFaultInjectingFakeProvider("fake-pool")
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	// Feature gate disabled -> effective capacity is 0 and no warm instances provisioned.
	disabledMgr := NewWarmPoolManager(fake, &WarmPoolConfig{
		Enabled:               false,
		TargetSize:            3,
		MaxHourlyBudgetMicros: 500_000,
		UnitHourlyCostMicros:  50_000,
		Project:               "team-alpha",
		Namespace:             "alpha-ns",
	}, func() time.Time { return now })
	if disabledMgr.EffectiveCapacity() != 0 {
		t.Fatalf("disabled pool capacity = %d, want 0", disabledMgr.EffectiveCapacity())
	}
	n, err := disabledMgr.ReconcilePool(context.Background())
	if err != nil || n != 0 || fake.ActiveCount() != 0 {
		t.Fatalf("disabled reconcile: n=%d active=%d err=%v", n, fake.ActiveCount(), err)
	}

	// Enabled with budget capping TargetSize=5 down to 2 (100_000 / 50_000).
	enabledMgr := NewWarmPoolManager(fake, &WarmPoolConfig{
		Enabled:               true,
		TargetSize:            5,
		MaxHourlyBudgetMicros: 100_000,
		UnitHourlyCostMicros:  50_000,
		IdleTTL:               5 * time.Minute,
		Project:               "team-alpha",
		Namespace:             "alpha-ns",
	}, func() time.Time { return now })
	if got := enabledMgr.EffectiveCapacity(); got != 2 {
		t.Fatalf("budget-capped effective capacity = %d, want 2", got)
	}
	n, err = enabledMgr.ReconcilePool(context.Background())
	if err != nil || n != 2 || fake.ActiveCount() != 2 {
		t.Fatalf("enabled reconcile: n=%d active=%d err=%v", n, fake.ActiveCount(), err)
	}

	// Acquire returns a warm hit.
	info, hit, err := enabledMgr.Acquire(context.Background(), &EnsureSandboxRequest{OperationKey: "cold-1", SandboxUID: "u1"})
	if err != nil || !hit || info.InstanceID == "" {
		t.Fatalf("expected warm hit, got hit=%t info=%+v err=%v", hit, info, err)
	}
	_ = fake.DeleteSandbox(context.Background(), info.InstanceID, "clean-hit")

	// Advance past IdleTTL -> remaining idle instance evicted and replaced on reconcile, then drained cleanly.
	now = now.Add(10 * time.Minute)
	if derr := enabledMgr.Drain(context.Background()); derr != nil {
		t.Fatalf("drain: %v", derr)
	}
	if fake.ActiveCount() != 0 {
		t.Fatalf("expected zero leaked warm instances after drain, got %d", fake.ActiveCount())
	}

	// Reproducible cold vs warm benchmark shows warm p95 < cold p95 and zero leaked instances.
	report, err := RunWarmPoolBenchmark(context.Background(), fake, &WarmPoolConfig{
		Enabled:               true,
		TargetSize:            2,
		MaxHourlyBudgetMicros: 200_000,
		UnitHourlyCostMicros:  50_000,
		Project:               "team-alpha",
		Namespace:             "alpha-ns",
	}, 5, 4*time.Millisecond)
	if err != nil {
		t.Fatalf("RunWarmPoolBenchmark: %v", err)
	}
	if report.WarmHitRate < 0.99 {
		t.Fatalf("expected warm hit rate ~1.0, got %.2f", report.WarmHitRate)
	}
	if report.WarmP95Ms >= report.ColdP95Ms {
		t.Fatalf("expected warm p95 (%.2fms) < cold p95 (%.2fms)", report.WarmP95Ms, report.ColdP95Ms)
	}
	if fake.ActiveCount() != 0 {
		t.Fatalf("benchmark leaked %d instances", fake.ActiveCount())
	}
}
