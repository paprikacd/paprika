import {
  formatApplicationRef,
  parseApplicationRef,
  type ApplicationRef,
} from "../../src/application-unification"
import type { VariableValues } from "../../src/drilldown"
import type { HostViewId } from "./HostTopBar"
import type { AppDetailTab } from "./PaprikaAppsView"

export type WorkspacePanelSlug = "alerts" | "logs" | "workbenches" | "events"

export interface HostRouteState {
  view: HostViewId
  appRef: ApplicationRef | null
  appTab: AppDetailTab
  workspacePanel: WorkspacePanelSlug | null
  dashboardId: string | null
  dashboardVars: Record<string, string | string[]>
  range?: string
  refresh?: string
  from?: string
  to?: string
  alertApp: ApplicationRef | null
  alertId: string | null
}

const VALID_APP_TABS: readonly AppDetailTab[] = [
  "overview",
  "resources",
  "health",
  "releases",
  "alerts",
  "events",
  "policy",
]

const VALID_WORKSPACE_PANELS: readonly WorkspacePanelSlug[] = [
  "alerts",
  "events",
  "logs",
  "workbenches",
]

const RESERVED_DASHBOARD_PARAMS = new Set([
  "hostView",
  "view",
  "dashboard",
  "vars",
  "range",
  "refresh",
  "from",
  "to",
  "example",
  "insightsCache",
  "app",
  "alert",
  "panel",
  "tab",
])

export function createDefaultHostRoute(): HostRouteState {
  return {
    view: "applications",
    appRef: null,
    appTab: "overview",
    workspacePanel: null,
    dashboardId: null,
    dashboardVars: {},
    alertApp: null,
    alertId: null,
  }
}

function safeDecodeSegment(segment: string): string {
  try {
    return decodeURIComponent(segment)
  } catch {
    return segment
  }
}

function isAppDetailTab(value: string | undefined | null): value is AppDetailTab {
  return Boolean(value && (VALID_APP_TABS as readonly string[]).includes(value))
}

function isWorkspacePanel(value: string | undefined | null): value is WorkspacePanelSlug {
  return Boolean(value && (VALID_WORKSPACE_PANELS as readonly string[]).includes(value))
}

/** Parses either Insights' official `vars` JSON param or flat readable query params (`?service=orders-worker`). */
export function parseDashboardVarsFromSearch(search: string): Record<string, string | string[]> {
  const params = new URLSearchParams(search)
  const result: Record<string, string | string[]> = {}

  const rawVars = params.get("vars")
  if (rawVars) {
    try {
      const parsed = JSON.parse(rawVars) as unknown
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
        for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
          if (typeof v === "string") {
            result[k] = v
          } else if (Array.isArray(v) && v.every((item) => typeof item === "string")) {
            result[k] = v
          }
        }
      }
    } catch {
      // Ignore malformed legacy JSON vars
    }
  }

  for (const key of new Set(params.keys())) {
    if (RESERVED_DASHBOARD_PARAMS.has(key)) continue
    const allValues = params.getAll(key).filter((v) => v.length > 0)
    if (allValues.length === 1) {
      result[key] = allValues[0]
    } else if (allValues.length > 1) {
      result[key] = allValues
    }
  }

  return result
}

/**
 * Parses both clean canonical path slugs (`/apps/paprika-prod/orders-worker`,
 * `/insights/dashboards/service-overview?service=orders-worker`, `/insights/alerts/rule-payments-p95-slo`)
 * and legacy query-parameter URLs (`/?hostView=applications&app=paprika-prod%2Forders-worker`).
 */
export function parseHostLocation(pathname: string, search: string): HostRouteState {
  const base = createDefaultHostRoute()
  const params = new URLSearchParams(search)
  const segments = pathname
    .split("/")
    .filter((s) => s.length > 0)
    .map(safeDecodeSegment)

  const range = params.get("range") ?? undefined
  const refresh = params.get("refresh") ?? undefined
  const from = params.get("from") ?? undefined
  const to = params.get("to") ?? undefined
  const dashboardVars = parseDashboardVarsFromSearch(search)

  // 1. Clean path slugs
  if (segments[0] === "apps" || segments[0] === "applications") {
    if (segments.length >= 3) {
      const namespace = segments[1]
      const name = segments[2]
      const rawTab = segments[3] ?? params.get("tab")
      return {
        ...base,
        view: "applications",
        appRef: { namespace, name },
        appTab: isAppDetailTab(rawTab) ? rawTab : "overview",
      }
    }
    const queryApp = parseApplicationRef(params.get("app")) ?? null
    const rawTab = params.get("tab")
    return {
      ...base,
      view: "applications",
      appRef: queryApp,
      appTab: isAppDetailTab(rawTab) ? rawTab : "overview",
    }
  }

  if (segments[0] === "insights") {
    const sub = segments[1]
    if (sub === "dashboards" && segments[2]) {
      return {
        ...base,
        view: "workspace",
        dashboardId: segments[2],
        dashboardVars,
        range,
        refresh,
        from,
        to,
      }
    }
    if (sub === "alerts") {
      const alertId = segments[2] ?? params.get("alert") ?? null
      const alertApp = parseApplicationRef(params.get("app")) ?? null
      return {
        ...base,
        view: "workspace",
        workspacePanel: "alerts",
        alertId,
        alertApp,
      }
    }
    if (sub && isWorkspacePanel(sub)) {
      return {
        ...base,
        view: "workspace",
        workspacePanel: sub,
      }
    }
    // `/insights` or `/insights/?dashboard=...&vars=...`
    const dashId = params.get("dashboard")
    return {
      ...base,
      view: "workspace",
      dashboardId: dashId,
      dashboardVars,
      range,
      refresh,
      from,
      to,
    }
  }

  if (segments[0] === "charts") {
    return { ...base, view: "charts" }
  }
  if (segments[0] === "embed") {
    return { ...base, view: "embed" }
  }
  if (segments[0] === "integration") {
    return { ...base, view: "integration" }
  }

  // 2. Legacy query-parameter URLs (`/?hostView=applications&app=paprika-prod%2Forders-worker`)
  if (params.get("view") === "charts") {
    return { ...base, view: "charts" }
  }

  const hostView = params.get("hostView")
  if (hostView === "embed") return { ...base, view: "embed" }
  if (hostView === "integration") return { ...base, view: "integration" }

  if (hostView === "workspace" || params.has("dashboard") || params.get("example") === "1") {
    const rawPanel = params.get("panel")
    const workspacePanel = isWorkspacePanel(rawPanel) ? rawPanel : null
    return {
      ...base,
      view: "workspace",
      workspacePanel,
      dashboardId: params.get("dashboard"),
      dashboardVars,
      range,
      refresh,
      from,
      to,
      alertApp: workspacePanel === "alerts" ? parseApplicationRef(params.get("app")) ?? null : null,
      alertId: workspacePanel === "alerts" ? params.get("alert") ?? null : null,
    }
  }

  const legacyApp = parseApplicationRef(params.get("app")) ?? null
  const legacyTab = params.get("tab")
  return {
    ...base,
    view: "applications",
    appRef: legacyApp,
    appTab: isAppDetailTab(legacyTab) ? legacyTab : "overview",
  }
}

/**
 * Formats a `HostRouteState` into a clean, human-readable path slug URL.
 * Examples:
 *  - `/apps`
 *  - `/apps/paprika-prod/orders-worker`
 *  - `/apps/paprika-prod/orders-worker/alerts`
 *  - `/insights/dashboards/service-overview?service=orders-worker`
 *  - `/insights/alerts/rule-payments-p95-slo`
 *  - `/insights/events`
 *  - `/charts`, `/embed`, `/integration`
 */
export function buildHostHref(route: Partial<HostRouteState> & { view: HostViewId }): string {
  if (route.view === "charts") return "/charts"
  if (route.view === "embed") return "/embed"
  if (route.view === "integration") return "/integration"

  if (route.view === "applications") {
    if (!route.appRef) return "/apps"
    const ns = encodeURIComponent(route.appRef.namespace)
    const name = encodeURIComponent(route.appRef.name)
    const tab = route.appTab && route.appTab !== "overview" ? `/${encodeURIComponent(route.appTab)}` : ""
    return `/apps/${ns}/${name}${tab}`
  }

  // workspace (Insights)
  if (route.workspacePanel === "alerts") {
    const basePath = route.alertId
      ? `/insights/alerts/${encodeURIComponent(route.alertId)}`
      : "/insights/alerts"
    if (route.alertApp && !route.alertId) {
      return `${basePath}?app=${formatApplicationRef(route.alertApp)}`
    }
    return basePath
  }

  if (route.workspacePanel) {
    return `/insights/${encodeURIComponent(route.workspacePanel)}`
  }

  const basePath = route.dashboardId
    ? `/insights/dashboards/${encodeURIComponent(route.dashboardId)}`
    : "/insights"

  const params = new URLSearchParams()
  const vars = route.dashboardVars ?? {}
  for (const key of Object.keys(vars).sort()) {
    const value = vars[key]
    if (typeof value === "string" && value.length > 0) {
      params.set(key, value)
    } else if (Array.isArray(value)) {
      for (const item of value) {
        if (item.length > 0) params.append(key, item)
      }
    }
  }
  if (route.range) params.set("range", route.range)
  if (route.refresh) params.set("refresh", route.refresh)
  if (route.from && route.to) {
    params.set("from", route.from)
    params.set("to", route.to)
  }

  const qs = params.toString()
  return qs ? `${basePath}?${qs}` : basePath
}

/**
 * Translates a `HostRouteState` (with clean path slug & flat query variables) into the
 * official Insights `initialView` search string expected by `parseDashboardLink`
 * (e.g. `?dashboard=service-overview&vars=%7B%22service%22%3A%22orders-worker%22%7D`).
 */
export function routeToInsightsInitialView(route: HostRouteState): string {
  if (!route.dashboardId) return ""
  const params = new URLSearchParams()
  params.set("dashboard", route.dashboardId)

  const entries = Object.entries(route.dashboardVars).filter(([, v]) =>
    typeof v === "string" ? v.length > 0 : v.length > 0,
  )
  if (entries.length > 0) {
    const normalized: VariableValues = Object.fromEntries(
      entries.sort(([a], [b]) => a.localeCompare(b)),
    )
    params.set("vars", JSON.stringify(normalized))
  }
  if (route.from && route.to) {
    params.set("from", route.from)
    params.set("to", route.to)
  } else if (route.range) {
    params.set("range", route.range)
  }
  if (route.refresh !== undefined) {
    params.set("refresh", route.refresh)
  }
  return `?${params.toString()}`
}
