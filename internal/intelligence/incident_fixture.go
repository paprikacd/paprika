package intelligence

import "time"

// BuildINC284SyntheticCase constructs the canonical Study 09 synthetic incident case (INC-284)
// for checkout-api in Production / omega with competing pool contention, database overload, and
// network regression hypotheses, exact s/ms units, separated canary/stable cohorts, and two
// preserved revisions explaining the shift in leading hypothesis.
func BuildINC284SyntheticCase(referenceNow time.Time) IncidentCase {
	baseDay := referenceNow.UTC().Truncate(24 * time.Hour)
	if baseDay.IsZero() {
		baseDay = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	}
	t1012 := baseDay.Add(10*time.Hour + 12*time.Minute)
	t1015 := baseDay.Add(10*time.Hour + 15*time.Minute)
	t1018 := baseDay.Add(10*time.Hour + 18*time.Minute)
	t1030 := baseDay.Add(10*time.Hour + 30*time.Minute)

	scope := IncidentScope{
		Namespace:   "production",
		Project:     "commerce",
		Application: "checkout-api",
		Environment: "production",
		Cluster:     "omega",
	}
	evidence := buildINC284Evidence(t1012, t1015, t1018, t1030)
	hypotheses := buildINC284Hypotheses(&scope)
	revisions := buildINC284Revisions(t1015, t1018, hypotheses)
	nodes, edges := buildINC284Canvas()

	return IncidentCase{
		SchemaVersion:           IncidentCaseSchemaVersion,
		CaseID:                  "INC-284",
		Title:                   "Checkout is waiting for connections",
		WorkingTheoryLabel:      "Working theory",
		Summary:                 "Canary release v2.8.1 (20% traffic) reduced DB_POOL_MAX from 50 to 5; canary p95 rose to 1.24 s (5xx 4.8%) with 730 ms connection wait while stable v2.8.0 stayed 210 ms (5xx 0.2%) and Postgres stayed healthy (CPU 38%, query p95 24 ms).",
		Scope:                   scope,
		WindowStart:             t1012,
		WindowEndExclusive:      t1030,
		SnapshotAt:              t1030,
		LinkedCasebookID:        "cb-inc-284-1030",
		CurrentRevision:         2,
		LeadingHypothesisID:     hypotheses[0].HypothesisID,
		ComparisonsComplete:     4,
		OpenQuestionsCount:      1,
		Timeline:                buildINC284Timeline(t1012, t1015, t1018, t1030),
		Evidence:                evidence,
		CanvasNodes:             nodes,
		CanvasEdges:             edges,
		Hypotheses:              hypotheses,
		Revisions:               revisions,
		CreatedAt:               t1015,
		UpdatedAt:               t1030,
		HypothesisBoundaryNote:  IncidentHypothesisBoundaryNotice,
		OperationalBoundaryNote: IncidentOperationalEffectBoundaryNotice,
	}
}

func buildINC284Timeline(t1012, t1015, t1018, t1030 time.Time) []IncidentTimelineEvent {
	return []IncidentTimelineEvent{
		{EventID: "tl-1012", TimeLabel: "10:12", OccurredAt: t1012, Title: "Release", Detail: "v2.8.1 · Canary (20%)", Kind: "release", EvidenceID: "E-01"},
		{EventID: "tl-1015", TimeLabel: "10:15", OccurredAt: t1015, Title: "First symptom", Detail: "Canary latency (1.24 s) and 5xx (4.8%) increase", Kind: "symptom", EvidenceID: "E-14"},
		{EventID: "tl-1018", TimeLabel: "10:18", OccurredAt: t1018, Title: "Investigation", Detail: "Traces (E-17), DB_POOL_MAX diff, cohort & DB comparators", Kind: "investigation", EvidenceID: "E-17"},
		{EventID: "tl-1030", TimeLabel: "10:30", OccurredAt: t1030, Title: "Snapshot", Detail: "Production / omega", Kind: "snapshot", EvidenceID: "E-19"},
	}
}

func buildINC284Evidence(t1012, t1015, t1018, t1030 time.Time) []IncidentEvidenceRef {
	return []IncidentEvidenceRef{
		{
			EvidenceID:          "E-01",
			Kind:                EvidenceKindReleaseEvent,
			State:               EvidenceObserved,
			Title:               "Release v2.8.1",
			Summary:             "Canary release v2.8.1 rolled out to 20% of checkout-api traffic at 10:12 UTC.",
			DisplayValue:        "v2.8.1 · Canary (20%)",
			Population:          "canary",
			Revision:            "v2.8.1",
			ObservedAt:          t1012,
			CapturedAt:          t1030,
			CasebookID:          "cb-inc-284-1030",
			SourceQueryIdentity: "paprika.releases/checkout-api@v2.8.1",
		},
		buildINC284CohortEvidence(t1015, t1030),
		buildINC284ConfigDiffEvidence(t1012, t1030),
		buildINC284TraceEvidence(t1018, t1030),
		buildINC284DatabaseEvidence(t1012, t1018, t1030),
	}
}

func buildINC284CohortEvidence(t1015, t1030 time.Time) IncidentEvidenceRef {
	return IncidentEvidenceRef{
		EvidenceID:          "E-14",
		Kind:                EvidenceKindCohortComparison,
		State:               EvidenceObserved,
		Title:               "Revision comparison (Canary vs Stable)",
		Summary:             "Canary p95 latency regressed to 1.24 s (5xx 4.8%) while stable v2.8.0 stayed at 210 ms (5xx 0.2%).",
		DisplayValue:        "Canary 1.24 s / Stable 210 ms",
		Unit:                "s",
		Population:          "canary vs stable",
		Revision:            "v2.8.1 vs v2.8.0",
		ObservedAt:          t1015,
		CapturedAt:          t1030,
		CasebookID:          "cb-inc-284-1030",
		SourceQueryIdentity: "promql:checkout_http_duration_p95_by_revision",
		CohortComparison: &CohortComparisonDetail{
			MetricName:     "checkout_api_http_request_duration_p95",
			WindowStart:    t1015,
			WindowEnd:      t1030,
			ComparisonNote: "Canary (20% traffic, v2.8.1) and Stable (80% traffic, v2.8.0) remain separated; seconds and milliseconds are preserved verbatim.",
			Cohorts: []CohortMetricReading{
				{Population: "canary", Revision: "v2.8.1", TrafficPct: 20, LatencyP95: 1.24, LatencyUnit: "s", ErrorRate5xx: 4.8, ErrorRateUnit: "%", SampleCount: 14820},
				{Population: "stable", Revision: "v2.8.0", TrafficPct: 80, LatencyP95: 210, LatencyUnit: "ms", ErrorRate5xx: 0.2, ErrorRateUnit: "%", SampleCount: 59140},
			},
		},
	}
}

func buildINC284ConfigDiffEvidence(t1012, t1030 time.Time) IncidentEvidenceRef {
	return IncidentEvidenceRef{
		EvidenceID:          "E-16",
		Kind:                EvidenceKindConfigDiff,
		State:               EvidenceObserved,
		Title:               "DB config diff (DB_POOL_MAX)",
		Summary:             "Canary revision v2.8.1 reduced DB_POOL_MAX from 50 to 5 in deployment checkout-api-canary.",
		DisplayValue:        "DB_POOL_MAX: 50 → 5",
		Population:          "canary",
		Revision:            "v2.8.1",
		ObservedAt:          t1012,
		CapturedAt:          t1030,
		CasebookID:          "cb-inc-284-1030",
		SourceQueryIdentity: "paprika.diff/checkout-api/v2.8.0..v2.8.1",
		ConfigDiff: &ConfigDiffEvidenceDetail{
			Revision:       "v2.8.1",
			BaseRevision:   "v2.8.0",
			TargetResource: "Deployment/production/checkout-api-canary",
			Cohort:         "canary",
			Entries: []ConfigDiffEntry{
				{Key: "DB_POOL_MAX", BeforeValue: "50", AfterValue: "5", Source: "config/checkout-api/env.yaml"},
			},
		},
	}
}

func buildINC284TraceEvidence(t1018, t1030 time.Time) IncidentEvidenceRef {
	return IncidentEvidenceRef{
		EvidenceID:          "E-17",
		Kind:                EvidenceKindTrace,
		State:               EvidenceObserved,
		Title:               "Connection wait trace segment (E-17)",
		Summary:             "Checkout trace E-17 at 10:18 UTC spent 730 ms waiting for a pooled DB connection out of ≈ 1.3 s total.",
		DisplayValue:        "730 ms (≈ 1.3 s total)",
		Unit:                "ms",
		Population:          "canary",
		Revision:            "v2.8.1",
		ObservedAt:          t1018,
		CapturedAt:          t1030,
		CasebookID:          "cb-inc-284-1030",
		SourceQueryIdentity: "tempo:trace/tr-inc284-e17",
		Trace: &TraceEvidenceDetail{
			TraceID:        "tr-inc284-e17",
			Operation:      "POST /api/v1/checkout",
			Revision:       "v2.8.1",
			Population:     "canary",
			TotalDuration:  1.3,
			TotalUnit:      "s",
			HighlightLabel: "Connection wait",
			HighlightValue: 730,
			HighlightUnit:  "ms",
			CapturedAt:     t1018,
			SourceProvider: "tempo-prod-omega",
			Segments: []TraceSegment{
				{SegmentID: "seg-1", Label: "Auth & validation", Category: "other", DurationMs: 95, Unit: "ms", SharePct: 7.3},
				{SegmentID: "seg-2", Label: "Connection wait (checkout pool)", Category: "wait", DurationMs: 730, Unit: "ms", SharePct: 56.2},
				{SegmentID: "seg-3", Label: "SQL checkout insert", Category: "query", DurationMs: 24, Unit: "ms", SharePct: 1.8},
				{SegmentID: "seg-4", Label: "Payment gateway & serialization", Category: "other", DurationMs: 451, Unit: "ms", SharePct: 34.7},
			},
		},
	}
}

func buildINC284DatabaseEvidence(t1012, t1018, t1030 time.Time) IncidentEvidenceRef {
	return IncidentEvidenceRef{
		EvidenceID:          "E-19",
		Kind:                EvidenceKindQueryReceipt,
		State:               EvidenceObserved,
		Title:               "Database health query receipt",
		Summary:             "Primary Postgres remained healthy at CPU 38% and query p95 24 ms during the canary spike.",
		DisplayValue:        "CPU 38% · query p95 24 ms",
		Unit:                "ms",
		Population:          "shared-database",
		Revision:            "pg-16.4",
		ObservedAt:          t1018,
		CapturedAt:          t1030,
		CasebookID:          "cb-inc-284-1030",
		SourceQueryIdentity: "promql:pg_primary_cpu_and_query_p95",
		QueryReceipt: &QueryReceiptDetail{
			ReceiptID:       "qr-inc284-db-1018",
			Provider:        "prometheus-omega",
			Query:           `max(pg_cpu_utilization_pct{cluster="omega",db="checkout"}) and histogram_quantile(0.95, rate(pg_query_duration_ms_bucket{db="checkout"}[5m]))`,
			ExecutedAt:      t1018,
			WindowStart:     t1012,
			WindowEnd:       t1030,
			CoverageSummary: "18/18 minute samples observed (100% coverage)",
			DurationMs:      42,
			ResultSummary:   "CPU 38%, query p95 24 ms, zero lock-wait surge",
			Unit:            "ms",
			Population:      "shared-database",
		},
	}
}

func buildINC284Hypotheses(scope *IncidentScope) []Hypothesis {
	return []Hypothesis{
		{
			HypothesisID:          "hyp-pool-contention",
			Rank:                  1,
			Title:                 "Pool contention",
			MechanismSummary:      "Canary release v2.8.1 reduced DB_POOL_MAX from 50 to 5, causing checkout requests to queue 730 ms for connections while stable v2.8.0 and Postgres stayed healthy.",
			State:                 StateInferred,
			SupportLevel:          SupportLeading,
			WorkingTheoryLabel:    "Working theory",
			SupportingEvidenceIDs: []string{"E-16", "E-14", "E-17"},
			MissingEvidence: []MissingEvidenceItem{
				{
					ItemID:      "miss-wait-by-rev",
					Description: "Matched connection-wait span comparison on stable v2.8.0 traces",
					SignalClass: "trace",
					Reason:      "Only canary trace E-17 wait duration has been sampled so far; stable wait distribution is not yet confirmed.",
				},
			},
			NextDiscriminatingTest: &DiscriminatingTestSpec{
				TestID:         "test-compare-wait-by-revision",
				Question:       "Compare wait by revision",
				ActionID:       "compare-connection-wait-by-revision",
				ActionVersion:  "1.0.0",
				ExpectedSignal: "Stable v2.8.0 connection wait p95 remains < 15 ms while canary v2.8.1 stays > 500 ms.",
				TargetScope:    *scope,
				Inputs:         map[string]string{"canary_revision": "v2.8.1", "stable_revision": "v2.8.0", "window": "10:15..10:30 UTC"},
			},
		},
		{
			HypothesisID:             "hyp-database-overload",
			Rank:                     2,
			Title:                    "Database overload",
			MechanismSummary:         "Shared checkout Postgres saturating CPU or lock queues and slowing all checkout queries.",
			State:                    StateDisproved,
			SupportLevel:             SupportWeak,
			WorkingTheoryLabel:       "Weak support",
			SupportingEvidenceIDs:    []string{"E-14"},
			ContradictingEvidenceIDs: []string{"E-19", "E-14"},
			MissingEvidence: []MissingEvidenceItem{
				{
					ItemID:      "miss-pg-locks",
					Description: "Per-table lock wait histogram for checkout_orders",
					SignalClass: "metric",
					Reason:      "Aggregate CPU (38%) and query p95 (24 ms) contradict global overload, though per-table lock check remains optional.",
				},
			},
			NextDiscriminatingTest: &DiscriminatingTestSpec{
				TestID:         "test-db-saturation",
				Question:       "Verify Postgres lock queues and active sessions",
				ActionID:       "inspect-database-saturation",
				ActionVersion:  "1.0.0",
				ExpectedSignal: "Active backend count and lock wait time stay flat despite canary 5xx rise.",
				TargetScope:    *scope,
			},
		},
		{
			HypothesisID:          "hyp-network-regression",
			Rank:                  3,
			Title:                 "Network regression",
			MechanismSummary:      "Pod-to-database packet loss or cross-AZ latency regression affecting canary pods.",
			State:                 StatePending,
			SupportLevel:          SupportUntested,
			WorkingTheoryLabel:    "Untested",
			SupportingEvidenceIDs: []string{},
			MissingEvidence: []MissingEvidenceItem{
				{
					ItemID:      "miss-az-rtt",
					Description: "Pod-to-DB TCP RTT and retransmit telemetry by revision",
					SignalClass: "network",
					Reason:      "No network telemetry comparison has been executed for v2.8.1 vs v2.8.0 yet.",
				},
			},
			NextDiscriminatingTest: &DiscriminatingTestSpec{
				TestID:         "test-network-rtt",
				Question:       "Compare pod-to-DB RTT across canary and stable nodes",
				ActionID:       "compare-cross-az-network-rtt",
				ActionVersion:  "1.0.0",
				ExpectedSignal: "TCP RTT difference < 2 ms rules out network path regression.",
				TargetScope:    *scope,
			},
		},
	}
}

func buildINC284Revisions(t1015, t1018 time.Time, hyps []Hypothesis) []HypothesisRevision {
	rev1 := HypothesisRevision{
		Revision:             1,
		RecordedAt:           t1015,
		Actor:                "alert-triage",
		LeadingHypothesisID:  hyps[1].HypothesisID,
		MaterialChangeReason: "Initial symptom alert: canary p95 latency spiked to 1.24 s (5xx 4.8%) three minutes after v2.8.1 rollout; database telemetry and config diff not yet collected.",
		KnownEvidenceIDs:     []string{"E-01", "E-14"},
		HypothesisStates: []HypothesisRevisionSnapshot{
			{HypothesisID: hyps[1].HypothesisID, Title: hyps[1].Title, State: StateInferred, SupportLevel: SupportLeading, SupportingEvidenceIDs: []string{"E-14"}},
			{HypothesisID: hyps[0].HypothesisID, Title: hyps[0].Title, State: StatePending, SupportLevel: SupportUntested, SupportingEvidenceIDs: []string{}},
			{HypothesisID: hyps[2].HypothesisID, Title: hyps[2].Title, State: StatePending, SupportLevel: SupportUntested, SupportingEvidenceIDs: []string{}},
		},
	}
	rev1.Digest = ComputeRevisionDigest(&rev1)

	rev2 := HypothesisRevision{
		Revision:                    2,
		RecordedAt:                  t1018,
		Actor:                       "incident-intelligence",
		LeadingHypothesisID:         hyps[0].HypothesisID,
		PreviousLeadingHypothesisID: hyps[1].HypothesisID,
		LeadingChanged:              true,
		MaterialChangeReason:        "Canary config diff showed DB_POOL_MAX dropped from 50 to 5, trace E-17 showed 730 ms connection wait (≈ 1.3 s total), stable cohort stayed 210 ms (5xx 0.2%), and Database stayed at CPU 38% / query p95 24 ms — shifting leading hypothesis from Database overload to Pool contention.",
		KnownEvidenceIDs:            []string{"E-01", "E-14", "E-16", "E-17", "E-19"},
		HypothesisStates: []HypothesisRevisionSnapshot{
			{HypothesisID: hyps[0].HypothesisID, Title: hyps[0].Title, State: hyps[0].State, SupportLevel: hyps[0].SupportLevel, SupportingEvidenceIDs: hyps[0].SupportingEvidenceIDs},
			{HypothesisID: hyps[1].HypothesisID, Title: hyps[1].Title, State: hyps[1].State, SupportLevel: hyps[1].SupportLevel, SupportingEvidenceIDs: hyps[1].SupportingEvidenceIDs, ContradictingEvidenceIDs: hyps[1].ContradictingEvidenceIDs},
			{HypothesisID: hyps[2].HypothesisID, Title: hyps[2].Title, State: hyps[2].State, SupportLevel: hyps[2].SupportLevel, SupportingEvidenceIDs: hyps[2].SupportingEvidenceIDs},
		},
	}
	rev2.Digest = ComputeRevisionDigest(&rev2)
	return []HypothesisRevision{rev1, rev2}
}

func buildINC284Canvas() ([]EvidenceCanvasNode, []EvidenceCanvasEdge) {
	nodes := []EvidenceCanvasNode{
		{NodeID: "node-release", Title: "Release v2.8.1", Subtitle: "10:12 UTC · Canary (20%)", PrimaryReading: "v2.8.1", SecondaryReading: "Canary 20%", State: StateObserved, EvidenceID: "E-01", Cohort: "canary", X: 18, Y: 36},
		{NodeID: "node-config-diff", Title: "DB config diff", Subtitle: "DB_POOL_MAX", PrimaryReading: "- 50  →  + 5", SecondaryReading: "checkout-api-canary", State: StateObserved, EvidenceID: "E-16", Cohort: "canary", X: 318, Y: 36},
		{NodeID: "node-connection-wait", Title: "Connection wait", Subtitle: "Trace E-17 · 10:18", PrimaryReading: "730 ms", SecondaryReading: "Trace segment ≈ 1.3 s", State: StateObserved, EvidenceID: "E-17", Cohort: "canary", X: 318, Y: 194},
		{NodeID: "node-canary-p95", Title: "Canary p95", Subtitle: "v2.8.1 (20%)", PrimaryReading: "1.24 s", SecondaryReading: "5xx 4.8%", State: StateObserved, EvidenceID: "E-14", Cohort: "canary", X: 616, Y: 112},
		{NodeID: "node-stable-p95", Title: "Stable p95", Subtitle: "v2.8.0 (80%)", PrimaryReading: "210 ms", SecondaryReading: "5xx 0.2%", State: StateObserved, EvidenceID: "E-14", Cohort: "stable", X: 616, Y: 274},
		{NodeID: "node-database", Title: "Database", Subtitle: "Postgres primary · omega", PrimaryReading: "CPU 38%", SecondaryReading: "query p95 24 ms", State: StateObserved, EvidenceID: "E-19", Cohort: "shared-database", X: 318, Y: 356},
	}
	edges := []EvidenceCanvasEdge{
		{EdgeID: "edge-release-config", FromNodeID: "node-release", ToNodeID: "node-config-diff", Label: "Observed change", RelationKind: "observed_link"},
		{EdgeID: "edge-config-wait", FromNodeID: "node-config-diff", ToNodeID: "node-connection-wait", Label: "Possible mechanism", RelationKind: "inferred_mechanism"},
		{EdgeID: "edge-wait-canary", FromNodeID: "node-connection-wait", ToNodeID: "node-canary-p95", Label: "Revision comparison", RelationKind: "comparison"},
		{EdgeID: "edge-wait-stable", FromNodeID: "node-connection-wait", ToNodeID: "node-stable-p95", Label: "Revision comparison", RelationKind: "comparison"},
		{EdgeID: "edge-wait-db", FromNodeID: "node-connection-wait", ToNodeID: "node-database", Label: "Possible mechanism (contradicted)", RelationKind: "contradiction"},
	}
	return nodes, edges
}
