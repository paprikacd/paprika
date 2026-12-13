package intelligence

import (
	"testing"
	"time"
)

func TestMissionDashboardCompilerAndRepairs(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	plan := CompileMissionDashboard(
		"Explain why checkout slowed after the release",
		[]string{"timeseries", "3d_mesh_force_graph"},
		[]string{"prometheus-omega", "paprika.diff"},
		now,
	)

	if !plan.DraftOnly || plan.AutoSaved {
		t.Fatalf("mission dashboard must compile as draft-only without auto-saving")
	}
	var hasMissingTempo, hasUnsupportedCap, hasUnitRepair bool
	for i := range plan.Repairs {
		switch plan.Repairs[i].IssueCode {
		case "missing_source":
			hasMissingTempo = true
		case "unsupported_capability":
			hasUnsupportedCap = true
		case "unit_conversion":
			hasUnitRepair = true
		}
	}
	if !hasMissingTempo || !hasUnsupportedCap || !hasUnitRepair {
		t.Fatalf("expected missing_source, unsupported_capability, and unit_conversion repairs: %+v", plan.Repairs)
	}
}

func TestResilienceRiskWorkspaceBoundariesAndReuse(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	ws := BuildResilienceRiskWorkspace(now)

	if !ws.AutonomousDispatchBlocked || len(ws.Concerns) != 3 {
		t.Fatalf("expected 3 ranked concerns with autonomous dispatch blocked")
	}
	if ws.Concerns[0].EpistemicKind != "observed_degradation" || ws.Concerns[1].EpistemicKind != "inferred_risk" {
		t.Fatalf("expected distinct observed_degradation vs inferred_risk classifications")
	}
	if ws.Evaluation.FalseAlarmRate <= 0 || ws.Evaluation.UsefulLeadTimeMinutes <= 0 {
		t.Fatalf("expected quantitative scenario evaluation metrics: %+v", ws.Evaluation)
	}
}

func TestAIWorkloadTraceDistinctSignalsAndPrivacyBounds(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	ws := BuildAIWorkloadTraceFixture(now)

	if ws.PrivacyPolicy.RawPromptsCaptured || !ws.PrivacyPolicy.MetadataOnlySufficient || ws.PrivacyPolicy.RetentionDays <= 0 {
		t.Fatalf("expected metadata-first bounded privacy policy: %+v", ws.PrivacyPolicy)
	}
	var foundUnavailableEval, foundUnavailableCost bool
	for i := range ws.Spans {
		sp := &ws.Spans[i]
		if !sp.EvalAvailable && sp.EvalScore == 0 {
			foundUnavailableEval = true
		}
		if !sp.CostAvailable && !sp.UsageAvailable {
			foundUnavailableCost = true
		}
	}
	if !foundUnavailableEval || !foundUnavailableCost {
		t.Fatalf("expected explicit unavailable eval and cost flags rather than coercing missing values to 0")
	}
	if len(ws.CohortComparisons) != 2 || !ws.CohortComparisons[0].CompatibleCohort {
		t.Fatalf("expected compatible prompt revision cohort comparison")
	}
}
