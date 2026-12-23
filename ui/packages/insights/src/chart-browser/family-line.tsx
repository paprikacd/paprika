"use client"

import { useEffect, useRef, type KeyboardEvent } from "react"
import { useLineEntry } from "../page/page"
import type { ChartType } from "./chart-type"
import css from "./family-line.module.css"

export const CHART_PANEL_ID = "chart-type-panel"

/**
 * The charts of one family as the stops of the line. The arrow keys move along it, and Enter or a click chooses. On a
 * narrow screen it scrolls sideways, and the chosen stop is brought into view.
 */
export function FamilyLine({ types, selected, onChoose }: { types: readonly ChartType[]; selected: string; onChoose: (id: string) => void }) {
  const line = useRef<HTMLDivElement>(null)
  const entry = useRef<HTMLSpanElement>(null)
  useLineEntry(entry)
  useEffect(() => {
    const element = line.current
    const stop = element?.querySelector<HTMLElement>('[aria-selected="true"]')
    if (element && stop) element.scrollLeft = Math.max(0, stop.offsetLeft - (element.clientWidth - stop.offsetWidth) / 2)
  }, [selected])
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const stops = [...(line.current?.querySelectorAll<HTMLElement>('[role="tab"]') ?? [])]
    const at = stops.indexOf(document.activeElement as HTMLElement)
    if (at < 0) return
    const next = event.key === "ArrowRight" || event.key === "ArrowDown" ? (at + 1) % stops.length
      : event.key === "ArrowLeft" || event.key === "ArrowUp" ? (at - 1 + stops.length) % stops.length
      : event.key === "Home" ? 0 : event.key === "End" ? stops.length - 1 : -1
    if (next < 0) return
    event.preventDefault()
    stops[next].focus()
  }
  return (
    <div className={css.frame}>
      <span ref={entry} className={css.entry} data-line-entry aria-hidden="true" />
      <div ref={line} className={css.line} role="tablist" aria-label="Chart types" onKeyDown={onKeyDown}>
        {types.map(({ definition }) => {
          const chosen = definition.id === selected
          return (
            <button type="button" role="tab" key={definition.id} className={css.stop} data-chart-type={definition.id}
              aria-selected={chosen} aria-controls={CHART_PANEL_ID} tabIndex={chosen ? 0 : -1} onClick={() => onChoose(definition.id)}>
              {definition.label}
            </button>
          )
        })}
      </div>
    </div>
  )
}
