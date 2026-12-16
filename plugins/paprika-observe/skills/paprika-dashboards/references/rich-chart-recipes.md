# Rich Chart & Showcase Dashboard Recipes (Demoset Parity via MCP)

Every showcase dashboard in the Paprika Insights demoset uses the exact same v1 document schema enforced by `validate_dashboard`, `create_dashboard`, `patch_dashboard`, `query_dashboard`, and `render_dashboard`. Follow this blueprint and copy-paste recipes to author dense, visually refined, multi-signal dashboards over Observe MCP.

## 1. Showcase Dashboard Composition Blueprint

High-density operational dashboards read top-to-bottom from **signal → distribution → topology/traces → ranked causes**:

1. **Row 1 (`h: 2`) — Headline KPI Strip (3–4 tiles, total `w: 12`)**
   - `stat` cards with `"showSparkline": true`, `"sparklinePlacement": "side"`, `"statTone": "subtle-fill"` (for warning/critical-capable metrics), optional `"compare": { "window": "previous" | "1d" | "7d", "good": "up" | "down" }`, and ascending `thresholds` starting with a floor `"ok"` band.
   - Never put `showStatBar: true` on `h: 2` stats (bars belong on bounded `h >= 3` gauges or `threshold-gauge`).
2. **Row 2 (`h: 4`) — Primary Distribution / Trend + Objective (`w: 8` + `w: 4`)**
   - `distribution-heatmap` (with `config.traces` wired for brush-to-Tempo!) or hero `timeseries` with `annotationSource` (deploy markers + shaded incident bands) and `referenceLines` alongside `slo-summary` (multi-window burn card).
3. **Row 3 (`h: 5`) — Service Topology & Distributed Trace Waterfall (`w: 6` + `w: 6`)**
   - `pipeline-topology` (with magic tooltip columns `latency_ms`, `error_pct`, `trend`) beside `traces` (`traceView: "waterfall"`, `traceColorMode: "service"`, `traceIconMode: "icons"`, `traceIcons`).
4. **Row 4 (`h: 4`) — Correlated Event-Annotated Trend & Health Lanes (`w: 7` + `w: 5`)**
   - `timeseries` (quantiles by `seriesColors` role + `legendStats: true` + `annotationSource`) beside `status-history` (`segmented: true`, `showTimeAxis: true`).
5. **Row 5 (`h: 5`) — Ranked Evidence & Contention / Outliers (`w: 7` + `w: 5` or `w: 6` + `w: 6`)**
   - `record-table` (`rank`, `status-badge`, inline `bar`, `sparkline` + `thresholdColumn`, `timeSelection`) beside `lock-tree`, `scatter-quadrant`, `record-treemap`, or editorial `record-list`.

Always discover **metrics**, **traces**, and **records** providers first with `list_insights_providers` — pairing metrics + traces + records is what unlocks all 36 chart types.

---

## 2. Schema-Verified Rich Widget Recipes

Replace `prom-id`, `tempo-id`, and `records-id` with opaque IDs from `list_insights_providers`.

### A. Distribution Heatmap with Tempo Trace Brush (`distribution-heatmap`)

```json
{
  "id": "trace-latency-heatmap",
  "title": "Latency distribution (drag slow tail to inspect traces)",
  "type": "plugin",
  "pluginId": "distribution-heatmap",
  "dataKind": "metrics",
  "providerId": "prom-id",
  "query": "sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}}}[5m]))",
  "unit": "s",
  "config": {
    "bucketLabel": "le",
    "bucketUnit": "s",
    "densityUnit": "obs/s",
    "colorScale": "logarithmic",
    "maxBuckets": 24,
    "maxColumns": 60,
    "traces": {
      "providerId": "tempo-id",
      "filter": "resource.service.name = \"checkout-api\""
    }
  },
  "options": { "decimals": 2, "showLegend": true, "showTooltip": true },
  "layout": { "x": 0, "y": 2, "w": 8, "h": 4 }
}
```

### B. Distributed Trace Waterfall with Service Icons (`traces`)

```json
{
  "id": "trace-waterfall",
  "title": "Distributed trace waterfall",
  "type": "traces",
  "providerId": "tempo-id",
  "query": "{ resource.service.name = {{service}} }",
  "unit": "ms",
  "options": {
    "traceView": "waterfall",
    "traceColorMode": "service",
    "traceIconMode": "icons",
    "traceIcons": [
      { "match": "postgres*", "kind": "icon", "value": "database", "label": "PostgreSQL" },
      { "match": "redis*", "kind": "icon", "value": "cache", "label": "Redis" },
      { "match": "edge-gateway", "kind": "icon", "value": "globe", "label": "Edge" },
      { "match": "auth-*", "kind": "icon", "value": "shield", "label": "Auth" }
    ]
  },
  "layout": { "x": 6, "y": 6, "w": 6, "h": 5 }
}
```

### C. Service Call Topology with Rich Hover Tooltips (`pipeline-topology`)

Include optional columns `latency_ms` (or `p95_ms`/`duration_ms`), `error_pct` (or `error_rate`), and `trend` (JSON array of numbers or `{timestamp,value}`) in the records query to unlock live KPI strips and mini sparklines inside node/edge tooltips:

```json
{
  "id": "service-call-topology",
  "title": "Live service trace call graph",
  "type": "plugin",
  "pluginId": "pipeline-topology",
  "dataKind": "records",
  "providerId": "records-id",
  "query": "{\"sql\":\"SELECT source, target, value, status, latency_ms, error_pct, trend FROM reporting.service_topology\"}",
  "unit": "req/s",
  "config": {
    "source": "source",
    "target": "target",
    "value": "value",
    "status": "status",
    "maxNodes": 24,
    "maxEdges": 64
  },
  "options": { "pipelineStyle": "flow", "decimals": 1, "showTooltip": true },
  "layout": { "x": 0, "y": 6, "w": 6, "h": 5 }
}
```

### D. Event-Annotated Time Series (`annotationSource` + `referenceLines` + `seriesColors`)

Create the records saved query first (`create_saved_query`) returning `timestamp`, optional `end_timestamp` (shaded interval band when non-null), `label`, and `severity` (`info`|`warning`|`critical`):

```json
{
  "id": "span-latency-overlay",
  "title": "Latency quantiles with deploy & incident overlay",
  "type": "timeseries",
  "providerId": "prom-id",
  "query": "label_replace(histogram_quantile(0.50, sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}}}[5m]))), \"quantile\", \"p50\", \"\", \"\") or label_replace(histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}}}[5m]))), \"quantile\", \"p95\", \"\", \"\") or label_replace(histogram_quantile(0.99, sum by (le) (rate(http_request_duration_seconds_bucket{service=~{{service}}}[5m]))), \"quantile\", \"p99\", \"\", \"\")",
  "unit": "s",
  "annotationSource": {
    "queryRef": { "id": "local-timeline-annotations" },
    "timestampColumn": "timestamp",
    "endColumn": "end_timestamp",
    "labelColumn": "label",
    "severityColumn": "severity"
  },
  "options": {
    "min": 0,
    "decimals": 3,
    "curve": "monotone",
    "lineWidth": 2,
    "legendStats": true,
    "referenceLines": [
      { "value": 0.25, "label": "p99 target" },
      { "value": 0.5, "label": "Breach" }
    ],
    "thresholds": [
      { "value": 0, "status": "ok" },
      { "value": 0.25, "status": "warning", "label": "Slow" },
      { "value": 0.5, "status": "critical", "label": "Breach" }
    ],
    "seriesColors": [
      { "label": "quantile", "value": "p50", "role": "p50" },
      { "label": "quantile", "value": "p95", "role": "p95" },
      { "label": "quantile", "value": "p99", "role": "p99" }
    ]
  },
  "layout": { "x": 0, "y": 11, "w": 7, "h": 4 }
}
```

> **Color lint rule (`color.near-status`):** Never set amber/red/green hex colors on `referenceLines` or `seriesColors` — omit `color` on `referenceLines` and use semantic `thresholds` (`status: "ok" | "warning" | "critical"`) for status shading, and `role` (`traffic`, `success`, `client-error`, `server-error`, `p50`, `p95`, `p99`) for series styling.

### E. Ranked Operations Table with Inline Bars, Sparklines & Time Focus (`record-table`)

```json
{
  "id": "failing-span-operations",
  "title": "Top failing trace operations",
  "type": "plugin",
  "pluginId": "record-table",
  "dataKind": "records",
  "providerId": "records-id",
  "query": "{\"sql\":\"SELECT operation, service, status, error_pct, p95_ms, trend, observed_at, duration_ms FROM reporting.span_operations\"}",
  "unit": "",
  "config": {
    "columns": ["operation", "service", "status", "error_pct", "p95_ms", "trend"],
    "density": "compact",
    "pageSize": 8,
    "showSearch": true,
    "showRowNumbers": true,
    "rank": { "status": "status", "value": "p95_ms", "order": "descending", "limit": 10, "rail": true },
    "timeSelection": { "start": "observed_at", "duration": "duration_ms", "durationUnit": "milliseconds", "paddingSeconds": 120 },
    "cellStyles": [
      {
        "column": "status",
        "display": "status-badge",
        "mappings": [
          { "value": "Critical", "status": "critical" },
          { "value": "Degraded", "status": "warning" },
          { "value": "Healthy", "status": "ok" }
        ]
      },
      {
        "column": "p95_ms",
        "display": "bar",
        "min": 0,
        "max": 750,
        "unit": "ms",
        "barColorMode": "value",
        "thresholds": [
          { "value": 0, "status": "ok" },
          { "value": 150, "status": "warning" },
          { "value": 300, "status": "critical" }
        ]
      },
      { "column": "trend", "display": "sparkline", "thresholdColumn": "p95_ms", "unit": "ms" }
    ]
  },
  "options": { "recordSparklineStyle": "area" },
  "layout": { "x": 0, "y": 15, "w": 7, "h": 5 }
}
```

### F. Blocking Contention Hierarchy (`lock-tree`) & Outlier Triage (`scatter-quadrant`)

```json
{
  "id": "postgres-lock-tree",
  "title": "Postgres connection pool & lock contention",
  "type": "plugin",
  "pluginId": "lock-tree",
  "dataKind": "records",
  "providerId": "records-id",
  "query": "{\"sql\":\"SELECT id, parent, label, mode, value, detail, table, status FROM reporting.lock_contention\"}",
  "unit": "ms",
  "config": { "id": "id", "parent": "parent", "label": "label", "mode": "mode", "value": "value", "detail": "detail", "table": "table", "status": "status", "valueLabel": "wait" },
  "layout": { "x": 7, "y": 15, "w": 5, "h": 5 }
}
```

```json
{
  "id": "service-outlier-quadrant",
  "title": "Latency vs error rate outliers",
  "type": "plugin",
  "pluginId": "scatter-quadrant",
  "dataKind": "records",
  "providerId": "records-id",
  "query": "{\"sql\":\"SELECT service, p99_ms, error_pct, rps, project FROM reporting.latency_outliers\"}",
  "unit": "",
  "config": {
    "label": "service", "x": "p99_ms", "y": "error_pct", "size": "rps", "group": "project",
    "xLabel": "p99 latency (ms)", "yLabel": "5xx error rate (%)", "sizeLabel": "req/s",
    "xSplit": 200, "ySplit": 2,
    "quadrantLabels": ["Fast + Failing", "Critical Outliers", "Healthy", "Slow + Stable"]
  },
  "layout": { "x": 0, "y": 20, "w": 6, "h": 4 }
}
```

### G. Service Health Lanes (`status-history`), Segmented Gauges (`threshold-gauge`), & Stacked Traffic (`stacked-timeseries`)

```json
{
  "id": "service-health-lanes",
  "title": "Service health lanes",
  "type": "plugin",
  "pluginId": "status-history",
  "dataKind": "metrics",
  "providerId": "prom-id",
  "query": "paprika_service_health_status",
  "unit": "",
  "config": { "labelField": "service", "maxSeries": 12, "maxPoints": 48, "segmented": true, "showTimeAxis": true },
  "options": {
    "thresholds": [
      { "value": 0, "status": "critical", "label": "Alerting" },
      { "value": 0.5, "status": "warning", "label": "Degraded" },
      { "value": 1, "status": "ok", "label": "Healthy" }
    ]
  },
  "layout": { "x": 7, "y": 11, "w": 5, "h": 4 }
}
```

```json
{
  "id": "traffic-by-status",
  "title": "Traffic by status class",
  "type": "plugin",
  "pluginId": "stacked-timeseries",
  "dataKind": "metrics",
  "providerId": "prom-id",
  "query": "sum by (status) (label_replace(rate(http_requests_total{service=~{{service}}}[5m]), \"status\", \"${1}xx\", \"code\", \"([0-9])..\"))",
  "unit": "req/s",
  "config": { "display": "area", "maxSeries": 6, "maxPoints": 120, "legendDisplay": "table", "legendPosition": "bottom" },
  "options": {
    "min": 0,
    "decimals": 1,
    "seriesColors": [
      { "label": "status", "value": "2xx", "role": "success" },
      { "label": "status", "value": "4xx", "role": "client-error" },
      { "label": "status", "value": "5xx", "role": "server-error" }
    ]
  },
  "layout": { "x": 0, "y": 15, "w": 6, "h": 4 }
}
```

### H. Geographic Maps, Treemaps, Histograms, Box Plots & Incident Calendars

- **`connection-map`**: `config: { latitude, longitude, label, value, status, display: "markers"|"density", showLocations: true }`; style with `options: { mapStyle, mapRegion, mapShowCountryBorders: true, mapShowStateBorders: true, mapZoomEnabled: true }`.
- **`geo-heatmap`**: `config: { mode: "map"|"grid", latitude, longitude, value, aggregation: "sum"|"mean"|"count", radius: 18 }`.
- **`record-treemap`**: `config: { label, value, group, colorField, colorMin, colorMax }`; `options: { treemapSizeBy }`.
- **`record-matrix`**: `config: { x, y, value, min, max }`; `options: { colorRamp }`.
- **`histogram`**: `config: { bucket, count, lower, upper, baseline, slaThreshold, slaLabel, showQuantiles: true, showBaseline: true }`.
- **`box-plot`**: `config: { category, min, q1, median, q3, max, mean, outliers, status, slaThreshold, slaLabel }`.
- **`incident-calendar`**: `config: { date, value, label, status, aggregation: "count"|"sum"|"max", colorMode: "thresholds"|"intensity", months: 3 }`.
- **`record-list`**: `config: { title, subtitle, body, metric, status, url, emoji, icon }`; `options: { recordCardStyle: "editorial"|"grid"|"compact"|"featured" }`.

---

## 3. High-Impact Styling Options Quick Reference

| Option | Values | Applies to |
| --- | --- | --- |
| `statTone` | `"surface"` \| `"subtle-fill"` \| `"accent"` | `stat` |
| `statLabelPosition` | `"top-left"` \| `"top-right"` | `stat` |
| `sparklinePlacement` | `"side"` \| `"background"` | `stat` (`"side"` preferred on `h: 2`) |
| `compare` | `{ "window": "previous"\|"1d"\|"7d", "good"?: "up"\|"down" }` | `stat` |
| `curve` | `"linear"` \| `"step"` \| `"monotone"` | `timeseries` |
| `legendStats` | `boolean` (shows Last/Min/Avg/Max in legend) | `timeseries` |
| `tableDisplay` | `"plain"` \| `"gauge"` \| `"gradient-gauge"` \| `"lcd-gauge"` \| `"color-bg"` | `table` (metrics) |
| `pipelineStyle` | `"editorial"` \| `"flow"` \| `"compact"` | `pipeline-topology` |
| `recordCardStyle` | `"editorial"` \| `"grid"` \| `"compact"` \| `"featured"` | `record-list` |
| `recordSparklineStyle` | `"line"` \| `"area"` \| `"smooth-area"` | `record-table` |
| `traceView` / `traceColorMode` / `traceIconMode` | `"list"\|"waterfall"`, `"service"\|"status"\|"duration"`, `"auto"\|"icons"\|"favicons"\|"emoji"\|"none"` | `traces` |
| `selectionBindings` | Cross-filter dashboard variable from clicked mark/row (never read the same variable on the selecting widget!) | Selectable charts/tables |
| `covers` | `{ "applications": [{ "namespace", "name" }], "variables": { "<var>": "name"\|"namespace" }, "summaryWidget": "<id>" }` | Dashboard root |
