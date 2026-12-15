import { describe, expect, it } from "vitest"
import type { Dashboard, Drilldown, Widget } from "./schema"
import {
  computeDrilldownTimeBounds,
  ensureEmbeddedWidgetDrilldowns,
  formatDrilldownContextSummary,
  resolveContextualDrilldown,
} from "./embed-drilldown"

const targetDashboard: Dashboard = {
  schemaVersion: 1,
  id: "example-paprika-storefront-service",
  title: "Storefront service",
  timeRange: "1h",
  refreshInterval: 0,
  variables: [
    { name: "service", label: "Service", defaultValue: "checkout" },
    { name: "region", label: "Region", defaultValue: "us-east" },
  ],
  widgets: [],
}

describe("contextual widget drilldown resolver", () => {
  it("focuses the destination time range to ±15m around a pinned observation timestamp", () => {
    const start = 1_797_300_000
    const end = start + 3600 // 1h window
    const pinnedMs = (start + 1800) * 1000 // exact midpoint

    const focused = computeDrilldownTimeBounds({ start, end }, pinnedMs)
    expect(focused).toEqual({ start: start + 900, end: start + 2700 })
  })

  it("clamps the focused window cleanly when the pinned sample is near the right edge", () => {
    const start = 1_797_300_000
    const end = start + 3600
    const nearEndMs = (end - 120) * 1000 // 2m before end

    const focused = computeDrilldownTimeBounds({ start, end }, nearEndMs)
    expect(focused).toEqual({ start: end - 1800, end })
  })

  it("carries matching observation labels, source variables, and customTimeRange into the target dashboard", () => {
    const link: Drilldown = {
      id: "to-storefront",
      title: "Storefront service",
      dashboardId: "example-paprika-storefront-service",
      carryTimeRange: true,
    }
    const start = 1_797_300_000
    const end = start + 3600
    const pinnedMs = (start + 2100) * 1000

    const nav = resolveContextualDrilldown(
      link,
      {
        series: "payments",
        labels: { service: "payments", namespace: "paprika-prod" },
        value: 584,
        timestamp: pinnedMs,
      },
      targetDashboard,
      { service: "payments", region: "eu-west" },
      { start, end },
    )

    expect(nav.dashboardId).toBe("example-paprika-storefront-service")
    expect(nav.variables).toEqual({ service: "payments", region: "eu-west" })
    expect(nav.customTimeRange).toEqual({
      from: new Date((start + 1200) * 1000).toISOString(),
      to: new Date((start + 3000) * 1000).toISOString(),
    })
  })

  it("prepends an associated parent dashboard drilldown for embedded widgets without duplicating existing links", () => {
    const widget: Widget = {
      id: "requests",
      title: "Request rate",
      type: "stat",
      providerId: "example-prometheus",
      query: 'sum(rate(http_requests_total{service="payments"}[5m]))',
      unit: "req/s",
      layout: { x: 0, y: 0, w: 3, h: 2 },
      drilldowns: [
        {
          id: "to-storefront",
          title: "Storefront service",
          dashboardId: "example-paprika-storefront-service",
        },
      ],
    }

    const links = ensureEmbeddedWidgetDrilldowns(widget, {
      id: "service-overview",
      title: "Service overview",
    })
    expect(links.map((l) => l.title)).toEqual([
      "Inspect in Service overview",
      "Storefront service",
    ])
  })

  it("formats a concise context caption for the pinned tooltip", () => {
    const caption = formatDrilldownContextSummary({
      labels: { service: "payments", namespace: "paprika-prod" },
      timestamp: Date.UTC(2026, 11, 15, 5, 30, 0),
    })
    expect(caption).toContain("service=payments")
    expect(caption).toContain("ns=paprika-prod")
    expect(caption).toContain("window ")
  })
})
