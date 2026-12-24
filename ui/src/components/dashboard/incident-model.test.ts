import { describe, expect, it } from "vitest"

import {
  Hypothesis,
  HypothesisRevision,
  IncidentCaseDetail,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"

import { claimStops, ideaStanding, storyStops } from "./incident-model"

const incident = new IncidentCaseDetail({
  timeline: [
    { eventId: "1", title: "Release", timeLabel: "10:12", evidenceId: "E-1" },
    { eventId: "2", title: "It gets slow", timeLabel: "10:15", evidenceId: "E-2" },
  ],
  hypotheses: [
    { hypothesisId: "b", rank: 2, title: "Database", state: "disproved", supportLevel: "weak_support" },
    { hypothesisId: "a", rank: 1, title: "Pool", state: "inferred", supportLevel: "leading" },
  ],
  canvasNodes: [
    { nodeId: "n1", title: "Setting", evidenceId: "E-1" },
    { nodeId: "n2", title: "Wait", evidenceId: "E-2" },
  ],
  canvasEdges: [{ fromNodeId: "n1", toNodeId: "n2", relationKind: "inferred_mechanism" }],
})
const early = new HypothesisRevision({
  revision: 1,
  knownEvidenceIds: ["E-1"],
  hypothesisStates: [{ hypothesisId: "b", state: "inferred", supportLevel: "leading" }],
})

describe("incident model", () => {
  it("tells the events in order and branches into the ideas, best first", () => {
    const stops = storyStops(incident, null)
    expect(stops.map((stop) => stop.label)).toEqual(["Release", "It gets slow", "Pool", "Database"])
    expect(stops[3].after).toEqual(["event:2"])
    expect(stops.map((stop) => stop.state)).toEqual(["done", "done", "live", "fail"])
  })

  it("draws only what was known at an earlier version", () => {
    const stops = storyStops(incident, early)
    expect(stops.map((stop) => stop.state)).toEqual(["done", "next", "next", "live"])
    expect(ideaStanding(new Hypothesis({ hypothesisId: "a" }), early).label).toBe("Not thought of yet")
  })

  it("keeps a worked-out tie apart from one that was seen", () => {
    const { tieOf } = claimStops(incident, null)
    expect(tieOf("n1", "n2")).toBe("dotted")
    expect(tieOf(null, "n1")).toBe("solid")
  })
})
