import { useQuery } from "@tanstack/react-query"
import { sessionFetch } from "./session-request"

/** One dashboard that covers an application, as GET /api/insights/application-dashboards returns it. */
export type ApplicationDashboard = {
  id: string
  title: string
  folder?: string
  variables: Record<string, string>
  summaryWidgetId?: string
  /** The summary widget's saved height in dashboard grid rows. */
  summaryWidgetRows?: number
  specificity: number
}

type ApplicationDashboardList = {
  dashboards?: ApplicationDashboard[]
  truncated?: boolean
}

export function applicationDashboardsURL(namespace: string, name: string): string {
  return `/api/insights/application-dashboards?${new URLSearchParams({ namespace, name })}`
}

/** The dashboards covering an application, most specific first. Insights off, a denied read or a failure gives none. */
export async function fetchApplicationDashboards(namespace: string, name: string, signal?: AbortSignal): Promise<ApplicationDashboard[]> {
  const response = await sessionFetch(applicationDashboardsURL(namespace, name), { signal }, true)
  if (!response.ok) return []
  const body = (await response.json()) as ApplicationDashboardList
  return body.dashboards ?? []
}

export function useApplicationDashboards(namespace: string, name: string) {
  return useQuery({
    queryKey: ["insights", "application-dashboards", namespace, name],
    queryFn: ({ signal }) => fetchApplicationDashboards(namespace, name, signal),
    enabled: namespace !== "" && name !== "",
    retry: false,
    staleTime: 60_000,
  })
}

/** Subset of an Insights AlertRule needed by the Application header and Health tab. */
export type ApplicationAlertRule = {
  id: string
  name: string
  description?: string
  state: "normal" | "pending" | "firing" | "silenced"
  severity: "info" | "warning" | "critical"
  enabled: boolean
  operator: string
  threshold: number
  unit?: string
  lastValue?: number
  firingSince?: string
  lastEvaluatedAt?: string
  application?: { namespace: string; name: string }
  service?: string
  dashboardId?: string
  dashboardPanelId?: string
  runbookSteps?: string[]
}

type AlertRuleListResponse = {
  rules?: ApplicationAlertRule[]
}

const ALERT_STATE_PRIORITY: Record<ApplicationAlertRule["state"], number> = {
  firing: 3,
  pending: 2,
  silenced: 1,
  normal: 0,
}

const ALERT_SEVERITY_PRIORITY: Record<ApplicationAlertRule["severity"], number> = {
  critical: 2,
  warning: 1,
  info: 0,
}

function alertMatchesApp(rule: ApplicationAlertRule, namespace: string, name: string): boolean {
  if (rule.application) {
    return (
      rule.application.namespace.toLowerCase() === namespace.toLowerCase() &&
      rule.application.name.toLowerCase() === name.toLowerCase()
    )
  }
  return Boolean(rule.service && rule.service.trim().toLowerCase() === name.toLowerCase())
}

/** Insights alert rules correlated with an application, worst state first. Returns empty when Insights is off. */
export async function fetchApplicationAlerts(
  namespace: string,
  name: string,
  signal?: AbortSignal,
): Promise<ApplicationAlertRule[]> {
  const response = await sessionFetch("/api/insights/alert-rules", { signal }, true)
  if (!response.ok) return []
  const body = (await response.json()) as AlertRuleListResponse
  const matched = (body.rules ?? []).filter((rule) => alertMatchesApp(rule, namespace, name))
  return matched.sort((a, b) => {
    const stateDiff = (ALERT_STATE_PRIORITY[b.state] ?? 0) - (ALERT_STATE_PRIORITY[a.state] ?? 0)
    if (stateDiff !== 0) return stateDiff
    const sevDiff = (ALERT_SEVERITY_PRIORITY[b.severity] ?? 0) - (ALERT_SEVERITY_PRIORITY[a.severity] ?? 0)
    if (sevDiff !== 0) return sevDiff
    return a.name.localeCompare(b.name)
  })
}

export type FiringAlerts = { firing: number; critical: number }

/**
 * How many alert rules fire right now, across every application. Silenced and
 * switched-off rules don't count. A failed read throws, so that nothing can take
 * it for "none firing".
 */
export async function fetchFiringAlerts(signal?: AbortSignal): Promise<FiringAlerts> {
  const response = await sessionFetch("/api/insights/alert-rules", { signal }, { replaySafe: true, redirectOnUnauthorized: false })
  if (!response.ok) throw new Error(`Alert rules answered ${response.status}`)
  const { rules = [] } = (await response.json()) as AlertRuleListResponse
  const firing = rules.filter((rule) => rule.enabled && rule.state === "firing")
  return { firing: firing.length, critical: firing.filter((rule) => rule.severity === "critical").length }
}

export function useApplicationAlerts(namespace: string, name: string) {
  return useQuery({
    queryKey: ["insights", "application-alerts", namespace, name],
    queryFn: ({ signal }) => fetchApplicationAlerts(namespace, name, signal),
    enabled: namespace !== "" && name !== "",
    retry: false,
    staleTime: 15_000,
    refetchInterval: 15_000,
  })
}
