import assert from "node:assert/strict"
import { test } from "vitest"
import {
  barGaugeFraction,
  basicBarColors,
  buildGradientBarBackground,
  interpolateGradientColor,
  lcdSegmentColor,
} from "../bar-gauge-math"
import { interpolateQuery, resolveDashboardVariables } from "../drilldown"
import { MAP_REGIONS, projectToRegion, regionViewport } from "../map-regions"
import { buildGeoHeatmap, geoHeatmapConfig } from "../plugins/geo-heatmap-data"
import {
  repositoryExamples,
  repositoryWorkspaceQuery,
} from "../repository-workspace"
import { resolveSavedQueryReference } from "../saved-queries"
import { dashboardSchema, widgetSchema, type QueryRequest, type Widget } from "../schema"
import { exampleDashboard } from "../example"
import { MockInsightsEngine } from "../mock/mock-engine"
import { thresholdForValue } from "../chart-kit/threshold"
import { CHART_TYPE_NOTES, type ChartSpecimen } from "./chart-types"
import { randomizeWidgetStyle, THRESHOLD_COLOR_SCHEMES } from "./style-randomizer"
import type { RepositoryExample } from "../repository-examples"

function findSpecimen(examples: readonly RepositoryExample[], specimen: ChartSpecimen) {
  for (const example of examples) {
    const dashboard = example.sample.dashboards.find((item) => item.id === specimen.dashboard)
    const widget = dashboard?.widgets.find((item) => item.id === specimen.widget)
    if (dashboard && widget) return { example, dashboard, widget }
  }
  return undefined
}

function parseRangeSeconds(range = "6h"): number {
  const match = /^(\d+)([mhdw])$/.exec(range.trim())
  if (!match) return 6 * 3600
  const n = Number(match[1])
  const unit = match[2]
  if (unit === "m") return n * 60
  if (unit === "h") return n * 3600
  if (unit === "d") return n * 86_400
  return n * 7 * 86_400
}

const FIXED_END = Math.floor(Date.UTC(2026, 6, 15, 12, 0, 0) / 1000)

function resolveSpecimenRequest(widget: Widget, dashboard: NonNullable<ReturnType<typeof findSpecimen>>["dashboard"], example: NonNullable<ReturnType<typeof findSpecimen>>["example"]): QueryRequest {
  const values = resolveDashboardVariables(dashboard)
  const end = FIXED_END
  const durationSec = parseRangeSeconds(dashboard.timeRange ?? "6h")
  const start = end - durationSec
  const step = Math.max(15, Math.floor(durationSec / 60))
  const kind = widget.type === "traces" ? "traces" : widget.type === "plugin" && widget.dataKind ? widget.dataKind : "metrics"
  const base: QueryRequest = {
    providerId: widget.providerId,
    kind,
    query: widget.query,
    queryRef: widget.queryRef,
    start,
    end,
    step,
  }
  if (base.queryRef) {
    const resolved = resolveSavedQueryReference(base.queryRef, example.sample.savedQueries ?? [], values, kind)
    return { ...base, ...resolved }
  }
  // SLO summary computes its own query from config.total / config.bad
  if (widget.type === "plugin" && widget.pluginId === "slo-summary" && !base.query) {
    const cfg = (widget.config ?? {}) as Record<string, unknown>
    return { ...base, query: String(cfg.total ?? "paprika_example_storefront_requests_total") }
  }
  return { ...base, query: interpolateQuery(base.query, values) }
}

test("all 31 chart types resolve specimens, stay schema-valid across randomization, and return non-empty sample data", async () => {
  const chartIds = Object.keys(CHART_TYPE_NOTES)
  assert.ok(chartIds.length >= 31, `Expected at least 31 chart types, found ${chartIds.length}`)

  for (const chartId of chartIds) {
    const note = CHART_TYPE_NOTES[chartId]
    assert.ok(note.specimens.length > 0, `Chart type ${chartId} must have at least one specimen`)

    for (const specimen of note.specimens) {
      const found = findSpecimen(repositoryExamples, specimen)
      assert.ok(found, `Specimen ${specimen.dashboard}/${specimen.widget} for ${chartId} not found`)

      const parsedBase = widgetSchema.safeParse(found.widget)
      assert.equal(
        parsedBase.success,
        true,
        `Base specimen ${chartId} (${specimen.widget}) failed schema validation: ${parsedBase.success ? "" : JSON.stringify(parsedBase.error.issues)}`,
      )

      // Randomize 3 times and assert every roll passes widgetSchema
      let current = found.widget
      for (let seed = 1; seed <= 3; seed++) {
        current = randomizeWidgetStyle(current, seed * 104729 + chartId.length * 31)
        const parsedStyled = widgetSchema.safeParse(current)
        assert.equal(
          parsedStyled.success,
          true,
          `Randomized ${chartId} (seed ${seed}) failed schema validation: ${parsedStyled.success ? "" : JSON.stringify(parsedStyled.error.issues)}`,
        )
      }

      // Execute the real sample query and assert non-empty payload
      const request = resolveSpecimenRequest(found.widget, found.dashboard, found.example)
      const controller = new AbortController()
      const result = await repositoryWorkspaceQuery(request, controller.signal)
      const hasData =
        (result.series?.length ?? 0) > 0 ||
        (result.records?.rows.length ?? 0) > 0 ||
        (result.traces?.length ?? 0) > 0
      assert.equal(
        hasData,
        true,
        `Chart type "${chartId}" specimen "${specimen.dashboard}/${specimen.widget}" returned EMPTY data for query "${request.query}"`,
      )
    }
  }
})

test("bar-gauge-math supports positive, negative-to-positive, gradient, and LCD gauge calculations", () => {
  assert.equal(barGaugeFraction(50, 0, 100), 0.5)
  assert.equal(barGaugeFraction(-756, -800, 300), (-756 - -800) / 1100)
  assert.equal(barGaugeFraction(500, 0, 100), 1)
  assert.equal(barGaugeFraction(-10, 0, 100), 0)
  assert.equal(barGaugeFraction(10, 10, 10), 0)

  const basic = basicBarColors("#238651")
  assert.equal(basic.edge, "#238651")
  assert.ok(basic.fill.includes("#238651"))

  const defaultBg = buildGradientBarBackground()
  assert.ok(defaultBg.startsWith("linear-gradient(90deg,"))

  const scheme = THRESHOLD_COLOR_SCHEMES[1]
  const thresholds = [
    { value: 0, status: "ok" as const, color: scheme.ok },
    { value: 50, status: "warning" as const, color: scheme.warning },
    { value: 90, status: "critical" as const, color: scheme.critical },
  ]
  assert.equal(interpolateGradientColor(0, thresholds).toLowerCase(), scheme.ok.toLowerCase())
  assert.equal(interpolateGradientColor(1, thresholds).toLowerCase(), scheme.critical.toLowerCase())
  assert.match(interpolateGradientColor(0.5, thresholds), /^#[0-9a-f]{6}$/i)

  const lowSeg = lcdSegmentColor(0, 18, 0, 100, thresholds, "#2867b9", thresholdForValue)
  const highSeg = lcdSegmentColor(17, 18, 0, 100, thresholds, "#2867b9", thresholdForValue)
  assert.equal(lowSeg.toLowerCase(), scheme.ok.toLowerCase())
  assert.equal(highSeg.toLowerCase(), scheme.critical.toLowerCase())
})

test("map-regions accurately frames global, continent, and country viewports and projections", () => {
  const globalVp = regionViewport("global")
  assert.equal(globalVp.viewBox, "0 0 720 360")
  assert.equal(globalVp.aspect, 2)

  for (const id of Object.keys(MAP_REGIONS) as Array<keyof typeof MAP_REGIONS>) {
    const vp = regionViewport(id)
    assert.ok(vp.width > 0 && vp.height > 0 && vp.aspect > 0, `Invalid viewport for ${id}`)
  }

  // London (51.5N, -0.1W) is inside UK & Europe, outside Australia
  assert.equal(projectToRegion(51.5, -0.1, "uk").inside, true)
  assert.equal(projectToRegion(51.5, -0.1, "europe").inside, true)
  assert.equal(projectToRegion(51.5, -0.1, "au").inside, false)

  // Sydney (-33.8S, 151.2E) is inside Australia & Oceania, outside Europe
  assert.equal(projectToRegion(-33.8, 151.2, "au").inside, true)
  assert.equal(projectToRegion(-33.8, 151.2, "oceania").inside, true)
  assert.equal(projectToRegion(-33.8, 151.2, "europe").inside, false)

  // Tokyo (35.7N, 139.7E) is inside Japan & Asia-Pacific
  assert.equal(projectToRegion(35.7, 139.7, "jp").inside, true)
  assert.equal(projectToRegion(35.7, 139.7, "asia-pacific").inside, true)

  // New York (40.7N, -74.0W) is inside US & North America
  assert.equal(projectToRegion(40.7, -74.0, "us").inside, true)
  assert.equal(projectToRegion(40.7, -74.0, "north-america").inside, true)
})

test("geo-heatmap regional zoom filters out-of-region origins and preserves plane aspect ratio", async () => {
  const found = findSpecimen(repositoryExamples, { dashboard: "example-paprika-storefront-edge", widget: "edge-origins" })
  assert.ok(found)
  const req = resolveSpecimenRequest(found.widget, found.dashboard, found.example)
  const res = await repositoryWorkspaceQuery(req, new AbortController().signal)
  assert.ok(res.records && res.records.rows.length > 0)

  const parsedCfg = geoHeatmapConfig.parse(found.widget.config ?? {})
  const globalHex = buildGeoHeatmap(res.records, parsedCfg, "global")
  const europeHex = buildGeoHeatmap(res.records, parsedCfg, "europe")

  assert.ok(globalHex.cells.length > 0, "Global hexmap should produce non-empty cells")
  assert.equal(globalHex.outsideRegion, 0)
  assert.ok(europeHex.cells.length > 0, "Europe hexmap should produce non-empty cells")
  assert.ok(europeHex.outsideRegion > 0, "Europe hexmap should filter non-European origins")
  assert.notEqual(Math.round(europeHex.planeHeight), Math.round(globalHex.planeHeight))
})

test("uptime sample data contains visible healthy, degraded, and outage windows, and record cards have rich rows", async () => {
  const uptimeSpec = findSpecimen(repositoryExamples, {
    dashboard: "example-paprika-storefront-reliability",
    widget: "reliability-calendar",
  })
  assert.ok(uptimeSpec)
  const uptimeReq = resolveSpecimenRequest(uptimeSpec.widget, uptimeSpec.dashboard, uptimeSpec.example)
  const uptimeRes = await repositoryWorkspaceQuery(
    { ...uptimeReq, start: FIXED_END - 30 * 86_400, end: FIXED_END, step: 3600 },
    new AbortController().signal,
  )
  assert.ok(uptimeRes.series && uptimeRes.series.length > 0)
  const values = uptimeRes.series
    .flatMap((s) => s.points.map((p) => p.value))
    .filter((v): v is number => typeof v === "number" && Number.isFinite(v))
  assert.ok(values.some((v) => v >= 0.99), "Uptime series should include healthy samples")
  assert.ok(values.some((v) => v < 0.7 && v >= 0.2), "Uptime series should include degraded samples")
  assert.ok(values.some((v) => v < 0.2), "Uptime series should include outage samples")

  const cardsSpec = findSpecimen(repositoryExamples, {
    dashboard: "example-uptime-overview",
    widget: "needs-attention",
  })
  assert.ok(cardsSpec)
  const cardsReq = resolveSpecimenRequest(cardsSpec.widget, cardsSpec.dashboard, cardsSpec.example)
  const cardsRes = await repositoryWorkspaceQuery(cardsReq, new AbortController().signal)
  assert.ok(cardsRes.records && cardsRes.records.rows.length >= 4, "Record cards fixture should have at least 4 rich cards")
})

test("all 30 seeded dashboards pass schema validation, have zero overlaps, and resolve non-empty data for every widget", async () => {
  const allDashboards = [
    exampleDashboard,
    ...repositoryExamples.flatMap((entry) => entry.sample.dashboards),
  ]
  assert.ok(allDashboards.length >= 30, `Expected at least 30 seeded dashboards, found ${allDashboards.length}`)

  const engine = new MockInsightsEngine({ initialConfig: { latencyMs: 0 }, storage: null })
  const client = engine.client

  const savedByDash = new Map<string, typeof repositoryExamples[number]["sample"]["savedQueries"]>()
  for (const entry of repositoryExamples) {
    for (const d of entry.sample.dashboards) savedByDash.set(d.id, entry.sample.savedQueries ?? [])
  }

  for (const dash of allDashboards) {
    const parsed = dashboardSchema.safeParse(dash)
    assert.equal(
      parsed.success,
      true,
      `Dashboard "${dash.id}" failed schema validation: ${parsed.success ? "" : JSON.stringify(parsed.error.issues)}`,
    )

    // Verify zero layout overlaps
    for (let i = 0; i < dash.widgets.length; i++) {
      for (let j = i + 1; j < dash.widgets.length; j++) {
        const a = dash.widgets[i].layout
        const b = dash.widgets[j].layout
        const overlaps = a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h
        assert.equal(
          overlaps,
          false,
          `Dashboard "${dash.id}" has overlapping widgets: "${dash.widgets[i].id}" and "${dash.widgets[j].id}"`,
        )
      }
    }

    // Verify every widget resolves non-empty data through MockInsightsEngine
    const values = resolveDashboardVariables(dash)
    const durationSec = parseRangeSeconds(dash.timeRange ?? "6h")
    const start = FIXED_END - durationSec
    const step = Math.max(15, Math.floor(durationSec / 60))
    const savedQueries = savedByDash.get(dash.id) ?? []

    for (const widget of dash.widgets) {
      const kind =
        widget.type === "traces"
          ? "traces"
          : widget.type === "plugin" && widget.dataKind
            ? widget.dataKind
            : "metrics"
      let request: QueryRequest = {
        providerId: widget.providerId,
        kind,
        query: interpolateQuery(widget.query, values),
        queryRef: widget.queryRef,
        start,
        end: FIXED_END,
        step,
      }
      if (widget.queryRef && savedQueries.length > 0) {
        const resolved = resolveSavedQueryReference(widget.queryRef, savedQueries, values, kind)
        request = { ...request, ...resolved }
      }
      const res = await client.query(request, new AbortController().signal)
      const hasData =
        (res.series?.length ?? 0) > 0 ||
        (res.records?.rows.length ?? 0) > 0 ||
        (res.traces?.length ?? 0) > 0
      assert.equal(
        hasData,
        true,
        `Widget "${dash.id}/${widget.id}" (${widget.type}${widget.pluginId ? `:${widget.pluginId}` : ""}) returned EMPTY data for query "${request.query}"`,
      )
    }
  }

  // Verify the showcase dashboards demonstrate configurable maps, top-right stat labels, and Signal Lab
  const atlas = allDashboards.find((d) => d.id === "example-paprika-atlas-command")
  assert.ok(atlas, "Missing showcase dashboard example-paprika-atlas-command")
  const globalMap = atlas.widgets.find((w) => w.id === "atlas-map-global")
  const usMap = atlas.widgets.find((w) => w.id === "atlas-map-us")
  const auLockedMap = atlas.widgets.find((w) => w.id === "atlas-map-au-locked")
  assert.equal(globalMap?.options?.mapZoomEnabled, true)
  assert.equal(globalMap?.options?.mapShowCountryBorders, true)
  assert.equal(usMap?.options?.mapShowStateBorders, true)
  assert.equal(auLockedMap?.options?.mapZoomEnabled, false)
  assert.equal(auLockedMap?.options?.mapShowStateBorders, true)

  const platform = allDashboards.find((d) => d.id === "example-paprika-platform-command")
  assert.ok(platform, "Missing showcase dashboard example-paprika-platform-command")
  assert.equal(platform.widgets.find((w) => w.id === "ops-kpi-rps")?.options?.statLabelPosition, "top-right")

  const signalLab = allDashboards.find((d) => d.id === "example-paprika-signal-lab")
  assert.ok(signalLab, "Missing showcase dashboard example-paprika-signal-lab")
  assert.ok(signalLab.widgets.length >= 10, "Signal Lab should contain rich signal charts and demo tables")

  // Verify Signal Lab time-series shapes (spikes, linear, exponential, step, oscillating, bimodal) produce distinct noisy variance
  for (const metricQuery of [
    "paprika_example_signal_lab_spikes",
    "paprika_example_signal_lab_growth",
    "paprika_example_signal_lab_dynamics",
  ]) {
    const res = await client.query(
      {
        providerId: "example-prometheus",
        kind: "metrics",
        query: metricQuery,
        start: FIXED_END - 6 * 3600,
        end: FIXED_END,
        step: 120,
      },
      new AbortController().signal,
    )
    assert.ok(res.series && res.series.length >= 3, `${metricQuery} should return at least 3 distinct series`)
    for (const s of res.series) {
      const vals = s.points.map((p) => p.value).filter((v): v is number => typeof v === "number" && Number.isFinite(v))
      assert.ok(vals.length >= 50, `${metricQuery} series should have >= 50 points`)
      const min = Math.min(...vals)
      const max = Math.max(...vals)
      assert.ok(max > min * 1.15, `${metricQuery} series "${s.name}" should have visible dynamic range`)
    }
  }
})

