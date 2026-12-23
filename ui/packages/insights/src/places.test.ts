import { describe, expect, it } from "vitest"
import { namesDashboardView, readInsightsPanel } from "./places"

describe("places", () => {
  it("reads the place an address names, and none for a dashboard or an unknown name", () => {
    expect(readInsightsPanel("?panel=alerts&alert=slow")).toBe("alerts")
    expect(readInsightsPanel("?panel= Providers ")).toBe("providers")
    expect(readInsightsPanel("?dashboard=service")).toBeNull()
    expect(readInsightsPanel("?panel=toString")).toBeNull()
  })

  it("knows a dashboard's address from another page's and another place's", () => {
    const base = "/dashboard/insights/"
    const names = (pathname: string, search = "") => namesDashboardView({ pathname, search }, base)
    expect(names("/dashboard/insights/")).toBe(true)
    expect(names("/dashboard/insights", "?dashboard=service&range=1h")).toBe(true)
    expect(names("/dashboard/insights/", "?panel=logs")).toBe(false)
    expect(names("/dashboard/insights/", "?view=charts")).toBe(false)
    expect(names("/dashboard/rollouts/")).toBe(false)
  })
})
