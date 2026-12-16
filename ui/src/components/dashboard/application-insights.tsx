"use client"

import Link from "next/link"
import { useApplicationAlerts, useApplicationDashboards, type ApplicationAlertRule } from "@/lib/insights-coverage"
import { insightsAlertsHref, insightsDashboardHref } from "@/lib/insights-link"
// The widget is a frame of the Insights page, so the console imports no Insights code to show it.
import { ApplicationInsightsWidget } from "./application-insights-widget"

/** The header link to the most specific Insights dashboard covering the application. Renders nothing when none does. */
export function ApplicationMetricsLink({ namespace, name }: { namespace: string; name: string }) {
  const query = useApplicationDashboards(namespace, name)
  const top = query.data?.[0]
  if (!top) return null
  return (
    <Link
      href={insightsDashboardHref(top.id, top.variables)}
      className="inline-flex h-[30px] items-center border border-rule bg-card px-3 font-cond text-label font-semibold no-underline hover:bg-inset"
    >
      Open metrics
    </Link>
  )
}

/** Header shortcut to Insights Alerts for this application, surfacing live firing count when active. */
export function ApplicationAlertsLink({ namespace, name }: { namespace: string; name: string }) {
  const query = useApplicationAlerts(namespace, name)
  const rules = query.data ?? []
  if (rules.length === 0) return null
  const firing = rules.filter((r) => r.enabled && r.state === "firing")
  const hasCritical = firing.some((r) => r.severity === "critical")
  const toneClass =
    firing.length > 0
      ? hasCritical
        ? "border-status-failed-line bg-status-failed-fill text-status-failed-text hover:opacity-90"
        : "border-status-degraded-line bg-status-degraded-fill text-status-degraded-text hover:opacity-90"
      : "border-rule bg-card text-foreground hover:bg-inset"
  const label =
    firing.length > 0
      ? `Alerts · ${firing.length} firing`
      : `Alerts (${rules.length})`
  return (
    <Link
      href={insightsAlertsHref({ namespace, name })}
      className={`inline-flex h-[30px] items-center gap-1.5 border px-3 font-cond text-label font-semibold no-underline ${toneClass}`}
    >
      {label}
    </Link>
  )
}

function formatAlertReading(rule: ApplicationAlertRule): string {
  const unit = rule.unit ? ` ${rule.unit}` : ""
  const threshold = `${rule.operator} ${rule.threshold}${unit}`
  if (typeof rule.lastValue === "number" && Number.isFinite(rule.lastValue)) {
    return `${Number(rule.lastValue.toFixed(2))}${unit} (threshold ${threshold})`
  }
  return `threshold ${threshold}`
}

function alertBadgeClass(rule: ApplicationAlertRule): string {
  if (rule.state === "firing") {
    return rule.severity === "critical"
      ? "border-status-failed-line bg-status-failed-fill text-status-failed-text"
      : "border-status-degraded-line bg-status-degraded-fill text-status-degraded-text"
  }
  if (rule.state === "pending" || rule.state === "silenced") {
    return "border-status-degraded-line bg-status-degraded-fill text-status-degraded-text"
  }
  return "border-status-healthy-line bg-status-healthy-fill text-status-healthy-text"
}

/** The Health tab's live correlated Insights alerts for this application, linking directly to Alert Detail and Dashboard. */
export function ApplicationAlertsSection({ namespace, name }: { namespace: string; name: string }) {
  const query = useApplicationAlerts(namespace, name)
  const rules = query.data ?? []
  if (rules.length === 0) return null
  const firingCount = rules.filter((r) => r.enabled && r.state === "firing").length

  return (
    <section
      aria-labelledby="application-alerts-heading"
      data-testid="application-alerts"
      className="border border-rule bg-card p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 id="application-alerts-heading" className="font-cond text-label font-semibold">
            Alerts for this application
          </h3>
          <p className="mt-0.5 text-note text-muted-foreground">
            {firingCount > 0
              ? `${firingCount} firing of ${rules.length} correlated alert ${rules.length === 1 ? "rule" : "rules"}. Open an alert to inspect occurrences, runbook, and dashboard.`
              : `${rules.length} correlated alert ${rules.length === 1 ? "rule" : "rules"} monitoring this application.`}
          </p>
        </div>
        <Link
          href={insightsAlertsHref({ namespace, name })}
          className="inline-flex h-[28px] items-center border border-rule bg-inset px-2.5 font-cond text-label font-semibold no-underline hover:bg-card"
        >
          Open all alerts →
        </Link>
      </div>

      <ul className="mt-3 divide-y divide-rule-soft border-t border-rule-soft">
        {rules.map((rule) => (
          <li key={rule.id} className="flex flex-wrap items-start justify-between gap-3 py-2.5">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <span
                  className={`inline-flex items-center border px-1.5 py-0.5 font-mono text-[11px] font-semibold uppercase ${alertBadgeClass(rule)}`}
                >
                  {rule.state === "normal" ? "healthy" : rule.state}
                </span>
                <span className="font-mono text-meta uppercase text-muted-foreground">
                  {rule.severity}
                </span>
                <Link
                  href={insightsAlertsHref({ namespace, name }, rule.id)}
                  className="font-cond text-label font-semibold hover:underline"
                >
                  {rule.name}
                </Link>
              </div>
              <p className="mt-1 font-mono text-meta text-muted-foreground">
                {formatAlertReading(rule)}
              </p>
              {rule.runbookSteps && rule.runbookSteps.length > 0 && rule.state === "firing" ? (
                <p className="mt-1 text-note text-muted-foreground">
                  Next step: {rule.runbookSteps[0]}
                </p>
              ) : null}
            </div>
            <div className="flex flex-none flex-wrap items-center gap-1.5">
              <Link
                href={insightsAlertsHref({ namespace, name }, rule.id)}
                className="inline-flex h-[26px] items-center border border-rule bg-card px-2 font-cond text-meta font-semibold no-underline hover:bg-inset"
              >
                Inspect alert
              </Link>
              {rule.dashboardId ? (
                <Link
                  href={insightsDashboardHref(rule.dashboardId, { service: name, namespace })}
                  className="inline-flex h-[26px] items-center border border-rule bg-inset px-2 font-cond text-meta font-semibold no-underline hover:bg-card"
                >
                  Dashboard{rule.dashboardPanelId ? ` #${rule.dashboardPanelId}` : ""}
                </Link>
              ) : null}
            </div>
          </li>
        ))}
      </ul>
    </section>
  )
}

/** The Health tab's list of dashboards covering the application. An unhealthy application names the first one to check. */
export function ApplicationDashboards({ namespace, name, unhealthy }: { namespace: string; name: string; unhealthy: boolean }) {
  const query = useApplicationDashboards(namespace, name)
  const dashboards = query.data ?? []
  const top = dashboards[0]
  if (!top) return null
  return (
    <section aria-labelledby="application-dashboards-heading" className="mb-6 border border-rule bg-card p-4">
      <h3 id="application-dashboards-heading" className="font-cond text-label font-semibold">
        Dashboards for this application
      </h3>
      {unhealthy ? (
        <p className="mt-2 text-sm">
          Check its metrics:{" "}
          <Link href={insightsDashboardHref(top.id, top.variables)} className="underline">
            {top.title}
          </Link>
        </p>
      ) : null}
      {top.summaryWidgetId ? (
        <div className="mt-3">
          <ApplicationInsightsWidget
            dashboardId={top.id}
            widgetId={top.summaryWidgetId}
            variables={top.variables}
            rows={top.summaryWidgetRows}
            title={top.title}
            href={insightsDashboardHref(top.id, top.variables)}
          />
        </div>
      ) : null}
      <ul className="mt-2 space-y-1 text-sm">
        {dashboards.map((dashboard) => (
          <li key={dashboard.id}>
            <Link href={insightsDashboardHref(dashboard.id, dashboard.variables)} className="underline">
              {dashboard.title}
            </Link>
            {dashboard.folder ? <span className="ml-2 text-muted-foreground">{dashboard.folder}</span> : null}
          </li>
        ))}
      </ul>
    </section>
  )
}
