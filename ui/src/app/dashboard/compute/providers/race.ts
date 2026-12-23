import type { ComputePod } from "@/gen/paprika/v1/workloads_pb"
import type { ProviderEvidence } from "../provider-evidence"
import { startupMs } from "../startup-steps"

export type Metric = "startup" | "cpu" | "memory"

/** Only the slowest starts are drawn, so a big fleet stays readable. */
export const drawn = 8
const rowHeight = 16
const laneMin = 76

export interface Lane {
  row: ProviderEvidence
  key: string
  /** The slowest timed pods, quickest first. */
  pods: ComputePod[]
  /** Timed pods that are quicker than the ones drawn. */
  quicker: number
  height: number
  value?: number
}

export function metricValue(row: ProviderEvidence, metric: Metric) {
  if (metric === "startup") return row.startup.p95Ms
  const usage = metric === "cpu" ? row.cpu : row.memory
  // Compare complete totals only. Partial readings stay in the table.
  return usage.value !== undefined && usage.samples === usage.total ? Number(usage.value) : undefined
}

export function lanes(rows: ProviderEvidence[], pods: ComputePod[], metric: Metric): Lane[] {
  return rows.map(row => {
    const timed = metric !== "startup" ? [] : pods
      .filter(pod => pod.provider === row.provider && pod.runtime === row.runtime && startupMs(pod) !== undefined)
      .sort((a, b) => Number(startupMs(a)) - Number(startupMs(b)))
    const shown = timed.slice(-drawn)
    return { row, key: JSON.stringify([row.runtime, row.provider]), pods: shown, quicker: timed.length - shown.length,
      height: Math.max(laneMin, shown.length * rowHeight + 28), value: metricValue(row, metric) }
  })
}

/** The line's branches: from one point at the left to the middle of each lane. */
export function branches(heights: number[]) {
  const total = heights.reduce((sum, height) => sum + height, 0)
  const start = total / 2
  let top = 0
  const path = heights.map(height => {
    const middle = top + height / 2
    top += height
    return `M0 ${start}C46 ${start} 40 ${middle} 90 ${middle}`
  }).join("")
  return { total, start, path }
}
