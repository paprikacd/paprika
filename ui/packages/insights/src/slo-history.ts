// How an objective's allowance was spent, and how fast it burned, over time. The readings are the objective's own counters
// at a regular step, so nothing here is estimated and a step with no reading stays a gap. Pure functions, no requests.
import type { QueryResult } from "./schema"
import { compileSloWindows, labelsKey, sloGroupLabels, sloPeriodSeconds, type SloBurn, type SloConfig, type SloGroup } from "./slo"

const HOUR = 3600
const DAY = 86400

/** A read-only query over a range. Bounds are Unix seconds. */
export interface SloRangeQuery {
  query: string
  start: number
  end: number
  step: number
}

export interface SloStep {
  startMs: number
  endMs: number
  /** Null when the source has no reading for this step. */
  total: number | null
  bad: number | null
}

export interface SloSpendStep extends SloStep {
  availability: number | null
  /** The share of the whole period's allowance this step spent, in percent. */
  cost: number | null
  /** What was left of the allowance at the end of this step, in percent. Below zero once it is overspent. */
  left: number
}

/** The allowance is followed a day at a time, or an hour at a time when the whole period is one day. */
export function sloSpendUnit(config: SloConfig): { window: "1d" | "1h"; seconds: number } {
  return config.period === "1d" ? { window: "1h", seconds: HOUR } : { window: "1d", seconds: DAY }
}

/** Asks for each day of the period ending at `end`, counted with the objective's own selectors. */
export function sloSpendQuery(config: SloConfig, end: number): SloRangeQuery {
  const { window, seconds } = sloSpendUnit(config)
  return { query: compileSloWindows(config, [window]), start: end - sloPeriodSeconds(config.period) + seconds, end, step: seconds }
}

type Reading = { total?: number; bad?: number }

/** One window's readings of one group, by timestamp. A sample that is not a finite number is no reading. */
function readingsOf(result: QueryResult | undefined, window: string, labels: Record<string, string>): Map<number, Reading> {
  const out = new Map<number, Reading>()
  const wanted = labelsKey(labels)
  for (const series of result?.series ?? []) {
    const part = series.labels.slo_part
    if (series.labels.slo_window !== window || (part !== "total" && part !== "bad")) continue
    if (labelsKey(sloGroupLabels(series.labels)) !== wanted) continue
    for (const { timestamp, value } of series.points) {
      if (value === null || !Number.isFinite(value)) continue
      const reading = out.get(timestamp) ?? {}
      reading[part] ??= value
      out.set(timestamp, reading)
    }
  }
  return out
}

/** Each step of the period in order. The step at a timestamp counts the time that ended there. */
export function sloSpendSteps(config: SloConfig, result: QueryResult | undefined, group: SloGroup, end: number): SloSpendStep[] {
  const { window, seconds } = sloSpendUnit(config)
  const readings = readingsOf(result, window, group.labels)
  const count = sloPeriodSeconds(config.period) / seconds
  const allowed = group.allowed
  let spent = 0
  return Array.from({ length: count }, (_, index) => {
    const endMs = (end - (count - 1 - index) * seconds) * 1000
    const reading = readings.get(endMs)
    const total = reading?.total ?? null
    const bad = reading?.bad ?? null
    const cost = bad === null || !allowed ? null : (100 * bad) / allowed
    spent += cost ?? 0
    return {
      startMs: endMs - seconds * 1000,
      endMs,
      total,
      bad,
      availability: total === null || total <= 0 || bad === null ? null : 100 * (1 - bad / total),
      cost,
      left: 100 - spent,
    }
  })
}

/** How far back a pair's burn is drawn: the pairs that page over the last hours, the slow ones over the last days. */
export function sloBurnSpan(pair: Pick<SloBurn, "long">): { seconds: number; step: number; words: string } {
  return pair.long === "1h" || pair.long === "6h"
    ? { seconds: 6 * HOUR, step: 300, words: "Last 6 hours" }
    : { seconds: 7 * DAY, step: 2 * HOUR, words: "Last 7 days" }
}

export function sloBurnQuery(config: SloConfig, pair: Pick<SloBurn, "long" | "short">, end: number): SloRangeQuery {
  const { seconds, step } = sloBurnSpan(pair)
  return { query: compileSloWindows(config, [pair.short, pair.long]), start: end - seconds, end, step }
}

export interface SloBurnPoint {
  timestampMs: number
  long: number | null
  short: number | null
}

/** Both windows' burn at each step: how many times faster than the pace that spends the allowance exactly by the period's end. */
export function sloBurnPoints(config: SloConfig, result: QueryResult | undefined, group: SloGroup, pair: Pick<SloBurn, "long" | "short">, end: number): SloBurnPoint[] {
  const { seconds, step } = sloBurnSpan(pair)
  const allowance = 1 - config.objective / 100
  const long = readingsOf(result, pair.long, group.labels)
  const short = readingsOf(result, pair.short, group.labels)
  const burn = (reading: Reading | undefined) =>
    reading?.total === undefined || reading.total <= 0 || reading.bad === undefined ? null : reading.bad / reading.total / allowance
  return Array.from({ length: seconds / step + 1 }, (_, index) => {
    const timestampMs = (end - seconds + index * step) * 1000
    return { timestampMs, long: burn(long.get(timestampMs)), short: burn(short.get(timestampMs)) }
  })
}

/** How long what is left lasts at a burn, in seconds. Null when nothing is left, or when nothing is being spent. */
export function sloLastsSeconds(config: SloConfig, budgetRemaining: number | null, burn: number | null): number | null {
  if (budgetRemaining === null || budgetRemaining <= 0 || burn === null || burn <= 0) return null
  return (budgetRemaining / 100) * sloPeriodSeconds(config.period) / burn
}
