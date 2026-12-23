import type { Workload, WorkloadCharge } from "@/gen/paprika/v1/workloads_pb"
import type { FleetFacetBucket, getFleetClient } from "@/lib/fleet-client"
import type { StatusTone } from "@/lib/status-tone"

import { providerName } from "../compute/compute-model"

export type WorkloadClient = Pick<ReturnType<typeof getFleetClient>,
  "listWorkloads" | "getWorkload" | "createWorkload" | "createWorkloadRun" | "terminateWorkload">

const tones: Record<string, StatusTone> = {
  Ready: "healthy", Succeeded: "healthy", Provisioning: "progressing", Running: "progressing",
  Degraded: "degraded", Failed: "failed", Terminating: "degraded", Pending: "pending",
}

export function tone(phase: string): StatusTone { return tones[phase] ?? "unknown" }
export function placement(item: Workload) {
  if (item.adapter) return providerName(item.adapter)
  return ["Pending", "Provisioning"].includes(item.phase) ? "No place yet" : "Unbound"
}
export const unreported = "Not reported"

export function cpu(value?: bigint) {
  return value === undefined ? unreported : `${value.toLocaleString()} mCPU`
}

export function memory(value?: bigint) {
  if (value === undefined) return unreported
  if (value < 1024n) return `${value} B`
  const units = ["KiB", "MiB", "GiB", "TiB"]
  let n = Number(value) / 1024
  let unit = 0
  while (n >= 1024 && unit < units.length - 1) { n /= 1024; unit++ }
  return `${n.toLocaleString(undefined, { maximumFractionDigits: 1 })} ${units[unit]}`
}

export function charge(value?: Pick<WorkloadCharge, "amountMicros" | "currency">) {
  if (!value) return unreported
  // Preserve tiny charges and integer precision through int64's full range.
  const micros = value.amountMicros
  const fraction = (micros % 1_000_000n).toString().padStart(6, "0").replace(/0+$/, "").padEnd(2, "0")
  return `${value.currency} ${(micros / 1_000_000n).toLocaleString()}.${fraction}`
}

export function timestamp(value: string) {
  return value ? new Date(value).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", timeZoneName: "short" }) : unreported
}

export function projectFacets(items: Workload[]): FleetFacetBucket[] {
  const result = new Map<string, FleetFacetBucket>()
  for (const item of items) {
    const id = `${item.namespace}/${item.project}`
    const entry = result.get(id)
    if (entry) entry.count++
    else result.set(id, { dimension: "project", object: { namespace: item.namespace, name: item.project }, label: id, count: 1n })
  }
  return [...result.values()]
}
