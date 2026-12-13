package intelligence

import "time"

const (
	// AIWorkloadPrivacyNotice enforces metadata-first bounded collection without requiring raw prompts.
	AIWorkloadPrivacyNotice = "Metadata-first collection policy: raw prompt and completion bodies are omitted by default (raw_prompts_captured=false); PII redaction and 14-day retention apply before adapter persistence."

	// AIWorkloadMissingMetricNotice guarantees missing cost or eval metrics stay unavailable, never zero.
	AIWorkloadMissingMetricNotice = "Measured latency, billed cost, and evaluated quality remain strictly distinct; absent token usage or offline evaluation scores are reported as unavailable rather than 0."
)

// AIWorkloadSpan captures one stage in an AI request trace (retrieval, model_call, tool_exec, guardrail).
type AIWorkloadSpan struct {
	SpanID          string  `json:"spanId"`
	ParentSpanID    string  `json:"parentSpanId,omitempty"`
	StageKind       string  `json:"stageKind"` // retrieval | model_call | tool_exec | guardrail
	Name            string  `json:"name"`
	ModelRevision   string  `json:"modelRevision,omitempty"`
	PromptRevision  string  `json:"promptRevision,omitempty"`
	ServingRevision string  `json:"servingRevision,omitempty"`
	LatencyMs       float64 `json:"latencyMs"`
	LatencyUnit     string  `json:"latencyUnit"` // "ms"
	UsageAvailable  bool    `json:"usageAvailable"`
	InputTokens     int32   `json:"inputTokens,omitempty"`
	OutputTokens    int32   `json:"outputTokens,omitempty"`
	BilledCostUSD   float64 `json:"billedCostUsd,omitempty"`
	CostAvailable   bool    `json:"costAvailable"`
	EvalAvailable   bool    `json:"evalAvailable"`
	EvalScore       float64 `json:"evalScore,omitempty"`
	EvalLabel       string  `json:"evalLabel,omitempty"` // unavailable when !EvalAvailable
	Status          string  `json:"status"`              // ok | degraded | error
}

// AIWorkloadCohortComparison compares compatible request cohorts across prompt/model revisions.
type AIWorkloadCohortComparison struct {
	CohortLabel      string  `json:"cohortLabel"`
	PromptRevision   string  `json:"promptRevision"`
	ModelRevision    string  `json:"modelRevision"`
	RequestCount     int32   `json:"requestCount"`
	LatencyP95Ms     float64 `json:"latencyP95Ms"`
	AvgCostUSD       float64 `json:"avgCostUsd"`
	CostCoveragePct  float64 `json:"costCoveragePct"`
	EvalScoreAvg     float64 `json:"evalScoreAvg"`
	EvalCoveragePct  float64 `json:"evalCoveragePct"`
	CompatibleCohort bool    `json:"compatibleCohort"`
}

// AIWorkloadPrivacyPolicy declares retention and sensitive-content bounds prior to adapter selection.
type AIWorkloadPrivacyPolicy struct {
	RawPromptsCaptured     bool   `json:"rawPromptsCaptured"`
	MetadataOnlySufficient bool   `json:"metadataOnlySufficient"`
	RetentionDays          int32  `json:"retentionDays"`
	PIIRedactionPolicy     string `json:"piiRedactionPolicy"`
	MaxSpansPerTrace       int32  `json:"maxSpansPerTrace"`
}

// AIWorkloadTraceWorkspace is the end-to-end synthetic fixture & contract for #276.
type AIWorkloadTraceWorkspace struct {
	TraceID           string                       `json:"traceId"`
	Application       string                       `json:"application"`
	Scope             IncidentScope                `json:"scope"`
	TotalLatencyMs    float64                      `json:"totalLatencyMs"`
	BilledCostUSD     float64                      `json:"billedCostUsd"`
	CostAvailable     bool                         `json:"costAvailable"`
	EvalScore         float64                      `json:"evalScore"`
	EvalAvailable     bool                         `json:"evalAvailable"`
	Spans             []AIWorkloadSpan             `json:"spans"`
	CohortComparisons []AIWorkloadCohortComparison `json:"cohortComparisons"`
	PrivacyPolicy     AIWorkloadPrivacyPolicy      `json:"privacyPolicy"`
	AdapterGaps       []string                     `json:"adapterGaps"`
	PrivacyNotice     string                       `json:"privacyNotice"`
	MissingMetricNote string                       `json:"missingMetricNote"`
	CapturedAt        time.Time                    `json:"capturedAt"`
}

// BuildAIWorkloadTraceFixture constructs #276's synthetic end-to-end AI workload trace comparing
// prompt-v15 (regression) vs prompt-v14 (baseline) with distinct latency, billed cost, and eval
// states — including an explicit unavailable evaluation span never coerced to 0.
func BuildAIWorkloadTraceFixture(now time.Time) AIWorkloadTraceWorkspace {
	ts := now.UTC()
	if ts.IsZero() {
		ts = time.Date(2026, 12, 13, 10, 30, 0, 0, time.UTC)
	}
	return AIWorkloadTraceWorkspace{
		TraceID:        "ai-tr-support-904",
		Application:    "support-copilot",
		Scope:          IncidentScope{Namespace: "production", Project: "ai-apps", Application: "support-copilot", Environment: "production", Cluster: "omega"},
		TotalLatencyMs: 2480,
		BilledCostUSD:  0.0142,
		CostAvailable:  true,
		EvalScore:      0.86,
		EvalAvailable:  true,
		Spans: []AIWorkloadSpan{
			{
				SpanID: "sp-root-retrieval", StageKind: "retrieval", Name: "vector-kb.search (top-k=12)",
				ServingRevision: "retriever-v3.2", LatencyMs: 410, LatencyUnit: "ms",
				UsageAvailable: false, CostAvailable: false, EvalAvailable: false, EvalLabel: "unavailable", Status: "ok",
			},
			{
				SpanID: "sp-model-plan", ParentSpanID: "sp-root-retrieval", StageKind: "model_call", Name: "planner.generate",
				ModelRevision: "gemini-2.5-pro@2026-11", PromptRevision: "prompt-v15", ServingRevision: "gateway-v1.8",
				LatencyMs: 1120, LatencyUnit: "ms", UsageAvailable: true, InputTokens: 3240, OutputTokens: 410,
				BilledCostUSD: 0.0112, CostAvailable: true, EvalAvailable: true, EvalScore: 0.86, EvalLabel: "groundedness 0.86", Status: "degraded",
			},
			{
				SpanID: "sp-tool-order", ParentSpanID: "sp-model-plan", StageKind: "tool_exec", Name: "tool.lookup_order_status",
				ServingRevision: "orders-api-v2.2.0", LatencyMs: 620, LatencyUnit: "ms",
				UsageAvailable: false, CostAvailable: false, EvalAvailable: false, EvalLabel: "unavailable", Status: "ok",
			},
			{
				SpanID: "sp-model-synth", ParentSpanID: "sp-tool-order", StageKind: "model_call", Name: "response.synthesize",
				ModelRevision: "gemini-2.5-flash@2026-11", PromptRevision: "prompt-v15", ServingRevision: "gateway-v1.8",
				LatencyMs: 330, LatencyUnit: "ms", UsageAvailable: true, InputTokens: 1180, OutputTokens: 290,
				BilledCostUSD: 0.0030, CostAvailable: true, EvalAvailable: false, EvalLabel: "unavailable (async grader pending)", Status: "ok",
			},
		},
		CohortComparisons: []AIWorkloadCohortComparison{
			{CohortLabel: "Canary prompt-v15", PromptRevision: "prompt-v15", ModelRevision: "gemini-2.5-pro@2026-11", RequestCount: 1420, LatencyP95Ms: 2480, AvgCostUSD: 0.0142, CostCoveragePct: 98.4, EvalScoreAvg: 0.86, EvalCoveragePct: 62.0, CompatibleCohort: true},
			{CohortLabel: "Stable prompt-v14", PromptRevision: "prompt-v14", ModelRevision: "gemini-2.5-pro@2026-11", RequestCount: 5680, LatencyP95Ms: 1390, AvgCostUSD: 0.0089, CostCoveragePct: 99.1, EvalScoreAvg: 0.91, EvalCoveragePct: 64.5, CompatibleCohort: true},
		},
		PrivacyPolicy: AIWorkloadPrivacyPolicy{
			RawPromptsCaptured:     false,
			MetadataOnlySufficient: true,
			RetentionDays:          14,
			PIIRedactionPolicy:     "Hash/drop user email, card, and free-text prompt fields at OTel collector edge before Paprika ingest",
			MaxSpansPerTrace:       64,
		},
		AdapterGaps: []string{
			"OpenTelemetry GenAI semantic conventions need normalization for cached-token billing fields across providers.",
			"Offline evaluation scores arrive asynchronously (5–15 min lag) and must carry separate availability timestamps (#222).",
			"Tool-execution spans need explicit parent_span_id linkage to #263/#265 action invocation receipts.",
		},
		PrivacyNotice:     AIWorkloadPrivacyNotice,
		MissingMetricNote: AIWorkloadMissingMetricNotice,
		CapturedAt:        ts,
	}
}
