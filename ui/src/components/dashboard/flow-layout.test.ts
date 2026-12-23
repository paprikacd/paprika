import { describe, expect, it } from "vitest"

import { flowRanks, layoutFlow, type FlowNode } from "./flow-layout"

const node = (id: string, ...after: string[]): FlowNode => ({ id, label: id, after })

function place(nodes: FlowNode[]) {
  const layout = layoutFlow(nodes)
  return { layout, at: new Map(layout.stops.map((stop) => [stop.id, stop])) }
}

describe("layoutFlow", () => {
  it("keeps a plain chain on one straight line, left to right", () => {
    const { layout, at } = place([node("a"), node("b", "a"), node("c", "b")])
    expect(new Set(layout.stops.map((stop) => stop.y)).size).toBe(1)
    expect(layout.entryY).toBe(at.get("a")?.y)
    expect(at.get("a")!.x).toBeLessThan(at.get("b")!.x)
    expect(at.get("b")!.x).toBeLessThan(at.get("c")!.x)
    expect(layout.links.every((link) => !link.path.includes("C"))).toBe(true)
  })

  it("gives branches a lane each, the first on top, and joins them again", () => {
    const { layout, at } = place([
      node("build"),
      node("tests", "build"),
      node("scan", "build"),
      node("ship", "tests", "scan"),
    ])
    expect(at.get("tests")!.x).toBe(at.get("scan")!.x)
    expect(at.get("scan")!.y - at.get("tests")!.y).toBeGreaterThanOrEqual(90)
    expect(at.get("ship")!.y).toBeCloseTo(at.get("build")!.y, 0)
    expect(layout.links.filter((link) => link.path.includes("C"))).toHaveLength(4)
  })

  it("leads a long way round the stops it passes", () => {
    const { layout, at } = place([node("a"), node("b", "a"), node("c", "b", "a")])
    const long = layout.links.find((link) => link.from === "a" && link.to === "c")!
    const bend = Number(/C[\d.]+ [\d.-]+ [\d.]+ ([\d.-]+)/.exec(long.path)?.[1])
    expect(bend).not.toBe(at.get("b")!.y)
  })

  it("brings the line in between several first stops", () => {
    const { layout, at } = place([node("a"), node("b"), node("c", "a", "b")])
    expect(layout.entries.map((entry) => entry.to).sort()).toEqual(["a", "b"])
    expect(layout.entryY).toBeGreaterThan(at.get("a")!.y)
    expect(layout.entryY).toBeLessThan(at.get("b")!.y)
  })

  it("survives a loop, a missing step and nothing at all", () => {
    expect(flowRanks([node("a", "b"), node("b", "a")]).size).toBe(2)
    expect(layoutFlow([node("a", "b"), node("b", "a"), node("c", "gone")]).stops).toHaveLength(3)
    expect(layoutFlow([]).stops).toEqual([])
  })
})
