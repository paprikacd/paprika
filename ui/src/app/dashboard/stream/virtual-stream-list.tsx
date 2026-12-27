"use client"

import {
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
} from "react"

import type { StreamRecord } from "@/gen/paprika/stream/v1/stream_pb"
import { TextButton } from "./parts"
import { StreamRecordRow } from "./record-row"

const ESTIMATED_ROW_HEIGHT = 58
const ESTIMATED_EXPANDED_HEIGHT = 220
const DEFAULT_VIEWPORT_HEIGHT = 704 // max-h-[44rem]
const OVERSCAN_ROWS = 4
const MAX_MEASURED_HEIGHTS = 2_000
const WORKER_WINDOW_SIZE = 80
const WORKER_PREFETCH_MARGIN = 22

const SCROLL_VIEWPORT_STYLE: CSSProperties = Object.freeze({
  contain: "layout style",
  textRendering: "optimizeSpeed",
})

export function computeVirtualOffsets(
  totalCount: number,
  windowStart: number,
  records: readonly StreamRecord[],
  measuredHeights: ReadonlyMap<string, number>,
  expandedRowKey: string | null,
): Float64Array {
  const offsets = new Float64Array(totalCount + 1)
  const windowEnd = windowStart + records.length
  let y = 0
  for (let i = 0; i < totalCount; i++) {
    offsets[i] = y
    let h = ESTIMATED_ROW_HEIGHT
    if (i >= windowStart && i < windowEnd) {
      const rec = records[i - windowStart]
      const key = rec.sequence > 0n ? `seq:${rec.sequence}` : rec.id
      const measured = measuredHeights.get(key)
      if (measured !== undefined && measured > 0) {
        h = measured
      } else if (expandedRowKey === key) {
        h = ESTIMATED_EXPANDED_HEIGHT
      }
    }
    y += h
  }
  offsets[totalCount] = y
  return offsets
}

export function findIndexAtOffset(offsets: Float64Array, totalCount: number, targetY: number): number {
  if (totalCount <= 0 || targetY <= 0) return 0
  let lo = 0
  let hi = totalCount - 1
  while (lo < hi) {
    const mid = (lo + hi + 1) >>> 1
    if (offsets[mid] <= targetY) {
      lo = mid
    } else {
      hi = mid - 1
    }
  }
  return lo
}

export function computeVisibleRange(
  offsets: Float64Array,
  totalCount: number,
  scrollTop: number,
  viewportHeight: number,
  overscan = OVERSCAN_ROWS,
): { start: number; end: number } {
  if (totalCount === 0) return { start: 0, end: 0 }
  const firstVisible = findIndexAtOffset(offsets, totalCount, scrollTop)
  const bottomY = scrollTop + Math.max(viewportHeight, 200)
  const lastVisible = findIndexAtOffset(offsets, totalCount, bottomY)
  return {
    start: Math.max(0, firstVisible - overscan),
    end: Math.min(totalCount, lastVisible + overscan + 1),
  }
}

const VirtualRowSlot = memo(function VirtualRowSlot({
  rowKey,
  top,
  record,
  showClusterBadge,
  expanded,
  newest,
  onMountNode,
  onUnmountNode,
  onToggleExpand,
  onFilterEntity,
  onFilterToken,
  onPinEntity,
  onInspectAnomaly,
  onCreateTrigger,
}: {
  rowKey: string
  top: number
  record: StreamRecord
  showClusterBadge: boolean
  expanded: boolean
  newest: boolean
  onMountNode: (el: HTMLDivElement) => void
  onUnmountNode: (el: HTMLDivElement) => void
  onToggleExpand: (rowKey: string) => void
  onFilterEntity: (entityKey: string) => void
  onFilterToken?: (token: string) => void
  onPinEntity: (record: StreamRecord) => void
  onInspectAnomaly: (anomalyId: string) => void
  onCreateTrigger: (record: StreamRecord) => void
}) {
  const nodeRef = useRef<HTMLDivElement>(null)

  // A slot is handed from record to record. The observer reports a size only when it changes, so a record as tall as
  // the one before it would never be measured, and the next row would be drawn on top of it. Observing the slot again
  // for each record makes it report every time.
  useEffect(() => {
    const el = nodeRef.current
    if (!el) return
    onMountNode(el)
    return () => onUnmountNode(el)
  }, [rowKey, onMountNode, onUnmountNode])

  return (
    <div
      ref={nodeRef}
      data-vrow-key={rowKey}
      style={{
        position: "absolute",
        top: 0,
        left: 0,
        right: 0,
        transform: `translate3d(0,${top}px,0)`,
      }}
    >
      <StreamRecordRow
        rowKey={rowKey}
        record={record}
        showCluster={showClusterBadge}
        expanded={expanded}
        newest={newest}
        onToggleExpand={onToggleExpand}
        onFilterEntity={onFilterEntity}
        onFilterToken={onFilterToken}
        onPinEntity={onPinEntity}
        onInspectAnomaly={onInspectAnomaly}
        onCreateTrigger={onCreateTrigger}
      />
    </div>
  )
})

export const VirtualStreamRecordList = memo(function VirtualStreamRecordList({
  totalMatched,
  totalBuffered,
  windowStart,
  records,
  showClusterBadge,
  resetKey,
  jumpToken,
  live = false,
  workerActive = false,
  gzipActive = false,
  encodedBytes = 0,
  decodedBytes = 0,
  onRequestViewport,
  onFilterEntity,
  onFilterToken,
  onPinEntity,
  onInspectAnomaly,
  onCreateTrigger,
}: {
  totalMatched: number
  totalBuffered: number
  windowStart: number
  records: readonly StreamRecord[]
  showClusterBadge: boolean
  resetKey: string
  jumpToken: number
  /** The stream is running, so its newest record is what moves. */
  live?: boolean
  workerActive?: boolean
  gzipActive?: boolean
  encodedBytes?: number
  decodedBytes?: number
  onRequestViewport?: (startIndex: number, count: number) => void
  onFilterEntity: (entityKey: string) => void
  onFilterToken?: (token: string) => void
  onPinEntity: (record: StreamRecord) => void
  onInspectAnomaly: (anomalyId: string) => void
  onCreateTrigger: (record: StreamRecord) => void
}) {
  const [expandedRecordKey, setExpandedRecordKey] = useState<string | null>(null)
  const [scrollTop, setScrollTop] = useState(0)
  const [viewportHeight, setViewportHeight] = useState(DEFAULT_VIEWPORT_HEIGHT)
  const [measureVersion, setMeasureVersion] = useState(0)

  const scrollerRef = useRef<HTMLDivElement>(null)
  const measuredHeightsRef = useRef<Map<string, number>>(new Map())
  const observedSetRef = useRef<Set<HTMLDivElement>>(new Set())
  const resizeObserverRef = useRef<ResizeObserver | null>(null)
  const scrollRafRef = useRef<number | null>(null)
  const pendingScrollTopRef = useRef<number>(0)
  const measureRafRef = useRef<number | null>(null)
  const lastRequestedWindowRef = useRef<number>(-1)
  const slotPoolRef = useRef<{
    keyToSlot: Map<string, number>
    slotToKey: Map<number, string>
    nextSlot: number
  }>({
    keyToSlot: new Map(),
    slotToKey: new Map(),
    nextSlot: 0,
  })

  const scheduleMeasureFlush = useCallback(() => {
    if (measureRafRef.current !== null) return
    if (typeof window !== "undefined" && typeof window.requestAnimationFrame === "function") {
      measureRafRef.current = window.requestAnimationFrame(() => {
        measureRafRef.current = null
        setMeasureVersion((v) => v + 1)
      })
    } else {
      setMeasureVersion((v) => v + 1)
    }
  }, [])

  useEffect(() => {
    const scroller = scrollerRef.current
    if (scroller && scroller.clientHeight > 0) {
      setViewportHeight(scroller.clientHeight)
    }
    if (typeof ResizeObserver === "undefined") return
    const ro = new ResizeObserver((entries) => {
      let changed = false
      const heights = measuredHeightsRef.current
      for (const entry of entries) {
        const el = entry.target as HTMLElement
        if (el === scrollerRef.current) {
          const nextH = Math.round(entry.contentRect.height)
          if (nextH > 0) {
            setViewportHeight((prev) => (prev === nextH ? prev : nextH))
          }
          continue
        }
        const key = el.dataset.vrowKey
        if (!key) continue
        const nextH = Math.max(24, Math.ceil(entry.borderBoxSize?.[0]?.blockSize ?? entry.contentRect.height))
        const prevH = heights.get(key)
        if (prevH === undefined || Math.abs(nextH - prevH) > 1) {
          if (heights.size >= MAX_MEASURED_HEIGHTS) {
            const oldest = heights.keys().next().value
            if (oldest !== undefined) heights.delete(oldest)
          }
          heights.set(key, nextH)
          changed = true
        }
      }
      if (changed) scheduleMeasureFlush()
    })
    resizeObserverRef.current = ro
    if (scroller) ro.observe(scroller)
    for (const node of observedSetRef.current) {
      ro.observe(node)
    }
    return () => {
      ro.disconnect()
      resizeObserverRef.current = null
      if (scrollRafRef.current !== null && typeof window !== "undefined") {
        window.cancelAnimationFrame(scrollRafRef.current)
        scrollRafRef.current = null
      }
      if (measureRafRef.current !== null && typeof window !== "undefined") {
        window.cancelAnimationFrame(measureRafRef.current)
        measureRafRef.current = null
      }
    }
  }, [scheduleMeasureFlush])

  const handleMountNode = useCallback((el: HTMLDivElement) => {
    observedSetRef.current.add(el)
    resizeObserverRef.current?.observe(el)
  }, [])

  const handleUnmountNode = useCallback((el: HTMLDivElement) => {
    observedSetRef.current.delete(el)
    resizeObserverRef.current?.unobserve(el)
  }, [])

  useEffect(() => {
    setScrollTop(0)
    lastRequestedWindowRef.current = -1
    if (scrollerRef.current) {
      scrollerRef.current.scrollTop = 0
    }
  }, [resetKey])

  useEffect(() => {
    if (jumpToken === 0) return
    setScrollTop(0)
    if (scrollerRef.current) {
      scrollerRef.current.scrollTop = 0
    }
    if (onRequestViewport && windowStart > 0) {
      lastRequestedWindowRef.current = 0
      onRequestViewport(0, WORKER_WINDOW_SIZE)
    }
  }, [jumpToken, onRequestViewport, windowStart])

  const handleToggleExpand = useCallback((rowKey: string) => {
    setExpandedRecordKey((prev) => (prev === rowKey ? null : rowKey))
  }, [])

  const handleScroll = useCallback((e: React.UIEvent<HTMLDivElement>) => {
    pendingScrollTopRef.current = e.currentTarget.scrollTop
    if (scrollRafRef.current !== null) return
    if (typeof window !== "undefined" && typeof window.requestAnimationFrame === "function") {
      scrollRafRef.current = window.requestAnimationFrame(() => {
        scrollRafRef.current = null
        setScrollTop(pendingScrollTopRef.current)
      })
    } else {
      setScrollTop(pendingScrollTopRef.current)
    }
  }, [])

  const offsets = useMemo(
    () =>
      computeVirtualOffsets(
        totalMatched,
        windowStart,
        records,
        measuredHeightsRef.current,
        expandedRecordKey,
      ),
    // measureVersion invalidates offsets when ResizeObserver records actual row heights.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [expandedRecordKey, measureVersion, records, totalMatched, windowStart],
  )

  const totalHeight = offsets[totalMatched] ?? 0
  const effectiveViewportH = viewportHeight > 0 ? viewportHeight : DEFAULT_VIEWPORT_HEIGHT
  const { start: visibleStart, end: visibleEnd } = useMemo(
    () => computeVisibleRange(offsets, totalMatched, scrollTop, effectiveViewportH),
    [effectiveViewportH, offsets, scrollTop, totalMatched],
  )

  // Request a fresh sliding slice from the Web Worker when scrolling near the edge
  // of the currently transferred window.
  useEffect(() => {
    if (!onRequestViewport || totalMatched <= records.length) return
    const windowEnd = windowStart + records.length
    const nearStart = visibleStart < windowStart + WORKER_PREFETCH_MARGIN && windowStart > 0
    const nearEnd = visibleEnd > windowEnd - WORKER_PREFETCH_MARGIN && windowEnd < totalMatched
    if (nearStart || nearEnd) {
      const targetStart = Math.max(0, Math.min(totalMatched - WORKER_WINDOW_SIZE, visibleStart - 24))
      if (targetStart !== lastRequestedWindowRef.current) {
        lastRequestedWindowRef.current = targetStart
        onRequestViewport(targetStart, WORKER_WINDOW_SIZE)
      }
    }
  }, [onRequestViewport, records.length, totalMatched, visibleEnd, visibleStart, windowStart])

  const rawVisible: Array<{ record: StreamRecord; rowKey: string; top: number; newest: boolean }> = []
  const windowEnd = windowStart + records.length
  for (let idx = visibleStart; idx < visibleEnd; idx++) {
    if (idx < windowStart || idx >= windowEnd) continue
    const rec = records[idx - windowStart]
    const rowKey = rec.sequence > 0n ? `seq:${rec.sequence}` : rec.id
    rawVisible.push({ record: rec, rowKey, top: offsets[idx], newest: live && idx === 0 })
  }

  // RecyclerView-style free-list slot allocator:
  // - Rows staying in the viewport keep their exact slot ID (React.memo skips re-render!).
  // - Newly entering rows recycle the slot IDs freed by exiting rows in-place
  //   (zero DOM node mount/unmount and zero ResizeObserver churn during rapid scroll).
  const pool = slotPoolRef.current
  const visibleKeys = new Set(rawVisible.map((item) => item.rowKey))
  const reusableSlots: number[] = []
  for (const [slotId, assignedKey] of pool.slotToKey.entries()) {
    if (!visibleKeys.has(assignedKey)) {
      reusableSlots.push(slotId)
    }
  }
  const visibleItems: Array<{ slotKey: number; record: StreamRecord; rowKey: string; top: number; newest: boolean }> = []
  for (const item of rawVisible) {
    let slotId = pool.keyToSlot.get(item.rowKey)
    if (slotId === undefined) {
      const recycled = reusableSlots.shift()
      if (recycled !== undefined) {
        const oldKey = pool.slotToKey.get(recycled)
        if (oldKey !== undefined) pool.keyToSlot.delete(oldKey)
        slotId = recycled
      } else {
        slotId = pool.nextSlot++
      }
      pool.keyToSlot.set(item.rowKey, slotId)
      pool.slotToKey.set(slotId, item.rowKey)
    }
    visibleItems.push({ slotKey: slotId, ...item })
  }
  // Keep child list in stable slot-ID order so React never issues DOM insertBefore moves
  // while scrolling (visual order is strictly driven by translate3d(0, top, 0)).
  visibleItems.sort((a, b) => a.slotKey - b.slotKey)

  const ratio = encodedBytes > 0 && decodedBytes > encodedBytes ? (decodedBytes / encodedBytes).toFixed(1) : ""

  return (
    <div>
      <div
        ref={scrollerRef}
        style={SCROLL_VIEWPORT_STYLE}
        onScroll={handleScroll}
        data-virtual-list="stream-records"
        // Room at the left for the ring around the newest stop.
        className="-ml-1.5 max-h-[44rem] overflow-y-auto pl-1.5"
      >
        <div style={{ height: totalHeight, position: "relative" }}>
          <span aria-hidden="true" className="absolute inset-y-0 left-[11px] w-[5px] bg-line" />
          {visibleItems.map(({ slotKey, record, rowKey, top, newest }) => (
            <VirtualRowSlot
              key={slotKey}
              rowKey={rowKey}
              top={top}
              record={record}
              showClusterBadge={showClusterBadge}
              expanded={expandedRecordKey === rowKey}
              newest={newest}
              onMountNode={handleMountNode}
              onUnmountNode={handleUnmountNode}
              onToggleExpand={handleToggleExpand}
              onFilterEntity={onFilterEntity}
              onFilterToken={onFilterToken}
              onPinEntity={onPinEntity}
              onInspectAnomaly={onInspectAnomaly}
              onCreateTrigger={onCreateTrigger}
            />
          ))}
        </div>
      </div>

      <div
        data-worker-encoded-bytes={encodedBytes}
        data-worker-decoded-bytes={decodedBytes}
        data-worker={workerActive || undefined}
        className="flex min-h-11 flex-wrap items-center justify-between gap-x-5 text-note text-muted-foreground tabular-nums"
      >
        <span>
          {totalMatched.toLocaleString()} of {totalBuffered.toLocaleString()} signals kept here
          {gzipActive && ratio ? `, sent ${ratio} times smaller` : ""}
        </span>
        {scrollTop > 48 ? (
          <TextButton
            onClick={() => {
              setScrollTop(0)
              if (scrollerRef.current) scrollerRef.current.scrollTop = 0
              if (onRequestViewport && windowStart > 0) {
                lastRequestedWindowRef.current = 0
                onRequestViewport(0, WORKER_WINDOW_SIZE)
              }
            }}
          >
            Back to the newest
          </TextButton>
        ) : null}
      </div>
    </div>
  )
})
