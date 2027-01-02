"use client"

import { createPromiseClient } from "@connectrpc/connect"
import { useQueryClient } from "@tanstack/react-query"
import { usePathname } from "next/navigation"
import { useEffect, useRef } from "react"

import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import type { FleetEvent } from "@/gen/paprika/v1/api_pb"
import { useConnection } from "@/lib/connection-context"
import { createResilientStream, type StreamStatus } from "@/lib/resilient-stream"
import { createTransport } from "@/lib/transport"

const INVALIDATION_DEBOUNCE_MS = 250
const FLEET_HEARTBEAT_SECONDS = 20
const FLEET_WATCHDOG_MS = 55_000
const FLEET_STREAM_LOCK_NAME = "paprika-fleet-stream-leader"
const FLEET_STREAM_CHANNEL_NAME = "paprika-fleet-stream-v1"

type FleetBroadcastMessage =
  | { type: "hello" }
  | { type: "status"; status: StreamStatus }
  | { type: "event"; payload: string; seq: string; resourceType?: string; namespace?: string; name?: string }
  | { type: "resync" }
  | { type: "identity-reset" }

const APPLICATION_DYNAMIC_SUBKEYS = new Set([
  "application",
  "fleet",
  "releases",
  "tree",
  "lifecycle",
  "resource",
])

export interface ApplicationTarget {
  namespace: string
  name: string
}

export interface StreamInvalidationPlan {
  applications: ApplicationTarget[]
  invalidateRollouts: boolean
  invalidateClusters: boolean
}

const ROLLOUT_RESOURCE_TYPES = new Set(["rollout", "analysisrun", "release"])
const CLUSTER_RESOURCE_TYPES = new Set(["cluster"])

/** Deduplicate valid (namespace, name) application targets from a batch of stream events. */
export function collectApplicationTargets(
  events: Iterable<{ namespace?: string; name?: string }>,
): ApplicationTarget[] {
  const seen = new Set<string>()
  const targets: ApplicationTarget[] = []
  for (const ev of events) {
    const namespace = ev.namespace?.trim() ?? ""
    const name = ev.name?.trim() ?? ""
    if (!namespace || !name) continue
    const key = `${namespace}\0${name}`
    if (seen.has(key)) continue
    seen.add(key)
    targets.push({ namespace, name })
  }
  return targets
}

/** Classify a debounced batch of live FleetEvents into targeted TanStack Query invalidations. */
export function planStreamInvalidations(
  events: Iterable<{ resourceType?: string; namespace?: string; name?: string }>,
): StreamInvalidationPlan {
  const list = Array.from(events)
  let invalidateRollouts = false
  let invalidateClusters = false
  const appEvents: Array<{ namespace?: string; name?: string }> = []
  for (const ev of list) {
    const kind = ev.resourceType?.trim().toLowerCase() ?? ""
    if (ROLLOUT_RESOURCE_TYPES.has(kind)) {
      invalidateRollouts = true
    }
    if (CLUSTER_RESOURCE_TYPES.has(kind)) {
      invalidateClusters = true
    }
    if (kind === "" || kind === "application" || kind === "release" || kind === "rollout") {
      appEvents.push(ev)
    }
  }
  return {
    applications: collectApplicationTargets(appEvents),
    invalidateRollouts,
    invalidateClusters,
  }
}

function postFleetMessage(channel: BroadcastChannel | null, msg: FleetBroadcastMessage) {
  if (!channel) return
  try {
    channel.postMessage(msg)
  } catch {
    // Ignore closed or restricted BroadcastChannel instances.
  }
}

export function formatFleetEventForNotifications(ev: FleetEvent): string {
  let payload: Record<string, unknown> = {
    resourceType: ev.resourceType,
    namespace: ev.namespace,
    name: ev.name,
    phase: ev.phase,
    previousPhase: ev.previousPhase,
    reason: ev.reason,
    message: ev.message,
  }
  if (ev.payloadJson) {
    try {
      const parsed = JSON.parse(ev.payloadJson) as Record<string, unknown>
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
        payload = { ...payload, ...parsed }
      }
    } catch {
      // Keep structured fields if raw payload JSON is malformed.
    }
  }
  return JSON.stringify({
    seq: ev.sequence.toString(),
    type: ev.eventType,
    payload,
    timestamp: ev.timestampMs > BigInt(0)
      ? new Date(Number(ev.timestampMs)).toISOString()
      : new Date().toISOString(),
  })
}

/**
 * Connects to the authorized ConnectRPC StreamFleetEvents server stream while
 * mounted inside the authenticated dashboard shell. Coalesces live events into
 * targeted TanStack Query invalidations and feeds ToastStack/NotificationCenter,
 * while degrading silently to bounded polling if streaming is unavailable.
 */
export function isFleetStreamRoute(pathname: string | null | undefined): boolean {
  if (!pathname) return false
  const clean = pathname.replace(/\/+$/, "") || "/"
  if (clean === "/dashboard/insights" || clean.startsWith("/dashboard/insights/")) return false
  return clean === "/dashboard" || clean.startsWith("/dashboard/")
}

export function FleetStreamBridge({ enabled = true }: { enabled?: boolean }) {
  const pathname = usePathname()
  const queryClient = useQueryClient()
  const { setStreamStatus, pushStreamEvent, clearStreamEvents } = useConnection()
  const cursorRef = useRef<bigint>(BigInt(0))
  const invalidateTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const pendingResyncRef = useRef(false)
  const pendingEventsRef = useRef<Array<{ resourceType?: string; namespace?: string; name?: string }>>([])
  const routeActive = isFleetStreamRoute(pathname)

  useEffect(() => {
    const isDemo = Boolean(process.env.NEXT_PUBLIC_PAPRIKA_DEMO_HOME)
    if (!enabled || !routeActive || isDemo || typeof window === "undefined") return

    let client: ReturnType<typeof createPromiseClient<typeof PaprikaService>> | null = null
    try {
      client = createPromiseClient(PaprikaService, createTransport({ useBinaryFormat: true }))
    } catch {
      return
    }
    if (!client || typeof client.streamFleetEvents !== "function") return
    const activeClient = client

    const scheduleInvalidation = (
      fullResync: boolean,
      target?: { resourceType?: string; namespace?: string; name?: string },
    ) => {
      if (fullResync) pendingResyncRef.current = true
      if (target) {
        pendingEventsRef.current.push(target)
      }
      if (invalidateTimerRef.current !== null) return
      invalidateTimerRef.current = setTimeout(() => {
        invalidateTimerRef.current = null
        const resyncAll = pendingResyncRef.current
        const plan = planStreamInvalidations(pendingEventsRef.current)
        pendingResyncRef.current = false
        pendingEventsRef.current = []
        if (resyncAll) {
          void queryClient.invalidateQueries()
          return
        }
        void queryClient.invalidateQueries({ queryKey: ["fleet"] })
        void queryClient.invalidateQueries({ queryKey: ["overview"] })
        if (plan.invalidateRollouts) {
          void queryClient.invalidateQueries({ queryKey: ["rollouts"] })
        }
        if (plan.invalidateClusters) {
          void queryClient.invalidateQueries({ queryKey: ["console", "clusters"] })
          void queryClient.invalidateQueries({ queryKey: ["console", "cluster"] })
        }
        for (const app of plan.applications) {
          void queryClient.invalidateQueries({
            queryKey: ["application-detail", app.namespace, app.name],
            predicate: (query) => APPLICATION_DYNAMIC_SUBKEYS.has(String(query.queryKey[3] ?? "")),
          })
        }
      }, INVALIDATION_DEBOUNCE_MS)
    }

    const startDirectStream = (channel: BroadcastChannel | null, onStatusMirror?: (s: StreamStatus) => void) => {
      const handle = createResilientStream<FleetEvent>({
        reconnectOnEOF: true,
        // When a single leader tab multiplexes events over BroadcastChannel,
        // keep the single shared stream alive so follower tabs stay live too;
        // without cross-tab sharing, pause hidden tabs to preserve sockets.
        pauseWhenHidden: channel === null,
        heartbeatTimeoutMs: FLEET_WATCHDOG_MS,
        open: ({ signal }) =>
          activeClient.streamFleetEvents(
            {
              afterSequence: cursorRef.current,
              heartbeatIntervalSeconds: FLEET_HEARTBEAT_SECONDS,
            },
            { signal },
          ),
        isHeartbeat: (ev) => {
          if (ev.sequence > cursorRef.current) {
            cursorRef.current = ev.sequence
          }
          if (ev.resyncRequired) {
            scheduleInvalidation(true)
            postFleetMessage(channel, { type: "resync" })
          }
          return ev.heartbeat
        },
        onMessage: (ev) => {
          const formatted = formatFleetEventForNotifications(ev)
          pushStreamEvent(formatted, ev.sequence)
          scheduleInvalidation(false, {
            resourceType: ev.resourceType || undefined,
            namespace: ev.namespace,
            name: ev.name,
          })
          postFleetMessage(channel, {
            type: "event",
            payload: formatted,
            seq: ev.sequence.toString(),
            resourceType: ev.resourceType || undefined,
            namespace: ev.namespace || undefined,
            name: ev.name || undefined,
          })
        },
        onStatusChange: (nextStatus) => {
          setStreamStatus(nextStatus)
          onStatusMirror?.(nextStatus)
          postFleetMessage(channel, { type: "status", status: nextStatus })
        },
        onIdentityReset: () => {
          cursorRef.current = BigInt(0)
          clearStreamEvents()
          postFleetMessage(channel, { type: "identity-reset" })
        },
      })
      handle.start()
      return handle
    }

    const canMultiplex =
      typeof BroadcastChannel !== "undefined" &&
      typeof navigator !== "undefined" &&
      typeof navigator.locks?.request === "function"

    let disposed = false
    let activeHandle: ReturnType<typeof createResilientStream<FleetEvent>> | null = null
    let channel: BroadcastChannel | null = null
    let releaseLeader: (() => void) | null = null
    const lockAbort = new AbortController()

    if (!canMultiplex) {
      activeHandle = startDirectStream(null)
    } else {
      try {
        channel = new BroadcastChannel(FLEET_STREAM_CHANNEL_NAME)
      } catch {
        channel = null
      }
      if (!channel) {
        activeHandle = startDirectStream(null)
      } else {
        let isLeader = false
        let leaderStatus: StreamStatus = "connecting"

        channel.onmessage = (event: MessageEvent<FleetBroadcastMessage>) => {
          if (disposed || !event.data || typeof event.data !== "object") return
          const msg = event.data
          if (msg.type === "hello") {
            if (isLeader) {
              postFleetMessage(channel, { type: "status", status: leaderStatus })
            }
            return
          }
          if (isLeader) return
          switch (msg.type) {
            case "status":
              setStreamStatus(msg.status)
              break
            case "event": {
              const seq = BigInt(msg.seq)
              if (seq > cursorRef.current) cursorRef.current = seq
              pushStreamEvent(msg.payload, seq)
              scheduleInvalidation(false, {
                resourceType: msg.resourceType,
                namespace: msg.namespace,
                name: msg.name,
              })
              break
            }
            case "resync":
              scheduleInvalidation(true)
              break
            case "identity-reset":
              cursorRef.current = BigInt(0)
              clearStreamEvents()
              break
          }
        }

        // Ask any active leader for its current status immediately so follower
        // tabs display live status without opening a second HTTP/1.1 socket.
        postFleetMessage(channel, { type: "hello" })

        void navigator.locks
          .request(
            FLEET_STREAM_LOCK_NAME,
            { signal: lockAbort.signal },
            () =>
              new Promise<void>((resolve) => {
                if (disposed) {
                  resolve()
                  return
                }
                isLeader = true
                releaseLeader = () => {
                  isLeader = false
                  activeHandle?.stop()
                  activeHandle = null
                  resolve()
                }
                activeHandle = startDirectStream(channel, (s) => {
                  leaderStatus = s
                })
              }),
          )
          .catch(() => {
            // Expected AbortError when a follower tab unmounts before acquiring leadership.
          })
      }
    }

    return () => {
      disposed = true
      lockAbort.abort()
      if (releaseLeader) {
        const release = releaseLeader
        releaseLeader = null
        release()
      } else {
        activeHandle?.stop()
        activeHandle = null
      }
      if (channel) {
        try {
          channel.close()
        } catch {
          // Ignore already-closed channel.
        }
        channel = null
      }
      setStreamStatus("idle")
      if (invalidateTimerRef.current !== null) {
        clearTimeout(invalidateTimerRef.current)
        invalidateTimerRef.current = null
      }
    }
  }, [clearStreamEvents, enabled, pushStreamEvent, queryClient, routeActive, setStreamStatus])

  return null
}
