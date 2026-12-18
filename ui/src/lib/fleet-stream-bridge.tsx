"use client"

import { createPromiseClient } from "@connectrpc/connect"
import { useQueryClient } from "@tanstack/react-query"
import { usePathname } from "next/navigation"
import { useEffect, useRef } from "react"

import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import type { FleetEvent } from "@/gen/paprika/v1/api_pb"
import { useConnection } from "@/lib/connection-context"
import { createResilientStream } from "@/lib/resilient-stream"
import { createTransport } from "@/lib/transport"

const INVALIDATION_DEBOUNCE_MS = 250
const FLEET_HEARTBEAT_SECONDS = 20
const FLEET_WATCHDOG_MS = 55_000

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
  const routeActive = isFleetStreamRoute(pathname)

  useEffect(() => {
    const isDemo = Boolean(process.env.NEXT_PUBLIC_PAPRIKA_DEMO_HOME)
    if (!enabled || !routeActive || isDemo || typeof window === "undefined") return

    let client: ReturnType<typeof createPromiseClient<typeof PaprikaService>> | null = null
    try {
      client = createPromiseClient(PaprikaService, createTransport())
    } catch {
      return
    }
    if (!client || typeof client.streamFleetEvents !== "function") return
    const activeClient = client

    const scheduleInvalidation = (fullResync: boolean) => {
      if (fullResync) pendingResyncRef.current = true
      if (invalidateTimerRef.current !== null) return
      invalidateTimerRef.current = setTimeout(() => {
        invalidateTimerRef.current = null
        const resyncAll = pendingResyncRef.current
        pendingResyncRef.current = false
        if (resyncAll) {
          void queryClient.invalidateQueries()
        } else {
          void queryClient.invalidateQueries({ queryKey: ["fleet"] })
        }
      }, INVALIDATION_DEBOUNCE_MS)
    }

    const handle = createResilientStream<FleetEvent>({
      reconnectOnEOF: true,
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
        }
        return ev.heartbeat
      },
      onMessage: (ev) => {
        pushStreamEvent(formatFleetEventForNotifications(ev), ev.sequence)
        scheduleInvalidation(false)
      },
      onStatusChange: (nextStatus) => {
        setStreamStatus(nextStatus)
      },
      onIdentityReset: () => {
        cursorRef.current = BigInt(0)
        clearStreamEvents()
      },
    })

    handle.start()
    return () => {
      handle.stop()
      setStreamStatus("idle")
      if (invalidateTimerRef.current !== null) {
        clearTimeout(invalidateTimerRef.current)
        invalidateTimerRef.current = null
      }
    }
  }, [clearStreamEvents, enabled, pushStreamEvent, queryClient, routeActive, setStreamStatus])

  return null
}
