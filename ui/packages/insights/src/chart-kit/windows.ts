export type ObservationWindow = { start: number; end: number }
/** A chart-local window: the same shape as a dashboard window, but it never changes a query. */
export type ChartTimeWindow = ObservationWindow

/** Clamps a candidate into the extent, rounds it to whole milliseconds and rejects a span narrower than the minimum. */
export function normalizeTimeWindow(candidate: ChartTimeWindow, extent: ChartTimeWindow, minimumSpan = 1): ChartTimeWindow | null {
  if (![candidate.start, candidate.end, extent.start, extent.end, minimumSpan].every(value => Number.isFinite(value)) || extent.end <= extent.start || minimumSpan <= 0) return null
  const start = Math.max(extent.start, Math.min(extent.end, Math.round(Math.min(candidate.start, candidate.end))))
  const end = Math.max(extent.start, Math.min(extent.end, Math.round(Math.max(candidate.start, candidate.end))))
  return end - start >= minimumSpan ? { start, end } : null
}

export function sameTimeWindow(a: ChartTimeWindow, b: ChartTimeWindow): boolean {
  return a.start === b.start && a.end === b.end
}

/** Converts pointer positions (pixels inside a plot that starts at `left`) into a normalized time window. */
export function timeWindowFromPixels(start: number, end: number, left: number, width: number, domain: ChartTimeWindow, minimumSpan = 1): ChartTimeWindow | null {
  if (![start, end, left, width].every(value => Number.isFinite(value)) || width <= 0) return null
  const timeAt = (pixel: number) => domain.start + Math.max(0, Math.min(1, (pixel - left) / width)) * (domain.end - domain.start)
  return normalizeTimeWindow({ start: timeAt(start), end: timeAt(end) }, domain, minimumSpan)
}

export function formatWindowDuration(milliseconds: number): string {
  const seconds = milliseconds / 1000
  if (seconds < 60) return `${Number(seconds.toFixed(2))}s`
  if (seconds < 3600) return `${Number((seconds / 60).toFixed(1))}m`
  if (seconds < 86400) return `${Number((seconds / 3600).toFixed(1))}h`
  return `${Number((seconds / 86400).toFixed(1))}d`
}

/** Keyboard step for a window edge: one percent of the extent, never below the minimum span. */
export function timeWindowStep(extent: ChartTimeWindow, minimumSpan: number): number {
  return Math.max(minimumSpan, (extent.end - extent.start) / 100)
}
