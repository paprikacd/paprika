package intelligence

import (
	"errors"
	"testing"
	"time"
)

func TestTemporalSystemAtlasSpatialStabilityAndModes(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)

	observed, err := BuildINC284TemporalAtlas(AtlasModeObserved, "10:30", "svc-checkout-api", now)
	if err != nil {
		t.Fatalf("build observed atlas: %v", err)
	}
	historical, err := BuildINC284TemporalAtlas(AtlasModeHistorical, "10:08", "svc-checkout-api", now)
	if err != nil {
		t.Fatalf("build historical atlas: %v", err)
	}
	scenario, err := BuildINC284TemporalAtlas(AtlasModeScenario, "10:30", "svc-checkout-api", now)
	if err != nil {
		t.Fatalf("build scenario atlas: %v", err)
	}

	assertAtlasCoordinatesEqual(t, &observed, &historical)
	assertAtlasCoordinatesEqual(t, &observed, &scenario)
	assertAtlasCohortsAndLineStyles(t, &observed, &historical)

	if !scenario.HypotheticalOverlay {
		t.Fatalf("expected scenario overlay flag true")
	}
	if err := GuardAtlasObservedMutation(AtlasModeScenario); !errors.Is(err, ErrScenarioCannotOverwriteObserved) {
		t.Fatalf("expected ErrScenarioCannotOverwriteObserved, got %v", err)
	}
}

func assertAtlasCoordinatesEqual(t *testing.T, a, b *TemporalSystemAtlas) {
	t.Helper()
	if len(a.Nodes) != len(b.Nodes) {
		t.Fatalf("node count mismatch: %d vs %d", len(a.Nodes), len(b.Nodes))
	}
	for i := range a.Nodes {
		if a.Nodes[i].X != b.Nodes[i].X || a.Nodes[i].Y != b.Nodes[i].Y {
			t.Fatalf("node %s moved across atlas modes", a.Nodes[i].ServiceID)
		}
	}
}

func assertAtlasCohortsAndLineStyles(t *testing.T, observed, historical *TemporalSystemAtlas) {
	t.Helper()
	histCheckout := findAtlasNode(historical, "svc-checkout-api")
	obsCheckout := findAtlasNode(observed, "svc-checkout-api")
	if histCheckout == nil || len(histCheckout.Cohorts) != 1 || histCheckout.Cohorts[0].TrafficPct != 100 {
		t.Fatalf("expected historical 10:08 baseline 100%% stable")
	}
	if obsCheckout == nil || len(obsCheckout.Cohorts) != 2 {
		t.Fatalf("expected observed 10:30 split cohorts")
	}
	missing := findAtlasNode(observed, "svc-telemetry-missing")
	if missing == nil || missing.TelemetryState != AtlasTelemetryUnknown {
		t.Fatalf("expected explicit unknown Telemetry missing node")
	}
	styles := map[string]bool{}
	for i := range observed.Edges {
		styles[observed.Edges[i].LineStyle] = true
	}
	if !styles["solid"] || !styles["dashed"] || !styles["dotted"] {
		t.Fatalf("expected solid, dashed, and dotted edge styles, got %+v", styles)
	}
}

func findAtlasNode(a *TemporalSystemAtlas, id string) *AtlasServiceNode {
	for i := range a.Nodes {
		if a.Nodes[i].ServiceID == id {
			return &a.Nodes[i]
		}
	}
	return nil
}

func TestRecoveryRehearsalCandidatesHandoffAndEdgeScenarios(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	ws := BuildINC284RecoveryRehearsal("", now)

	if ws.EffectDispatched || len(ws.Candidates) != 3 {
		t.Fatalf("expected 3 read-only recovery candidates, got dispatched=%t len=%d", ws.EffectDispatched, len(ws.Candidates))
	}
	if ws.Candidates[1].RollbackBinding == nil || ws.Candidates[1].RollbackBinding.RestoreRelease != "checkout-api-v2-8-0" {
		t.Fatalf("expected Plan B to carry #241 rollback binding")
	}
	handoff, err := PrepareRecoveryHandoff(&ws, "plan-a-restore-pool", now)
	if err != nil {
		t.Fatalf("prepare handoff for Plan A: %v", err)
	}
	if handoff.EffectDispatched || !handoff.RevalidationRequiredAtDispatch || handoff.PlanHash != ws.Candidates[0].PlanHash {
		t.Fatalf("unexpected handoff contract: %+v", handoff)
	}
	for i := range ws.FixtureScenarioChecks {
		if !ws.FixtureScenarioChecks[i].Passed {
			t.Fatalf("expected recovery edge scenario %s to pass", ws.FixtureScenarioChecks[i].ScenarioID)
		}
	}
}
