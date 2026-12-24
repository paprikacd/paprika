import { describe, expect, it } from "vitest"
import type { QueryResult } from "./schema"
import { compileSloQuery, type SloConfig, type SloGroup } from "./slo"
import { sloBurnPoints, sloBurnQuery, sloLastsSeconds, sloSpendQuery, sloSpendSteps } from "./slo-history"

const DAY = 86400
const END = 1_800_000_000
const config: SloConfig = { objective: 99.9, period: "7d", total: 'requests_total{service="shop"}', bad: 'requests_total{service="shop",code=~"5.."}' }
const group = (labels: Record<string, string> = {}): SloGroup => ({
  labels, state: "meeting", reasons: [], availability: 99.95, errorRatio: 0.0005, budgetRemaining: 50, total: 700_000, bad: 350, allowed: 700, burn: [],
})
const series = (window: string, part: string, points: [number, number | null][], labels: Record<string, string> = {}) => ({
  name: `${window} ${part}`,
  labels: { ...labels, slo_window: window, slo_part: part },
  points: points.map(([at, value]) => ({ timestamp: at * 1000, value })),
})
const answer = (...list: ReturnType<typeof series>[]): QueryResult => ({ kind: "metrics", series: list })
const days = (values: (number | null)[]): [number, number | null][] => values.map((value, index) => [END - (6 - index) * DAY, value])

describe("sloSpendQuery", () => {
  it("asks for each day of the period with the objective's own selectors", () => {
    const { query, start, end, step } = sloSpendQuery(config, END)
    expect({ start, end, step }).toEqual({ start: END - 6 * DAY, end: END, step: DAY })
    expect(query).toContain('increase(requests_total{service="shop"}[1d])')
    expect(query).toContain('increase(requests_total{service="shop",code=~"5.."}[1d])')
    // The card's own query keeps its text: it is shared with the server's copy.
    expect(compileSloQuery({ ...config, period: "1d", burnAlerts: "none" })).toBe(query)
  })

  it("asks by the hour when the whole period is one day", () => {
    const { query, start, step } = sloSpendQuery({ ...config, period: "1d" }, END)
    expect({ start, step }).toEqual({ start: END - 23 * 3600, step: 3600 })
    expect(query).toContain("[1h]")
  })
})

describe("sloSpendSteps", () => {
  it("takes each day's failures from what the whole period allows", () => {
    const steps = sloSpendSteps(config, answer(series("1d", "total", days(Array(7).fill(100_000))), series("1d", "bad", days([0, 70, 0, 210, 0, 0, 70]))), group(), END)
    expect(steps).toHaveLength(7)
    expect(steps.map((step) => step.left)).toEqual([100, 90, 90, 60, 60, 60, 50])
    expect(steps[3]).toMatchObject({ bad: 210, cost: 30, endMs: (END - 3 * DAY) * 1000, startMs: (END - 4 * DAY) * 1000 })
    expect(steps[3]!.availability).toBeCloseTo(99.79)
  })

  it("keeps a day without a reading unknown and spends nothing for it", () => {
    const steps = sloSpendSteps(config, answer(series("1d", "total", days([null, 1, 1, 1, 1, 1, 1])), series("1d", "bad", days([null, 7, 0, 0, 0, 0, 0]))), group(), END)
    expect(steps[0]).toMatchObject({ total: null, bad: null, cost: null, availability: null, left: 100 })
    expect(steps[1]!.left).toBe(99)
  })

  it("goes below zero once more is spent than allowed", () => {
    const steps = sloSpendSteps(config, answer(series("1d", "total", days(Array(7).fill(1000))), series("1d", "bad", days([700, 70, 0, 0, 0, 0, 0]))), group(), END)
    expect(steps.at(-1)!.left).toBe(-10)
  })

  it("reads only the chosen group", () => {
    const result = answer(
      series("1d", "total", days(Array(7).fill(10)), { service: "cart" }), series("1d", "bad", days(Array(7).fill(7)), { service: "cart" }),
      series("1d", "total", days(Array(7).fill(10)), { service: "shop" }), series("1d", "bad", days(Array(7).fill(0)), { service: "shop" }),
    )
    expect(sloSpendSteps(config, result, group({ service: "shop" }), END).at(-1)!.left).toBe(100)
    expect(sloSpendSteps(config, result, group({ service: "cart" }), END).at(-1)!.left).toBeCloseTo(93)
  })
})

describe("burn over time", () => {
  it("asks for the pair's two windows and divides by the allowance", () => {
    const pair = { long: "1h", short: "5m" }
    expect(sloBurnQuery(config, pair, END)).toMatchObject({ start: END - 6 * 3600, end: END, step: 300 })
    const result = answer(
      series("1h", "total", [[END, 1000]]), series("1h", "bad", [[END, 2]]),
      series("5m", "total", [[END, 0]]), series("5m", "bad", [[END, 0]]),
    )
    const points = sloBurnPoints(config, result, group(), pair, END)
    expect(points).toHaveLength(73)
    expect(points.at(-1)!.long).toBeCloseTo(2)
    // No traffic is no reading, not a burn of zero.
    expect(points.at(-1)!.short).toBeNull()
    expect(points[0]).toMatchObject({ long: null, short: null })
  })

  it("draws the slow pairs over days", () => {
    expect(sloBurnQuery(config, { long: "3d", short: "6h" }, END)).toMatchObject({ start: END - 7 * DAY, step: 7200 })
  })
})

describe("sloLastsSeconds", () => {
  it("is the share left of the period, at the pace of the burn", () => {
    expect(sloLastsSeconds(config, 50, 1)).toBe(3.5 * DAY)
    expect(sloLastsSeconds(config, 50, 7)).toBe(0.5 * DAY)
    expect(sloLastsSeconds(config, 0, 1)).toBeNull()
    expect(sloLastsSeconds(config, 50, 0)).toBeNull()
  })
})
