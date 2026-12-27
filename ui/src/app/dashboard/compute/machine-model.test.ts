import { describe, expect, it } from "vitest"

import { ComputePod, ComputeWorker } from "@/gen/paprika/v1/workloads_pb"
import { ageText, machineMark, machinesSay, machineUse, places, podMark, sortMachines } from "./machine-model"

const now = Date.parse("2026-12-10T12:05:00Z")
const stamp = (age: number) => new Date(now - age).toISOString()
const gib = 1n << 30n
const sandbox = (name: string, extra: object = {}) => new ComputeWorker({
  name, provider: "boat", runtime: "sandbox", health: "Ready", allocatablePods: 4,
  usage: { observedAt: stamp(5_000), cpuMillicores: 1000n, memoryBytes: gib },
  vm: { cpuCapacityMillicores: 4000n, memoryCapacityBytes: 8n * gib, memoryAvailableBytes: 2n * gib, diskCapacityBytes: 10n * gib, diskAvailableBytes: gib },
  ...extra,
})

describe("machines", () => {
  it("says how many are ready, which need a look and what they cost", () => {
    const usd = { currency: "USD", amountMicros: 100_000n }
    expect(machinesSay([], now)).toBe("No machine has reported yet.")
    expect(machinesSay([sandbox("a")], now)).toBe("The only machine is ready.")
    expect(machinesSay([sandbox("a", { hourlyRate: usd }), sandbox("b", { hourlyRate: usd })], now))
      .toBe("All 2 machines are ready. Together they cost USD 0.20 an hour.")
    expect(machinesSay([sandbox("a", { hourlyRate: usd }), sandbox("b", { health: "Not ready" }), sandbox("c")], now))
      .toBe("2 of 3 machines are ready. b needs a look. The one with a price costs USD 0.10 an hour.")
  })

  it("measures a sandbox against its size and a node against what it can hand out", () => {
    const vm = machineUse(sandbox("a"), now)
    expect([vm.cpu.percent, vm.memory.percent, vm.disk.percent]).toEqual([25, 75, 90])
    const node = machineUse(new ComputeWorker({ runtime: "kubernetes", allocatableCpuMillicores: 2000n, allocatableMemoryBytes: 4n * gib,
      usage: { observedAt: stamp(55_000), cpuMillicores: 500n, memoryBytes: gib } }), now)
    expect([node.cpu.percent, node.memory.percent, node.disk.percent]).toEqual([25, 25, undefined])
  })

  it("leaves an old reading out and never turns it into zero", () => {
    const use = machineUse(sandbox("a", { usage: { observedAt: stamp(20_001), cpuMillicores: 1000n } }), now)
    expect(use.fresh).toBe(false)
    expect(use.cpu).toEqual({ used: undefined, total: 4000n, percent: undefined })
  })

  it("trusts a provider's trouble only while it is fresh, and puts it first", () => {
    const sick = (age: number) => sandbox("z", { vm: { providerState: "running", providerHealth: "degraded", providerObservedAt: stamp(age) } })
    expect(machineMark(sick(10_000), now)).toEqual({ tone: "degraded", label: "Boat says running, degraded" })
    expect(machineMark(sick(120_000), now).label).toBe("Ready")
    expect(sortMachines([sandbox("a"), sick(10_000)], now).map(worker => worker.name)).toEqual(["z", "a"])
  })

  it("counts places by what the machine says, including pods it cannot show", () => {
    const pods = [new ComputePod({ worker: "a", uid: "1", phase: "Running" }), new ComputePod({ worker: "a", uid: "2", phase: "Succeeded" }), new ComputePod({ worker: "b", uid: "3" })]
    expect(places(sandbox("a", { assignedPods: 3 }), pods)).toMatchObject({ total: 4, used: 3, hidden: 2, free: 1 })
    expect(places(sandbox("a"), pods)).toMatchObject({ used: undefined, hidden: 0, free: undefined })
  })

  it("reads ages in their largest unit", () => {
    expect([8_000, 253_000, 720_000, 7_200_000, 260_000_000].map(ageText)).toEqual(["8 s", "4 min 13 s", "12 min", "2 h", "3 days"])
  })

  it("does not call a pod working because its phase is Running", () => {
    expect(podMark(new ComputePod({ phase: "Running", ready: false, reason: "CrashLoopBackOff" }))).toEqual({ tone: "degraded", label: "Not ready" })
    expect(podMark(new ComputePod({ phase: "Running", ready: true }))).toEqual({ tone: "healthy", label: "Ready" })
    expect(podMark(new ComputePod({ phase: "Pending" }))).toEqual({ tone: "pending", label: "Pending" })
  })
})
