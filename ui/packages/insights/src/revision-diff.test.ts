import { describe, expect, it } from "vitest"
import {
  collectRevisionProviderIds,
  diffRevisions,
  missingRevisionProviders,
  referencedRevisionSavedQueries,
  summarizeRevisionDefinition,
} from "./revision-diff"
import type { Dashboard } from "./schema"

function baseDashboard(overrides: Partial<Dashboard> = {}): Dashboard {
  return {
    schemaVersion: 1,
    id: "service-overview",
    title: "Service overview",
    timeRange: "30m",
    refreshInterval: 30,
    widgets: [
      {
        id: "latency",
        title: "Latency p95",
        type: "timeseries",
        providerId: "prometheus",
        query: 'histogram_quantile(0.95, rate(http_duration_bucket{service="checkout-api"}[5m]))',
        unit: "ms",
        color: "#2563eb",
        layout: { x: 0, y: 0, w: 6, h: 4 },
      },
    ],
    ...overrides,
  }
}

describe("diffRevisions", () => {
  it("matches the F16 synthetic fixture: r12 -> r13 has 2 Data changes and 1 Appearance change", () => {
    const r12 = baseDashboard({ timeRange: "30m" })
    const r13 = baseDashboard({
      timeRange: "1h",
      widgets: [
        {
          ...r12.widgets[0],
          query: 'histogram_quantile(0.95, rate(http_duration_bucket{service="payment-svc"}[5m]))',
          color: "#0d9488",
        },
      ],
    })

    const diff = diffRevisions(r12, r13)
    expect(diff.totalChanges).toBe(3)
    expect(diff.dataChanges).toBe(2)
    expect(diff.appearanceChanges).toBe(1)

    const globalWindow = diff.entries.find((e) => e.domain === "Time window")
    expect(globalWindow).toMatchObject({
      category: "Data",
      field: "Global window",
      beforeText: "30 minutes",
      afterText: "60 minutes",
    })

    const queryChange = diff.entries.find((e) => e.domain === "Query")
    expect(queryChange).toMatchObject({
      category: "Data",
      widgetId: "latency",
      widgetTitle: "Latency p95",
    })
    expect(queryChange?.beforeText).toContain("checkout-api")
    expect(queryChange?.afterText).toContain("payment-svc")

    const colorChange = diff.entries.find((e) => e.domain === "Presentation")
    expect(colorChange).toMatchObject({
      category: "Appearance",
      field: "Latency p95 · Series color",
      beforeText: "#2563eb",
      afterText: "#0d9488",
      widgetId: "latency",
    })
  })

  it("identifies changes across sources, variables, bindings, units, thresholds, layout, and presentation", () => {
    const before = baseDashboard({
      variables: [{ name: "service", defaultValue: "checkout-api", options: ["checkout-api", "payment-svc"] }],
      widgets: [
        {
          id: "latency",
          title: "Latency p95",
          type: "timeseries",
          providerId: "prom-a",
          query: "up",
          unit: "s",
          layout: { x: 0, y: 0, w: 6, h: 4 },
          queryRef: { id: "sq-1", bindings: [{ parameter: "svc", source: "constant", value: "a" }] },
          options: { thresholds: [{ value: 1, color: "#f59e0b" }], decimals: 1 },
        },
      ],
    })
    const after = baseDashboard({
      variables: [{ name: "service", defaultValue: "payment-svc", options: ["checkout-api", "payment-svc"] }],
      widgets: [
        {
          id: "latency",
          title: "Latency p95",
          type: "timeseries",
          providerId: "prom-b",
          query: "up",
          unit: "ms",
          layout: { x: 0, y: 0, w: 12, h: 4 },
          queryRef: { id: "sq-1", bindings: [{ parameter: "svc", source: "constant", value: "b" }] },
          options: { thresholds: [{ value: 250, color: "#dc2626" }], decimals: 2 },
        },
      ],
    })

    const diff = diffRevisions(before, after)
    const domains = new Set(diff.entries.map((e) => e.domain))
    expect(domains.has("Source")).toBe(true)
    expect(domains.has("Variables")).toBe(true)
    expect(domains.has("Bindings")).toBe(true)
    expect(domains.has("Unit")).toBe(true)
    expect(domains.has("Thresholds")).toBe(true)
    expect(domains.has("Layout")).toBe(true)
    expect(domains.has("Presentation")).toBe(true)
  })

  it("detects missing providers and collects saved-query references across widgets, annotations, variables, and tooltip views", () => {
    const rev = baseDashboard({
      variables: [
        { name: "env", defaultValue: "prod", source: { type: "labelValues", providerId: "prom-missing", label: "env" } },
        { name: "cluster", defaultValue: "prod-1", source: { type: "savedQuery", queryRef: { id: "sq-var" }, field: "cluster" } },
      ],
      annotationSource: { queryRef: { id: "sq-ann" }, timestampColumn: "ts", labelColumn: "msg" },
      widgets: [
        {
          ...baseDashboard().widgets[0],
          providerId: "prometheus",
          queryRef: { id: "sq-widget", bindings: [] },
          options: {
            tooltipView: {
              type: "timeseries",
              source: { type: "saved", ref: { id: "sq-tip" } },
            },
          },
        },
        {
          ...baseDashboard().widgets[0],
          id: "err",
          title: "Errors",
          providerId: "tempo-missing",
        },
      ],
    })

    expect(collectRevisionProviderIds(rev)).toEqual(["prom-missing", "prometheus", "tempo-missing"])
    expect(missingRevisionProviders(rev, [{ id: "prometheus" }])).toEqual(["prom-missing", "tempo-missing"])
    expect(referencedRevisionSavedQueries(rev)).toEqual(["sq-ann", "sq-tip", "sq-var", "sq-widget"])
  })

  it("produces schematic definition summaries without historical telemetry", () => {
    const summary = summarizeRevisionDefinition(baseDashboard())
    expect(summary.title).toBe("Service overview")
    expect(summary.timeRangeLabel).toBe("30 minutes")
    expect(summary.refreshLabel).toBe("30s")
    expect(summary.widgetCount).toBe(1)
    expect(summary.widgets[0]).toMatchObject({ id: "latency", title: "Latency p95", type: "timeseries" })
  })
})
