import { describe, expect, it } from "vitest"
import {
  buildHostHref,
  parseHostLocation,
  routeToInsightsInitialView,
} from "./host-routes"

describe("host clean URL slug routing", () => {
  it("parses and builds clean application slugs including sub-tabs", () => {
    const overview = parseHostLocation("/apps/paprika-prod/orders-worker", "")
    expect(overview.view).toBe("applications")
    expect(overview.appRef).toEqual({ namespace: "paprika-prod", name: "orders-worker" })
    expect(overview.appTab).toBe("overview")
    expect(buildHostHref(overview)).toBe("/apps/paprika-prod/orders-worker")

    const alertsTab = parseHostLocation("/apps/paprika-prod/orders-worker/alerts", "")
    expect(alertsTab.appTab).toBe("alerts")
    expect(buildHostHref(alertsTab)).toBe("/apps/paprika-prod/orders-worker/alerts")

    const fleet = parseHostLocation("/apps", "")
    expect(fleet.view).toBe("applications")
    expect(fleet.appRef).toBeNull()
    expect(buildHostHref(fleet)).toBe("/apps")
  })

  it("maintains full backward compatibility for legacy query-string application URLs", () => {
    const legacy = parseHostLocation("/", "?hostView=applications&app=paprika-prod%2Forders-worker")
    expect(legacy.view).toBe("applications")
    expect(legacy.appRef).toEqual({ namespace: "paprika-prod", name: "orders-worker" })
    expect(legacy.appTab).toBe("overview")
    expect(buildHostHref(legacy)).toBe("/apps/paprika-prod/orders-worker")
  })

  it("parses and builds clean dashboard slugs with readable variable query params", () => {
    const parsed = parseHostLocation(
      "/insights/dashboards/service-overview",
      "?service=orders-worker&range=6h",
    )
    expect(parsed.view).toBe("workspace")
    expect(parsed.dashboardId).toBe("service-overview")
    expect(parsed.dashboardVars).toEqual({ service: "orders-worker" })
    expect(parsed.range).toBe("6h")
    expect(buildHostHref(parsed)).toBe(
      "/insights/dashboards/service-overview?service=orders-worker&range=6h",
    )

    const initialView = routeToInsightsInitialView(parsed)
    const params = new URLSearchParams(initialView)
    expect(params.get("dashboard")).toBe("service-overview")
    expect(JSON.parse(params.get("vars")!)).toEqual({ service: "orders-worker" })
    expect(params.get("range")).toBe("6h")
  })

  it("canonicalizes legacy Insights dashboard links with JSON vars into clean slugs", () => {
    const legacy = parseHostLocation(
      "/",
      "?hostView=workspace&dashboard=service-overview&vars=%7B%22service%22%3A%22orders-worker%22%7D",
    )
    expect(legacy.view).toBe("workspace")
    expect(legacy.dashboardId).toBe("service-overview")
    expect(legacy.dashboardVars).toEqual({ service: "orders-worker" })
    expect(buildHostHref(legacy)).toBe(
      "/insights/dashboards/service-overview?service=orders-worker",
    )
  })

  it("parses and builds clean alert detail, alert list, events, and tool slugs", () => {
    const alertDetail = parseHostLocation("/insights/alerts/rule-payments-p95-slo", "")
    expect(alertDetail.view).toBe("workspace")
    expect(alertDetail.workspacePanel).toBe("alerts")
    expect(alertDetail.alertId).toBe("rule-payments-p95-slo")
    expect(buildHostHref(alertDetail)).toBe("/insights/alerts/rule-payments-p95-slo")

    const appAlerts = parseHostLocation("/insights/alerts", "?app=paprika-prod/orders-worker")
    expect(appAlerts.workspacePanel).toBe("alerts")
    expect(appAlerts.alertApp).toEqual({ namespace: "paprika-prod", name: "orders-worker" })
    expect(buildHostHref(appAlerts)).toBe("/insights/alerts?app=paprika-prod/orders-worker")

    expect(buildHostHref(parseHostLocation("/insights/events", ""))).toBe("/insights/events")
    expect(buildHostHref(parseHostLocation("/charts", ""))).toBe("/charts")
    expect(buildHostHref(parseHostLocation("/embed", ""))).toBe("/embed")
    expect(buildHostHref(parseHostLocation("/integration", ""))).toBe("/integration")
  })
})
