# Beyond static panels: correlated logs, differential profiling, and interval cost allocation in Paprika Insights

A good dashboard tells you *that* checkout latency jumped five minutes after a canary rollout. Answering *why*—and whether the regression is caused by a lock wait, a new allocation hotspot, or a retry storm driving up cluster spend—usually forces engineers to copy timestamps across four different tools, manually rebuild label filters, and reconcile contradictory totals by hand.

Paprika Insights brings those root-cause loops directly into read-only investigation workbenches backed by the [Observability Gateway](../../../docs/guides/observability-gateway.md). Every workbench preserves the signed-in caller's Kubernetes RBAC, anchors to one authoritative time domain, and enforces strict mathematical and correlation guardrails so neither a human nor an AI agent can misread partial data.

<Focus eyebrow="Interactive Demo Explorer" badge="Live browser workspace" title="Explore synchronized metrics, traces, and FinOps views live" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-signal-features" cta="Open Signal Interactions in Demo Explorer">
Interact with synchronized time ranges, trace waterfalls, and Kubernetes cost boards directly in your browser on labelled sample data—no cluster required.
</Focus>

## Reading discipline first: shared time domains, pause, and docked inspection

Before crossing from metrics into logs, profiles, or costs, the dashboard itself has to hold still while you investigate:

- **Authoritative shared time domains:** Hovering a crosshair or brushing a zoom range synchronizes every panel on the board to one shared timestamp domain, and deterministic series identity keeps the same service or pod in the same color across both the browser UI and pure-Go native MCP renders.
- **Session reading pause:** Pausing auto-refresh freezes background fetches for your current viewing session without mutating the saved dashboard's `refreshInterval`, so tables and pinned marks never shift mid-read.
- **Docked observation inspector:** Pinning an observation opens a keyboard-accessible docked pane beside the canvas rather than covering adjacent charts.

## Correlated trace-to-log inspection without silent fallback

Pivoting from a slow Tempo span into Loki logs is one of the highest-leverage incident workflows—and one of the easiest places for tooling to lie by silently falling back to an overly broad service search when trace IDs are missing from log lines.

Paprika exposes `POST /api/insights/related-logs` (read-only Insights RBAC, wired into `InsightsClient.relatedLogs`), which authorizes the requested Loki provider in the caller's live gateway catalog, delegates the caller's short-lived token to `POST /observe/api/query` (`signal: "logs"`), decodes Loki streams and structured JSON log lines, and returns a validated `dataframe.Frame`.

<Figure title="Signal Interactions · Synchronized Metrics & 10-Span Trace Waterfall" badge="Demo Explorer · Traces & logs" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-signal-features" cta="Open in Demo Explorer" caption="Expand any Tempo trace into a bounded span waterfall, filter by status or service, and pivot into correlated Loki logs with explicit exact or approximate correlation modes.">

![Paprika Insights Signal Interactions dashboard showing request rate, error ratio, latency, service status history, and a 10-span color-coded Trace waterfall](../../../docs/images/insights-trace-waterfall.png)

</Figure>

Two correlation modes stay strictly separated:

<Columns cols="2">
<Column title="Exact ID correlation (exact_id)">
Requires a verified 32-hex `traceId` (plus optional 16-hex `spanId`). When IDs are absent, the route fails closed with `absent_correlation_ids` instead of guessing or broadening to unrelated pod logs.
</Column>
<Column title="Approximate service window (approximate_service_time)">
Requires an explicit opt-in and a validated `service` label identifier. Searches are capped at a **15-minute** window, default **50** rows (hard cap **200**), and **512**-rune message lines with explicit truncation disclosure.
</Column>
</Columns>

See the [trace waterfall guide](../../../docs/guides/insights-trace-waterfall.md#correlated-logs) and [workbenches guide](../../../docs/guides/insights-workbenches.md#correlated-trace-to-log-inspection) for the full JSON contract.

## Live differential profiling through Grafana Pyroscope

When a canary deployment raises p99 latency or saturates CPU without an obvious upstream error, stack-level comparison between control and canary builds pinpoints the exact function responsible.

The Observability Gateway's [`pyroscope` connector](../../../docs/guides/pyroscope-provider.md) queries Grafana Pyroscope's `/pyroscope/render` HTTP API over bounded ranges (`> 0` and `<= 24h`) and decodes single Flamebearer v1 payloads into validated `dataframe.Frame` rows (`call_path`, `frame`, `raw_address`, `exclusive_samples`, `sample_rate_hz`, `profile_type`, `unit`, `build_id`, `symbol_status`, `partial`, `duration_seconds`).

<Figure title="Performance Workbench · Candidate vs. Baseline Attribution" badge="Chart Showcase · Interactive study" href="https://paprikacd.github.io/paprika/charts/#performance-workbench" cta="Open Performance Workbench" caption="Compare candidate and baseline distributions alongside non-overlapping phase contributions; live Pyroscope captures feed the same differential workbench inside Insights.">

![Paprika Performance Workbench showing candidate versus baseline latency distribution heatmap, build distribution overlay, and non-overlapping request phase contributions](../../../docs/images/insights-performance-workbench.png)

</Figure>

Four guardrails keep differential profiling honest under real cluster conditions:

- **Server-enforced payload and structural bounds:** Responses are capped at `4 MiB`, `max-nodes` is clamped to `16..4096`, symbol tables to `20,000` entries, and stack depth to `128` frames.
- **Exclusive sample reconciliation:** The connector verifies that the sum of exclusive leaf samples equals Flamebearer `numTicks` before emitting rows, rejecting skewed captures instead of rendering broken shares.
- **Distinct normalization modes:** In Insights, `cpu_time` (seconds), `per_request` (ms/request when a workload denominator is supplied), and `share` (`%`) keep share deltas strictly in percentage points (`pp`) separate from relative percentage changes. Incompatible profile types (such as CPU vs. memory allocation) are blocked explicitly.
- **Provenance and cancellation:** Control and canary fetches run in parallel via `createGatewayProfileFetcher(client)` with `AbortSignal` cancellation; failed live refreshes retain the previous scoped capture marked `stale_error` rather than falling back to sample data.

## Bounded interval cost allocation through OpenCost

Performance regressions often show up simultaneously on the cloud bill: a misconfigured retry loop or memory leak scales replicas up and silently doubles cost per completed checkout. Yet many cost dashboards distort release decisions in two subtle ways—rescaling a 24-hour canary window into a projected monthly figure, or silently smearing cluster idle and unallocated overhead across active workloads.

The gateway's [`opencost` connector](../../../docs/guides/opencost-provider.md) queries OpenCost's `/allocation/compute` API with `includeIdle=true` over an explicit integer-hour window (`1h` to `168h`), grouping costs into four reconciled categories (**Compute**, **Database**, **Network**, and **Observability**) per cohort (`control`, `canary`, or `unallocated`).

<Figure title="FinOps & Kubernetes Mesh · Capacity & Spend" badge="Demo Explorer · 11 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-finops-mesh" cta="Open in Demo Explorer" caption="Pair Kubernetes workload placement and efficiency ratios with regional spend maps and domain spend treemaps.">

![Paprika Insights FinOps and Kubernetes Mesh dashboard showing workload placement, North America regional spend hexmap, fleet efficiency bars, and spend treemap](../../../docs/images/insights-finops-cost.png)

</Figure>

<Warning title="Three cost-accounting rules Paprika refuses to break">
1. **Never rescale bounded windows into monthly figures:** A 24-hour release allocation is reported strictly for its observed `interval_hours`, never written into `monthlyAmount`.
2. **Keep unallocated spend isolated:** `__idle__`, `__unallocated__`, and unmatched rows stay in `unallocated` with `unallocatedIncludedInCohortRatios: false`. Control + Canary + Unallocated must reconcile to `grandTotal`.
3. **Separate attempts from completions:** `POST /api/insights/cost-allocation/evaluate` computes `per1000Attempts` and `per1000Completions` independently so a retry storm cannot disguise a worsening cost per completed request, and missing or zero denominators return `available: false` (`null`), never `0`.
</Warning>

## What workbenches still require from your stack

Read-only workbenches enforce clean boundaries, but they cannot invent telemetry your cluster does not emit:

- Exact trace-to-log correlation requires structured application logs carrying valid trace/span IDs.
- Symbolized Pyroscope profiles require build metadata and symbol tables from your profiling agent; raw hex addresses are flagged via `symbol_status: "raw_addresses"`.
- OpenCost release cohort attribution requires consistent Kubernetes labels (such as `label:version`) across control and canary pods.

Explore our working chart renderers in the [public Chart Showcase](/paprika/#charts), or configure these connectors directly using the guides below:

<CardGrid cols="3">
<Card eyebrow="Guide · Profiles" title="Grafana Pyroscope provider" href="../../../docs/guides/pyroscope-provider.md" cta="Configure Pyroscope">
Secret labels, selector syntax, Flamebearer v1 bounds, and differential verification.
</Card>
<Card eyebrow="Guide · FinOps" title="OpenCost allocation provider" href="../../../docs/guides/opencost-provider.md" cta="Configure OpenCost">
Bounded hour queries, cohort attribution, and `cost-allocation/evaluate` unit economics.
</Card>
<Card eyebrow="Guide · Workbenches" title="Investigation workbenches" href="../../../docs/guides/insights-workbenches.md" cta="Read full guide">
Correlated logs, Explore metadata compatibility, rule dry-runs, and revision diffs.
</Card>
</CardGrid>
