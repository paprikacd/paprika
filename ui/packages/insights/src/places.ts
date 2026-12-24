/**
 * The places of the workspace that have an address of their own. A dashboard is the place without a `panel`; every
 * other one is `?panel=<name>`. The chart browser is a page beside the workspace (`?view=charts`), not a place in it.
 */
export type InsightsPanel = "dashboards" | "explore" | "logs" | "events" | "alerts" | "workbenches" | "providers"

const PANELS: ReadonlySet<string> = new Set<InsightsPanel>(["dashboards", "explore", "logs", "events", "alerts", "workbenches", "providers"])

export function isInsightsPanel(name: string | null | undefined): name is InsightsPanel {
  return typeof name === "string" && PANELS.has(name)
}

/** The place an address names, or null for a dashboard (and for a name no place has). */
export function readInsightsPanel(search: string): InsightsPanel | null {
  const name = new URLSearchParams(search).get("panel")?.trim().toLowerCase()
  return isInsightsPanel(name) ? name : null
}

/**
 * Whether an address belongs to a dashboard of the workspace mounted at `basePath`: not another page of the host, the
 * chart browser, or a place that names no dashboard.
 */
export function namesDashboardView(address: Pick<Location, "pathname" | "search">, basePath: string): boolean {
  const path = (value: string) => value.replace(/\/+$/, "")
  if (path(address.pathname) !== path(basePath)) return false
  const params = new URLSearchParams(address.search)
  if (params.get("view") === "charts") return false
  return params.has("dashboard") || readInsightsPanel(address.search) === null
}

/** Where the workspace is, for a host that names it in its own bar. */
export interface InsightsPlace {
  /** Null while a dashboard is open. */
  panel: InsightsPanel | null
  /** What stands under the menu's stop: a dashboard's folders, its title, and what is open on it. */
  trail: readonly string[]
}
