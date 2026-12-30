import type { ComputePod, ComputeWorker } from "@/gen/paprika/v1/workloads_pb"
import type { StatusTone } from "@/lib/status-tone"

import { charge, tone } from "../workloads/workload-model"
import { providerName, runtimes } from "./compute-model"
import { priceTotals } from "./provider-evidence"

const pendingStates = ["pending", "creating", "starting", "provisioning", "hydrating", "stopping", "resuming", "recovering", "deleting"]
const failedStates = ["stopped", "deleted", "terminated", "error", "failed", "not-found"]
const providerWords: Record<string, string> = { ok: "healthy", "not-found": "missing" }

/** How old a reading may be before it stops counting, in milliseconds. */
export const trust = { guest: 20_000, node: 60_000, provider: 90_000 } as const
export const guestTrust = (worker: ComputeWorker) => (worker.vm ? trust.guest : trust.node)

export function ageOf(stamp: string | undefined, now: number) {
  const at = Date.parse(stamp ?? "")
  return Number.isFinite(at) ? Math.max(0, now - at) : undefined
}

export function recent(stamp: string | undefined, maxAge: number, now: number) {
  const age = now - Date.parse(stamp ?? "")
  return age >= -5_000 && age <= maxAge
}

/** An age in its largest unit: 8 s, 4 min, 3 h, 12 days. */
export function ageParts(ms: number): { value: number; unit: string } {
  const seconds = Math.floor(ms / 1000)
  if (seconds < 60) return { value: seconds, unit: "s" }
  if (seconds < 3600) return { value: Math.floor(seconds / 60), unit: "min" }
  if (seconds < 48 * 3600) return { value: Math.floor(seconds / 3600), unit: "h" }
  return { value: Math.floor(seconds / 86_400), unit: "days" }
}

export function ageText(ms: number) {
  const { value, unit } = ageParts(ms)
  const rest = Math.floor(ms / 1000) % 60
  return unit === "min" && value < 10 && rest ? `${value} min ${rest} s` : `${value} ${unit}`
}

/** Not ready, or the provider reports trouble it has confirmed lately. */
export function needsLook(worker: ComputeWorker, now: number) {
  const vm = worker.vm
  return worker.health !== "Ready" || (!!vm && recent(vm.providerObservedAt, trust.provider, now) &&
    (["degraded", "unhealthy"].includes(vm.providerHealth) || failedStates.includes(vm.providerState)))
}

export interface MachineUse {
  used?: bigint
  total?: bigint
  percent?: number
}

function share(used?: bigint, total?: bigint): MachineUse {
  const percent = used !== undefined && used >= 0n && total && total > 0n
    ? Math.min(100, Math.round((100 * Number(used)) / Number(total))) : undefined
  return { used, total, percent }
}

function taken(total?: bigint, available?: bigint) {
  return total !== undefined && available !== undefined && available <= total && available >= 0n
    ? total - available : undefined
}

/**
 * What the machine uses now. A sandbox machine is measured against its whole
 * size. A Kubernetes machine reports no size, so it is measured against what
 * it can hand out. Old readings are left out.
 */
export function machineUse(worker: ComputeWorker, now: number) {
  const { usage, vm } = worker
  const fresh = recent(usage?.observedAt, guestTrust(worker), now)
  const reading = fresh ? usage : undefined
  if (!vm) {
    return {
      fresh,
      cpu: share(reading?.cpuMillicores, worker.allocatableCpuMillicores),
      memory: share(reading?.memoryBytes, worker.allocatableMemoryBytes),
      disk: share(),
    }
  }
  return {
    fresh,
    cpu: share(reading?.cpuMillicores, vm.cpuCapacityMillicores),
    memory: share(reading && (taken(vm.memoryCapacityBytes, vm.memoryAvailableBytes) ?? reading.memoryBytes), vm.memoryCapacityBytes),
    disk: share(reading && taken(vm.diskCapacityBytes, vm.diskAvailableBytes), vm.diskCapacityBytes),
  }
}

export interface Mark {
  tone: StatusTone
  label: string
}

/** What the provider's own API says. Nothing when it has said nothing. */
export function providerMark(worker: ComputeWorker, now: number): Mark | undefined {
  const vm = worker.vm
  if (!vm) return undefined
  if (vm.providerObservedAt && !recent(vm.providerObservedAt, trust.provider, now)) {
    return { tone: "unknown", label: "Has not answered lately" }
  }
  const words = [vm.providerState, vm.providerHealth].filter(Boolean).map(word => providerWords[word] ?? word)
  if (!words.length) return undefined
  const mark: StatusTone = failedStates.includes(vm.providerState) || vm.providerHealth === "unhealthy" ? "failed"
    : vm.providerHealth === "degraded" ? "degraded"
      : pendingStates.includes(vm.providerState) ? "pending" : vm.providerHealth === "ok" ? "healthy" : "unknown"
  const text = words.join(", ")
  return { tone: mark, label: text.charAt(0).toUpperCase() + text.slice(1) }
}

/** The machine's state in one mark. A ready machine with a provider problem says so. */
export function machineMark(worker: ComputeWorker, now: number): Mark {
  if (worker.health !== "Ready") {
    const label = worker.reason === "HeartbeatExpired" ? "Heartbeat is late" : worker.health || "Not reported"
    return { tone: worker.health === "Not ready" ? "degraded" : tone(worker.health), label }
  }
  if (needsLook(worker, now)) {
    const provider = providerMark(worker, now)
    if (provider) return { ...provider, label: `${providerName(worker.provider)} says ${provider.label.toLowerCase()}` }
  }
  return { tone: "healthy", label: "Ready" }
}

/** A pod whose containers keep crashing is still in the Running phase, so that phase alone does not say it works. */
export const podMark = (pod: ComputePod): Mark => {
  if (!pod.ready && pod.phase === "Running") return { tone: "degraded", label: "Not ready" }
  return { tone: tone(pod.ready ? "Ready" : pod.phase), label: pod.ready ? "Ready" : pod.phase || "Not reported" }
}

export const isFinished = (pod: ComputePod) => ["Succeeded", "Failed"].includes(pod.phase)

/** What needs a look first, then by how it runs, who provides it and its name. */
export function sortMachines(workers: ComputeWorker[], now: number) {
  const order = (worker: ComputeWorker) => runtimes.findIndex(item => item.id === worker.runtime)
  return [...workers].sort((a, b) =>
    Number(needsLook(b, now)) - Number(needsLook(a, now)) || order(a) - order(b) ||
    a.provider.localeCompare(b.provider) || a.name.localeCompare(b.name))
}

export const plural = (count: number, one: string, many = one + "s") => `${count.toLocaleString()} ${count === 1 ? one : many}`

/** The page's first sentence: how many are ready, which are not, what they cost. */
export function machinesSay(workers: ComputeWorker[], now: number, noun = "machine") {
  if (!workers.length) return `No ${noun} has reported yet.`
  const ready = workers.filter(worker => worker.health === "Ready").length
  const look = workers.filter(worker => needsLook(worker, now))
  const parts = [ready === workers.length
    ? workers.length === 1 ? `The only ${noun} is ready.` : `All ${workers.length} ${noun}s are ready.`
    : `${ready} of ${plural(workers.length, noun)} ${ready === 1 ? "is" : "are"} ready.`]
  if (look.length === 1) parts.push(`${look[0].name} needs a look.`)
  else if (look.length) parts.push(`${look.length} need a look.`)
  const price = priceTotals(workers.map(worker => worker.hourlyRate))
  if (price.samples) {
    const total = price.amounts.map(amount => charge(amount)).join(" and ")
    const who = price.samples === price.total
      ? price.total === 1 ? "It costs" : "Together they cost"
      : price.samples === 1 ? "The one with a price costs" : `The ${price.samples} with a price cost`
    parts.push(`${who} ${total} an hour.`)
  }
  return parts.join(" ")
}

/** The places on a machine: which pods hold them, and how many are left. */
export function places(worker: ComputeWorker, pods: ComputePod[]) {
  const here = pods.filter(pod => pod.worker === worker.name && !isFinished(pod))
  const total = worker.allocatablePods
  // Pods in namespaces this person cannot see still take a place.
  const known = worker.assignedPods
  const used = known === undefined ? undefined : Math.max(known, here.length)
  return { here, total, used, hidden: used === undefined ? 0 : used - here.length, free: used === undefined ? undefined : Math.max(0, total - used) }
}
