"use client"

import { memo, useSyncExternalStore } from "react"

import { formatRelativeAge } from "./stream-model"

// Shared ref-counted, visibility-aware 5s clock so leaf <RelativeAge> nodes
// update without re-rendering StreamView or parent cards every 5 seconds.
const RELATIVE_AGE_INTERVAL_MS = 5_000
let sharedClockNow = Date.now()
const sharedClockListeners = new Set<() => void>()
let sharedClockTimer: ReturnType<typeof setInterval> | null = null
let sharedClockVisAttached = false

function notifySharedClock() {
  sharedClockNow = Date.now()
  sharedClockListeners.forEach((fn) => fn())
}

function handleSharedClockVisibility() {
  if (typeof document !== "undefined" && document.visibilityState === "visible") {
    notifySharedClock()
  }
}

function subscribeSharedClock(listener: () => void): () => void {
  sharedClockListeners.add(listener)
  if (sharedClockTimer === null && typeof window !== "undefined") {
    sharedClockNow = Date.now()
    sharedClockTimer = setInterval(() => {
      if (typeof document !== "undefined" && document.visibilityState === "hidden") return
      notifySharedClock()
    }, RELATIVE_AGE_INTERVAL_MS)
  }
  if (!sharedClockVisAttached && typeof document !== "undefined") {
    sharedClockVisAttached = true
    document.addEventListener("visibilitychange", handleSharedClockVisibility)
  }
  return () => {
    sharedClockListeners.delete(listener)
    if (sharedClockListeners.size === 0) {
      if (sharedClockTimer !== null) {
        clearInterval(sharedClockTimer)
        sharedClockTimer = null
      }
      if (sharedClockVisAttached && typeof document !== "undefined") {
        sharedClockVisAttached = false
        document.removeEventListener("visibilitychange", handleSharedClockVisibility)
      }
    }
  }
}

function getSharedClockSnapshot(): number {
  return sharedClockNow
}

function getSharedClockServerSnapshot(): number {
  return 0
}

export const RelativeAge = memo(function RelativeAge({
  ms,
  nowMs,
  prefix = "",
}: {
  ms: bigint | number
  nowMs?: number
  prefix?: string
}) {
  const clockNow = useSyncExternalStore(
    subscribeSharedClock,
    getSharedClockSnapshot,
    getSharedClockServerSnapshot,
  )
  const effectiveNow = nowMs && nowMs > 0 ? nowMs : clockNow
  const text = formatRelativeAge(ms, effectiveNow)
  if (!text) return null
  return (
    <>
      {prefix}
      {text}
    </>
  )
})
