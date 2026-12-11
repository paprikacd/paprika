# Paprika Insights dashboard examples

Open **Insights → Examples** to browse the repository library. It contains the
seven Shorted Grafana dashboards, Shorted's application dashboards, Uptime's
Overview, SLO and Reliability dashboards, a Shorted widget collection, a
Paprika signal-interaction example, a Kubernetes explorer, a Storefront,
three domain studies, four high-density showcases, eight engineering & product
packs, and a Paprika Control Plane & GitOps Delivery board: **22 entries,
38 sample dashboards, and 458 sample widgets** in total (39 dashboards in the
sample workspace when combined with the built-in `service-overview` starter,
covering all **36 chart types**).

The **Paprika Control Plane & GitOps Delivery** dashboard (`example-paprika-control-plane`)
models Paprika's own operational telemetry: stale applications, out-of-sync
resources, exhausted retries, controller reconcile throughput and liveness, a
GitOps promotion pipeline topology (`Git → Repo Server → Controller → Dev → Staging → Canary → Production`),
30-day controller reconcile SLOs, a ranked application drift table with sparklines,
query latency distribution, release reconciliation waterfall traces, and
control-plane container resources. For a live cluster, start from the
`paprika-control-plane` starter via `list_starters` / `get_starter`.

The **Engineering & Product Packs** (`paprika-engineering-packs`) add eight
linked dashboards: PostgreSQL Analytics (with click-to-filter by table and four
dedicated drilldowns for Storage & Vacuum, Queries & Plans, Pools & Sessions,
and Replication — showcasing the analytical `histogram`, `box-plot`,
`scatter-quadrant`, `lock-tree`, and `streamgraph` plugins), Frontend Health &
Web Vitals (RUM), Product & API Delivery (DORA), and per-component telemetry
with waterfall traces.

The Kubernetes explorer is three linked dashboards on a synthetic cluster: the
cluster, one namespace and one workload. Choose a namespace or a deployment on
a chart to open it, and choose a pod on the namespace dashboard to filter its
charts. It has no live bundle; [Kubernetes widgets](../design/insights/kubernetes-widgets.md)
has the PromQL for a real cluster.

The Storefront is three dashboards for a synthetic online shop: one service
over a day, reliability over thirty days and the edge network. They use the
chart types no source dashboard uses, such as the distribution heatmap, the
availability objective, the uptime calendar, the maps and the request path.
A rush, a release or an incident shows on every chart it touches at the same
moment: traffic jumps, the pods saturate, replicas follow, errors burst, and
the event is a marker on the charts and a row in the events table. It has no
live bundle.

The domain studies are three dashboards outside web operations: an
electricity grid over a day, a fleet of GPUs serving language models, and the
risk of an investment portfolio over a month. They show the same widgets
reading other subjects. Every figure in them is invented, and so are the
places, assets, models and companies. They have no live bundle.

The high-density showcases are four dense dashboards that show many chart
features at once: maps with borders, zoom and a locked view; an operations
board of stats, heatmaps, objectives, traces and monitors; Kubernetes
placement and cloud spend; and a lab of spiky, ramping, surging and
oscillating signals to zoom by dragging. They read the Storefront's and the
Kubernetes explorer's series, and records of their own. They have no live
bundle.

A number that one of these dashboards shows twice is the same number: a stat
reads the series its chart draws, and the parts of a total add up to it.

## Sample data

Sample series follow the clock. A request rate rises through the day and
falls at night and at the weekend, latency has short stalls, a heap climbs and
drops back, and a queue builds and drains. A wider range shows more of the
same line, a narrower one shows it in more detail, and a refresh adds new
points at the right edge. The day is read in your browser's time zone.

Four kinds of event move the series of a dashboard together:

| Event | How often | What it does |
|---|---|---|
| Rush | At lunchtime and in the evening, with a larger sale one weekday a week | Traffic jumps, CPU saturates, replicas follow a few minutes late, queues build |
| Release | Twice on a weekday | Latency settles at a new level; one release in five raises errors and is rolled back |
| Short incident | About two a day for each service, 5 to 40 minutes | Errors burst, latency spikes, a dependency goes down |
| Long incident | About three a month for each service, 2 to 8 hours | Errors and latency stay raised for hours, less sharply than in a short incident; the burn rate rises and the service's state shows the incident |

If you opened the example workspace before, your browser kept its copy. New
example dashboards are added to that copy once; one you remove stays removed.

The values are generated, not recorded. Each chart is labelled as sample data.

## Chart types

Open **Chart types** in the Insights sidebar, or
`/dashboard/insights/?view=charts`, to browse every chart type the widget
library offers. It has two panes of one height. The left one lists the chart
types, each with its own icon: search it, or narrow it by group or by the kind
of data a chart reads. The right one shows the chosen chart type in tabs: one
for each example, drawn from a widget of the example dashboards at the size it
has on its dashboard with a **four-format code switcher** (JSON, YAML, TypeScript,
and Terraform) to copy, plus a style look randomizer and live settings controls. What
the chart is good for and the data it needs stay at the foot of the pane. On a
narrow screen the list is a row above the chart. Each chart type has its own
address, such as `?view=charts&chart=distribution-heatmap`. The browser always
uses sample data, in a live workspace too.

The gallery records source paths, revisions, query mappings and adaptation
limits. The [coverage inventory](../design/insights/repository-examples/implementation-notes.md)
accounts for every source Grafana target and the application dashboard regions.
These are native Paprika adaptations; source-specific controls and presentation
differences are documented alongside each entry.

## Explore locally

Open `/dashboard/insights/?example=1`. A fresh browser example workspace includes
the whole library under **Repository examples**. Existing edited workspaces are
preserved; use **Examples** to import another entry. Samples are explicitly
labelled and use local fixture data without contacting providers.

The housing examples include the source's authored historical data and formulas,
with their original dates. Those are static source-backed examples, not live
telemetry. Other sample data is illustrative.

## Connect live data

1. Configure the required provider on **Observability**, using the provider
   catalog's field and credential guidance. Existing Prometheus and Tempo
   providers remain usable.
2. In the live Insights workspace, open **Examples**, choose a dashboard and
   review **Adaptations and data requirements**.
3. Map every placeholder to a connected provider of the matching type. Review
   the dashboard and saved-query conflicts, then import. Imports preserve the
   normal Keep/Copy/Replace choices and ETag checks.
4. Select dashboard variables and inspect the returned data. Empty, unavailable
   and partial results remain visible; no live query falls back to sample data.

Application and database sources use these adapters:

| Source | Adapter and access |
| --- | --- |
| Shorted RPC, market and news data | [Shorted](shorted-provider.md), with fixed read operations and optional public-source credentials |
| Shorted admin dashboard | Shorted with a separate authorized `adminToken`; fixed GET reads only |
| Uptime application dashboards | [Uptime](uptime-provider.md), with organization membership and a bearer or Firebase refresh credential |
| Shorted SQL dashboards | [PostgreSQL](postgresql-provider.md), with a dedicated SELECT-only reader and verified TLS |

Selecting a provider does not provision source credentials or database grants.
The PostgreSQL adapter rejects privileged writer/admin roles. A private database
certificate authority must be trusted by the gateway runtime. Source metric
names, tables and permissions must exist at the selected destination.

## Saved queries, widgets and MCP

Application queries use a JSON operation editor. PostgreSQL uses a SQL editor
with separate typed bindings; dashboard variables belong in the binding array,
while SQL contains `$1`, `$2`, and so on. Record previews offer tables, cards,
treemaps, matrices, line charts and bar charts with explicit column mappings.

Bundles include all referenced saved queries and can be downloaded as portable
JSON. Imported documents use the same storage as Paprika Observe MCP. Discover
providers with `list_insights_providers`, inspect authoring shapes with
`get_insights_schema`, and create or patch saved queries and dashboards with
the existing authoring tools. Updates require the current ETag and synchronize
with clean UI views without overwriting unsaved drafts.

Use `query_records` to read a provider's typed rows. Use `query_dashboard` to
collect a saved dashboard's bound queries once and receive compact signals.
Record summaries include a bounded preview, the returned-row count, and
separate provider/summary truncation indicators. A returned page count is not
the source's total inventory count.

## Verification

Run the repository gallery browser suite against a local UI:

```sh
cd ui
node e2e/run-insights.mjs e2e/insights-repository-examples.e2e.mjs
```

It renders every sample widget in light/dark modes, checks overflow and runtime
errors, validates portable query closure, and verifies that sample mode makes
no live provider requests. The application-records suite additionally runs the
Observe → Insights → UI flow with a real isolated PostgreSQL database. Its
required local database setting is documented in
`ui/e2e/insights-application-records.e2e.mjs`.
