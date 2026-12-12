# Designing truthful reliability views: SLO burn populations, memory request ledgers, and historical alert dry-runs

An observability chart that looks calm during an outage is worse than having no chart at all. In real Kubernetes clusters, three subtle presentation shortcuts repeatedly mislead on-call engineers and automated agents alike: treating missing scrape intervals as `0%` errors on an SLO card, comparing pod memory against OOMKill limits while ignoring scheduling requests, and editing alert thresholds blindly in production without replaying them against historical observations.

Paprika Insights addresses all three directly in its data contracts and visual renderers—synced 1:1 between the browser UI and pure-Go native MCP snapshots.

<Focus eyebrow="Interactive Demo Explorer" badge="30-day reliability · 13 widgets" title="Inspect SLO burn windows and incident calendars live" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-reliability" cta="Open Reliability & SLOs in Demo Explorer">
Explore multi-window error-budget burn rates, per-service SLO status tables, state history strips, and UTC incident calendars directly in your browser on labelled synthetic fixtures.
</Focus>

## Nine explicit evidence coverage states—never fake zeros

Before calculating an availability percentage or burn rate, Paprika classifies every observation interval into one of nine explicit coverage states:

| State | What it actually means |
| --- | --- |
| `received` | Complete finite observations returned for the interval |
| `zero_valued` | Explicit observed zero (distinct from an absent metric series) |
| `partial` | Observations returned, but upstream or row/series caps truncated the result |
| `sampled` | Configured sampling policy applies; `collectionCoverage` remains `"unknown"` unless separately measured |
| `stale` | Latest sample timestamp aged past the freshness threshold |
| `no_data` | Event-driven silence where no periodic heartbeat is expected |
| `missing_expected` | Absent observations during a periodic or heartbeat-expected bin |
| `uninstrumented` | Target workload lacks telemetry instrumentation |
| `failed` | Query execution or upstream provider failed |

An absent error-class series may evaluate to `0` only relative to observed non-zero request traffic. When traffic itself is absent (`0` requests or missing series), error percentages and latency quantiles remain explicitly undefined rather than falsely green. See [validating dashboard data coverage](../../../docs/guides/dashboard-data-coverage.md) for the query-migration rules.

## SLO burn-rate window populations (`slo-summary`)

Multi-window, multi-burn-rate SLO alerting (such as `1h / 5m` fast burn and `6h / 30m` slow burn) is a proven SRE pattern, yet bare burn multipliers hide sample size. A `14.4x` burn rate on 2 requests during a quiet overnight window requires a completely different response than `14.4x` across 500,000 checkout requests.

Paprika's `slo-summary` widget surfaces exact underlying event populations (`longTotal`, `longBad`, `shortTotal`, `shortBad`, `longErrorRatio`, `shortErrorRatio`) alongside an explicit per-window `coverage` classification:

- **`adequate`** — both long and short windows contain consistent non-zero populations.
- **`insufficient_coverage`** — one window is incomplete, zero, or inconsistent with the objective period population.
- **`no_traffic`** — the long window observed zero requests.
- **`missing`** — neither total nor bad series returned for the window.

<Figure title="Storefront Reliability · 30-Day SLO Burn & Incident Coverage" badge="Demo Explorer · 13 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-reliability" cta="Open in Demo Explorer" caption="Availability burn rate with threshold bands, per-service error budgets, service state strip, and UTC incident calendar highlighting mixed and incomplete intervals.">

![Paprika Insights Storefront Reliability dashboard displaying availability burn rate, objectives by service, state by service strip, and incident calendar](../../../docs/images/insights-reliability-slo.png)

</Figure>

## Pod memory request ledger (`memory-request-ledger`)

Kubernetes capacity incidents frequently come from pods running well above their declared `requests.memory`—triggering node pressure and evictions long before hitting `limits.memory` (or when no memory limit is set at all). Standard percent-of-limit bars miss pods with absent limits or conflate scheduling requests with hard OOMKill ceilings.

Configuring `kubernetes-resource-bars` with `displayMode: "memory-request-ledger"` renders a dedicated working-set-versus-request comparison ledger across pods on a shared linear `0..scaleMaxPercent`% scale (`100..1000`, default `500`) with a dashed `100%` request line and an explicit **"Request is not a memory limit"** disclosure:

```yaml
type: plugin
pluginId: kubernetes-resource-bars
dataKind: metrics
config:
  displayMode: memory-request-ledger
  scaleMaxPercent: 500
```

Six states remain visually and semantically separate: `Above request`, `Within request`, `Observed zero`, `Request absent`, `Zero request`, and `Usage unavailable`.

<Figure title="Kubernetes Explorer · Cluster Placement & Resource Bars" badge="Demo Explorer · 12 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-kubernetes-cluster" cta="Open in Demo Explorer" caption="Inspect availability-zone pod placement beside CPU and memory request-versus-limit bars, node readiness history, and clickable drilldowns into namespaces and workloads.">

![Paprika Insights Kubernetes Cluster Explorer showing pod placement by availability zone and node, CPU and memory request-versus-limit bars, and node readiness history](../../../docs/images/insights-kubernetes-cluster.png)

</Figure>

## Historical alert rule dry-runs and synthetic journeys

Tuning alert rules directly in production creates an unavoidable trade-off between noisy false pages and silent blind spots. Paprika provides two read-only Insights endpoints to test reliability definitions safely before deploying them:

<Columns cols="2">
<Column title="Alert rule dry-run (POST /api/insights/rule-dryrun)">
Replays up to **5,000** retained observations through threshold, `holdSeconds`, `warmupSeconds`, `recoverySeconds`, and explicit `noDataPolicy` (`reset_to_normal`, `keep_last_state`, `mark_unknown`, or `unspecified`)—optionally diffing a `candidateSpec` side by side against the current revision. Every response stamps `runMode: "simulated"` and `externalEngineParityClaim: false`.
</Column>
<Column title="Synthetic journeys (POST /api/insights/synthetic-journeys/summarize)">
Summarizes recorded browser and API journeys by run, step, and location while stamping `trafficClass: "test_traffic"`, reconciling step durations (`elapsedMs`), keeping `not_run` (`durationMs: null`) separate from `0ms`, stripping unverified `traceLink` claims, and reporting `missingRuns` only when a `scheduleManifest` is supplied.
</Column>
</Columns>

<Important title="Simulation receipts are never live alert state">
`POST /api/insights/rule-dryrun` requires only read-only Insights RBAC, creates no live rules, and dispatches no notifications. Because external engines such as Alertmanager or Prometheus rule evaluators apply their own scrape alignment and grouping intervals, Paprika marks every dry-run receipt `externalEngineParityClaim: false` so reviewers treat it as a historical sensitivity check rather than a guarantee of engine-identical paging.
</Important>

## Database and service diagnostics on the same truthfulness standard

The same coverage and distribution principles apply across Paprika's analytical engineering packs—such as PostgreSQL Analytics, where wait-event time series, query execution latency heatmaps, lock trees, and scatter quadrants surface tail behavior without smoothing outliers away:

<Figure title="PostgreSQL Analytics · Wait Events, Latency Heatmap & WAL Replay" badge="Demo Explorer · 21 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-postgres-analytics" cta="Open in Demo Explorer" caption="Diagnose primary and replica pressure across wait events, query latency distributions, tuple operations, and WAL streaming lag with click-to-filter drilldowns.">

![Paprika Insights PostgreSQL Analytics dashboard showing connections, cache hit ratio, active sessions by wait event, query latency heatmap, and WAL replay rate](../../../docs/images/insights-postgres-analytics.png)

</Figure>

Explore every working renderer on labelled synthetic data in the [public Chart Showcase](/paprika/#charts), or dive into the guides below to wire these views to live providers:

<CardGrid cols="3">
<Card eyebrow="Guide · Workbenches" title="Investigation workbenches" href="../../../docs/guides/insights-workbenches.md" cta="Read guide">
Full API contracts for rule dry-runs, synthetic journeys, SLO coverage, and memory ledgers.
</Card>
<Card eyebrow="Guide · Coverage" title="Validate dashboard data coverage" href="../../../docs/guides/dashboard-data-coverage.md" cta="Read guide">
Mixed OTel HTTP schemas, read vs. ingestion credentials, and live coverage verification.
</Card>
<Card eyebrow="Blog · Workbenches" title="Correlated logs, profiles & costs" href="truthful-investigation-workbenches-logs-profiles-and-costs.md" cta="Read article">
Move from an SLO spike into Loki logs, Pyroscope stacks, and OpenCost interval spend.
</Card>
</CardGrid>
