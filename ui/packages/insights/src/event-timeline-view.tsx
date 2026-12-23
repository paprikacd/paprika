import { useEffect, useMemo, useRef, useState } from "react"
import type { EventCorrelationNode } from "./event-correlation"
import { EventShape } from "./event-parts"
import { buildEventTimeline } from "./event-timeline"
import { useLineEntry } from "./page/page"
import "./lazy-style-boundary.css?events-view"
import styles from "./events-view.module.css"

/** The middle of the line, from the drawing's top. */
const LINE = 172
/** The first row of labels stands this far above the line, and each further row this much higher. */
const FIRST_ROW = 47
const ROW = 24
/** Below this width the line keeps its shape and scrolls instead. */
const MIN_WIDTH = 900

/** The events as stops on the console's line, each at its real time. The list beside it is the same set in words. */
export function EventTimelineView({
  nodes,
  chosenId,
  onChoose,
}: {
  nodes: readonly EventCorrelationNode[]
  chosenId?: string
  onChoose: (id: string) => void
}) {
  const entry = useRef<HTMLElement>(null)
  const scroller = useRef<HTMLDivElement>(null)
  useLineEntry(entry)
  const [width, setWidth] = useState(1140)
  useEffect(() => {
    const element = scroller.current
    if (!element || typeof ResizeObserver === "undefined") return
    const observer = new ResizeObserver(([change]) => {
      if (change) setWidth(Math.max(MIN_WIDTH, Math.round(change.contentRect.width)))
    })
    observer.observe(element)
    // On a phone the newest end is the one to start from.
    element.scrollLeft = element.scrollWidth
    return () => observer.disconnect()
  }, [])
  const { stops, ticks, nowX } = useMemo(() => buildEventTimeline(nodes, { width, chosenId }), [nodes, width, chosenId])
  const end = Math.max(nowX, ...stops.map((stop) => stop.endX ?? stop.x))

  return (
    <div ref={scroller} className={styles.scroller}>
      <div className={styles.timeline} style={{ minWidth: MIN_WIDTH }} role="group" aria-label="Events over time">
        <i ref={entry} aria-hidden="true" data-line-entry className={styles.entry} />
        <i aria-hidden="true" className={styles.line} style={{ width: `${nowX * 100}%` }} />
        {end > nowX ? <i aria-hidden="true" className={styles.planned} style={{ left: `${nowX * 100}%`, width: `${(end - nowX) * 100}%` }} /> : null}
        {stops.map((stop) =>
          stop.endX === undefined ? null : (
            <i
              key={stop.id}
              aria-hidden="true"
              className={styles.window}
              data-chosen={stop.id === chosenId || undefined}
              style={{ left: `${stop.x * 100}%`, width: `${(stop.endX - stop.x) * 100}%` }}
            />
          ),
        )}
        <i aria-hidden="true" className={styles.now} style={{ left: `${nowX * 100}%` }} />
        {stops.map((stop) => {
          if (stop.row === undefined) return null
          const top = LINE - FIRST_ROW - stop.row * ROW
          return <i key={stop.id} aria-hidden="true" className={styles.stem} data-chosen={stop.id === chosenId || undefined} style={{ left: `${stop.x * 100}%`, top, height: LINE - top }} />
        })}
        {stops.map((stop) => (
          <button
            key={stop.id}
            type="button"
            className={styles.stop}
            aria-pressed={stop.id === chosenId}
            style={{ left: `${stop.x * 100}%` }}
            title={stop.title}
            onClick={() => onChoose(stop.id)}
          >
            <EventShape kind={stop.category} severity={stop.severity} large />
            <span className={styles.srOnly}>{stop.title}</span>
          </button>
        ))}
        {stops.map((stop) =>
          stop.row === undefined ? null : (
            <button
              key={stop.id}
              type="button"
              tabIndex={-1}
              aria-hidden="true"
              className={styles.label}
              data-chosen={stop.id === chosenId || undefined}
              style={{ left: `${stop.x * 100}%`, top: LINE - FIRST_ROW - stop.row * ROW, maxWidth: `${(1 - stop.x) * 100}%` }}
              onClick={() => onChoose(stop.id)}
            >
              {stop.title}
              {stop.time ? <span>{stop.time}</span> : null}
            </button>
          ),
        )}
        <div aria-hidden="true">
          {ticks.map((tick) => (
            <span key={`${tick.x}-${tick.big}`} className={styles.tick} data-used={tick.used} data-hours={!tick.small || undefined} style={{ left: `${tick.x * 100}%` }}>
              <b>{tick.big}</b>
              {tick.small ? <span>{tick.small}</span> : null}
            </span>
          ))}
        </div>
      </div>
    </div>
  )
}
