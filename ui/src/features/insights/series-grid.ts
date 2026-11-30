/** Samples younger than this are provisional and are read again on the next tick. */
export const SETTLE_SECONDS = 300
/** A window with fewer grid points passes through. An SLO widget asks for one step that spans its range. */
export const MIN_GRID_POINTS = 8
/** Seconds. `last` is the newest sample the request itself would return: start + floor((end − start) / step) × step. */
export interface GridWindow { step: number; g0: number; g1: number; last: number }
/** Inclusive grid times in seconds. */
export interface GridRange { from: number; to: number }

/**
 * Finds the grid inside a request window. Returns null when the step is not a
 * positive integer, a bound is not finite, or the window is too short to be
 * worth splitting into incremental fetches.
 */
export function gridWindow(request: { start: number; end: number; step: number }): GridWindow | null {
  const { start, end, step } = request
  if (!Number.isInteger(step) || step <= 0) return null
  if (!Number.isFinite(start) || !Number.isFinite(end)) return null
  if ((end - start) / step < MIN_GRID_POINTS) return null
  return {
    step,
    g0: Math.ceil(start / step) * step,
    g1: Math.floor(end / step) * step,
    last: start + Math.floor((end - start) / step) * step,
  }
}

/**
 * Returns the smallest inclusive range that covers every grid time in
 * [g0, g1] that no settled range covers, or null when all are covered.
 */
export function missingRange(window: GridWindow, settled: readonly GridRange[]): GridRange | null {
  const { step, g0, g1 } = window
  // Each walk visits ranges in the order that makes its stop test sound: the
  // forward walk by start, the backward walk by end. Range ends may be off the
  // grid, so each step snaps to the grid rather than assuming a 1 s offset.
  const byStart = [...settled].sort((a, b) => a.from - b.from)
  const byEnd = [...settled].sort((a, b) => b.to - a.to)

  // Walk forward: `first` is the first grid time not yet covered by a range
  // that starts at or before it.
  let first = g0
  for (const range of byStart) {
    if (range.from > first) break
    if (range.to >= first) first = Math.floor(range.to / step) * step + step
  }
  if (first > g1) return null

  // Walk backward from g1: `last` is the last grid time not yet covered by a
  // range that ends at or after it.
  let last = g1
  for (const range of byEnd) {
    if (range.to < last) break
    if (range.from <= last) last = Math.ceil(range.from / step) * step - step
  }
  return { from: first, to: last }
}

/**
 * Returns `settled` with `added` merged in, sorted by `from`. Ranges that
 * overlap or are exactly one step apart are joined.
 */
export function coveredRanges(settled: readonly GridRange[], added: GridRange, step: number): GridRange[] {
  const sorted = [...settled, added].sort((a, b) => a.from - b.from)
  const merged: GridRange[] = []
  for (const range of sorted) {
    const previous = merged[merged.length - 1]
    if (previous && range.from <= previous.to + step) {
      previous.to = Math.max(previous.to, range.to)
    } else {
      merged.push({ from: range.from, to: range.to })
    }
  }
  return merged
}

/**
 * Builds the request for a missing tail. A one-sample tail is padded a step to
 * the left, because the server refuses an end that is not after its start.
 */
export function tailRequest(missing: GridRange, step: number): { start: number; end: number } {
  const start = missing.from === missing.to ? missing.from - step : missing.from
  return { start, end: missing.to }
}

/**
 * Builds the request for the off-grid head sample, or null when the newest
 * sample does not lie past the last grid time.
 */
export function headRequest(window: GridWindow): { start: number; end: number } | null {
  if (window.last <= window.g1) return null
  return { start: window.last - window.step, end: window.last }
}

/**
 * Returns the part of `fetched` whose grid times are at least SETTLE_SECONDS
 * older than the dispatch time, or null when none are.
 */
export function settledRange(fetched: GridRange, step: number, dispatchedAtSeconds: number): GridRange | null {
  const from = Math.ceil(fetched.from / step) * step
  const newestSettled = dispatchedAtSeconds - SETTLE_SECONDS
  const to = Math.floor(Math.min(fetched.to, newestSettled) / step) * step
  if (to < from) return null
  return { from, to }
}

/** True when a millisecond timestamp falls exactly on a whole multiple of `step` seconds. */
export function onGrid(timestampMs: number, step: number): boolean {
  return Number.isInteger(timestampMs) && timestampMs % (step * 1000) === 0
}
