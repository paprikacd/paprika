import { describe, expect, it } from "vitest"
import { CHART_ICONS, chartIcon } from "./chart-icons"
import { CHART_TYPE_NOTES } from "./chart-types"

describe("chart icons", () => {
  it("give every chart type an icon, and no two the same one", () => {
    expect(Object.keys(CHART_ICONS).sort()).toEqual(Object.keys(CHART_TYPE_NOTES).sort())
    expect(new Set(Object.values(CHART_ICONS)).size).toBe(Object.keys(CHART_ICONS).length)
  })

  it("fall back to a neutral icon for a chart type added later", () => {
    expect(chartIcon("timeseries")).toBe(CHART_ICONS.timeseries)
    expect(chartIcon("a-new-plugin")).toBeDefined()
    expect(Object.values(CHART_ICONS)).not.toContain(chartIcon("a-new-plugin"))
  })
})
