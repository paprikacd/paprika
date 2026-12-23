import { FleetHealth, type GetSystemStatusResponse } from "@/gen/paprika/v1/api_pb"
import type { FleetQueryState } from "@/lib/fleet-query"

import { plural } from "./data-state"

const COUNT_WORDS = ["No", "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine"]

/** The first thing to know: whether anything here is yours to deal with. */
export function headline(attention: bigint): string {
  const count = Number(attention)
  if (count === 0) return "Nothing needs you."
  return `${COUNT_WORDS[count] ?? count.toLocaleString()} ${count === 1 ? "thing needs" : "things need"} you.`
}

/**
 * How the fleet stands. The counts are the whole fleet's whatever the page is
 * narrowed to, so a narrowed page says which of the two it is talking about.
 */
export function standing(status: GetSystemStatusResponse, inScope?: bigint): string {
  if (status.total === BigInt(0)) return "Paprika knows no applications yet."
  const total = Number(status.total)
  const healthy = countOf(status, FleetHealth.HEALTHY)
  const moving = Number(countOf(status, FleetHealth.PROGRESSING))
  const sentence = `${healthy.toLocaleString()} of ${total.toLocaleString()} ${plural(total, "application")} ${total === 1 ? "is" : "are"} healthy`
  const rest = moving > 0 ? `, and ${moving.toLocaleString()} ${moving === 1 ? "is" : "are"} moving` : ""
  return inScope === undefined
    ? `${sentence}${rest}.`
    : `${sentence}${rest}, across the whole fleet. The map below is narrowed to ${inScope.toLocaleString()}.`
}

/** Whether the page looks at part of the fleet only. */
export function isNarrowed(state: FleetQueryState): boolean {
  return (
    state.q !== "" ||
    [
      state.projects,
      state.clusters,
      state.stages,
      state.namespaces,
      state.health,
      state.sync,
      state.release,
      state.rollout,
      state.sources,
    ].some((values) => values.length > 0)
  )
}

function countOf(status: GetSystemStatusResponse, health: FleetHealth): bigint {
  return status.health.find((bucket) => bucket.health === health)?.count ?? BigInt(0)
}
