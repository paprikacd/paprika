import { describe, expect, it } from "vitest"
import { coveredRanges, gridWindow, headRequest, missingRange, onGrid, settledRange, tailRequest } from "./series-grid"

// A 24 h window that ends 215 s past a 300 s grid line.
const live = { start: 1_700_000_015, end: 1_700_086_415, step: 300 }
const window = { step: 300, g0: 1_700_000_100, g1: 1_700_086_200, last: 1_700_086_415 }

describe("gridWindow", () => {
  it("finds the grid inside a window and the request's own newest sample", () => {
    expect(gridWindow(live)).toEqual(window)
  })
  it("keeps a window that already sits on the grid", () => {
    expect(gridWindow({ start: 1_700_000_100, end: 1_700_086_500, step: 300 }))
      .toEqual({ step: 300, g0: 1_700_000_100, g1: 1_700_086_500, last: 1_700_086_500 })
  })
  it("reads an exclusive end: the newest sample is a step before it", () => {
    expect(gridWindow({ start: 1_699_913_615, end: 1_700_000_014.999, step: 300 }))
      .toEqual({ step: 300, g0: 1_699_913_700, g1: 1_699_999_800, last: 1_699_999_715 })
  })
  it.each([
    ["a fractional step", { start: 0, end: 86_400, step: 7.5 }],
    ["a zero step", { start: 0, end: 86_400, step: 0 }],
    ["a bound that is not finite", { start: 0, end: Number.NaN, step: 300 }],
    ["one step that spans the range", { start: 1_700_000_000, end: 1_700_003_600, step: 3600 }],
    ["fewer than eight grid points", { start: 100, end: 2_199, step: 300 }],
  ])("returns null for %s", (_name, request) => expect(gridWindow(request)).toBeNull())
  it("accepts exactly eight steps", () => expect(gridWindow({ start: 0, end: 2_400, step: 300 })).not.toBeNull())
})

describe("missingRange", () => {
  const g0 = window.g0, g1 = window.g1
  it("is the whole grid when nothing is settled", () => expect(missingRange(window, [])).toEqual({ from: g0, to: g1 }))
  it("is the newest sample when the rest is settled", () => expect(missingRange(window, [{ from: g0, to: g1 - 300 }])).toEqual({ from: g1, to: g1 }))
  it("is null when every grid time is settled", () => expect(missingRange(window, [{ from: g0 - 900, to: g1 + 300 }])).toBeNull())
  it("is a hole in the middle", () => expect(missingRange(window, [{ from: g0, to: g0 + 600 }, { from: g0 + 1500, to: g1 }])).toEqual({ from: g0 + 900, to: g0 + 1200 }))
  it("bounds holes on both sides", () => expect(missingRange(window, [{ from: g0 + 900, to: g1 - 900 }])).toEqual({ from: g0, to: g1 }))

  // A short window on grid 0, 300, ..., 3000, so off-grid range ends are easy to probe.
  const probe = { step: 300, g0: 0, g1: 3000, last: 3000 }
  it("keeps the grid time after a range that ends off the grid", () => expect(missingRange(probe, [{ from: 0, to: 1499.5 }])).toEqual({ from: 1500, to: 3000 }))
  it("keeps the grid time before a range that starts off the grid", () => expect(missingRange(probe, [{ from: 1500.5, to: 3000 }])).toEqual({ from: 0, to: 1500 }))
  it("ignores a range nested inside a longer one", () => expect(missingRange(probe, [{ from: 900, to: 3000 }, { from: 1200, to: 1500 }])).toEqual({ from: 0, to: 600 }))
  it("gives the same answer when the settled ranges are unsorted", () => expect(missingRange(probe, [{ from: 1500, to: 3000 }, { from: 0, to: 600 }])).toEqual({ from: 900, to: 1200 }))
})

describe("requests", () => {
  it("pads a one-sample tail a step to the left, because the server refuses end <= start", () => {
    expect(tailRequest({ from: 1_700_086_200, to: 1_700_086_200 }, 300)).toEqual({ start: 1_700_085_900, end: 1_700_086_200 })
    expect(tailRequest({ from: 1_700_085_600, to: 1_700_086_200 }, 300)).toEqual({ start: 1_700_085_600, end: 1_700_086_200 })
  })
  it("asks for the head only when the newest sample is off the grid", () => {
    expect(headRequest(window)).toEqual({ start: 1_700_086_115, end: 1_700_086_415 })
    expect(headRequest({ step: 300, g0: 1_700_000_100, g1: 1_700_086_500, last: 1_700_086_500 })).toBeNull()
    expect(headRequest({ step: 300, g0: 1_699_913_700, g1: 1_699_999_800, last: 1_699_999_715 })).toBeNull()
  })
})

describe("settledRange", () => {
  it("settles samples at least 300 s older than the fetch", () => {
    expect(settledRange({ from: 1_700_085_600, to: 1_700_086_200 }, 300, 1_700_086_415)).toEqual({ from: 1_700_085_600, to: 1_700_085_900 })
    expect(settledRange({ from: 1_700_086_200, to: 1_700_086_200 }, 300, 1_700_086_415)).toBeNull()
  })
})

describe("coveredRanges", () => {
  it("joins ranges one step apart and keeps others apart", () => {
    expect(coveredRanges([{ from: 0, to: 600 }], { from: 900, to: 1200 }, 300)).toEqual([{ from: 0, to: 1200 }])
    expect(coveredRanges([{ from: 0, to: 600 }], { from: 1500, to: 1800 }, 300)).toEqual([{ from: 0, to: 600 }, { from: 1500, to: 1800 }])
    expect(coveredRanges([{ from: 0, to: 900 }, { from: 1800, to: 2400 }], { from: 600, to: 1800 }, 300)).toEqual([{ from: 0, to: 2400 }])
  })
})

describe("onGrid", () => {
  it("accepts whole grid milliseconds only", () => {
    expect(onGrid(1_700_086_200_000, 300)).toBe(true)
    expect(onGrid(1_700_086_215_000, 300)).toBe(false)
    expect(onGrid(1_700_086_200_500, 300)).toBe(false)
  })
})
