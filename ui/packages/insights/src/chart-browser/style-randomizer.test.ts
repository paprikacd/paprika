import assert from "node:assert/strict"
import { test } from "vitest"
import { exampleDashboard } from "../example"
import { dashboardSchema, widgetSchema, type Widget } from "../schema"
import {
  applyStyleLook,
  applyWidgetStylePatch,
  buildStaticReferenceLines,
  buildThresholdsForScheme,
  describeWidgetStyle,
  randomizeWidgetStyle,
  STYLE_LOOKS,
  THRESHOLD_COLOR_SCHEMES,
} from "./style-randomizer"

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

test("randomizeWidgetStyle produces schema-valid widgets across all 15 chart & plugin types", () => {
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
