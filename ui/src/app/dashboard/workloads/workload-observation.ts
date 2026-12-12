import type { GetWorkloadResponse } from "@/gen/paprika/v1/api_pb"
import { FOCUSED_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"

const ACTIVE_REFRESH_MS = 1_000

export type WorkloadObservation =
  | { kind: "create"; uid: string; until: number }
  | { kind: "run"; uid: string; until: number; name: string }

export function awaitingWorkload(phase: string | undefined) {
  return !phase || phase === "Pending" || phase === "Provisioning"
}

export function workloadDetailInterval(observation: WorkloadObservation | undefined, detail: GetWorkloadResponse | undefined, failed: boolean) {
  if (!observation || failed || Date.now() >= observation.until) return FOCUSED_REFRESH_INTERVAL_MS
  if (observation.kind === "create") {
    return awaitingWorkload(detail?.workload?.phase) ? ACTIVE_REFRESH_MS : FOCUSED_REFRESH_INTERVAL_MS
  }
  const run = detail?.runs.find(item => item.name === observation.name)
  return !run || run.phase === "Pending" || run.phase === "Running" ? ACTIVE_REFRESH_MS : FOCUSED_REFRESH_INTERVAL_MS
}

export function workloadInventoryInterval(observation: WorkloadObservation | undefined, phase: string | undefined, fallback: number, failed: boolean) {
  return observation?.kind === "create" && !failed && Date.now() < observation.until && awaitingWorkload(phase)
    ? ACTIVE_REFRESH_MS : fallback
}
