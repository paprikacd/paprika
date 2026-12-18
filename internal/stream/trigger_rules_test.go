package stream

import (
	"sync"
	"testing"
	"time"
)

func TestTriggerEngine_ValidateAndCompile(t *testing.T) {
	te := NewTriggerEngine("", nil, nil, nil)

	validExprs := []string{
		`signal == "log" && severity_level >= 3`,
		`signal == "metric" && metric.name == "http_5xx_ratio" && metric.value >= 5.0`,
		`signal == "trace" && span_duration_ms >= 500.0`,
		`reason == "OOMKilled" || summary.lowerAscii().contains("crashloop")`,
		`"role" in labels && labels["role"] == "canary"`,
		`ns == "commerce" && app == "checkout-api"`,
		`record.namespace == "commerce" && entity["application"] == "checkout-api"`,
	}
	for _, expr := range validExprs {
		if _, err := te.ValidateExpression(expr); err != nil {
			t.Fatalf("expected valid CEL expression %q, got error: %v", expr, err)
		}
	}

	invalidExprs := []string{
		``,
		`   `,
		`signal + "foo"`,       // string, not bool
		`1 + 2`,                // int, not bool
		`unknown_field == "x"`, // undeclared identifier
		`namespace == "prod"`,  // CEL reserved keyword with hint
		`signal == "log" && (`, // syntax error
	}
	for _, expr := range invalidExprs {
		if _, err := te.ValidateExpression(expr); err == nil {
			t.Fatalf("expected error for invalid CEL expression %q, got nil", expr)
		}
	}
}

func TestTriggerEngine_FiresCaptureWithCooldownAndPersistence(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	eng := NewEngine(&Config{
		DisableMetrics: true,
		Now:            clock,
		FlightRecorder: FlightRecorderConfig{
			Dir:               dir,
			PreTriggerWindow:  2 * time.Minute,
			PostTriggerWindow: 30 * time.Second,
		},
	})
	defer eng.Close()

	rule, err := eng.RecordingTriggers().Upsert(&RecordingTriggerRule{
		Name:          "Slow trace tail > 500ms",
		Description:   "Record black-box capsule on slow traces",
		Expression:    `signal == "trace" && span_duration_ms >= 500.0`,
		Enabled:       true,
		Namespace:     "search",
		Cooldown:      45 * time.Second,
		SealImmediate: true,
	})
	if err != nil {
		t.Fatalf("Upsert failed: %v", err)
	}
	if rule.ID == "" {
		t.Fatal("expected generated rule ID")
	}

	// Non-matching namespace must not fire.
	eng.Ingest(&Record{
		Timestamp:      clock(),
		Signal:         SignalTrace,
		Severity:       SeverityWarning,
		Entity:         EntityKey{Cluster: "local-k8s", Namespace: "commerce", Application: "checkout-api"},
		Summary:        "slow trace outside scope",
		SpanDurationMs: 850,
	})
	if got, _ := eng.RecordingTriggers().Get(rule.ID); got.HitCount != 0 {
		t.Fatalf("expected 0 hits outside namespace scope, got %d", got.HitCount)
	}

	// Matching record in search namespace must fire and open a TriggerCEL capsule.
	eng.Ingest(&Record{
		Timestamp:      clock(),
		Signal:         SignalTrace,
		Severity:       SeverityWarning,
		Entity:         EntityKey{Cluster: "local-k8s", Namespace: "search", Application: "search-indexer", Kind: "Pod", Name: "search-indexer-0"},
		Summary:        "Trace GET /search shard-3 stall (620ms)",
		SpanDurationMs: 620,
	})

	after1, ok := eng.RecordingTriggers().Get(rule.ID)
	if !ok {
		t.Fatal("expected rule to exist")
	}
	if after1.HitCount != 1 || after1.LastCapsuleID == "" {
		t.Fatalf("expected hitCount=1 and non-empty capsule ID, got hits=%d cap=%q err=%q", after1.HitCount, after1.LastCapsuleID, after1.LastError)
	}
	capObj, found, err := eng.FlightRecorder().Get(after1.LastCapsuleID)
	if err != nil || !found || capObj == nil {
		t.Fatalf("expected capsule %q to exist: found=%v err=%v", after1.LastCapsuleID, found, err)
	}
	if capObj.Summary.TriggerKind != TriggerCEL {
		t.Fatalf("expected TriggerKind=%q, got %q", TriggerCEL, capObj.Summary.TriggerKind)
	}
	if capObj.Summary.TriggerRuleID != rule.ID {
		t.Fatalf("expected TriggerRuleID=%q, got %q", rule.ID, capObj.Summary.TriggerRuleID)
	}

	// Second matching record inside 45s cooldown must NOT re-fire.
	advance(15 * time.Second)
	eng.Ingest(&Record{
		Timestamp:      clock(),
		Signal:         SignalTrace,
		Severity:       SeverityWarning,
		Entity:         EntityKey{Cluster: "local-k8s", Namespace: "search", Application: "search-indexer", Kind: "Pod", Name: "search-indexer-0"},
		Summary:        "Trace GET /search shard-3 stall (700ms)",
		SpanDurationMs: 700,
	})
	if got, _ := eng.RecordingTriggers().Get(rule.ID); got.HitCount != 1 {
		t.Fatalf("expected cooldown to suppress second hit, got %d", got.HitCount)
	}

	// After cooldown expires, rule fires again.
	advance(40 * time.Second)
	eng.Ingest(&Record{
		Timestamp:      clock(),
		Signal:         SignalTrace,
		Severity:       SeverityWarning,
		Entity:         EntityKey{Cluster: "local-k8s", Namespace: "search", Application: "search-indexer", Kind: "Pod", Name: "search-indexer-0"},
		Summary:        "Trace GET /search shard-3 stall (910ms)",
		SpanDurationMs: 910,
	})
	if got, _ := eng.RecordingTriggers().Get(rule.ID); got.HitCount != 2 {
		t.Fatalf("expected second hit after cooldown expiry, got %d", got.HitCount)
	}

	// Dry-run Test matches buffered records without incrementing hits.
	testRes := eng.RecordingTriggers().Test(&TriggerTestRequest{
		Expression: `signal == "trace" && span_duration_ms >= 600.0`,
		Namespace:  "search",
	})
	if !testRes.Valid || testRes.MatchedCount != 3 || len(testRes.MatchedRecords) != 3 {
		t.Fatalf("unexpected dry-run result: %+v", testRes)
	}

	assertPersistedTriggerReload(t, dir, clock, eng, rule.ID, 2)
}

func assertPersistedTriggerReload(t *testing.T, dir string, clock func() time.Time, eng *Engine, ruleID string, wantHits uint64) {
	t.Helper()
	eng.Close()
	eng2 := NewEngine(&Config{
		DisableMetrics: true,
		Now:            clock,
		FlightRecorder: FlightRecorderConfig{Dir: dir},
	})
	defer eng2.Close()

	reloaded := eng2.RecordingTriggers().List()
	if len(reloaded) != 1 || reloaded[0].ID != ruleID || reloaded[0].HitCount != wantHits {
		t.Fatalf("expected persisted rule to reload with hitCount=%d, got %+v", wantHits, reloaded)
	}
	if !eng2.RecordingTriggers().Delete(ruleID) {
		t.Fatal("expected Delete to return true")
	}
	if len(eng2.RecordingTriggers().List()) != 0 {
		t.Fatal("expected empty list after Delete")
	}
}

func TestTriggerEngine_ConcurrentRaceSafety(t *testing.T) {
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()

	_, err := eng.RecordingTriggers().Upsert(&RecordingTriggerRule{
		ID:            "race-rule",
		Name:          "Error log rule",
		Expression:    `signal == "log" && severity_level >= 3`,
		Enabled:       true,
		Cooldown:      time.Minute,
		SealImmediate: true,
	})
	if err != nil {
		t.Fatalf("Upsert failed: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := range 100 {
			eng.Ingest(&Record{
				Signal:   SignalLog,
				Severity: SeverityError,
				Entity:   EntityKey{Cluster: "c1", Namespace: "ns1", Application: "app1"},
				Summary:  "error line",
				Labels:   map[string]string{"iter": string(rune('a' + i%26))},
			})
		}
	}()
	go func() {
		defer wg.Done()
		for range 25 {
			_, _ = eng.RecordingTriggers().Upsert(&RecordingTriggerRule{
				ID:         "race-rule",
				Name:       "Error log rule",
				Expression: `signal == "log" && severity_level >= 3`,
				Enabled:    true,
			})
			_ = eng.RecordingTriggers().List()
		}
	}()
	go func() {
		defer wg.Done()
		for range 25 {
			_ = eng.RecordingTriggers().Test(&TriggerTestRequest{
				Expression: `signal == "log" && severity_level >= 3`,
			})
		}
	}()
	wg.Wait()
}

func TestTriggerEngine_ExpandedFastPathGuardsAndCostSafety(t *testing.T) {
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()
	te := eng.RecordingTriggers()

	assertGuardsMatch := func(t *testing.T, expr string, matchRec, missRec *Record, wantGuard bool) {
		t.Helper()
		compiled, err := te.compileCached(expr)
		if err != nil {
			t.Fatalf("compile %q: %v", expr, err)
		}
		if compiled.guards.HasAny() != wantGuard {
			t.Fatalf("expr %q: HasAny()=%v, want %v (summary=%v)", expr, compiled.guards.HasAny(), wantGuard, compiled.guards.Summary())
		}
		if !compiled.guards.Matches(matchRec) {
			t.Fatalf("expr %q: expected fast-path guard to accept matching record (summary=%v)", expr, compiled.guards.Summary())
		}
		if wantGuard && compiled.guards.Matches(missRec) {
			t.Fatalf("expr %q: expected fast-path guard to reject non-matching record (summary=%v)", expr, compiled.guards.Summary())
		}
		act := acquireCELActivation(matchRec)
		ok, err := evalTriggerProgram(compiled.program, act)
		releaseCELActivation(act)
		if err != nil || !ok {
			t.Fatalf("expr %q: expected CEL match on matchRec, got ok=%v err=%v", expr, ok, err)
		}
		act = acquireCELActivation(missRec)
		ok, err = evalTriggerProgram(compiled.program, act)
		releaseCELActivation(act)
		if err != nil || ok {
			t.Fatalf("expr %q: expected CEL non-match on missRec, got ok=%v err=%v", expr, ok, err)
		}
	}

	t.Run("or_disjunction_extracts_sound_branches", func(t *testing.T) {
		assertGuardsMatch(
			t,
			`kind == "Pod" || summary.contains("OOMKilled")`,
			&Record{Signal: SignalLog, Severity: SeverityError, Entity: EntityKey{Kind: "Deployment"}, Summary: "container OOMKilled"},
			&Record{Signal: SignalLog, Severity: SeverityInfo, Entity: EntityKey{Kind: "Service"}, Summary: "steady traffic"},
			true,
		)
	})

	t.Run("or_disjunction_with_unguarded_branch_falls_back_safely", func(t *testing.T) {
		assertGuardsMatch(
			t,
			`kind == "Pod" || ("role" in labels && labels["role"] == "canary")`,
			&Record{Signal: SignalLog, Severity: SeverityInfo, Entity: EntityKey{Kind: "Service"}, Labels: map[string]string{"role": "canary"}},
			&Record{Signal: SignalLog, Severity: SeverityInfo, Entity: EntityKey{Kind: "Service"}},
			false,
		)
	})

	t.Run("severity_metric_span_contains_anomaly_guards", func(t *testing.T) {
		assertGuardsMatch(
			t,
			`severity == "critical" && body.contains("exit 137") && has_anomaly`,
			&Record{Signal: SignalLog, Severity: SeverityCritical, Body: "process terminated with exit 137", AnomalyID: "anom-1"},
			&Record{Signal: SignalLog, Severity: SeverityError, Body: "process terminated with exit 137", AnomalyID: "anom-1"},
			true,
		)
		assertGuardsMatch(
			t,
			`signal == "metric" && metric.name == "http_5xx_ratio" && metric.value >= 5.0`,
			&Record{Signal: SignalMetric, Severity: SeverityWarning, Metric: &MetricReading{MetricName: "http_5xx_ratio", Value: 6.2}},
			&Record{Signal: SignalMetric, Severity: SeverityWarning, Metric: &MetricReading{MetricName: "http_requests_per_sec", Value: 900}},
			true,
		)
		assertGuardsMatch(
			t,
			`signal == "trace" && span_duration_ms >= 500.0`,
			&Record{Signal: SignalTrace, Severity: SeverityWarning, SpanDurationMs: 610},
			&Record{Signal: SignalTrace, Severity: SeverityWarning, SpanDurationMs: 120},
			true,
		)
	})

	t.Run("runtime_cost_limit_gating", func(t *testing.T) {
		scalarAST, iss := te.env.Compile(`kind == "Rollout" && has(status.phase) && status.phase == "Paused"`)
		if iss.Err() != nil {
			t.Fatalf("compile scalar: %v", iss.Err())
		}
		if exprNeedsRuntimeCostLimit(scalarAST.NativeRep().Expr()) {
			t.Fatal("expected acyclic scalar/map expression to skip runtime cost observer")
		}

		compAST, iss := te.env.Compile(`has(status.conditions) && status.conditions.exists(c, c.status == "False")`)
		if iss.Err() != nil {
			t.Fatalf("compile comprehension: %v", iss.Err())
		}
		if !exprNeedsRuntimeCostLimit(compAST.NativeRep().Expr()) {
			t.Fatal("expected comprehension expression to enforce runtime cost observer")
		}

		regexAST, iss := te.env.Compile(`summary.matches("(?i)oom.*killed")`)
		if iss.Err() != nil {
			t.Fatalf("compile regex: %v", iss.Err())
		}
		if !exprNeedsRuntimeCostLimit(regexAST.NativeRep().Expr()) {
			t.Fatal("expected regex matches() expression to enforce runtime cost observer")
		}
	})

	t.Run("ingest_coerces_metadata_annotations_for_zero_alloc_cel", func(t *testing.T) {
		ingested, _ := eng.Ingest(&Record{
			Signal:   SignalRollout,
			Severity: SeverityWarning,
			Entity:   EntityKey{Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api", Kind: "Rollout", Name: "checkout"},
			Object: map[string]any{
				"metadata": map[string]any{
					"annotations": map[string]any{"owner": "checkout-team"},
				},
				"status": map[string]any{"phase": "Paused"},
			},
		})
		meta, ok := ingested.Object["metadata"].(map[string]any)
		if !ok {
			t.Fatalf("expected metadata map in ingested object, got %T", ingested.Object["metadata"])
		}
		if _, isStrMap := meta["annotations"].(map[string]string); !isStrMap {
			t.Fatalf("expected annotations to be coerced to map[string]string, got %T", meta["annotations"])
		}
		res := te.Test(&TriggerTestRequest{
			Expression: `kind == "Rollout" && annotations["owner"] == "checkout-team" && status.phase == "Paused"`,
		})
		if !res.Valid || res.MatchedCount != 1 {
			t.Fatalf("expected coerced annotations CEL test to match 1 record, got %+v", res)
		}
	})
}
