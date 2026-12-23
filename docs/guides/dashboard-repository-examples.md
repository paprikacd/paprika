# Paprika Insights dashboard examples

Explore **39 interactive dashboards** and **36 chart types** directly in your browser without deploying a cluster. The public Demo Explorer runs the real Paprika Insights console against deterministic sample data—tooltips, variables, drag-zoom, Compact mode, Explore, and Dashboard-as-Code all work identically to a cluster installation.

<Focus eyebrow="Interactive Demo Explorer" badge="39 dashboards · 36 chart types" title="Try Paprika Insights live in your browser" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Launch Demo Explorer">
Every example runs locally in your browser on labelled sample fixtures—no sign-in required and no network requests leave your machine. Open any dashboard below to inspect panels, switch variables, drag-zoom time windows, or copy JSON, YAML, TypeScript, and Terraform snippets.
</Focus>

## Featured dashboards in the live Demo Explorer

### Storefront — synchronized service, reliability, and edge telemetry

The Storefront suite models an online shop across three linked dashboards: one service over 24 hours, 30-day reliability and error-budget burn, and the edge network. Shared rushes, releases, and incidents appear on every panel they touch at the same moment—traffic jumps, pods saturate, replicas follow, latency spikes, and event annotations mark the exact window.

<Figure title="Storefront · Service Health" badge="Demo Explorer · 17 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Open in Demo Explorer" caption="Synchronized KPI stats, status-class traffic area chart, latency distribution heatmap, percentile curves, and 30-day availability objective with burn-window controls.">

![Paprika Insights Storefront Service Health dashboard showing request rate, error ratio, p95 latency, replicas, latency distribution heatmap, and availability objective](../images/insights-storefront-service.png)

</Figure>

<CardGrid cols="3">
<Card eyebrow="Storefront · 24h" badge="17 widgets" title="Service health" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Open live dashboard">
Request classes, latency distribution heatmap, scaling, dependency latency, and 30-day SLO burn for one service.
</Card>
<Card eyebrow="Storefront · 30d" badge="13 widgets" title="Reliability & SLOs" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-reliability" cta="Open live dashboard">
Multi-window burn rates, service objectives, state-by-service strip, incident calendar, and 240 synthetic checks.
</Card>
<Card eyebrow="Storefront · Edge" badge="17 widgets" title="Edge and traffic" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-edge" cta="Open live dashboard">
Directional ingress/egress traffic, top destinations, status outcomes, source risk, and geographic connection map.
</Card>
</CardGrid>

### Paprika Control Plane & GitOps Delivery

The **Paprika Control Plane & GitOps Delivery** board models Paprika's own operational telemetry: stale applications, out-of-sync resources, exhausted retries, controller reconcile throughput and liveness, a GitOps promotion pipeline topology (`Git → Repo Server → Controller → Dev → Staging → Canary → Production`), 30-day controller reconcile SLOs, a ranked application drift table with sparklines, query latency distribution, release reconciliation waterfall traces, and control-plane container resources.

<Figure title="Paprika Control Plane & GitOps Delivery" badge="Demo Explorer · 13 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-control-plane" cta="Open in Demo Explorer" caption="Reconcile throughput by outcome, controller freshness liveness, interactive GitOps promotion topology, and 30-day controller reconcile SLOs.">

![Paprika Control Plane and GitOps Delivery dashboard showing stale applications, out-of-sync resources, reconcile outcomes, GitOps promotion topology, and 30-day reconcile SLOs](../images/insights-control-plane.png)

</Figure>

<Tip title="Run this board on your live cluster">
Start from the built-in `paprika-control-plane` starter via **New from starter** in the Insights UI or `list_starters` / `get_starter` over Observe MCP.
</Tip>

### Kubernetes Explorer — cluster, namespace, and workload drilldowns

Three linked dashboards model a synthetic cluster from cluster-wide pod placement down to a single namespace and workload. Choose a namespace or deployment on a chart to drill directly into its child dashboard carrying the active filter and time range, or choose a pod on the namespace board to cross-filter its charts.

<Figure title="Kubernetes Explorer · Cluster" badge="Demo Explorer · 12 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-kubernetes-cluster" cta="Open in Demo Explorer" caption="Availability-zone pod placement treemap, per-node CPU/memory request vs. limit bars, node readiness strip, and namespace utilization.">

![Paprika Insights Kubernetes Cluster Explorer showing pod placement by availability zone and node, CPU and memory request-versus-limit bars, and node readiness history](../images/insights-kubernetes-cluster.png)

</Figure>

<CardGrid cols="3">
<Card eyebrow="Kubernetes" badge="12 widgets" title="Cluster overview" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-kubernetes-cluster" cta="Open live dashboard">
Pod placement across zones and nodes, allocatable requests vs. limits, and node readiness history.
</Card>
<Card eyebrow="Kubernetes" badge="11 widgets" title="Namespace view" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-kubernetes-namespace" cta="Open live dashboard">
Namespace usage against requests, CPU throttling matrix, and clickable pod-level cross-filtering.
</Card>
<Card eyebrow="Kubernetes" badge="11 widgets" title="Workload detail" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-kubernetes-workload" cta="Open live dashboard">
Replica readiness, pod memory against limits, restart counts, and live PromQL guidance in [Kubernetes widgets](../design/insights/kubernetes-widgets.md).
</Card>
</CardGrid>

### Engineering & Product Packs

Eight linked dashboards showcase analytical charts (`histogram`, `box-plot`, `scatter-quadrant`, `lock-tree`, and `streamgraph`) across database diagnostics, frontend Real User Monitoring, and API delivery:

<Figure title="PostgreSQL Analytics · Primary & Replicas" badge="Demo Explorer · 21 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-postgres-analytics" cta="Open in Demo Explorer" caption="Active sessions by wait event, query execution latency heatmap, tuple operations, and WAL write vs. streaming replica replay with click-to-filter drilldowns.">

![Paprika Insights PostgreSQL Analytics dashboard showing connections, cache hit ratio, active sessions by wait event, query latency heatmap, and WAL replay rate](../images/insights-postgres-analytics.png)

</Figure>

<CardGrid cols="3">
<Card eyebrow="Database · Pack" badge="21 widgets" title="PostgreSQL analytics" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-postgres-analytics" cta="Open live dashboard">
Primary and replica health with linked drilldowns for [Storage & Vacuum](https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-postgres-disk), [Queries & Plans](https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-postgres-queries), [Pools & Sessions](https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-postgres-sessions), and [Replication](https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-postgres-replication).
</Card>
<Card eyebrow="Frontend · RUM" badge="14 widgets" title="Frontend health & Web Vitals" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-frontend-rum" cta="Open live dashboard">
Core Web Vitals (LCP, INP, CLS), hydration duration, JavaScript error rates, and browser-to-API waterfall traces.
</Card>
<Card eyebrow="Delivery · DORA" badge="14 widgets" title="Product & API delivery" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-product-delivery" cta="Open live dashboard">
Deployment frequency, API availability, dependency health, and linked [Component telemetry & traces](https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-component-detail).
</Card>
</CardGrid>

### High-density showcases, operations boards, and domain studies

Beyond core infrastructure boards, the Demo Explorer includes four high-density showcases, Grafana-imported operations and exporter boards, SLO/uptime dashboards, and three non-web domain studies illustrating the same widgets across grid operations, GPU inference fleets, and portfolio risk:

<Figure title="FinOps & Kubernetes Mesh · Capacity & Spend" badge="Demo Explorer · 11 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-finops-mesh" cta="Open in Demo Explorer" caption="Workload placement beside regional cloud-spend hexmaps, fleet CPU vs. memory efficiency pills, and domain spend treemaps.">

![Paprika Insights FinOps and Kubernetes Mesh dashboard showing workload placement, North America regional spend hexmap, fleet efficiency bars, and spend treemap](../images/insights-finops-cost.png)

</Figure>

<CardGrid cols="3">
<Card eyebrow="High-density" badge="16 widgets" title="Platform command" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-platform-command" cta="Open live dashboard">
Six headline KPIs over a latency heatmap, SLO objectives, inline gauges, waterfall traces, 180 monitors, and service flow.
</Card>
<Card eyebrow="High-density" badge="12 widgets" title="Global & regional atlas" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-atlas-command" cta="Open live dashboard">
Interactive country and state maps with locked viewports, edge traffic, routing topology, and a 36-PoP table.
</Card>
<Card eyebrow="Signals & traces" badge="5 widgets" title="Signal interactions" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-signal-features" cta="Open live dashboard">
Metrics, status history, and an expandable distributed trace waterfall sharing a single service variable.
</Card>
<Card eyebrow="Domain study" badge="13 widgets" title="Grid operations" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-studies-grid" cta="Open live dashboard">
Synthetic electricity grid over 24 hours: demand vs. forecast, generation mix, battery dispatch, and line limits.
</Card>
<Card eyebrow="Domain study" badge="15 widgets" title="Inference fleet" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-studies-inference" cta="Open live dashboard">
Synthetic GPU fleet serving language models: rack utilization, time to first token, queue depth, and routing.
</Card>
<Card eyebrow="Domain study" badge="12 widgets" title="Market risk" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-studies-market" cta="Open live dashboard">
Synthetic 30-day portfolio risk: benchmark return, drawdown, correlation matrix, and position liquidity.
</Card>
</CardGrid>

<Note title="Consistent numbers across every panel">
Every number shown twice on a sample dashboard is derived from the exact same underlying series: summary stats read the series their companion chart draws, and stacked parts add up to their reported total.
</Note>

## Sample data

Sample series follow your browser's clock. Request rates climb through the day and dip overnight and on weekends, latency exhibits short stalls, heaps climb and reset, and queues build and drain. Widening the time range exposes more of the same curve; narrowing it increases resolution; refreshing appends new points at the right edge.

Four synthetic event classes move all affected charts on a dashboard together:

| Event | Cadence | Observed effect across panels |
| --- | --- | --- |
| Rush | Lunchtime, evening, and one larger weekly peak | Traffic jumps, CPU saturates, replicas trail by several minutes, queues build |
| Release | Twice per weekday | Latency shifts to a new baseline; one release in five raises errors and rolls back |
| Short incident | ~2 per day per service, 5–40 minutes | Errors burst, latency spikes, and a downstream dependency degrades |
| Long incident | ~3 per month per service, 2–8 hours | Sustained error and latency elevation raises burn rate and marks service state history |

<Note title="Browser-local workspace persistence">
Edits you make in the Demo Explorer stay in your browser's local storage. New example dashboards are added once; any example you delete stays deleted until you re-import it from **Examples**. Every chart is explicitly labelled as sample data.
</Note>

## Chart types

Open **Chart types** in the [live Demo Explorer](https://paprikacd.github.io/paprika/demo/dashboard/insights/?view=charts) (or `/dashboard/insights/?view=charts` on your cluster) to browse all **36 chart types** with a four-format code switcher (**JSON**, **YAML**, **TypeScript**, and **Terraform**), preset style looks, and live option controls. You can also explore the standalone [public Chart Showcase](https://paprikacd.github.io/paprika/charts/#charts) with 85+ working examples and 26 interactive study lenses.

<Figure title="Paprika Chart Showcase · Working Chart Coverage" badge="85+ examples · 26 lenses" href="https://paprikacd.github.io/paprika/charts/#charts" cta="Open Chart Showcase" caption="Interactive chart library showing data contracts, live wide/narrow panel testing, fixture switching, and selection context.">

![Paprika public Chart Showcase displaying the interactive global Connection Geography map alongside the working chart catalog](../images/insights-chart-browser.png)

</Figure>

Each chart type in the Demo Explorer has a deep link—for example [`?view=charts&chart=distribution-heatmap`](https://paprikacd.github.io/paprika/demo/dashboard/insights/?view=charts&chart=distribution-heatmap) or [`?view=charts&chart=slo-summary`](https://paprikacd.github.io/paprika/demo/dashboard/insights/?view=charts&chart=slo-summary). The [coverage inventory](../design/insights/repository-examples/implementation-notes.md) documents source adaptations and query mappings.

## Explore locally

Every Paprika installation includes the exact same offline sample workspace at `/dashboard/insights/?example=1`. Choose **Examples** on the **Dashboards** page to browse or re-import entries without contacting any live telemetry provider.

## Connect live data

<Steps>
<Step title="Configure your telemetry providers">
Create the required `ObservabilityProvider` resources on **Observability** (or via `kubectl`), keeping credentials inside Kubernetes Secrets labelled `observability.paprika.io/credentials=true`.
</Step>
<Step title="Review example requirements in the live workspace">
Open **Examples** in your cluster's live Insights workspace, choose a dashboard bundle, and inspect **Adaptations and data requirements** to see every placeholder provider and expected signal.
</Step>
<Step title="Map placeholders and run preflight">
Map each placeholder to a connected provider of the matching type (Prometheus, Tempo, PostgreSQL, Pyroscope, OpenCost, or Uptime). Review any dashboard or saved-query collisions with Keep/Copy/Replace choices and exact ETag checks before importing.
</Step>
<Step title="Verify live coverage across variables">
Select dashboard variables and inspect the returned series and records. Empty, unavailable, and partial states remain explicit—no live query ever falls back to sample fixtures. See [validating dashboard data coverage](dashboard-data-coverage.md).
</Step>
</Steps>

Supported live adapters for metrics, traces, profiles, costs, and typed records:

| Telemetry domain | Adapter & access requirements |
| --- | --- |
| Metrics & histograms | [Prometheus](observability-gateway.md#configuring-providers) or OTLP metrics provider with `metrics:read` credentials |
| Distributed traces | [Tempo](insights-trace-waterfall.md) or OTLP trace provider |
| Continuous profiles | [Grafana Pyroscope](pyroscope-provider.md) with bounded Flamebearer v1 stack queries |
| Kubernetes interval costs | [OpenCost](opencost-provider.md) with explicit unallocated spend separation |
| SQL analytics dashboards | [PostgreSQL](postgresql-provider.md) with a dedicated `SELECT`-only reader role and verified TLS |
| Uptime & SLO dashboards | [Uptime](uptime-provider.md) with organization membership and bearer/refresh credentials |

<Warning title="Provider selection does not provision grants">
Selecting a provider during import does not create database roles, scrape jobs, or upstream tokens. The PostgreSQL connector rejects privileged writer/admin roles, private CAs must be trusted via `observabilityGateway.additionalCACertificates`, and target metrics or tables must exist at the destination.
</Warning>

## Saved queries, widgets and MCP

SQL queries use a parameterized editor with positional bindings (`$1`, `$2`, …) separated from the SQL statement; structured record providers use a typed JSON operation editor. Record previews support tables, cards, treemaps, matrices, line charts, and bar charts with explicit column mappings.

Exported bundles include every referenced saved query as portable JSON and share the exact storage layer as [Paprika Observe MCP](observability-gateway.md#the-mcp-surface):

- Discover providers with `list_insights_providers` and authoring schemas with `get_insights_schema`.
- Query typed rows with `query_records` or execute an entire saved dashboard in one call with `query_dashboard`.
- Update shared documents safely with exact ETags—clean UI tabs synchronize automatically without overwriting unsaved drafts.

## Verification

Run the repository gallery browser suite against a local UI:

```sh
cd ui
node e2e/run-insights.mjs e2e/insights-repository-examples.e2e.mjs
```

It renders every sample widget in light and dark themes, checks overflow and runtime errors, validates portable query closure, and verifies that sample mode makes zero live provider requests. The application-records suite additionally runs the Observe → Insights → UI flow against an isolated PostgreSQL instance (`ui/e2e/insights-application-records.e2e.mjs`).
