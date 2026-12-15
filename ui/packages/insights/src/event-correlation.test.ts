import { describe, expect, it } from "vitest"
import { createDefaultAlertRules } from "./alerting"
import { exampleDashboard } from "./example"
import {
  buildEventCorrelationTree,
  correlateAlertsForEvent,
  toggleEventAlertLink,
  toggleEventDashboardMapping,
} from "./event-correlation"
import {
  createDefaultWorkspaceEvents,
  filterStoredEvents,
  normalizeStoredEvent,
} from "./workspace-events"
import type { Dashboard } from "./schema"

const reliabilityDashboard: Dashboard = {
  ...exampleDashboard,
  id: "example-paprika-storefront-reliability",
  title: "Reliability · Sample",
}

const commandDashboard: Dashboard = {
  ...exampleDashboard,
  id: "example-paprika-platform-command",
  title: "Platform Command · High-Density Ops",
}

const dashboards: Dashboard[] = [exampleDashboard, reliabilityDashboard, commandDashboard]

describe("event-correlation", () => {
  it("auto-correlates firing alerts under matching incidents and resolves Level-3 dashboards", () => {
    const nowMs = Date.now()
    const events = createDefaultWorkspaceEvents(nowMs)
    const rules = createDefaultAlertRules(nowMs)
    const paymentsIncident = events.find((e) => e.id === "evt-incident-payments-pool")!

    const correlated = correlateAlertsForEvent(paymentsIncident, rules, dashboards, [
      { namespace: "paprika-prod", name: "payments" },
    ])

    expect(correlated.length).toBeGreaterThanOrEqual(2)
    expect(correlated[0].rule.state).toBe("firing")
    const dbPool = correlated.find((c) => c.rule.name.includes("Payments DB Pool"))!
    const p95 = correlated.find((c) => c.rule.name.includes("Payments P95"))!
    expect(dbPool).toBeDefined()
    expect(p95).toBeDefined()
    expect(dbPool.reasons.length).toBeGreaterThan(0)
    expect(dbPool.dashboards[0].dashboard.id).toBe("example-paprika-storefront-reliability")
    expect(p95.dashboards[0].dashboard.id).toBe("service-overview")
  })

  it("supports mapping multiple dashboards to an event and surfaces on every mapped dashboard", () => {
    const nowMs = Date.now()
    const base = normalizeStoredEvent(
      {
        title: "Canary rollout payments v4.13",
        category: "deployment",
        severity: "info",
        timestamp: new Date(nowMs - 10 * 60_000).toISOString(),
        dashboardIds: ["service-overview"],
      },
      nowMs,
    )

    const mappedDraft = toggleEventDashboardMapping(base, "example-paprika-platform-command")
    const mapped = normalizeStoredEvent(mappedDraft, nowMs)

    expect(mapped.dashboardIds).toEqual(["service-overview", "example-paprika-platform-command"])
    expect(filterStoredEvents([mapped], { dashboardId: "service-overview" })).toHaveLength(1)
    expect(filterStoredEvents([mapped], { dashboardId: "example-paprika-platform-command" })).toHaveLength(1)

    const unmapped = normalizeStoredEvent(toggleEventDashboardMapping(mapped, "service-overview"), nowMs)
    expect(unmapped.dashboardIds).toEqual(["example-paprika-platform-command"])
    expect(unmapped.dashboardId).toBe("example-paprika-platform-command")
  })

  it("builds a complete Event -> Alerts -> Dashboards correlation tree and supports pinned alerts", () => {
    const nowMs = Date.now()
    const events = createDefaultWorkspaceEvents(nowMs)
    const rules = createDefaultAlertRules(nowMs)
    const tree = buildEventCorrelationTree(events, rules, dashboards, [
      { namespace: "paprika-prod", name: "payments" },
      { namespace: "security-core", name: "auth-service" },
    ])

    const paymentsNode = tree.find((n) => n.event.id === "evt-incident-payments-pool")!
    expect(paymentsNode.firingAlertCount).toBeGreaterThanOrEqual(2)
    expect(paymentsNode.mappedDashboardIds).toContain("service-overview")
    expect(paymentsNode.mappedDashboardIds).toContain("example-paprika-storefront-reliability")
    expect(paymentsNode.totalLinkedDashboards).toBeGreaterThanOrEqual(2)

    const pinnedDraft = toggleEventAlertLink(paymentsNode.event, rules[rules.length - 1].id)
    const pinned = normalizeStoredEvent(pinnedDraft, nowMs)
    const withPin = correlateAlertsForEvent(pinned, rules, dashboards)
    expect(withPin[0].rule.id).toBe(rules[rules.length - 1].id)
    expect(withPin[0].isExplicit).toBe(true)
  })
})
