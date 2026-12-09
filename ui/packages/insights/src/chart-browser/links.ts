/** Addresses on the Insights page. Each keeps the page's own path, so they work under any base path. */

const DASHBOARD_ID = /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$/

/**
 * The chart browser. `example` keeps the sample workspace as the place its "Dashboards" link returns to, and
 * `dashboardId` the dashboard it was opened from.
 */
export function chartBrowserHref(example: boolean, dashboardId?: string): string {
  const params = new URLSearchParams({ view: "charts" })
  if (example) params.set("example", "1")
  if (dashboardId) params.set("from", dashboardId)
  return `${window.location.pathname}?${params}`
}

/** The workspace the chart browser was opened from, on the dashboard its address names when it names one. */
export function dashboardsHref(example: boolean): string {
  const from = new URLSearchParams(window.location.search).get("from") ?? ""
  const params = new URLSearchParams()
  if (example) params.set("example", "1")
  if (DASHBOARD_ID.test(from)) params.set("dashboard", from)
  const query = params.toString()
  return `${window.location.pathname}${query ? `?${query}` : ""}`
}

/** One dashboard of the sample workspace. */
export function exampleDashboardHref(dashboardId: string): string {
  return `${window.location.pathname}?example=1&dashboard=${encodeURIComponent(dashboardId)}`
}
