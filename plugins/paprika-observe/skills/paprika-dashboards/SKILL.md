---
name: paprika-dashboards
description: Create, edit, patch, style, validate, query, and visually verify Paprika Insights dashboards and charts over Observe MCP or dashboards-as-code. Covers all 36 chart types (6 built-ins and 30 plugins), exact-ETag widget_edits, thresholds, variables, revisions, and visual QA remediation.
---

# Paprika Dashboards & Charts

Use this skill alongside [paprika-observe](../paprika-observe/SKILL.md) whenever the user asks to create, edit, restyle, troubleshoot, inspect, or visually verify a Paprika Insights dashboard or chart.

Reads (`list_*`, `get_*`, `get_insights_schema`, `validate_dashboard`, `query_dashboard`, `render_dashboard`, `render_chart`, `convert_dashboard`, `plan_dashboards`) require `paprika:observe`. Writes (`create_*`, `update_*`, `patch_*`, `restore_dashboard_revision`, `apply_dashboards`, `release_dashboard`) additionally require `paprika:insights:write` and human Insights write permission. Observe MCP deliberately exposes no `delete_*` tools; pruning happens only through `apply_dashboards` with explicit `prune: true` on `mcp`-managed dashboards.

## References (load on demand)

- [Rich chart & showcase recipes](references/rich-chart-recipes.md) — demoset-grade composition blueprint, 14 copy-paste schema-verified JSON recipes (`distribution-heatmap` + Tempo brush, `traces` waterfall + `traceIcons`, `pipeline-topology` magic tooltips, `annotationSource` event bands, ranked `record-table`, `lock-tree`, `scatter-quadrant`, `status-history`, maps, treemaps), and full styling options reference.
- [Chart families (all 36 chart types)](references/chart-families.md) — selector across 6 built-ins + 30 plugins, `dataKind`, required config keys, magic tooltip columns, and starter grid sizes.
- [Patching, styling, and dashboards-as-code](references/patching-and-styling.md) — worked `patch_dashboard` / `widget_edits` recipes, ETag conflict recovery, thresholds, `record-table` `cellStyles`/`rank`, `traceIcons`, drilldowns, `covers`, and YAML `rows`.
- [Troubleshooting signals and queries](references/troubleshooting-signals.md) — decision tree for empty, stale, partial, truncated, or failing panels, Prometheus metadata/series probes, and PostgreSQL positional parameter bindings.

## Workflow A — Edit or patch an existing dashboard

Prefer `patch_dashboard` over full-document `update_dashboard` so untouched widgets, bindings, and layout survive cleanly.

1. **Locate the dashboard.** Use `list_application_dashboards` when the user names a Kubernetes application (`namespace` + `name`), or `list_dashboards` otherwise.
2. **Read current state & ETag.** Call `get_dashboard` with `id`. Keep the returned `etag` verbatim. Never guess or reuse a stale ETag.
3. **Check exact field contracts.** Read `get_insights_schema` with `kind: "widget"` for widget options/layout and `kind: "plugin"` for plugin `config` shapes before inventing keys.
4. **Apply atomic edits.** Call `patch_dashboard` with `id`, exact `etag`, an optional revision `message`, `patch` (for top-level fields like `title`, `description`, `timeRange`, `variables`, `covers`, `annotationSource`), and/or `widget_edits`:
   - `{"op":"update","id":"<widget-id>","patch":{...}}` merges nested objects, removes keys set to `null`, and **replaces arrays as a whole** (always send the full array when editing `thresholds`, `seriesColors`, `referenceLines`, `variables`, or `cellStyles`).
   - `{"op":"add","widget":{...}}` appends a complete widget; overlapping coordinates automatically slide to the next free slot (`placements` reports where it landed).
   - `{"op":"remove","id":"<widget-id>"}` deletes one widget by ID.
   - If the server returns an ETag conflict, call `get_dashboard` again, compare the concurrent change, and reapply only the intended edit.
5. **Dry-run and verify live data.** Call `validate_dashboard` (`id` + `execute: true`) to catch lint errors and empty/broken queries, then `query_dashboard` to verify live signals and `attention`.
6. **Visually verify when available.** If `render_dashboard` is listed, verify at `1512`, `390`, and `2560` in both `dark` and `light` themes (passing the same `variables`/`range` you queried).
7. **Undo safely if needed.** Use `list_dashboard_revisions` → `get_dashboard_revision` → `restore_dashboard_revision` with the current ETag. Report `driftedSavedQueries` if any referenced saved query changed since that revision.

```json
{"tool":"list_application_dashboards","arguments":{"namespace":"prod","name":"checkout"}}
{"tool":"get_dashboard","arguments":{"id":"service-overview"}}
{"tool":"get_insights_schema","arguments":{"kind":"plugin"}}
{"tool":"patch_dashboard","arguments":{"id":"service-overview","etag":"\"v3\"","message":"Add p95 target line, breach shading, and widen latency chart","widget_edits":[{"op":"update","id":"latency-p95","patch":{"layout":{"w":8,"h":4},"options":{"referenceLines":[{"value":250,"label":"SLO 250ms"}],"thresholds":[{"value":0,"status":"ok"},{"value":250,"status":"warning","label":"SLO"},{"value":500,"status":"critical","label":"Breach"}]}}}]}}
{"tool":"validate_dashboard","arguments":{"id":"service-overview","execute":true}}
```

## Workflow B — Build a new dashboard (starter, scratch, or as-code)

1. **Discover providers and real telemetry.** Call `list_insights_providers` to map each `providerRef` (`<namespace>/<name>`) to its opaque `id` (`providerId`) and supported `capabilities`. Check health with `list_observability_providers` and verify real metric/label/series names (`list_metric_names`, `list_metric_series`, `get_metric_metadata`) before writing queries.
2. **Reuse a starter or saved queries.** Call `list_starters` and `get_starter` when a first-party starter (`service-overview`, `slo-burn-rate`, `tracing-alert-correlation`, `namespace-capacity`, `paprika-control-plane`) fits, and check `list_saved_queries` (with `q`) before authoring new queries. Create reusable queries with `create_saved_query` first.
3. **Choose rich charts by question and `dataKind` (demoset parity).** Pair `metrics` + `traces` + `records` providers from `list_insights_providers` to build showcase-density dashboards. Consult [Rich chart & showcase recipes](references/rich-chart-recipes.md), [Chart families](references/chart-families.md), and `get_insights_schema(kind="plugin")` (which returns live JSON examples for 12 rich plugin shapes):
   - Metric trends/distributions: `timeseries`, `stacked-timeseries`, `small-multiples`, `directional-traffic`, `streamgraph`, `distribution-heatmap`.
   - KPIs/objectives/capacity: `stat` (`h: 2`, `showSparkline: true`, `sparklinePlacement: "side"`), `threshold-gauge`, `slo-summary` (no `queryRef` or `options.thresholds`).
   - Records/tables/analytics: `record-table` (with `cellStyles`, `rank`, `timeSelection`), `record-list`, `records-bar`, `records-line`, `record-treemap`, `record-matrix`, `histogram`, `box-plot`, `scatter-quadrant`, `pipeline-topology`, `lock-tree`, `connection-map`, `geo-heatmap`, `incident-calendar`.
   - Traces: built-in `traces` with `traceView: "waterfall"` (or `"list"`), `traceColorMode`, and `traceIconMode` / `traceIcons`.
   - Kubernetes capacity: `kubernetes-placement`, `kubernetes-resource-bars`, `kubernetes-throttle-matrix`, `kubernetes-resource-trend`.
4. **Declare shared filters properly.** Put shared filters in dashboard `variables` with a `defaultValue` (an unset variable errors) and prefer `source` (`labelValues` or `savedQuery`) over hardcoded lists. Reference as unquoted `{{var}}` in PromQL or via `queryRef.bindings` / PostgreSQL parameter arrays.
5. **Validate before saving.** Call `validate_dashboard` with `document` and `execute: true` to confirm zero schema/lint errors and real data.
6. **Persist.** Use `create_dashboard` for interactive authoring, or use YAML `rows` shorthand with `convert_dashboard` → `plan_dashboards` → `apply_dashboards` when managing dashboards as code (use `release_dashboard` to remove the managed read-only lock if moving back to UI editing).

```json
{"tool":"list_starters","arguments":{}}
{"tool":"get_starter","arguments":{"id":"service-overview"}}
{"tool":"list_insights_providers","arguments":{}}
{"tool":"list_saved_queries","arguments":{"q":"latency"}}
```

## Workflow C — Query all signals in one place

Call `query_dashboard` with `id` plus optional `range` (`15m`, `30m`, `1h`, `6h`, `24h`, `7d`, `30d`) or `start`/`end`, `variables`, `widget_ids`, and `history_points` (e.g., `16`–`24` for sparklines).

- Read `structuredContent` as the authoritative data contract (`attention`, `widgets`, `variableDefinitions`, `warnings`, `omitted`, `dashboard.uiUrl`).
- Present the grouped Markdown All-Signals Board (sorted `CRITICAL → WARNING → FAILED → STALE → OK`, with sparklines, min..max, comparison deltas, SLO budget, and compact record/trace previews) and always include `dashboard.uiUrl` so the user can open the exact filtered view in Paprika.
- In MCP Apps–capable hosts, `query_dashboard` also renders the live interactive `ui://paprika/dashboard` board where users can switch ranges and variables inline.
- If `omitted` is non-empty (130 KiB cap), re-run with `widget_ids` focused on the widgets that need detail.

```json
{"tool":"query_dashboard","arguments":{"id":"service-overview","range":"6h","variables":{"service":"checkout"},"history_points":20}}
```

## Workflow D — Render snapshots & visual QA finding-to-patch map

`render_dashboard` and `render_chart` are always available via the built-in pure-Go native engine (no Playwright needed; fast 2x PNG or vector `format: "svg"`, returning `source: "native"` and `visualStatus: "not_run"`). When a Playwright browser sidecar is deployed, `engine: "auto"` (or `"browser"`) also runs DOM visual QA and supports `checks_only`, `focus_widget`, and `inspect: true`. Run with the same `range`/`variables` you queried and remediate any browser QA findings with exact-ETag `patch_dashboard` calls, then re-render:

| Finding / visual defect | Concrete `patch_dashboard` fix |
| --- | --- |
| `visual.widget-error` (error) | Inspect the widget's query/provider via `validate_dashboard(execute:true)` and `query_dashboard`; fix `providerId`, query syntax, or variable defaults. |
| `visual.page-overflow` (error) | Ensure every widget's `layout.x + layout.w <= 12`, shorten unbroken titles/units, or widen cramped widgets. |
| `visual.clipped-text` (error on KPI/unit; warning on text) | Increase `layout.w` (stats at least `w: 3`–`4`), shorten `unit` or title, or drop `showStatBar` / verbose descriptions. |
| `visual.internal-scroll` (warning) | Increase `layout.h` (e.g., `record-table` `compact` fits 5 rows at `h: 4`, 8 at `h: 5`, 10 at `h: 6`), reduce `pageSize`, or trim excess legend series (keep ≤4 when bottom-aligned). |
| `visual.empty-plot` (warning) | Check `display`, `lineWidth`, `min`/`max` clipping, or confirm data isn't all null/NaN via `query_dashboard`. |
| Dead/empty band inside a tile (visual review) | Reduce `layout.h` to match content height (`h: 2` for stats with `sparklinePlacement: "side"`, `h: 2`–`3` for small `status-grid`, `h: 3` for 3-row `threshold-gauge`), and align sibling heights in each row. |
| Overlapping/crowded tooltip or legend | Narrow legend to top series, move right legend only onto `w >= 7` tiles, or inspect a single tile with `render_dashboard` `focus_widget`. |

```json
{"tool":"render_dashboard","arguments":{"id":"service-overview","width":1512,"theme":"dark","chrome":"canvas","scale":2,"range":"6h","variables":{"service":"checkout"}}}
{"tool":"render_chart","arguments":{"id":"service-overview","widget_id":"latency","width":960,"theme":"dark","scale":2,"engine":"native","format":"svg","range":"6h","variables":{"service":"checkout"}}}
{"tool":"render_dashboard","arguments":{"id":"service-overview","width":390,"theme":"light","checks_only":true,"range":"6h"}}
```
