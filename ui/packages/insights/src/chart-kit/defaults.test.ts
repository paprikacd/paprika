import { describe, expect, it } from "vitest"
import { leadSeriesIndex, MARKS, seriesLineWidth } from "./defaults"

describe("default marks", () => {
  it("gives the weight to the series drawn in ink", () => {
    expect(leadSeriesIndex([{ slot: 2 }, { slot: 0 }, { slot: 1 }])).toBe(1)
  })
  it("gives it to the first series when none is ink", () => {
    expect(leadSeriesIndex([{ slot: 2 }, {}])).toBe(0)
    expect(leadSeriesIndex([])).toBe(0)
  })
  it("keeps an authored width on every line", () => {
    expect(seriesLineWidth(0, 0)).toBe(MARKS.leadLine)
    expect(seriesLineWidth(1, 0)).toBe(MARKS.line)
    expect(seriesLineWidth(1, 0, 4)).toBe(4)
    expect(seriesLineWidth(0, 0, 1)).toBe(1)
  })
})
