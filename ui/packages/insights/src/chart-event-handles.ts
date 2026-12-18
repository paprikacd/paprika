import type { RecordedEvent } from "./annotation-events"

export interface EventHandleLayout {
  key: string
  index: number
  event: RecordedEvent
  isRange: boolean
  leftPx: number
  rightPx: number
  centerPx: number
  widthPx?: number
  /** 0 for primary top rail, 1 for staggered secondary rail when close to another point event. */
  railRow: 0 | 1
  showFlag: boolean
  shortLabel: string
  /** Indices into the returned layouts array for other events within proximity. */
  nearbyIndices: number[]
}

export interface EventHandleBounds {
  eventStart: number
  eventEnd: number
  plotLeft: number
  plotWidth: number
  chartWidth: number
  xAt: (timestampMs: number) => number
}

const NEARBY_CLUSTER_PX = 36
const STAGGER_THRESHOLD_PX = 20

/**
 * Computes collision-aware screen geometry for point & range chart event markers,
 * staggering overlapping point handles into two micro-rows and indexing nearby clusters
 * so closely spaced events stay individually hoverable and inspectable.
 */
export function layoutEventHandles(
  events: readonly RecordedEvent[],
  bounds: EventHandleBounds,
): EventHandleLayout[] {
  const { eventStart, eventEnd, plotLeft, plotWidth, chartWidth, xAt } = bounds
  if (eventEnd <= eventStart || plotWidth <= 0 || events.length === 0) return []

  const maxLabelRight = plotLeft + plotWidth - 88
  let lastLabelRight = -Infinity
  let lastRow0PointX = -Infinity
  let lastRow1PointX = -Infinity

  // Sort chronologically by start timestamp so staggering and label placement sweep left-to-right.
  const ordered = events
    .map((event, originalIndex) => ({
      event,
      originalIndex,
      at: Date.parse(event.timestamp),
      finish: event.endTimestamp ? Date.parse(event.endTimestamp) : Date.parse(event.timestamp),
    }))
    .filter((item) => Number.isFinite(item.at))
    .sort((a, b) => a.at - b.at || a.originalIndex - b.originalIndex)

  const layouts: EventHandleLayout[] = ordered.map((item, idx) => {
    const isRange = Number.isFinite(item.finish) && item.finish > item.at
    const leftPx = xAt(Math.max(item.at, eventStart))
    const rightPx = isRange ? xAt(Math.min(item.finish, eventEnd)) : leftPx
    const widthPx = isRange ? Math.max(4, rightPx - leftPx) : undefined
    const centerPx = isRange ? leftPx + (widthPx ?? 4) / 2 : leftPx
    const shortLabel = item.event.label.length > 26 ? `${item.event.label.slice(0, 25)}…` : item.event.label
    const estimatedLabelW = Math.min(168, shortLabel.length * 6.2 + 22)

    let railRow: 0 | 1 = 0
    if (!isRange) {
      if (leftPx - lastRow0PointX < STAGGER_THRESHOLD_PX && leftPx - lastRow1PointX >= STAGGER_THRESHOLD_PX) {
        railRow = 1
        lastRow1PointX = leftPx
      } else {
        railRow = 0
        lastRow0PointX = leftPx
      }
    }

    const showFlag =
      chartWidth >= 260 &&
      leftPx >= plotLeft + 4 &&
      leftPx + estimatedLabelW <= maxLabelRight &&
      leftPx >= lastLabelRight + 8
    if (showFlag) lastLabelRight = leftPx + estimatedLabelW

    return {
      key: `${item.event.id ?? item.event.timestamp}-${idx}`,
      index: idx,
      event: item.event,
      isRange,
      leftPx,
      rightPx,
      centerPx,
      widthPx,
      railRow,
      showFlag,
      shortLabel,
      nearbyIndices: [],
    }
  })

  // Compute nearby clusters so hovering any dense event surfaces its immediate neighbors.
  for (let i = 0; i < layouts.length; i++) {
    const a = layouts[i]
    for (let j = 0; j < layouts.length; j++) {
      if (i === j) continue
      const b = layouts[j]
      const dist = horizontalDistanceBetween(a, b)
      if (dist <= NEARBY_CLUSTER_PX) {
        a.nearbyIndices.push(j)
      }
    }
  }

  return layouts
}

function horizontalDistanceBetween(a: EventHandleLayout, b: EventHandleLayout): number {
  const aLeft = a.leftPx
  const aRight = a.isRange ? a.rightPx : a.leftPx
  const bLeft = b.leftPx
  const bRight = b.isRange ? b.rightPx : b.leftPx
  if (aRight < bLeft) return bLeft - aRight
  if (bRight < aLeft) return aLeft - bRight
  return 0
}

/**
 * Finds the closest event handle to a pointer position inside the plot.
 * Prefers exact point/handle hits over wider range spans so a point event sitting
 * inside or next to a range band can always be targeted specifically.
 */
export function findNearestEventHandle(
  pointerX: number,
  handles: readonly EventHandleLayout[],
  maxDistancePx = 16,
): EventHandleLayout | undefined {
  let bestPoint: { handle: EventHandleLayout; distance: number } | undefined
  let bestRange: { handle: EventHandleLayout; distance: number } | undefined

  for (const handle of handles) {
    if (!handle.isRange) {
      const distance = Math.abs(pointerX - handle.leftPx)
      if (distance <= maxDistancePx && (!bestPoint || distance < bestPoint.distance)) {
        bestPoint = { handle, distance }
      }
    } else {
      const inside = pointerX >= handle.leftPx - 4 && pointerX <= handle.rightPx + 4
      const distance = inside
        ? 0
        : Math.min(Math.abs(pointerX - handle.leftPx), Math.abs(pointerX - handle.rightPx))
      if (distance <= maxDistancePx && (!bestRange || distance < bestRange.distance)) {
        bestRange = { handle, distance }
      }
    }
  }

  // If the pointer is right on a point handle (<= 11px), let that specific point win over a broad background range.
  if (bestPoint && (!bestRange || bestPoint.distance <= 11)) {
    return bestPoint.handle
  }
  return bestRange?.handle ?? bestPoint?.handle
}

export function formatEventDuration(startIso: string, endIso?: string): string | undefined {
  if (!endIso) return undefined
  const startMs = Date.parse(startIso)
  const endMs = Date.parse(endIso)
  if (!Number.isFinite(startMs) || !Number.isFinite(endMs) || endMs <= startMs) return undefined
  const totalSec = Math.round((endMs - startMs) / 1000)
  if (totalSec < 60) return `${totalSec}s`
  const mins = Math.floor(totalSec / 60)
  const secs = totalSec % 60
  if (mins < 60) return secs > 0 ? `${mins}m ${secs}s` : `${mins}m`
  const hours = Math.floor(mins / 60)
  const remMins = mins % 60
  return remMins > 0 ? `${hours}h ${remMins}m` : `${hours}h`
}
