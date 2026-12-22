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

/** A stored row built by hand, so a test can leave one field out. */
function row(widgetId: string, asOf: number, bytes: number): SnapshotRecord {
  return { format: 1, principal: "p", dashboardId: "board", widgetId, series: "s", result, asOf, start: 0, end: 3600, bytes }
}

function without(value: SnapshotRecord, key: keyof SnapshotRecord): SnapshotRecord {
  const copy: Partial<SnapshotRecord> = { ...value }
  delete copy[key]
  return copy as SnapshotRecord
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
    // The flush wrote the later offer, not the first one.
    expect(put.mock.calls[1][0].asOf).toBe(1_000_000 + 10_000)
    clock += SNAPSHOT_WRITE_INTERVAL_MS
    store.offer("board", "w", shown(clock))
    expect(put).toHaveBeenCalledTimes(3)
    expect(put.mock.calls[2][0].asOf).toBe(clock)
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
    const [saved] = await backend.load("p", "board")
    expect(saved.result).toEqual(result)
    expect(saved.result).not.toHaveProperty("diagnostics")
    expect(saved.bytes).toBe(JSON.stringify(result).length)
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
    const tenMb = 10 * 1024 * 1024
    await backend.put(row("ancient", now - SNAPSHOT_MAX_AGE_MS - 1, 1))
    await backend.put(row("oldest", now - 4000, tenMb))
    await backend.put(row("second", now - 3000, tenMb))
    await backend.put(row("third", now - 2000, tenMb))
    await backend.put(row("newest", now - 1000, tenMb))
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => now })
    await store.preload("board")
    const kept = (await backend.index()).map(entry => entry.key[2]).sort()
    expect(kept).toEqual(["newest", "second", "third"])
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
    const rejected = vi.fn(() => Promise.reject(new Error("backend down")))
    const failing: SnapshotBackend = { load: rejected, put: rejected, remove: rejected, index: rejected }
    const unhandled = vi.fn()
    process.on("unhandledRejection", unhandled)
    try {
      const store = createWidgetSnapshots({ backend: failing, principal: "p", now: () => 1_000_000 })
      await expect(store.preload("board")).resolves.toBeUndefined()
      expect(store.peek("board", "w")).toBeUndefined()
      expect(() => {
        store.offer("board", "w", shown(1_000_000))
        store.flush()
        store.forget("board")
        store.forget("board", "w")
      }).not.toThrow()
      // forget("board", "w") reaches remove directly, so remove is exercised here.
      expect(rejected.mock.calls.length).toBeGreaterThan(0)
      await settle()
      await settle()
      expect(unhandled).not.toHaveBeenCalled()
    } finally {
      process.off("unhandledRejection", unhandled)
    }
  })

  it("a backend where only remove rejects degrades to no snapshots", async () => {
    const memory = memorySnapshotBackend()
    const remove = vi.fn(() => Promise.reject(new Error("remove down")))
    // A foreign-principal entry makes the creation-time prune call remove.
    const backend: SnapshotBackend = { ...memory, remove, index: async () => [{ key: ["other", "board", "w"], asOf: 1_000_000, bytes: 1 }] }
    const unhandled = vi.fn()
    process.on("unhandledRejection", unhandled)
    try {
      const store = createWidgetSnapshots({ backend, principal: "p", now: () => 1_000_000 })
      await expect(store.preload("board")).resolves.toBeUndefined()
      store.offer("board", "w", shown(1_000_000))
      expect(store.peek("board", "w")).toBeDefined()
      expect(() => { store.flush(); store.forget("board", "w") }).not.toThrow()
      expect(remove).toHaveBeenCalled()
      expect(store.peek("board", "w")).toBeUndefined()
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

  it("a forgotten dashboard is not adopted by a preload started straight after the forget", async () => {
    const now = 1_000_000
    const memory = memorySnapshotBackend()
    const seed = createWidgetSnapshots({ backend: memory, principal: "p", now: () => now })
    seed.offer("board", "w", shown(now))
    seed.flush()
    await settle()
    // The remove settles on a later tick, so the rows still exist when the preload starts.
    const slow: SnapshotBackend = { ...memory, remove: async keys => { await settle(); return memory.remove(keys) } }
    const store = createWidgetSnapshots({ backend: slow, principal: "p", now: () => now })
    store.forget("board")
    await store.preload("board")
    expect(store.peek("board", "w")).toBeUndefined()
  })

  it("forgetting one dashboard's widget keeps another dashboard's in-flight load", async () => {
    const now = 1_000_000
    const memory = memorySnapshotBackend()
    const seed = createWidgetSnapshots({ backend: memory, principal: "p", now: () => now })
    seed.offer("b", "w", shown(now))
    seed.flush()
    await settle()
    let release!: () => void
    const gate = new Promise<void>(resolve => { release = resolve })
    const gated: SnapshotBackend = { ...memory, load: async (principal, dashboardId) => { if (dashboardId === "b") await gate; return memory.load(principal, dashboardId) } }
    const store = createWidgetSnapshots({ backend: gated, principal: "p", now: () => now })
    const loading = store.preload("b")
    store.forget("a", "w")
    release()
    await loading
    expect(store.peek("b", "w")).toBeDefined()
  })

  it("removes an older stored copy when the new result is too large to write", async () => {
    let clock = 1_000_000
    const backend = memorySnapshotBackend()
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => clock })
    store.offer("board", "w", shown(clock))
    store.flush()
    await settle()
    expect(await backend.index()).toHaveLength(1)
    clock += SNAPSHOT_WRITE_INTERVAL_MS
    const big: QueryResult = { series: [{ name: "big", labels: { blob: "x".repeat(SNAPSHOT_MAX_ENTRY_BYTES) }, points: [] }] }
    store.offer("board", "w", { ...shown(clock), result: big })
    store.flush()
    await settle()
    expect(await backend.index()).toEqual([])
  })

  it("a result that cannot be cloned is not saved and does not throw", async () => {
    const backend = memorySnapshotBackend()
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => 1_000_000 })
    const unclonable = { ...result, callback: () => 1 } as unknown as QueryResult
    expect(() => store.offer("board", "w", { ...shown(1_000_000), result: unclonable })).not.toThrow()
    expect(() => store.flush()).not.toThrow()
    await settle()
    expect(await backend.index()).toEqual([])
    expect(store.peek("board", "w")).toBeUndefined()
  })

  it("rejects malformed stored rows on load and never serves them", async () => {
    const memory = memorySnapshotBackend()
    await memory.put(without(row("w", 1_000_000, 10), "asOf"))
    // An index that reports nothing keeps the prune out of the way, so only load validation runs.
    const store = createWidgetSnapshots({ backend: { ...memory, index: async () => [] }, principal: "p", now: () => 1_000_000 })
    await store.preload("board")
    expect(store.peek("board", "w")).toBeUndefined()
  })

  it("a row without asOf is removed by the next store's prune", async () => {
    const memory = memorySnapshotBackend()
    await memory.put(without(row("w", 1_000_000, 10), "asOf"))
    const store = createWidgetSnapshots({ backend: memory, principal: "p", now: () => 1_000_000 })
    await store.preload("board")
    expect(await memory.index()).toEqual([])
  })

  it("a row without bytes is removed and the other valid rows survive", async () => {
    const now = 1_000_000
    const memory = memorySnapshotBackend()
    await memory.put(row("good", now, 10))
    await memory.put(without(row("bad", now, 10), "bytes"))
    await memory.put(row("other", now, 10))
    const store = createWidgetSnapshots({ backend: memory, principal: "p", now: () => now })
    await store.preload("board")
    expect((await memory.index()).map(entry => entry.key[2]).sort()).toEqual(["good", "other"])
    expect(store.peek("board", "good")).toBeDefined()
  })

  it("preload called twice for one dashboard calls the backend once", async () => {
    const backend = memorySnapshotBackend()
    const load = vi.spyOn(backend, "load")
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => 1_000_000 })
    await store.preload("board")
    await store.preload("board")
    expect(load).toHaveBeenCalledOnce()
  })

  it("an offer is visible to peek at once even when its write waits for the 30 s rule", () => {
    let clock = 1_000_000
    const backend = memorySnapshotBackend()
    const put = vi.spyOn(backend, "put")
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => clock })
    store.offer("board", "w", shown(clock))
    clock += 1_000
    const later = { ...shown(clock), result: { ...result, series: [] } }
    store.offer("board", "w", later)
    expect(put).toHaveBeenCalledTimes(1)
    expect(store.peek("board", "w")?.shown?.asOf).toBe(clock)
    expect(store.peek("board", "w")?.result).toEqual({ ...result, series: [] })
  })

  it("dispose drops the records and stops every later write", async () => {
    const backend = memorySnapshotBackend()
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => 1_000_000 })
    store.offer("board", "w", shown(1_000_000))
    expect(store.peek("board", "w")).toBeDefined()
    store.dispose()
    expect(store.peek("board", "w")).toBeUndefined()
    const put = vi.spyOn(backend, "put")
    store.offer("board", "w", shown(1_000_000))
    store.flush()
    expect(put).not.toHaveBeenCalled()
    expect(store.peek("board", "w")).toBeUndefined()
    await expect(store.preload("board")).resolves.toBeUndefined()
  })

  it("serves a dashboard's rows while the creation-time prune is still reading its index", async () => {
    const now = 1_000_000
    const backend = memorySnapshotBackend()
    await backend.put(row("w", now - 1000, 100))
    backend.index = () => new Promise(() => {})
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => now })
    await store.preload("board")
    expect(store.peek("board", "w")).toBeDefined()
    store.dispose()
  })

  it("keeps the total under the limit during the session by removing the oldest other records", async () => {
    const now = 100 * SNAPSHOT_MAX_AGE_MS
    const backend = memorySnapshotBackend()
    const mb = 1024 * 1024
    await backend.put(row("oldest", now - 3000, 10.5 * mb))
    await backend.put(row("middle", now - 2000, 10.5 * mb))
    await backend.put(row("newer", now - 1000, 10.5 * mb))
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => now })
    await settle()
    await settle()
    const big: QueryResult = { series: [{ name: "x".repeat(900_000), labels: {}, points: [] }] }
    store.offer("board", "fresh", { ...shown(now), result: big })
    await settle()
    await settle()
    const left = await backend.index()
    expect(left.map(entry => entry.key[2]).sort()).toEqual(["fresh", "middle", "newer"])
    expect(left.reduce((sum, entry) => sum + entry.bytes, 0)).toBeLessThanOrEqual(SNAPSHOT_MAX_TOTAL_BYTES)
    store.dispose()
  })

  it("offers without cloning and serves the held result as it is", () => {
    const now = 1_000_000
    const backend = memorySnapshotBackend()
    backend.put = async () => undefined
    const clone = vi.spyOn(globalThis, "structuredClone")
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => now })
    const withExtras = { ...result, diagnostics: { receipts: [] }, serverTime: 5 } as unknown as QueryResult
    store.offer("board", "w", { ...shown(now), result: withExtras })
    const peeked = store.peek("board", "w")!
    expect(clone).not.toHaveBeenCalled()
    expect(peeked.result?.series).toBe(result.series)
    expect(peeked.result).not.toHaveProperty("diagnostics")
    expect(peeked.result).not.toHaveProperty("serverTime")
    expect(store.peek("board", "w")!.result).toBe(peeked.result)
    store.dispose()
  })

  it("does not serve a record saved under a clock that ran ahead", () => {
    const now = 1_000_000
    const store = createWidgetSnapshots({ backend: memorySnapshotBackend(), principal: "p", now: () => now })
    store.offer("board", "ahead", shown(now + 120_000))
    expect(store.peek("board", "ahead")).toBeUndefined()
    store.offer("board", "close", shown(now + 30_000))
    expect(store.peek("board", "close")).toBeDefined()
    store.dispose()
  })

  it("the prune keeps this session's write only for its own principal's row", async () => {
    const now = 1_000_000
    const backend = memorySnapshotBackend()
    const index = backend.index
    let release!: () => void
    const gate = new Promise<void>(resolve => { release = resolve })
    backend.index = async () => { await gate; return index() }
    await backend.put({ ...row("w", now - 1000, 100), principal: "other" })
    const store = createWidgetSnapshots({ backend, principal: "p", now: () => now })
    store.offer("board", "w", shown(now))
    release()
    await settle()
    await settle()
    expect((await backend.index()).map(entry => entry.key.join("/")).sort()).toEqual(["p/board/w"])
    store.dispose()
  })

  it("rolls back size accounting and reconciles when a write fails so later records are not evicted early", async () => {
    const now = 1_000_000
    const backend = memorySnapshotBackend()
    const sixteenMb = 16 * 1024 * 1024
    // Start with 31.5 MB stored across two older entries; 0.5 MB headroom remains.
    await backend.put(row("older", now - 2000, sixteenMb))
    await backend.put(row("newer", now - 1000, 15.5 * 1024 * 1024))

    const realPut = backend.put
    let failNextPut = true
    backend.put = async rec => {
      if (failNextPut) {
        failNextPut = false
        throw new Error("QuotaExceededError")
      }
      return realPut(rec)
    }

    const store = createWidgetSnapshots({ backend, principal: "p", now: () => now })
    await settle()
    await settle()

    // Offer a 400 KB record whose put fails: size accounting must roll back so the next 400 KB write still fits without evicting "older".
    const chunk: QueryResult = { series: [{ name: "x".repeat(400_000), labels: {}, points: [] }] }
    store.offer("board", "failed", { ...shown(now), result: chunk })
    await settle()
    await settle()

    store.offer("board", "ok", { ...shown(now + 100), result: chunk })
    await settle()
    await settle()

    const left = (await backend.index()).map(entry => entry.key[2]).sort()
    expect(left).toEqual(["newer", "ok", "older"])
    store.dispose()
  })

  it("reconciles size accounting when an eviction removal fails so the budget stays enforced on the next write", async () => {
    const now = 1_000_000
    const backend = memorySnapshotBackend()
    const elevenMb = 11 * 1024 * 1024
    await backend.put(row("oldest", now - 3000, elevenMb))
    await backend.put(row("middle", now - 2000, elevenMb))
    await backend.put(row("newer", now - 1000, 9.5 * 1024 * 1024))

    const realRemove = backend.remove
    let failFirstRemove = true
    backend.remove = async keys => {
      if (failFirstRemove) {
        failFirstRemove = false
        throw new Error("AbortError")
      }
      return realRemove(keys)
    }

    const store = createWidgetSnapshots({ backend, principal: "p", now: () => now })
    await settle()
    await settle()

    // First write tries to evict "oldest", remove fails, so sizes reconciles with "oldest" still present.
    const big: QueryResult = { series: [{ name: "y".repeat(800_000), labels: {}, points: [] }] }
    store.offer("board", "w1", { ...shown(now), result: big })
    await settle()
    await settle()
    await settle()

    // Next write sees the reconciled index and succeeds in evicting "oldest", keeping total <= 32 MB.
    store.offer("board", "w2", { ...shown(now + 100), result: big })
    await settle()
    await settle()

    const left = await backend.index()
    expect(left.map(entry => entry.key[2]).sort()).toEqual(["middle", "newer", "w1", "w2"])
    expect(left.reduce((sum, entry) => sum + entry.bytes, 0)).toBeLessThanOrEqual(SNAPSHOT_MAX_TOTAL_BYTES)
    store.dispose()
  })
})
