"use client"

import { Code } from "@connectrpc/connect"
import * as browserSession from "./browser-session"
import type { SessionSnapshot } from "./browser-session"

export type StreamStatus =
  | "idle"
  | "connecting"
  | "live"
  | "reconnecting"
  | "paused"
  | "failed"
  | "unsupported"

export type StreamOpenReason =
  | "initial"
  | "reconnect"
  | "token-rotated"
  | "online"
  | "visible"

export interface ResilientStreamSession {
  getSnapshot: () => SessionSnapshot
  subscribe: (listener: () => void) => () => void
  recoverUnauthorized: (rejectedBearer: string | null) => Promise<string | null>
}

export interface ResilientStreamOptions<T> {
  open: (ctx: { signal: AbortSignal; reason: StreamOpenReason }) => AsyncIterable<T>
  onMessage: (message: T) => void
  isHeartbeat?: (message: T) => boolean
  onStatusChange?: (status: StreamStatus, detail?: { attempt: number; error?: string | null }) => void
  onIdentityReset?: () => void
  onAuthLost?: (message: string) => void
  onComplete?: () => void
  /** If no frame (data or heartbeat) arrives within this window, abort and reconnect. 0 disables. */
  heartbeatTimeoutMs?: number
  baseDelayMs?: number
  maxDelayMs?: number
  /** Whether a clean EOF should reconnect (true for infinite watches, false for pod logs / pipelines). */
  reconnectOnEOF?: boolean
  /** Pause stream while document is hidden and resume immediately when visible. */
  pauseWhenHidden?: boolean
  /** Injectable session bindings (defaults to browser-session). */
  session?: ResilientStreamSession
  /** Injectable RNG for deterministic backoff tests. */
  random?: () => number
}

export interface ResilientStreamHandle {
  start: () => void
  stop: () => void
  reconnectNow: () => void
  getStatus: () => StreamStatus
}

const DEFAULT_BASE_DELAY_MS = 1_000
const DEFAULT_MAX_DELAY_MS = 30_000
const DEFAULT_HEARTBEAT_TIMEOUT_MS = 55_000
const OPEN_FAILURE_WINDOW_MS = 2_000

const defaultSession: ResilientStreamSession = {
  getSnapshot: () => browserSession.getSessionSnapshot(),
  subscribe: (listener) =>
    typeof browserSession.subscribeSession === "function"
      ? browserSession.subscribeSession(listener)
      : () => {},
  recoverUnauthorized: (rejectedBearer) => browserSession.recoverUnauthorized(rejectedBearer),
}

function connectErrorCode(err: unknown): number | undefined {
  if (err && typeof err === "object" && "code" in err && typeof (err as { code: unknown }).code === "number") {
    return (err as { code: number }).code
  }
  return undefined
}

function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : String(err)
}

/**
 * Full-jitter exponential backoff: random(minFloor, min(maxMs, baseMs * 2^attempt)).
 * Prevents thundering herds when an API server restarts or rolls out.
 */
export function computeBackoffDelayMs(
  attempt: number,
  baseMs = DEFAULT_BASE_DELAY_MS,
  maxMs = DEFAULT_MAX_DELAY_MS,
  random: () => number = Math.random,
): number {
  const ceiling = Math.min(maxMs, baseMs * Math.pow(2, Math.min(attempt, 10)))
  const floor = Math.min(250, ceiling)
  const jitter = Math.max(0, Math.min(1, random()))
  return Math.round(floor + jitter * (ceiling - floor))
}

/**
 * Reusable resilient ConnectRPC server-stream controller.
 * Handles full-jitter exponential backoff, keepalive heartbeat watchdogs,
 * seamless proactive Bearer token rotation, single-flight Unauthenticated
 * recovery, immediate identity-change/logout teardown, and online/offline pause.
 */
export function createResilientStream<T>(options: ResilientStreamOptions<T>): ResilientStreamHandle {
  const session = options.session ?? defaultSession
  const baseDelayMs = options.baseDelayMs ?? DEFAULT_BASE_DELAY_MS
  const maxDelayMs = options.maxDelayMs ?? DEFAULT_MAX_DELAY_MS
  const heartbeatTimeoutMs = options.heartbeatTimeoutMs ?? DEFAULT_HEARTBEAT_TIMEOUT_MS
  const reconnectOnEOF = options.reconnectOnEOF ?? false
  const pauseWhenHidden = options.pauseWhenHidden ?? false
  const random = options.random ?? Math.random

  let started = false
  let status: StreamStatus = "idle"
  let attempt = 0
  let sawAnyFrame = false
  let authRetried = false
  let generation = 0
  let activeController: AbortController | null = null
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let watchdogTimer: ReturnType<typeof setTimeout> | null = null
  let openToken: string | null = null
  let openIdentityKey: string | null = null
  let openIdentityEpoch = 0
  let unsubSession: (() => void) | null = null
  let listenersAttached = false

  const emitStatus = (next: StreamStatus, error?: string | null) => {
    status = next
    options.onStatusChange?.(next, { attempt, error: error ?? null })
  }

  const clearTimers = () => {
    if (reconnectTimer !== null) {
      clearTimeout(reconnectTimer)
      reconnectTimer = null
    }
    if (watchdogTimer !== null) {
      clearTimeout(watchdogTimer)
      watchdogTimer = null
    }
  }

  const abortActive = (reason?: string) => {
    if (activeController) {
      const ctrl = activeController
      activeController = null
      ctrl.abort(reason)
    }
  }

  const armWatchdog = (gen: number) => {
    if (watchdogTimer !== null) {
      clearTimeout(watchdogTimer)
      watchdogTimer = null
    }
    if (heartbeatTimeoutMs <= 0) return
    watchdogTimer = setTimeout(() => {
      watchdogTimer = null
      if (!started || gen !== generation) return
      abortActive("heartbeat-timeout")
    }, heartbeatTimeoutMs)
  }

  const isOffline = () => typeof navigator !== "undefined" && navigator.onLine === false
  const isHidden = () => pauseWhenHidden && typeof document !== "undefined" && document.visibilityState === "hidden"

  const scheduleReconnect = (gen: number, error?: string | null) => {
    if (!started || gen !== generation) return
    if (isOffline() || isHidden()) {
      emitStatus("paused", error)
      return
    }
    const delay = computeBackoffDelayMs(attempt, baseDelayMs, maxDelayMs, random)
    attempt += 1
    emitStatus("reconnecting", error)
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null
      if (!started || gen !== generation) return
      void openStream("reconnect")
    }, delay)
  }

  const openStream = async (reason: StreamOpenReason) => {
    if (!started) return
    clearTimers()
    abortActive("superseded")

    if (isOffline() || isHidden()) {
      emitStatus("paused")
      return
    }

    const snap = session.getSnapshot()
    if (snap.logoutPending) {
      emitStatus("paused")
      return
    }

    const gen = ++generation
    const controller = new AbortController()
    activeController = controller
    openToken = snap.idToken
    openIdentityKey = snap.identityKey
    openIdentityEpoch = snap.identityEpoch
    const openedAt = Date.now()

    if (reason === "initial") {
      emitStatus("connecting")
    } else if (reason !== "token-rotated") {
      emitStatus("reconnecting")
    }

    armWatchdog(gen)

    let reader: AsyncIterator<T> | null = null
    try {
      const iterable = options.open({ signal: controller.signal, reason })
      reader = iterable[Symbol.asyncIterator]()
      while (started && gen === generation) {
        const { value, done } = await reader.next()
        if (done) break
        if (!started || gen !== generation || controller.signal.aborted) break

        armWatchdog(gen)
        sawAnyFrame = true
        authRetried = false
        attempt = 0

        if (status !== "live") {
          emitStatus("live")
        }
        if (!options.isHeartbeat?.(value)) {
          options.onMessage(value)
        }
      }

      if (!started || gen !== generation) return
      clearTimers()
      if (activeController === controller) activeController = null

      if (reconnectOnEOF) {
        scheduleReconnect(gen)
      } else {
        emitStatus("idle")
        options.onComplete?.()
      }
    } catch (err) {
      if (!started || gen !== generation) return
      clearTimers()
      if (activeController === controller) activeController = null

      // Heartbeat timeout deliberately aborted the stale socket: reconnect immediately.
      if (controller.signal.aborted && controller.signal.reason === "heartbeat-timeout") {
        scheduleReconnect(gen, "Stream heartbeat timed out; reconnecting")
        return
      }
      if (controller.signal.aborted) return

      const code = connectErrorCode(err)
      const msg = errorMessage(err)

      if (code === Code.Unimplemented) {
        emitStatus("unsupported", msg)
        return
      }
      if (code === Code.PermissionDenied) {
        emitStatus("failed", msg)
        return
      }
      if (code === Code.ResourceExhausted) {
        // Stream slot limits can be transiently full while an old tab or reload
        // finishes closing; back off and retry instead of stranding the view.
        scheduleReconnect(gen, msg)
        return
      }
      const failedNearOpen = Date.now() - openedAt < OPEN_FAILURE_WINDOW_MS
      if (code === Code.NotFound && failedNearOpen) {
        emitStatus("failed", msg)
        return
      }
      if (code === Code.InvalidArgument && !sawAnyFrame) {
        emitStatus("failed", msg)
        return
      }

      if (code === Code.Unauthenticated && (!authRetried || !failedNearOpen)) {
        authRetried = true
        emitStatus("reconnecting", msg)
        try {
          const renewed = await session.recoverUnauthorized(openToken)
          if (!started || gen !== generation) return
          if (renewed === null) {
            emitStatus("failed", "Your session expired. Sign in again to continue streaming.")
            options.onAuthLost?.(msg)
            return
          }
          void openStream("token-rotated")
        } catch {
          if (!started || gen !== generation) return
          scheduleReconnect(gen, msg)
        }
        return
      }

      scheduleReconnect(gen, msg)
    } finally {
      // Explicitly close the async iterator / underlying ReadableStream reader
      // on abort, tab hide, reconnect, or unmount so browser streams never leak.
      if (reader && typeof reader.return === "function") {
        void Promise.resolve(reader.return()).catch(() => {})
      }
      reader = null
    }
  }

  const handleSessionChange = () => {
    if (!started) return
    const next = session.getSnapshot()

    // Identity changed or logout started: immediately tear down and wipe state.
    if (
      next.logoutPending ||
      next.identityKey !== openIdentityKey ||
      next.identityEpoch !== openIdentityEpoch
    ) {
      generation++
      clearTimers()
      abortActive("identity-changed")
      openToken = next.idToken
      openIdentityKey = next.identityKey
      openIdentityEpoch = next.identityEpoch
      sawAnyFrame = false
      attempt = 0
      authRetried = false
      options.onIdentityReset?.()
      if (next.logoutPending || next.status === "loading" || next.status === "unavailable") {
        emitStatus("paused")
      } else {
        void openStream("initial")
      }
      return
    }

    // Same identity, freshly rotated Bearer token: seamlessly roll over active
    // stream so server re-auth never kicks the connection with Unauthenticated.
    if (next.idToken && next.idToken !== openToken && (status === "live" || status === "connecting")) {
      authRetried = false
      void openStream("token-rotated")
    }
  }

  const handleOnline = () => {
    if (!started) return
    if (status === "paused" || status === "reconnecting") {
      attempt = 0
      void openStream("online")
    }
  }

  const handleOffline = () => {
    if (!started) return
    generation++
    clearTimers()
    abortActive("offline")
    emitStatus("paused")
  }

  const handleVisibility = () => {
    if (!started || !pauseWhenHidden) return
    if (document.visibilityState === "hidden") {
      generation++
      clearTimers()
      abortActive("hidden")
      emitStatus("paused")
    } else if (status === "paused" && !isOffline()) {
      attempt = 0
      void openStream("visible")
    }
  }

  const handlePageHide = () => {
    if (!started) return
    generation++
    clearTimers()
    abortActive("pagehide")
  }

  const attachListeners = () => {
    if (listenersAttached) return
    listenersAttached = true
    unsubSession = session.subscribe(handleSessionChange)
    if (typeof window !== "undefined") {
      window.addEventListener("online", handleOnline)
      window.addEventListener("offline", handleOffline)
      window.addEventListener("pagehide", handlePageHide)
    }
    if (typeof document !== "undefined") {
      document.addEventListener("visibilitychange", handleVisibility)
    }
  }

  const detachListeners = () => {
    if (!listenersAttached) return
    listenersAttached = false
    unsubSession?.()
    unsubSession = null
    if (typeof window !== "undefined") {
      window.removeEventListener("online", handleOnline)
      window.removeEventListener("offline", handleOffline)
      window.removeEventListener("pagehide", handlePageHide)
    }
    if (typeof document !== "undefined") {
      document.removeEventListener("visibilitychange", handleVisibility)
    }
  }

  return {
    start() {
      if (started) return
      started = true
      attempt = 0
      sawAnyFrame = false
      authRetried = false
      attachListeners()
      void openStream("initial")
    },
    stop() {
      if (!started) return
      started = false
      generation++
      clearTimers()
      abortActive("stopped")
      detachListeners()
      emitStatus("idle")
    },
    reconnectNow() {
      if (!started) return
      attempt = 0
      void openStream("reconnect")
    },
    getStatus() {
      return status
    },
  }
}
