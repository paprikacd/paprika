# Dashboards as code that humans and AI agents can safely co-author

Observability teams usually end up trapped between two broken workflows. On one side is click-ops: engineers edit dashboards in a browser until nobody remembers which PromQL expression changed, why a threshold moved, or how to promote the layout across staging and production. On the other side is raw JSON-in-Git: 1,500 lines of brittle `x/y/w/h` coordinates that engineers hate reviewing and AI agents routinely corrupt when attempting a one-line edit.

Paprika Insights solves this by treating **visual authoring, Git-managed dashboards as code, and AI agent authoring over Observe MCP as three equal front-ends over one canonical, ETag-guarded document contract.**

<Focus eyebrow="Interactive Demo Explorer" badge="JSON · YAML · TypeScript · Terraform" title="Inspect live Dashboard-as-Code and 36 chart snippets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Open in Demo Explorer">
Open **Dashboard as code** in the sidebar of the live Demo Explorer to inspect canonical YAML/JSON alongside a running 17-widget dashboard, or open **Chart types** to copy JSON, YAML, TypeScript, and Terraform snippets for every widget.
</Focus>

## Four authoring formats, one canonical dashboard document

Every Paprika dashboard compiles to the same declarative `schemaVersion: 1` JSON model across all 6 built-in widget types and 30 registered plugins (dashboard documents never carry arbitrary executable code). Teams choose whichever source format fits their workflow:

<Tabs label="Dashboards-as-code authoring formats">
<Tab label="YAML 1.2 (rows shorthand)">
Eliminate manual `x/y/w/h` layout math by declaring horizontal rows with optional `span` (`1..12`) and height `h`:

```yaml
schemaVersion: 1
id: checkout-health
title: Checkout health
timeRange: 6h
refreshInterval: 30
rows:
  - h: 2
    widgets:
      - id: request-rate
        title: Request rate
        type: stat
        providerId: prom-main
        query: sum(rate(http_requests_total{service="checkout"}[5m]))
        unit: req/s
      - id: error-ratio
        title: Error ratio
        type: stat
        providerId: prom-main
        query: sum(rate(http_requests_total{service="checkout",status=~"5.."}[5m])) / sum(rate(http_requests_total{service="checkout"}[5m])) * 100
        unit: "%"
  - h: 4
    widgets:
      - id: latency-p95
        title: p95 latency
        type: timeseries
        span: 8
        providerId: prom-main
        query: histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service="checkout"}[5m])))
        unit: s
      - id: by-route
        title: Requests by route
        type: bar
        span: 4
        providerId: prom-main
        query: sum by (route) (rate(http_requests_total{service="checkout"}[5m]))
        unit: req/s
```
</Tab>
<Tab label="CLI plan & apply">
Preview exact diffs against your live Paprika server before writing anything, then apply atomically with exact ETags and optional managed ownership locks:

```sh
paprika insights convert checkout.yaml --to json
paprika insights plan ./dashboards/
paprika insights apply ./dashboards/ --source git:platform-dashboards
```
</Tab>
<Tab label="Observe MCP co-authoring">
AI agents connected to `/observe/mcp` use the exact same validation, planning, and atomic patching primitives:

- `get_insights_schema` (`dashboard`, `widget`, `saved_query`, `plugin`)
- `validate_dashboard` (`execute: true` runs each distinct query once without saving)
- `plan_dashboards` & `apply_dashboards` for Git-aligned multi-dashboard syncs
- `patch_dashboard` (`widget_edits` add/update/remove by stable widget ID with exact ETag)
</Tab>
</Tabs>

<Figure title="Insights · Live YAML & JSON Dashboard Source Panel" badge="Demo Explorer · Dashboards as code" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Open in Demo Explorer" caption="Edit YAML 1.2 or JSON directly alongside the running canvas, see live added/changed/removed widget counts, validate before applying, and export portable bundles.">

![Paprika Insights showing the Storefront Service Health canvas side by side with the Dashboard source YAML and JSON editor drawer](../../../docs/images/insights-dashboards-as-code.png)

</Figure>

See the full [Dashboards as code guide](../../../docs/guides/dashboards-as-code.md) for TypeScript SDK (`@paprika/insights`), Terraform (`paprikacd/paprika`), and strict YAML 1.2 rules.

## Verify metric semantics before binding a widget

Most broken dashboards fail *before* layout: someone plots a counter without `rate()`, feeds a pre-computed `histogram_quantile(...)` into a cumulative `distribution-heatmap`, or drops milliseconds into a seconds-formatted panel.

In **Insights → Explore**, Prometheus queries automatically call live metadata (`GET /api/insights/providers/{id}/metadata?kind=metric_metadata&metric=<name>`, translated to `POST /observe/api/explore` for shared Observability Gateway providers). Before handing a query off to a panel, Explore classifies:

- **Fact provenance:** `provider_fact` (live Prometheus `/api/v1/metadata`) vs. `user_assertion` vs. `inference`.
- **Representation:** cumulative `_bucket` / `le` histograms vs. derived quantiles vs. plain counters and gauges.
- **Bounded-sample cardinality:** exact inspected series count while keeping global active cardinality explicitly `"unknown"`.
- **Chart-type verdicts:** `compatible`, `needs_mapping`, `needs_derived_query`, or `unavailable` across all 36 chart types.

<Figure title="Insights Explore · PromQL Editor & Source Compatibility" badge="Demo Explorer · Explore" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=service-overview" cta="Try Explore in Demo Explorer" caption="Live PromQL preview paired with the Source & Visualization Compatibility inspector verifying metric schema, unit metadata, and dimension roles before saving.">

![Paprika Insights Explore workbench running a PromQL HTTP request rate query with live time series results and the expanded Source and visualization compatibility panel](../../../docs/images/insights-explore.png)

</Figure>

When an existing saved query drifts from a panel's configured units or columns, **panel binding repair** highlights unit mismatches and binding conflicts before saving the draft. And when promoting a portable dashboard bundle into a new cluster, **target-environment preflight** checks authorized provider types and capabilities before importing.

## Concurrency without collisions: exact ETags, locks, and 20-revision diffs

Human-and-AI co-authoring breaks down the moment two writers race on the same document. Paprika prevents silent overwrites at every layer:

<Steps>
<Step title="Exact-ETag conditional writes everywhere">
Both browser saves, CLI `paprika insights apply`, and MCP `update_dashboard` / `patch_dashboard` require the exact ETag from the latest read. Wildcard ETags are rejected; a `412 Precondition Failed` forces a clean reload and merge instead of silently clobbering someone's change.
</Step>
<Step title="Managed ownership locks for Git-driven boards">
Dashboards applied with a managed `source` carry an ownership lock so ad-hoc edits cannot accidentally diverge from Git until explicitly released with `paprika insights release` or MCP `release_dashboard`.
</Step>
<Step title="Semantic revision diffs and Restore as draft">
Every saved dashboard retains its last 20 revisions with author attribution and commit messages. Compare any two revisions with a semantic diff (added, removed, and changed widgets, variables, queries, and layouts), load an earlier version via **Restore as draft** to review before saving, and inspect `driftedSavedQueries` when referenced queries have changed in the meantime.
</Step>
</Steps>

<Tip title="Browse all 36 chart types with live code switching">
Open the [Chart Types browser](https://paprikacd.github.io/paprika/demo/dashboard/insights/?view=charts) in the Demo Explorer or visit the [public Chart Showcase](/paprika/#charts) to compare working chart renderers, test narrow vs. wide layouts, and copy JSON, YAML, TypeScript, or Terraform snippets directly into your repository.
</Tip>

<Figure title="Paprika Chart Showcase · Working Chart Coverage" badge="85+ examples · 26 lenses" href="https://paprikacd.github.io/paprika/charts/#charts" cta="Open Chart Showcase" caption="Interactive chart gallery exposing data contracts, wide/narrow responsive previews, fixture controls, and selection context on synthetic data.">

![Paprika public Chart Showcase displaying the interactive global Connection Geography map alongside the working chart catalog](../../../docs/images/insights-chart-browser.png)

</Figure>

## Limits to keep in mind

Declarative schemas, live metadata checks, and exact-ETag plans catch structural, unit, and concurrency bugs, but they cannot guarantee that an upstream Prometheus job is actually scraping a new workload or that a dashboard's questions match your team's on-call runbook. Always pair `validate_dashboard` / `plan_dashboards` with live execution (`query_dashboard`) and visual inspection (`render_dashboard`).

<CardGrid cols="3">
<Card eyebrow="Guide · Code" title="Dashboards as code" href="../../../docs/guides/dashboards-as-code.md" cta="Read guide">
YAML 1.2 `rows`, TypeScript SDK, Terraform resources, and `paprika insights plan/apply`.
</Card>
<Card eyebrow="Blog · Architecture" title="AI-first orchestration vision" href="ai-first-dashboarding-and-infrastructure-orchestration.md" cta="Read article">
Why Paprika unifies GitOps delivery and observability behind governed MCP surfaces.
</Card>
<Card eyebrow="Blog · MCP" title="Build & verify via MCP" href="building-dashboards-with-mcp.md" cta="Read article">
Step-by-step discover → query → save → render workflow for AI agents.
</Card>
</CardGrid>
