import { describe, expect, it } from "vitest"

import {
  AtlasDependencyEdge,
  AtlasServiceNode,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"

import { atlasPart, atlasStops } from "./atlas-model"

const node = (serviceId: string, telemetryState = "observed") =>
  new AtlasServiceNode({ serviceId, name: serviceId, telemetryState, primaryReading: "Phase: A · B" })
const edge = (fromServiceId: string, toServiceId: string, lineStyle = "dashed") =>
  new AtlasDependencyEdge({ edgeId: fromServiceId + toServiceId, fromServiceId, toServiceId, lineStyle })

describe("atlas model", () => {
  it("draws a small map whole", () => {
    expect(atlasPart([node("a"), node("b")], [], "a")).toHaveLength(2)
  })

  it("draws the chosen one, its ties and the silent ones out of a big map", () => {
    const nodes = Array.from({ length: 40 }, (_, index) => node(`n${index}`, index === 30 ? "unknown" : "observed"))
    const part = atlasPart(nodes, [edge("n20", "n39")], "n20", 5).map((item) => item.serviceId)
    expect(part).toHaveLength(5)
    expect(part).toEqual(expect.arrayContaining(["n20", "n39", "n30"]))
  })

  it("keeps what was seen apart from what is only written down", () => {
    const { stops, tieOf } = atlasStops([node("a"), node("b")], [edge("a", "b", "dotted"), edge("a", "b", "solid")])
    expect(tieOf("a", "b")).toBe("solid")
    expect(stops[1].after).toEqual(["a", "a"])
    expect(stops[0].note).toBe("Phase: A, B")
  })
})
