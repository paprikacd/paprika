package intelligence

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// AgentOpsBudgetNotice enforces cumulative continuation budgets without resetting prior spend.
	AgentOpsBudgetNotice = "Query and model budgets accumulate across continuations without resetting prior spend; pausing or cancelling preserves in-flight work and uncertain external effects."

	// AgentOpsConflictNotice keeps specialist disagreements visible until an explicit comparison resolves them.
	AgentOpsConflictNotice = "Conflicting observations (such as differing metrics vs trace first-symptom timestamps) stay explicitly surfaced until resolved by a dedicated comparison task."
)

// Sentinel errors for Agent Operations supervision (#272).
var (
	ErrAgentStreamNotFound   = errors.New("agent specialist stream not found")
	ErrAgentConflictNotFound = errors.New("agent disagreement conflict not found")
	ErrInvalidSteeringAction = errors.New("invalid steering action")
)

// AgentStreamState classifies the authoritative runtime status of one specialist work stream.
type AgentStreamState string

const (
	StreamCompleted AgentStreamState = "completed"
	StreamRunning   AgentStreamState = "running"
	StreamBlocked   AgentStreamState = "blocked"
	StreamPaused    AgentStreamState = "paused"
	StreamCancelled AgentStreamState = "cancelled"
)

// SpecialistWorkStream represents one bounded specialist agent stream linked to #264/#265/#269.
type SpecialistWorkStream struct {
	StreamID           string           `json:"streamId"`
	Role               string           `json:"role"` // Change Analyst | Trace Investigator | Metric Analyst | Topology Mapper | Plan Reviewer
	TaskTitle          string           `json:"taskTitle"`
	LinkedAgentTaskID  string           `json:"linkedAgentTaskId"`
	LinkedRunID        string           `json:"linkedRunId"`
	State              AgentStreamState `json:"state"`
	OutputEvidenceID   string           `json:"outputEvidenceId,omitempty"`
	OutputSummary      string           `json:"outputSummary"`
	SourceIdentity     string           `json:"sourceIdentity"`
	QueriesUsed        int32            `json:"queriesUsed"`
	QueryBudgetLimit   int32            `json:"queryBudgetLimit"`
	InFlightPreserved  bool             `json:"inFlightPreserved,omitempty"`
	UncertainEffectIDs []string         `json:"uncertainEffectIds,omitempty"`
	AvailableActions   []string         `json:"availableActions"`
	Namespace          string           `json:"namespace,omitempty"`
	Project            string           `json:"project,omitempty"`
	// Fixed coordinates remain strictly invariant across elapsed-time ticks.
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// AgentEvidenceConflict surfaces an explicit disagreement between specialist streams.
type AgentEvidenceConflict struct {
	ConflictID          string   `json:"conflictId"`
	Title               string   `json:"title"`
	Description         string   `json:"description"`
	LeftStreamID        string   `json:"leftStreamId"`
	LeftLabel           string   `json:"leftLabel"` // e.g. "Metrics 10:15"
	RightStreamID       string   `json:"rightStreamId"`
	RightLabel          string   `json:"rightLabel"` // e.g. "Traces 10:16:30"
	Status              string   `json:"status"`     // open | comparing | resolved
	ComparisonTaskID    string   `json:"comparisonTaskId,omitempty"`
	SourceReceiptStatus string   `json:"sourceReceiptStatus"` // Returned | Pending | Unavailable
	ResolutionSummary   string   `json:"resolutionSummary,omitempty"`
	AffectedMetricRows  []string `json:"affectedMetricRows,omitempty"`
}

// AgentOpsEvaluationMetrics measures operator correction burden and evidence retrieval effort.
type AgentOpsEvaluationMetrics struct {
	OperatorCorrectionBurdenScore float64 `json:"operatorCorrectionBurdenScore"` // lower is better (0.0 - 1.0)
	EvidenceRetrievalClicks       int32   `json:"evidenceRetrievalClicks"`
	UnresolvedConflictCount       int32   `json:"unresolvedConflictCount"`
	GraphPositionStabilityValid   bool    `json:"graphPositionStabilityValid"`
}

// AgentOpsSupervisionBoard is the persisted supervision view for #272 Agent Operations.
type AgentOpsSupervisionBoard struct {
	BoardID                  string                    `json:"boardId"`
	IncidentCaseID           string                    `json:"incidentCaseId"`
	Objective                string                    `json:"objective"`
	Scope                    IncidentScope             `json:"scope"`
	SnapshotLabel            string                    `json:"snapshotLabel"`
	RunState                 string                    `json:"runState"` // idle | active | paused | blocked | completed | cancelled
	LeadingHypothesisSummary string                    `json:"leadingHypothesisSummary"`
	QueryBudgetUsed          int32                     `json:"queryBudgetUsed"`
	QueryBudgetLimit         int32                     `json:"queryBudgetLimit"`
	ContinuationCount        int32                     `json:"continuationCount"`
	SelectedWorkItemID       string                    `json:"selectedWorkItemId"`
	Streams                  []SpecialistWorkStream    `json:"streams"`
	Conflicts                []AgentEvidenceConflict   `json:"conflicts"`
	Evaluation               AgentOpsEvaluationMetrics `json:"evaluation"`
	BudgetNotice             string                    `json:"budgetNotice"`
	ConflictNotice           string                    `json:"conflictNotice"`
	UpdatedAt                time.Time                 `json:"updatedAt"`
}

// BuildINC284AgentOpsBoard constructs Study 12's supervision board with 5 specialist streams,
// 8/12 query budget, and the explicit Metrics 10:15 vs Traces 10:16:30 timestamp disagreement.
func BuildINC284AgentOpsBoard(referenceNow time.Time) AgentOpsSupervisionBoard {
	now := referenceNow.UTC()
	if now.IsZero() {
		now = time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	}
	scope := IncidentScope{Namespace: "production", Project: "commerce", Application: "checkout-api", Environment: "production", Cluster: "omega"}

	streams := []SpecialistWorkStream{
		{
			StreamID: "stream-change", Role: "Change Analyst", TaskTitle: "Compare v2.8.0 → v2.8.1",
			LinkedAgentTaskID: "agent-inc284-change", LinkedRunID: "run-inc284", State: StreamCompleted,
			OutputEvidenceID: "E-23", OutputSummary: "Pool 50 → 5 (v2.8.1 at 10:12)",
			SourceIdentity: "paprika.diff/checkout-api/v2.8.0..v2.8.1", QueriesUsed: 2, QueryBudgetLimit: 3,
			AvailableActions: []string{"inspect_receipt"}, X: 24, Y: 24,
		},
		{
			StreamID: "stream-trace", Role: "Trace Investigator", TaskTitle: "Inspect canary waits",
			LinkedAgentTaskID: "agent-inc284-trace", LinkedRunID: "run-inc284", State: StreamCompleted,
			OutputEvidenceID: "E-17", OutputSummary: "Connection wait 730 ms",
			SourceIdentity: "tempo:trace/tr-inc284-e17", QueriesUsed: 2, QueryBudgetLimit: 3,
			AvailableActions: []string{"inspect_receipt", "rerun_comparison"}, X: 24, Y: 102,
		},
		{
			StreamID: "stream-metric", Role: "Metric Analyst", TaskTitle: "Compare revision cohorts",
			LinkedAgentTaskID: "agent-inc284-metric", LinkedRunID: "run-inc284", State: StreamCompleted,
			OutputEvidenceID: "E-31", OutputSummary: "Canary 1.24 s / stable 210 ms",
			SourceIdentity: "promql:checkout_http_duration_p95_by_revision", QueriesUsed: 2, QueryBudgetLimit: 3,
			AvailableActions: []string{"inspect_receipt", "rerun_comparison"}, X: 24, Y: 180,
		},
		{
			StreamID: "stream-topology", Role: "Topology Mapper", TaskTitle: "Resolve dependency coverage",
			LinkedAgentTaskID: "agent-inc284-topo", LinkedRunID: "run-inc284", State: StreamRunning,
			OutputSummary:  "Upstream trace gap (async consumer spans unavailable)",
			SourceIdentity: "otel:dependency-coverage", QueriesUsed: 2, QueryBudgetLimit: 3,
			InFlightPreserved: true, AvailableActions: []string{"pause_stream", "cancel_branch"}, X: 24, Y: 258,
		},
		{
			StreamID: "stream-plan", Role: "Plan Reviewer", TaskTitle: "Check recovery assumptions",
			LinkedAgentTaskID: "agent-inc284-plan", LinkedRunID: "run-inc284", State: StreamBlocked,
			OutputSummary:  "Waiting for dependency evidence",
			SourceIdentity: "intelligence:recovery-rehearsal/INC-284", QueriesUsed: 0, QueryBudgetLimit: 2,
			AvailableActions: []string{"inspect_receipt"}, X: 24, Y: 336,
		},
	}

	conflict := AgentEvidenceConflict{
		ConflictID:          "conflict-onset-window",
		Title:               "First-symptom timestamps differ",
		Description:         "Metrics onset was observed at 10:15 UTC while first sampled slow trace appeared at 10:16:30 UTC; create a sampling-window comparison task to verify tail-sampling delay.",
		LeftStreamID:        "stream-metric",
		LeftLabel:           "Metrics 10:15",
		RightStreamID:       "stream-trace",
		RightLabel:          "Traces 10:16:30",
		Status:              "open",
		SourceReceiptStatus: "Returned",
		AffectedMetricRows: []string{
			"Latency p95: Canary 1.24 s | Stable 210 ms",
			"5xx rate: Canary 4.8% | Stable 0.2%",
			"Connection wait: Canary 730 ms | Stable — (pending comparison)",
		},
	}

	return AgentOpsSupervisionBoard{
		BoardID:                  "agentops-inc-284",
		IncidentCaseID:           "INC-284",
		Objective:                "Investigate checkout latency and test the pool hypothesis",
		Scope:                    scope,
		SnapshotLabel:            "10:30 UTC",
		RunState:                 "active",
		LeadingHypothesisSummary: "Pool contention remains the leading hypothesis",
		QueryBudgetUsed:          8,
		QueryBudgetLimit:         12,
		ContinuationCount:        0,
		SelectedWorkItemID:       conflict.ConflictID,
		Streams:                  streams,
		Conflicts:                []AgentEvidenceConflict{conflict},
		Evaluation: AgentOpsEvaluationMetrics{
			OperatorCorrectionBurdenScore: 0.14,
			EvidenceRetrievalClicks:       1,
			UnresolvedConflictCount:       1,
			GraphPositionStabilityValid:   true,
		},
		BudgetNotice:   AgentOpsBudgetNotice,
		ConflictNotice: AgentOpsConflictNotice,
		UpdatedAt:      now,
	}
}

// CreateSamplingWindowComparisonTask spawns a bounded sampling-window comparison task linked to
// an explicit conflict (e.g., Metrics 10:15 vs Traces 10:16:30) and increments cumulative budget usage.
func CreateSamplingWindowComparisonTask(board *AgentOpsSupervisionBoard, conflictID string, now time.Time) (SpecialistWorkStream, error) {
	if board == nil {
		return SpecialistWorkStream{}, ErrAgentConflictNotFound
	}
	confIdx := -1
	for i := range board.Conflicts {
		if board.Conflicts[i].ConflictID == conflictID {
			confIdx = i
			break
		}
	}
	if confIdx < 0 {
		return SpecialistWorkStream{}, fmt.Errorf("%w: %q", ErrAgentConflictNotFound, conflictID)
	}

	taskID := fmt.Sprintf("agent-compare-window-%d", len(board.Streams)+1)
	stream := SpecialistWorkStream{
		StreamID:          "stream-sampling-compare",
		Role:              "Sampling Window Comparator",
		TaskTitle:         "Compare sampling windows (Metrics 10:15 vs Traces 10:16:30)",
		LinkedAgentTaskID: taskID,
		LinkedRunID:       "run-inc284",
		State:             StreamRunning,
		OutputSummary:     "Comparing 10:12–10:30 UTC metric scrape buckets against trace tail-sampling flush lag.",
		SourceIdentity:    "tempo+promql:sampling-window-comparison",
		QueriesUsed:       1,
		QueryBudgetLimit:  2,
		InFlightPreserved: true,
		AvailableActions:  []string{"inspect_receipt", "cancel_branch"},
		X:                 24,
		Y:                 414,
	}
	board.Streams = append(board.Streams, stream)
	board.Conflicts[confIdx].Status = "comparing"
	board.Conflicts[confIdx].ComparisonTaskID = taskID
	board.QueryBudgetUsed++
	board.SelectedWorkItemID = stream.StreamID
	board.RunState = SupervisionRunState(board.Streams)
	board.UpdatedAt = now.UTC()
	return stream, nil
}

// SteerAgentSupervision applies pause, redirect_scope, or cancel_branch without resetting cumulative
// budgets or erasing in-flight / uncertain effect records.
func SteerAgentSupervision(board *AgentOpsSupervisionBoard, action, streamID string, extraBudget int32, note string, now time.Time) error {
	if board == nil {
		return ErrInvalidSteeringAction
	}
	switch strings.TrimSpace(action) {
	case "pause_run":
		pauseRunningStreams(board)
	case "redirect_scope":
		redirectSupervisionScope(board, extraBudget, note)
	case "cancel_branch":
		if err := cancelStreamPreservingInFlight(board, streamID); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%w: %q", ErrInvalidSteeringAction, action)
	}
	board.RunState = SupervisionRunState(board.Streams)
	board.UpdatedAt = now.UTC()
	return nil
}

// SupervisionRunState says where a whole board stands from its streams, so the board never claims to be at
// work while each stream on it is paused or done. Work in progress comes first, then what someone can resume.
func SupervisionRunState(streams []SpecialistWorkStream) string {
	if len(streams) == 0 {
		return "idle"
	}
	seen := make(map[AgentStreamState]bool, len(streams))
	for i := range streams {
		seen[streams[i].State] = true
	}
	switch {
	case seen[StreamRunning]:
		return "active"
	case seen[StreamPaused]:
		return "paused"
	case seen[StreamBlocked]:
		return "blocked"
	case seen[StreamCompleted]:
		return "completed"
	default:
		return "cancelled"
	}
}

func pauseRunningStreams(board *AgentOpsSupervisionBoard) {
	for i := range board.Streams {
		if board.Streams[i].State == StreamRunning {
			board.Streams[i].State = StreamPaused
			board.Streams[i].InFlightPreserved = true
		}
	}
}

func redirectSupervisionScope(board *AgentOpsSupervisionBoard, extraBudget int32, note string) {
	if extraBudget > 0 {
		board.QueryBudgetLimit += extraBudget
		board.ContinuationCount++
	}
	if trimmed := strings.TrimSpace(note); trimmed != "" {
		board.Objective = trimmed
	}
}

func cancelStreamPreservingInFlight(board *AgentOpsSupervisionBoard, streamID string) error {
	for i := range board.Streams {
		if board.Streams[i].StreamID != streamID {
			continue
		}
		board.Streams[i].State = StreamCancelled
		board.Streams[i].InFlightPreserved = true
		marker := "preserved-inflight-" + streamID
		if !slices.Contains(board.Streams[i].UncertainEffectIDs, marker) {
			board.Streams[i].UncertainEffectIDs = append(board.Streams[i].UncertainEffectIDs, marker)
		}
		return nil
	}
	return fmt.Errorf("%w: %q", ErrAgentStreamNotFound, streamID)
}
