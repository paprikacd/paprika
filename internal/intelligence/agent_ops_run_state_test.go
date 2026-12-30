package intelligence

import (
	"testing"
	"time"
)

func TestSupervisionRunStateFollowsTheStreams(t *testing.T) {
	cases := map[string]struct {
		states []AgentStreamState
		want   string
	}{
		"nobody":                    {nil, "idle"},
		"one at work":               {[]AgentStreamState{StreamPaused, StreamRunning, StreamCompleted}, "active"},
		"only paused":               {[]AgentStreamState{StreamPaused}, "paused"},
		"paused beside blocked":     {[]AgentStreamState{StreamBlocked, StreamPaused}, "paused"},
		"blocked beside done":       {[]AgentStreamState{StreamCompleted, StreamBlocked}, "blocked"},
		"done, one of them stopped": {[]AgentStreamState{StreamCancelled, StreamCompleted}, "completed"},
		"all stopped":               {[]AgentStreamState{StreamCancelled, StreamCancelled}, "cancelled"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			streams := make([]SpecialistWorkStream, len(tc.states))
			for i, state := range tc.states {
				streams[i].State = state
			}
			if got := SupervisionRunState(streams); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSteeringKeepsTheBoardInStepWithItsStreams(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	board := AgentOpsSupervisionBoard{RunState: "active", Streams: []SpecialistWorkStream{{StreamID: "one", State: StreamRunning}}}
	for _, step := range []struct{ action, stream, want string }{
		{"pause_run", "", "paused"},
		{"redirect_scope", "", "paused"}, // More questions do not set a paused agent to work.
		{"cancel_branch", "one", "cancelled"},
	} {
		if err := SteerAgentSupervision(&board, step.action, step.stream, 4, "", now); err != nil {
			t.Fatalf("%s: %v", step.action, err)
		}
		if board.RunState != step.want {
			t.Fatalf("after %s the board says %q, want %q", step.action, board.RunState, step.want)
		}
	}
}
