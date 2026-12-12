import { describe, expect, it } from "vitest"
import { ComputePod, ComputeWorker, Workload } from "@/gen/paprika/v1/workloads_pb"
import { chargesByAdapter, priceTotals, providerEvidence } from "./provider-evidence"

const now = Date.parse("2026-12-10T12:05:00Z")
const stamp = (age: number) => new Date(now - age).toISOString()
const placement = { provider: "example", runtime: "sandbox" }

describe("provider comparison", () => {
  it("uses nearest ranks for observed startup and keeps runtime, missing, zero and trace coverage distinct", () => {
    const pods = Array.from({length: 20}, (_, index) => new ComputePod({
      ...placement, uid: String(index), startupMillis: BigInt(index * 100),
      traceId: index % 2 ? "a".repeat(32) : "", createdAt: stamp(index * 1000),
    }))
    pods.push(new ComputePod({...placement, phase: "Failed"}), new ComputePod({...placement, runtime: "instance"}))
    const rows = providerEvidence([new ComputeWorker({...placement, health:"Ready"})], pods.reverse(), now)
    expect(rows).toHaveLength(2)
    expect(rows[0].startup).toEqual({ samples: 0, p50Ms: undefined, p95Ms: undefined })
    expect(rows[1]).toMatchObject({ pods: 21, failed: 1, traced: 10, ready: 1, latest: {uid: "1"},
      startup: {samples: 20, p50Ms: 900, p95Ms: 1800} })
  })

  it("computes paired stage intervals before percentiles and never adds or subtracts ranks", () => {
    const samples = [[9000n, 9000n], [8000n, 0n], [1000n, 1500n], [5000n, undefined]] as const
    const pods = samples.map(([startupMillis, scheduledMillis], i) => new ComputePod({
      ...placement, uid:String(i), controllerKind:"Job", startupMillis, scheduledMillis,
    }))
    pods.push(new ComputePod({...placement, controllerKind:"ReplicaSet"}))
    const [jobs, replicas] = providerEvidence([], pods, now)[0].byController
    expect(jobs).toMatchObject({controller:"Job", startup:{samples:4, p95Ms:9000}, slowest:{uid:"0"},
      scheduled:{samples:2,p95Ms:9000}, afterPlacement:{samples:2,p95Ms:8000,p50Ms:0}})
    expect(replicas.startup.samples).toBe(0)
  })

  it("checks sample freshness, including future timestamps, and keeps CPU separate from memory", () => {
    const workers = [new ComputeWorker({...placement, vm: {}, usage:{observedAt:stamp(20001), cpuMillicores:100n}}),
      new ComputeWorker({...placement, vm: {}, usage:{observedAt:stamp(20000), memoryBytes:0n}}),
      new ComputeWorker({...placement, vm: {}, usage:{observedAt:stamp(-5500), cpuMillicores:100n}}),
      new ComputeWorker({...placement, runtime:"kubernetes", usage:{observedAt:stamp(55000), cpuMillicores:20n}})]
    const [native, vm] = providerEvidence(workers, [], now)
    expect(native.cpu).toEqual({value:20n, total:1, samples:1})
    expect(vm.cpu).toEqual({value:undefined, total:3, samples:0})
    expect(vm.memory).toEqual({value:0n, total:3, samples:1})
  })

  it("does not convert currencies, round away micros, or bill a worker rate for each Pod", () => {
    const usd = {currency:"USD", amountMicros:1n}
    const aud = {currency:"AUD", amountMicros:0n}
    const big = 9_100_000_000_000_000n
    expect(priceTotals([usd, aud, undefined, {...usd, amountMicros:big}, {...usd, currency:"bad"}, {...usd, amountMicros:-1n}]))
      .toEqual({samples:3, total:6, amounts:[aud, {...usd, amountMicros:big + 1n}]})
    const workers = [new ComputeWorker({...placement, hourlyRate:usd}), new ComputeWorker(placement)]
    const row = providerEvidence(workers, [new ComputePod(placement), new ComputePod(placement)], now)[0]
    expect(row.rate).toEqual({samples:1, total:2, amounts:[usd]})
    expect(chargesByAdapter([new Workload({adapter:"demo", usage:{accruedCharge:aud}}), new Workload({adapter:"demo"})]))
      .toEqual([{adapter:"demo", samples:1, total:2, amounts:[aud]}])
  })
})
