package stream

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestRolloutGuardian_CanaryVsStableDifferentialAndAutoRollback(t *testing.T) {
	var nowUnix atomic.Int64
	base := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC)
	nowUnix.Store(base.UnixNano())
	nowFn := func() time.Time { return time.Unix(0, nowUnix.Load()).UTC() }

	cfg := DefaultConfig()
	cfg.Now = nowFn
	cfg.DisableMetrics = true
	cfg.FlightRecorder.Dir = t.TempDir()

	eng := NewEngine(&cfg)
	defer eng.Close()
	eng.SetAttachedClusters([]string{"prod-eu-west", "prod-us-east", "prod-ap-south"})

	var verdictEvents atomic.Int32
	eng.RolloutGuardian().SetVerdictSink(func(st *RolloutGuardStatus) {
		if st.Verdict == VerdictHold || st.Verdict == VerdictRollback {
			verdictEvents.Add(1)
		}
	})

	// 1. Start watching checkout-api canary rev-42 -> auto-pins entity FocusHot.
	status := eng.RolloutGuardian().StartWatch(&RolloutWatchRequest{
		Cluster:        "prod-eu-west",
		Namespace:      "commerce",
		RolloutName:    "checkout-api",
		Application:    "checkout-api",
		CanaryRevision: "rev-42",
		CanarySelector: "canary",
		CanaryWeight:   25,
	})
	assert.Equal(t, VerdictHealthy, status.Verdict)
	assert.Equal(t, 100.0, status.Score)

	ent := EntityKey{Cluster: "prod-eu-west", Namespace: "commerce", Application: "checkout-api"}
	assert.True(t, eng.Attention().IsHotOrPinned(&ent), "RolloutGuardian must auto-pin guarded workload as FocusHot")

	// 2. Stable baseline emits known benign error + healthy 80ms traces -> stays Healthy.
	stableEnt := EntityKey{
		Cluster: "prod-eu-west", Namespace: "commerce", Application: "checkout-api",
		Kind: "Pod", Name: "checkout-api-stable-7b9d-aa11", Pod: "checkout-api-stable-7b9d-aa11",
	}
	eng.Ingest(&Record{
		Timestamp: nowFn(), Signal: SignalLog, Severity: SeverityError, Entity: stableEnt,
		Summary: "ERROR legacy discount coupon lookup missed id=42",
		Labels:  map[string]string{"role": "stable"},
	})
	eng.Ingest(&Record{
		Timestamp: nowFn(), Signal: SignalTrace, Severity: SeverityInfo, Entity: stableEnt,
		Summary: "POST /v1/checkout 200", SpanDurationMs: 80,
		Labels: map[string]string{"role": "stable"},
	})

	// Same known error on canary must NOT count as a novel canary-only template!
	canaryEnt := EntityKey{
		Cluster: "prod-eu-west", Namespace: "commerce", Application: "checkout-api",
		Kind: "Pod", Name: "checkout-api-canary-9f3c-zz99", Pod: "checkout-api-canary-9f3c-zz99",
	}
	eng.Ingest(&Record{
		Timestamp: nowFn(), Signal: SignalLog, Severity: SeverityError, Entity: canaryEnt,
		Summary: "ERROR legacy discount coupon lookup missed id=99",
		Labels:  map[string]string{"role": "canary", "revision": "rev-42"},
	})
	v, _, _ := eng.EvaluateRolloutVerdict("prod-eu-west", "commerce", "checkout-api")
	assert.Equal(t, string(VerdictHealthy), v, "error template already present on stable must not trigger false alarm")

	// 3. Canary emits a brand-new panic template + 480ms latency tail + OOMKilled -> ROLLBACK!
	nowUnix.Add(int64(3 * time.Second))
	eng.Ingest(&Record{
		Timestamp: nowFn(), Signal: SignalLog, Severity: SeverityError, Entity: canaryEnt,
		Summary: "FATAL panic: nil pointer dereference in stripe webhook parser req=1001",
		Labels:  map[string]string{"role": "canary", "revision": "rev-42"},
	})
	eng.Ingest(&Record{
		Timestamp: nowFn(), Signal: SignalTrace, Severity: SeverityError, Entity: canaryEnt,
		Summary: "POST /v1/checkout 500", SpanDurationMs: 480,
		Labels: map[string]string{"role": "canary", "revision": "rev-42"},
	})
	eng.Ingest(&Record{
		Timestamp: nowFn(), Signal: SignalK8sEvent, Severity: SeverityCritical, Entity: canaryEnt,
		Summary: "[OOMKilled] container checkout exceeded 512Mi",
		Labels:  map[string]string{"role": "canary", "reason": "OOMKilled"},
	})

	verdict, reason, capID := eng.EvaluateRolloutVerdict("prod-eu-west", "commerce", "checkout-api")
	assert.Equal(t, string(VerdictRollback), verdict)
	assert.Contains(t, reason, "novel canary-only error")
	assert.NotEmpty(t, capID, "RolloutGuardian must auto-capture a Black-Box Flight Recorder capsule")
	assert.GreaterOrEqual(t, verdictEvents.Load(), int32(1))

	// 4. Verify Rollback verdict automatically tripped a Wave Circuit-Breaker shielding prod-us-east & prod-ap-south!
	blocked, blockReason, breakerID := eng.ShouldBlockPromotion("prod-us-east", "commerce", "checkout-api", "")
	assert.True(t, blocked, "Wave Circuit-Breaker must halt promotion to healthy clusters")
	assert.Contains(t, blockReason, "ROLLBACK")
	assert.NotEmpty(t, breakerID)

	breakers := eng.WaveBreakers().List()
	require.Len(t, breakers, 1)
	assert.Equal(t, []string{"prod-ap-south", "prod-us-east"}, breakers[0].ProtectedClusters)
	assert.Equal(t, []string{"prod-eu-west"}, breakers[0].AffectedClusters)

	// 5. Completing the rollout releases the temporary capture pin cleanly (no leak!).
	eng.CompleteRolloutWatch("prod-eu-west", "commerce", "checkout-api")
	eng.FlightRecorder().SealAll()
	assert.Empty(t, eng.RolloutGuardian().Active())
	if entState, ok := eng.Attention().loadEntity(makeEntityScopeKey(&ent)); ok && entState != nil {
		assert.Equal(t, 0, entState.loadState().capturePins, "capturePin must return to 0 after CompleteRolloutWatch")
	}
}

func TestWaveBreaker_ContagionTripControllerGateAndOperatorOverride(t *testing.T) {
	var nowUnix atomic.Int64
	base := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)
	nowUnix.Store(base.UnixNano())
	nowFn := func() time.Time { return time.Unix(0, nowUnix.Load()).UTC() }

	cfg := DefaultConfig()
	cfg.Now = nowFn
	cfg.DisableMetrics = true
	eng := NewEngine(&cfg)
	defer eng.Close()
	eng.SetAttachedClusters([]string{"staging-apac", "prod-eu-west", "prod-us-east", "prod-au-east"})

	// Cluster 1 + Cluster 2 experience identical OOMKilled signature -> Contagion triggers Wave Breaker!
	for idx, cl := range []string{"staging-apac", "prod-eu-west"} {
		nowUnix.Add(int64(25 * time.Second))
		eng.Ingest(&Record{
			Timestamp: nowFn(), Signal: SignalK8sEvent, Severity: SeverityCritical,
			Entity:  EntityKey{Cluster: cl, Namespace: "payments", Application: "ledger-api", Kind: "Pod", Name: fmt.Sprintf("ledger-api-%d", idx)},
			Source:  "k8s/events",
			Summary: "OOMKilled container in payments/ledger-api",
			Labels:  map[string]string{"reason": "OOMKilled"},
		})
	}

	blocked, reason, breakerID := eng.ShouldBlockPromotion("prod-us-east", "payments", "ledger-api", "")
	require.True(t, blocked, "cross-cluster contagion must trip wave circuit-breaker")
	assert.Contains(t, reason, "Fleet contagion")
	assert.NotEmpty(t, breakerID)

	breakers := eng.WaveBreakers().List()
	require.NotEmpty(t, breakers)
	assert.Equal(t, WaveBreakerTripped, breakers[0].State)
	assert.Equal(t, []string{"prod-au-east", "prod-us-east"}, breakers[0].ProtectedClusters)

	// Operator explicitly overrides & resumes promotion wave.
	cleared, ok := eng.WaveBreakers().Reset(breakerID, "sre@paprika.io", "memory limit bumped to 1Gi")
	require.True(t, ok)
	assert.Equal(t, WaveBreakerOverridden, cleared.State)
	assert.Equal(t, "sre@paprika.io", cleared.ResetBy)
	assert.Equal(t, 0, eng.WaveBreakers().TrippedCount())

	blockedAfter, _, _ := eng.ShouldBlockPromotion("prod-us-east", "payments", "ledger-api", "")
	assert.False(t, blockedAfter, "overridden wave breaker must permit promotions to resume")

	// Advance clock past TTL -> Sweep reclaims expired breaker entries cleanly.
	nowUnix.Add(int64(3 * time.Hour))
	assert.Greater(t, eng.WaveBreakers().Sweep(), 0)
}

func TestRolloutGuardian_LeakProofChurnAndZeroPinLeak(t *testing.T) {
	var nowUnix atomic.Int64
	base := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)
	nowUnix.Store(base.UnixNano())
	nowFn := func() time.Time { return time.Unix(0, nowUnix.Load()).UTC() }

	cfg := DefaultConfig()
	cfg.Now = nowFn
	cfg.DisableMetrics = true
	eng := NewEngine(&cfg)
	defer eng.Close()

	// Exceed maxActiveRolloutWatches (128) across 240 rollouts, completing half and expiring the rest.
	for i := range 240 {
		app := fmt.Sprintf("svc-%03d", i)
		eng.RolloutGuardian().StartWatch(&RolloutWatchRequest{
			Cluster:        "prod-eu",
			Namespace:      "apps",
			RolloutName:    app,
			Application:    app,
			CanaryRevision: fmt.Sprintf("rev-%d", i),
			TTL:            5 * time.Minute,
		})
		if i%2 == 0 {
			eng.RolloutGuardian().CompleteWatch("prod-eu", "apps", app)
		}
	}

	nowUnix.Add(int64(10 * time.Minute))
	assert.Greater(t, eng.RolloutGuardian().Sweep(), 0)
	assert.Equal(t, int64(0), eng.RolloutGuardian().activeCount.Load())
	assertSyncMapEmpty(t, &eng.RolloutGuardian().watches, "guardian.watches")
	assertSyncMapEmpty(t, &eng.RolloutGuardian().byID, "guardian.byID")

	eng.Attention().forEachEntity(func(e *trackedEntity) bool {
		assert.Equal(t, 0, e.loadState().capturePins, "zero capturePins may remain after rollout sweep")
		return true
	})
}

func TestRolloutGuardian_OTelMetricsExport(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })

	cfg := DefaultConfig()
	cfg.Meter = mp.Meter("paprika")
	eng := NewEngine(&cfg)
	defer eng.Close()

	eng.RolloutGuardian().StartWatch(&RolloutWatchRequest{
		Cluster: "local-k8s", Namespace: "commerce", RolloutName: "checkout-api", Application: "checkout-api",
	})
	eng.WaveBreakers().ManualTrip("commerce", "checkout-api", "", "manual smoke", []string{"prod-eu"})

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))

	found := map[string]bool{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			found[m.Name] = true
		}
	}
	assert.True(t, found["paprika.stream.rollout.verdicts"], "expected paprika.stream.rollout.verdicts metric")
	assert.True(t, found["paprika.stream.wave.breakers.active"], "expected paprika.stream.wave.breakers.active metric")
}
