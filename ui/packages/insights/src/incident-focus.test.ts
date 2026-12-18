import { describe, expect, it } from "vitest"
import {
  buildFocusedDashboardSearch,
  buildFocusedDashboardViewState,
  computeIncidentFocusWindow,
  resolveEventTargets,
} from "./incident-focus"
import { createDefaultAlertRules } from "./alerting"
import { createSeededPaprikaApplications } from "./application-unification"
import { createDefaultWorkspaceEvents, toRecordedEvents } from "./workspace-events"
import { exampleDashboard } from "./example"

describe("incident-focus", () => {
  const now = Date.parse("2026-12-15T06:00:00.000Z")

  it("computes a padded observation window for point and interval incidents", () => {
    const pointWindow = computeIncidentFocusWindow("2026-12-15T05:30:00.000Z", undefined, now)
    expect(pointWindow).toEqual({
      start: Date.parse("2026-12-15T05:15:00.000Z"),
      end: Date.parse("2026-12-15T05:45:00.000Z"),
    })

    // 8-minute interval gets 12m padding each side (clamped >= 10m)
    const rangeWindow = computeIncidentFocusWindow(
      "2026-12-15T05:29:00.000Z",
      "2026-12-15T05:37:00.000Z",
      now,
    )
    expect(rangeWindow).toEqual({
      start: Date.parse("2026-12-15T05:17:00.000Z"),
      end: Date.parse("2026-12-15T05:49:00.000Z"),
    })
  })

  it("builds dashboard view states and URL search strings carrying variables and focused time bounds", () => {
    const board = exampleDashboard
    const window = computeIncidentFocusWindow("2026-12-15T05:30:00.000Z", "2026-12-15T05:38:00.000Z", now)!
    const state = buildFocusedDashboardViewState(board, {
      application: { namespace: "paprika-prod", name: "payments" },
      window,
    })

    expect(state.dashboardId).toBe(board.id)
    expect(state.variables?.service).toBe("payments")
    expect(state.customTimeRange).toEqual({
      from: new Date(window.start).toISOString(),
      to: new Date(window.end).toISOString(),
    })

    const search = buildFocusedDashboardSearch(state.variables as Record<string, string>, window)
    const params = new URLSearchParams(search)
    expect(JSON.parse(params.get("vars") ?? "{}").service).toBe("payments")
    expect(params.get("from")).toBe(new Date(window.start).toISOString())
    expect(params.get("to")).toBe(new Date(window.end).toISOString())
  })

  it("resolves explicit dashboard, application, focus window, and correlated alerts for a RecordedEvent", () => {
    const events = createDefaultWorkspaceEvents(now)
    const paymentsIncident = events.find((e) => e.id === "evt-incident-payments-pool")!
    const [recorded] = toRecordedEvents([paymentsIncident])
    const board = exampleDashboard
    const alerts = createDefaultAlertRules()
    const apps = createSeededPaprikaApplications()

    expect(recorded.dashboardId).toBe("service-overview")
    expect(recorded.application).toEqual({ namespace: "paprika-prod", name: "payments" })

    const resolved = resolveEventTargets(recorded, [board], alerts, apps, now)
    expect(resolved.application).toEqual({ namespace: "paprika-prod", name: "payments" })
    expect(resolved.primaryDashboard?.dashboard.id).toBe(board.id)
    expect(resolved.primaryDashboard?.variables.service).toBe("payments")
    expect(resolved.focusWindow).toBeDefined()
    expect(resolved.relatedAlerts.length).toBeGreaterThan(0)
    expect(resolved.relatedAlerts.some((a) => a.application?.name === "payments")).toBe(true)
  })
})
