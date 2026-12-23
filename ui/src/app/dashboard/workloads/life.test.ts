import { describe, expect, it } from "vitest"

import { Workload, WorkloadRun } from "@/gen/paprika/v1/workloads_pb"
import { lasted, lifeOf, phaseMark, quantity, runTook, shareOfRequest, timeLeft, workloadsSay } from "./life"

const now = Date.parse("2026-12-10T12:00:00Z")
const stamp = (offset: number) => new Date(now + offset * 60_000).toISOString()

describe("a workload's life", () => {
  it("says how many there are, where, and which are in trouble", () => {
    const item = (phase: string, adapter = "sail") => new Workload({ phase, adapter })
    expect(workloadsSay([])).toBe("No sandbox is running here.")
    expect(workloadsSay([item("Ready")])).toBe("1 sandbox on Sail. It is ready.")
    expect(workloadsSay([item("Ready"), item("Failed", "boat"), item("Pending", "")])).toBe("3 sandboxes on 2 providers. 1 is ready, and 1 is in trouble.")
    expect(phaseMark("Provisioning")).toEqual({ tone: "progressing", label: "Getting ready" })
  })

  it("reads Kubernetes quantities and compares use with what was asked for", () => {
    expect(["500m", "2", "4Gi", "256Mi", "1.5", "", "lots", "1e3"].map(quantity)).toEqual([0.5, 2, 4 * 2 ** 30, 256 * 2 ** 20, 1.5, undefined, undefined, undefined])
    const base = { requestedCpu: "500m", requestedMemory: "1Gi" }
    expect(shareOfRequest(new Workload({ ...base, usage: { cpuMillicores: 750n } }))).toEqual({ cpu: 150, memory: undefined })
    expect(shareOfRequest(new Workload({ ...base, usage: { cpuMillicores: 0n, memoryBytes: 2n ** 29n } }))).toEqual({ cpu: 0, memory: 50 })
    expect(shareOfRequest(new Workload(base))).toEqual({ cpu: undefined, memory: undefined })
  })

  it("says how long is left, and nothing when no end is set", () => {
    expect(timeLeft(new Workload({ expiresAt: stamp(190) }), now)).toBe("3 h 10 min left")
    expect(timeLeft(new Workload({ expiresAt: stamp(-1) }), now)).toBe("Time is up")
    expect(timeLeft(new Workload(), now)).toBeUndefined()
    expect([53_000, 94_000, 1_080_000, 50 * 3_600_000].map(lasted)).toEqual(["53 s", "94 s", "18 min", "2 days"])
  })

  it("places now and each started run between its start and its end", () => {
    const runs = [
      new WorkloadRun({ name: "going", startedAt: stamp(-30) }),
      new WorkloadRun({ name: "done", startedAt: stamp(-60), finishedAt: stamp(-45) }),
      new WorkloadRun({ name: "waiting" }),
    ]
    const life = lifeOf(new Workload({ createdAt: stamp(-60), expiresAt: stamp(60) }), runs, now)
    expect(life?.now).toBe(50)
    expect(life?.runs.map(({ run, left, depth }) => [run.name, left, depth])).toEqual([["going", 25, 1], ["done", 0, 0.5]])
    expect(runTook(runs[2], now)).toBeUndefined()
    expect(lifeOf(new Workload({ createdAt: stamp(-60), expiresAt: stamp(-30) }), [], now)?.now).toBe(100)
    expect(lifeOf(new Workload(), [], now)).toBeUndefined()
  })
})
