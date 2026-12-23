"use client"

import { useCallback, useRef, useSyncExternalStore } from "react"

import { StatusPill } from "@/components/ui/status-chip"

import { formatAge, type SurfaceGate } from "./rollout-model"

/**
 * Wall-clock time, but only after mount. The clock is external state, so it is
 * subscribed to rather than read during render: a prerendered age would
 * otherwise disagree with the hydrated one. Before the subscription runs the
 * snapshot is 0, and every age derived from it is omitted rather than wrong.
 */
export function useNow(intervalMs = 30_000): number {
  const snapshot = useRef(0)
  const subscribe = useCallback(
    (onChange: () => void) => {
      const tick = () => {
        if (typeof document !== "undefined" && document.visibilityState === "hidden") {
          return
        }
        snapshot.current = Date.now()
        onChange()
      }
      tick()
      const timer = window.setInterval(tick, intervalMs)
      const handleVisibility = () => {
        if (typeof document !== "undefined" && document.visibilityState === "visible") {
          snapshot.current = Date.now()
          onChange()
        }
      }
      if (typeof document !== "undefined") {
        document.addEventListener("visibilitychange", handleVisibility)
      }
      return () => {
        window.clearInterval(timer)
        if (typeof document !== "undefined") {
          document.removeEventListener("visibilitychange", handleVisibility)
        }
      }
    },
    [intervalMs],
  )
  return useSyncExternalStore(
    subscribe,
    () => snapshot.current,
    () => 0,
  )
}

/**
 * Old but real numbers stay on screen, and this says how old they are. Without
 * the age they would look current.
 */
export function StaleBadge({
  gate,
  now,
}: {
  gate: SurfaceGate
  now: number
}) {
  const age = formatAge(gate.observedAtUnixMs, now)
  return <StatusPill tone="unknown" label={age ? `Stale, ${age} old` : "Stale"} />
}

/**
 * A cell the API did not fill. It looks blank, because a dash or a zero would
 * read as a measurement, and it is named for assistive technology, which would
 * otherwise announce an unexplained empty cell.
 */
export function Absent({ label = "Not reported" }: { label?: string }) {
  return <span className="sr-only">{label}</span>
}
