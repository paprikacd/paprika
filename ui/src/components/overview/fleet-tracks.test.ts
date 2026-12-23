import { describe, expect, it } from "vitest"

import {
  ApplicationSummary,
  FleetFacetBucket,
  FleetFacetDimension,
  FleetHealth,
  FleetRolloutState,
  Rollout,
} from "@/gen/paprika/v1/api_pb"

import { MAX_ROWS, STOPS_PER_ROW, layoutTracks } from "./fleet-tracks"

function application(
  name: string,
  stage: string,
  overrides: ConstructorParameters<typeof ApplicationSummary>[0] = {}
) {
  return new ApplicationSummary({
    identity: { namespace: "apps", name },
    health: FleetHealth.HEALTHY,
    currentStage: stage,
    currentClusterLabel: "omega",
    ...overrides,
  })
}

function many(count: number, stage: string) {
  return Array.from({ length: count }, (_value, index) =>
    application(`${stage}-${index}`, stage)
  )
}

function stageFacet(value: string, count: number) {
  return new FleetFacetBucket({
    dimension: FleetFacetDimension.STAGE,
    key: { case: "value", value },
    count: BigInt(count),
  })
}

function layout(input: Partial<Parameters<typeof layoutTracks>[0]>) {
  return layoutTracks({ applications: [], facets: [], rollouts: [], ...input })
}

describe("layoutTracks", () => {
  it("gives each stage a track and gathers the stages with one application", () => {
    const { by, tracks, singles } = layout({
      applications: [
        ...many(3, "staging"),
        ...many(2, "production"),
        ...many(1, "lab"),
        ...many(1, "core"),
      ],
    })
    expect(by).toBe("stage")
    expect(tracks.map((track) => track.label)).toEqual(["staging", "production"])
    expect(singles?.stops.map((stop) => stop.place)).toEqual(["lab", "core"])
  })

  it("follows the promotion order where the stages have one", () => {
    const target = (stage: string, ring: number) => ({
      targets: [{ stableId: stage, stage, ring }],
    })
    const { tracks } = layout({
      applications: [
        application("a", "production", target("production", 3)),
        application("b", "production", target("production", 3)),
        application("c", "production", target("production", 3)),
        application("d", "staging", target("staging", 1)),
        application("e", "staging", target("staging", 1)),
      ],
    })
    expect(tracks.map((track) => track.label)).toEqual(["staging", "production"])
  })

  it("stays the same size for a big fleet and counts what it leaves out", () => {
    const stages = Array.from({ length: 12 }, (_value, index) => `stage-${index}`)
    const { tracks, singles, hiddenPlaces } = layout({
      applications: stages.flatMap((stage) => many(5, stage)),
      facets: stages.map((stage) => stageFacet(stage, 400)),
    })
    const rows = tracks.reduce((sum, track) => sum + track.rows, 0)
    const stops = tracks.reduce((sum, track) => sum + track.stops.length, 0)
    expect(rows).toBe(MAX_ROWS)
    expect(stops).toBeLessThanOrEqual(MAX_ROWS * STOPS_PER_ROW)
    expect(singles).toBeUndefined()
    expect(hiddenPlaces).toBe(6)
    for (const track of tracks) expect(track.stops.length + track.more).toBe(400)
  })

  it("lets one long stage turn back over the rows nobody else needs", () => {
    const { tracks } = layout({
      applications: [...many(9, "production"), ...many(2, "staging")],
    })
    expect(tracks[0]).toMatchObject({ label: "production", rows: 2, more: 0 })
  })

  it("lays a fleet with a single stage out by cluster", () => {
    const { by, tracks } = layout({
      applications: ["omega", "omega", "vega", "vega"].map((cluster, index) =>
        application(`app-${index}`, "production", {
          currentClusterLabel: cluster,
          currentCluster: { namespace: "infra", name: cluster },
        })
      ),
    })
    expect(by).toBe("cluster")
    expect(tracks.map((track) => track.label)).toEqual(["omega", "vega"])
    expect(tracks[0].filter).toEqual({
      clusters: [{ namespace: "infra", name: "omega" }],
    })
  })

  it("says a stage is not reported instead of guessing one", () => {
    const { tracks } = layout({
      applications: [...many(2, "staging"), ...many(2, "")],
    })
    const unknown = tracks.find((track) => track.label === "stage not reported")
    expect(unknown?.count).toBe(2)
    expect(unknown?.filter).toBeUndefined()
  })

  it("shows only the stages the page is narrowed to", () => {
    const { tracks } = layout({
      applications: [
        application("a", "staging", {
          targets: [
            { stableId: "1", stage: "staging" },
            { stableId: "2", stage: "production" },
          ],
        }),
      ],
      stages: ["staging"],
    })
    expect(tracks.map((track) => track.label)).toEqual(["staging"])
  })

  it("marks what moves and what is broken, with the weight only a canary has", () => {
    const moving = { rolloutState: FleetRolloutState.PROGRESSING }
    const { tracks } = layout({
      applications: [
        application("canary", "production", moving),
        application("plain", "production", moving),
        application("broken", "production", { health: FleetHealth.FAILED }),
        application("fine", "production"),
        application("silent", "production", { health: FleetHealth.UNKNOWN }),
      ],
      rollouts: [
        new Rollout({
          namespace: "apps",
          name: "canary",
          currentWeight: 25,
          canarySteps: [{ setWeight: 25 }],
        }),
        new Rollout({ namespace: "apps", name: "plain" }),
      ],
    })
    expect(tracks[0].stops.map(({ mark, note }) => [mark, note])).toEqual([
      ["live", "canary at 25%"],
      ["live", "rolling out"],
      ["fail", "failed"],
      ["open", ""],
      ["unknown", "health not reported"],
    ])
  })
})
