import type { ComputePod, ComputeWorker, Workload, WorkloadCharge } from "@/gen/paprika/v1/workloads_pb"

type Reading = Pick<WorkloadCharge, "currency" | "amountMicros">

// A worker rate is a price per hour. A Sandbox charge covers the lifetime of
// one provider instance. Never combine these series or convert currencies.
export function priceTotals(values: (Reading | undefined)[]) {
  const totals = new Map<string, bigint>()
  let samples = 0
  for (const v of values) {
    if (!v || v.amountMicros < 0n || !/^[A-Z]{3}$/.test(v.currency)) continue
    totals.set(v.currency, (totals.get(v.currency) ?? 0n) + v.amountMicros)
    samples++
  }
  const amounts = [...totals].sort(([a], [b]) => a.localeCompare(b)).map(([currency, amountMicros]) => ({ currency, amountMicros }))
  return { samples, total: values.length, amounts }
}

export function chargesByAdapter(workloads: Workload[]) {
  const adapters = new Map<string, Workload[]>()
  for (const item of workloads) {
    const group = adapters.get(item.adapter) ?? []
    group.push(item)
    adapters.set(item.adapter, group)
  }
  return Array.from(adapters, ([adapter, items]) => ({
    adapter, ...priceTotals(items.map(item => item.usage?.accruedCharge)),
  })).sort((a, b) => a.adapter.localeCompare(b.adapter))
}

function currentUsage(workers: ComputeWorker[], field: "cpuMillicores" | "memoryBytes", now: number) {
  let sum = 0n
  let samples = 0
  for (const w of workers) {
    const age = now - Date.parse(w.usage?.observedAt ?? "")
    const value = w.usage?.[field]
    if (value === undefined || value < 0n || !Number.isFinite(age) || age < -5000 || age > (w.vm ? 20_000 : 60_000)) continue
    sum += value
    samples++
  }
  return { value: samples ? sum : undefined, samples, total: workers.length }
}

interface Group {
  provider: string
  runtime: string
  workers: ComputeWorker[]
  pods: ComputePod[]
}

function distribution(samples: number[]) {
  samples.sort((a, b) => a - b)
  const rank = (p: number): number | undefined => samples[Math.ceil(samples.length * p) - 1]
  return {samples: samples.length, p50Ms: rank(.5), p95Ms: rank(.95)}
}

function byController(pods: ComputePod[]) {
  const groups = new Map<string, ComputePod[]>()
  for (const pod of pods) {
    const list = groups.get(pod.controllerKind) ?? []
    list.push(pod)
    groups.set(pod.controllerKind, list)
  }
  return Array.from(groups, ([controller, members]) => {
    const startup: number[] = [], scheduled: number[] = [], afterPlacement: number[] = []
    let slowest: ComputePod | undefined
    for (const pod of members) {
      const ms = pod.startupMillis
      if (ms === undefined || ms < 0n || ms > BigInt(Number.MAX_SAFE_INTEGER)) continue
      startup.push(Number(ms))
      if (!slowest || ms > (slowest.startupMillis ?? 0n)) slowest = pod
      const placed = pod.scheduledMillis
      if (placed !== undefined && placed >= 0n && placed <= ms) {
        scheduled.push(Number(placed))
        afterPlacement.push(Number(ms - placed))
      }
    }
    return {controller, pods: members.length, startup: distribution(startup), scheduled: distribution(scheduled),
      afterPlacement: distribution(afterPlacement), slowest: slowest && {
        uid:slowest.uid, name:slowest.name, namespace:slowest.namespace, startupMs:Number(slowest.startupMillis),
      }}
  }).sort((a,b) => (b.startup.p95Ms ?? -1) - (a.startup.p95Ms ?? -1) || a.controller.localeCompare(b.controller))
}

function evidence({ provider, runtime, workers, pods }: Group, now: number) {
  // Nearest rank over individual observed Pods. A same-second observation is
  // valid. A missing observation cannot be turned into a zero.
  const starts: number[] = []
  let latest: ComputePod | undefined
  let traced = 0
  for (const pod of pods) {
    const ms = pod.startupMillis
    if (ms !== undefined && ms >= 0n && ms <= BigInt(Number.MAX_SAFE_INTEGER)) starts.push(Number(ms))
    if (pod.traceId) {
      traced++
      if (!latest || Date.parse(pod.createdAt) > Date.parse(latest.createdAt)) latest = pod
    }
  }
  return {
    runtime, provider, workers: workers.length, ready: workers.filter(w => w.health === "Ready").length,
    pods: pods.length, failed: pods.filter(p => p.phase === "Failed").length, traced,
    latest: latest && { uid: latest.uid, name: latest.name, namespace: latest.namespace, traceId: latest.traceId },
    cpu: currentUsage(workers, "cpuMillicores", now), memory: currentUsage(workers, "memoryBytes", now),
    rate: priceTotals(workers.map(w => w.hourlyRate)),
    startup: distribution(starts), byController: byController(pods),
  }
}

export type ProviderEvidence = ReturnType<typeof evidence>

export function providerEvidence(workers: ComputeWorker[], pods: ComputePod[], now: number) {
  const groups = new Map<string, Group>()
  function group(runtime: string, provider: string): Group {
    const key = JSON.stringify([runtime, provider])
    const existing = groups.get(key)
    if (existing) return existing
    const next = { provider, runtime, workers: [], pods: [] }
    groups.set(key, next)
    return next
  }
  for (const w of workers) group(w.runtime, w.provider).workers.push(w)
  for (const p of pods) group(p.runtime, p.provider).pods.push(p)
  return Array.from(groups.values(), g => evidence(g, now)).sort((a, b) =>
    a.provider.localeCompare(b.provider) || a.runtime.localeCompare(b.runtime))
}

export function startupDuration(ms?: number) {
  if (ms === undefined) return "—"
  if (ms < 1000) return ms + " ms"
  return (ms / 1000).toLocaleString(undefined, { maximumFractionDigits: 3 }) + " s"
}
