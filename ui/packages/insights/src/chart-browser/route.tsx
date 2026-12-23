"use client"

import { useCallback, useEffect, useState, type MouseEvent, type ReactNode } from "react"
import { useHostBridge } from "../platform/host-bridge"

/** What the browser shows: every chart type (nothing set), one of them, or how charts are drawn. */
export interface ChartRoute {
  readonly chart: string
  readonly guide: boolean
}

function read(search: string): ChartRoute {
  const params = new URLSearchParams(search)
  return { chart: params.get("chart") ?? "", guide: params.get("guide") === "1" }
}

function hrefFor({ chart = "", guide = false }: Partial<ChartRoute>): string {
  const url = new URL(window.location.href)
  if (chart) url.searchParams.set("chart", chart)
  else url.searchParams.delete("chart")
  if (guide) url.searchParams.set("guide", "1")
  else url.searchParams.delete("guide")
  return `${url.pathname}${url.search}`
}

export interface ChartRouter {
  readonly route: ChartRoute
  /** Embedded: the view is kept in memory, and the host's address and history are never written. */
  readonly memory: boolean
  readonly open: (next: Partial<ChartRoute>) => void
}

/** The view in the address, kept in step with Back and Forward. Under memory routing it starts from the bridge's initialView. */
export function useChartRouter(): ChartRouter {
  const bridge = useHostBridge()
  const memory = bridge.routing === "memory"
  const [route, setRoute] = useState(() => read(typeof window === "undefined" ? "" : memory ? bridge.initialView ?? "" : window.location.search))
  useEffect(() => {
    if (memory) return
    const sync = () => setRoute(read(window.location.search))
    window.addEventListener("popstate", sync)
    return () => window.removeEventListener("popstate", sync)
  }, [memory])
  const open = useCallback((next: Partial<ChartRoute>) => {
    if (!memory) {
      const href = hrefFor(next)
      if (href === `${window.location.pathname}${window.location.search}`) return
      window.history.pushState(null, "", href)
    }
    setRoute({ chart: next.chart ?? "", guide: next.guide ?? false })
  }, [memory])
  return { route, memory, open }
}

/** A link inside the browser: it opens in place, and in a new tab on request. Embedded it has no address, so it is a button. */
export function RouteLink({ router, to, children, ...props }: {
  router: ChartRouter
  to: Partial<ChartRoute>
  className?: string
  children: ReactNode
  "data-chart-type"?: string
}) {
  if (router.memory) return <button type="button" onClick={() => router.open(to)} {...props}>{children}</button>
  const onClick = (event: MouseEvent) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    router.open(to)
  }
  return <a href={hrefFor(to)} onClick={onClick} {...props}>{children}</a>
}
