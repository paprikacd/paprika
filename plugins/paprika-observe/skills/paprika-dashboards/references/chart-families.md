# Paprika Insights Chart Families (All 36 Types)

Paprika Insights ships **6 built-in widget types** (`type: "timeseries" | "bar" | "stat" | "table" | "traces" | "heatmap"`) and **30 registered widget plugins** (`type: "plugin"`, `pluginId: "<id>"`, `dataKind: "metrics" | "records"`, validated `config`). Always call `get_insights_schema(kind="plugin")` on the live server to confirm exact bounds and optional fields.

## Over time (`metrics` & `records`)

| Chart | Persisted shape | `dataKind` | Best for | Key `config` / `options` | Starter size |
| --- | --- | --- | --- | --- | --- |
| Time series | `type: "timeseries"` | `metrics` | Trends, latency quantiles, SLO burn lines | `options.display` (`line`\|`area`), `curve`, `referenceLines`, `baseline`, `showEvents`, `legendStats` | `w6 h4` or `w12 h4` |
| Stacked time series | `pluginId: "stacked-timeseries"` | `metrics` | Additive parts of a whole over time (status codes, tx mix) | `display` (`area`\|`bar`), `legendDisplay` (`compact`\|`table`), `legendPosition`, `maxSeries` (1..12) | `w6 h4`–`h5` |
| Small multiples | `pluginId: "small-multiples"` | `metrics` | Same signal across many entities on one shared scale | `columns` (1..6), `maxSeries` (1..12), `maxPoints` (8..240) | `w12 h4`–`h5` |
| Directional traffic | `pluginId: "directional-traffic"` | `metrics` | Mirrored inbound (above zero) vs outbound (below zero) flows | `directionLabel`, `outboundValue`, `symmetricAxis`, `legendDisplay`, `legendPosition` | `w6 h4`–`h5` |
| Streamgraph | `pluginId: "streamgraph"` | `metrics` | Relative workload mix surging/shifting over time | `offset` (`silhouette`\|`wiggle`\|`expand`), `maxSeries` (2..16), `labelField` | `w6 h4`–`h5` |
| Records line | `pluginId: "records-line"` | `records` | Line series from SQL or app API rows | `x` (req), `y` (1..8 numeric cols, req), `group`, `rightAxis`, `annotations` | `w6 h4`–`h5` |

## Single values & objectives (`metrics`)

| Chart | Persisted shape | `dataKind` | Best for | Key `config` / `options` | Starter size |
| --- | --- | --- | --- | --- | --- |
| Stat | `type: "stat"` | `metrics` | Headline KPI with sparkline, prior-window delta, threshold band | `options.showSparkline: true`, `sparklinePlacement: "side"`, `compare`, `statTone`, `statIcon`, `thresholds` | `w3`–`w6 h2` |
| Threshold gauge | `pluginId: "threshold-gauge"` | `metrics` | Bounded reading vs capacity (single or bank of gauges) | `display` (`linear`\|`segmented`\|`radial`), `orientation`, `seriesMode` (`first`\|`all`), `showStatus`, `segments` (8..60), `options.min`/`max`/`thresholds` | `w4`–`w6 h3` |
| SLO summary | `pluginId: "slo-summary"` | `metrics` | Availability, error budget left, multi-window burn rates | `objective` (50..99.9999), `period` (`1d`\|`7d`\|`28d`\|`30d`), `total`, one of `bad`/`good`, `burnAlerts`, `groupBy`, `maxRows` | `w4`–`w6 h3`–`h4` |

> **`slo-summary` rule:** Do **not** set `queryRef`, `query`, or `options.thresholds`; the widget compiles its own PromQL from `total` + `bad`/`good`. When using `groupBy`, include a label matcher on `total` to avoid `slo.group-unbounded`.

## Comparison & ranking (`metrics` & `records`)

| Chart | Persisted shape | `dataKind` | Best for | Key `config` / `options` | Starter size |
| --- | --- | --- | --- | --- | --- |
| Bar | `type: "bar"` | `metrics` | Ranking a handful of series at latest sample | `options.barRadius`, `barGap`, `stacked`, `thresholds`, `palette` | `w6 h4` |
| Pie / Donut | `pluginId: "pie"` | `metrics` | Part-of-whole share (≤5–6 slices) | `donut` (bool), `options.pieCallout`, `pieHoverRaise` | `w4 h4` |
| Records bar | `pluginId: "records-bar"` | `records` | Grouped or categorical bars from query rows | `x` (req), `y` (1..8 cols, req), `group`, `rightAxis`, `annotations` | `w6 h4` |
| Record treemap | `pluginId: "record-treemap"` | `records` | Nested proportional areas (disk bloat, bundle size, holdings) | `label` (req), `value` (req), `group`, `colorField`, `colorMin`/`colorMax`, `options.treemapSizeBy` | `w6 h4`–`h5` |
| Record matrix | `pluginId: "record-matrix"` | `records` | Pairwise 2D table (correlation, service×region matrix) | `x` (req), `y` (req), `value` (req), `min`, `max`, `options.colorRamp` | `w6 h4`–`h5` |
| Scatter quadrant | `pluginId: "scatter-quadrant"` | `records` | Two-dimensional outlier triage sized by a 3rd metric | `label`, `x`, `y` (req); `size`, `color`, `group`, `xScale`/`yScale` (`linear`\|`log`), `xSplit`/`ySplit`, `quadrantLabels` (4 strings) | `w6 h4`–`h5` |

## Distribution (`metrics` & `records`)

| Chart | Persisted shape | `dataKind` | Best for | Key `config` / `options` | Starter size |
| --- | --- | --- | --- | --- | --- |
| Distribution heatmap | `pluginId: "distribution-heatmap"` | `metrics` | Latency/size distribution over time from cumulative `le` buckets | `bucketLabel` (`le`), `bucketUnit`, `densityUnit`, `colorScale` (`linear`\|`logarithmic`), `group`, `aggregation`, `traces` (brush → Tempo) | `w6`–`w12 h4`–`h5` |
| Histogram | `pluginId: "histogram"` | `records` | Binned frequency with p50/p95/p99 markers, baseline & SLA line | `bucket` (req), `count` (req), `lower`, `upper`, `baseline`, `group`, `slaThreshold`, `slaLabel`, `showQuantiles`, `showBaseline` | `w6 h4` |
| Box plot | `pluginId: "box-plot"` | `records` | Five-number spread, IQR, skew, and outliers across categories | `category`, `min`, `q1`, `median`, `q3`, `max` (req); `mean`, `outliers`, `status`, `count`, `slaThreshold`, `slaLabel` | `w6 h4` |

## Status & history (`metrics` & `records`)

| Chart | Persisted shape | `dataKind` | Best for | Key `config` / `options` | Starter size |
| --- | --- | --- | --- | --- | --- |
| Status heatmap | `type: "heatmap"` | `metrics` | Latest-sample coloured cells per series (not a time histogram) | `options.thresholds`, `cellSize`, `showLabels`, `showValues` | `w6 h3`–`h4` |
| Status grid | `pluginId: "status-grid"` | `metrics` | Dense 12 px cell grid for up to 2,048 monitors | `maxSeries` (1..2048, default 512), `options.thresholds` | `w12 h2`–`h3` |
| Status history | `pluginId: "status-history"` | `metrics` | State lanes over time per entity | `labelField`, `maxSeries` (1..24), `maxPoints` (8..120), `segmented`, `showTimeAxis` | `w6`–`w12 h3`–`h4` |
| Uptime calendar | `pluginId: "uptime-calendar"` | `metrics` | Daily UTC status calendar for one monitor | `maxDays` (7..366), `maxSeries` (1..24) | `w6 h3`–`h4` |
| Uptime timeline | `pluginId: "uptime-timeline"` | `metrics` | Multi-monitor daily UTC timeline rows | `maxDays` (7..366), `maxSeries` (1..24) | `w12 h3`–`h4` |
| Incident calendar | `pluginId: "incident-calendar"` | `records` | Daily UTC count/sum/max event calendar | `date`, `endDate`, `value`, `label`, `status`, `aggregation` (`count`\|`sum`\|`max`), `colorMode` (`intensity`\|`thresholds`), `months` (1..6) | `w6 h4` |

## Tables, records & traces (`metrics`, `records`, `traces`)

| Chart | Persisted shape | `dataKind` | Best for | Key `config` / `options` | Starter size |
| --- | --- | --- | --- | --- | --- |
| Metric table | `type: "table"` | `metrics` | Series table with latest, min, max over the window | `options.tableDisplay` (`plain`\|`gauge`\|`gradient-gauge`\|`lcd-gauge`\|`color-bg`), `thresholds` | `w6 h4`–`h5` |
| Record table | `pluginId: "record-table"` | `records` | Filterable, rankable rows with inline bars, badges & sparklines | `columns`, `density` (`compact`\|`comfortable`), `pageSize` (5..100), `showSearch`, `showRowNumbers`, `rank`, `cellStyles`, `timeSelection` | `w6`–`w12 h4`–`h6` |
| Record list | `pluginId: "record-list"` | `records` | Editorial/compact cards for advisories, rollouts, incidents | `title` (req), `subtitle`, `body`, `metric`, `status`, `url`, `icon`, `emoji`, `image`; `options.recordCardStyle`, `recordCardMedia` | `w4`–`w6 h4`–`h5` |
| Traces | `type: "traces"` | `traces` | Recent traces as list or inline span waterfall with service icons | `options.traceView` (`list`\|`waterfall`), `traceColorMode` (`service`\|`status`\|`duration`), `traceIconMode` (`auto`\|`icons`\|`favicons`\|`emoji`\|`none`), `traceIcons`, `traceFaviconTemplate` | `w6`–`w12 h5` |

## Maps, topology & dependency flows (`records`)

| Chart | Persisted shape | `dataKind` | Best for | Key `config` / `options` | Starter size |
| --- | --- | --- | --- | --- | --- |
| Connection map | `pluginId: "connection-map"` | `records` | Named geographic markers or density dots | `latitude`, `longitude`, `label`, `value`, `status`, `display` (`markers`\|`density`), `showLocations`, `maxPoints` (1..500); `options.mapStyle`, `mapRegion` | `w6`–`w12 h5` |
| Geo heatmap | `pluginId: "geo-heatmap"` | `records` | Hex-binned geographic concentration | `mode` (`map`\|`grid`), `latitude`, `longitude`, `value`, `aggregation` (`count`\|`sum`\|`mean`), `radius` (8..36), `gridColumns`, `options.tooltipView` | `w6`–`w12 h5` |
| Pipeline topology | `pluginId: "pipeline-topology"` | `records` | Service-to-service or stage-to-stage directed flow graph | `source`, `target`, `value`, `status`, `maxNodes` (2..64), `maxEdges` (1..200); `options.pipelineStyle` (`editorial`\|`flow`\|`compact`) | `w6`–`w12 h4`–`h5` |
| Lock tree | `pluginId: "lock-tree"` | `records` | Root blocker → cascading wait hierarchy (cycle-safe) | `id`, `parent`, `label` (req); `mode`, `value`, `detail`, `table`, `status`, `valueLabel` | `w6`–`w12 h4`–`h5` |

> **`pipeline-topology` magic tooltip columns:** Including optional record columns named `latency_ms` / `p95_ms` / `duration_ms`, `error_pct` / `error_rate` / `err_pct`, or `trend` / `sparkline` (JSON array of numbers or `{timestamp?,value}`) automatically enriches node/edge tooltips with KPI strips and mini sparklines.

## Kubernetes capacity (`metrics`)

All four Kubernetes plugins require a `signal` label identifying each metric role (`cpu-allocatable`, `memory-allocatable`, `cpu-request`, `memory-request`, `node-ready`, `cpu-usage`, `cpu-limit`, `memory-usage`, `memory-limit`, `throttled`, `periods`, `network-rx`, `network-tx`).

| Chart | Persisted shape | Best for | Key `config` | Starter size |
| --- | --- | --- | --- | --- |
| Kubernetes placement | `pluginId: "kubernetes-placement"` | Nested CPU/memory packing across zones, nodes, namespaces, deployments | `resource` (`cpu`\|`memory`), `groupBy` (`zone`\|`node`\|`namespace`\|`deployment`), `colorBy` (`namespace`\|`node`\|`pod`\|`pressure`), `pressure` (0.5..1), `showPods`, `maxNodes` | `w6`–`w12 h5` |
| Kubernetes resource bars | `pluginId: "kubernetes-resource-bars"` | Usage vs request vs limit bars across services/pods/nodes | `groupLabel`, `labelTheme`, `maxGroups` (1..16), `showLimits`, `showValues` | `w6`–`w12 h4`–`h5` |
| Kubernetes throttle matrix | `pluginId: "kubernetes-throttle-matrix"` | Container CPU throttling heatmap over time | `groupLabel`, `rows` (6..24), `ceiling` (1..100) | `w6`–`w12 h4` |
| Kubernetes resource trend | `pluginId: "kubernetes-resource-trend"` | One workload's usage over time vs request/limit lines | `showRequested`, `showNetwork`, `fill` | `w6 h4` |
