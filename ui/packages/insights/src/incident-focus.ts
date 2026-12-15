import type { RecordedEvent } from "./annotation-events"
import type { AlertRule } from "./alerting"
import {
  alertRuleMatchesApplication,
  buildApplicationObservabilitySummary,
  buildDashboardVariableSearch,
  resolveDashboardVariablesForApplication,
  type ApplicationRef,
} from "./application-matching"
import type { DashboardNavigation } from "./drilldown"
import type { Dashboard } from "./schema"
import type { ObservationWindow } from "./time-window"
import type { StoredEvent } from "./workspace-events-core"

export interface FocusableEventLike {
  id?: string
  timestamp: string
  endTimestamp?: string
  category?: string
  severity?: string
  description?: string
  service?: string
  dashboardId?: string
  dashboardIds?: readonly string[]
  linkedAlertIds?: readonly string[]
  application?: ApplicationRef
  title?: string
  label?: string
  tags?: readonly string[]
  alertRuleId?: string
  source?: StoredEvent["source"]
  author?: string
}

export interface EventDashboardTarget {
  dashboard: Dashboard
  variables: Record<string, string>
  isExplicit: boolean
}

export interface ResolvedEventContext {
  title: string
  application?: ApplicationRef
  service?: string
  focusWindow?: ObservationWindow
  dashboards: EventDashboardTarget[]
  primaryDashboard?: EventDashboardTarget
  relatedAlerts: AlertRule[]
}

const MIN_POINT_PAD_MS = 15 * 60_000
const MIN_RANGE_PAD_MS = 10 * 60_000
const MAX_PAD_MS = 45 * 60_000

/**
 * Computes a focused observation window centered around an event, incident interval, or alert timestamp.
 */
export function computeIncidentFocusWindow(
  timestampIso?: string,
  endTimestampIso?: string,
  nowMs = Date.now(),
): ObservationWindow | undefined {
  if (!timestampIso) return undefined
  const startMs = Date.parse(timestampIso)
  if (!Number.isFinite(startMs) || startMs <= 0) return undefined
  const parsedEnd = endTimestampIso ? Date.parse(endTimestampIso) : NaN
  const hasInterval = Number.isFinite(parsedEnd) && parsedEnd > startMs
  const endMs = hasInterval ? parsedEnd : startMs
  const duration = endMs - startMs
  const pad = hasInterval
    ? Math.min(MAX_PAD_MS, Math.max(MIN_RANGE_PAD_MS, Math.round(duration * 1.5)))
    : MIN_POINT_PAD_MS

  const windowEnd = Math.min(nowMs, endMs + pad)
  const windowStart = Math.min(startMs - pad, windowEnd - MIN_POINT_PAD_MS)
  if (windowEnd <= windowStart) {
    return { start: startMs - MIN_POINT_PAD_MS, end: startMs + MIN_POINT_PAD_MS }
  }
  return { start: Math.floor(windowStart), end: Math.ceil(windowEnd) }
}

/**
 * Resolves declared dashboard variables for a focus navigation from an alert, incident, or event.
 */
export function resolveFocusVariablesForDashboard(
  dashboard: Dashboard,
  options: {
    application?: ApplicationRef
    service?: string
    extraVariables?: Record<string, string>
  },
): Record<string, string> {
  const vars: Record<string, string> = options.application
    ? resolveDashboardVariablesForApplication(dashboard, options.application)
    : {}

  const declaredNames = new Set((dashboard.variables ?? []).map((v) => v.name))

  if (options.service) {
    if (declaredNames.has("service") && !vars.service) {
      vars.service = options.service
    }
    if (declaredNames.has("workload") && !vars.workload) {
      vars.workload = options.service
    }
    if (declaredNames.has("app") && !vars.app) {
      vars.app = options.service
    }
  }

  if (options.extraVariables) {
    for (const [key, val] of Object.entries(options.extraVariables)) {
      if (!val || !declaredNames.has(key)) continue
      vars[key] = val
    }
  }

  return vars
}

/**
 * Builds a complete DashboardViewState with both matching variables AND focused customTimeRange (`from`/`to`).
 */
export function buildFocusedDashboardViewState(
  dashboard: Dashboard,
  options: {
    application?: ApplicationRef
    service?: string
    extraVariables?: Record<string, string>
    window?: ObservationWindow
  } = {},
): DashboardNavigation {
  const variables = resolveFocusVariablesForDashboard(dashboard, options)
  return {
    dashboardId: dashboard.id,
    ...(Object.keys(variables).length > 0 ? { variables } : {}),
    ...(options.window
      ? {
          customTimeRange: {
            from: new Date(options.window.start).toISOString(),
            to: new Date(options.window.end).toISOString(),
          },
        }
      : {}),
  }
}

/**
 * Encodes variables + optional focused window (`from`/`to`) into a URL search string (without leading `?`).
 */
export function buildFocusedDashboardSearch(
  variables: Record<string, string>,
  window?: ObservationWindow,
): string {
  const params = new URLSearchParams(buildDashboardVariableSearch(variables))
  if (window) {
    params.set("from", new Date(window.start).toISOString())
    params.set("to", new Date(window.end).toISOString())
  }
  return params.toString()
}

/**
 * Formats a concise human-readable time span label for incident/alert focus buttons (e.g. `05:23–05:53`).
 */
export function formatFocusWindowShort(window?: ObservationWindow, timeZone?: string): string | undefined {
  if (!window) return undefined
  try {
    const fmt = new Intl.DateTimeFormat(undefined, {
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
      ...(timeZone ? { timeZone } : {}),
    })
    return `${fmt.format(new Date(window.start))}–${fmt.format(new Date(window.end))}`
  } catch {
    return undefined
  }
}

/**
 * Resolves all associated dashboards, application, focus window, and correlated alert rules for any StoredEvent or RecordedEvent.
 */
export function resolveEventTargets(
  event: FocusableEventLike | RecordedEvent,
  dashboards: readonly Dashboard[],
  alertRules: readonly AlertRule[] = [],
  applications: readonly ApplicationRef[] = [],
  nowMs = Date.now(),
): ResolvedEventContext {
  const title = ("title" in event && event.title) || ("label" in event && event.label) || "Event"
  const service = event.service ?? event.application?.name
  const application: ApplicationRef | undefined =
    event.application ??
    (service
      ? applications.find((app) => app.name.toLowerCase() === service.toLowerCase())
      : undefined)

  const focusWindow = computeIncidentFocusWindow(event.timestamp, event.endTimestamp, nowMs)

  const seen = new Set<string>()
  const targets: EventDashboardTarget[] = []

  const addTarget = (dashboard: Dashboard, isExplicit: boolean) => {
    if (seen.has(dashboard.id)) return
    seen.add(dashboard.id)
    targets.push({
      dashboard,
      variables: resolveFocusVariablesForDashboard(dashboard, { application, service }),
      isExplicit,
    })
  }

  // 1. Explicit dashboardId / dashboardIds on the event always come first
  const explicitIds = new Set<string>()
  if (event.dashboardId) explicitIds.add(event.dashboardId)
  if ("dashboardIds" in event && Array.isArray(event.dashboardIds)) {
    for (const id of event.dashboardIds) {
      if (id) explicitIds.add(id)
    }
  }
  for (const id of explicitIds) {
    const explicit = dashboards.find((d) => d.id === id)
    if (explicit) addTarget(explicit, true)
  }

  // 2. Dashboards bound to the resolved Paprika Application
  if (application) {
    const summary = buildApplicationObservabilitySummary(application, dashboards, [], [])
    for (const bound of summary.dashboards) {
      addTarget(bound.dashboard, false)
    }
  }

  // 3. Fallback: Service overview or first dashboard accepting `service`
  if (targets.length === 0 && dashboards.length > 0) {
    const serviceOverview =
      dashboards.find((d) => d.id === "service-overview") ??
      dashboards.find((d) => (d.variables ?? []).some((v) => v.name === "service")) ??
      dashboards[0]
    if (serviceOverview) addTarget(serviceOverview, false)
  }

  // Correlated alert rules (explicit alertRuleId first, then app/service match)
  const explicitAlertId =
    ("alertRuleId" in event ? event.alertRuleId : undefined) ??
    (event.id?.startsWith("evt-alert-rule-") ? event.id.slice("evt-alert-rule-".length) : undefined)

  const matchedAlerts: AlertRule[] = []
  const seenAlerts = new Set<string>()
  if (explicitAlertId) {
    const exact = alertRules.find((r) => r.id === explicitAlertId)
    if (exact) {
      seenAlerts.add(exact.id)
      matchedAlerts.push(exact)
    }
  }
  for (const rule of alertRules) {
    if (seenAlerts.has(rule.id)) continue
    const byApp = application ? alertRuleMatchesApplication(rule, application) : false
    const byService = Boolean(
      service && (rule.service?.toLowerCase() === service.toLowerCase() || rule.application?.name.toLowerCase() === service.toLowerCase()),
    )
    if (byApp || byService) {
      seenAlerts.add(rule.id)
      matchedAlerts.push(rule)
    }
  }

  return {
    title,
    application,
    service,
    focusWindow,
    dashboards: targets,
    primaryDashboard: targets[0],
    relatedAlerts: matchedAlerts,
  }
}
