import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryScheduler, createResolvedQueryFetcher, type QueryFetcher, type QueryPriority } from "./query"
import type { QueryRequest, QueryResult } from "./schema"

const request: QueryRequest = { providerId: "metrics", kind: "metrics", query: "up", start: 0, end: 1000, step: 1 }
const data: QueryResult = { series: [] }

/** A source whose calls stay pending until release(query); started records the order in which queries start. */
function gate() {
  const started: string[] = []
  const resolvers = new Map<string, (result: QueryResult) => void>()
  const source = vi.fn((r: QueryRequest) => new Promise<QueryResult>(resolve => {
    started.push(r.query)
    resolvers.set(r.query, resolve)
  }))
  const release = (query: string) => resolvers.get(query)?.(data)
  return { source, started, release }
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date("2026-11-30T12:00:00Z"))
})
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks() })

describe("query scheduler priority", () => {
  it("starts a queued interactive query before a background one queued earlier", async () => {
    const { source, started, release } = gate()
    const scheduler = createQueryScheduler(source, { concurrency: 2, cacheTTL: 0 })
    const run = (query: string, priority?: QueryPriority) => scheduler({ ...request, query }, new AbortController().signal, { priority })
    void run("a"); void run("b")
    void run("background", "background"); void run("interactive")
    await vi.advanceTimersByTimeAsync(0)
    expect(started).toEqual(["a", "b"])
    release("a"); await vi.advanceTimersByTimeAsync(0)
    expect(started).toEqual(["a", "b", "interactive"])
  })

  it("keeps one slot free of background work", async () => {
    const { source, started, release } = gate()
    const scheduler = createQueryScheduler(source, { concurrency: 2, cacheTTL: 0 })
    const run = (query: string) => scheduler({ ...request, query }, new AbortController().signal, { priority: "background" })
    void run("first"); void run("second")
    await vi.advanceTimersByTimeAsync(0)
    // Only the first background query starts; the second waits for the reserved slot to be needed.
    expect(started).toEqual(["first"])
    release("first"); await vi.advanceTimersByTimeAsync(0)
    expect(started).toEqual(["first", "second"])
  })

  it("runs background work when concurrency is 1 and nothing interactive waits", async () => {
    const { source, started } = gate()
    const scheduler = createQueryScheduler(source, { concurrency: 1, cacheTTL: 0 })
    void scheduler({ ...request, query: "only" }, new AbortController().signal, { priority: "background" })
    await vi.advanceTimersByTimeAsync(0)
    expect(started).toEqual(["only"])
  })

  it("raises a queued background entry that an interactive caller joins", async () => {
    const { source, started, release } = gate()
    const scheduler = createQueryScheduler(source, { concurrency: 2, cacheTTL: 0 })
    const run = (query: string, priority?: QueryPriority) => scheduler({ ...request, query }, new AbortController().signal, { priority })
    void run("a"); void run("b")
    void run("shared", "background")
    void run("other")
    // The interactive join upgrades "shared" in place, so it now precedes "other" in the queue.
    void run("shared", "interactive")
    await vi.advanceTimersByTimeAsync(0)
    expect(started).toEqual(["a", "b"])
    release("a"); await vi.advanceTimersByTimeAsync(0)
    expect(started).toEqual(["a", "b", "shared"])
    release("b"); await vi.advanceTimersByTimeAsync(0)
    expect(started).toEqual(["a", "b", "shared", "other"])
  })

  it("copies a tail receipt onto the execution it starts", async () => {
    const scheduler = createQueryScheduler(vi.fn(async () => data), { cacheTTL: 0 })
    await scheduler(request, new AbortController().signal, { receipt: { reuse: "tail", reusedPoints: 287 } })
    expect(scheduler.diagnostics!.getSnapshot().at(-1)).toMatchObject({ reuse: "tail", reusedPoints: 287, state: "complete" })
  })

  it("records an answer that made no request", () => {
    const source = vi.fn(async () => data)
    const scheduler = createQueryScheduler(source)
    scheduler.record!(request, { series: [{ name: "a", labels: {}, points: [{ timestamp: 1, value: 1 }] }] }, 289)
    expect(scheduler.diagnostics!.getSnapshot().at(-1)).toMatchObject({
      reuse: "store", reusedPoints: 289, state: "complete", totalMs: 0, counts: { series: 1, points: 1 },
    })
    expect(source).not.toHaveBeenCalled()
  })

  it("forwards call options through a resolved fetcher", async () => {
    const record = vi.fn()
    const inner = Object.assign(vi.fn(async () => data), { record })
    const resolved = { ...request, query: "resolved" }
    const fetcher = createResolvedQueryFetcher(inner as unknown as QueryFetcher, () => resolved)
    const signal = new AbortController().signal
    await fetcher(request, signal, { priority: "background" })
    expect(inner).toHaveBeenCalledWith(resolved, signal, { priority: "background" })
    // A record call names the same resolved request as the fetcher does.
    fetcher.record!(request, data, 5)
    expect(record).toHaveBeenCalledWith(resolved, data, 5)
  })
})
