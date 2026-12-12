import { describe, expect, it } from "vitest"
import { GetWorkloadResponse } from "@/gen/paprika/v1/api_pb"
import { workloadDetailInterval, workloadInventoryInterval } from "./workload-observation"

describe("bounded workload observation", () => {
  it("refreshes inventory for the newly created workload and backs off after readiness or an error", () => {
    const create = { kind: "create", uid: "workload", until: Date.now() + 10_000 } as const
    expect(workloadInventoryInterval(create, undefined, 60_000, false)).toBe(1_000)
    expect(workloadInventoryInterval(create, "Provisioning", 15_000, false)).toBe(1_000)
    expect(workloadInventoryInterval(create, "Ready", 60_000, false)).toBe(60_000)
    expect(workloadInventoryInterval(create, undefined, 60_000, true)).toBe(60_000)
  })

  it("follows only the submitted run and leaves the fast cadence after it ends or the window expires", () => {
    const run = { kind: "run", uid: "workload", name: "new", until: Date.now() + 10_000 } as const
    const prior = new GetWorkloadResponse({ runs: [{ name: "old", phase: "Succeeded" }] })
    const running = new GetWorkloadResponse({ runs: [{ name: "new", phase: "Running" }] })
    const finished = new GetWorkloadResponse({ runs: [{ name: "new", phase: "Succeeded" }, { name: "old", phase: "Running" }] })
    expect(workloadDetailInterval(run, prior, false)).toBe(1_000)
    expect(workloadDetailInterval(run, running, false)).toBe(1_000)
    expect(workloadDetailInterval(run, finished, false)).toBe(15_000)
    expect(workloadDetailInterval({ ...run, until: Date.now() - 1 }, running, false)).toBe(15_000)
  })
})
