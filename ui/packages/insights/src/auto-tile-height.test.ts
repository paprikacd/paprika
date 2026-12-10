import { describe, expect, it } from "vitest"
import {
  effectiveAutoMinimumHeights,
  freeRowsBelowWidget,
  resolveAutoExpandedWidgets,
  type AutoTileHeightRequest,
} from "./auto-tile-height"
import { rowsToPixels } from "./grid-geometry"
import type { Widget } from "./schema"

function makeWidget(id: string, x: number, y: number, w: number, h: number): Widget {
  return {
    id,
    title: id,
    type: "traces",
    providerId: "tempo",
    query: "{}",
    unit: "ms",
    layout: { x, y, w, h },
  }
}

describe("auto-tile-height unobstructed expansion", () => {
  it("detects when nothing is below a widget vs when a tile sits beneath or after a gap", () => {
    const top = makeWidget("top", 0, 0, 12, 4)
    const middleLeft = makeWidget("mid-l", 0, 4, 6, 4)
    const middleRight = makeWidget("mid-r", 6, 4, 6, 4)
    const bottomLeft = makeWidget("bot-l", 0, 10, 6, 4)
    const widgets = [top, middleLeft, middleRight, bottomLeft]

    expect(freeRowsBelowWidget(top, widgets)).toBe(0)
    expect(freeRowsBelowWidget(middleLeft, widgets)).toBe(2)
    expect(freeRowsBelowWidget(middleRight, widgets)).toBeNull()
    expect(freeRowsBelowWidget(bottomLeft, widgets)).toBeNull()
  })

  it("auto-expands unobstructed bottom-edge tiles cleanly without triggering compaction", () => {
    const top = makeWidget("top", 0, 0, 12, 6)
    const traces = makeWidget("traces", 0, 6, 12, 4)
    const requests = new Map<string, AutoTileHeightRequest>([
      ["traces", { idealHeightPx: 478, policy: "if-unobstructed", maxRows: 12 }],
    ])

    const result = resolveAutoExpandedWidgets([top, traces], requests)
    expect(result.expandedAny).toBe(true)
    expect(result.needsCompact).toBe(false)
    expect(result.widgets.find((w) => w.id === "traces")?.layout.h).toBe(8)
    expect(result.widgets.find((w) => w.id === "top")?.layout.h).toBe(6)
  })

  it("does not expand an if-unobstructed tile when another tile sits directly beneath it", () => {
    const traces = makeWidget("traces", 0, 0, 12, 4)
    const below = makeWidget("below", 0, 4, 12, 4)
    const requests = new Map<string, AutoTileHeightRequest>([
      ["traces", { idealHeightPx: 478, policy: "if-unobstructed", maxRows: 12 }],
    ])

    const result = resolveAutoExpandedWidgets([traces, below], requests)
    expect(result.expandedAny).toBe(false)
    expect(result.widgets.find((w) => w.id === "traces")?.layout.h).toBe(4)
  })

  it("expands into an open vertical gap without pushing a lower widget down", () => {
    const traces = makeWidget("traces", 0, 0, 12, 4)
    const below = makeWidget("below", 0, 6, 12, 4)
    const requests = new Map<string, AutoTileHeightRequest>([
      ["traces", { idealHeightPx: 500, policy: "if-unobstructed", maxRows: 12 }],
    ])

    const result = resolveAutoExpandedWidgets([traces, below], requests)
    expect(result.expandedAny).toBe(true)
    expect(result.needsCompact).toBe(false)
    expect(result.widgets.find((w) => w.id === "traces")?.layout.h).toBe(6)
  })

  it("preserves always-expand behavior for status grids and heatmaps", () => {
    const grid = makeWidget("grid", 0, 0, 12, 4)
    const below = makeWidget("below", 0, 4, 12, 4)
    const requests = new Map<string, AutoTileHeightRequest>([
      ["grid", { idealHeightPx: 420, policy: "always", maxRows: 10 }],
    ])

    const result = resolveAutoExpandedWidgets([grid, below], requests)
    expect(result.expandedAny).toBe(true)
    expect(result.needsCompact).toBe(true)
    expect(result.widgets.find((w) => w.id === "grid")?.layout.h).toBe(7)
  })

  it("clamps effective minimum heights for obstructed tiles while preserving unobstructed requests", () => {
    const obstructed = makeWidget("obstructed", 0, 0, 6, 4)
    const blocker = makeWidget("blocker", 0, 4, 6, 4)
    const bottom = makeWidget("bottom", 6, 0, 6, 4)
    const widgets = [obstructed, blocker, bottom]
    const requests = new Map<string, AutoTileHeightRequest>([
      ["obstructed", { idealHeightPx: 480, policy: "if-unobstructed", maxRows: 12 }],
      ["bottom", { idealHeightPx: 480, policy: "if-unobstructed", maxRows: 12 }],
    ])

    const mins = effectiveAutoMinimumHeights(new Map(), widgets, requests)
    expect(mins.has("obstructed")).toBe(false)
    expect(mins.get("bottom")).toBe(Math.min(480, rowsToPixels(12, false)))
  })
})
