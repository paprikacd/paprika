import { readFileSync } from "node:fs"
import { cleanup, fireEvent, render } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { DashboardTimeZoneProvider } from "../dashboard-time-zone"
import { DashboardWindowProvider } from "../dashboard-window"
import type { QueryResult, RecordFrame, Widget } from "../schema"
import {
  computeNiceTicks,
  extractBoxPlotData,
  extractHistogramData,
  extractLockTreeData,
  extractScatterQuadrantData,
  extractStreamgraphData,
  parseOutliers,
  placeScatterLabels,
} from "./visx-charts-data"
import {
  BoxPlotChart,
  DistributionHistogram,
  LockTreeChart,
  ScatterQuadrantChart,
  StreamgraphChart,
} from "./visx-charts-view"
import { StackedTimeseries } from "./rich-metrics-view"

afterEach(() => {
  cleanup()
})

function makeWidget(id: string, pluginId: string, config: Widget["config"], dataKind: "records" | "metrics" = "records"): Widget {
  return {
    id,
    title: id,
    type: "plugin",
    pluginId,
    dataKind,
    providerId: dataKind === "records" ? "example-records" : "example-prometheus",
    query: "{}",
    unit: "ms",
    config,
    options: {},
    layout: { x: 0, y: 0, w: 6, h: 5 },
  }
}

describe("visx-charts-data pure extractors", () => {
  it("computes histogram quantiles, SLA tail share, and baseline presence", () => {
    const frame: RecordFrame = {
      columns: [
        { key: "bucket", label: "Bucket", type: "string" },
        { key: "lower", label: "Lower", type: "number", unit: "ms" },
        { key: "upper", label: "Upper", type: "number", unit: "ms" },
        { key: "count", label: "Count", type: "number", unit: "q/min" },
        { key: "baseline", label: "Baseline", type: "number" },
      ],
      rows: [
        ["0-10", 0, 10, 50, 48],
        ["10-50", 10, 50, 35, 42],
        ["50-100", 50, 100, 10, 8],
        ["100-200", 100, 200, 5, 2],
      ],
    }

    const data = extractHistogramData(frame, {
      bucket: "bucket",
      count: "count",
      lower: "lower",
      upper: "upper",
      baseline: "baseline",
      slaThreshold: 50,
    })

    expect(data.totalCount).toBe(100)
    expect(data.hasBaseline).toBe(true)
    expect(data.slaBinIndex).toBe(2)
    expect(data.aboveSlaPct).toBeCloseTo(15, 5)
    expect(data.quantiles.map((q) => q.label)).toEqual(["p50", "p95", "p99"])
    expect(data.quantiles[0].binIndex).toBe(0)
    expect(data.quantiles[1].binIndex).toBe(2)
    expect(data.quantiles[2].binIndex).toBe(3)
  })

  it("parses box-plot outliers from JSON arrays and CSV strings and computes bounds", () => {
    expect(parseOutliers("[120, 185.5]")).toEqual([120, 185.5])
    expect(parseOutliers("90, 110; 145")).toEqual([90, 110, 145])
    expect(parseOutliers("")).toEqual([])

    const frame: RecordFrame = {
      columns: [
        { key: "table_name", label: "Table", type: "string" },
        { key: "min", label: "Min", type: "number", unit: "ms" },
        { key: "q1", label: "Q1", type: "number" },
        { key: "med", label: "Median", type: "number" },
        { key: "q3", label: "Q3", type: "number" },
        { key: "max", label: "Max", type: "number" },
        { key: "mean", label: "Mean", type: "number" },
        { key: "outliers", label: "Outliers", type: "string" },
        { key: "status", label: "Status", type: "string" },
      ],
      rows: [
        ["orders", 5, 15, 35, 80, 140, 48, "[190, 220]", "Critical"],
        ["api_keys", 1, 2, 4, 6, 10, 4.2, "", "Healthy"],
      ],
    }

    const data = extractBoxPlotData(frame, {
      category: "table_name",
      min: "min",
      q1: "q1",
      median: "med",
      q3: "q3",
      max: "max",
      mean: "mean",
      outliers: "outliers",
      status: "status",
      slaThreshold: 50,
    })

    expect(data.items).toHaveLength(2)
    expect(data.items[0].outliers).toEqual([190, 220])
    expect(data.domain[1]).toBeGreaterThanOrEqual(220)
    expect(data.slaThreshold).toBe(50)
  })

  it("extracts scatter quadrant points with log scales and quadrant counts", () => {
    const frame: RecordFrame = {
      columns: [
        { key: "table_name", label: "Table", type: "string" },
        { key: "calls", label: "Calls", type: "number" },
        { key: "latency", label: "Latency", type: "number" },
        { key: "db_time", label: "DB Time", type: "number" },
        { key: "status", label: "Status", type: "string" },
      ],
      rows: [
        ["orders", 80, 120, 400, "Critical"],
        ["api_keys", 150, 4, 30, "Healthy"],
        ["audit_events", 5, 110, 80, "Warning"],
        ["products", 6, 12, 20, "Healthy"],
      ],
    }

    const data = extractScatterQuadrantData(frame, {
      label: "table_name",
      x: "calls",
      y: "latency",
      size: "db_time",
      color: "status",
      xScale: "log",
      yScale: "log",
      xSplit: 20,
      ySplit: 50,
    })

    expect(data.points).toHaveLength(4)
    expect(data.xScale).toBe("log")
    expect(data.yScale).toBe("log")
    expect(data.xSplit).toBe(20)
    expect(data.ySplit).toBe(50)
    expect(data.points[0].size).toBe(400)
  })

  it("builds multi-root lock trees safely even when cyclic parent links appear", () => {
    const frame: RecordFrame = {
      columns: [
        { key: "id", label: "ID", type: "string" },
        { key: "parent", label: "Parent", type: "string" },
        { key: "label", label: "Label", type: "string" },
        { key: "mode", label: "Mode", type: "string" },
        { key: "wait_ms", label: "Wait", type: "number", unit: "ms" },
        { key: "table_name", label: "Table", type: "string" },
        { key: "status", label: "Status", type: "string" },
      ],
      rows: [
        ["100", "", "PID 100", "RowExclusive", 50000, "orders", "Critical"],
        ["101", "100", "PID 101", "TupleLock", 30000, "orders", "Critical"],
        ["102", "101", "PID 102", "TupleLock", 12000, "orders", "Warning"],
        ["200", "201", "PID 200", "AccessExclusive", 9000, "sessions", "Critical"],
        ["201", "200", "PID 201", "AccessShare", 5000, "sessions", "Warning"],
      ],
    }

    const data = extractLockTreeData(frame, {
      id: "id",
      parent: "parent",
      label: "label",
      mode: "mode",
      value: "wait_ms",
      table: "table_name",
      status: "status",
    })

    expect(data.nodes.length).toBe(5)
    expect(data.rootCount).toBeGreaterThanOrEqual(2)
    const root100 = data.nodes.find((n) => n.id === "100")!
    expect(root100.isRoot).toBe(true)
    expect(root100.blockedCount).toBe(2)
  })

  it("extracts centered silhouette streamgraph layers from metric series", () => {
    const result: QueryResult = {
      series: [
        {
          name: "CPU",
          labels: { wait: "cpu" },
          points: [
            { timestamp: 1000, value: 6 },
            { timestamp: 2000, value: 8 },
            { timestamp: 3000, value: 7 },
          ],
        },
        {
          name: "Lock:tuple",
          labels: { wait: "lock-tuple" },
          points: [
            { timestamp: 1000, value: 2 },
            { timestamp: 2000, value: 5 },
            { timestamp: 3000, value: 3 },
          ],
        },
      ],
    }

    const data = extractStreamgraphData(result, { offset: "silhouette" })
    expect(data.timestamps).toEqual([1000, 2000, 3000])
    expect(data.layers).toHaveLength(2)
    expect(data.yMin).toBeLessThan(0)
    expect(data.yMax).toBeGreaterThan(0)
    expect(data.totals).toEqual([8, 13, 10])
    expect(data.peakTotal).toBe(13)
    expect(data.avgTotal).toBeCloseTo(31 / 3, 5)
  })

  it("computes clean human axis ticks instead of raw quarter fractions", () => {
    expect(computeNiceTicks(0, 350, 4)).toEqual({
      domain: [0, 400],
      ticks: [0, 100, 200, 300, 400],
    })
    expect(computeNiceTicks(0, 6200, 4)).toEqual({
      domain: [0, 8000],
      ticks: [0, 2000, 4000, 6000, 8000],
    })
    expect(computeNiceTicks(0, 100, 4)).toEqual({
      domain: [0, 100],
      ticks: [0, 25, 50, 75, 100],
    })
    const flat = computeNiceTicks(5, 5, 4)
    expect(flat.domain[1]).toBeGreaterThan(flat.domain[0])
    expect(flat.ticks.every(Number.isFinite)).toBe(true)
  })

  it("places clustered scatter labels without overlapping bounding boxes", () => {
    const placed = placeScatterLabels(
      [
        { id: "a", cx: 220, cy: 110, radius: 16, text: "orders", priority: 300 },
        { id: "b", cx: 235, cy: 114, radius: 12, text: "ledger_entries", priority: 200 },
        { id: "c", cx: 228, cy: 128, radius: 10, text: "webhooks_outbox", priority: 150 },
        { id: "d", cx: 380, cy: 120, radius: 11, text: "payments", priority: 120 },
      ],
      { left: 54, top: 22, right: 540, bottom: 220, splitX: 280, splitY: 120 },
    )

    const visible = [...placed.values()].filter((p) => !p.hidden)
    expect(visible.length).toBeGreaterThanOrEqual(3)
    for (let i = 0; i < visible.length; i++) {
      for (let j = i + 1; j < visible.length; j++) {
        const a = visible[i].box
        const b = visible[j].box
        const overlaps = !(a.x2 <= b.x1 || b.x2 <= a.x1 || a.y2 <= b.y1 || b.y2 <= a.y1)
        expect(overlaps).toBe(false)
      }
    }
  })

  it("exposes histogram nice ticks, scatter sizeDomain, and lock-tree maxValue", () => {
    const hist = extractHistogramData(
      {
        columns: [
          { key: "bucket", label: "Bucket", type: "string" },
          { key: "count", label: "Count", type: "number" },
        ],
        rows: [
          ["0-10", 6200],
          ["10-50", 1400],
        ],
      },
      { bucket: "bucket", count: "count" },
    )
    expect(hist.yDomain).toEqual([0, 8000])
    expect(hist.yTicks).toEqual([0, 2000, 4000, 6000, 8000])

    const scatter = extractScatterQuadrantData(
      {
        columns: [
          { key: "name", label: "Name", type: "string" },
          { key: "x", label: "X", type: "number" },
          { key: "y", label: "Y", type: "number" },
          { key: "sz", label: "Size", type: "number", unit: "ms" },
        ],
        rows: [
          ["orders", 10, 20, 12],
          ["events", 80, 90, 480],
        ],
      },
      { label: "name", x: "x", y: "y", size: "sz" },
    )
    expect(scatter.sizeDomain).toEqual([12, 480])

    const tree = extractLockTreeData(
      {
        columns: [
          { key: "id", label: "ID", type: "string" },
          { key: "parent", label: "Parent", type: "string" },
          { key: "label", label: "Label", type: "string" },
          { key: "wait_ms", label: "Wait", type: "number", unit: "ms" },
        ],
        rows: [
          ["1", "", "PID 1", 52000],
          ["2", "1", "PID 2", 18000],
        ],
      },
      { id: "id", parent: "parent", label: "label", value: "wait_ms" },
    )
    expect(tree.maxValue).toBe(52000)
  })
})

describe("visx-charts components and MetricPlot drag-to-zoom", () => {
  it("renders all 5 Visx charts and triggers click-to-filter context changes", () => {
    const onContextChange = vi.fn()

    const histResult: QueryResult = {
      records: {
        columns: [
          { key: "bucket", label: "Bucket", type: "string" },
          { key: "lower", label: "Lower", type: "number" },
          { key: "upper", label: "Upper", type: "number" },
          { key: "count", label: "Count", type: "number" },
        ],
        rows: [
          ["0-10", 0, 10, 40],
          ["10-50", 10, 50, 60],
        ],
      },
    }
    const hView = render(
      <DistributionHistogram
        widget={makeWidget("h1", "histogram", { bucket: "bucket", count: "count", lower: "lower", upper: "upper", slaThreshold: 10 })}
        result={histResult}
        onContextChange={onContextChange}
      />,
    )
    expect(hView.container.querySelector('[data-visx-chart="histogram"]')).not.toBeNull()
    cleanup()

    const boxResult: QueryResult = {
      records: {
        columns: [
          { key: "table_name", label: "Table", type: "string" },
          { key: "min", label: "Min", type: "number" },
          { key: "q1", label: "Q1", type: "number" },
          { key: "median", label: "Median", type: "number" },
          { key: "q3", label: "Q3", type: "number" },
          { key: "max", label: "Max", type: "number" },
        ],
        rows: [["orders", 5, 15, 35, 80, 140]],
      },
    }
    const bView = render(
      <BoxPlotChart
        widget={makeWidget("b1", "box-plot", { category: "table_name", min: "min", q1: "q1", median: "median", q3: "q3", max: "max" })}
        result={boxResult}
        onContextChange={onContextChange}
      />,
    )
    expect(bView.container.querySelector('[data-visx-chart="box-plot"]')).not.toBeNull()
    cleanup()

    const scatterResult: QueryResult = {
      records: {
        columns: [
          { key: "table_name", label: "Table", type: "string" },
          { key: "x", label: "X", type: "number" },
          { key: "y", label: "Y", type: "number" },
        ],
        rows: [["orders", 42, 24.5]],
      },
    }
    const sView = render(
      <ScatterQuadrantChart
        widget={makeWidget("s1", "scatter-quadrant", { label: "table_name", x: "x", y: "y" })}
        result={scatterResult}
        onContextChange={onContextChange}
      />,
    )
    const circle = sView.container.querySelector("circle")!
    fireEvent.click(circle)
    expect(onContextChange).toHaveBeenCalledWith(expect.objectContaining({ labels: expect.objectContaining({ table_name: "orders" }) }))
    cleanup()

    const lockResult: QueryResult = {
      records: {
        columns: [
          { key: "id", label: "ID", type: "string" },
          { key: "parent", label: "Parent", type: "string" },
          { key: "label", label: "Label", type: "string" },
          { key: "table_name", label: "Table", type: "string" },
        ],
        rows: [
          ["1", "", "PID 1", "orders"],
          ["2", "1", "PID 2", "orders"],
        ],
      },
    }
    const lView = render(
      <LockTreeChart
        widget={makeWidget("l1", "lock-tree", { id: "id", parent: "parent", label: "label", table: "table_name" })}
        result={lockResult}
        onContextChange={onContextChange}
      />,
    )
    expect(lView.container.querySelector('[data-visx-chart="lock-tree"]')).not.toBeNull()
    cleanup()

    const streamResult: QueryResult = {
      series: [
        { name: "CPU", labels: { wait: "cpu" }, points: [{ timestamp: 1_700_000_000_000, value: 4 }, { timestamp: 1_700_000_600_000, value: 6 }] },
        { name: "IO", labels: { wait: "io" }, points: [{ timestamp: 1_700_000_000_000, value: 2 }, { timestamp: 1_700_000_600_000, value: 3 }] },
      ],
    }
    const stView = render(
      <DashboardTimeZoneProvider timeZone="UTC">
        <DashboardWindowProvider value={{ apply: vi.fn() }}>
          <StreamgraphChart
            widget={makeWidget("st1", "streamgraph", { offset: "silhouette" }, "metrics")}
            result={streamResult}
            onContextChange={onContextChange}
          />
        </DashboardWindowProvider>
      </DashboardTimeZoneProvider>,
    )
    expect(stView.container.querySelector('[data-visx-chart="streamgraph"]')).not.toBeNull()
  })

  it("updates the dashboard time window on both left-to-right and right-to-left drags in stacked-timeseries", () => {
    const apply = vi.fn()
    const base = 1_700_000_000_000
    const result: QueryResult = {
      series: [
        {
          name: "CPU",
          labels: { wait: "cpu" },
          points: Array.from({ length: 12 }, (_, i) => ({ timestamp: base + i * 60_000, value: 5 + i })),
        },
        {
          name: "Lock",
          labels: { wait: "lock" },
          points: Array.from({ length: 12 }, (_, i) => ({ timestamp: base + i * 60_000, value: 2 + (i % 3) })),
        },
      ],
    }
    const widget = makeWidget(
      "pg-wait",
      "stacked-timeseries",
      { display: "area", maxSeries: 5, maxPoints: 240, legendDisplay: "compact", legendPosition: "bottom" },
      "metrics",
    )

    const { container } = render(
      <DashboardTimeZoneProvider timeZone="UTC">
        <DashboardWindowProvider value={{ apply }}>
          <StackedTimeseries widget={widget} result={result} />
        </DashboardWindowProvider>
      </DashboardTimeZoneProvider>,
    )

    const plot = container.querySelector<HTMLElement>("[style*='crosshair']")!
    expect(plot).not.toBeNull()
    vi.spyOn(plot, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 500, 220))
    plot.setPointerCapture = vi.fn()
    plot.releasePointerCapture = vi.fn()

    // Left-to-right drag
    fireEvent.pointerDown(plot, { pointerId: 1, button: 0, isPrimary: true, clientX: 120, clientY: 90 })
    fireEvent.pointerMove(plot, { pointerId: 1, buttons: 1, isPrimary: true, clientX: 320, clientY: 90 })
    fireEvent.pointerUp(plot, { pointerId: 1, button: 0, isPrimary: true, clientX: 320, clientY: 90 })

    expect(apply).toHaveBeenCalledTimes(1)
    const firstCall = apply.mock.calls[0][0]
    expect(firstCall.end).toBeGreaterThan(firstCall.start)
    expect(firstCall.start).toBeGreaterThanOrEqual(base)
    expect(firstCall.end).toBeLessThanOrEqual(base + 11 * 60_000)

    // Right-to-left drag
    fireEvent.pointerDown(plot, { pointerId: 2, button: 0, isPrimary: true, clientX: 360, clientY: 90 })
    fireEvent.pointerMove(plot, { pointerId: 2, buttons: 1, isPrimary: true, clientX: 140, clientY: 90 })
    fireEvent.pointerUp(plot, { pointerId: 2, button: 0, isPrimary: true, clientX: 140, clientY: 90 })

    expect(apply).toHaveBeenCalledTimes(2)
    const secondCall = apply.mock.calls[1][0]
    expect(secondCall.end).toBeGreaterThan(secondCall.start)
  })

  it("renders hover tooltips across all 5 Visx charts and keeps the dashboard host container vertically scrollable", () => {
    // 1. Histogram tooltip on hover
    const hView = render(
      <div data-insights-theme="dark">
        <DistributionHistogram
          widget={makeWidget("h-tip", "histogram", { bucket: "bucket", count: "count", lower: "lower", upper: "upper", slaThreshold: 10 })}
          result={{
            records: {
              columns: [
                { key: "bucket", label: "Bucket", type: "string" },
                { key: "lower", label: "Lower", type: "number" },
                { key: "upper", label: "Upper", type: "number" },
                { key: "count", label: "Count", type: "number" },
              ],
              rows: [["0-10", 0, 10, 40], ["10-50", 10, 50, 60]],
            },
          }}
        />
      </div>,
    )
    fireEvent.mouseEnter(hView.container.querySelector('[data-hist-bin="10-50"]')!)
    expect(hView.container.textContent).toContain("Observations")
    expect(hView.container.textContent).toContain("Above SLA tail")
    cleanup()

    // 2. BoxPlot tooltip on hover
    const bView = render(
      <div data-insights-theme="dark">
        <BoxPlotChart
          widget={makeWidget("b-tip", "box-plot", { category: "table_name", min: "min", q1: "q1", median: "median", q3: "q3", max: "max" })}
          result={{
            records: {
              columns: [
                { key: "table_name", label: "Table", type: "string" },
                { key: "min", label: "Min", type: "number" },
                { key: "q1", label: "Q1", type: "number" },
                { key: "median", label: "Median", type: "number" },
                { key: "q3", label: "Q3", type: "number" },
                { key: "max", label: "Max", type: "number" },
              ],
              rows: [["orders", 5, 15, 35, 80, 140]],
            },
          }}
        />
      </div>,
    )
    fireEvent.mouseEnter(bView.container.querySelector('[data-box-category="orders"]')!)
    expect(bView.container.textContent).toContain("Median (p50)")
    cleanup()

    // 3. ScatterQuadrant tooltip on hover
    const sView = render(
      <div data-insights-theme="dark">
        <ScatterQuadrantChart
          widget={makeWidget("s-tip", "scatter-quadrant", { label: "table_name", x: "x", y: "y" })}
          result={{
            records: {
              columns: [
                { key: "table_name", label: "Table", type: "string" },
                { key: "x", label: "X", type: "number" },
                { key: "y", label: "Y", type: "number" },
              ],
              rows: [["orders", 42, 24.5]],
            },
          }}
        />
      </div>,
    )
    fireEvent.mouseEnter(sView.container.querySelector('[data-scatter-point="orders"]')!)
    expect(sView.container.textContent).toContain("orders")
    cleanup()

    // 4. LockTree tooltip on hover
    const lView = render(
      <div data-insights-theme="dark">
        <LockTreeChart
          widget={makeWidget("l-tip", "lock-tree", { id: "id", parent: "parent", label: "label", table: "table_name" })}
          result={{
            records: {
              columns: [
                { key: "id", label: "ID", type: "string" },
                { key: "parent", label: "Parent", type: "string" },
                { key: "label", label: "Label", type: "string" },
                { key: "table_name", label: "Table", type: "string" },
              ],
              rows: [["1", "", "PID 1", "orders"], ["2", "1", "PID 2", "orders"]],
            },
          }}
        />
      </div>,
    )
    fireEvent.mouseEnter(lView.container.querySelector('[data-tree-node="1"]')!)
    expect(lView.container.textContent).toContain("Root blocker")
    cleanup()

    // 5. Dev host MFE wrapper keeps vertical scrolling enabled for tall dashboards
    const mfeSource = readFileSync("dev/host/InsightsMicroFrontend.tsx", "utf8")
    expect(mfeSource).toContain("overflow-y-auto")
  })

  it("applies style options and renders TooltipSubWidget sub-charts on hover for Visx charts", () => {
    const scatterWidget: Widget = {
      ...makeWidget("s-styled", "scatter-quadrant", { label: "table_name", x: "x", y: "y", xScale: "linear", yScale: "linear" }),
      options: {
        colorRamp: "plasma",
        fillOpacity: 0.86,
        lineWidth: 2.5,
        gridStyle: "dotted",
        showLabels: true,
        showValues: true,
        tooltipView: {
          type: "timeseries",
          height: 120,
          title: "Correlated p95 latency",
          source: { type: "series" },
        },
      },
    }
    const sView = render(
      <ScatterQuadrantChart
        widget={scatterWidget}
        result={{
          records: {
            columns: [
              { key: "table_name", label: "Table", type: "string" },
              { key: "x", label: "Size", type: "number" },
              { key: "y", label: "Bloat", type: "number", unit: "%" },
            ],
            rows: [
              ["orders", 42, 24.5],
              ["events", 88, 61.2],
            ],
          },
        }}
      />,
    )
    expect(sView.container.textContent).toContain("orders (24.5%)")
    fireEvent.mouseEnter(sView.container.querySelector('[data-scatter-point="orders"]')!)
    expect(sView.container.querySelector('[data-tooltip-widget="timeseries"]')).not.toBeNull()
    expect(sView.container.textContent).toContain("Correlated p95 latency")
    cleanup()

    const lockWidget: Widget = {
      ...makeWidget("l-styled", "lock-tree", { id: "id", parent: "parent", label: "label", table: "table_name" }),
      options: {
        pipelineStyle: "flow",
        curve: "step",
        showGrid: true,
        tooltipView: {
          type: "stat",
          height: 120,
          title: "Blocker impact",
          source: { type: "series" },
        },
      },
    }
    const lView = render(
      <LockTreeChart
        widget={lockWidget}
        result={{
          records: {
            columns: [
              { key: "id", label: "ID", type: "string" },
              { key: "parent", label: "Parent", type: "string" },
              { key: "label", label: "Label", type: "string" },
              { key: "table_name", label: "Table", type: "string" },
            ],
            rows: [
              ["1", "", "PID 1", "orders"],
              ["2", "1", "PID 2", "orders"],
            ],
          },
        }}
      />,
    )
    expect(lView.container.querySelector('[data-pipeline-style="flow"]')).not.toBeNull()
    fireEvent.mouseEnter(lView.container.querySelector('[data-tree-node="1"]')!)
    expect(lView.container.querySelector('[data-tooltip-widget="stat"]')).not.toBeNull()
    cleanup()

    const streamWidget: Widget = {
      ...makeWidget("st-styled", "streamgraph", { offset: "wiggle" }),
      options: {
        palette: "ocean",
        fillOpacity: 0.92,
        showLegend: false,
        tooltipView: {
          type: "timeseries",
          height: 120,
          title: "Layer history",
          source: { type: "series" },
        },
      },
    }
    const stView = render(
      <StreamgraphChart
        widget={streamWidget}
        result={{
          series: [
            {
              name: "CPU",
              labels: { wait_event: "CPU" },
              points: [
                { timestamp: 1700000000000, value: 12 },
                { timestamp: 1700000060000, value: 18 },
                { timestamp: 1700000120000, value: 15 },
              ],
            },
            {
              name: "IO",
              labels: { wait_event: "IO" },
              points: [
                { timestamp: 1700000000000, value: 8 },
                { timestamp: 1700000060000, value: 14 },
                { timestamp: 1700000120000, value: 11 },
              ],
            },
          ],
        }}
      />,
    )
    // Legend hidden when showLegend: false
    expect(stView.container.querySelectorAll("button").length).toBe(0)
    const svg = stView.container.querySelector("svg")!
    fireEvent.mouseMove(svg, { clientX: 200, clientY: 100 })
    expect(stView.container.querySelector('[data-tooltip-widget="timeseries"]')).not.toBeNull()
    expect(stView.container.textContent).toContain("Layer history")
    cleanup()
  })
})

