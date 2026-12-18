import type { AlertRule } from "./alerting"
import {
  alertRuleMatchesApplication,
  buildApplicationObservabilitySummary,
  formatApplicationRef,
  type ApplicationRef,
} from "./application-unification"
import {
  computeIncidentFocusWindow,
  resolveFocusVariablesForDashboard,
  type EventDashboardTarget,
} from "./incident-focus"
import type { Dashboard } from "./schema"
import type { ObservationWindow } from "./time-window"
import {
  getEventMappedDashboardIds,
  sortStoredEvents,
  type StoredEvent,
  type StoredEventDraft,
} from "./workspace-events"

const GENERIC_TAGS = new Set([
  "alert",
  "alert-rule",
  "incident",
  "info",
  "warning",
  "critical",
  "deploy",
  "release",
  "maintenance",
  "annotation",
  "prod",
  "staging",
  "dev",
  "config",
  "sync",
])

const STATE_PRIORITY: Record<AlertRule["state"], number> = {
  firing: 3,
  pending: 2,
  silenced: 1,
  normal: 0,
}

const TEMPORAL_WINDOW_MS = 60 * 60_000

export interface CorrelatedAlertDashboard extends EventDashboardTarget {
  panelId?: string
}

export interface CorrelatedAlertNode {
  rule: AlertRule
  score: number
  reasons: string[]
  isExplicit: boolean
  dashboards: CorrelatedAlertDashboard[]
}

export interface EventCorrelationNode {
  event: StoredEvent
  application?: ApplicationRef
  focusWindow?: ObservationWindow
  mappedDashboardIds: string[]
  dashboards: EventDashboardTarget[]
  correlatedAlerts: CorrelatedAlertNode[]
  firingAlertCount: number
  totalLinkedDashboards: number
}

function resolveAlertDashboards(
  rule: AlertRule,
  dashboards: readonly Dashboard[],
  fallbackApp?: ApplicationRef,
  fallbackService?: string,
): CorrelatedAlertDashboard[] {
  const seen = new Set<string>()
  const targets: CorrelatedAlertDashboard[] = []
  const app = rule.application ?? fallbackApp
  const service = rule.service ?? app?.name ?? fallbackService

  const pushDashboard = (dashboard: Dashboard, isExplicit: boolean, panelId?: string) => {
    if (seen.has(dashboard.id)) return
    seen.add(dashboard.id)
    targets.push({
      dashboard,
      variables: resolveFocusVariablesForDashboard(dashboard, { application: app, service }),
      isExplicit,
      ...(panelId ? { panelId } : {}),
    })
  }

  if (rule.dashboardId) {
    const primary = dashboards.find((d) => d.id === rule.dashboardId)
    if (primary) pushDashboard(primary, true, rule.dashboardPanelId)
  }

  if (app) {
    const summary = buildApplicationObservabilitySummary(app, dashboards, [], [])
    for (const bound of summary.dashboards) {
      if (targets.length >= 3) break
      pushDashboard(bound.dashboard, false)
    }
  }

  if (targets.length === 0 && dashboards.length > 0) {
    const fallback =
      dashboards.find((d) => d.id === "service-overview") ??
      dashboards.find((d) => (d.variables ?? []).some((v) => v.name === "service")) ??
      dashboards[0]
    if (fallback) pushDashboard(fallback, false)
  }

  return targets
}

function ruleOverlapsEventTime(event: StoredEvent, rule: AlertRule): boolean {
  const startMs = Date.parse(event.timestamp)
  if (!Number.isFinite(startMs)) return false
  const endMs = event.endTimestamp && Number.isFinite(Date.parse(event.endTimestamp))
    ? Math.max(startMs, Date.parse(event.endTimestamp))
    : startMs

  const candidates: number[] = []
  for (const iso of [rule.firingSince, rule.lastEvaluatedAt]) {
    if (!iso) continue
    const parsed = Date.parse(iso)
    if (Number.isFinite(parsed)) candidates.push(parsed)
  }
  for (const occ of rule.occurrences ?? []) {
    const seen = Date.parse(occ.lastSeenAt)
    if (Number.isFinite(seen)) candidates.push(seen)
  }

  return candidates.some(
    (ts) => ts >= startMs - TEMPORAL_WINDOW_MS && ts <= endMs + TEMPORAL_WINDOW_MS,
  )
}

export function correlateAlertsForEvent(
  event: StoredEvent,
  alertRules: readonly AlertRule[],
  dashboards: readonly Dashboard[],
  applications: readonly ApplicationRef[] = [],
): CorrelatedAlertNode[] {
  const service = event.service ?? event.application?.name
  const resolvedApp: ApplicationRef | undefined =
    event.application ??
    (service
      ? applications.find((a) => a.name.toLowerCase() === service.toLowerCase())
      : undefined)

  const mappedDashIds = new Set(getEventMappedDashboardIds(event))
  const explicitAlertIds = new Set(event.linkedAlertIds ?? [])
  if (event.id.startsWith("evt-alert-rule-")) {
    explicitAlertIds.add(event.id.slice("evt-alert-rule-".length))
  }

  const eventSpecificTags = new Set(
    event.tags
      .map((t) => t.trim().toLowerCase())
      .filter((t) => t.length > 1 && !GENERIC_TAGS.has(t)),
  )

  const matches: CorrelatedAlertNode[] = []

  for (const rule of alertRules) {
    let score = 0
    const reasons: string[] = []
    const isExplicit = explicitAlertIds.has(rule.id)

    if (isExplicit) {
      score += 100
      reasons.push("Pinned link")
    }

    if (resolvedApp && alertRuleMatchesApplication(rule, resolvedApp)) {
      score += 50
      reasons.push(`App ${formatApplicationRef(resolvedApp)}`)
    } else if (
      service &&
      (rule.service?.toLowerCase() === service.toLowerCase() ||
        rule.application?.name.toLowerCase() === service.toLowerCase())
    ) {
      score += 35
      reasons.push(`Service ${service}`)
    }

    if (rule.dashboardId && mappedDashIds.has(rule.dashboardId)) {
      score += 25
      const dash = dashboards.find((d) => d.id === rule.dashboardId)
      reasons.push(`Board ${dash?.title ?? rule.dashboardId}`)
    }

    const ruleTags = (rule.tags ?? [])
      .map((t) => t.trim().toLowerCase())
      .filter((t) => t.length > 1 && !GENERIC_TAGS.has(t))
    const sharedTags = ruleTags.filter((t) => eventSpecificTags.has(t))
    if (sharedTags.length > 0) {
      score += Math.min(30, sharedTags.length * 15)
      reasons.push(`#${sharedTags.slice(0, 2).join(", #")}`)
    }

    if (score >= 25 || isExplicit) {
      if (ruleOverlapsEventTime(event, rule)) {
        score += 20
        reasons.push("Window match")
      }
      matches.push({
        rule,
        score,
        reasons,
        isExplicit,
        dashboards: resolveAlertDashboards(rule, dashboards, resolvedApp, service),
      })
    }
  }

  return matches.sort((a, b) => {
    if (a.isExplicit !== b.isExplicit) return a.isExplicit ? -1 : 1
    if (STATE_PRIORITY[b.rule.state] !== STATE_PRIORITY[a.rule.state]) {
      return STATE_PRIORITY[b.rule.state] - STATE_PRIORITY[a.rule.state]
    }
    if (b.score !== a.score) return b.score - a.score
    return a.rule.name.localeCompare(b.rule.name)
  })
}

export function buildEventCorrelationTree(
  events: readonly StoredEvent[],
  alertRules: readonly AlertRule[],
  dashboards: readonly Dashboard[],
  applications: readonly ApplicationRef[] = [],
  nowMs = Date.now(),
): EventCorrelationNode[] {
  const sorted = sortStoredEvents(events)

  return sorted.map((event) => {
    const service = event.service ?? event.application?.name
    const application: ApplicationRef | undefined =
      event.application ??
      (service
        ? applications.find((a) => a.name.toLowerCase() === service.toLowerCase())
        : undefined)

    const mappedDashboardIds = getEventMappedDashboardIds(event)
    const seen = new Set<string>()
    const resolvedDashboards: EventDashboardTarget[] = []

    const addDash = (dashboard: Dashboard, isExplicit: boolean) => {
      if (seen.has(dashboard.id)) return
      seen.add(dashboard.id)
      resolvedDashboards.push({
        dashboard,
        variables: resolveFocusVariablesForDashboard(dashboard, { application, service }),
        isExplicit,
      })
    }

    for (const id of mappedDashboardIds) {
      const explicit = dashboards.find((d) => d.id === id)
      if (explicit) addDash(explicit, true)
    }

    if (application) {
      const summary = buildApplicationObservabilitySummary(application, dashboards, [], [])
      for (const bound of summary.dashboards) {
        addDash(bound.dashboard, false)
      }
    }

    if (resolvedDashboards.length === 0 && dashboards.length > 0) {
      const fallback =
        dashboards.find((d) => d.id === "service-overview") ??
        dashboards.find((d) => (d.variables ?? []).some((v) => v.name === "service")) ??
        dashboards[0]
      if (fallback) addDash(fallback, false)
    }

    const correlatedAlerts = correlateAlertsForEvent(event, alertRules, dashboards, applications)
    const uniqueDashIds = new Set<string>(resolvedDashboards.map((d) => d.dashboard.id))
    for (const alert of correlatedAlerts) {
      for (const d of alert.dashboards) uniqueDashIds.add(d.dashboard.id)
    }

    return {
      event,
      application,
      focusWindow: computeIncidentFocusWindow(event.timestamp, event.endTimestamp, nowMs),
      mappedDashboardIds,
      dashboards: resolvedDashboards,
      correlatedAlerts,
      firingAlertCount: correlatedAlerts.filter((a) => a.rule.state === "firing").length,
      totalLinkedDashboards: uniqueDashIds.size,
    }
  })
}

export function toggleEventDashboardMapping(
  event: StoredEvent,
  dashboardId: string,
): StoredEventDraft {
  const current = getEventMappedDashboardIds(event)
  const exists = current.includes(dashboardId)
  const next = exists
    ? current.filter((id) => id !== dashboardId)
    : [...current, dashboardId]
  return {
    id: event.id,
    title: event.title,
    description: event.description,
    category: event.category,
    severity: event.severity,
    timestamp: event.timestamp,
    endTimestamp: event.endTimestamp,
    tags: event.tags,
    dashboardId: next[0],
    dashboardIds: next,
    linkedAlertIds: event.linkedAlertIds,
    application: event.application,
    service: event.service,
    author: event.author,
    source: event.source,
  }
}

export function toggleEventAlertLink(
  event: StoredEvent,
  alertRuleId: string,
): StoredEventDraft {
  const current = event.linkedAlertIds ?? []
  const exists = current.includes(alertRuleId)
  const next = exists
    ? current.filter((id) => id !== alertRuleId)
    : [...current, alertRuleId]
  return {
    id: event.id,
    title: event.title,
    description: event.description,
    category: event.category,
    severity: event.severity,
    timestamp: event.timestamp,
    endTimestamp: event.endTimestamp,
    tags: event.tags,
    dashboardId: event.dashboardId,
    dashboardIds: event.dashboardIds,
    linkedAlertIds: next,
    application: event.application,
    service: event.service,
    author: event.author,
    source: event.source,
  }
}
