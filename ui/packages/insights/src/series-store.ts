import type { QueryCacheStats, QueryCallOptions, QueryFetcher } from "./query"
import type { Provider, QueryRequest, QueryResult } from "./schema"
import {
  coveredRanges,
  gridWindow,
  headRequest,
  missingRange,
  onGrid,
  settledRange,
  tailRequest,
  type GridRange,
  type GridWindow,
} from "./series-grid"
import { seriesKey } from "./time-window"

type ResponseSeries = NonNullable<QueryResult["series"]>[number]
type Outcome = { ok: true; value: QueryResult } | { ok: false; reason: unknown }

export interface SeriesStoreOptions {
  /** Whether a request may be answered from stored samples. The host checks the provider; the store checks the grid. */
  eligible: (request: QueryRequest) => boolean
  /** Unix seconds. Defaults to () => Date.now() / 1000. */
  now?: () => number
  /** Estimated bytes held before the least recently used identity is dropped. Default 16 * 1024 * 1024. */
  maxBytes?: number
  /** Merged answers between self-checks after the first. Default 20. */
  checkEvery?: number
}
export type SeriesStoreStats = QueryCacheStats
export type SeriesStoreFetcher = QueryFetcher & { stats: () => SeriesStoreStats }

const DEFAULT_MAX_BYTES = 16 * 1024 * 1024
const DEFAULT_CHECK_EVERY = 20
/** How long a window stays in an identity's memory. Samples older than the oldest remembered window are dropped. */
const WINDOW_MEMORY_SECONDS = 600
/** Measured cost of one stored sample, including its map entry and object overhead. */
const SAMPLE_BYTES = 48
const KEY_CHAR_BYTES = 2
/** Identities held at once. The least recently used is dropped past this, whether or not it holds samples. */
const MAX_IDENTITIES = 500
/** Unmergeable keys remembered. Older keys are forgotten past this. */
const MAX_UNMERGEABLE_KEYS = 2000
/** Merged answers given while a due self-check has not finished, after which the store stops merging that query. */
const MAX_UNCHECKED_ANSWERS = 5

/** One series of an identity. Values are keyed by grid time in Unix milliseconds. */
interface StoredSeries {
  name: string
  labels: Record<string, string>
  values: Map<number, number | null>
}

/** Everything the store keeps for one resolved query: its samples, what they settle, and its self-check state. */
interface Identity {
  key: string
  /** Set on the first call that reaches the grid logic. An identity that is seen but holds nothing seeds on its next call. */
  seen: boolean
  /** Set by a refusal or a failed self-check. Such an identity passes every request through. */
  unmergeable: boolean
  /** Increases on every refusal. A call that planned before a refusal applies nothing when it resumes. */
  generation: number
  series: Map<string, StoredSeries>
  /** Series keys in the order of the latest response that covered the whole window. */
  order: string[]
  /** Grid ranges that a settled response covered, in Unix seconds. Replaced, never mutated, so a snapshot stays valid. */
  settled: GridRange[]
  /** Dispatch time, in Unix seconds, of the newest response applied to the samples. */
  appliedAt: number
  /** Windows asked for, in Unix seconds. */
  windows: { at: number; g0: number }[]
  /** Merged answers so far, counting answers that used a sample stored by an earlier call. */
  merged: number
  checking: boolean
  /** Merged answers given since a self-check was started and has not finished. */
  unchecked: number
  /** Set when a self-check fails, so that the next merged answer checks again. */
  dueCheck: boolean
  lastUsed: number
}

/**
 * True when a response cannot be applied: it was truncated, repeats a series,
 * repeats a timestamp within a series, or (for samples that are stored) has an
 * off-grid timestamp.
 */
function refuses(response: QueryResult, step: number, checkGrid: boolean): boolean {
  if (response.truncated || (response.truncation !== undefined && response.truncation !== null)) return true
  const keys = new Set<string>()
  for (const series of response.series ?? []) {
    const key = seriesKey(series)
    if (keys.has(key)) return true
    keys.add(key)
    const points = series.points
    let prevTs = -Infinity
    let times: Set<number> | undefined
    for (let i = 0; i < points.length; i++) {
      const ts = points[i].timestamp
      if (checkGrid && !onGrid(ts, step)) return true
      if (times) {
        if (times.has(ts)) return true
        times.add(ts)
      } else if (ts > prevTs) {
        prevTs = ts
      } else {
        if (ts === prevTs) return true
        times = new Set<number>()
        for (let j = 0; j < i; j++) times.add(points[j].timestamp)
        if (times.has(ts)) return true
        times.add(ts)
      }
    }
  }
  return false
}

function unique<T>(values: readonly T[]): T[] {
  return [...new Set(values)]
}

function cancelled(): DOMException {
  return new DOMException("The query was cancelled.", "AbortError")
}

function isSettled(ranges: readonly GridRange[], seconds: number): boolean {
  return ranges.some(range => seconds >= range.from && seconds <= range.to)
}

/** The grid times in [g0, g1] that a settled range covers, in milliseconds. */
function settledGridTimes(ranges: readonly GridRange[], window: GridWindow): number[] {
  const times: number[] = []
  for (const range of ranges) {
    const from = Math.max(range.from, window.g0)
    const to = Math.min(range.to, window.g1)
    for (let t = from; t <= to; t += window.step) times.push(t * 1000)
  }
  return times
}

/** Values of each series by key and grid time, for comparing two answers. */
function valuesByKey(series: readonly ResponseSeries[]): Map<string, Map<number, number | null>> {
  const byKey = new Map<string, Map<number, number | null>>()
  for (const entry of series) {
    byKey.set(seriesKey(entry), new Map(entry.points.map(point => [point.timestamp, point.value])))
  }
  return byKey
}

/** True when the check response disagrees with the merged answer at any grid time that was settled when the answer was built. */
function differs(answer: QueryResult, settled: readonly GridRange[], response: QueryResult, window: GridWindow): boolean {
  const expected = valuesByKey(answer.series ?? [])
  const actual = valuesByKey(response.series ?? [])
  const times = settledGridTimes(settled, window)
  for (const key of new Set([...expected.keys(), ...actual.keys()])) {
    for (const t of times) {
      if (!Object.is(expected.get(key)?.get(t), actual.get(key)?.get(t))) return true
    }
  }
  return false
}

function sortedSeries(series: readonly ResponseSeries[] | undefined): ResponseSeries[] {
  return (series ?? []).map(entry => {
    const pts = entry.points
    const points = new Array<ResponseSeries["points"][number]>(pts.length)
    let sorted = true
    let prevTs = -Infinity
    for (let i = 0; i < pts.length; i++) {
      const point = pts[i]
      if (point.timestamp < prevTs) sorted = false
      prevTs = point.timestamp
      points[i] = { ...point }
    }
    if (!sorted) points.sort((a, b) => a.timestamp - b.timestamp)
    return { ...entry, points }
  })
}

/**
 * Wraps the query scheduler as a fetcher that keeps the samples of a sliding
 * metrics window on an absolute grid. Each call asks the scheduler only for the
 * provisional tail and the off-grid head, and answers from what it has stored.
 */
export function createSeriesStore(scheduler: QueryFetcher, options: SeriesStoreOptions): SeriesStoreFetcher {
  const eligible = options.eligible
  const now = options.now ?? (() => Date.now() / 1000)
  const maxBytes = options.maxBytes ?? DEFAULT_MAX_BYTES
  const checkEvery = options.checkEvery ?? DEFAULT_CHECK_EVERY
  const identities = new Map<string, Identity>()
  // Kept apart from the identities, so that evicting an identity never clears its refusal.
  const unmergeableKeys = new Set<string>()
  // One controller for the store's whole life. Self-checks use it and it is never aborted.
  const checkController = new AbortController()
  let lruClock = 0
  let mismatchCount = 0
  let unmergeableCount = 0

  /** The identity that was used least recently among those `keep` accepts. */
  function leastRecent(keep: (identity: Identity) => boolean): Identity | undefined {
    let oldest: Identity | undefined
    for (const identity of identities.values()) {
      if (keep(identity) && (!oldest || identity.lastUsed < oldest.lastUsed)) oldest = identity
    }
    return oldest
  }

  function identityFor(key: string): Identity {
    let identity = identities.get(key)
    if (!identity) {
      identity = {
        key,
        seen: false,
        unmergeable: false,
        generation: 0,
        series: new Map(),
        order: [],
        settled: [],
        appliedAt: -Infinity,
        windows: [],
        merged: 0,
        checking: false,
        unchecked: 0,
        dueCheck: false,
        lastUsed: ++lruClock,
      }
      identities.set(key, identity)
      while (identities.size > MAX_IDENTITIES) {
        const victim = leastRecent(() => true)
        if (!victim) break
        identities.delete(victim.key)
      }
    }
    identity.lastUsed = ++lruClock
    return identity
  }

  /** Marks an identity unmergeable and drops its samples. The mark outlives the identity's eviction. */
  function refuse(identity: Identity) {
    if (!identity.unmergeable) {
      identity.unmergeable = true
      unmergeableCount++
    }
    identity.generation++
    unmergeableKeys.add(identity.key)
    if (unmergeableKeys.size > MAX_UNMERGEABLE_KEYS) {
      unmergeableKeys.delete(unmergeableKeys.values().next().value!)
    }
    identity.series = new Map()
    identity.settled = []
    identity.order = []
  }

  /** Records the window asked for now, forgets windows older than the memory, and drops samples older than the oldest one kept. */
  function noteWindow(identity: Identity, window: GridWindow) {
    const at = now()
    identity.windows = identity.windows.filter(entry => entry.at >= at - WINDOW_MEMORY_SECONDS)
    identity.windows.push({ at, g0: window.g0 })
    const floor = Math.min(...identity.windows.map(entry => entry.g0))
    const floorMs = floor * 1000
    for (const [key, entry] of identity.series) {
      for (const t of entry.values.keys()) {
        if (t < floorMs) entry.values.delete(t)
      }
      if (entry.values.size === 0) identity.series.delete(key)
    }
    const gridFloor = Math.ceil(floor / window.step) * window.step
    identity.settled = identity.settled
      .filter(range => range.to >= floor)
      .map(range => ({ from: Math.max(range.from, gridFloor), to: range.to }))
  }

  /**
   * Stored values inside [g0, g1]. When `settledOnly` is set, only those at
   * settled grid times count. Times inside `excluding` are not counted, so a
   * range this call fetches itself does not count as reuse.
   */
  function storedInWindow(
    identity: Identity,
    window: GridWindow,
    settledOnly: boolean,
    excluding: { start: number; end: number } | null = null,
  ): number {
    let count = 0
    for (const entry of identity.series.values()) {
      for (const t of entry.values.keys()) {
        if (t < window.g0 * 1000 || t > window.g1 * 1000) continue
        if (excluding && t >= excluding.start * 1000 && t <= excluding.end * 1000) continue
        if (settledOnly && !isSettled(identity.settled, t / 1000)) continue
        count++
      }
    }
    return count
  }

  /**
   * Applies a response for the range it asked for. A response dispatched before
   * the newest one applied only fills empty grid times, and adds no settled range.
   * Points outside the requested range are ignored.
   */
  function apply(
    identity: Identity,
    window: GridWindow,
    range: { start: number; end: number },
    response: QueryResult,
    dispatchedAt: number,
    checkGrid: boolean,
    settleAt: number = dispatchedAt,
  ): "applied" | "refused" {
    if (refuses(response, window.step, checkGrid)) {
      refuse(identity)
      return "refused"
    }
    const older = dispatchedAt < identity.appliedAt
    const series = response.series ?? []
    const fromMs = range.start * 1000
    const toMs = range.end * 1000
    if (!older) {
      for (const [key, entry] of identity.series) {
        for (const t of entry.values.keys()) {
          if (t >= fromMs && t <= toMs) entry.values.delete(t)
        }
        if (entry.values.size === 0) identity.series.delete(key)
      }
    }
    for (const incoming of series) {
      const key = seriesKey(incoming)
      let entry = identity.series.get(key)
      if (!entry) {
        entry = { name: incoming.name, labels: { ...(incoming.labels ?? {}) }, values: new Map() }
        identity.series.set(key, entry)
      }
      for (const point of incoming.points) {
        if (point.timestamp < fromMs || point.timestamp > toMs) continue
        if (older && entry.values.has(point.timestamp)) continue
        entry.values.set(point.timestamp, point.value)
      }
    }
    for (const [key, entry] of identity.series) {
      if (entry.values.size === 0) identity.series.delete(key)
    }

    const keys = series.map(seriesKey)
    const covers = range.start <= window.g0 && range.end >= window.g1
    identity.order = unique(covers && !older ? [...keys, ...identity.order] : [...identity.order, ...keys])
    if (!older) {
      identity.appliedAt = dispatchedAt
      const added = settledRange({ from: range.start, to: range.end }, window.step, settleAt)
      if (added) identity.settled = coveredRanges(identity.settled, added, window.step)
    }
    return "applied"
  }

  /**
   * The time, in Unix seconds, by which a response's samples are judged settled. It is the server's clock at dispatch when
   * the response carries the server's time, less the age of a cached answer; otherwise the browser's time at dispatch.
   */
  function settleClock(response: QueryResult, startedAt: number, dispatchedAt: number): number {
    if (typeof response.serverTime !== "number" || !Number.isFinite(response.serverTime)) return dispatchedAt
    const elapsed = (performance.now() - startedAt) / 1000
    return response.serverTime - elapsed - (response.diagnostics?.cache?.ageMs ?? 0) / 1000
  }

  /** The newest settled grid sample in the window, in milliseconds, or undefined when none is settled. */
  function settledUntil(identity: Identity, window: GridWindow): number | undefined {
    let newest: number | undefined
    for (const range of identity.settled) {
      if (range.to < window.g0 || range.from > window.g1) continue
      const candidate = Math.min(range.to, window.g1)
      newest = newest === undefined ? candidate : Math.max(newest, candidate)
    }
    return newest === undefined ? undefined : newest * 1000
  }

  function gridOf(identity: Identity, window: GridWindow): { step: number; settledUntil?: number } {
    const until = settledUntil(identity, window)
    return until === undefined ? { step: window.step } : { step: window.step, settledUntil: until }
  }

  /**
   * Builds the answer from stored samples in the window, plus the head sample at
   * `last`. Series keep the order of the latest whole-window response. The head
   * point is matched to `last` after rounding to whole milliseconds, and it is
   * reported at the timestamp the response gave.
   */
  function buildAnswer(
    identity: Identity,
    window: GridWindow,
    head: { response: QueryResult; last: number } | null,
  ): QueryResult {
    const lastMs = head ? Math.round(head.last * 1000) : 0
    const headByKey = new Map<string, { series: ResponseSeries; timestamp: number; value: number | null }>()
    if (head) {
      for (const series of head.response.series ?? []) {
        const point = series.points.find(entry => Math.round(entry.timestamp) === lastMs)
        if (point) headByKey.set(seriesKey(series), { series, timestamp: point.timestamp, value: point.value })
      }
    }
    const out: ResponseSeries[] = []
    const keys = unique([...identity.order, ...identity.series.keys()]).filter(key => identity.series.has(key))
    const g0Ms = window.g0 * 1000
    const g1Ms = window.g1 * 1000
    for (const key of keys) {
      const entry = identity.series.get(key)!
      const points: ResponseSeries["points"] = []
      let prevTs = -Infinity
      let sorted = true
      for (const [timestamp, value] of entry.values) {
        if (timestamp < g0Ms || timestamp > g1Ms) continue
        if (timestamp < prevTs) sorted = false
        prevTs = timestamp
        points.push({ timestamp, value })
      }
      if (!sorted) points.sort((a, b) => a.timestamp - b.timestamp)
      const headPoint = headByKey.get(key)
      if (headPoint) points.push({ timestamp: headPoint.timestamp, value: headPoint.value })
      if (points.length > 0) out.push({ name: entry.name, labels: { ...entry.labels }, points })
    }
    for (const [key, headPoint] of headByKey) {
      if (identity.series.has(key)) continue
      out.push({
        name: headPoint.series.name,
        labels: { ...(headPoint.series.labels ?? {}) },
        points: [{ timestamp: headPoint.timestamp, value: headPoint.value }],
      })
    }
    return { series: out, grid: gridOf(identity, window) }
  }

  function bytesOf(identity: Identity): number {
    let bytes = 0
    for (const [key, entry] of identity.series) {
      bytes += key.length * KEY_CHAR_BYTES + entry.values.size * SAMPLE_BYTES
    }
    return bytes
  }

  /** Drops least recently used identities that hold samples while the estimate is over the limit. */
  function enforceLimit() {
    let total = 0
    for (const identity of identities.values()) total += bytesOf(identity)
    while (total > maxBytes) {
      const victim = leastRecent(identity => bytesOf(identity) > 0)
      if (!victim) break
      total -= bytesOf(victim)
      identities.delete(victim.key)
    }
  }

  /** Starts a self-check for an answer. It never delays or changes the answer. */
  function startCheck(identity: Identity, request: QueryRequest, window: GridWindow, answer: QueryResult) {
    identity.checking = true
    identity.unchecked = 0
    identity.dueCheck = false
    const dispatchedAt = now()
    const startedAt = performance.now()
    const generation = identity.generation
    const range = { start: window.g0, end: window.g1 }
    const settledAtAnswer = identity.settled
    const check = new Promise<QueryResult>(resolve => {
      resolve(scheduler({ ...request, start: range.start, end: range.end }, checkController.signal, { priority: "background" }))
    })
    check.then(
      response => {
        identity.checking = false
        identity.unchecked = 0
        // A response that returns after the identity was refused or dropped changes nothing.
        if (identities.get(identity.key) !== identity || identity.unmergeable || identity.generation !== generation) return
        if (refuses(response, window.step, true)) {
          refuse(identity)
          return
        }
        if (differs(answer, settledAtAnswer, response, window)) {
          mismatchCount++
          refuse(identity)
          return
        }
        apply(identity, window, range, response, dispatchedAt, true, settleClock(response, startedAt, dispatchedAt))
        enforceLimit()
      },
      () => {
        identity.checking = false
        identity.unchecked = 0
        identity.dueCheck = true
      },
    )
  }

  /** Counts a merged answer and starts a self-check when one is due. */
  function finishMerged(
    identity: Identity,
    request: QueryRequest,
    window: GridWindow,
    answer: QueryResult,
    usedEarlier: boolean,
  ): QueryResult {
    if (usedEarlier) {
      identity.merged++
      // An answer given while an earlier check has not finished is unchecked.
      if (identity.checking) identity.unchecked++
      const due = identity.dueCheck || identity.merged === 1 || (identity.merged - 1) % checkEvery === 0
      if (due && !identity.checking) startCheck(identity, request, window, answer)
    }
    enforceLimit()
    return answer
  }

  /** Answers a first-sight request that is already on the grid: one scheduler call, stored in full. */
  async function seedOnGrid(
    identity: Identity,
    request: QueryRequest,
    signal: AbortSignal,
    callOptions: QueryCallOptions | undefined,
    window: GridWindow,
  ): Promise<QueryResult> {
    const dispatchedAt = now()
    const startedAt = performance.now()
    const generation = identity.generation
    const response = await scheduler(request, signal, callOptions)
    // A refusal by a concurrent call leaves the identity empty, so this response is returned as it is and stored nowhere.
    if (identity.unmergeable || identity.generation !== generation) return response
    if (apply(identity, window, { start: window.g0, end: window.g1 }, response, dispatchedAt, true, settleClock(response, startedAt, dispatchedAt)) === "refused") {
      return response
    }
    enforceLimit()
    return { ...response, series: sortedSeries(response.series), grid: gridOf(identity, window) }
  }

  /** Fetches the missing tail and the head, applies them, and answers from the store. */
  async function mergeWindow(
    key: string,
    identity: Identity,
    request: QueryRequest,
    signal: AbortSignal,
    callOptions: QueryCallOptions | undefined,
    window: GridWindow,
    passThrough: () => Promise<QueryResult>,
  ): Promise<QueryResult> {
    const missing = missingRange(window, identity.settled)
    const headRange = headRequest(window)
    const tailRange = missing ? tailRequest(missing, window.step) : null
    const reusedPoints = storedInWindow(identity, window, true)
    // A merged answer uses a settled sample that this call did not fetch itself.
    const usedEarlier = storedInWindow(identity, window, true, tailRange) > 0
    if (!tailRange && !headRange) {
      const answer = buildAnswer(identity, window, null)
      scheduler.record?.(request, answer, reusedPoints)
      return finishMerged(identity, request, window, answer, usedEarlier)
    }

    const generation = identity.generation
    // Each outcome is settled as soon as its sub-request is sent, so a rejection is handled at once.
    const send = (range: { start: number; end: number }) => {
      const dispatchedAt = now()
      const startedAt = performance.now()
      const outcome = new Promise<QueryResult>(resolve => {
        resolve(scheduler(
          { ...request, start: range.start, end: range.end },
          signal,
          { priority: callOptions?.priority, receipt: { reuse: "tail", reusedPoints } },
        ))
      }).then(
        (value): Outcome => ({ ok: true, value }),
        (reason: unknown): Outcome => ({ ok: false, reason }),
      )
      return { range, dispatchedAt, startedAt, outcome }
    }
    // The tail is sent first, then the head, and both are awaited.
    const tailSend = tailRange ? send(tailRange) : null
    const headSend = headRange ? send(headRange) : null
    const tail = tailSend ? await tailSend.outcome : null
    const head = headSend ? await headSend.outcome : null

    // A refusal by a concurrent call during the awaits means nothing here may be applied.
    if (identity.unmergeable || identity.generation !== generation) return passThrough()

    let refused = false
    let failure: { reason: unknown } | null = null
    let headFailed = false
    if (tailSend && tail) {
      if (tail.ok) refused = apply(identity, window, tailSend.range, tail.value, tailSend.dispatchedAt, true, settleClock(tail.value, tailSend.startedAt, tailSend.dispatchedAt)) === "refused"
      else failure = { reason: tail.reason }
    }
    let headResponse: QueryResult | null = null
    if (headRange && head) {
      if (head.ok) {
        if (refuses(head.value, window.step, false)) {
          refuse(identity)
          refused = true
        } else {
          headResponse = head.value
        }
      } else if (!failure) {
        const aborted = signal.aborted || (head.reason instanceof DOMException && head.reason.name === "AbortError")
        if (aborted) failure = { reason: head.reason }
        else headFailed = true
      }
    }
    if (refused) return passThrough()
    if (failure) throw failure.reason
    if (signal.aborted) throw cancelled()
    // A tail that succeeded is kept. A head that failed costs one full request, answered as it comes.
    if (headFailed) return passThrough()

    const answer = buildAnswer(identity, window, headResponse && headRange ? { response: headResponse, last: window.last } : null)
    return finishMerged(identity, request, window, answer, usedEarlier)
  }

  const fetchSeries = async (request: QueryRequest, signal: AbortSignal, callOptions?: QueryCallOptions): Promise<QueryResult> => {
    if (signal.aborted) throw cancelled()
    const passThrough = () => scheduler(request, signal, callOptions)
    if (request.kind !== "metrics" || request.traceId || !eligible(request)) return passThrough()
    const window = gridWindow(request)
    if (!window) return passThrough()

    const key = JSON.stringify([request.providerId, request.query, request.step])
    if (unmergeableKeys.has(key) || identities.get(key)?.unmergeable === true) return passThrough()
    const identity = identityFor(key)
    // A self-check that is due and has not finished leaves merged answers unchecked; past a few the store stops merging.
    if (identity.checking && identity.unchecked >= MAX_UNCHECKED_ANSWERS) return passThrough()
    noteWindow(identity, window)
    const hadStored = storedInWindow(identity, window, false) > 0

    if (!identity.seen && !hadStored) {
      if (request.start === window.g0 && request.end === window.g1) {
        identity.seen = true
        return seedOnGrid(identity, request, signal, callOptions, window)
      }
      if (callOptions?.priority !== "background") {
        // Seen once its answer returns, so a concurrent first call also passes through, and the scheduler shares the request.
        return passThrough().then(response => {
          identity.seen = true
          return response
        })
      }
    }
    identity.seen = true
    return mergeWindow(key, identity, request, signal, callOptions, window, passThrough)
  }

  const stats = (): SeriesStoreStats => {
    let samples = 0
    let bytes = 0
    for (const identity of identities.values()) {
      for (const entry of identity.series.values()) samples += entry.values.size
      bytes += bytesOf(identity)
    }
    return { identities: identities.size, samples, bytes, mismatches: mismatchCount, unmergeable: unmergeableCount }
  }

  return Object.assign(fetchSeries, { diagnostics: scheduler.diagnostics, stats, cacheStats: stats })
}

/** True when the request's provider publishes minStepSeconds and the step is at least that. */
export function providerEligibility(providers: () => readonly Provider[]): (request: QueryRequest) => boolean {
  return request => {
    const provider = providers().find(entry => entry.id === request.providerId)
    return provider?.minStepSeconds !== undefined && request.step >= provider.minStepSeconds
  }
}
