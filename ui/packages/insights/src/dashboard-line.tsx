"use client"

import { useMemo, useRef } from "react"
import type { RecordedEvent } from "./annotation-events"
import { useDashboardTimeZone } from "./dashboard-time-zone"
import { useLineEntry } from "./page/page"
import styles from "./dashboard-line.module.css"

export interface LineMark {
  key: string
  label: string
  /** Where it stands on the line, from 0 (the window's start) to 1 (its end). */
  at: number
  timestamp: number
  tone: "critical" | "warning" | "plain"
  /** Whether there is room to write its words above the line. */
  named: boolean
}

/** The least distance between two written labels, as a share of the line. */
const ROOM = 0.24
const MAX_MARKS = 40

/**
 * The events inside the window, at their real time. The newest are named first, and a label that would run into
 * another is left to its mark. Events outside the window are left out, never moved to its edge.
 */
export function lineMarks(events: readonly RecordedEvent[], start: number, end: number): LineMark[] {
  if (end <= start) return []
  const inside = events
    .map((event) => ({ event, timestamp: Date.parse(event.timestamp) }))
    .filter(({ timestamp }) => timestamp >= start && timestamp <= end)
    .sort((a, b) => b.timestamp - a.timestamp)
    .slice(0, MAX_MARKS)
  const taken: number[] = []
  return inside
    .map(({ event, timestamp }) => {
      const at = (timestamp - start) / (end - start)
      const named = taken.every((other) => Math.abs(other - at) >= ROOM)
      if (named) taken.push(at)
      return {
        key: event.id ?? `${event.timestamp}:${event.label}`,
        label: event.label,
        at,
        timestamp,
        tone: event.severity === "critical" || event.severity === "warning" ? event.severity : ("plain" as const),
        named,
      }
    })
    .reverse()
}

/**
 * The dashboard's line: the time its charts cover, from the menu's stop to now, with what happened marked where it
 * happened. A window that still moves ends in the live station.
 */
export function DashboardLine({ start, end, live, events, className = "" }: {
  /** The window in Unix seconds. */
  start: number
  end: number
  /** Whether the window ends now and moves with it. */
  live: boolean
  events: readonly RecordedEvent[]
  className?: string
}) {
  const track = useRef<HTMLDivElement>(null)
  useLineEntry(track)
  const timeZone = useDashboardTimeZone()
  const marks = useMemo(() => lineMarks(events, start * 1000, end * 1000), [events, start, end])
  const clock = useMemo(() => {
    const longer = end - start > 86_400
    return new Intl.DateTimeFormat("en", { ...(longer ? { day: "numeric", month: "short" } : {}), hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone })
  }, [start, end, timeZone])
  return (
    <div className={`${styles.line} ${className}`} data-dashboard-line="" data-marked={marks.length > 0 || undefined}>
      <div ref={track} aria-hidden="true" data-line-entry className={styles.track} />
      {live && <i aria-hidden="true" className={styles.now} />}
      {marks.length > 0 && (
        <ol className={styles.marks} aria-label="Events in this window">
          {marks.map((mark) => {
            const words = `${mark.label}, ${clock.format(new Date(mark.timestamp))}`
            return (
              <li key={mark.key} data-tone={mark.tone} data-named={mark.named || undefined} data-side={mark.at < 0.12 ? "start" : mark.at > 0.8 ? "end" : undefined} style={{ left: `${mark.at * 100}%` }} title={words}>
                <i aria-hidden="true" />
                <span>{words}</span>
              </li>
            )
          })}
        </ol>
      )}
    </div>
  )
}
