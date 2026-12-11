import assert from "node:assert/strict"
import { test } from "vitest"
import { exampleDashboard } from "../example"
import { dashboardSchema, widgetSchema, type Widget } from "../schema"
import {
  applyStyleLook,
  applyWidgetStylePatch,
  availableTooltipPresets,
  buildStaticReferenceLines,
  buildThresholdsForScheme,
  buildTooltipViewPreset,
  describeWidgetStyle,
  inferTooltipPresetId,
  randomizeWidgetStyle,
  randomizeWidgetTooltip,
  STYLE_LOOKS,
  THRESHOLD_COLOR_SCHEMES,
} from "./style-randomizer"
import { supportsTooltipView } from "../schema"

const sampleWidgets: readonly Widget[] = [
  {
    id: "ts-1",
    title: "Traffic",
    type: "timeseries",
    providerId: "example-prometheus",
    query: "sum by (service) (rate(http_requests_total[5m]))",
    unit: "req/s",
    layout: { x: 0, y: 0, w: 8, h: 4 },
  },
  {
    id: "bar-1",
    title: "Requests by service",
    type: "bar",
    providerId: "example-prometheus",
    query: "sum by (service) (rate(http_requests_total[5m]))",
    unit: "req/s",
    layout: { x: 8, y: 0, w: 4, h: 4 },
  },
  {
    id: "stat-1",
    title: "Success rate",
    type: "stat",
    providerId: "example-prometheus",
    query: "up",
    unit: "%",
    color: "#1b7f4c",
    layout: { x: 0, y: 0, w: 3, h: 2 },
  },
  {
    id: "heatmap-1",
    title: "Service health",
    type: "heatmap",
    providerId: "example-prometheus",
    query: "up",
    unit: "",
    layout: { x: 0, y: 4, w: 6, h: 4 },
  },
  {
    id: "table-1",
    title: "P95 latency",
    type: "table",
    providerId: "example-prometheus",
    query: "up",
    unit: "ms",
    layout: { x: 6, y: 4, w: 6, h: 4 },
  },
  {
    id: "traces-1",
    title: "Recent traces",
    type: "traces",
    providerId: "example-tempo",
    query: "{ duration > 100ms }",
    unit: "ms",
    layout: { x: 0, y: 8, w: 12, h: 4 },
  },
  {
    id: "pie-1",
    title: "Region share",
    type: "plugin",
    pluginId: "pie",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "req/s",
    config: { donut: true },
    layout: { x: 0, y: 0, w: 4, h: 4 },
  },
  {
    id: "dir-1",
    title: "Network traffic",
    type: "plugin",
    pluginId: "directional-traffic",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "Mbps",
    config: { directionLabel: "direction", outboundValue: "out" },
    layout: { x: 0, y: 0, w: 6, h: 4 },
  },
  {
    id: "gauge-1",
    title: "POP load",
    type: "plugin",
    pluginId: "threshold-gauge",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "%",
    config: { display: "linear", showThresholds: true },
    layout: { x: 0, y: 0, w: 4, h: 4 },
  },
  {
    id: "slo-1",
    title: "Storefront SLO",
    type: "plugin",
    pluginId: "slo-summary",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "http_requests_total",
    unit: "%",
    config: {
      objective: 99.9,
      period: "28d",
      total: "http_requests_total",
      bad: "http_requests_errors_total",
    },
    layout: { x: 0, y: 0, w: 6, h: 4 },
  },
  {
    id: "dist-1",
    title: "Latency distribution",
    type: "plugin",
    pluginId: "distribution-heatmap",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "http_request_duration_seconds_bucket",
    unit: "ms",
    config: { bucketLabel: "le", colorScale: "linear" },
    layout: { x: 0, y: 0, w: 6, h: 4 },
  },
  {
    id: "sg-1",
    title: "Monitors",
    type: "plugin",
    pluginId: "status-grid",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "",
    config: { maxSeries: 128 },
    layout: { x: 0, y: 0, w: 6, h: 4 },
  },
  {
    id: "map-1",
    title: "Connection map",
    type: "plugin",
    pluginId: "connection-map",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "req/s",
    config: { latitude: "latitude", longitude: "longitude", label: "label", value: "value", display: "density" },
    layout: { x: 0, y: 0, w: 6, h: 5 },
  },
  {
    id: "hex-1",
    title: "Hex heatmap",
    type: "plugin",
    pluginId: "geo-heatmap",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "req/s",
    config: { mode: "map", latitude: "latitude", longitude: "longitude", label: "label", value: "requests", aggregation: "sum", radius: 12 },
    layout: { x: 0, y: 0, w: 6, h: 5 },
  },
  {
    id: "pipe-1",
    title: "Request path",
    type: "plugin",
    pluginId: "pipeline-topology",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "req/s",
    config: { source: "source", target: "target", value: "value", status: "status" },
    layout: { x: 0, y: 0, w: 7, h: 5 },
  },
  {
    id: "scatter-1",
    title: "Table bloat vs size",
    type: "plugin",
    pluginId: "scatter-quadrant",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "%",
    config: { label: "table_name", x: "size_gb", y: "bloat_pct", size: "dead_tuples", color: "cache_hit_pct", xScale: "linear", yScale: "linear" },
    layout: { x: 0, y: 0, w: 6, h: 5 },
  },
  {
    id: "hist-1",
    title: "Query latency histogram",
    type: "plugin",
    pluginId: "histogram",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "calls",
    config: { bucket: "bucket", count: "count", lower: "lower", upper: "upper", baseline: "baseline", slaThreshold: 100, showQuantiles: true, showBaseline: true },
    layout: { x: 0, y: 0, w: 6, h: 5 },
  },
  {
    id: "box-1",
    title: "Latency quartiles by table",
    type: "plugin",
    pluginId: "box-plot",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "ms",
    config: { category: "table_name", min: "min", q1: "q1", median: "median", q3: "q3", max: "max", mean: "mean" },
    layout: { x: 0, y: 0, w: 6, h: 5 },
  },
  {
    id: "lock-1",
    title: "Blocking lock tree",
    type: "plugin",
    pluginId: "lock-tree",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "s",
    config: { id: "pid", parent: "blocked_by", label: "label", mode: "lock_mode", value: "wait_sec", table: "table_name", status: "status" },
    layout: { x: 0, y: 0, w: 8, h: 5 },
  },
  {
    id: "stream-1",
    title: "Wait event streamgraph",
    type: "plugin",
    pluginId: "streamgraph",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "sum by (wait_event) (pg_stat_activity_count)",
    unit: "sessions",
    config: { offset: "silhouette", maxSeries: 8 },
    layout: { x: 0, y: 0, w: 8, h: 5 },
  },
  {
    id: "stacked-1",
    title: "Requests by status class",
    type: "plugin",
    pluginId: "stacked-timeseries",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "sum by (status) (rate(http_requests_total[5m]))",
    unit: "req/s",
    config: {},
    layout: { x: 0, y: 0, w: 6, h: 4 },
  },
  {
    id: "multiples-1",
    title: "Latency by region",
    type: "plugin",
    pluginId: "small-multiples",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "ms",
    config: { columns: 3 },
    layout: { x: 0, y: 0, w: 8, h: 5 },
  },
  {
    id: "history-1",
    title: "Service status history",
    type: "plugin",
    pluginId: "status-history",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "",
    config: { segmented: false, showTimeAxis: true },
    layout: { x: 0, y: 0, w: 8, h: 4 },
  },
  {
    id: "upcal-1",
    title: "Uptime calendar",
    type: "plugin",
    pluginId: "uptime-calendar",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "",
    config: { maxDays: 90, maxSeries: 1 },
    layout: { x: 0, y: 0, w: 6, h: 4 },
  },
  {
    id: "upline-1",
    title: "Uptime timeline",
    type: "plugin",
    pluginId: "uptime-timeline",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "",
    config: { maxDays: 90, maxSeries: 4 },
    layout: { x: 0, y: 0, w: 6, h: 4 },
  },
  {
    id: "inc-1",
    title: "Incident calendar",
    type: "plugin",
    pluginId: "incident-calendar",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "incidents",
    config: { date: "date", value: "count" },
    layout: { x: 0, y: 0, w: 8, h: 4 },
  },
  {
    id: "rbar-1",
    title: "Deploys by week",
    type: "plugin",
    pluginId: "records-bar",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "deploys",
    config: { x: "week", y: ["deploys"] },
    layout: { x: 0, y: 0, w: 6, h: 4 },
  },
  {
    id: "rline-1",
    title: "Revenue trend",
    type: "plugin",
    pluginId: "records-line",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "USD",
    config: { x: "date", y: ["revenue"] },
    layout: { x: 0, y: 0, w: 6, h: 4 },
  },
  {
    id: "rtab-1",
    title: "Top queries",
    type: "plugin",
    pluginId: "record-table",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "",
    config: { pageSize: 10 },
    layout: { x: 0, y: 0, w: 8, h: 5 },
  },
  {
    id: "rlist-1",
    title: "Recent incidents",
    type: "plugin",
    pluginId: "record-list",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "",
    config: { title: "title" },
    layout: { x: 0, y: 0, w: 6, h: 6 },
  },
  {
    id: "rtree-1",
    title: "Storage treemap",
    type: "plugin",
    pluginId: "record-treemap",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "GB",
    config: { label: "name", value: "size" },
    layout: { x: 0, y: 0, w: 6, h: 5 },
  },
  {
    id: "rmat-1",
    title: "Correlation matrix",
    type: "plugin",
    pluginId: "record-matrix",
    dataKind: "records",
    providerId: "example-records",
    query: "{}",
    unit: "",
    config: { x: "x", y: "y", value: "value" },
    layout: { x: 0, y: 0, w: 6, h: 5 },
  },
  {
    id: "k8s-place-1",
    title: "Cluster placement",
    type: "plugin",
    pluginId: "kubernetes-placement",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "cores",
    config: { resource: "cpu", groupBy: "zone", colorBy: "namespace" },
    layout: { x: 0, y: 0, w: 8, h: 6 },
  },
  {
    id: "k8s-bars-1",
    title: "Pod resource comparison",
    type: "plugin",
    pluginId: "kubernetes-resource-bars",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "cores",
    config: { groupLabel: "pod" },
    layout: { x: 0, y: 0, w: 6, h: 5 },
  },
  {
    id: "k8s-throttle-1",
    title: "CPU throttling matrix",
    type: "plugin",
    pluginId: "kubernetes-throttle-matrix",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "%",
    config: { groupLabel: "pod" },
    layout: { x: 0, y: 0, w: 8, h: 5 },
  },
  {
    id: "k8s-trend-1",
    title: "Namespace resource trend",
    type: "plugin",
    pluginId: "kubernetes-resource-trend",
    dataKind: "metrics",
    providerId: "example-prometheus",
    query: "up",
    unit: "cores",
    config: { fill: true, showRequested: true, showNetwork: true },
    layout: { x: 0, y: 0, w: 8, h: 5 },
  },
]

test("exampleDashboard passes strict dashboardSchema validation", () => {
  const parsed = dashboardSchema.safeParse(exampleDashboard)
  assert.equal(parsed.success, true, parsed.success ? "" : JSON.stringify(parsed.error.issues))
})

test("randomizeWidgetStyle is deterministic per seed and changes style across rolls", () => {
  const base = sampleWidgets[0]
  const first = randomizeWidgetStyle(base, 42)
  const repeat = randomizeWidgetStyle(base, 42)
  assert.deepEqual(first, repeat)

  const second = randomizeWidgetStyle(first, 1001)
  assert.notEqual(first.options?.palette, second.options?.palette)
})

test("randomizeWidgetStyle produces schema-valid widgets across all 36 chart & plugin types", () => {
  assert.equal(sampleWidgets.length, 36)
  for (const widget of sampleWidgets) {
    let current = widget
    for (let seed = 1; seed <= 8; seed++) {
      current = randomizeWidgetStyle(current, seed * 7919)
      const parsed = widgetSchema.safeParse(current)
      assert.equal(
        parsed.success,
        true,
        `Widget ${widget.type}${widget.pluginId ? `:${widget.pluginId}` : ""} failed schema validation on seed ${seed}: ${parsed.success ? "" : JSON.stringify(parsed.error.issues)}`,
      )
    }
  }
})

test("scatter-quadrant and newer Visx charts cycle rich visual styles and sub-chart tooltips", () => {
  const scatter = sampleWidgets.find((w) => w.id === "scatter-1")!
  const seenColorModes = new Set<string>()
  const seenTooltips = new Set<string>()
  let cur = scatter
  for (let i = 1; i <= 12; i++) {
    cur = randomizeWidgetStyle(cur, i * 104729)
    assert.equal(widgetSchema.safeParse(cur).success, true)
    const mode = cur.options?.colorRamp ? "ramp" : cur.options?.seriesColorMode === "index" ? "palette" : "thresholds"
    seenColorModes.add(mode)
    if (cur.options?.tooltipView) seenTooltips.add(inferTooltipPresetId(cur.options.tooltipView))
  }
  assert.ok(seenColorModes.size >= 2, `Expected scatter-quadrant to explore multiple color modes, got ${[...seenColorModes]}`)
  assert.ok(seenTooltips.size >= 3, `Expected scatter-quadrant to explore multiple tooltip sub-charts, got ${[...seenTooltips]}`)

  const hist = randomizeWidgetStyle(sampleWidgets.find((w) => w.id === "hist-1")!, 1337)
  assert.ok(hist.options?.barRadius !== undefined)
  assert.ok(hist.options?.tooltipView)

  const box = randomizeWidgetStyle(sampleWidgets.find((w) => w.id === "box-1")!, 2027)
  assert.ok(box.options?.fillOpacity !== undefined)
  assert.ok(box.options?.tooltipView)

  const lock = randomizeWidgetStyle(sampleWidgets.find((w) => w.id === "lock-1")!, 3037)
  assert.ok(lock.options?.pipelineStyle)
  assert.ok(lock.options?.curve)
  assert.ok(lock.options?.tooltipView)

  const stream = randomizeWidgetStyle(sampleWidgets.find((w) => w.id === "stream-1")!, 4049)
  assert.ok((stream.config as Record<string, unknown>)?.offset)
  assert.ok(stream.options?.fillOpacity !== undefined)
  assert.ok(stream.options?.tooltipView)
  assert.ok(describeWidgetStyle(stream).some((part) => part.startsWith("Tooltip:")))
})

test("randomizeWidgetTooltip and buildTooltipViewPreset generate schema-valid sub-chart tooltips for every capable chart", () => {
  for (const widget of sampleWidgets) {
    const presets = availableTooltipPresets(widget)
    if (!supportsTooltipView(widget.type, widget.pluginId)) {
      assert.equal(presets.length, 0)
      continue
    }
    assert.ok(presets.length >= 4, `Expected tooltip presets for ${widget.id}`)
    for (const preset of presets) {
      const view = buildTooltipViewPreset(widget, preset.id, { palette: "ocean", height: 120, seed: 7 })
      const patched = applyWidgetStylePatch(widget, { tooltipView: view })
      const parsed = widgetSchema.safeParse(patched)
      assert.equal(
        parsed.success,
        true,
        `Tooltip preset ${preset.id} on ${widget.id} failed schema validation: ${parsed.success ? "" : JSON.stringify(parsed.error.issues)}`,
      )
      if (preset.id !== "none") {
        assert.ok(patched.options?.tooltipView)
      } else {
        assert.equal(patched.options?.tooltipView, undefined)
      }
    }
    const r1 = randomizeWidgetTooltip(widget, 101)
    const r2 = randomizeWidgetTooltip(r1, 202)
    assert.equal(widgetSchema.safeParse(r1).success, true)
    assert.equal(widgetSchema.safeParse(r2).success, true)
    assert.ok(r1.options?.tooltipView)
    assert.ok(r2.options?.tooltipView)
    assert.notEqual(inferTooltipPresetId(r1.options?.tooltipView), inferTooltipPresetId(r2.options?.tooltipView))
  }
})

test("scenario-aware randomizer produces scenario-specific options for maps, hexmap, pipeline, traces, SLOs, and status grids", () => {
  const mapStyled = randomizeWidgetStyle(sampleWidgets.find((w) => w.id === "map-1")!, 101)
  assert.ok(mapStyled.options?.mapStyle)

  const hexStyled = randomizeWidgetStyle(sampleWidgets.find((w) => w.id === "hex-1")!, 202)
  assert.ok(hexStyled.options?.colorRamp)
  assert.ok(hexStyled.options?.mapStyle)

  const pipeStyled = randomizeWidgetStyle(sampleWidgets.find((w) => w.id === "pipe-1")!, 303)
  assert.ok(pipeStyled.options?.pipelineStyle)

  const traceStyled = randomizeWidgetStyle(sampleWidgets.find((w) => w.id === "traces-1")!, 404)
  assert.ok(traceStyled.options?.traceView)
  assert.ok(traceStyled.options?.traceColorMode)

  const sloStyled = randomizeWidgetStyle(sampleWidgets.find((w) => w.id === "slo-1")!, 505)
  assert.ok(sloStyled.options?.sloColors?.ok)

  const sgStyled = randomizeWidgetStyle(sampleWidgets.find((w) => w.id === "sg-1")!, 606)
  assert.ok(sgStyled.options?.cellSize)
  assert.notEqual(sgStyled.options?.maxFields, undefined)
  assert.ok((sgStyled.options?.thresholds?.length ?? 0) >= 2)
})

test("directional traffic static reference lines include both positive and negative bounds", () => {
  const dirWidget = sampleWidgets.find((w) => w.id === "dir-1")!
  const lines = buildStaticReferenceLines(dirWidget, THRESHOLD_COLOR_SCHEMES[1])
  assert.ok(lines.some((line) => line.value > 0))
  assert.ok(lines.some((line) => line.value < 0))
})

test("buildThresholdsForScheme produces strictly increasing thresholds with hex colors", () => {
  for (const widget of sampleWidgets) {
    const thresholds = buildThresholdsForScheme(widget, THRESHOLD_COLOR_SCHEMES[2])
    assert.ok(thresholds.length >= 2)
    for (let i = 1; i < thresholds.length; i++) {
      assert.ok(thresholds[i].value > thresholds[i - 1].value)
    }
    assert.ok(thresholds.every((t) => /^#[0-9a-f]{6}$/i.test(t.color ?? "")))
  }
})

test("all curated STYLE_LOOKS produce schema-valid widgets and concise summaries", () => {
  for (const look of STYLE_LOOKS) {
    for (const widget of sampleWidgets) {
      const styled = applyStyleLook(widget, look)
      const parsed = widgetSchema.safeParse(styled)
      assert.equal(
        parsed.success,
        true,
        `Look ${look.id} on ${widget.type}${widget.pluginId ? `:${widget.pluginId}` : ""} failed schema validation: ${parsed.success ? "" : JSON.stringify(parsed.error.issues)}`,
      )
    }
  }

  const editorialTs = applyStyleLook(sampleWidgets[0], STYLE_LOOKS[0])
  const summary = describeWidgetStyle(editorialTs)
  assert.ok(summary.some((item) => item.includes("Paprika")))
  assert.ok(summary.some((item) => item.includes("Area")))
  assert.ok(summary.some((item) => item.includes("Legend stats")))
})

test("applyWidgetStylePatch merges selectively without dropping existing options", () => {
  const base: Widget = {
    ...sampleWidgets[0],
    options: { decimals: 2, yAxisLabel: "Throughput" },
  }
  const patched = applyWidgetStylePatch(base, {
    palette: "ocean",
    gridStyle: "dotted",
    showPoints: true,
  })
  assert.equal(patched.options?.decimals, 2)
  assert.equal(patched.options?.yAxisLabel, "Throughput")
  assert.equal(patched.options?.palette, "ocean")
  assert.equal(patched.options?.gridStyle, "dotted")
  assert.equal(patched.options?.showPoints, true)
  assert.equal(widgetSchema.safeParse(patched).success, true)
})
