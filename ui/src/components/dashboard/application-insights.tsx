"use client"

import Link from "next/link"

import { Section } from "@/components/line/section"
import { consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"
import { useApplicationAlerts, useApplicationDashboards, type ApplicationAlertRule } from "@/lib/insights-coverage"
import { insightsAlertsHref, insightsDashboardHref } from "@/lib/insights-link"
// The widget is a frame of the Insights page, so the console imports no Insights code to show it.
import { ApplicationInsightsWidget } from "./application-insights-widget"
import { Row, TEXT_LINK, counted } from "./application-parts"

/** The header link to the most specific Insights dashboard covering the application. Renders nothing when none does. */
export function ApplicationMetricsLink({ namespace, name }: { namespace: string; name: string }) {
  const query = useApplicationDashboards(namespace, name)
  const top = query.data?.[0]
  if (!top) return null
  return (
    <Link href={insightsDashboardHref(top.id, top.variables)} className={consoleButtonClass("quiet")}>
      Metrics
    </Link>
  )
}

/** Header link to the alerts that watch this application. Only a firing one takes colour. */
export function ApplicationAlertsLink({ namespace, name }: { namespace: string; name: string }) {
  const query = useApplicationAlerts(namespace, name)
  const rules = query.data ?? []
  if (rules.length === 0) return null
  const firing = rules.filter((r) => r.enabled && r.state === "firing")
  return (
    <Link
      href={insightsAlertsHref({ namespace, name })}
      className={cn(
        consoleButtonClass("quiet"),
        firing.length > 0 &&
          (firing.some((r) => r.severity === "critical") ? "text-status-failed-text" : "text-status-degraded-text"),
      )}
    >
      {firing.length > 0 ? `${counted(firing.length, "alert")} firing` : counted(rules.length, "alert")}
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

function alertTone(rule: ApplicationAlertRule) {
  if (rule.state === "firing") return rule.severity === "critical" ? "failed" : "degraded"
  if (rule.state === "pending" || rule.state === "silenced") return "degraded"
  return "healthy"
}

/** The alert rules that watch this application, worst first, with the way to each alert and its dashboard. */
export function ApplicationAlertsSection({ namespace, name }: { namespace: string; name: string }) {
  const query = useApplicationAlerts(namespace, name)
  const rules = query.data ?? []
  if (rules.length === 0) return null
  const firing = rules.filter((r) => r.enabled && r.state === "firing").length

  return (
    <Section
      title="Alerts that watch it"
      meta={firing ? `${firing} of ${rules.length} firing` : `${counted(rules.length, "rule")}, none firing`}
      actions={
        <Link href={insightsAlertsHref({ namespace, name })} className={cn(TEXT_LINK, "text-note")}>
          All alerts
        </Link>
      }
      data-testid="application-alerts"
    >
      <ul className="list-none">
        {rules.map((rule) => (
          <li key={rule.id} className="border-b border-rule last:border-b-0">
            <Row
              title={
                <Link href={insightsAlertsHref({ namespace, name }, rule.id)} className="text-foreground">
                  {rule.name}
                </Link>
              }
              detail={
                <>
                  {rule.severity}, {formatAlertReading(rule)}
                  {rule.runbookSteps?.length && rule.state === "firing" ? (
                    <span className="block">Next step: {rule.runbookSteps[0]}</span>
                  ) : null}
                </>
              }
              end={<StatusPill tone={alertTone(rule)} label={rule.state === "normal" ? "healthy" : rule.state} />}
            >
              <p className="flex flex-wrap gap-x-5 pt-1 text-note">
                <Link href={insightsAlertsHref({ namespace, name }, rule.id)} className={TEXT_LINK}>
                  Inspect alert
                </Link>
                {rule.dashboardId ? (
                  <Link href={insightsDashboardHref(rule.dashboardId, { service: name, namespace })} className={TEXT_LINK}>
                    Dashboard{rule.dashboardPanelId ? ` #${rule.dashboardPanelId}` : ""}
                  </Link>
                ) : null}
              </p>
            </Row>
          </li>
        ))}
      </ul>
    </Section>
  )
}

/** The dashboards covering the application. An unhealthy application names the first one to check. */
export function ApplicationDashboards({ namespace, name, unhealthy }: { namespace: string; name: string; unhealthy: boolean }) {
  const query = useApplicationDashboards(namespace, name)
  const dashboards = query.data ?? []
  const top = dashboards[0]
  if (!top) return null
  return (
    <Section title="Dashboards">
      {unhealthy ? (
        <p className="py-1">
          Check its metrics:{" "}
          <Link href={insightsDashboardHref(top.id, top.variables)} className={TEXT_LINK}>
            {top.title}
          </Link>
        </p>
      ) : null}
      {top.summaryWidgetId ? (
        <div className="py-3">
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
      <ul className="flex list-none flex-wrap gap-x-5 gap-y-1.5 pt-1">
        {dashboards.map((dashboard) => (
          <li key={dashboard.id}>
            <Link href={insightsDashboardHref(dashboard.id, dashboard.variables)} className={TEXT_LINK}>
              {dashboard.title}
            </Link>
            {dashboard.folder ? <span className="ml-1.5 text-note text-muted-foreground">in {dashboard.folder}</span> : null}
          </li>
        ))}
      </ul>
    </Section>
  )
}
