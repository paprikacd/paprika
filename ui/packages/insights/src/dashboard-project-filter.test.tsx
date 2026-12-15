import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import type { Dashboard } from "./schema"
import { DashboardTree, dashboardTree } from "./dashboard-library"

afterEach(cleanup)

const makeDashboard = (id: string, title: string, project?: string, folder?: string): Dashboard => ({
  schemaVersion: 1,
  id,
  title,
  ...(project ? { project } : {}),
  ...(folder ? { folder } : {}),
  timeRange: "1h",
  refreshInterval: 0,
  widgets: [],
})

describe("DashboardTree project scoping and filtering", () => {
  it("filters dashboardTree by project and matches project in search", () => {
    const items = [
      makeDashboard("pay-slo", "Payments SLO", "payments", "Core"),
      makeDashboard("bill-slo", "Billing SLO", "billing", "Core"),
      makeDashboard("fleet", "Fleet Overview"),
    ]
    const payOnly = dashboardTree(items, "", "payments")
    expect(payOnly.folders).toHaveLength(1)
    expect(payOnly.folders[0].dashboards.map((d) => d.id)).toEqual(["pay-slo"])

    const searched = dashboardTree(items, "billing")
    expect(searched.folders[0].dashboards.map((d) => d.id)).toEqual(["bill-slo"])
  })

  it("renders project filter dropdown and narrows visible dashboards", () => {
    const items = [
      makeDashboard("pay-slo", "Payments SLO", "payments"),
      makeDashboard("bill-slo", "Billing SLO", "billing"),
    ]
    render(
      <DashboardTree
        dashboards={items}
        activeId="pay-slo"
        search=""
        onOpen={vi.fn()}
        onMove={vi.fn()}
      />,
    )
    expect(screen.getByText("Payments SLO")).toBeTruthy()
    expect(screen.getByText("Billing SLO")).toBeTruthy()

    const select = screen.getByLabelText("Filter dashboards by project")
    fireEvent.change(select, { target: { value: "payments" } })
    expect(screen.getByText("Payments SLO")).toBeTruthy()
    expect(screen.queryByText("Billing SLO")).toBeNull()
  })
})
