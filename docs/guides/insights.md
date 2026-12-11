# Paprika Insights Dashboards

Paprika Insights is the observability workspace built into the Paprika console at `/dashboard/insights`. It composes metrics, distributed traces, and typed records from authorized `ObservabilityProvider` sources into versioned dashboards you can author visually in the browser, programmatically as code (YAML, JSON, TypeScript, or Terraform), or interactively through an AI agent over Observe MCP.

## Try the live workspace without a cluster

Every installation includes an offline sample workspace at `/dashboard/insights/?example=1`, and the public documentation site publishes the exact same static console build with **39 example dashboards** and all **36 chart types** running on labelled synthetic fixtures. Nothing leaves your browser until you connect a live provider in a cluster.

## Core capabilities

### 36 chart types across metrics, traces, and records

Insights ships **6 built-in widget types** and **30 registered plugins** — every one persisted as declarative data (dashboard documents never contain executable code):

- **Over time (6):** `timeseries`, `stacked-timeseries`, `small-multiples`, `directional-traffic`, `streamgraph`, `records-line`
- **Single values & objectives (3):** `stat` (sparkline + prior-window `compare`), `threshold-gauge` (`linear`, `segmented`, `radial`), `slo-summary` (multi-window burn rates & error budget)
- **Comparison & ranking (6):** `bar`, `pie`, `records-bar`, `record-treemap`, `record-matrix`, `scatter-quadrant`
- **Distributions (3):** `distribution-heatmap` (cumulative `le` buckets with brush-to-traces), `histogram` (auto p50/p95/p99 + baseline/SLA lines), `box-plot` (five-number spread + outliers)
- **Status & history (6):** `heatmap` (latest-sample status cells), `status-grid` (up to 2,048 monitors), `status-history`, `uptime-calendar`, `uptime-timeline`, `incident-calendar`
- **Tables, records & traces (4):** `table`, `record-table` (inline `cellStyles`: bars, segmented gauges, sparklines, status badges, `rank`, and `timeSelection`), `record-list`, `traces` (`list` and inline `waterfall` with `traceColorMode` and `traceIcons`)
- **Maps, topology & hierarchies (4):** `connection-map`, `geo-heatmap`, `pipeline-topology` (with automatic latency, error-rate, and sparkline tooltips), `lock-tree`
- **Kubernetes capacity (4):** `kubernetes-placement`, `kubernetes-resource-bars`, `kubernetes-throttle-matrix`, `kubernetes-resource-trend`

Browse live interactive specimens, settings, and four-format code snippets (JSON, YAML, TypeScript, Terraform) under **Insights → Chart types** (`/dashboard/insights/?view=charts`). The machine-generated field catalogue lives in [the contract reference](../design/insights/contract-reference.md) and [widget-plugins.json](../design/insights/widget-plugins.json).

### Saved queries, variables, and interactive investigation

- **Saved queries (`queryRef`):** Create reusable PromQL, TraceQL, SQL, or structured records queries once with typed parameters and bind them across multiple widgets.
- **Dashboard variables:** Declare shared filters with a `defaultValue` and static `options` or dynamic `source` (`labelValues` from Prometheus/Tempo or `savedQuery` from records). Enable `multi: true` for multi-select filters (`[]` selects All).
- **Click-to-filter & drilldowns:** Bind clicks on selectable charts or rows to dashboard variables (`selectionBindings`) or navigate to linked dashboards carrying the selected labels and active time range (`drilldowns`).
- **Annotations & tooltip widgets:** Overlay releases or incidents across time-based charts with `annotationSource` ([recorded chart events](insights-chart-events.md)) and configure bounded drill-in sub-widgets on hover/pin with `tooltipView`.
- **Application coverage (`covers`):** Attach a dashboard to matching Kubernetes Applications (`namespace`/`name` globs + variable bindings + `summaryWidgetId`) so it appears directly on Application detail pages and via `list_application_dashboards`.

### First-party starters & revision history

Four first-party starters ship with the Insights service (`list_starters` / `get_starter` over MCP, or **New from starter** in the UI):

| Starter ID | Focus |
| --- | --- |
| `service-overview` | Golden signals (request rate, error ratio, latency quantiles, distribution heatmap, endpoint breakdown, traces) |
| `slo-burn-rate` | Multi-window availability SLOs (`slo-summary`), error budget burn, and failing endpoints |
| `namespace-capacity` | Kubernetes CPU/memory usage vs requests/limits, throttling matrix, and pod placement |
| `paprika-control-plane` | Paprika controller liveness, reconcile lag, stale apps, exhausted retries, Insights query latency, and container resources |

Every dashboard keeps its **last 20 revisions** with author attribution and an optional commit message. Restoring an earlier revision creates a new revision using the current ETag and reports `driftedSavedQueries` when referenced saved queries changed in the meantime.

## Build, query, and verify dashboards with Observe MCP

When the [Observability Gateway](observability-gateway.md) and Insights are enabled, AI agents connected to `/observe/mcp` (via the [Observe plugin](../../plugins/paprika-observe/README.md), bundling the `paprika-observe` and `paprika-dashboards` skills) can author, inspect, and visually verify the exact same saved dashboards:

1. **Discover & inspect schemas:** `list_observability_providers`, `list_insights_providers` (maps `providerRef` `<namespace>/<name>` to `providerId`), `list_starters`, `get_starter`, `list_application_dashboards`, and `get_insights_schema` (`kind: "dashboard" | "widget" | "saved_query" | "plugin"`).
2. **Validate & edit safely:** `validate_dashboard` (`execute: true` dry-runs every distinct widget query without saving), `create_saved_query` / `create_dashboard`, and atomic exact-ETag `patch_dashboard` (`widget_edits` add/update/remove). Observe MCP exposes no `delete_*` tools.
3. **See all signals in one place (`query_dashboard`):** Executes every distinct widget query once over a shared `range` (`15m`..`30d`) or `start`/`end` with optional `variables` and `history_points`. Returns:
   - Authoritative `structuredContent` with `attention` counts, threshold bands, breach summaries, SLO budgets, freshness, `warnings`, and a deep-linked `dashboard.uiUrl`.
   - A compact synopsis plus an attention-first **Markdown All-Signals Board** (`CRITICAL → WARNING → FAILED → STALE → OK`) with inline Unicode sparklines, min..max ranges, deltas, and compact record/trace tables.
   - An interactive **`ui://paprika/dashboard` MCP App** in hosts supporting MCP Apps, letting you switch time ranges, variables, filters, and light/dark themes inline.
4. **Render snapshots & visual QA (`render_dashboard`, `render_chart`):** Works out of the box with a built-in pure-Go native renderer (`engine: "native"` or automatic fallback under `engine: "auto"`, zero Playwright required) producing crisp Gamma light/dark 1x/2x PNGs (~150 ms) or standalone vector SVGs (`format: "svg"`, <5 ms) directly from live `query_dashboard` signals. When the optional private [browser renderer](observe-browser-renderer.md) sidecar is also deployed, `engine: "auto"` / `"browser"` captures the live Insights UI (`chrome: "full"` or clean presentation `chrome: "canvas"`, `390`/`768`/`1512`/`2560` px, or `render_chart` with `inspect: true` for live tooltips/sub-charts) and runs DOM visual QA checks (`visual.clipped-text`, `visual.internal-scroll`, `visual.empty-plot`, `visual.page-overflow`, `visual.widget-error`). Both engines return structured capture/widget metadata (`engine`, `format`, `bounds`, `state`, `sha256`, `byteLength`).

## Dashboards as code & embedding

- **Git-managed dashboards:** Author dashboards in concise YAML (`rows` shorthand), canonical JSON, the TypeScript SDK (`@paprika/insights`), or Terraform (`paprikacd/paprika`). Preview diffs and sync with `paprika insights plan` / `apply` / `release` or the MCP tools `convert_dashboard`, `plan_dashboards`, `apply_dashboards`, and `release_dashboard`. See [Dashboards as code](dashboards-as-code.md).
- **Embeddable web component:** Mount live or readonly Insights dashboards inside internal portals using the `<paprika-insights>` custom element from `@paprika/insights-ui`.

## Related guides

- [Dashboards as code](dashboards-as-code.md) — YAML `rows`, TypeScript SDK, Terraform provider, CLI, and managed ownership.
- [Dashboard examples](dashboard-repository-examples.md) — Browse all 38 catalog dashboards and connect them to live providers.
- [Observability Gateway](observability-gateway.md) — `ObservabilityProvider` CRDs, connectors, capacity budgets, and MCP tools.
- [Render dashboards for visual verification](observe-browser-renderer.md) — Deploy the isolated Chromium verification worker.
- [Trace waterfalls](insights-trace-waterfall.md) & [recorded chart events](insights-chart-events.md) — Deep dives on spans, icons, and event annotations.
