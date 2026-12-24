# Paprika Insights Dashboards

Paprika Insights is the observability workspace built into the Paprika console at `/dashboard/insights`. It composes metrics, distributed traces, logs, profiles, interval costs, and typed records from authorized `ObservabilityProvider` sources into versioned dashboards you can author visually in the browser, programmatically as code (YAML, JSON, TypeScript, or Terraform), or interactively through an AI agent over Observe MCP.

<Focus eyebrow="Interactive Demo Explorer" badge="39 dashboards · 36 chart types" title="Try Paprika Insights without deploying a cluster" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Launch Demo Explorer">
Every installation includes an offline sample workspace at `/dashboard/insights/?example=1`, and the public documentation site runs the exact same static console build in your browser on labelled synthetic fixtures. Nothing leaves your browser until you connect a live provider in a cluster.
</Focus>

## Try the live workspace without a cluster

Open the [live Demo Explorer](https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service) to interact with 39 sample dashboards—switching variables, brushing time ranges, toggling Compact and Light/Dark modes, inspecting queries, and opening the YAML/JSON source panel—or jump straight to the [36 Chart Types browser](https://paprikacd.github.io/paprika/demo/dashboard/insights/?view=charts).

<Figure title="Paprika Insights · Storefront Service Health" badge="Demo Explorer · Sample data" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Open in Demo Explorer" caption="Synchronized time range, shared service variable, KPI sparklines, status-class throughput, latency distribution heatmap, and 30-day SLO availability objective.">

![Paprika Insights Service Health dashboard in dark theme showing KPI stats, stacked requests by status class, latency distribution heatmap, latency percentiles, and availability objective](../images/insights-storefront-service.png)

</Figure>

## Core capabilities

### 36 chart types across metrics, traces, and records

Insights ships **6 built-in widget types** and **30 registered plugins** — every one persisted as declarative data (dashboard documents never contain executable code) and synchronized 1:1 between the browser UI and the pure-Go native renderer:

<Columns cols="2">
<Column title="Time series, objectives & distributions">
- **Over time (6):** `timeseries`, `stacked-timeseries`, `small-multiples`, `directional-traffic`, `streamgraph`, `records-line`
- **Single values & objectives (3):** `stat` (sparkline + prior-window `compare`), `threshold-gauge` (`linear`, `segmented`, `radial`), `slo-summary` (multi-window burn rates, exact event populations, coverage states & error budget)
- **Distributions (3):** `distribution-heatmap` (cumulative `le` buckets with brush-to-traces), `histogram` (auto p50/p95/p99 + baseline/SLA lines), `box-plot` (five-number spread + outliers)
- **Comparison & ranking (6):** `bar`, `pie`, `records-bar`, `record-treemap`, `record-matrix`, `scatter-quadrant`
</Column>
<Column title="Status, tables, maps & Kubernetes">
- **Status & history (6):** `heatmap`, `status-grid` (up to 2,048 monitors), `status-history`, `uptime-calendar`, `uptime-timeline`, `incident-calendar`
- **Tables, records & traces (4):** `table`, `record-table` (inline `cellStyles`: bars, segmented gauges, sparklines, status badges, `rank`, `timeSelection`), `record-list`, `traces` (`list` and inline `waterfall` with `traceColorMode` and `traceIcons`)
- **Maps, topology & hierarchies (4):** `connection-map`, `geo-heatmap`, `pipeline-topology`, `lock-tree`
- **Kubernetes capacity (4):** `kubernetes-placement`, `kubernetes-resource-bars` (including `displayMode: "memory-request-ledger"`), `kubernetes-throttle-matrix`, `kubernetes-resource-trend`
</Column>
</Columns>

An `slo-summary` card has a page of its own: press **Open** on the card to see how much of the allowance is left, which days spent it, and how fast each burn window burns. It is counted from the objective's own metrics, and any day opens the dashboard at that day.

Browse live interactive specimens, settings, and four-format code snippets (JSON, YAML, TypeScript, Terraform) under **Insights → Chart types** in the [live Demo Explorer](https://paprikacd.github.io/paprika/demo/dashboard/insights/?view=charts) or the [public Chart Showcase](https://paprikacd.github.io/paprika/charts/#charts). The machine-generated field catalogue lives in [the contract reference](../design/insights/contract-reference.md) and [widget-plugins.json](../design/insights/widget-plugins.json).

<Figure title="Kubernetes Explorer · Cluster Placement & Capacity" badge="Demo Explorer · Linked drilldowns" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-kubernetes-cluster" cta="Open in Demo Explorer" caption="Native Kubernetes widgets: availability-zone pod placement treemap, usage vs. requests/limits bars, node readiness history, and clickable drilldowns to namespaces and workloads.">

![Paprika Insights Kubernetes Cluster Explorer displaying zone and node pod placement, resource request-versus-limit bars, node readiness strip, and namespace utilization](../images/insights-kubernetes-cluster.png)

</Figure>

### Saved queries, variables, and interactive investigation

- **Saved queries (`queryRef`):** Create reusable PromQL, TraceQL, SQL, Pyroscope, OpenCost, or structured records queries once with typed parameters and bind them across multiple widgets.
- **Dashboard variables:** Declare shared filters with a `defaultValue` and static `options` or dynamic `source` (`labelValues` from Prometheus/Tempo or `savedQuery` from records). Enable `multi: true` for multi-select filters (`[]` selects All).
- **Authoritative time sync, reading pause, and docked inspection:** Crosshair hover and brushed zoom ranges synchronize to one shared time domain with deterministic series color identity across the browser UI and native Go renderer. Pause live auto-refresh during investigation without altering saved dashboard settings, and dock pinned observations beside the canvas with accessible keyboard navigation.
- **Source compatibility & binding repair:** In **Explore**, Prometheus queries automatically fetch live `/api/v1/metadata` (for both local and shared Observability Gateway Prometheus providers) to verify units, histogram buckets, bounded-sample cardinality, and chart compatibility before handing off to a panel. Panel binding repair resolves unit mismatches and binding conflicts before saving.
- **Click-to-filter & drilldowns:** Bind clicks on selectable charts or rows to dashboard variables (`selectionBindings`) or navigate to linked dashboards carrying the selected labels and active time range (`drilldowns`).
- **Annotations, stored events & webhook push API:** Overlay deployments, incidents, alerts, and maintenance windows across time-based charts with `annotationSource` or push events from CI/CD and alerting pipelines via `POST /api/events/ingest` signed with a shared webhook secret ([Events Push API guide](events-api.md)), and configure bounded drill-in sub-widgets on hover/pin with `tooltipView`.
- **Application coverage (`covers`):** Attach a dashboard to matching Kubernetes Applications (`namespace`/`name` globs + variable bindings + `summaryWidgetId`) so it appears directly on Application detail pages and via `list_application_dashboards`.

<Figure title="Insights Explore · PromQL Editor & Source Compatibility" badge="Demo Explorer · Explore" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=service-overview" cta="Try Explore in Demo Explorer" caption="Syntax-checked PromQL editor, live series preview, and the Source & Visualization Compatibility inspector showing metric schema, unit metadata, and field roles.">

![Paprika Insights Explore workbench running a PromQL HTTP request rate query with live time series results and the expanded Source and visualization compatibility panel](../images/insights-explore.png)

</Figure>

### Investigation workbenches & reliability views

Beyond dashboard panels, Insights includes read-only investigation workbenches backed by the Observability Gateway and Insights API:

<CardGrid cols="2">
<Card eyebrow="Logs & Traces" badge="POST /api/insights/related-logs" title="Correlated trace-to-log inspection" href="insights-workbenches.md#correlated-trace-to-log-inspection" cta="Read workbench guide">
Query authorized Loki providers in explicit `exact_id` (32-hex trace / 16-hex span) or bounded `approximate_service_time` modes.
</Card>
<Card eyebrow="Profiles" badge="type: pyroscope" title="Differential profiling" href="pyroscope-provider.md" cta="Configure Pyroscope">
Compare control vs. canary CPU and memory Flamebearer v1 profiles from imported captures or a shared Grafana Pyroscope provider.
</Card>
<Card eyebrow="FinOps" badge="type: opencost" title="Interval cost allocation" href="opencost-provider.md" cta="Configure OpenCost">
Reconcile bounded Kubernetes cohort costs (`1h–168h`) with separate attempts vs. completions unit economics and explicit unallocated spend.
</Card>
<Card eyebrow="Alerting & Synthetics" badge="Read-only dry-run" title="Rule dry-runs & synthetic journeys" href="insights-workbenches.md#historical-alert-rule-dry-run-and-revision-diff" cta="Read workbench guide">
Replay alert thresholds, hold/recovery windows, and no-data policies read-only, and summarize synthetic journeys by run, step, and location.
</Card>
</CardGrid>

<Note title="Evidence coverage, comparisons, and bundle preflight">
Inspect explicit interval coverage and sampling provenance across nine coverage states, compare service investigations, release cohorts, observed dependency edges, and bounded cardinality across two windows, and run target-environment preflight before importing portable bundles. See [Insights investigation workbenches](insights-workbenches.md).
</Note>

### First-party starters & revision history

Four first-party starters ship with the Insights service (`list_starters` / `get_starter` over MCP, or **New from starter** in the UI):

| Starter ID | Focus |
| --- | --- |
| `service-overview` | Golden signals (request rate, error ratio, latency quantiles, distribution heatmap, endpoint breakdown, traces) |
| `slo-burn-rate` | Multi-window availability SLOs (`slo-summary`), error budget burn, and failing endpoints |
| `namespace-capacity` | Kubernetes CPU/memory usage vs requests/limits, throttling matrix, and pod placement |
| `paprika-control-plane` | Paprika controller liveness, reconcile lag, stale apps, exhausted retries, Insights query latency, and container resources |

Every dashboard keeps its **last 20 revisions** with author attribution and an optional commit message. Compare any two revisions with a semantic diff, load an earlier revision into the active draft (**Restore as draft**) to review before saving, or restore it directly as a new revision using the current ETag. Restores report `driftedSavedQueries` when referenced saved queries changed in the meantime.

## Build, query, and verify dashboards with Observe MCP

When the [Observability Gateway](observability-gateway.md) and Insights are enabled, AI agents connected to `/observe/mcp` (via the [Observe plugin](../../plugins/paprika-observe/README.md), bundling the `paprika-observe` and `paprika-dashboards` skills) can author, inspect, and visually verify the exact same saved dashboards:

<Steps>
<Step title="Discover providers, starters, and schemas">
Call `list_observability_providers`, `list_insights_providers` (maps `providerRef` `<namespace>/<name>` to `providerId`), `list_starters`, `get_starter`, `list_application_dashboards`, and `get_insights_schema` (`kind: "dashboard" | "widget" | "saved_query" | "plugin"`).
</Step>
<Step title="Validate and edit with exact ETags">
Run `validate_dashboard` (`execute: true` dry-runs every distinct widget query without saving), then use `create_saved_query`, `create_dashboard`, and atomic exact-ETag `patch_dashboard` (`widget_edits` add/update/remove). Observe MCP exposes no `delete_*` tools.
</Step>
<Step title="Read all signals in one call (query_dashboard)">
Executes every distinct widget query once over a shared `range` (`15m`..`30d`) or `start`/`end` with optional `variables` and `history_points`. Returns authoritative `structuredContent` (attention counts, thresholds, SLO budgets, freshness, deep-linked `dashboard.uiUrl`), a grouped **Markdown All-Signals Board** (`CRITICAL → WARNING → FAILED → STALE → OK`), and the interactive **`ui://paprika/dashboard` MCP App**.
</Step>
<Step title="Render snapshots and run visual QA (render_dashboard, render_chart)">
Works out of the box via the pure-Go native renderer (`engine: "native"` or `engine: "auto"`, zero Playwright required) producing crisp Gamma light/dark 1x/2x PNGs (~150 ms) or standalone vector SVGs (`format: "svg"`, <5 ms). When the optional private [browser renderer](observe-browser-renderer.md) sidecar is deployed, `engine: "auto"` / `"browser"` captures the live Insights UI (`chrome: "full"` or `"canvas"`, `390`/`768`/`1512`/`2560` px) and runs DOM visual checks (`visual.clipped-text`, `visual.internal-scroll`, `visual.empty-plot`, `visual.page-overflow`, `visual.widget-error`).
</Step>
</Steps>

## Dashboards as code & embedding

Author dashboards in concise YAML (`rows` shorthand), canonical JSON, the TypeScript SDK (`@paprika/insights`), or Terraform (`paprikacd/paprika`). Preview diffs and sync with `paprika insights plan` / `apply` / `release` or the MCP tools `convert_dashboard`, `plan_dashboards`, `apply_dashboards`, and `release_dashboard`. You can also mount live or read-only Insights dashboards inside internal portals using the `<paprika-insights>` custom element from `@paprika/insights-ui`.

<Figure title="Insights · Live YAML & JSON Dashboard Source Panel" badge="Demo Explorer · Dashboards as code" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Open in Demo Explorer" caption="Edit YAML or JSON side-by-side with the live dashboard canvas, validate schemas before applying, and export portable dashboard bundles including referenced saved queries.">

![Paprika Insights showing the Storefront Service Health canvas side by side with the Dashboard source YAML and JSON editor drawer](../images/insights-dashboards-as-code.png)

</Figure>

## Related guides

<CardGrid cols="3">
<Card eyebrow="Investigate" title="Investigation workbenches" href="insights-workbenches.md" cta="Read guide">
Correlated Loki logs, rule dry-runs, synthetic journeys, profiling, cost ledgers, and revision diffs.
</Card>
<Card eyebrow="Author" title="Dashboards as code" href="dashboards-as-code.md" cta="Read guide">
YAML `rows`, TypeScript SDK, Terraform provider, CLI `plan`/`apply`, and managed ownership locks.
</Card>
<Card eyebrow="Explore" title="Dashboard examples" href="dashboard-repository-examples.md" cta="Browse 39 examples">
Launch all 39 live demo dashboards and learn how to map their queries to real cluster providers.
</Card>
<Card eyebrow="Connect" title="Observability Gateway" href="observability-gateway.md" cta="Read guide">
`ObservabilityProvider` CRDs, all connectors, capacity budgets, RBAC delegation, and MCP tools.
</Card>
<Card eyebrow="Traces" title="Trace waterfalls" href="insights-trace-waterfall.md" cta="Read guide">
On-demand Tempo span waterfalls, safe semantic attributes, TraceQL builder, and correlated Loki logs.
</Card>
<Card eyebrow="Verify" title="Visual verification" href="observe-browser-renderer.md" cta="Read guide">
Deploy the isolated browser verification worker and inspect rendered viewports alongside `query_dashboard`.
</Card>
<Card eyebrow="Ingest" title="Events Push API" href="events-api.md" cta="Read guide">
Push deployment, incident, and alert markers via HMAC-SHA256 signed webhooks (`POST /api/events/ingest`).
</Card>
</CardGrid>
