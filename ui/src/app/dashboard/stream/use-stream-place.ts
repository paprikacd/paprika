"use client"

import { useCallback, useEffect, useState } from "react"

/** The views of the stream, as the address names them. */
export type StreamPlaceId = "stream" | "recorder" | "rollouts" | "horizon"

function placeFrom(raw: string | null): StreamPlaceId {
  return raw === "recorder" || raw === "rollouts" || raw === "horizon" ? raw : "stream"
}

/**
 * Which view is open. All of them read one live feed, so moving between them
 * must not open the page again: the address follows, and Back works.
 */
export function useStreamPlace(initial: string | null) {
  const [place, setPlace] = useState<StreamPlaceId>(() => placeFrom(initial))

  useEffect(() => {
    const follow = () => setPlace(placeFrom(new URL(window.location.href).searchParams.get("tab")))
    window.addEventListener("popstate", follow)
    return () => window.removeEventListener("popstate", follow)
  }, [])

  const go = useCallback((next: StreamPlaceId) => {
    if (next === place) return
    setPlace(next)
    changeAddress("tab", next === "stream" ? null : next, "push")
    window.scrollTo?.({ top: 0 })
  }, [place])

  return [place, go] as const
}

/** Names the open saved search in the address, so a copied link opens it. */
export const nameSavedSearch = (id: string | null) => changeAddress("view", id, "replace")

function changeAddress(key: string, value: string | null, how: "push" | "replace") {
  const url = new URL(window.location.href)
  if (value) url.searchParams.set(key, value)
  else url.searchParams.delete(key)
  if (how === "push") window.history.pushState(null, "", url)
  else window.history.replaceState(null, "", url)
}
