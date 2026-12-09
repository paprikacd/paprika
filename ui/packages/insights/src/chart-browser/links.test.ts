import { afterEach, describe, expect, it } from "vitest"
import { chartBrowserHref, dashboardsHref, exampleDashboardHref } from "./links"

afterEach(() => window.history.replaceState(null, "", "/"))

describe("chart browser links", () => {
  it("opens the chart browser on the page's own path and remembers where it was opened from", () => {
    window.history.replaceState(null, "", "/paprika/demo/dashboard/insights/?example=1&dashboard=service-overview")
    expect(chartBrowserHref(true, "service-overview")).toBe("/paprika/demo/dashboard/insights/?view=charts&example=1&from=service-overview")
    expect(chartBrowserHref(false)).toBe("/paprika/demo/dashboard/insights/?view=charts")
    expect(exampleDashboardHref("example-paprika-storefront-edge")).toBe("/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-edge")
  })

  it("returns to the dashboard the address names, and to the workspace when it names none or a malformed one", () => {
    window.history.replaceState(null, "", "/dashboard/insights/?view=charts&example=1&from=k8s-cluster&chart=stat")
    expect(dashboardsHref(true)).toBe("/dashboard/insights/?example=1&dashboard=k8s-cluster")
    expect(dashboardsHref(false)).toBe("/dashboard/insights/?dashboard=k8s-cluster")
    window.history.replaceState(null, "", "/dashboard/insights/?view=charts&from=..%2F..%2Fadmin%3Fx%3D1")
    expect(dashboardsHref(false)).toBe("/dashboard/insights/")
    window.history.replaceState(null, "", "/dashboard/insights/?view=charts&example=1")
    expect(dashboardsHref(true)).toBe("/dashboard/insights/?example=1")
  })
})
