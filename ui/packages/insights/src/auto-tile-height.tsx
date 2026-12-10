"use client"

import { createContext, useContext, useEffect, type ReactNode } from "react"
import { pixelsToRows, rowsToPixels } from "./grid-geometry"
import type { Widget } from "./schema"

export type AutoTileHeightPolicy = "always" | "if-unobstructed"

export interface AutoTileHeightOptions {
  /**
   * "always" expands the tile and compacts lower tiles down (status-grid, heatmap).
   * "if-unobstructed" expands only when nothing sits beneath the tile (or only into open gap rows below it).
   */
  policy?: AutoTileHeightPolicy
  /** Maximum grid rows (standard 52px tracks) the tile may expand to. Defaults to 10. */
  maxRows?: number
}

export interface AutoTileHeightRequest {
  idealHeightPx: number
  policy: AutoTileHeightPolicy
  maxRows: number
}

export type TileHeightReporter = (
  widgetId: string,
  idealHeightPx: number,
  options?: AutoTileHeightOptions,
) => void

const AutoTileHeightContext = createContext<TileHeightReporter | null>(null)

export function AutoTileHeightProvider({
  onReport,
  children,
}: {
  onReport: TileHeightReporter | null
  children: ReactNode
}) {
  return (
    <AutoTileHeightContext.Provider value={onReport}>
      {children}
    </AutoTileHeightContext.Provider>
  )
}

/** Reports a widget's computed ideal pixel height up to the surrounding Specimen or DashboardCanvas. */
export function useReportAutoTileHeight(
  widgetId: string | undefined,
  idealHeightPx: number | undefined,
  options?: AutoTileHeightOptions,
) {
  const report = useContext(AutoTileHeightContext)
  const policy = options?.policy
  const maxRows = options?.maxRows
  useEffect(() => {
    if (!report || !widgetId || idealHeightPx === undefined || !Number.isFinite(idealHeightPx) || idealHeightPx <= 0) return
    report(widgetId, Math.round(idealHeightPx), policy !== undefined || maxRows !== undefined ? { policy, maxRows } : undefined)
  }, [report, widgetId, idealHeightPx, policy, maxRows])
}

/**
 * Returns how many empty standard grid rows exist directly beneath `widget` before another widget
 * overlaps its columns. Returns `null` when nothing is below the widget (unobstructed bottom edge).
 */
export function freeRowsBelowWidget(widget: Pick<Widget, "id" | "layout">, widgets: readonly Pick<Widget, "id" | "layout">[]): number | null {
  const left = widget.layout.x
  const right = widget.layout.x + widget.layout.w
  const bottom = widget.layout.y + widget.layout.h
  let nearestBelow = Infinity
  for (const other of widgets) {
    if (other.id === widget.id) continue
    const otherLeft = other.layout.x
    const otherRight = other.layout.x + other.layout.w
    const overlapsColumns = otherLeft < right && otherRight > left
    if (!overlapsColumns) continue
    if (other.layout.y >= bottom) {
      nearestBelow = Math.min(nearestBelow, other.layout.y)
    }
  }
  return nearestBelow === Infinity ? null : Math.max(0, nearestBelow - bottom)
}

/** Computes the allowed target row count for a single widget's auto-height request. */
export function targetAutoRows(
  widget: Pick<Widget, "id" | "layout">,
  widgets: readonly Pick<Widget, "id" | "layout">[],
  request: AutoTileHeightRequest,
): number {
  const cap = Math.max(widget.layout.h, Math.min(12, request.maxRows))
  const wantedRows = Math.min(cap, pixelsToRows(request.idealHeightPx, false))
  if (wantedRows <= widget.layout.h) return widget.layout.h
  if (request.policy === "if-unobstructed") {
    const freeBelow = freeRowsBelowWidget(widget, widgets)
    if (freeBelow === null) return wantedRows
    if (freeBelow <= 0) return widget.layout.h
    return Math.min(wantedRows, widget.layout.h + freeBelow)
  }
  return wantedRows
}

/**
 * Projects widgets with content-driven auto-height expansions applied.
 * `needsCompact` is true only when an `"always"` policy widget grew and may require compacting tiles below it.
 */
export function resolveAutoExpandedWidgets(
  widgets: readonly Widget[],
  autoHeights: ReadonlyMap<string, AutoTileHeightRequest>,
): { widgets: readonly Widget[]; expandedAny: boolean; needsCompact: boolean } {
  if (autoHeights.size === 0) {
    return { widgets, expandedAny: false, needsCompact: false }
  }
  let expandedAny = false
  let needsCompact = false
  const next = widgets.map((widget) => {
    const request = autoHeights.get(widget.id)
    if (!request) return widget
    const nextRows = targetAutoRows(widget, widgets, request)
    if (nextRows <= widget.layout.h) return widget
    expandedAny = true
    if (request.policy === "always") needsCompact = true
    return { ...widget, layout: { ...widget.layout, h: nextRows } }
  })
  return { widgets: expandedAny ? next : widgets, expandedAny, needsCompact }
}

/**
 * Merges auto-height requests into per-widget minimum heights, respecting `"if-unobstructed"` so
 * dense and compact projections only expand unobstructed widgets (or into free gap rows below them).
 */
export function effectiveAutoMinimumHeights(
  base: ReadonlyMap<string, number>,
  widgets: readonly Widget[],
  autoHeights: ReadonlyMap<string, AutoTileHeightRequest>,
): Map<string, number> {
  const merged = new Map(base)
  if (autoHeights.size === 0) return merged
  for (const widget of widgets) {
    const request = autoHeights.get(widget.id)
    if (!request) continue
    if (request.policy === "if-unobstructed") {
      const freeBelow = freeRowsBelowWidget(widget, widgets)
      if (freeBelow === 0) continue
      const maxAllowedPx = freeBelow === null
        ? rowsToPixels(Math.min(12, request.maxRows), false)
        : rowsToPixels(Math.min(12, request.maxRows, widget.layout.h + freeBelow), false)
      const clampedPx = Math.min(request.idealHeightPx, maxAllowedPx)
      merged.set(widget.id, Math.max(merged.get(widget.id) ?? 0, clampedPx))
    } else {
      merged.set(widget.id, Math.max(merged.get(widget.id) ?? 0, request.idealHeightPx))
    }
  }
  return merged
}
