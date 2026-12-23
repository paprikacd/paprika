import type { ComputePod } from "@/gen/paprika/v1/workloads_pb"

const usable = (value?: bigint): value is bigint => value !== undefined && value >= 0n && value <= BigInt(Number.MAX_SAFE_INTEGER)

export interface StartupStep {
  name: string
  /** Milliseconds since the pod was asked for. */
  from: number
  to: number
}

/** The parts of a start that were timed. Only placement is reported apart from the rest. */
export function startupSteps(pod: Pick<ComputePod, "startupMillis" | "scheduledMillis">): StartupStep[] {
  if (!usable(pod.startupMillis)) return []
  const total = Number(pod.startupMillis)
  if (!usable(pod.scheduledMillis) || pod.scheduledMillis > pod.startupMillis) return [{ name: "From asked for to started", from: 0, to: total }]
  const placed = Number(pod.scheduledMillis)
  return [{ name: "Finding a place", from: 0, to: placed }, { name: "After placement", from: placed, to: total }]
}

export const startupMs = (pod: ComputePod) => usable(pod.startupMillis) ? Number(pod.startupMillis) : undefined

/** Round marks from zero for an axis that ends at or after `max`. */
export function ticks(max: number, count = 6) {
  if (max <= 0) return [0]
  const rough = max / count
  const size = 10 ** Math.floor(Math.log10(rough))
  const step = [1, 2, 5, 10].map(factor => factor * size).find(value => value >= rough) ?? rough
  return Array.from({ length: Math.ceil(max / step) + 1 }, (_, index) => index * step)
}

/** The pods this one can fairly be timed against: same provider, same way of running, same kind of owner. */
export function peersOf(pod: ComputePod, pods: ComputePod[]) {
  return pods.filter(other => other.provider === pod.provider && other.runtime === pod.runtime &&
    other.controllerKind === pod.controllerKind && startupMs(other) !== undefined)
    .sort((a, b) => Number(startupMs(a)) - Number(startupMs(b)))
}
