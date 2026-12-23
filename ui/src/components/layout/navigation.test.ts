import { describe, expect, it } from "vitest"

import { navigationPosition } from "./navigation"

const at = (pathname: string, search?: string) => {
  const position = navigationPosition(pathname, search)
  return [position.item?.label, position.stop?.label]
}

describe("navigationPosition", () => {
  it("tells a page's stops apart by path", () => {
    expect(at("/dashboard/pipelines/runs/")).toEqual(["Pipelines", "Runs"])
    expect(at("/dashboard/applicationsets")).toEqual(["Applications", "Application sets"])
  })

  it("tells the places of one page apart by what follows the path", () => {
    expect(at("/dashboard/insights/", "panel=dashboards")).toEqual(["Insights", "Dashboards"])
    expect(at("/dashboard/insights/", "?panel=alerts&alert=high-latency")).toEqual(["Insights", "Alerts"])
    expect(at("/dashboard/insights/", "panel=providers")).toEqual(["Insights", "Sources"])
    expect(at("/dashboard/insights/", "view=charts&chart=gauge")).toEqual(["Insights", "Chart types"])
  })

  it("puts an open dashboard under Dashboards", () => {
    expect(at("/dashboard/insights/")).toEqual(["Insights", "Dashboards"])
    expect(at("/dashboard/insights", "dashboard=service&range=1h")).toEqual(["Insights", "Dashboards"])
    expect(at("/dashboard/insights/", "panel=unheard-of")).toEqual(["Insights", "Dashboards"])
  })

  it("ignores the search of a page whose stops have paths of their own", () => {
    expect(at("/dashboard/pipelines/", "panel=logs")).toEqual(["Pipelines", "All pipelines"])
  })
})
