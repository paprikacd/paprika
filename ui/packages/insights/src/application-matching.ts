import type { Dashboard, DashboardCoverage } from "./schema"
import type { AlertRule } from "./alerting"
import { alertRulesToChartEvents } from "./alert-events-bridge"
import { sortStoredEvents, type StoredEvent } from "./workspace-events-core"
import type { VariableValues } from "./drilldown"

/** Canonical reference to a Paprika Kubernetes Application (`namespace/name`). */
export interface ApplicationRef {
  namespace: string
  name: string
}

export type ApplicationHealthState = "Healthy" | "Degraded" | "Progressing" | "Failed" | "Unknown"
export type ApplicationSyncState = "Synced" | "OutOfSync" | "Unknown"
export type LifecyclePhaseStatusState = "succeeded" | "running" | "blocked" | "failed" | "pending"

export interface ApplicationLifecyclePhase {
  id: "source" | "build" | "test" | "render" | "deploy" | "verify"
  label: string
  state: LifecyclePhaseStatusState
  duration: string
  detail: string
}

export interface ApplicationResourceItem {
  kind: "Deployment" | "Service" | "HorizontalPodAutoscaler" | "StatefulSet" | "Ingress" | "ConfigMap" | "PodDisruptionBudget"
  name: string
  namespace: string
  health: ApplicationHealthState
  syncStatus: ApplicationSyncState
  ready?: number
  total?: number
  message?: string
}

export interface ApplicationHealthCheck {
  name: string
  kind: "HTTP" | "CEL"
  target: string
  interval: string
  status: ApplicationHealthState
  latencyMs: number
  httpStatus?: number
  message: string
}

export interface ApplicationReleaseItem {
  name: string
  revision: string
  phase: "Complete" | "Canarying" | "Verifying" | "RolledBack" | "Superseded"
  pipeline: string
  target: string
  createdAt: string
  policiesPassed: number
  policiesTotal: number
  summary: string
}

export interface PaprikaApplicationSummary {
  namespace: string
  name: string
  project: string
  phase: string
  health: ApplicationHealthState
  sync: ApplicationSyncState
  outOfSync: number
  currentStage: string
  strategy: string
  revision: string
  releaseRef: string
  owner: string
  onCall: string
  tier?: 1 | 2 | 3
  sourceType: "git" | "oci" | "helm"
  sourceRepo: string
  sourcePath: string
  cluster: string
  /** The goal and how it stands, in percent, only when a source reports them. */
  sloTarget?: number
  sloActual?: number
  lifecycle: ApplicationLifecyclePhase[]
  resources: ApplicationResourceItem[]
  healthChecks: ApplicationHealthCheck[]
  releases: ApplicationReleaseItem[]
}

export function formatApplicationRef(ref: ApplicationRef): string {
  return `${ref.namespace}/${ref.name}`
}

export function parseApplicationRef(value: string | undefined | null): ApplicationRef | undefined {
  if (!value) return undefined
  const trimmed = value.trim()
  const slash = trimmed.indexOf("/")
  if (slash <= 0 || slash >= trimmed.length - 1) return undefined
  const namespace = trimmed.slice(0, slash).trim()
  const name = trimmed.slice(slash + 1).trim()
  if (!namespace || !name) return undefined
  return { namespace, name }
}

export function sameApplicationRef(a?: ApplicationRef | null, b?: ApplicationRef | null): boolean {
  if (!a || !b) return false
  return a.namespace.toLowerCase() === b.namespace.toLowerCase() && a.name.toLowerCase() === b.name.toLowerCase()
}

export function dashboardMatchesApplication(
  dashboard: Pick<Dashboard, "covers">,
  app: ApplicationRef,
): boolean {
  const entries = dashboard.covers?.applications
  if (!entries || entries.length === 0) return false
  return entries.some((entry) => {
    const nsMatch = !entry.namespace || entry.namespace.toLowerCase() === app.namespace.toLowerCase()
    const nameMatch = !entry.name || entry.name.toLowerCase() === app.name.toLowerCase()
    return nsMatch && nameMatch
  })
}

export function resolveDashboardVariablesForApplication(
  dashboard: Pick<Dashboard, "covers" | "variables">,
  app: ApplicationRef,
): Record<string, string> {
  const result: Record<string, string> = {}
  const mapping = dashboard.covers?.variables
  if (mapping) {
    for (const [varName, sourceField] of Object.entries(mapping)) {
      result[varName] = sourceField === "namespace" ? app.namespace : app.name
    }
  }
  return result
}

export function buildDashboardVariableSearch(variables: Record<string, string>): string {
  const entries = Object.entries(variables)
    .filter(([, value]) => Boolean(value))
    .sort(([left], [right]) => left.localeCompare(right))
  if (entries.length === 0) return ""
  const params = new URLSearchParams()
  params.set("vars", JSON.stringify(Object.fromEntries(entries)))
  return params.toString()
}

export function resolveApplicationsForDashboard(
  dashboard: Pick<Dashboard, "covers" | "variables">,
  applications: readonly ApplicationRef[],
  variableValues?: VariableValues,
): ApplicationRef[] {
  const matched = applications.filter((app) => dashboardMatchesApplication(dashboard, app))
  if (matched.length <= 1 || !variableValues || !dashboard.covers?.variables) return matched

  const activeNameVar = Object.entries(dashboard.covers.variables).find(([, target]) => target === "name")?.[0]
  const activeNsVar = Object.entries(dashboard.covers.variables).find(([, target]) => target === "namespace")?.[0]
  const activeNameRaw = activeNameVar ? variableValues[activeNameVar] : undefined
  const activeNsRaw = activeNsVar ? variableValues[activeNsVar] : undefined
  const activeName = typeof activeNameRaw === "string" ? activeNameRaw : Array.isArray(activeNameRaw) ? activeNameRaw[0] : undefined
  const activeNs = typeof activeNsRaw === "string" ? activeNsRaw : Array.isArray(activeNsRaw) ? activeNsRaw[0] : undefined

  if (!activeName && !activeNs) return matched
  return [...matched].sort((a, b) => {
    const score = (item: ApplicationRef) =>
      (activeName && item.name.toLowerCase() === activeName.toLowerCase() ? 2 : 0) +
      (activeNs && item.namespace.toLowerCase() === activeNs.toLowerCase() ? 1 : 0)
    return score(b) - score(a)
  })
}

export function alertRuleMatchesApplication(
  rule: Pick<AlertRule, "application" | "service">,
  app: ApplicationRef,
): boolean {
  if (rule.application) {
    return sameApplicationRef(rule.application, app)
  }
  if (!rule.service) return false
  return rule.service.trim().toLowerCase() === app.name.toLowerCase()
}

export function eventMatchesApplication(
  event: Pick<StoredEvent, "application" | "service">,
  app: ApplicationRef,
): boolean {
  if (event.application) {
    return sameApplicationRef(event.application, app)
  }
  if (!event.service) return false
  return event.service.trim().toLowerCase() === app.name.toLowerCase()
}

export interface BoundDashboardSummary {
  dashboard: Dashboard
  variables: Record<string, string>
  variableSearch: string
  summaryWidgetId: string
  summaryWidgetTitle: string
}

export interface ApplicationObservabilitySummary {
  application: ApplicationRef
  dashboards: BoundDashboardSummary[]
  alerts: AlertRule[]
  firingAlerts: AlertRule[]
  pendingAlerts: AlertRule[]
  silencedAlerts: AlertRule[]
  healthyAlerts: AlertRule[]
  events: StoredEvent[]
}

export function buildApplicationObservabilitySummary(
  app: ApplicationRef,
  dashboards: readonly Dashboard[],
  alertRules: readonly AlertRule[],
  events: readonly StoredEvent[],
): ApplicationObservabilitySummary {
  const matchedDashboards: BoundDashboardSummary[] = dashboards
    .filter((d) => dashboardMatchesApplication(d, app))
    .map((dashboard) => {
      const variables = resolveDashboardVariablesForApplication(dashboard, app)
      const explicitSummaryId = dashboard.covers?.summaryWidget
      const summaryWidget =
        (explicitSummaryId ? dashboard.widgets.find((w) => w.id === explicitSummaryId) : undefined) ??
        dashboard.widgets.find((w) => w.type === "timeseries") ??
        dashboard.widgets[0]
      return {
        dashboard,
        variables,
        variableSearch: buildDashboardVariableSearch(variables),
        summaryWidgetId: summaryWidget?.id ?? "",
        summaryWidgetTitle: summaryWidget?.title ?? dashboard.title,
      }
    })

  const matchedAlerts = alertRules.filter((rule) => alertRuleMatchesApplication(rule, app))
  const firingAlerts = matchedAlerts.filter((r) => r.enabled && r.state === "firing")
  const pendingAlerts = matchedAlerts.filter((r) => r.enabled && r.state === "pending")
  const silencedAlerts = matchedAlerts.filter((r) => r.state === "silenced")
  const healthyAlerts = matchedAlerts.filter((r) => r.enabled && r.state === "normal")

  const directEvents = events.filter((event) => eventMatchesApplication(event, app))
  const alertEvents = alertRulesToChartEvents(matchedAlerts)
  const dedup = new Map<string, StoredEvent>()
  for (const evt of [...directEvents, ...alertEvents]) {
    if (!dedup.has(evt.id)) dedup.set(evt.id, evt)
  }

  return {
    application: app,
    dashboards: matchedDashboards,
    alerts: matchedAlerts,
    firingAlerts,
    pendingAlerts,
    silencedAlerts,
    healthyAlerts,
    events: sortStoredEvents([...dedup.values()]),
  }
}

export function attachApplicationCoverage(dashboard: Dashboard, app: ApplicationRef): Dashboard {
  if (dashboardMatchesApplication(dashboard, app)) return dashboard
  const existing = dashboard.covers
  const nextApplications = [
    ...(existing?.applications ?? []),
    { namespace: app.namespace, name: app.name },
  ].slice(0, 16)

  const nextVariables: Record<string, "namespace" | "name"> = { ...(existing?.variables ?? {}) }
  if (dashboard.variables) {
    for (const variable of dashboard.variables) {
      if (variable.name in nextVariables) continue
      if (variable.name === "service" || variable.name === "app" || variable.name === "application") {
        nextVariables[variable.name] = "name"
      } else if (variable.name === "namespace") {
        nextVariables[variable.name] = "namespace"
      }
    }
  }

  const summaryWidget =
    existing?.summaryWidget ??
    dashboard.widgets.find((w) => w.type === "timeseries")?.id ??
    dashboard.widgets[0]?.id

  const covers: DashboardCoverage = {
    applications: nextApplications,
    ...(Object.keys(nextVariables).length > 0 ? { variables: nextVariables } : {}),
    ...(summaryWidget ? { summaryWidget } : {}),
  }

  return {
    ...dashboard,
    covers,
  }
}
