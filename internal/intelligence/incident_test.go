package intelligence

import (
	"errors"
	"testing"
	"time"
)

func TestINC284SyntheticCaseValidityAndQuality(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	c := BuildINC284SyntheticCase(now)

	if err := ValidateIncidentCase(&c); err != nil {
		t.Fatalf("expected valid INC-284 case, got error: %v", err)
	}

	report := EvaluateIncidentCaseQuality([]IncidentCase{c})
	if !report.Passed {
		t.Fatalf("expected INC-284 quality report to pass, got findings: %+v", report.Findings)
	}
	if report.Metrics.UnsupportedClaimsCount != 0 || report.Metrics.MissedContradictionsCount != 0 {
		t.Fatalf("unexpected claim/contradiction metrics: %+v", report.Metrics)
	}
	if report.Metrics.UnitPreservationViolations != 0 || report.Metrics.PopulationMixViolations != 0 || !report.Metrics.RevisionIntegrityValid {
		t.Fatalf("unexpected unit/population/revision metrics: %+v", report.Metrics)
	}
	assertINC284UnitsAndCohorts(t, &c)
	assertINC284Revisions(t, &c)
}

func assertINC284UnitsAndCohorts(t *testing.T, c *IncidentCase) {
	t.Helper()
	evByID := make(map[string]*IncidentEvidenceRef, len(c.Evidence))
	for i := range c.Evidence {
		evByID[c.Evidence[i].EvidenceID] = &c.Evidence[i]
	}
	cohortEv := evByID["E-14"]
	if cohortEv == nil || cohortEv.CohortComparison == nil || len(cohortEv.CohortComparison.Cohorts) != 2 {
		t.Fatalf("expected E-14 cohort comparison with 2 cohorts")
	}
	assertCohortReading(t, &cohortEv.CohortComparison.Cohorts[0], "canary", 1.24, "s", 4.8)
	assertCohortReading(t, &cohortEv.CohortComparison.Cohorts[1], "stable", 210, "ms", 0.2)

	traceEv := evByID["E-17"]
	if traceEv == nil || traceEv.Trace == nil {
		t.Fatalf("expected E-17 trace evidence")
	}
	if traceEv.Trace.HighlightValue != 730 || traceEv.Trace.HighlightUnit != "ms" || traceEv.Trace.TotalDuration != 1.3 || traceEv.Trace.TotalUnit != "s" {
		t.Fatalf("unexpected trace reading: %+v", traceEv.Trace)
	}
}

func assertCohortReading(t *testing.T, got *CohortMetricReading, pop string, p95 float64, unit string, err5xx float64) {
	t.Helper()
	if got.Population != pop || got.LatencyP95 != p95 || got.LatencyUnit != unit || got.ErrorRate5xx != err5xx {
		t.Fatalf("unexpected %s cohort reading: %+v", pop, got)
	}
}

func assertINC284Revisions(t *testing.T, c *IncidentCase) {
	t.Helper()
	if len(c.Revisions) != 2 {
		t.Fatalf("expected 2 revisions, got %d", len(c.Revisions))
	}
	if len(c.Revisions[0].KnownEvidenceIDs) != 2 {
		t.Fatalf("expected 2 evidence items known at revision 1, got %v", c.Revisions[0].KnownEvidenceIDs)
	}
	if !c.Revisions[1].LeadingChanged || c.Revisions[1].PreviousLeadingHypothesisID != "hyp-database-overload" || c.Revisions[1].LeadingHypothesisID != "hyp-pool-contention" {
		t.Fatalf("expected revision 2 to record shift from db overload to pool contention: %+v", c.Revisions[1])
	}
}

func TestDispatchHypothesisTestScopeAndRegistryEnforcement(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 31, 0, 0, time.UTC)
	c := BuildINC284SyntheticCase(now)
	catalog := DefaultDiagnosticActionCatalog(c.Scope.Namespace, c.Scope.Project)

	if _, err := DispatchHypothesisTest(&c, &DispatchHypothesisTestInput{
		HypothesisID:  "hyp-pool-contention",
		ActionID:      "arbitrary-shell-script",
		ActionVersion: "1.0.0",
		TargetScope:   c.Scope,
		Actor:         "ada",
	}, catalog, now); !errors.Is(err, ErrActionNotRegistered) {
		t.Fatalf("expected ErrActionNotRegistered, got %v", err)
	}

	if _, err := DispatchHypothesisTest(&c, &DispatchHypothesisTestInput{
		HypothesisID:  "hyp-pool-contention",
		ActionID:      "kubernetes.patch-env",
		ActionVersion: "v2",
		TargetScope:   c.Scope,
		Actor:         "ada",
	}, catalog, now); !errors.Is(err, ErrMutatingActionForbidden) {
		t.Fatalf("expected ErrMutatingActionForbidden, got %v", err)
	}

	badScope := c.Scope
	badScope.Application = "payments-api"
	if _, err := DispatchHypothesisTest(&c, &DispatchHypothesisTestInput{
		HypothesisID:  "hyp-pool-contention",
		ActionID:      "compare-connection-wait-by-revision",
		ActionVersion: "1.0.0",
		TargetScope:   badScope,
		Actor:         "ada",
	}, catalog, now); !errors.Is(err, ErrHypothesisTestOutOfScope) {
		t.Fatalf("expected ErrHypothesisTestOutOfScope, got %v", err)
	}

	beforeSupportCount := len(c.Hypotheses[0].SupportingEvidenceIDs)
	exec, err := DispatchHypothesisTest(&c, &DispatchHypothesisTestInput{
		HypothesisID: "hyp-pool-contention",
		Actor:        "ada",
	}, catalog, now)
	if err != nil {
		t.Fatalf("expected scoped test dispatch to succeed, got %v", err)
	}
	if exec.Status != TestStatusPending || exec.CountsAsSupport {
		t.Fatalf("expected pending test excluded from support, got %+v", exec)
	}
	if len(c.Hypotheses[0].SupportingEvidenceIDs) != beforeSupportCount || c.CurrentRevision != 3 {
		t.Fatalf("pending test must not append support and must advance revision to 3")
	}

	if _, promoteErr := RecordHypothesisTestOutcome(&c, &RecordHypothesisTestOutcomeInput{
		HypothesisID:       "hyp-pool-contention",
		ExecutionID:        exec.ExecutionID,
		Status:             TestStatusPending,
		SupportsHypothesis: true,
		Actor:              "ada",
	}, now.Add(time.Minute)); !errors.Is(promoteErr, ErrPendingTestPromotedAsSupport) {
		t.Fatalf("expected ErrPendingTestPromotedAsSupport, got %v", promoteErr)
	}

	doneExec, err := RecordHypothesisTestOutcome(&c, &RecordHypothesisTestOutcomeInput{
		HypothesisID:  "hyp-pool-contention",
		ExecutionID:   exec.ExecutionID,
		Status:        TestStatusCompleted,
		ResultSummary: "Stable v2.8.0 connection wait p95 measured 8 ms vs canary v2.8.1 730 ms.",
		ProducedEvidence: &IncidentEvidenceRef{
			EvidenceID:          "E-20",
			Kind:                EvidenceKindQueryReceipt,
			State:               EvidenceObserved,
			Title:               "Connection wait comparison by revision",
			Summary:             "Stable v2.8.0 wait p95 is 8 ms; canary v2.8.1 wait p95 is 730 ms.",
			DisplayValue:        "Canary 730 ms / Stable 8 ms",
			Unit:                "ms",
			Population:          "canary vs stable",
			SourceQueryIdentity: "tempo:wait_p95_by_revision",
		},
		SupportsHypothesis:   true,
		MaterialChangeReason: "Discriminating test confirmed 8 ms stable wait vs 730 ms canary wait.",
		Actor:                "ada",
	}, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("expected outcome recording to succeed, got %v", err)
	}
	if !doneExec.CountsAsSupport || doneExec.Status != TestStatusCompleted || c.OpenQuestionsCount != 0 {
		t.Fatalf("expected completed test to record support and resolve open question: %+v", doneExec)
	}
	if err := ValidateIncidentCase(&c); err != nil {
		t.Fatalf("expected valid case after outcome recording, got %v", err)
	}
}

func TestQualityEvaluatorDetectsUnsupportedClaimsAndMissedContradictions(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	flawed := BuildINC284SyntheticCase(now)

	flawed.Hypotheses[0].SupportingEvidenceIDs = nil
	flawed.Hypotheses[1].ContradictingEvidenceIDs = nil
	flawed.Evidence[1].CohortComparison.Cohorts[1].LatencyUnit = "s"

	report := EvaluateIncidentCaseQuality([]IncidentCase{flawed})
	if report.Passed {
		t.Fatalf("expected flawed case to fail quality evaluation")
	}
	if report.Metrics.UnsupportedClaimsCount == 0 || report.Metrics.MissedContradictionsCount == 0 || report.Metrics.UnitPreservationViolations == 0 {
		t.Fatalf("expected unsupported, contradiction, and unit violations, got %+v", report.Metrics)
	}
}
