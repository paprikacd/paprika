import { describe, expect, it } from "vitest"
import {
  alertRuleMatchesApplication,
  attachApplicationCoverage,
  buildApplicationObservabilitySummary,
  buildDashboardVariableSearch,
  createSeededPaprikaApplications,
  dashboardMatchesApplication,
  eventMatchesApplication,
  formatApplicationRef,
  parseApplicationRef,
  resolveApplicationsForDashboard,
  resolveDashboardVariablesForApplication,
  sameApplicationRef,
} from "./application-unification"
import { exampleDashboard } from "./example"
import { createDefaultAlertRules } from "./alerting"
import { createDefaultWorkspaceEvents, filterStoredEvents } from "./workspace-events"
import type { Dashboard } from "./schema"

describe("application unification model", () => {
  const paymentsRef = { namespace: "paprika-prod", name: "payments" }
  const checkoutRef = { namespace: "paprika-prod", name: "checkout" }
  const gpuRef = { namespace: "ml-platform", name: "vllm-inference" }

  it("formats, parses, and compares canonical application references", () => {
    expect(formatApplicationRef(paymentsRef)).toBe("paprika-prod/payments")
    expect(parseApplicationRef("paprika-prod/payments")).toEqual(paymentsRef)
    expect(parseApplicationRef("invalid-ref")).toBeUndefined()
    expect(sameApplicationRef(paymentsRef, { namespace: "PAPRIKA-PROD", name: "Payments" })).toBe(true)
    expect(sameApplicationRef(paymentsRef, checkoutRef)).toBe(false)
  })

  it("matches dashboards via Dashboard.covers exact and wildcard rules and resolves app variables", () => {
    const nsWide: Pick<Dashboard, "covers" | "variables"> = {
      covers: {
        applications: [{ namespace: "paprika-prod" }],
        variables: { service: "name", ns: "namespace" },
        summaryWidget: "latency",
      },
      variables: exampleDashboard.variables,
    }
    expect(dashboardMatchesApplication(nsWide, paymentsRef)).toBe(true)
    expect(dashboardMatchesApplication(nsWide, checkoutRef)).toBe(true)
    expect(dashboardMatchesApplication(nsWide, gpuRef)).toBe(false)

    const vars = resolveDashboardVariablesForApplication(nsWide, paymentsRef)
    expect(vars).toEqual({ service: "payments", ns: "paprika-prod" })
    expect(buildDashboardVariableSearch(vars)).toBe(
      "vars=%7B%22ns%22%3A%22paprika-prod%22%2C%22service%22%3A%22payments%22%7D",
    )

    const ordered = resolveApplicationsForDashboard(nsWide, [checkoutRef, paymentsRef, gpuRef], {
      service: "payments",
    })
    expect(ordered).toEqual([paymentsRef, checkoutRef])
  })

  it("unifies dashboards, alerts, and events for a Paprika Application and propagates app events to covered dashboards", () => {
    const apps = createSeededPaprikaApplications(Date.parse("2026-12-14T17:00:00Z"))
    expect(apps.length).toBe(13)
    expect(new Set(apps.map((app) => app.project)).size).toBe(5)
    expect(apps.some((app) => app.health === "Failed" && app.name === "auth-service")).toBe(true)

    const alerts = createDefaultAlertRules(Date.parse("2026-12-14T17:00:00Z"))
    expect(alerts.length).toBe(11)
    expect(alerts.every((rule) => Boolean(rule.application && rule.dashboardId))).toBe(true)
    const events = createDefaultWorkspaceEvents(Date.parse("2026-12-14T17:00:00Z"))
    expect(events.length).toBe(14)
    const coveredDash: Dashboard = attachApplicationCoverage(exampleDashboard, paymentsRef)

    expect(alertRuleMatchesApplication(alerts[0], paymentsRef)).toBe(true)
    expect(alertRuleMatchesApplication(alerts[0], checkoutRef)).toBe(false)
    expect(eventMatchesApplication(events.find((e) => e.id === "evt-incident-payments-pool")!, paymentsRef)).toBe(true)

    const summary = buildApplicationObservabilitySummary(paymentsRef, [coveredDash], alerts, events)
    expect(summary.dashboards).toHaveLength(1)
    expect(summary.dashboards[0].variables.service).toBe("payments")
    expect(summary.firingAlerts.length).toBeGreaterThanOrEqual(2)
    expect(summary.events.some((e) => e.title.includes("Payments"))).toBe(true)

    // Propagate an app-scoped event onto a different dashboard that covers the same app
    const appOnlyEvent = {
      ...events[1],
      dashboardId: "some-other-dashboard",
      application: paymentsRef,
    }
    const visibleOnCoveredDashboard = filterStoredEvents([appOnlyEvent], {
      dashboardId: coveredDash.id,
      coveredApplications: [paymentsRef],
      includeGlobal: true,
    })
    expect(visibleOnCoveredDashboard).toHaveLength(1)

    const hiddenOnUnrelatedDashboard = filterStoredEvents([appOnlyEvent], {
      dashboardId: "unrelated-dash",
      coveredApplications: [gpuRef],
      includeGlobal: true,
    })
    expect(hiddenOnUnrelatedDashboard).toHaveLength(0)
  })
})
