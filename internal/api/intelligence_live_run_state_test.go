package apiserver

import (
	"testing"
	"time"

	"github.com/benebsworth/paprika/internal/intelligence"
	"github.com/benebsworth/paprika/internal/workflows"
)

func TestLiveAgentOpsBoardSaysPausedWhenItsOnlyRunIs(t *testing.T) {
	snap := intelligenceFleetSnapshot{WorkflowRuns: []*workflows.WorkflowRun{{RunID: "run-1", Phase: workflows.RunPaused}}}
	board := buildLiveAgentOpsBoard(&snap, "", time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC))
	if board.Streams[0].State != intelligence.StreamPaused || board.RunState != "paused" {
		t.Fatalf("the run is %q and the board says %q", board.Streams[0].State, board.RunState)
	}
}
