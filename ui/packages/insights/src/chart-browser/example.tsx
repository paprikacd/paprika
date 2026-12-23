"use client"

import { useCallback, useMemo, useRef, useState, type CSSProperties } from "react"
import { rowsToPixels } from "../grid-geometry"
import type { Widget } from "../schema"
import type { RepositoryWorkspace } from "../shell/lazy-panels"
import { MountWhenNear, SpecimenTile, type FoundSpecimen } from "./specimen"
import {
  applyStyleLook,
  applyWidgetStylePatch,
  randomizeWidgetStyle,
  randomizeWidgetTooltip,
  STYLE_LOOKS,
  widgetKindId,
  type WidgetStylePatch,
} from "./style-randomizer"
import css from "./chart-page.module.css"

/** The height a preview keeps while its example loads, or when the example is gone: a tile of five rows. */
const PLACEHOLDER_ROWS = 5
/** The least height of a chart drawn across the page, so its plot has room. */
const LARGE_CHART_PX = 400

interface Look { readonly widget: Widget; readonly look: string }

/** The look the visitor gave each example. It is kept while they move between the examples, and never saved. */
export function useStyledExample(found: FoundSpecimen | undefined) {
  const [looks, setLooks] = useState<Readonly<Record<string, Look>>>({})
  const seed = useRef(1)
  const id = found ? `${found.dashboard.id}:${found.widget.id}` : ""
  const styled = looks[id]
  const change = useCallback((next: (current: Widget) => Widget, look = "") => {
    if (!found) return
    setLooks(current => ({ ...current, [id]: { widget: next(current[id]?.widget ?? found.widget), look } }))
  }, [found, id])
  const nextSeed = (factor: number, step: number) => { seed.current += 1; return seed.current * factor + (found?.widget.id.length ?? 0) * step }
  return {
    found: useMemo(() => found && styled ? { ...found, widget: styled.widget } : found, [found, styled]),
    customized: styled !== undefined,
    look: styled?.look ?? "",
    onPatch: (patch: WidgetStylePatch) => change(widget => applyWidgetStylePatch(widget, patch)),
    onLook: (lookId: string) => {
      const look = STYLE_LOOKS.find(item => item.id === lookId)
      if (look && found) change(() => applyStyleLook(found.widget, look), look.id)
    },
    onRandomise: () => { const value = nextSeed(2654435761, 97); change(widget => randomizeWidgetStyle(widget, value)) },
    onRandomiseTooltip: () => { const value = nextSeed(1597334677, 131); change(widget => randomizeWidgetTooltip(widget, value)) },
    onReset: () => setLooks(({ [id]: _dropped, ...rest }) => rest),
  }
}

/** The rows a widget needs here: what its dashboard gives it, or more where its settings now ask for more. */
function rowsFor(widget: Widget | undefined): number {
  const rows = widget?.layout.h ?? PLACEHOLDER_ROWS
  if (!widget) return rows
  const kind = widgetKindId(widget), options = widget.options ?? {}, config = (widget.config ?? {}) as Record<string, unknown>
  if (kind === "record-list" || (kind === "traces" && options.traceView === "waterfall")) return Math.max(rows, 6)
  if (kind === "status-grid") {
    const roomy = options.cellSize === "spacious"
    const needed = [roomy ? 4 : options.cellSize === "comfortable" ? 3 : 0, roomy ? 6 : 5, roomy ? 8 : 6][options.maxFields ?? 0] ?? (roomy ? 9 : 7)
    return Math.max(rows, needed)
  }
  if (kind === "kubernetes-resource-bars") {
    const theme = options.resourceLabelTheme ?? config.labelTheme
    const row = theme === "high-contrast" ? 46 : theme === "badge-pills" ? 44 : theme === "compact-muted" ? 32 : 40
    return Math.max(rows, Math.min(8, Math.ceil((Number(config.maxGroups ?? 8) * row + 96) / 68)))
  }
  return rows
}

/**
 * One example, drawn by the dashboard's own canvas from the sample data. A chart takes the width of the page and at
 * least a readable height. A reading, and a grid that sizes to its cells, keep the height they need.
 */
export function ExampleChart({ found, workspace, end }: { found: FoundSpecimen | undefined; workspace: RepositoryWorkspace | undefined; end: number }) {
  const widget = found?.widget
  const id = found ? `${found.dashboard.id}:${found.widget.id}` : ""
  const kind = widget ? widgetKindId(widget) : ""
  const fitsCells = kind === "heatmap" || kind === "status-grid"
  // The height the cells asked for belongs to one example: another starts from its own rows.
  const [ideal, setIdeal] = useState({ id: "", px: 0 })
  const rows = rowsToPixels(rowsFor(widget))
  const height = fitsCells && ideal.id === id ? ideal.px : kind === "stat" || kind === "slo-summary" || fitsCells ? rows : Math.max(rows, LARGE_CHART_PX)
  return (
    <figure className={css.example} data-kind={kind || undefined} style={{ "--example-height": `${height}px` } as CSSProperties}>
      <MountWhenNear key={id} className={css.preview} active>
        {!workspace ? <p className={css.loading} role="status">Loading the example…</p>
          : !found ? <p className={css.loading}>This example is no longer in the library.</p>
          : <SpecimenTile workspace={workspace} found={found} end={end} onIdealHeight={fitsCells ? px => setIdeal({ id, px }) : undefined} />}
      </MountWhenNear>
    </figure>
  )
}
