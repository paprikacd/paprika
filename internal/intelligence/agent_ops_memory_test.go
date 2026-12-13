package intelligence

import (
	"testing"
	"time"
)

func TestAgentOpsSupervisionConflictsAndComparison(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	board := BuildINC284AgentOpsBoard(now)

	if board.QueryBudgetUsed != 8 || board.QueryBudgetLimit != 12 {
		t.Fatalf("expected 8/12 initial budget, got %d/%d", board.QueryBudgetUsed, board.QueryBudgetLimit)
	}
	if len(board.Conflicts) != 1 || board.Conflicts[0].LeftLabel != "Metrics 10:15" || board.Conflicts[0].RightLabel != "Traces 10:16:30" {
		t.Fatalf("expected explicit 10:15 vs 10:16:30 conflict")
	}

	newStream, err := CreateSamplingWindowComparisonTask(&board, "conflict-onset-window", now.Add(time.Minute))
	if err != nil || newStream.Role != "Sampling Window Comparator" || board.QueryBudgetUsed != 9 {
		t.Fatalf("unexpected comparison stream or budget: err=%v used=%d", err, board.QueryBudgetUsed)
	}
}

func TestAgentOpsSteeringPreservesBudgetsInFlightAndPositions(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	board := BuildINC284AgentOpsBoard(now)
	origX, origY := board.Streams[0].X, board.Streams[0].Y

	if err := SteerAgentSupervision(&board, "pause_run", "", 0, "", now.Add(time.Minute)); err != nil || board.RunState != "paused" {
		t.Fatalf("pause_run failed: err=%v state=%s", err, board.RunState)
	}
	if err := SteerAgentSupervision(&board, "redirect_scope", "", 4, "Focus on canary pool", now.Add(2*time.Minute)); err != nil {
		t.Fatalf("redirect_scope failed: %v", err)
	}
	if board.QueryBudgetLimit != 16 || board.QueryBudgetUsed != 8 || board.ContinuationCount != 1 {
		t.Fatalf("expected cumulative budget preserved (8/16, cont=1), got %d/%d cont=%d", board.QueryBudgetUsed, board.QueryBudgetLimit, board.ContinuationCount)
	}
	if err := SteerAgentSupervision(&board, "cancel_branch", "stream-topology", 0, "", now.Add(3*time.Minute)); err != nil {
		t.Fatalf("cancel_branch failed: %v", err)
	}
	if board.Streams[3].State != StreamCancelled || !board.Streams[3].InFlightPreserved || len(board.Streams[3].UncertainEffectIDs) == 0 {
		t.Fatalf("expected cancelled branch to preserve in-flight/uncertain state")
	}
	if board.Streams[0].X != origX || board.Streams[0].Y != origY {
		t.Fatalf("graph positions must remain stable across updates")
	}
}

func TestIncidentMemoryContrastFilteringAndTemplateDraft(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 35, 0, 0, time.UTC)
	ws := BuildINC284IncidentMemory("")

	if ws.ExcludedCount != 2 || len(ws.RetrievedPrecedents) != 2 {
		t.Fatalf("expected 2 authorized and 2 excluded precedents, got auth=%d excl=%d", len(ws.RetrievedPrecedents), ws.ExcludedCount)
	}
	if !ws.Quality.ContrastINC219vsINC187OK || ws.Quality.HindsightLeakageCount != 0 || ws.Quality.MissedDifferencesCount != 0 {
		t.Fatalf("unexpected memory quality metrics: %+v", ws.Quality)
	}
	draft, err := PromotePrecedentToTemplateDraft(&ws, "INC-219", "", now)
	if err != nil || draft.Published || draft.AutoEnabled || len(draft.RequiredObservations) != 3 {
		t.Fatalf("unexpected template draft: err=%v draft=%+v", err, draft)
	}
}
