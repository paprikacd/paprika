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
}

interface Call { request: QueryRequest; options?: QueryCallOptions; signal: AbortSignal }
interface Held { request: QueryRequest; release: () => void; fail: (reason: unknown) => void }

function answerFor(request: QueryRequest, series: (t: number) => string[], value: NonNullable<HarnessOptions["value"]>): QueryResult {
  const byName = new Map<string, Series>()
  for (let t = request.start; t <= request.end; t += request.step) {
    for (const name of series(t)) {
      let entry = byName.get(name)
      if (!entry) {
        entry = { name, labels: {}, points: [] }
        byName.set(name, entry)
      }
      entry.points.push({ timestamp: t * 1000, value: value(name, t, request) })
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
      const answer = respond(request, answerFor(request, series, value))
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
    for (let i = 1; i <= 41; i++) {
      h.at(T + 15 + i)
      await h.ask(h.day(T + 15 + i))
      await flush()
    }
    const checks = h.calls.filter(c => c.options?.priority === "background" && c.request.start === G0 && c.request.end === G1)
    expect(checks).toHaveLength(3)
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
    const h = harness({ series: () => ["a", "b"], store: { maxBytes: 20_000 } })
    for (const query of ["up", "down", "cpu"]) {
      h.at(G1 + 600)
      await h.ask(h.day(G1, { query }))
    }
    expect(h.store.stats().identities).toBeLessThan(3)
    expect(h.store.stats().bytes).toBeLessThanOrEqual(20_000)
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
