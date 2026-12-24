package stream

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/testutil"
)

func TestDetector_PluggableAnalyzerBitmaskAndCausalContext(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	eng := NewEngine(&Config{
		DisableMetrics: true,
		Now:            func() time.Time { return now },
		Governor:       GovernorConfig{Disabled: true},
	})
	defer eng.Close()

	var calls atomic.Int32
	var sawRollout atomic.Bool
	eng.RegisterAnalyzer(AnalyzerFunc{
		AnalyzerName: "slo_burn_guard",
		Mask:         SignalMaskMetric,
		Fn: func(ctx *AnalysisContext) *AnomalyCandidate {
			calls.Add(1)
			if ctx.RecentRollout != nil && ctx.RecentRollout.Revision == "rev-42" {
				sawRollout.Store(true)
			}
			if ctx.Record.Metric != nil && ctx.Record.Metric.MetricName == "slo_burn_rate" && ctx.Record.Metric.Value > 10 {
				return &AnomalyCandidate{
					Detector:      "slo_burn_guard",
					Title:         "Fast SLO burn rate on " + ctx.Record.Entity.Application,
					Summary:       "1h burn rate exceeded 10x",
					Severity:      SeverityCritical,
					Confidence:    0.92,
					CausalityHint: "Correlated with rollout rev-42",
					Metadata:      map[string]string{"burn_rate": "14.4x"},
				}
			}
			return nil
		},
	})

	entity := EntityKey{Cluster: "prod-us", Namespace: "payments", Application: "checkout-api", Kind: "Pod", Name: "checkout-0"}

	// Non-matching signals (Log, Rollout) must never invoke the Metric-only analyzer.
	eng.Ingest(&Record{
		Timestamp: now, Signal: SignalRollout, Severity: SeverityInfo, Entity: entity,
		Summary: "Rollout checkout-api rev-42", Labels: map[string]string{"revision": "rev-42"},
	})
	eng.Ingest(&Record{
		Timestamp: now.Add(time.Second), Signal: SignalLog, Severity: SeverityInfo, Entity: entity,
		Summary: "healthcheck ok",
	})
	require.Equal(t, int32(0), calls.Load(), "bitmask dispatch must skip non-matching signals")

	// Matching metric signal invokes analyzer with RecentRollout context and surfaces anomaly.
	eng.Ingest(&Record{
		Timestamp: now.Add(2 * time.Second), Signal: SignalMetric, Severity: SeverityWarning, Entity: entity,
		Metric: &MetricReading{MetricName: "slo_burn_rate", Value: 14.4, Unit: "x"},
	})
	require.Equal(t, int32(1), calls.Load())
	require.True(t, sawRollout.Load(), "custom analyzer must receive recent rollout causal context")

	anomalies := eng.Detector().Anomalies(nil)
	require.Len(t, anomalies, 1)
	require.Equal(t, "slo_burn_guard", anomalies[0].Detector)
	require.Equal(t, "Correlated with rollout rev-42", anomalies[0].CausalityHint)
	require.Equal(t, "14.4x", anomalies[0].Metadata["burn_rate"])

	// Corroborate with a distinct K8s signal -> noisy-OR confidence boost + corroborated metadata.
	eng.Ingest(&Record{
		Timestamp: now.Add(3 * time.Second), Signal: SignalK8sEvent, Severity: SeverityCritical, Entity: entity,
		Summary: "OOMKilled container in checkout-0", Labels: map[string]string{"reason": "OOMKilled"},
	})
	anomalies = eng.Detector().Anomalies(nil)
	require.Len(t, anomalies, 1)
	require.Equal(t, "correlated_incident", anomalies[0].Detector)
	require.Greater(t, anomalies[0].Confidence, 0.95, "noisy-OR corroboration should boost confidence")
	require.Equal(t, "2", anomalies[0].Metadata["signal_count"])
	require.Contains(t, anomalies[0].Metadata["corroborated_detectors"], "slo_burn_guard")
	require.Contains(t, anomalies[0].Metadata["corroborated_detectors"], "k8s_oomkill")

	// Unregistering clears the analyzer cleanly.
	require.True(t, eng.UnregisterAnalyzer("slo_burn_guard"))
	require.False(t, eng.UnregisterAnalyzer("slo_burn_guard"))
	eng.Ingest(&Record{
		Timestamp: now.Add(4 * time.Second), Signal: SignalMetric, Severity: SeverityInfo, Entity: entity,
		Metric: &MetricReading{MetricName: "slo_burn_rate", Value: 15.0, Unit: "x"},
	})
	require.Equal(t, int32(1), calls.Load(), "unregistered analyzer must not be called")
}

func TestDetector_ConcurrentAnalyzerRegistrationAndIngest(t *testing.T) {
	t.Parallel()
	eng := NewEngine(&Config{DisableMetrics: true, Governor: GovernorConfig{Disabled: true}})
	defer eng.Close()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 50 {
			eng.RegisterAnalyzer(AnalyzerFunc{
				AnalyzerName: "concurrent-guard",
				Mask:         SignalMaskLog,
				Fn:           func(_ *AnalysisContext) *AnomalyCandidate { return nil },
			})
			eng.UnregisterAnalyzer("concurrent-guard")
		}
	}()
	go func() {
		defer wg.Done()
		ent := EntityKey{Cluster: "c1", Namespace: "ns1", Application: "app1", Kind: "Pod", Name: "p1"}
		for range 100 {
			eng.Ingest(&Record{Signal: SignalLog, Severity: SeverityInfo, Entity: ent, Summary: "steady state"})
		}
	}()
	wg.Wait()
}

func TestDetector_BitmaskSkipZeroOverhead_AllocRegression(t *testing.T) {
	testutil.SkipIfRace(t, "allocation counts are not stable under -race instrumentation")
	d := NewDetector(&Config{DisableMetrics: true})
	d.RegisterAnalyzer(AnalyzerFunc{
		AnalyzerName: "metric-only",
		Mask:         SignalMaskMetric,
		Fn:           func(_ *AnalysisContext) *AnomalyCandidate { return nil },
	})
	rec := &Record{
		Signal:   SignalLog,
		Severity: SeverityInfo,
		Entity:   EntityKey{Cluster: "c1", Namespace: "ns1", Application: "app1"},
		Summary:  "routine info log",
	}
	testutil.AssertMaxAllocs(t, 100, 0, "Detector.Process non-matching custom analyzer skip", func() {
		if ev := d.Process(rec); ev != nil {
			t.Fatalf("unexpected anomaly: %+v", ev)
		}
	})
}
