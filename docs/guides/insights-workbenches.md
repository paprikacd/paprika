# Insights investigation workbenches and authoring controls

Paprika Insights includes interactive investigation workbenches, truthfulness guards, and authoring controls so operators can move from an alert or dashboard anomaly to root cause without losing time alignment, provenance, or RBAC boundaries.

<Important title="Read-only caller-delegated RBAC">
All server-backed investigation routes require read-only `insights` RBAC and delegate provider authorization to the [Observability Gateway](observability-gateway.md) using the signed-in caller's short-lived token—never a shared service account.
</Important>

<Focus eyebrow="Interactive Demo Explorer" badge="Live browser workspace" title="Inspect reading controls, Explore, and SLO burn windows live" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-reliability" cta="Open Reliability & SLOs in Demo Explorer">
Try synchronized crosshairs, session reading pause, multi-window SLO burn rates, and the Explore compatibility panel directly in the browser demo before deploying to a cluster.
</Focus>

## Reading, time synchronization, and revision control

### Authoritative shared time domains and stable series identity

- Hover crosshairs and brushed zoom windows across panels on the same dashboard bind to one shared time domain with exact timestamp alignment rather than independent panel-local offsets.
- Series colors are derived deterministically from series identity across both the browser UI and the pure-Go native MCP renderer, so the same service or pod keeps the same visual identity across charts and snapshots.

### Session reading pause

Pause live auto-refresh while inspecting a busy dashboard without mutating the saved dashboard's `refreshInterval`. Pausing freezes in-flight background updates for the current viewing session so tooltips, selected marks, and tables do not shift mid-read, and resuming refreshes cleanly on demand.

### Docked observation inspector

Pinning an observation on a chart or table opens a docked inspector beside the canvas instead of covering neighboring widgets. Focus stays keyboard-accessible and the canvas reflows cleanly across desktop and narrow mobile viewports.

### Semantic revision diff and restore-as-draft

Every saved dashboard retains its last 20 revisions. In the revision history panel you can:

- Compare any two revisions side by side with a semantic diff listing added, removed, and changed widgets, variables, queries, and layout coordinates.
- Load an older revision into the active draft (**Restore as draft**) to inspect or adjust it before saving with the dashboard's current ETag.
- Inspect `driftedSavedQueries` when any referenced saved query changed since that revision was recorded.

## Authoring, repair, and preflight

### Source and visualization compatibility explorer

When you run a PromQL metrics query in **Insights → Explore** against a local or shared Observability Gateway Prometheus provider, Insights automatically fetches live metric type and unit metadata via:

```text
GET /api/insights/providers/{id}/metadata?kind=metric_metadata&metric=<name>
```

For shared gateway Prometheus providers, Insights translates this into `POST /observe/api/explore` (`kind: "metric_metadata"`).

<Figure title="Insights Explore · Source & Visualization Compatibility" badge="Demo Explorer · Explore" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=service-overview" cta="Try Explore in Demo Explorer" caption="Syntax-checked PromQL results paired with live Source & Visualization Compatibility metadata showing inferred/provider units, field roles, and chart-type verdicts.">

![Paprika Insights Explore running a PromQL query with live time series results and the expanded Source and visualization compatibility panel](../images/insights-explore.png)

</Figure>

The Explore compatibility panel surfaces four explicit checks before handing off to a widget:

<Columns cols="2">
<Column title="Fact provenance & representation">
- Distinguishes `provider_fact` (live Prometheus metadata), `user_assertion`, and `inference`.
- Detects cumulative `_bucket` / `le` histogram series versus derived `histogram_quantile(...)` outputs.
</Column>
<Column title="Cardinality & chart verdicts">
- Discloses exact inspected series count while keeping global cardinality explicitly `"unknown"` rather than extrapolating.
- Classifies every built-in and plugin chart as `compatible`, `needs_mapping`, `needs_derived_query`, or `unavailable`.
</Column>
</Columns>

### Panel binding repair

When a saved query's columns, units, or label bindings drift from a panel's configuration, the binding repair workflow highlights unit mismatches, offers explicit unit conversions, and surfaces binding conflicts for review before applying changes to the dashboard draft.

### Portable bundle preflight and generation plans

- **Target-environment preflight:** Before importing a portable dashboard bundle into a new cluster or environment, Insights runs bounded provider/capability preflight checks against live authorized providers so missing sources, incompatible signal kinds, or unmapped queries are reported before saving.
- **Explicit generation plans:** Structured dashboard generation separates declared provider capabilities, signal roles, and capability-aware defaults so reviewers can inspect the plan before emitting a dashboard document.

## Reliability and root-cause workbenches

### Correlated trace-to-log inspection

Investigate logs anchored to a selected Tempo trace or span without silently widening the query into unrelated noise.

<Figure title="Signal Interactions · Metrics, Status & Expandable Trace Waterfall" badge="Demo Explorer · Traces & logs" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-signal-features" cta="Open in Demo Explorer" caption="Select any trace row or span to expand its waterfall and pivot directly into correlated Loki logs using exact trace/span IDs or an explicit bounded time window.">

![Paprika Insights Signal Interactions dashboard with synchronized metrics, service status strip, and 10-span distributed trace waterfall](../images/insights-trace-waterfall.png)

</Figure>

- **Endpoint:** `POST /api/insights/related-logs` (read-only Insights RBAC, exposed on `InsightsClient.relatedLogs`).
- **Gateway integration:** Authorizes the requested Loki provider against the caller's live gateway catalog, delegates the caller's token to `POST /observe/api/query` (`signal: "logs"`), decodes Loki stream responses (including structured JSON log lines), and returns a validated `dataframe.Frame`.
- **Bounds:** Maximum search window `15m`, default `50` rows, hard cap `200` rows, message lines capped at `512` runes, explicit truncation disclosure.

<Columns cols="2">
<Column title="exact_id mode">
Requires a verified 32-hex `traceId` (and optional 16-hex `spanId`), filtering Loki streams directly by exact ID. Absent IDs fail closed with `absent_correlation_ids` instead of silently falling back.
</Column>
<Column title="approximate_service_time mode">
Explicitly opted-in service-and-window search requiring a safe `service` label identifier, bounded to at most 15 minutes and clearly marked approximate on every returned row.
</Column>
</Columns>

Example request:

```json
{
  "providerId": "observability/loki",
  "traceId": "7f9a2e6d6b0a4c1188a0b2c3d4e5f601",
  "spanId": "a1b2c3d4e5f60708",
  "service": "payment-gateway",
  "mode": "exact_id",
  "startMs": 1794390300000,
  "endMs": 1794390600000,
  "limit": 50
}
```

Returned record columns: `timestamp`, `level`, `service`, `message`, `trace_id`, `span_id`, `correlation_mode`.

### Evidence coverage and sampling provenance

Insights classifies every observation interval into an explicit coverage state so missing telemetry is never mistaken for zero errors:

| State | Meaning |
| --- | --- |
| `received` | Complete finite observations returned |
| `zero_valued` | Explicit observed zero (distinct from absent series) |
| `partial` | Observations returned, but upstream or row/series limits truncated the set |
| `sampled` | Configured sampling policy applies; `collectionCoverage` remains `"unknown"` unless separately measured |
| `stale` | Latest observation aged past freshness threshold |
| `no_data` | Event-driven silence with no periodic heartbeat expectation |
| `missing_expected` | Absent observations during a periodic or heartbeat-expected bin |
| `uninstrumented` | Target lacks telemetry instrumentation |
| `failed` | Query execution failed |

### SLO burn-rate window populations and coverage

`slo-summary` burn-rate windows report exact underlying event populations (`longTotal`, `longBad`, `shortTotal`, `shortBad`, `longErrorRatio`, `shortErrorRatio`) alongside an explicit per-window `coverage` state:

<Figure title="Storefront Reliability · 30-Day SLO Burn & Incident Coverage" badge="Demo Explorer · 13 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-reliability" cta="Open in Demo Explorer" caption="Multi-window availability burn rate, per-service SLO error budgets, service state strip, and UTC incident calendar showing explicit mixed/incomplete intervals.">

![Paprika Insights Storefront Reliability dashboard displaying availability burn rate, objectives by service, state by service strip, and incident calendar](../images/insights-reliability-slo.png)

</Figure>

- `adequate`: both long and short windows have consistent non-zero populations.
- `insufficient_coverage`: one window is incomplete, zero, or inconsistent with the objective period population.
- `no_traffic`: long window observed zero traffic.
- `missing`: neither total nor bad series returned for the window.

### Pod memory request comparison ledger

Configure `kubernetes-resource-bars` with `displayMode: "memory-request-ledger"` to compare live pod memory working-set usage directly against Kubernetes memory requests (synced 1:1 with the pure-Go native renderer):

```yaml
type: plugin
pluginId: kubernetes-resource-bars
dataKind: metrics
config:
  displayMode: memory-request-ledger
  scaleMaxPercent: 500
```

- Renders a shared linear `0..scaleMaxPercent`% scale (`100..1000`, default `500`) with a dashed `100%` request marker and an explicit **"Request is not a memory limit"** disclosure.
- Keeps six states strictly distinct: `Above request`, `Within request`, `Observed zero`, `Request absent`, `Zero request`, and `Usage unavailable`.

### Historical alert rule dry-run and revision diff

Simulate alert threshold, hold, warm-up, recovery, and no-data policies over retained historical observations without creating or enabling any live alert rule or dispatching notifications.

- **Endpoint:** `POST /api/insights/rule-dryrun` (read-only Insights RBAC, exposed on `InsightsClient.evaluateRuleDryRun`).
- **Inputs:** `spec` (`ruleRevision`, `queryRevision`, `inputIdentity`, `operator`, `threshold`, `cadenceSeconds`, `holdSeconds`, `warmupSeconds`, `recoverySeconds`, `initialState`, `noDataPolicy`), optional `candidateSpec` for side-by-side revision diffing, and bounded `observations` (up to `5,000` samples).
- **Explicit no-data policies:** `reset_to_normal`, `keep_last_state`, `mark_unknown`, or `unspecified` (missing/stale/invalid inputs transition to `unknown` and never imply firing).

<Note title="Honest simulation receipts">
Every rule dry-run response stamps `runMode: "simulated"` and `externalEngineParityClaim: false` so simulated evaluations are never mistaken for live Alertmanager or Prometheus rule-engine state.
</Note>

### Recorded synthetic journey monitoring

Summarize browser/API synthetic check runs by run, step, and location while keeping test traffic strictly separated from real user telemetry.

- **Endpoint:** `POST /api/insights/synthetic-journeys/summarize` (read-only Insights RBAC, exposed on `InsightsClient.summarizeSyntheticJourneys`).
- **Validation & truthfulness:**
  - Stamps `trafficClass: "test_traffic"` on every validated run and summary.
  - Enforces strict step reconciliation (`elapsedMs` equals sum of executed step durations; nested sub-step sums cannot exceed parent step duration).
  - Keeps `not_run` steps (`durationMs: null`) strictly distinct from `0ms`.
  - Sanitizes artifact references and strips unverified `traceLink` references (`correlationVerified: false`).
  - Emits `scheduledRuns` and `missingRuns` **only** when an explicit `scheduleManifest` is provided (`scheduleCoverageKnown: true`).

### Differential profiling and interval cost allocation

<Figure title="Performance Workbench · Candidate vs. Baseline Latency & Phase Attribution" badge="Chart Showcase · Concept study" href="https://paprikacd.github.io/paprika/charts/#performance-workbench" cta="Open Performance Workbench" caption="Compare candidate and baseline latency distributions alongside non-overlapping phase contributions and exclusive stack attribution.">

![Paprika Performance Workbench showing candidate versus baseline latency distribution heatmap, build distribution overlay, and non-overlapping request phase contributions](../images/insights-performance-workbench.png)

</Figure>

<CardGrid cols="2">
<Card eyebrow="Profiling" badge="type: pyroscope" title="Differential CPU & memory profiling" href="pyroscope-provider.md" cta="Configure Pyroscope">
Connect a shared Grafana Pyroscope provider or import local captures to compare control vs. canary stacks with exclusive vs. inclusive reconciliation and explicit `cpu_time`, `per_request`, and `share` (`pp`) modes.
</Card>
<Card eyebrow="FinOps" badge="type: opencost" title="Interval cost allocation & unit economics" href="opencost-provider.md" cta="Configure OpenCost">
Connect a shared OpenCost provider and evaluate reconciled cohort unit costs via `POST /api/insights/cost-allocation/evaluate`, keeping unallocated spend visible and attempts separate from completions.
</Card>
</CardGrid>

### Service, release, dependency, and cardinality comparison

- **Service investigation:** Composes primary RED signals, trace/log links, and evidence coverage around one service scope.
- **Release cohort comparison:** Compares control vs. canary cohorts only when explicit eligibility checks (matching windows, non-zero denominators, and compatible units) pass.
- **Observed dependency edge comparison:** Compares observed caller→callee edges across two explicit time windows without inventing unobserved dependencies.
- **Bounded cardinality comparison:** Compares bounded label/series counts between two windows and previews series collisions before dropping or relabeling dimensions.

## Related guides

<CardGrid cols="2">
<Card eyebrow="Workspace" title="Paprika Insights dashboards" href="insights.md" cta="Read guide">
Core workspace, 36 chart types, first-party starters, and Observe MCP authoring.
</Card>
<Card eyebrow="Gateway" title="Observability Gateway" href="observability-gateway.md" cta="Read guide">
Shared provider RBAC, capacity bulkheads, and REST/MCP surfaces.
</Card>
</CardGrid>
