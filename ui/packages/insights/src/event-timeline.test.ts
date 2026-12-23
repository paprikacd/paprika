import { describe, expect, it } from "vitest"
import type { EventCorrelationNode } from "./event-correlation"
import { buildEventTimeline, describeEvents, LABEL_ROWS, plainReason } from "./event-timeline"

const NOW = new Date(2026, 11, 16, 9, 0).getTime()

function node(id: string, hoursAgo: number, extra: Partial<EventCorrelationNode["event"]> = {}, alerts = 0): EventCorrelationNode {
  return {
    event: {
      id,
      title: `Event ${id}`,
      category: "deployment",
      severity: "info",
      timestamp: new Date(NOW - hoursAgo * 3_600_000).toISOString(),
      tags: [],
      source: "manual",
      createdAt: "",
      ...extra,
    },
    mappedDashboardIds: [],
    dashboards: [],
    correlatedAlerts: Array.from({ length: alerts }, () => ({}) as EventCorrelationNode["correlatedAlerts"][number]),
    firingAlertCount: 0,
    totalLinkedDashboards: 0,
  }
}

describe("buildEventTimeline", () => {
  const options = { width: 1100, nowMs: NOW, locale: "en-AU" }

  it("keeps events in proportion to their real times", () => {
    const { stops, nowX } = buildEventTimeline([node("c", 0.0001), node("b", 50), node("a", 100)], options)
    expect(stops.map((stop) => stop.id)).toEqual(["a", "b", "c"])
    expect(stops[1].x - stops[0].x).toBeCloseTo(stops[2].x - stops[1].x, 3)
    expect(nowX).toBeCloseTo(0.8)
  })

  it("never runs a label through a later stem, and always names the chosen one", () => {
    const { stops } = buildEventTimeline([node("a", 100), node("b", 99), node("c", 98), node("d", 2)], options)
    const row = Object.fromEntries(stops.map((stop) => [stop.id, stop.row]))
    expect(row.a).toBeGreaterThan(row.b!)
    expect(row.b).toBeGreaterThan(row.c!)
    const crowd = Array.from({ length: 12 }, (_, i) => node(`n${i}`, 1 + i / 100))
    const chosen = buildEventTimeline([node("old", 200), ...crowd], { ...options, chosenId: "n11" }).stops.find((stop) => stop.id === "n11")
    expect(chosen?.row).toBe(LABEL_ROWS)
  })

  it("drops labels, not events, when many happen together", () => {
    const { stops } = buildEventTimeline([node("old", 200), ...Array.from({ length: 12 }, (_, i) => node(`n${i}`, 1 + i / 100))], options)
    expect(stops).toHaveLength(13)
    expect(stops.filter((stop) => stop.row === undefined)).toHaveLength(6)
  })

  it("names days over a week and hours within one", () => {
    const week = buildEventTimeline([node("a", 24 * 5), node("b", 1)], options)
    expect(week.ticks.at(-1)).toMatchObject({ big: "16", small: "Wed, today", used: true })
    expect(week.ticks.some((tick) => !tick.used)).toBe(true)
    const hours = buildEventTimeline([node("a", 3), node("b", 1)], options)
    expect(hours.ticks.map((tick) => tick.big)).toContain("08:00")
  })

  it("puts a planned event past now", () => {
    const { stops, nowX } = buildEventTimeline([node("a", 24), node("next", -24)], options)
    expect(stops[1].x).toBeGreaterThan(nowX)
  })
})

describe("describeEvents", () => {
  it("states what is recorded and never counts what is filtered away as gone", () => {
    const all = [node("a", 24, { severity: "critical" }, 1), node("b", 1)]
    expect(describeEvents(all, 2, { nowMs: NOW, locale: "en-AU" })).toBe("2 events since 15 December. One is critical, and one has an alert that goes with it.")
    expect(describeEvents(all, 1)).toBe("1 of 2 events fits what you asked for.")
    expect(describeEvents([node("a", 1)], 1, { nowMs: NOW, locale: "en-AU" })).toBe("One event since 08:00 today. None is critical, and no alert goes with any of them.")
    expect(describeEvents([], 0)).toBe("Nothing is recorded yet.")
  })

  it("puts the match in plain words", () => {
    expect(["Pinned link", "App team/api", "#kafka, #lag", "Board Service overview", "Window match"].map(plainReason)).toEqual([
      "you pinned it",
      "same application",
      "tagged kafka, lag",
      "also on Service overview",
      "about the same time",
    ])
  })
})
