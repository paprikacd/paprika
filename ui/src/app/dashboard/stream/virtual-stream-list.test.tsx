import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import {
  StreamEntity,
  StreamRecord,
  StreamSeverity,
  StreamSignalKind,
} from "@/gen/paprika/stream/v1/stream_pb"
import {
  computeVirtualOffsets,
  computeVisibleRange,
  findIndexAtOffset,
  VirtualStreamRecordList,
} from "./virtual-stream-list"

function makeRecords(count: number, startSeq = 10_000): StreamRecord[] {
  const now = BigInt(Date.now())
  return Array.from({ length: count }, (_, i) => {
    const seq = BigInt(startSeq - i)
    return new StreamRecord({
      sequence: seq,
      id: `vrec-${seq}`,
      timestampMs: now - BigInt(i * 100),
      signal: StreamSignalKind.LOG,
      severity: StreamSeverity.INFO,
      entity: new StreamEntity({
        cluster: "prod-eu",
        namespace: "commerce",
        application: "checkout-api",
      }),
      summary: `Virtualized log record #${seq}`,
    })
  })
}

describe("VirtualStreamRecordList", () => {
  it("computes prefix offsets and O(log N) visible ranges across 10,000 records", () => {
    const sample = makeRecords(200)
    const measured = new Map<string, number>([["seq:10000", 80], ["seq:9999", 120]])
    const offsets = computeVirtualOffsets(10_000, 0, sample, measured, null)
    expect(offsets.length).toBe(10_001)
    expect(offsets[0]).toBe(0)
    expect(offsets[1]).toBe(80)
    expect(offsets[2]).toBe(200)
    expect(offsets[3]).toBe(258)

    expect(findIndexAtOffset(offsets, 10_000, 0)).toBe(0)
    expect(findIndexAtOffset(offsets, 10_000, 85)).toBe(1)
    expect(findIndexAtOffset(offsets, 10_000, 200)).toBe(2)

    const range = computeVisibleRange(offsets, 10_000, 60_000, 704, 5)
    expect(range.end - range.start).toBeLessThanOrEqual(25)
    expect(range.start).toBeGreaterThan(900)
  })

  it("mounts strictly <= 25 DOM rows even with 5,000 buffered records and requests sliding windows on scroll", async () => {
    const windowSlice = makeRecords(80, 5_000)
    const onRequestViewport = vi.fn()

    const { container } = render(
      <VirtualStreamRecordList
        totalMatched={5_000}
        totalBuffered={10_000}
        windowStart={0}
        records={windowSlice}
        showClusterBadge={false}
        resetKey="init"
        jumpToken={0}
        workerActive
        gzipActive
        encodedBytes={1_000}
        decodedBytes={4_000}
        onRequestViewport={onRequestViewport}
        onFilterEntity={vi.fn()}
        onPinEntity={vi.fn()}
        onInspectAnomaly={vi.fn()}
        onCreateTrigger={vi.fn()}
      />,
    )

    const mountedRows = container.querySelectorAll("button[aria-expanded]")
    expect(mountedRows.length).toBeGreaterThan(10)
    expect(mountedRows.length).toBeLessThanOrEqual(25)
    expect(screen.getByText(/5,000 of 10,000 signals kept here, sent 4\.0 times smaller/)).toBeInTheDocument()

    // Scroll deep into the 5,000-row virtual space -> triggers Worker sliding window fetch
    const scroller = container.querySelector('[data-virtual-list="stream-records"]') as HTMLDivElement
    expect(scroller).toBeTruthy()
    Object.defineProperty(scroller, "scrollTop", { configurable: true, writable: true, value: 18_000 })
    fireEvent.scroll(scroller)

    await waitFor(() => expect(onRequestViewport).toHaveBeenCalled())
    const [reqStart, reqCount] = onRequestViewport.mock.calls.at(-1)!
    expect(reqStart).toBeGreaterThan(150)
    expect(reqCount).toBe(80)
  })

  it("measures a recycled row again, even when the new record is as tall as the old one", () => {
    const observed: (string | undefined)[] = []
    class Observer {
      observe(el: HTMLElement) {
        observed.push(el.dataset.vrowKey)
      }
      unobserve() {}
      disconnect() {}
    }
    vi.stubGlobal("ResizeObserver", Observer)
    try {
      const list = (records: StreamRecord[], total: number) => (
        <VirtualStreamRecordList
          totalMatched={total}
          totalBuffered={total}
          windowStart={0}
          records={records}
          showClusterBadge={false}
          resetKey="init"
          jumpToken={0}
          onFilterEntity={vi.fn()}
          onPinEntity={vi.fn()}
          onInspectAnomaly={vi.fn()}
          onCreateTrigger={vi.fn()}
        />
      )
      const { container, rerender } = render(list(makeRecords(80, 5_000), 80))
      const nodes = new Set(container.querySelectorAll("[data-vrow-key]"))
      observed.length = 0
      // Every row on screen is replaced, so the slots are handed on.
      rerender(list(makeRecords(80, 6_000), 80))
      const rows = Array.from(container.querySelectorAll<HTMLElement>("[data-vrow-key]"))
      expect(rows.some((row) => nodes.has(row))).toBe(true)
      for (const row of rows) expect(observed).toContain(row.dataset.vrowKey)
    } finally {
      vi.unstubAllGlobals()
    }
  })
})
