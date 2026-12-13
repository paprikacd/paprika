package intelligence

import (
	"errors"
	"time"
)

const (
	// IncidentCaseSchemaVersion is the persisted JSON schema version for #269 incident cases.
	IncidentCaseSchemaVersion uint32 = 1

	// IncidentHypothesisBoundaryNotice distinguishes observed evidence from inferred hypotheses and pending tests.
	IncidentHypothesisBoundaryNotice = "Working theories and inferred mechanisms remain strictly distinct from observed telemetry; pending hypothesis tests cannot appear as completed supporting evidence."

	// IncidentOperationalEffectBoundaryNotice enforces separation between #269 investigation and #267 effect dispatch.
	IncidentOperationalEffectBoundaryNotice = "Incident intelligence gathers and tests evidence and prepares recovery plans; operational mutations remain owned by target-bound workflow dispatch (#267)."
)

// Sentinel errors for incident investigation invariants.
var (
	ErrInvalidIncidentCase          = errors.New("invalid incident case")
	ErrPendingTestPromotedAsSupport = errors.New("pending or incomplete hypothesis test cannot appear as completed supporting evidence")
	ErrActionNotRegistered          = errors.New("hypothesis test action is not registered in the action catalog")
	ErrHypothesisTestOutOfScope     = errors.New("hypothesis test target falls outside the incident scope")
	ErrMutatingActionForbidden      = errors.New("hypothesis tests may dispatch only non-mutating diagnostic actions")
	ErrUnknownHypothesis            = errors.New("hypothesis not found in incident case")
	ErrUnknownTestExecution         = errors.New("hypothesis test execution not found")
	ErrMissingMaterialChangeReason  = errors.New("material change reason is required when the leading hypothesis changes")
)

// HypothesisState classifies the epistemic status of a hypothesis or canvas element.
type HypothesisState string

const (
	StateObserved  HypothesisState = "observed"
	StateInferred  HypothesisState = "inferred"
	StatePending   HypothesisState = "pending"
	StateDisproved HypothesisState = "disproved"
)

// HypothesisSupportLevel describes the relative standing of competing explanations.
type HypothesisSupportLevel string

const (
	SupportLeading   HypothesisSupportLevel = "leading"
	SupportWeak      HypothesisSupportLevel = "weak_support"
	SupportUntested  HypothesisSupportLevel = "untested"
	SupportDisproved HypothesisSupportLevel = "disproved"
)

// EvidenceKind categorizes exact inspectable artifacts behind incident claims.
type EvidenceKind string

const (
	EvidenceKindTrace            EvidenceKind = "trace"
	EvidenceKindConfigDiff       EvidenceKind = "config_diff"
	EvidenceKindCohortComparison EvidenceKind = "cohort_comparison"
	EvidenceKindQueryReceipt     EvidenceKind = "query_receipt"
	EvidenceKindMetric           EvidenceKind = "metric_observation"
	EvidenceKindReleaseEvent     EvidenceKind = "release_event"
)

// EvidenceState records whether an evidence item is directly observed, inferred, pending, disproved, or missing.
type EvidenceState string

const (
	EvidenceObserved  EvidenceState = "observed"
	EvidenceInferred  EvidenceState = "inferred"
	EvidencePending   EvidenceState = "pending"
	EvidenceDisproved EvidenceState = "disproved"
	EvidenceMissing   EvidenceState = "missing"
)

// TestExecutionStatus tracks the lifecycle of one dispatched hypothesis test.
type TestExecutionStatus string

const (
	TestStatusPending      TestExecutionStatus = "pending"
	TestStatusRunning      TestExecutionStatus = "running"
	TestStatusCompleted    TestExecutionStatus = "completed"
	TestStatusFailed       TestExecutionStatus = "failed"
	TestStatusInconclusive TestExecutionStatus = "inconclusive"
)

// IncidentScope bounds the exact service, environment, namespace, project, and cluster investigated.
type IncidentScope struct {
	Namespace   string `json:"namespace"`
	Project     string `json:"project"`
	Application string `json:"application"`
	Environment string `json:"environment"`
	Cluster     string `json:"cluster,omitempty"`
}

// IncidentTimelineEvent marks one milestone on the incident timeline rail.
type IncidentTimelineEvent struct {
	EventID    string    `json:"eventId"`
	TimeLabel  string    `json:"timeLabel"`
	OccurredAt time.Time `json:"occurredAt"`
	Title      string    `json:"title"`
	Detail     string    `json:"detail"`
	Kind       string    `json:"kind"`
	EvidenceID string    `json:"evidenceId,omitempty"`
}

// TraceSegment represents one span segment inside a captured trace breakdown.
type TraceSegment struct {
	SegmentID  string  `json:"segmentId"`
	Label      string  `json:"label"`
	Category   string  `json:"category"` // e.g. "wait", "query", "other"
	DurationMs float64 `json:"durationMs"`
	Unit       string  `json:"unit"`
	SharePct   float64 `json:"sharePct"`
}

// TraceEvidenceDetail stores the exact inspectable trace behind a latency/wait claim.
type TraceEvidenceDetail struct {
	TraceID         string         `json:"traceId"`
	Operation       string         `json:"operation"`
	Revision        string         `json:"revision"`
	Population      string         `json:"population"`
	TotalDuration   float64        `json:"totalDuration"`
	TotalUnit       string         `json:"totalUnit"`
	HighlightLabel  string         `json:"highlightLabel"`
	HighlightValue  float64        `json:"highlightValue"`
	HighlightUnit   string         `json:"highlightUnit"`
	CapturedAt      time.Time      `json:"capturedAt"`
	Segments        []TraceSegment `json:"segments"`
	SourceProvider  string         `json:"sourceProvider,omitempty"`
	Truncated       bool           `json:"truncated,omitempty"`
	UnavailableNote string         `json:"unavailableNote,omitempty"`
}

// ConfigDiffEntry records one before/after configuration change on a specific revision.
type ConfigDiffEntry struct {
	Key         string `json:"key"`
	BeforeValue string `json:"beforeValue"`
	AfterValue  string `json:"afterValue"`
	Source      string `json:"source,omitempty"`
}

// ConfigDiffEvidenceDetail stores the exact configuration diff behind a change claim.
type ConfigDiffEvidenceDetail struct {
	Revision       string            `json:"revision"`
	BaseRevision   string            `json:"baseRevision"`
	TargetResource string            `json:"targetResource"`
	Cohort         string            `json:"cohort"`
	Entries        []ConfigDiffEntry `json:"entries"`
}

// CohortMetricReading holds one cohort's exact metric reading with preserved units.
type CohortMetricReading struct {
	Population    string  `json:"population"` // e.g. "canary" or "stable"
	Revision      string  `json:"revision"`
	TrafficPct    float64 `json:"trafficPct"`
	LatencyP95    float64 `json:"latencyP95"`
	LatencyUnit   string  `json:"latencyUnit"` // strictly "s" or "ms"
	ErrorRate5xx  float64 `json:"errorRate5xx"`
	ErrorRateUnit string  `json:"errorRateUnit"` // "%"
	SampleCount   int64   `json:"sampleCount,omitempty"`
}

// CohortComparisonDetail compares canary and stable cohorts without blending populations or units.
type CohortComparisonDetail struct {
	MetricName     string                `json:"metricName"`
	WindowStart    time.Time             `json:"windowStart"`
	WindowEnd      time.Time             `json:"windowEnd"`
	Cohorts        []CohortMetricReading `json:"cohorts"`
	ComparisonNote string                `json:"comparisonNote,omitempty"`
}

// QueryReceiptDetail stores the exact query receipt backing a telemetry observation.
type QueryReceiptDetail struct {
	ReceiptID       string    `json:"receiptId"`
	Provider        string    `json:"provider"`
	Query           string    `json:"query"`
	ExecutedAt      time.Time `json:"executedAt"`
	WindowStart     time.Time `json:"windowStart"`
	WindowEnd       time.Time `json:"windowEnd"`
	CoverageSummary string    `json:"coverageSummary"`
	DurationMs      int64     `json:"durationMs"`
	ResultSummary   string    `json:"resultSummary"`
	Unit            string    `json:"unit,omitempty"`
	Population      string    `json:"population,omitempty"`
}

// IncidentEvidenceRef is one exact inspectable evidence artifact attached to an incident case.
type IncidentEvidenceRef struct {
	EvidenceID          string                    `json:"evidenceId"`
	Kind                EvidenceKind              `json:"kind"`
	State               EvidenceState             `json:"state"`
	Title               string                    `json:"title"`
	Summary             string                    `json:"summary"`
	DisplayValue        string                    `json:"displayValue,omitempty"`
	Unit                string                    `json:"unit,omitempty"`
	Population          string                    `json:"population,omitempty"`
	Revision            string                    `json:"revision,omitempty"`
	ObservedAt          time.Time                 `json:"observedAt"`
	CapturedAt          time.Time                 `json:"capturedAt,omitempty"`
	CasebookID          string                    `json:"casebookId,omitempty"`
	SourceQueryIdentity string                    `json:"sourceQueryIdentity,omitempty"`
	Trace               *TraceEvidenceDetail      `json:"trace,omitempty"`
	ConfigDiff          *ConfigDiffEvidenceDetail `json:"configDiff,omitempty"`
	CohortComparison    *CohortComparisonDetail   `json:"cohortComparison,omitempty"`
	QueryReceipt        *QueryReceiptDetail       `json:"queryReceipt,omitempty"`
}

// EvidenceCanvasNode describes one spatially positioned card on the incident evidence canvas.
type EvidenceCanvasNode struct {
	NodeID           string          `json:"nodeId"`
	Title            string          `json:"title"`
	Subtitle         string          `json:"subtitle,omitempty"`
	PrimaryReading   string          `json:"primaryReading,omitempty"`
	SecondaryReading string          `json:"secondaryReading,omitempty"`
	State            HypothesisState `json:"state"`
	EvidenceID       string          `json:"evidenceId"`
	Cohort           string          `json:"cohort,omitempty"`
	X                float64         `json:"x"`
	Y                float64         `json:"y"`
}

// EvidenceCanvasEdge connects evidence and candidate mechanisms with explicit observed vs inferred semantics.
type EvidenceCanvasEdge struct {
	EdgeID       string `json:"edgeId"`
	FromNodeID   string `json:"fromNodeId"`
	ToNodeID     string `json:"toNodeId"`
	Label        string `json:"label"`
	RelationKind string `json:"relationKind"` // "observed_link" | "inferred_mechanism" | "comparison" | "contradiction"
}

// MissingEvidenceItem explicitly names evidence absent from the current revision.
type MissingEvidenceItem struct {
	ItemID      string `json:"itemId"`
	Description string `json:"description"`
	SignalClass string `json:"signalClass"` // e.g. "trace", "metric", "network"
	Reason      string `json:"reason"`
}

// DiscriminatingTestSpec defines the next scoped, registered action that can discriminate a hypothesis.
type DiscriminatingTestSpec struct {
	TestID         string            `json:"testId"`
	Question       string            `json:"question"`
	ActionID       string            `json:"actionId"`
	ActionVersion  string            `json:"actionVersion"`
	ExpectedSignal string            `json:"expectedSignal"`
	TargetScope    IncidentScope     `json:"targetScope"`
	Inputs         map[string]string `json:"inputs,omitempty"`
}

// HypothesisTestExecution records one scoped test dispatch and its honest outcome.
// Pending/running executions MUST NEVER appear as completed supporting evidence.
type HypothesisTestExecution struct {
	ExecutionID        string              `json:"executionId"`
	HypothesisID       string              `json:"hypothesisId"`
	TestID             string              `json:"testId"`
	ActionID           string              `json:"actionId"`
	ActionVersion      string              `json:"actionVersion"`
	AgentTaskID        string              `json:"agentTaskId,omitempty"`
	TargetScope        IncidentScope       `json:"targetScope"`
	Status             TestExecutionStatus `json:"status"`
	DispatchedBy       string              `json:"dispatchedBy"`
	DispatchedAt       time.Time           `json:"dispatchedAt"`
	CompletedAt        time.Time           `json:"completedAt,omitempty"`
	ResultSummary      string              `json:"resultSummary,omitempty"`
	ProducedEvidenceID string              `json:"producedEvidenceId,omitempty"`
	CountsAsSupport    bool                `json:"countsAsSupport"`
}

// Hypothesis represents one competing explanation in the versioned hypothesis ledger.
type Hypothesis struct {
	HypothesisID             string                    `json:"hypothesisId"`
	Rank                     int32                     `json:"rank"`
	Title                    string                    `json:"title"`
	MechanismSummary         string                    `json:"mechanismSummary"`
	State                    HypothesisState           `json:"state"`
	SupportLevel             HypothesisSupportLevel    `json:"supportLevel"`
	WorkingTheoryLabel       string                    `json:"workingTheoryLabel"`
	SupportingEvidenceIDs    []string                  `json:"supportingEvidenceIds"`
	ContradictingEvidenceIDs []string                  `json:"contradictingEvidenceIds,omitempty"`
	MissingEvidence          []MissingEvidenceItem     `json:"missingEvidence,omitempty"`
	NextDiscriminatingTest   *DiscriminatingTestSpec   `json:"nextDiscriminatingTest,omitempty"`
	TestExecutions           []HypothesisTestExecution `json:"testExecutions,omitempty"`
}

// HypothesisRevisionSnapshot captures one hypothesis's state at a specific case revision.
type HypothesisRevisionSnapshot struct {
	HypothesisID             string                 `json:"hypothesisId"`
	Title                    string                 `json:"title"`
	State                    HypothesisState        `json:"state"`
	SupportLevel             HypothesisSupportLevel `json:"supportLevel"`
	SupportingEvidenceIDs    []string               `json:"supportingEvidenceIds"`
	ContradictingEvidenceIDs []string               `json:"contradictingEvidenceIds,omitempty"`
}

// HypothesisRevision preserves the exact evidence known at one revision and explains leading hypothesis shifts.
type HypothesisRevision struct {
	Revision                    int32                        `json:"revision"`
	RecordedAt                  time.Time                    `json:"recordedAt"`
	Actor                       string                       `json:"actor"`
	LeadingHypothesisID         string                       `json:"leadingHypothesisId"`
	PreviousLeadingHypothesisID string                       `json:"previousLeadingHypothesisId,omitempty"`
	LeadingChanged              bool                         `json:"leadingChanged"`
	MaterialChangeReason        string                       `json:"materialChangeReason"`
	KnownEvidenceIDs            []string                     `json:"knownEvidenceIds"`
	HypothesisStates            []HypothesisRevisionSnapshot `json:"hypothesisStates"`
	Digest                      string                       `json:"digest"`
}

// IncidentCase is the persistent root record for one incident intelligence investigation (#269).
type IncidentCase struct {
	SchemaVersion           uint32                  `json:"schemaVersion"`
	CaseID                  string                  `json:"caseId"`
	Title                   string                  `json:"title"`
	WorkingTheoryLabel      string                  `json:"workingTheoryLabel"`
	Summary                 string                  `json:"summary"`
	Scope                   IncidentScope           `json:"scope"`
	WindowStart             time.Time               `json:"windowStart"`
	WindowEndExclusive      time.Time               `json:"windowEndExclusive"`
	SnapshotAt              time.Time               `json:"snapshotAt"`
	LinkedCasebookID        string                  `json:"linkedCasebookId,omitempty"`
	CurrentRevision         int32                   `json:"currentRevision"`
	LeadingHypothesisID     string                  `json:"leadingHypothesisId"`
	ComparisonsComplete     int32                   `json:"comparisonsComplete"`
	OpenQuestionsCount      int32                   `json:"openQuestionsCount"`
	Timeline                []IncidentTimelineEvent `json:"timeline"`
	Evidence                []IncidentEvidenceRef   `json:"evidence"`
	CanvasNodes             []EvidenceCanvasNode    `json:"canvasNodes"`
	CanvasEdges             []EvidenceCanvasEdge    `json:"canvasEdges"`
	Hypotheses              []Hypothesis            `json:"hypotheses"`
	Revisions               []HypothesisRevision    `json:"revisions"`
	CreatedAt               time.Time               `json:"createdAt"`
	UpdatedAt               time.Time               `json:"updatedAt"`
	HypothesisBoundaryNote  string                  `json:"hypothesisBoundaryNote"`
	OperationalBoundaryNote string                  `json:"operationalBoundaryNote"`
}

// DispatchHypothesisTestInput specifies parameters for dispatching a scoped registered diagnostic action.
type DispatchHypothesisTestInput struct {
	HypothesisID  string
	TestID        string
	ActionID      string
	ActionVersion string
	TargetScope   IncidentScope
	Actor         string
	AgentTaskID   string
}

// RecordHypothesisTestOutcomeInput records a completed/failed/inconclusive outcome for a pending test.
type RecordHypothesisTestOutcomeInput struct {
	HypothesisID          string
	ExecutionID           string
	Status                TestExecutionStatus
	ResultSummary         string
	ProducedEvidence      *IncidentEvidenceRef
	SupportsHypothesis    bool
	ContradictsHypothesis bool
	NewLeadingID          string
	MaterialChangeReason  string
	Actor                 string
}

// IncidentQualityFinding reports one measured defect in an evaluated incident case.
type IncidentQualityFinding struct {
	CaseID       string `json:"caseId"`
	HypothesisID string `json:"hypothesisId,omitempty"`
	Category     string `json:"category"` // unsupported_claim | missed_contradiction | pending_as_support | unit_violation | population_mix | revision_integrity
	Message      string `json:"message"`
}

// IncidentQualityMetrics aggregates quantitative reliability metrics across retained incident cases.
type IncidentQualityMetrics struct {
	EvaluatedCases                int32 `json:"evaluatedCases"`
	TotalClaims                   int32 `json:"totalClaims"`
	UnsupportedClaimsCount        int32 `json:"unsupportedClaimsCount"`
	MissedContradictionsCount     int32 `json:"missedContradictionsCount"`
	PendingPromotedAsSupportCount int32 `json:"pendingPromotedAsSupportCount"`
	UnitPreservationViolations    int32 `json:"unitPreservationViolations"`
	PopulationMixViolations       int32 `json:"populationMixViolations"`
	RevisionIntegrityValid        bool  `json:"revisionIntegrityValid"`
}

// IncidentQualityReport pairs the synthetic/retained cases with measured reliability metrics.
type IncidentQualityReport struct {
	FixtureCase IncidentCase             `json:"fixtureCase"`
	Metrics     IncidentQualityMetrics   `json:"metrics"`
	Findings    []IncidentQualityFinding `json:"findings,omitempty"`
	Passed      bool                     `json:"passed"`
}
