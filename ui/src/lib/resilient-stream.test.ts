import { Code, ConnectError } from "@connectrpc/connect"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import type { SessionSnapshot } from "./browser-session"
import {
  computeBackoffDelayMs,
  createResilientStream,
  type ResilientStreamSession,
  type StreamStatus,
} from "./resilient-stream"

function makeSession(initial: Partial<SessionSnapshot> = {}) {
  let snap: SessionSnapshot = {
    status: "authenticated",
    idToken: "tok-1",
    user: { sub: "alice", email: "alice@example.com", name: "Alice" },
    identityKey: "alice",
    identityEpoch: 1,
    revision: 1,
    error: null,
    logoutPending: false,
    ...initial,
  }
  const listeners = new Set<() => void>()
  const recoverUnauthorized = vi.fn(async () => "tok-refreshed")
  const session: ResilientStreamSession = {
    getSnapshot: () => snap,
    subscribe: (fn) => {
      listeners.add(fn)
      return () => {
        listeners.delete(fn)
      }
    },
    recoverUnauthorized,
  }
  const update = (patch: Partial<SessionSnapshot>) => {
    snap = { ...snap, ...patch, revision: snap.revision + 1 }
    listeners.forEach((l) => l())
  }
  return { session, update, recoverUnauthorized }
}

interface ControlledStream<T> {
  iterable: AsyncIterable<T>
  push: (item: T) => void
  fail: (err: unknown) => void
  end: () => void
}

function controlledStream<T>(signal: AbortSignal): ControlledStream<T> {
  const queue: T[] = []
  let resolver: ((res: IteratorResult<T>) => void) | null = null
  let rejecter: ((err: unknown) => void) | null = null
  let done = false
  let failure: unknown = null

  signal.addEventListener("abort", () => {
    if (rejecter) {
      const r = rejecter
      rejecter = null
      resolver = null
      r(new DOMException("Aborted", "AbortError"))
    }
  })

  return {
    iterable: {
      [Symbol.asyncIterator]() {
        return {
          next() {
            if (queue.length > 0) {
              return Promise.resolve({ value: queue.shift()!, done: false })
            }
            if (failure !== null) {
              const err = failure
              failure = null
              return Promise.reject(err)
            }
            if (done || signal.aborted) {
              return Promise.resolve({ value: undefined as unknown as T, done: true })
            }
            return new Promise<IteratorResult<T>>((resolve, reject) => {
              resolver = resolve
              rejecter = reject
            })
          },
          return() {
            done = true
            return Promise.resolve({ value: undefined as unknown as T, done: true })
          },
        }
      },
    },
    push(item: T) {
      if (resolver) {
        const r = resolver
        resolver = null
        rejecter = null
        r({ value: item, done: false })
      } else {
        queue.push(item)
      }
    },
    fail(err: unknown) {
      if (rejecter) {
        const r = rejecter
        rejecter = null
        resolver = null
        r(err)
      } else {
        failure = err
      }
    },
    end() {
      done = true
      if (resolver) {
        const r = resolver
        resolver = null
        rejecter = null
        r({ value: undefined as unknown as T, done: true })
      }
    },
  }
}

describe("ResilientStream", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    Object.defineProperty(navigator, "onLine", { configurable: true, value: true })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it("computes bounded full-jitter exponential backoff", () => {
    expect(computeBackoffDelayMs(0, 1000, 30000, () => 0)).toBe(250)
    expect(computeBackoffDelayMs(0, 1000, 30000, () => 1)).toBe(1000)
    expect(computeBackoffDelayMs(3, 1000, 30000, () => 1)).toBe(8000)
    expect(computeBackoffDelayMs(12, 1000, 30000, () => 1)).toBe(30000)
  })

  it("seamlessly rolls over on proactive token rotation without error", async () => {
    const { session, update } = makeSession()
    const openedReasons: string[] = []
    const streams: ControlledStream<{ seq: number; hb?: boolean }>[] = []
    const received: number[] = []
    const statuses: StreamStatus[] = []

    const handle = createResilientStream<{ seq: number; hb?: boolean }>({
      session,
      heartbeatTimeoutMs: 0,
      isHeartbeat: (m) => Boolean(m.hb),
      open: ({ signal, reason }) => {
        openedReasons.push(reason)
        const s = controlledStream<{ seq: number; hb?: boolean }>(signal)
        streams.push(s)
        return s.iterable
      },
      onMessage: (m) => received.push(m.seq),
      onStatusChange: (s) => statuses.push(s),
    })

    handle.start()
    streams[0].push({ seq: 0, hb: true })
    streams[0].push({ seq: 1 })
    await vi.advanceTimersByTimeAsync(0)
    expect(handle.getStatus()).toBe("live")
    expect(received).toEqual([1])

    // Token rotates for the same identity: stream rolls over cleanly.
    update({ idToken: "tok-2" })
    await vi.advanceTimersByTimeAsync(0)
    expect(openedReasons).toEqual(["initial", "token-rotated"])
    expect(statuses).not.toContain("reconnecting")
    expect(statuses).not.toContain("failed")

    streams[1].push({ seq: 2 })
    await vi.advanceTimersByTimeAsync(0)
    expect(received).toEqual([1, 2])
    handle.stop()
  })

  it("immediately tears down and fires onIdentityReset on logout or account switch", async () => {
    const { session, update } = makeSession()
    const streams: ControlledStream<{ seq: number }>[] = []
    const onIdentityReset = vi.fn()

    const handle = createResilientStream<{ seq: number }>({
      session,
      heartbeatTimeoutMs: 0,
      open: ({ signal }) => {
        const s = controlledStream<{ seq: number }>(signal)
        streams.push(s)
        return s.iterable
      },
      onMessage: () => {},
      onIdentityReset,
    })

    handle.start()
    streams[0].push({ seq: 1 })
    await vi.advanceTimersByTimeAsync(0)
    expect(handle.getStatus()).toBe("live")

    update({ logoutPending: true, identityKey: null, identityEpoch: 2, idToken: null, status: "anonymous" })
    await vi.advanceTimersByTimeAsync(0)
    expect(onIdentityReset).toHaveBeenCalledTimes(1)
    expect(handle.getStatus()).toBe("paused")
    handle.stop()
  })

  it("recovers from Unauthenticated via single-flight refresh and reconnects", async () => {
    const { session, recoverUnauthorized } = makeSession()
    const streams: ControlledStream<{ seq: number }>[] = []
    const received: number[] = []

    const handle = createResilientStream<{ seq: number }>({
      session,
      heartbeatTimeoutMs: 0,
      open: ({ signal }) => {
        const s = controlledStream<{ seq: number }>(signal)
        streams.push(s)
        return s.iterable
      },
      onMessage: (m) => received.push(m.seq),
    })

    handle.start()
    streams[0].fail(new ConnectError("expired", Code.Unauthenticated))
    await vi.advanceTimersByTimeAsync(0)

    expect(recoverUnauthorized).toHaveBeenCalledWith("tok-1")
    expect(streams).toHaveLength(2)

    streams[1].push({ seq: 42 })
    await vi.advanceTimersByTimeAsync(0)
    expect(received).toEqual([42])
    expect(handle.getStatus()).toBe("live")
    handle.stop()
  })

  it("aborts zombie connections when heartbeat watchdog expires and reconnects", async () => {
    const { session } = makeSession()
    const streams: ControlledStream<{ seq: number; hb?: boolean }>[] = []

    const handle = createResilientStream<{ seq: number; hb?: boolean }>({
      session,
      heartbeatTimeoutMs: 5_000,
      baseDelayMs: 500,
      random: () => 1,
      isHeartbeat: (m) => Boolean(m.hb),
      open: ({ signal }) => {
        const s = controlledStream<{ seq: number; hb?: boolean }>(signal)
        streams.push(s)
        return s.iterable
      },
      onMessage: () => {},
    })

    handle.start()
    streams[0].push({ seq: 0, hb: true })
    await vi.advanceTimersByTimeAsync(0)
    expect(handle.getStatus()).toBe("live")

    // Heartbeat at 4s keeps connection alive.
    await vi.advanceTimersByTimeAsync(4_000)
    streams[0].push({ seq: 0, hb: true })
    await vi.advanceTimersByTimeAsync(0)
    expect(streams).toHaveLength(1)

    // 5s of total silence triggers watchdog abort + backoff reconnect (500ms).
    await vi.advanceTimersByTimeAsync(5_000)
    expect(handle.getStatus()).toBe("reconnecting")
    await vi.advanceTimersByTimeAsync(500)
    expect(streams).toHaveLength(2)
    handle.stop()
  })

  it("halts without spinning on Unimplemented or PermissionDenied", async () => {
    const { session } = makeSession()
    const streams: ControlledStream<{ seq: number }>[] = []

    const handle = createResilientStream<{ seq: number }>({
      session,
      heartbeatTimeoutMs: 0,
      open: ({ signal }) => {
        const s = controlledStream<{ seq: number }>(signal)
        streams.push(s)
        return s.iterable
      },
      onMessage: () => {},
    })

    handle.start()
    streams[0].fail(new ConnectError("not implemented", Code.Unimplemented))
    await vi.advanceTimersByTimeAsync(10_000)
    expect(handle.getStatus()).toBe("unsupported")
    expect(streams).toHaveLength(1)
    handle.stop()
  })

  it("pauses on offline and reconnects immediately on online", async () => {
    const { session } = makeSession()
    const streams: ControlledStream<{ seq: number }>[] = []

    const handle = createResilientStream<{ seq: number }>({
      session,
      heartbeatTimeoutMs: 0,
      open: ({ signal }) => {
        const s = controlledStream<{ seq: number }>(signal)
        streams.push(s)
        return s.iterable
      },
      onMessage: () => {},
    })

    handle.start()
    streams[0].push({ seq: 1 })
    await vi.advanceTimersByTimeAsync(0)
    expect(handle.getStatus()).toBe("live")

    Object.defineProperty(navigator, "onLine", { configurable: true, value: false })
    window.dispatchEvent(new Event("offline"))
    expect(handle.getStatus()).toBe("paused")

    Object.defineProperty(navigator, "onLine", { configurable: true, value: true })
    window.dispatchEvent(new Event("online"))
    await vi.advanceTimersByTimeAsync(0)
    expect(streams).toHaveLength(2)
    handle.stop()
  })

  it("backs off and retries transient ResourceExhausted stream slot pressure", async () => {
    const { session } = makeSession()
    const streams: ControlledStream<{ seq: number }>[] = []

    const handle = createResilientStream<{ seq: number }>({
      session,
      heartbeatTimeoutMs: 0,
      baseDelayMs: 500,
      random: () => 1,
      open: ({ signal }) => {
        const s = controlledStream<{ seq: number }>(signal)
        streams.push(s)
        return s.iterable
      },
      onMessage: () => {},
    })

    handle.start()
    streams[0].fail(new ConnectError("too many live streams", Code.ResourceExhausted))
    await vi.advanceTimersByTimeAsync(0)
    expect(handle.getStatus()).toBe("reconnecting")

    await vi.advanceTimersByTimeAsync(500)
    expect(streams).toHaveLength(2)
    streams[1].push({ seq: 9 })
    await vi.advanceTimersByTimeAsync(0)
    expect(handle.getStatus()).toBe("live")
    handle.stop()
  })

  it("immediately aborts the active stream on pagehide to release server slots", async () => {
    const { session } = makeSession()
    let aborted = false

    const handle = createResilientStream<{ seq: number }>({
      session,
      heartbeatTimeoutMs: 0,
      open: ({ signal }) => {
        signal.addEventListener("abort", () => {
          aborted = true
        })
        return controlledStream<{ seq: number }>(signal).iterable
      },
      onMessage: () => {},
    })

    handle.start()
    window.dispatchEvent(new Event("pagehide"))
    expect(aborted).toBe(true)
    handle.stop()
  })

  it("explicitly calls reader.return() on stop() to release underlying iterators and streams", async () => {
    const { session } = makeSession()
    const returnSpy = vi.fn(async () => ({ value: undefined as unknown as { seq: number }, done: true as const }))
    let pushNext: ((val: { seq: number }) => void) | null = null

    const handle = createResilientStream<{ seq: number }>({
      session,
      heartbeatTimeoutMs: 0,
      open: ({ signal }) => ({
        [Symbol.asyncIterator]() {
          return {
            next() {
              if (signal.aborted) {
                return Promise.reject(new DOMException("Aborted", "AbortError"))
              }
              return new Promise((resolve, reject) => {
                pushNext = (val) => resolve({ value: val, done: false })
                signal.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")), {
                  once: true,
                })
              })
            },
            return: returnSpy,
          }
        },
      }),
      onMessage: () => {},
    })

    handle.start()
    pushNext?.({ seq: 1 })
    await vi.advanceTimersByTimeAsync(0)
    expect(handle.getStatus()).toBe("live")

    handle.stop()
    await vi.advanceTimersByTimeAsync(0)
    expect(returnSpy).toHaveBeenCalledTimes(1)
  })
})
