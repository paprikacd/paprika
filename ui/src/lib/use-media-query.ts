"use client"

import { useCallback, useSyncExternalStore } from "react"

/**
 * A media query read through the store, so the first client render matches the
 * prerendered one and a resize never needs a layout effect.
 */
export function useMediaQuery(query: string): boolean {
  const subscribe = useCallback(
    (onChange: () => void) => {
      if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
        return () => {}
      }
      const list = window.matchMedia(query)
      list.addEventListener?.("change", onChange)
      return () => list.removeEventListener?.("change", onChange)
    },
    [query],
  )
  const getSnapshot = useCallback(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
      return false
    }
    return window.matchMedia(query).matches
  }, [query])
  const getServerSnapshot = useCallback(() => false, [])
  return useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot)
}
