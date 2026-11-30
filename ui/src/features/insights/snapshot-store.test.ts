import { afterEach, describe, expect, it, vi } from "vitest"
import type { RetainedQuery } from "./query"
import type { QueryResult } from "./schema"
import {
  SNAPSHOT_MAX_AGE_MS,
  SNAPSHOT_MAX_ENTRY_BYTES,
  SNAPSHOT_MAX_TOTAL_BYTES,
  SNAPSHOT_PRELOAD_WAIT_MS,
  SNAPSHOT_WRITE_INTERVAL_MS,
  createWidgetSnapshots,
  memorySnapshotBackend,
  type SnapshotBackend,
  type SnapshotRecord,
} from "./snapshot-store"

const result: QueryResult = {
  series: [{ name: "up", labels: { job: "api" }, points: [{ timestamp: 1, value: 1 }] }],
}

function settle() {
  return new Promise<void>(resolve => setTimeout(resolve, 0))
}

function shown(asOf: number): RetainedQuery {
  return { series: "s", result, shown: { asOf, start: 0, end: 3600 }, request: { key: "k", revision: vi.fn() as never, settledAt: asOf } }
}

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe("widget snapshots", () => {
  it("returns a saved record to a later page as a retained query without a request", async () => {
    const clock = 1_000_000
    const now = () => clock
    const backend = memorySnapshotBackend()
    const first = createWidgetSnapshots({ backend, principal: "p", now })
    first.offer("board", "w", { series: "s", result, shown: { asOf: now(), start: 0, end: 3600 }, request: { key: "k", revision: vi.fn() as never, settledAt: now() } })
    first.flush()
    const second = createWidgetSnapshots({ backend, principal: "p", now })
    await second.preload("board")
    expect(second.peek("board", "w")).toEqual({ series: "s", result, shown: { asOf: now(), start: 0, end: 3600 } })
    expect(second.peek("board", "w")).not.toHaveProperty("request")
  })

  it("writes a widget at most once in 30 s and flushes the pending record", () => {
    let clock = 1_000_000
    const backend = memorySnapshotBackend()
    const put = vi.spyOn(backend, "put")
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => clock })
    store.offer("board", "w", shown(clock))
    expect(put).toHaveBeenCalledTimes(1)
    clock += 10_000
    store.offer("board", "w", shown(clock))
    expect(put).toHaveBeenCalledTimes(1)
    store.flush()
    expect(put).toHaveBeenCalledTimes(2)
    clock += SNAPSHOT_WRITE_INTERVAL_MS
    store.offer("board", "w", shown(clock))
    expect(put).toHaveBeenCalledTimes(3)
  })

  it("skips errors, truncated results and results over 1 MB", async () => {
    const backend = memorySnapshotBackend()
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => 1_000_000 })
    const big: QueryResult = { series: [{ name: "big", labels: { blob: "x".repeat(SNAPSHOT_MAX_ENTRY_BYTES) }, points: [] }] }
    store.offer("board", "error", { ...shown(1_000_000), error: "boom" })
    store.offer("board", "none", { series: "s", shown: { asOf: 1_000_000, start: 0, end: 1 } })
    store.offer("board", "unshown", { series: "s", result })
    store.offer("board", "truncated", { ...shown(1_000_000), result: { ...result, truncated: true } })
    store.offer("board", "truncation", { ...shown(1_000_000), result: { ...result, truncation: { reason: "limit" } } })
    store.offer("board", "records", { ...shown(1_000_000), result: { ...result, records: { truncated: true } as QueryResult["records"] } })
    store.offer("board", "big", { ...shown(1_000_000), result: big })
    store.flush()
    await store.preload("board")
    expect(await backend.index()).toEqual([])
  })

  it("stores the result without its diagnostics", async () => {
    const backend = memorySnapshotBackend()
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => 1_000_000 })
    const withDiagnostics = { ...result, diagnostics: { receipts: [] } } as unknown as QueryResult
    store.offer("board", "w", { ...shown(1_000_000), result: withDiagnostics })
    store.flush()
    const [record] = await backend.load("p", "board")
    expect(record.result).toEqual(result)
    expect(record.result).not.toHaveProperty("diagnostics")
    expect(record.bytes).toBe(JSON.stringify(result).length)
  })

  it("removes another principal's records on creation", async () => {
    const backend = memorySnapshotBackend()
    const a = createWidgetSnapshots({ backend, principal: "a", now: () => 1_000_000 })
    a.offer("board", "w", shown(1_000_000))
    a.flush()
    const b = createWidgetSnapshots({ backend, principal: "b", now: () => 1_000_000 })
    await b.preload("board")
    expect(await backend.index()).toEqual([])
    expect(b.peek("board", "w")).toBeUndefined()
  })

  it("removes records older than 24 h and then the oldest over 32 MB", async () => {
    const now = 100 * SNAPSHOT_MAX_AGE_MS
    const backend = memorySnapshotBackend()
    const base = { format: 1 as const, principal: "p", dashboardId: "board", series: "s", result, start: 0, end: 1 }
    const put = (widgetId: string, asOf: number, bytes: number) => backend.put({ ...base, widgetId, asOf, bytes } as SnapshotRecord)
    await put("ancient", now - SNAPSHOT_MAX_AGE_MS - 1, 1)
    const tenMb = 10 * 1024 * 1024
    await put("oldest", now - 4000, tenMb)
    await put("second", now - 3000, tenMb)
    await put("third", now - 2000, tenMb)
    await put("newest", now - 1000, tenMb)
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => now })
    await store.preload("board")
    const kept = (await backend.index()).map(entry => entry.key[2]).sort()
    expect(kept).toEqual(["newest", "second", "third"])
    expect(3 * tenMb).toBeLessThanOrEqual(SNAPSHOT_MAX_TOTAL_BYTES)
  })

  it("does not return a record older than 24 h", () => {
    const now = 100 * SNAPSHOT_MAX_AGE_MS
    const store = createWidgetSnapshots({ backend: memorySnapshotBackend(), principal: "p", now: () => now })
    store.offer("board", "old", shown(now - SNAPSHOT_MAX_AGE_MS - 1))
    expect(store.peek("board", "old")).toBeUndefined()
    store.offer("board", "fresh", shown(now - SNAPSHOT_MAX_AGE_MS + 1))
    expect(store.peek("board", "fresh")).toBeDefined()
  })

  it("a backend that fails on every call degrades to no snapshots", async () => {
    const rejected = () => Promise.reject(new Error("backend down"))
    const failing: SnapshotBackend = { load: rejected, put: rejected, remove: rejected, index: rejected }
    const unhandled = vi.fn()
    process.on("unhandledRejection", unhandled)
    try {
      const store = createWidgetSnapshots({ backend: failing, principal: "p", now: () => 1_000_000 })
      await expect(store.preload("board")).resolves.toBeUndefined()
      expect(store.peek("board", "w")).toBeUndefined()
      const kept = shown(1_000_000)
      expect(() => {
        store.offer("board", "w", kept)
        store.flush()
        store.forget("board")
      }).not.toThrow()
      await settle()
      await settle()
      expect(unhandled).not.toHaveBeenCalled()
    } finally {
      process.off("unhandledRejection", unhandled)
    }
  })

  it("preload resolves after 100 ms when the backend never answers", async () => {
    vi.useFakeTimers()
    const backend = memorySnapshotBackend()
    backend.load = () => new Promise<SnapshotRecord[]>(() => {})
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => 1_000_000 })
    const done = vi.fn()
    void store.preload("board").then(done)
    await vi.advanceTimersByTimeAsync(SNAPSHOT_PRELOAD_WAIT_MS - 1)
    expect(done).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(done).toHaveBeenCalledOnce()
  })

  it("forgets one widget or a whole dashboard", async () => {
    const now = 1_000_000
    const backend = memorySnapshotBackend()
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => now })
    store.offer("board", "w1", shown(now))
    store.offer("board", "w2", shown(now))
    store.offer("other", "w1", shown(now))
    store.flush()
    await settle()

    store.forget("board", "w1")
    await settle()
    expect(store.peek("board", "w1")).toBeUndefined()
    expect(store.peek("board", "w2")).toBeDefined()
    expect((await backend.index()).map(entry => entry.key).sort()).toEqual([["p", "board", "w2"], ["p", "other", "w1"]])

    store.forget("board")
    await settle()
    expect(store.peek("board", "w2")).toBeUndefined()
    expect(store.peek("other", "w1")).toBeDefined()
    expect((await backend.index()).map(entry => entry.key)).toEqual([["p", "other", "w1"]])
  })
})
