import { describe, expect, it } from "vitest"

import {
  QUICK_VIEWS,
  facetWords,
  fleetSentence,
  isQuickView,
  quickViewCount,
} from "@/components/fleet/fleet-words"
import type { FleetFacetBucket } from "@/lib/fleet-client"
import { DEFAULT_FLEET_QUERY, mergeFleetQuery } from "@/lib/fleet-query"

function facet(
  dimension: FleetFacetBucket["dimension"],
  value: string,
  count: number,
): FleetFacetBucket {
  return { dimension, value, label: value, count: BigInt(count) }
}

const facets = [
  facet("health", "healthy", 30),
  facet("health", "progressing", 6),
  facet("health", "degraded", 3),
  facet("health", "failed", 1),
  facet("sync", "out_of_sync", 8),
]
const view = (id: string) => QUICK_VIEWS.find((entry) => entry.id === id)!

describe("quick views", () => {
  it("adds up the values of the one thing each view filters by", () => {
    expect(quickViewCount(view("all"), facets)).toBe(BigInt(40))
    expect(quickViewCount(view("unhealthy"), facets)).toBe(BigInt(4))
    expect(quickViewCount(view("differs"), facets)).toBe(BigInt(8))
  })

  it("gives no count before there is one", () => {
    expect(quickViewCount(view("all"), undefined)).toBeUndefined()
  })

  it("is on only when its filters are the only ones", () => {
    const drift = mergeFleetQuery(DEFAULT_FLEET_QUERY, { sync: ["out_of_sync"] })
    expect(isQuickView(drift, view("differs"))).toBe(true)
    expect(isQuickView(drift, view("all"))).toBe(false)
    expect(
      isQuickView(mergeFleetQuery(drift, { stages: ["prod"] }), view("differs")),
    ).toBe(false)
  })
})

describe("fleetSentence", () => {
  const say = (
    overrides: Partial<Parameters<typeof fleetSentence>[0]> = {},
  ) =>
    fleetSentence({
      total: BigInt(40),
      loaded: 40,
      facets,
      state: DEFAULT_FLEET_QUERY,
      ...overrides,
    })

  it("counts what is unhealthy and what is moving", () => {
    expect(say()).toBe("40 applications. 4 are unhealthy and 6 are moving.")
  })

  it("says all is well only when every application is healthy", () => {
    expect(say({ total: BigInt(30), facets: [facet("health", "healthy", 30)] })).toBe(
      "30 applications. All of them are healthy.",
    )
    expect(say({ total: BigInt(31), facets: [facet("health", "healthy", 30)] })).toBe(
      "31 applications.",
    )
  })

  it("leaves health out when the page is filtered by it, whose counts ignore the filter", () => {
    expect(
      say({
        total: BigInt(3),
        loaded: 3,
        state: mergeFleetQuery(DEFAULT_FLEET_QUERY, { health: ["degraded"] }),
      }),
    ).toBe("3 applications match.")
  })

  it("says how much of a long list is here", () => {
    expect(say({ loaded: 20 })).toMatch(/20 are loaded so far\.$/)
  })
})

it("reads index values as words", () => {
  expect(facetWords("sync", "out_of_sync")).toBe("Differs from Git")
  expect(facetWords("release", "awaiting_approval")).toBe("Awaiting approval")
})
