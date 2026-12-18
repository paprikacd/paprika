# Patching, Styling, and Dashboards-as-Code Recipes

## 1. Atomic `patch_dashboard` patterns

`patch_dashboard` uses JSON Merge Patch rules:
- **Nested objects merge** (`options: {"lineWidth": 2}` keeps other `options` keys).
- **`null` removes an optional field** (`options: {"referenceLines": null}` removes reference lines).
- **Arrays replace as a whole** (`variables`, `thresholds`, `seriesColors`, `referenceLines`, `cellStyles`, `covers`). Always read `get_dashboard` first and send the full updated array.
- **Identity fields are immutable** (`id`, `schemaVersion`, and widget `id`). Never put `widgets` inside `patch`; use `widget_edits`.

### Update, add, and remove widgets in one atomic save

```json
{
  "id": "service-overview",
  "etag": "\"v7\"",
  "message": "Promote p95 latency, add error budget SLO card, drop legacy pie",
  "patch": {
    "timeRange": "6h"
  },
  "widget_edits": [
    {
      "op": "update",
      "id": "latency-p95",
      "patch": {
        "layout": { "x": 0, "y": 2, "w": 8, "h": 4 },
        "options": {
          "display": "line",
          "curve": "monotone",
          "referenceLines": [{ "value": 250, "label": "p95 target" }],
          "thresholds": [
            { "value": 0, "status": "ok" },
            { "value": 250, "status": "warning", "label": "Target" },
            { "value": 500, "status": "critical", "label": "Breach" }
          ]
        }
      }
    },
    {
      "op": "add",
      "widget": {
        "id": "checkout-slo",
        "title": "Checkout 30d SLO",
        "type": "plugin",
        "pluginId": "slo-summary",
        "dataKind": "metrics",
        "providerId": "prom-prod",
        "query": "sum(rate(http_requests_total{service=\"checkout\"}[5m]))",
        "unit": "%",
        "layout": { "x": 8, "y": 2, "w": 4, "h": 4 },
        "config": {
          "objective": 99.9,
          "period": "30d",
          "total": "http_requests_total{service=\"checkout\"}",
          "bad": "http_requests_total{service=\"checkout\",code=~\"5..\"}",
          "burnAlerts": "multiwindow"
        }
      }
    },
    {
      "op": "remove",
      "id": "legacy-region-pie"
    }
  ]
}
```

### Handling ETag conflicts

If `patch_dashboard` fails with a conflict/precondition error:
1. Call `get_dashboard(id)` to fetch the latest document and new `etag`.
2. Diff what changed since your previous read (e.g., a human moved a tile or edited a title in the console).
3. Reapply only your intended `widget_edits` / `patch` with the new `etag`. Never silently overwrite another edit.

## 2. Styling, thresholds & inspection recipes

### Thresholds (always include a floor `ok` band)

Thresholds must be sorted strictly ascending by `value`. Include a floor `ok` band so normal values report `ok` rather than unbanded:

```json
"thresholds": [
  { "value": 0, "status": "ok", "label": "Healthy" },
  { "value": 1, "status": "warning", "label": "Elevated" },
  { "value": 5, "status": "critical", "label": "Breaching" }
]
```

### Stat cards (compact `h: 2`, side sparkline + comparison)

```json
"options": {
  "showSparkline": true,
  "sparklinePlacement": "side",
  "showStatBar": false,
  "statTone": "subtle-fill",
  "compare": { "window": "1d", "good": "down" },
  "decimals": 2
}
```
`compare.window` accepts `"previous"`, `"1d"`, or `"7d"`; optional `compare.good` is `"up"` or `"down"`. Omit `statIcon` arrows when `compare` is set (the delta chip already encodes direction).

### `record-table` with `cellStyles` and `rank`

```json
"config": {
  "columns": ["route", "status", "error_pct", "p95_ms", "trend"],
  "density": "compact",
  "pageSize": 8,
  "showSearch": true,
  "showRowNumbers": true,
  "rank": {
    "status": "status",
    "value": "p95_ms",
    "order": "descending",
    "limit": 10,
    "rail": true
  },
  "cellStyles": [
    {
      "column": "status",
      "display": "status-badge",
      "mappings": [
        { "value": "critical", "status": "critical" },
        { "value": "degraded", "status": "warning" },
        { "value": "healthy", "status": "ok" }
      ]
    },
    {
      "column": "p95_ms",
      "display": "bar",
      "min": 0,
      "max": 1000,
      "unit": "ms",
      "barColorMode": "value"
    },
    {
      "column": "trend",
      "display": "sparkline",
      "thresholdColumn": "p95_ms",
      "unit": "ms"
    }
  ]
}
```

### Traces waterfall with provider icons (`traceIcons`)

```json
"options": {
  "traceView": "waterfall",
  "traceColorMode": "service",
  "traceIconMode": "icons",
  "traceIcons": [
    { "match": "postgres*", "kind": "icon", "value": "database", "label": "PostgreSQL" },
    { "match": "redis*", "kind": "icon", "value": "cache", "label": "Redis" },
    { "match": "edge-gateway", "kind": "icon", "value": "globe", "label": "Edge" }
  ]
}
```

### Click-to-filter (`selectionBindings`) and cross-dashboard `drilldowns`

- `selectionBindings`: bind a clicked label or column on a selectable chart/table to a declared dashboard variable so clicking a bar/row filters the rest of the dashboard without editing the saved document.
- `drilldowns`: link a widget to another dashboard ID carrying selected labels and the active time range.
- `covers`: attach a dashboard to Kubernetes applications so `list_application_dashboards` and the Paprika console surface it directly on the application page:

```json
"covers": {
  "applications": [
    { "namespace": "prod", "name": "checkout-api" }
  ],
  "variables": { "service": "name", "namespace": "namespace" },
  "summaryWidget": "service-error-ratio"
}
```

## 3. Dashboards as Code (YAML `rows` + MCP tools)

Instead of hand-calculating `x`/`y` grid coordinates, author dashboards in concise YAML with `rows` (`height`, `span`, or nested `stack`) and preview/apply via MCP:

```yaml
id: checkout-overview
title: Checkout overview
timeRange: 6h
refreshInterval: 30
variables:
  - name: service
    label: Service
    defaultValue: checkout
    source:
      type: labelValues
      providerId: prom-prod
      label: service
rows:
  - height: 2
    widgets:
      - id: req-rate
        title: Request rate
        type: stat
        dataKind: metrics
        providerId: prom-prod
        unit: req/s
        query: sum(rate(http_requests_total{service={{service}}}[5m]))
        options:
          showSparkline: true
          sparklinePlacement: side
      - id: err-rate
        title: Error ratio
        type: stat
        dataKind: metrics
        providerId: prom-prod
        unit: "%"
        query: 100 * sum(rate(http_requests_total{service={{service}},status=~"5.."}[5m])) / clamp_min(sum(rate(http_requests_total{service={{service}}}[5m])), 1e-9)
        options:
          showSparkline: true
          sparklinePlacement: side
  - height: 4
    widgets:
      - id: latency
        title: Latency p95
        type: timeseries
        dataKind: metrics
        providerId: prom-prod
        unit: ms
        span: 12
        query: 1000 * histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service={{service}}}[5m])))
```

MCP as-code workflow:
1. `convert_dashboard` — translate between YAML (`rows` shorthand) and canonical JSON.
2. `plan_dashboards` — dry-run diff against stored dashboards; returns exact ETags and planned creates/updates/deletes.
3. `apply_dashboards` — commit the planned batch with returned ETags (optional `source` marks dashboards managed/read-only in the console; `prune: true` removes only dashboards managed by that source).
4. `release_dashboard` — clear the managed lock when handing a dashboard back to console editing.
