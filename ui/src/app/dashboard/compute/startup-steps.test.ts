import { describe, expect, it } from "vitest"

import { ComputePod } from "@/gen/paprika/v1/workloads_pb"
import { spanFor } from "./last-word"
import { providerEvidence } from "./provider-evidence"
import { branches, drawn, lanes } from "./providers/race"
import { peersOf, startupSteps, ticks } from "./startup-steps"

const pod = (uid: string, startupMillis?: bigint, scheduledMillis?: bigint, extra = {}) =>
  new ComputePod({ uid, name: uid, provider: "boat", runtime: "sandbox", controllerKind: "Job", startupMillis, scheduledMillis, ...extra })

describe("start times", () => {
  it("splits a start only when the placement time fits inside it", () => {
    expect(startupSteps(pod("a", 5000n, 400n)).map(step => [step.from, step.to])).toEqual([[0, 400], [400, 5000]])
    expect(startupSteps(pod("a", 1000n, 1500n))).toHaveLength(1)
    expect(startupSteps(pod("a", 0n, 0n)).map(step => step.to)).toEqual([0, 0])
    expect(startupSteps(pod("a"))).toEqual([])
  })

  it("times a pod only against pods like it", () => {
    const own = pod("a", 3000n)
    const others = [own, pod("b", 1000n), pod("c"), pod("d", 10n, 0n, { controllerKind: "ReplicaSet" })]
    expect(peersOf(own, others).map(item => item.uid)).toEqual(["b", "a"])
  })

  it("draws the slowest starts, says how many it leaves out and has round marks", () => {
    const pods = Array.from({ length: drawn + 3 }, (_, index) => pod(String(index), BigInt(index * 1000)))
    const [lane] = lanes(providerEvidence([], pods, 0), pods, "startup")
    expect(lane.pods.map(item => item.uid)).toEqual(["3", "4", "5", "6", "7", "8", "9", "10"])
    expect(lane.quicker).toBe(3)
    expect(ticks(11_800)).toEqual([0, 2000, 4000, 6000, 8000, 10_000, 12_000])
    expect(branches([80, 120])).toMatchObject({ total: 200, start: 100 })
  })

  it("leaves room before the oldest reading", () => {
    expect(spanFor(8_000)).toBe(60_000)
    expect(spanFor(253_000)).toBe(600_000)
  })
})
