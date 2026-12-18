package stream

import (
	"fmt"
	"testing"
	"time"
)

func seedBenchmarkHorizon(eng *Engine, count int) {
	now := time.Now().UTC()
	for i := range count {
		switch i % 20 {
		case 0:
			eng.Ingest(&Record{
				Timestamp: now.Add(time.Duration(i) * time.Millisecond),
				Signal:    SignalRollout,
				Severity:  SeverityWarning,
				Entity: EntityKey{
					Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api",
					Kind: "Rollout", Name: "checkout-rollout", APIVersion: "rollouts.paprika.io/v1",
				},
				Summary: "Rollout paused at 25%",
				Labels:  map[string]string{"tier": "critical", "phase": "Paused"},
				Object: map[string]any{
					"metadata": map[string]any{"annotations": map[string]any{"owner": "checkout-team"}},
					"spec": map[string]any{
						"rate-limit":  map[string]any{"max-rps": int64(250)},
						"destination": map[string]any{"namespace": "commerce"},
					},
					"status": map[string]any{
						"phase":             "Paused",
						"currentStepWeight": int64(25),
						"conditions": []any{
							map[string]any{"type": "Progressing", "status": "False", "reason": "AnalysisFailed"},
							map[string]any{"type": "Healthy", "status": "False", "reason": "CanaryDegraded"},
						},
					},
				},
			})
		case 1:
			eng.Ingest(&Record{
				Timestamp:      now.Add(time.Duration(i) * time.Millisecond),
				Signal:         SignalTrace,
				Severity:       SeverityWarning,
				Entity:         EntityKey{Cluster: "prod-eu", Namespace: "search", Application: "search-indexer", Kind: "Service", Name: "search-indexer"},
				Summary:        "Slow trace span",
				SpanDurationMs: 650,
			})
		default:
			eng.Ingest(&Record{
				Timestamp: now.Add(time.Duration(i) * time.Millisecond),
				Signal:    SignalMetric,
				Severity:  SeverityInfo,
				Entity:    EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "cart-service", Kind: "Service", Name: "cart-service"},
				Summary:   "http_requests_per_sec = 420",
				Metric:    &MetricReading{MetricName: "http_requests_per_sec", Value: 420, Unit: "req/s"},
			})
		}
	}
}

func BenchmarkTriggerEngine_Evaluate_50Rules_FastPathMiss(b *testing.B) {
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()

	for i := range 50 {
		expr := fmt.Sprintf(`kind == "CustomKind%d" && has(status.phase) && status.phase == "Degraded"`, i)
		if _, err := eng.RecordingTriggers().Upsert(&RecordingTriggerRule{
			Name:       fmt.Sprintf("rule-%d", i),
			Expression: expr,
			Enabled:    true,
		}); err != nil {
			b.Fatalf("upsert rule %d: %v", i, err)
		}
	}

	rec := &Record{
		Signal:   SignalMetric,
		Severity: SeverityInfo,
		Entity:   EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "cart-service", Kind: "Service", Name: "cart-service"},
		Summary:  "steady metric sample",
		Metric:   &MetricReading{MetricName: "http_requests_per_sec", Value: 412},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		eng.RecordingTriggers().Evaluate(rec)
	}
}

func BenchmarkTriggerEngine_Evaluate_50Rules_NoFastPathOrFallback(b *testing.B) {
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()

	for i := range 50 {
		// Top-level OR cannot extract a single equality fast-path guard.
		expr := fmt.Sprintf(`kind == "CustomKind%d" || summary.contains("never-matches-%d")`, i, i)
		if _, err := eng.RecordingTriggers().Upsert(&RecordingTriggerRule{
			Name:       fmt.Sprintf("or-rule-%d", i),
			Expression: expr,
			Enabled:    true,
		}); err != nil {
			b.Fatalf("upsert rule %d: %v", i, err)
		}
	}

	rec := &Record{
		Signal:   SignalMetric,
		Severity: SeverityInfo,
		Entity:   EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "cart-service", Kind: "Service", Name: "cart-service"},
		Summary:  "steady metric sample",
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		eng.RecordingTriggers().Evaluate(rec)
	}
}

func BenchmarkTriggerEngine_Evaluate_ComplexCRDArrayExists(b *testing.B) {
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()

	expr := `kind == "Rollout" && has(status.conditions) && ` +
		`status.conditions.exists(item, has(item.type) && item.type == "Healthy" && has(item.status) && item.status == "False") && ` +
		`"rate-limit" in spec && spec["rate-limit"]["max-rps"] >= 200 && annotations["owner"] == "checkout-team"`
	cached, err := eng.RecordingTriggers().compileCached(expr)
	if err != nil {
		b.Fatalf("compile complex CRD CEL: %v", err)
	}

	rec := &Record{
		Signal:   SignalRollout,
		Severity: SeverityWarning,
		Entity:   EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Rollout", Name: "checkout-rollout", APIVersion: "rollouts.paprika.io/v1"},
		Labels:   map[string]string{"tier": "critical"},
		Object: map[string]any{
			"metadata": map[string]any{"annotations": map[string]any{"owner": "checkout-team"}},
			"spec":     map[string]any{"rate-limit": map[string]any{"max-rps": int64(250)}},
			"status": map[string]any{
				"conditions": []any{
					map[string]any{"type": "Progressing", "status": "False"},
					map[string]any{"type": "Healthy", "status": "False"},
				},
			},
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if cached.guards.Matches(rec) {
			act := acquireCELActivation(rec)
			matched, evalErr := evalTriggerProgram(cached.program, act)
			releaseCELActivation(act)
			if evalErr != nil || !matched {
				b.Fatalf("expected match, got matched=%v err=%v", matched, evalErr)
			}
		}
	}
}

func BenchmarkTriggerEngine_Evaluate_ScalarCRD_NoCostObserver(b *testing.B) {
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()

	expr := `kind == "Rollout" && has(status.phase) && status.phase == "Paused" && annotations["owner"] == "checkout-team"`
	cached, err := eng.RecordingTriggers().compileCached(expr)
	if err != nil {
		b.Fatalf("compile scalar CRD CEL: %v", err)
	}

	rec := &Record{
		Signal:   SignalRollout,
		Severity: SeverityWarning,
		Entity:   EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Rollout", Name: "checkout-rollout", APIVersion: "rollouts.paprika.io/v1"},
		Labels:   map[string]string{"tier": "critical"},
		Object: map[string]any{
			"metadata": map[string]any{"annotations": map[string]string{"owner": "checkout-team"}},
			"status":   map[string]any{"phase": "Paused", "currentStepWeight": int64(25)},
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if cached.guards.Matches(rec) {
			act := acquireCELActivation(rec)
			matched, evalErr := evalTriggerProgram(cached.program, act)
			releaseCELActivation(act)
			if evalErr != nil || !matched {
				b.Fatalf("expected match, got matched=%v err=%v", matched, evalErr)
			}
		}
	}
}

func BenchmarkTriggerEngine_Evaluate_Parallel_50Rules(b *testing.B) {
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()

	for i := range 50 {
		expr := fmt.Sprintf(`kind == "CustomKind%d" && severity_level >= 3`, i)
		if _, err := eng.RecordingTriggers().Upsert(&RecordingTriggerRule{
			Name:       fmt.Sprintf("par-rule-%d", i),
			Expression: expr,
			Enabled:    true,
		}); err != nil {
			b.Fatalf("upsert rule %d: %v", i, err)
		}
	}

	rec := &Record{
		Signal:   SignalLog,
		Severity: SeverityInfo,
		Entity:   EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Pod", Name: "checkout-1"},
		Summary:  "GET /healthz 200",
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			eng.RecordingTriggers().Evaluate(rec)
		}
	})
}

func BenchmarkTriggerEngine_DryRun_1000Records(b *testing.B) {
	eng := NewEngine(&Config{DisableMetrics: true, MaxRecords: 4096})
	defer eng.Close()
	seedBenchmarkHorizon(eng, 1000)

	req := &TriggerTestRequest{
		Expression: `kind == "Rollout" && has(status.conditions) && status.conditions.exists(c, c.type == "Healthy" && c.status == "False")`,
		Limit:      1000,
	}
	// Warm program cache once (mirrors steady-state repeated MCP/UI calls).
	_ = eng.RecordingTriggers().Test(req)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		res := eng.RecordingTriggers().Test(req)
		if !res.Valid || res.MatchedCount == 0 {
			b.Fatalf("unexpected dry-run result: %+v", res)
		}
	}
}

func BenchmarkTriggerEngine_DryRun_8192Records(b *testing.B) {
	eng := NewEngine(&Config{DisableMetrics: true, MaxRecords: 8192, MaxBytes: 64 << 20})
	defer eng.Close()
	seedBenchmarkHorizon(eng, 8192)

	req := &TriggerTestRequest{
		Expression: `kind == "Rollout" && has(status.conditions) && status.conditions.exists(c, c.type == "Healthy" && c.status == "False")`,
		Limit:      2000,
	}
	_ = eng.RecordingTriggers().Test(req)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		res := eng.RecordingTriggers().Test(req)
		if !res.Valid || res.MatchedCount == 0 {
			b.Fatalf("unexpected dry-run result: %+v", res)
		}
	}
}

func BenchmarkTriggerEngine_Compile_ColdVsCached(b *testing.B) {
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()
	expr := `kind == "Rollout" && has(status.conditions) && status.conditions.exists(c, c.type == "Healthy" && c.status == "False") && annotations["owner"] == "checkout-team"`

	b.Run("cached", func(b *testing.B) {
		_, err := eng.RecordingTriggers().compileCached(expr)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := eng.RecordingTriggers().compileCached(expr); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("cold", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			uniqueExpr := fmt.Sprintf(`kind == "Rollout" && has(status.currentStepWeight) && status.currentStepWeight >= %d`, i%100000)
			eng.RecordingTriggers().compiledCache.Delete(uniqueExpr)
			if _, err := eng.RecordingTriggers().compileCached(uniqueExpr); err != nil {
				b.Fatal(err)
			}
		}
	})
}
