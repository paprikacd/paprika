# Discovery Decision Record: AI Workload Tracing Contract (#276)

- **Status**: Telemetry/adapter contract, candidate UI specification, gap analysis & synthetic fixture verified (`internal/intelligence/ai_workload_trace.go`)
- **Epic**: #256

## Telemetry & Comparison Contract

1. **Span & Revision Identity**: Every AI request trace captures `trace_id`, `span_id`, `parent_span_id`, `stage_kind` (`retrieval` | `model_call` | `tool_exec` | `guardrail`), plus explicit `model_revision`, `prompt_revision`, and `serving_revision`.
2. **Three Strictly Distinct Measurement Axes**:
   - **Measured latency** (`ms`, always directly timed)
   - **Billed cost & token usage** (`input_tokens`, `output_tokens`, `billed_cost_usd`, gated by `usage_available` / `cost_available`)
   - **Evaluated quality** (`eval_score`, gated by `eval_available`)
   - Missing usage, cost, or offline evaluation scores remain explicitly `unavailable`—never coerced to `0`.
3. **Compatible Cohort Comparison**: Request cohorts compare matched traffic populations across prompt/model revisions (e.g., `prompt-v15` p95 `2480 ms` / `$0.0142` / eval `0.86` vs `prompt-v14` p95 `1390 ms` / `$0.0089` / eval `0.91`) with explicit coverage percentages.
4. **Retention & Sensitive-Content Bounds (Before Adapter Selection)**:
   - `raw_prompts_captured=false` (`metadata_only_sufficient=true`) by default.
   - Edge PII redaction strips free-text prompts/emails/cards before ingest.
   - Bounded retention (`14 days`) and span cap (`64 spans/trace`).

## Candidate UI Specification

Mounted at `/dashboard/pipelines/intelligence/ai-traces/` in Paprika's Blueprint shell:
- Top privacy/missing-signal boundary banner (`Raw prompts: omitted`, `Retention: 14d`).
- Three-axis summary cards separating **Latency**, **Billed Cost**, and **Evaluated Quality**.
- Compatible revision cohort comparison table (`prompt-v15` vs `prompt-v14`).
- Ordered span waterfall table linking retrieval → model call → tool execution → synthesis with explicit `unavailable` badges on missing cost/evaluation spans.

## Source & Adapter Gap Analysis

1. **OTel GenAI semantic convention gaps**: Cached-token billing attributes vary across model providers and require normalization at ingest.
2. **Async evaluation arrival lag**: Offline graders arrive 5–15 minutes post-request and must preserve separate `#222` availability timestamps.
3. **Tool-call linkage**: Tool execution spans need explicit `parent_span_id` correlation with `#263`/`#265` action receipts.

## Bounded Implementation Recommendation

Implement a metadata-only OTel GenAI span normalizer behind the observability gateway first (14-day retention, zero raw prompt storage), deferring optional prompt-body vaulting to a separate opt-in governance issue.
