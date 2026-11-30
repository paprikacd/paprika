import { describe, expect, it, vi, type Mock } from "vitest"
import type { QueryCallOptions, QueryFetcher } from "./query"
import type { QueryDiagnosticStore } from "./query-diagnostics"
import { providerEligibility, createSeriesStore, type SeriesStoreFetcher, type SeriesStoreOptions } from "./series-store"
import type { QueryRequest, QueryResult } from "./schema"

const STEP = 300
/** A fake scheduler over a provider whose value at second t is t % 997. `series(t)` names the series alive at t. */
const T = 1_700_086_415
const G1 = 1_700_086_200
const G0 = 1_700_000_100

type Series = NonNullable<QueryResult["series"]>[number]
type Hold = (request: QueryRequest, options?: QueryCallOptions) => boolean

interface HarnessOptions {
  series?: (t: number) => string[]
  value?: (name: string, t: number, request: QueryRequest) => number
  respond?: (request: QueryRequest, answer: QueryResult) => QueryResult
  store?: Partial<SeriesStoreOptions>
  diagnostics?: QueryDiagnosticStore
  /** Rounds every timestamp to whole milliseconds, as a backend may. */
  wholeMilliseconds?: boolean
  /** Stamps `serverTime` on every response, from the harness clock in Unix seconds. */
  serverTime?: (clock: number) => number
  /** Gives every response a cache age, in milliseconds. */
  cacheAgeMs?: number
}

interface Call { request: QueryRequest; options?: QueryCallOptions; signal: AbortSignal }
interface Held { request: QueryRequest; release: () => void; fail: (reason: unknown) => void }

function answerFor(
  request: QueryRequest,
  series: (t: number) => string[],
  value: NonNullable<HarnessOptions["value"]>,
  wholeMilliseconds: boolean,
): QueryResult {
  const byName = new Map<string, Series>()
  for (let t = request.start; t <= request.end; t += request.step) {
    for (const name of series(t)) {
      let entry = byName.get(name)
      if (!entry) {
        entry = { name, labels: {}, points: [] }
        byName.set(name, entry)
      }
      entry.points.push({ timestamp: wholeMilliseconds ? Math.round(t * 1000) : t * 1000, value: value(name, t, request) })
    }
  }
  return { series: [...byName.values()] }
}

function harness(options: HarnessOptions = {}) {
  let clock = T
  const control: { hold: Hold } = { hold: () => false }
  const calls: Call[] = []
  const held: Held[] = []
  const series = options.series ?? (() => ["a"])
  const value = options.value ?? ((_name: string, t: number) => t % 997)
  const respond = options.respond ?? ((_request: QueryRequest, answer: QueryResult) => answer)
  const record = vi.fn()
  const scheduler = Object.assign(
    (request: QueryRequest, signal: AbortSignal, callOptions?: QueryCallOptions): Promise<QueryResult> => {
      calls.push({ request: { ...request }, options: callOptions, signal })
      let answer = respond(request, answerFor(request, series, value, options.wholeMilliseconds ?? false))
      if (options.serverTime) answer = { ...answer, serverTime: options.serverTime(clock) }
      if (options.cacheAgeMs !== undefined) answer = { ...answer, diagnostics: { cache: { status: "hit", ageMs: options.cacheAgeMs } } as unknown as QueryResult["diagnostics"] }
      if (!control.hold(request, callOptions)) return Promise.resolve(answer)
      return new Promise<QueryResult>((resolve, reject) => {
        held.push({ request: { ...request }, release: () => resolve(answer), fail: reject })
      })
    },
    { record, diagnostics: options.diagnostics },
  ) as QueryFetcher
  const store: SeriesStoreFetcher = createSeriesStore(scheduler, {
    eligible: () => true,
    now: () => clock,
    ...options.store,
  })
  return {
    store,
    calls,
    held,
    record: record as Mock,
    control,
    /** Sets the clock in Unix seconds. */
    at(seconds: number) { clock = seconds },
    /** A 24 h metrics request ending at `end`. */
    day(end: number, extra: Partial<QueryRequest> = {}): QueryRequest {
      return { providerId: "prom", kind: "metrics", query: "up", start: end - 86_400, end, step: STEP, ...extra }
    },
    ask(request: QueryRequest, callOptions?: QueryCallOptions, signal: AbortSignal = new AbortController().signal): Promise<QueryResult> {
      return store(request, signal, callOptions)
    },
  }
}

/** The expected values of one series at every grid time in [from, to], then the head at `head`. */
function expected(from: number, to: number, head: number): number[] {
  const values: number[] = []
  for (let t = from; t <= to; t += STEP) values.push(t % 997)
  values.push(head % 997)
  return values
}

function valueAt(result: QueryResult, name: string, seconds: number): number | null | undefined {
  const series = result.series?.find(entry => entry.name === name)
  return series?.points.find(point => point.timestamp === seconds * 1000)?.value
}

const flush = () => new Promise<void>(resolve => setTimeout(resolve, 0))

describe("series store", () => {
  it.each([
    ["eligible is false", { store: { eligible: () => false } }, {}],
    ["the kind is records", {}, { kind: "records" as const }],
    ["a trace id is set", {}, { traceId: "trace-1" }],
    ["the step is not an integer", {}, { step: 7.5 }],
    ["the window is too short for the grid", {}, { start: 0, end: 3600, step: 3600 }],
  ])("passes an ineligible request through unchanged when %s", async (_label, setup, extra) => {
    const h = harness(setup as HarnessOptions)
    const request = h.day(T, extra as Partial<QueryRequest>)
    const result = await h.ask(request)
    expect(h.calls).toHaveLength(1)
    expect(h.calls[0].request).toEqual(request)
    expect(result.grid).toBeUndefined()
  })

  it("passes the first off-grid request through and seeds on the next", async () => {
    const h = harness()
    h.at(T)
    const first = await h.ask(h.day(T))
    expect(h.calls.map(c => [c.request.start, c.request.end])).toEqual([[T - 86_400, T]])
    expect(first.grid).toBeUndefined()

    h.at(T + 15)
    const second = await h.ask(h.day(T + 15))
    expect(h.calls.slice(1).map(c => [c.request.start, c.request.end])).toEqual([[G0, G1], [T + 15 - 300, T + 15]])
    expect(second.grid).toEqual({ step: 300, settledUntil: (G1 - 300) * 1000 })
    expect(second.series![0].points).toHaveLength(289) // 288 grid samples and the head
    expect(second.series![0].points.at(-1)).toEqual({ timestamp: (T + 15) * 1000, value: (T + 15) % 997 })
  })

  it("passes concurrent first-sight calls through and seeds on the next", async () => {
    const h = harness()
    h.at(T)
    const [a, b] = await Promise.all([h.ask(h.day(T)), h.ask(h.day(T))])
    expect(h.calls.map(c => c.request)).toEqual([h.day(T), h.day(T)])
    expect(a.grid).toBeUndefined()
    expect(b.grid).toBeUndefined()

    h.at(T + 15)
    const third = await h.ask(h.day(T + 15))
    expect(h.calls.slice(2).map(c => [c.request.start, c.request.end])).toEqual([[G0, G1], [T + 15 - 300, T + 15]])
    expect(third.grid).toBeDefined()
  })

  it("fetches only the provisional tail and the head on a later tick", async () => {
    const h = harness()
    h.at(T)
    await h.ask(h.day(T))
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    const before = h.calls.length

    h.at(T + 30)
    const third = await h.ask(h.day(T + 30))
    const sent = h.calls.slice(before).filter(c => c.options?.priority !== "background")
    expect(sent.map(c => [c.request.start, c.request.end])).toEqual([[G1 - 300, G1], [T + 30 - 300, T + 30]])
    expect(sent[0].options?.receipt).toEqual({ reuse: "tail", reusedPoints: 287 })
    expect(third.series![0].points.map(p => p.value)).toEqual(expected(G0, G1, T + 30))
  })

  it("settles samples by the server's clock when the response carries one", async () => {
    // The browser clock runs 600 s ahead of the server.
    const h = harness({ serverTime: clock => clock - 600 })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    const seeded = await h.ask(h.day(T + 15))
    const server = T + 15 - 600
    expect(seeded.grid!.settledUntil).toBeLessThanOrEqual((server - 300) * 1000)

    const before = h.calls.length
    h.at(T + 30)
    await h.ask(h.day(T + 30))
    const tail = h.calls.slice(before).filter(c => c.options?.priority !== "background")[0]
    // The tail starts right after the newest sample settled by the server's time, so it re-reads every sample younger than 300 s there.
    expect(tail.request.start).toBe(Math.floor((T + 30 - 600 - 300) / STEP) * STEP + STEP)
  })

  it("settles a cached response by the time it was produced", async () => {
    const S = 1_700_086_505
    const fresh = harness({ serverTime: clock => clock })
    const aged = harness({ serverTime: clock => clock, cacheAgeMs: 15_000 })
    const settled: number[] = []
    for (const h of [fresh, aged]) {
      h.at(S)
      await h.ask(h.day(S))
      settled.push((await h.ask(h.day(S))).grid!.settledUntil!)
    }
    expect(settled[0] - settled[1]).toBe(STEP * 1000)
  })

  it("seeds at once when the request is already on the grid", async () => {
    const h = harness()
    h.at(G1 + 300)
    const first = await h.ask(h.day(G1 + 300))
    expect(h.calls).toHaveLength(1)
    expect(first.grid).toBeDefined()

    const before = h.calls.length
    h.at(G1 + 600)
    await h.ask(h.day(G1 + 600))
    const sent = h.calls.slice(before).filter(c => c.options?.priority !== "background")
    expect(sent.map(c => [c.request.start, c.request.end])).toEqual([[G1 + 300, G1 + 600]])
  })

  it("seeds at once for a background request", async () => {
    const h = harness()
    h.at(T)
    await h.ask(h.day(T), { priority: "background" })
    expect(h.calls.map(c => [c.request.start, c.request.end, c.options?.priority])).toEqual([
      [G0, G1, "background"],
      [T - 300, T, "background"],
    ])
  })

  it("answers with no request when every sample is settled", async () => {
    const FROM = G1 - 86_400
    const TO = G1
    const h = harness()
    h.at(TO + 3_600)
    await h.ask(h.day(TO))
    await h.ask(h.day(TO))
    expect(h.calls.filter(c => c.options?.priority !== "background")).toHaveLength(1) // the second answer sends only its self-check
    expect(h.record).toHaveBeenCalledWith(expect.objectContaining({ start: FROM, end: TO }), expect.anything(), 289)
  })

  it("drops values a later response no longer returns, and appends a new series", async () => {
    let alive = (_t: number): string[] => ["a"]
    const h = harness({ series: t => alive(t) })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))
    expect(valueAt(await h.ask(h.day(T + 15)), "a", G1)).toBe(G1 % 997)

    alive = t => (t <= G1 - 300 ? ["a"] : ["b"])
    h.at(T + 30)
    const merged = await h.ask(h.day(T + 30))
    expect(merged.series!.map(entry => entry.name)).toEqual(["a", "b"])
    expect(valueAt(merged, "a", G1)).toBeUndefined()
    expect(merged.series![1].points.map(p => p.timestamp)).toEqual([G1 * 1000, (T + 30) * 1000])
    expect(merged.series![1].points.map(p => p.value)).toEqual([G1 % 997, (T + 30) % 997])
  })

  it("fetches the whole window when stored samples no longer overlap it", async () => {
    const h = harness()
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))

    const far = T + 3 * 86_400
    const g0 = Math.ceil((far - 86_400) / STEP) * STEP
    const g1 = Math.floor(far / STEP) * STEP
    const before = h.calls.length
    h.at(far)
    const answer = await h.ask(h.day(far))
    const nonBackground = h.calls.slice(before).filter(c => c.options?.priority !== "background")
    expect(nonBackground.filter(c => c.request.start === g0 && c.request.end === g1)).toHaveLength(1)
    const points = answer.series!.flatMap(entry => entry.points)
    expect(points.every(p => p.timestamp >= g0 * 1000)).toBe(true)
    expect(h.store.stats().samples).toBeLessThanOrEqual(290)
  })

  it("an older response never replaces newer samples", async () => {
    let version = 1
    const h = harness({ value: (_name, t) => (t === G1 ? version : t % 997) })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))

    h.control.hold = (_request, options) => options?.priority !== "background"
    h.at(T + 30)
    version = 1
    const a = h.ask(h.day(T + 30), { priority: "interactive" })
    h.at(T + 45)
    version = 2
    const b = h.ask(h.day(T + 45), { priority: "interactive" })

    // Held calls: 0 and 1 are the first tail and head, 2 and 3 the second pair.
    expect(h.held[2].request.start).toBe(G1 - 300)
    expect(h.held[2].request.end).toBe(G1)
    h.held[2].release()
    h.held[3].release()
    await b
    h.held[0].release()
    h.held[1].release()
    const aResult = await a
    expect(valueAt(aResult, "a", G1)).toBe(2)
  })

  it("refuses a truncated response, duplicate series or off-grid timestamps", async () => {
    const cases: [string, (answer: QueryResult) => QueryResult][] = [
      ["truncated", answer => ({ ...answer, truncated: true })],
      ["duplicate series", answer => ({ ...answer, series: [answer.series![0], { ...answer.series![0] }] })],
      ["off-grid timestamps", answer => ({
        ...answer,
        series: answer.series!.map(s => ({ ...s, points: s.points.map(p => ({ ...p, timestamp: p.timestamp + 1000 })) })),
      })],
    ]
    for (const [label, corrupt] of cases) {
      let corrupting = false
      const h = harness({ respond: (request, answer) => (corrupting && request.end === G1 ? corrupt(answer) : answer) })
      h.at(T + 15)
      await h.ask(h.day(T + 15))
      await h.ask(h.day(T + 15))

      corrupting = true
      h.at(T + 30)
      const answer = await h.ask(h.day(T + 30))
      expect(answer.grid, label).toBeUndefined()
      expect(answer.series![0].points).toHaveLength(289)
      expect(h.store.stats().unmergeable).toBe(1)

      corrupting = false
      const before = h.calls.length
      h.at(T + 45)
      await h.ask(h.day(T + 45))
      expect(h.calls.slice(before).map(c => c.request)).toEqual([h.day(T + 45)])
    }
  })

  it("disables merging for an identity whose self-check disagrees", async () => {
    let plus = false
    const h = harness({
      value: (_name, t, request) => (plus && request.start === G0 && request.end === G1 ? t % 997 + 1 : t % 997),
    })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))

    plus = true
    h.at(T + 30)
    await h.ask(h.day(T + 30))
    await flush()
    expect(h.store.stats().mismatches).toBe(1)

    const before = h.calls.length
    h.at(T + 45)
    await h.ask(h.day(T + 45))
    expect(h.calls.slice(before).map(c => c.request)).toEqual([h.day(T + 45)])
  })

  it("checks the first merged answer and every 20th after", async () => {
    const h = harness()
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))
    const checkTicks: number[] = []
    for (let tick = 1; tick <= 41; tick++) {
      h.at(T + 15 + tick)
      const before = h.calls.length
      await h.ask(h.day(T + 15 + tick))
      await flush()
      const sentChecks = h.calls.slice(before).filter(c => c.options?.priority === "background" && c.request.start === G0 && c.request.end === G1)
      if (sentChecks.length > 0) checkTicks.push(tick)
    }
    // Merged answer number n is tick n, because the seeding calls are not merged.
    expect(checkTicks).toEqual([1, 21, 41])
  })

  it("gives sub-requests the caller's priority and the tail receipt", async () => {
    const h = harness()
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))
    const before = h.calls.length
    h.at(T + 30)
    await h.ask(h.day(T + 30), { priority: "interactive" })
    const sent = h.calls.slice(before).filter(c => c.options?.priority !== "background")
    expect(sent.map(c => c.options?.priority)).toEqual(["interactive", "interactive"])
    expect(sent[0].options?.receipt).toEqual({ reuse: "tail", reusedPoints: 287 })
  })

  it("rejects with an AbortError when the caller aborts, and passes its signal on", async () => {
    const h = harness()
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))

    const controller = new AbortController()
    h.control.hold = (_request, options) => options?.priority !== "background"
    h.at(T + 30)
    const pending = h.ask(h.day(T + 30), undefined, controller.signal)
    const sent = h.calls.slice(-2)
    expect(sent.every(c => c.signal === controller.signal)).toBe(true)
    const abort = new DOMException("The query was aborted.", "AbortError")
    h.held[0].fail(abort)
    h.held[1].fail(abort)
    const error = await pending.catch((reason: unknown) => reason)
    expect(error).toBeInstanceOf(DOMException)
    expect((error as DOMException).name).toBe("AbortError")

    const callsBefore = h.calls.length
    const aborted = new AbortController()
    aborted.abort()
    const immediate = await h.ask(h.day(T + 45), undefined, aborted.signal).catch((reason: unknown) => reason)
    expect(immediate).toBeInstanceOf(DOMException)
    expect((immediate as DOMException).name).toBe("AbortError")
    expect((immediate as DOMException).message).toBe("The query was cancelled.")
    expect(h.calls).toHaveLength(callsBefore)
  })

  it("drops the least recently used identity over maxBytes", async () => {
    // One identity holds 289 samples at 48 bytes, about 13.9 kB. Two fit in 30 kB, three do not.
    const h = harness({ store: { maxBytes: 30_000 } })
    h.at(G1 + 600)
    await h.ask(h.day(G1, { query: "up" }))
    await h.ask(h.day(G1, { query: "down" }))
    await h.ask(h.day(G1, { query: "up" })) // touches "up", so "down" is now the least recently used
    await h.ask(h.day(G1, { query: "cpu" }))
    expect(h.store.stats().bytes).toBeLessThanOrEqual(30_000)

    h.at(G1 + 900)
    const beforeUp = h.calls.length
    await h.ask(h.day(G1 + 300, { query: "up" }))
    const upSent = h.calls.slice(beforeUp).filter(c => c.options?.priority !== "background")
    expect(upSent.map(c => [c.request.start, c.request.end])).toEqual([[G1, G1 + 300]]) // "up" kept its samples: a tail only

    const beforeDown = h.calls.length
    await h.ask(h.day(G1, { query: "down" }))
    const downSent = h.calls.slice(beforeDown).filter(c => c.options?.priority !== "background")
    expect(downSent.map(c => [c.request.start, c.request.end])).toEqual([[G1 - 86_400, G1]]) // "down" lost its samples: the full window
  })

  it("bounds the identity map to 500 identities", async () => {
    const h = harness()
    h.at(T)
    for (let i = 0; i < 501; i++) await h.ask(h.day(T, { query: `q${i}` }))
    expect(h.store.stats().identities).toBe(500)
  })

  it("answers a concurrent call that resumes after a refusal with the original request's own answer", async () => {
    let corruptNext = false
    const h = harness({
      respond: (request, answer) => {
        if (corruptNext && request.end === G1) {
          corruptNext = false
          return { ...answer, truncated: true }
        }
        return answer
      },
    })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))

    h.control.hold = (_request, options) => options?.priority !== "background"
    h.at(T + 30)
    const a = h.ask(h.day(T + 30), { priority: "interactive" })
    corruptNext = true
    const b = h.ask(h.day(T + 30), { priority: "interactive" })
    // Held calls: 0 and 1 belong to A, 2 and 3 to B. B's tail is the truncated one.
    h.control.hold = () => false
    h.held[2].release()
    h.held[3].release()
    const bResult = await b
    expect(bResult.grid).toBeUndefined()
    h.held[0].release()
    h.held[1].release()
    const aResult = await a
    expect(aResult.grid).toBeUndefined()
    expect(aResult.series![0].points).toHaveLength(289)
    expect(h.store.stats().samples).toBe(0)
    expect(h.store.stats().unmergeable).toBe(1)
  })

  it("does not change mismatches when a self-check returns after its identity was refused", async () => {
    let plus = false
    let corruptNext = false
    const h = harness({
      value: (_name, t, request) => (plus && request.start === G0 && request.end === G1 ? t % 997 + 1 : t % 997),
      respond: (request, answer) => (corruptNext && request.end === G1 ? { ...answer, truncated: true } : answer),
    })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))

    h.control.hold = (_request, options) => options?.priority === "background"
    plus = true
    h.at(T + 30)
    await h.ask(h.day(T + 30)) // starts a check, which is held
    h.control.hold = () => false
    corruptNext = true
    h.at(T + 45)
    await h.ask(h.day(T + 45)) // refuses the identity
    expect(h.store.stats().unmergeable).toBe(1)

    h.held[0].release()
    await flush()
    expect(h.store.stats().mismatches).toBe(0)
  })

  it("passes the original request through when the head is truncated and marks the identity unmergeable", async () => {
    let corruptHead = false
    const h = harness({
      respond: (request, answer) => {
        if (corruptHead && request.end === T + 30) {
          corruptHead = false
          return { ...answer, truncated: true }
        }
        return answer
      },
    })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))

    corruptHead = true
    h.at(T + 30)
    const before = h.calls.length
    const answer = await h.ask(h.day(T + 30))
    expect(answer.grid).toBeUndefined()
    expect(answer.series![0].points).toHaveLength(289)
    expect(h.calls.slice(before).at(-1)!.request).toEqual(h.day(T + 30))
    expect(h.store.stats().unmergeable).toBe(1)
  })

  it("refuses an on-grid first sight that is truncated, returning it without grid", async () => {
    const h = harness({
      respond: (request, answer) => (request.query === "bad" ? { ...answer, truncated: true } : answer),
    })
    h.at(G1 + 600)
    const answer = await h.ask(h.day(G1, { query: "bad" }))
    expect(answer.grid).toBeUndefined()
    expect(h.store.stats().unmergeable).toBe(1)
    const before = h.calls.length
    await h.ask(h.day(G1, { query: "bad" }))
    expect(h.calls.slice(before).map(c => c.request)).toEqual([h.day(G1, { query: "bad" })])
  })

  it("refuses a response that sets truncation without truncated", async () => {
    let corruptNext = false
    const h = harness({
      respond: (request, answer) => (corruptNext && request.end === G1 ? { ...answer, truncation: { reason: "row_limit" } } : answer),
    })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))
    corruptNext = true
    h.at(T + 30)
    const answer = await h.ask(h.day(T + 30))
    expect(answer.grid).toBeUndefined()
    expect(h.store.stats().unmergeable).toBe(1)
  })

  it("starts no second self-check while one is in flight", async () => {
    const h = harness({ store: { checkEvery: 1 } })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))
    h.control.hold = (_request, options) => options?.priority === "background"
    for (let tick = 1; tick <= 5; tick++) {
      h.at(T + 15 + tick)
      await h.ask(h.day(T + 15 + tick))
      await flush()
    }
    const checks = h.held.filter(entry => entry.request.start === G0 && entry.request.end === G1)
    expect(checks).toHaveLength(1)
    checks[0].release()
    await flush()
  })

  it("stops merging after five merged answers while a due self-check has not finished", async () => {
    const h = harness()
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))
    h.control.hold = (_request, options) => options?.priority === "background"
    // Tick 1 makes the first check due and sends it; it is held.
    for (let tick = 1; tick <= 6; tick++) {
      h.at(T + 15 + tick)
      const answer = await h.ask(h.day(T + 15 + tick))
      expect(answer.grid).toBeDefined()
      await flush()
    }
    const check = h.held.filter(entry => entry.request.start === G0 && entry.request.end === G1)
    expect(check).toHaveLength(1)

    const before = h.calls.length
    h.at(T + 22)
    const passed = await h.ask(h.day(T + 22), { priority: "interactive" })
    expect(h.calls.slice(before).map(c => c.request)).toEqual([h.day(T + 22)])
    expect(h.calls[before].options).toEqual({ priority: "interactive" })
    expect(passed.grid).toBeUndefined()

    check[0].release()
    await flush()
    const after = h.calls.length
    h.at(T + 23)
    const merged = await h.ask(h.day(T + 23))
    expect(merged.grid).toBeDefined()
    expect(h.calls.slice(after).some(c => c.request.start !== T + 23 - 86_400)).toBe(true)
  })

  it("starts a self-check again after a failed one", async () => {
    const h = harness()
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))
    h.control.hold = (_request, options) => options?.priority === "background"
    h.at(T + 16)
    await h.ask(h.day(T + 16))
    await flush()
    const first = h.held.find(entry => entry.request.start === G0 && entry.request.end === G1)!
    first.fail(new Error("check failed"))
    await flush()

    h.at(T + 17)
    await h.ask(h.day(T + 17))
    await flush()
    const checks = h.held.filter(entry => entry.request.start === G0 && entry.request.end === G1)
    expect(checks).toHaveLength(2)
    checks[1].release()
    await flush()
  })

  it("never reports a head rejection as unhandled, and applies a tail that succeeded", async () => {
    const unhandled: unknown[] = []
    const listener = (reason: unknown) => unhandled.push(reason)
    process.on("unhandledRejection", listener)
    try {
      let extra = false
      const h = harness({
        series: t => (extra && t === G1 ? ["a", "b"] : ["a"]),
      })
      h.at(T + 15)
      await h.ask(h.day(T + 15))
      await h.ask(h.day(T + 15))
      expect(h.store.stats().samples).toBe(288)

      h.control.hold = (_request, options) => options?.priority !== "background"
      extra = true
      h.at(T + 30)
      const pending = h.ask(h.day(T + 30), { priority: "interactive" })
      h.held[1].fail(new Error("head failed"))
      await flush()
      await flush()
      h.held[0].release()
      await flush()
      // The tail is applied, then the original request is sent once and its answer is returned unchanged.
      expect(h.held).toHaveLength(3)
      expect(h.held[2].request).toEqual(h.day(T + 30))
      h.held[2].release()
      const answer = await pending
      expect(answer.grid).toBeUndefined()
      expect(answer.series![0].points).toHaveLength(289)
      await flush()
      expect(unhandled).toEqual([])
      // The tail added the series "b" at G1, one sample, and kept "a" at 288.
      expect(h.store.stats().samples).toBe(289)
    } finally {
      process.off("unhandledRejection", listener)
    }
  })

  it("rejects with the pass-through's error when the head and then the pass-through fail", async () => {
    const h = harness()
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))
    h.control.hold = (_request, options) => options?.priority !== "background"
    h.at(T + 30)
    const pending = h.ask(h.day(T + 30), { priority: "interactive" })
    const outcome = pending.catch((reason: unknown) => reason)
    h.held[1].fail(new Error("head failed"))
    h.held[0].release()
    await flush()
    h.held[2].fail(new Error("full failed"))
    expect(((await outcome) as Error).message).toBe("full failed")
  })

  it("throws AbortError after the awaits when the caller aborted, after applying a successful tail", async () => {
    let extra = false
    const h = harness({ series: t => (extra && t === G1 ? ["a", "b"] : ["a"]) })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))

    h.control.hold = (_request, options) => options?.priority !== "background"
    extra = true
    const controller = new AbortController()
    h.at(T + 30)
    const pending = h.ask(h.day(T + 30), { priority: "interactive" }, controller.signal)
    controller.abort()
    h.held[0].release()
    h.held[1].release()
    const error = await pending.catch((reason: unknown) => reason)
    expect((error as DOMException).name).toBe("AbortError")
    expect(h.store.stats().samples).toBe(289)
  })

  it("ignores points outside the requested range", async () => {
    let extraPoint = false
    const h = harness({
      respond: (request, answer) => {
        if (!extraPoint || request.end !== G1) return answer
        return {
          ...answer,
          series: answer.series!.map(s => ({ ...s, points: [...s.points, { timestamp: (G1 + 300) * 1000, value: 1 }] })),
        }
      },
    })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))
    extraPoint = true
    h.at(T + 30)
    await h.ask(h.day(T + 30))
    expect(h.store.stats().samples).toBe(288)
  })

  it("refuses a response that repeats a timestamp within one series", async () => {
    let corruptNext = false
    const h = harness({
      respond: (request, answer) => {
        if (!corruptNext || request.end !== G1) return answer
        return {
          ...answer,
          series: answer.series!.map(s => ({ ...s, points: [...s.points, s.points[0]] })),
        }
      },
    })
    h.at(T + 15)
    await h.ask(h.day(T + 15))
    await h.ask(h.day(T + 15))
    corruptNext = true
    h.at(T + 30)
    const answer = await h.ask(h.day(T + 30))
    expect(answer.grid).toBeUndefined()
    expect(h.store.stats().unmergeable).toBe(1)
  })

  it("matches the head when the request start is fractional and timestamps are whole milliseconds", async () => {
    const h = harness({ wholeMilliseconds: true })
    // Chosen so that last × 1000 is not an integer.
    const fractionalStart = 1_700_000_015.4321
    h.at(T + 15)
    await h.ask(h.day(T + 15, { start: fractionalStart }))
    const answer = await h.ask(h.day(T + 15, { start: fractionalStart }))
    const last = fractionalStart + 288 * STEP
    expect(Number.isInteger(last * 1000)).toBe(false)
    const points = answer.series![0].points
    expect(points.at(-1)!.timestamp).toBe(Math.round(last * 1000))
    expect(points).toHaveLength(289)
  })

  it("keeps an unmergeable identity unmergeable after eviction", async () => {
    const h = harness({ store: { maxBytes: 20_000 }, respond: (request, answer) => (request.query === "bad" ? { ...answer, truncated: true } : answer) })
    h.at(G1 + 600)
    await h.ask(h.day(G1, { query: "bad" })) // refused, so it holds no bytes
    await h.ask(h.day(G1, { query: "x1" }))
    await h.ask(h.day(G1, { query: "x2" })) // over 20 kB: an identity with samples is dropped
    expect(h.store.stats().identities).toBe(2)

    const before = h.calls.length
    await h.ask(h.day(G1, { query: "bad" }))
    expect(h.calls.slice(before).map(c => c.request)).toEqual([h.day(G1, { query: "bad" })])
    expect(h.store.stats().unmergeable).toBe(1)
  })

  it("exposes the scheduler's diagnostics", () => {
    const diagnostics = { records: [] } as unknown as QueryDiagnosticStore
    const h = harness({ diagnostics })
    expect(h.store.diagnostics).toBe(diagnostics)
    expect(h.store.requestIdentity).toBeUndefined()
  })
})

describe("providerEligibility", () => {
  const metrics = { kind: "metrics" as const, query: "up", start: 0, end: 3600, step: 60 }

  it("needs a provider that publishes its minimum step, and a step at or above it", () => {
    const eligible = providerEligibility(() => [
      { id: "prom", name: "P", type: "prometheus", capabilities: ["metrics"], minStepSeconds: 15 },
      { id: "pg", name: "G", type: "postgresql", capabilities: ["metrics"] },
    ])
    expect(eligible({ ...metrics, providerId: "prom", step: 15 })).toBe(true)
    expect(eligible({ ...metrics, providerId: "prom", step: 10 })).toBe(false)
    expect(eligible({ ...metrics, providerId: "pg", step: 60 })).toBe(false)
    expect(eligible({ ...metrics, providerId: "gone", step: 60 })).toBe(false)
  })
})
