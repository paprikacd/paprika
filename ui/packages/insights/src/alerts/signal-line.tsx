import { useId, useRef, type CSSProperties } from "react"
import { compareAlertThreshold, type AlertOperator } from "../alerting"
import { useLineEntry } from "../page/page"
import { clock, withUnit } from "./alert-words"
import "../lazy-style-boundary.css?signal-line"
import styles from "./signal-line.module.css"

export interface SignalReading {
  timestampMs: number
  value: number | null
}

export interface SignalNote {
  id: string
  atMs: number
  text: string
}

const WIDTH = 1000
const PAD = 0.12

/** Where a reading sits, as a share of the plot's height from the top. The limit is always in view. */
function scale(readings: readonly SignalReading[], limits: readonly number[]) {
  const values = [...readings.flatMap((r) => (r.value === null ? [] : [r.value])), ...limits]
  const low = Math.min(...values)
  const high = Math.max(...values)
  const span = high - low || Math.max(Math.abs(high) * 0.2, 1)
  return (value: number) => PAD + (1 - (value - low) / span) * (1 - PAD * 2)
}

/** Runs of readings with nothing missing between them, so a gap stays a gap. */
function runs(readings: readonly SignalReading[]): { timestampMs: number; value: number }[][] {
  const out: { timestampMs: number; value: number }[][] = []
  let open: { timestampMs: number; value: number }[] = []
  for (const { timestampMs, value } of readings) {
    if (value !== null) open.push({ timestampMs, value })
    else if (open.length) {
      out.push(open)
      open = []
    }
  }
  if (open.length) out.push(open)
  return out
}

/**
 * One signal against its limit. What is past the limit is filled. With `entry` the signal is the page's own drawing, so
 * the console's line arrives at its first reading.
 */
export function SignalLine({
  readings,
  limit,
  savedLimit,
  operator,
  unit,
  label,
  notes = [],
  height = 220,
  entry = false,
  live = false,
}: {
  readings: readonly SignalReading[]
  limit: number
  /** The limit the saved rule has, when `limit` is a draft. */
  savedLimit?: number
  operator: AlertOperator
  unit?: string
  label: string
  notes?: readonly SignalNote[]
  height?: number
  entry?: boolean
  /** Marks the last reading as the one that is live and past the limit. */
  live?: boolean
}) {
  const clip = useId()
  const first = useRef<HTMLSpanElement>(null)
  const none = useRef<HTMLSpanElement>(null)
  useLineEntry(entry ? first : none)
  const lines = runs(readings)
  if (lines.flat().length < 2) return null

  const top = scale(readings, savedLimit === undefined ? [limit] : [limit, savedLimit])
  const from = readings[0]!.timestampMs
  const to = readings[readings.length - 1]!.timestampMs
  const across = (at: number) => (at - from) / Math.max(1, to - from)
  const x = (at: number) => (across(at) * WIDTH).toFixed(1)
  const y = (value: number) => (top(value) * height).toFixed(1)
  const upper = operator.startsWith(">")
  const limitY = top(limit) * height
  const opening = lines[0]![0]!
  const latest = lines[lines.length - 1]!.at(-1)!
  const past = compareAlertThreshold(latest.value, operator, limit)

  return (
    <figure className={styles.figure}>
      <div className={styles.plot} style={{ height }} data-main={entry || undefined}>
        <svg viewBox={`0 0 ${WIDTH} ${height}`} preserveAspectRatio="none" role="img" aria-label={label}>
          <clipPath id={clip}>
            <rect x="0" width={WIDTH} y={upper ? 0 : limitY} height={upper ? limitY : height - limitY} />
          </clipPath>
          {lines.map((line) => {
            const path = line.map((p, i) => `${i ? "L" : "M"}${x(p.timestampMs)} ${y(p.value)}`).join("")
            return (
              <g key={line[0]!.timestampMs}>
                <path
                  className={styles.past}
                  clipPath={`url(#${clip})`}
                  d={`${path}L${x(line.at(-1)!.timestampMs)} ${limitY.toFixed(1)}L${x(line[0]!.timestampMs)} ${limitY.toFixed(1)}Z`}
                />
                <path className={styles.line} strokeWidth={entry ? 5 : 2} vectorEffect="non-scaling-stroke" d={path} />
              </g>
            )
          })}
          {savedLimit !== undefined && savedLimit !== limit ? (
            <line className={styles.saved} vectorEffect="non-scaling-stroke" x1="0" x2={WIDTH} y1={y(savedLimit)} y2={y(savedLimit)} />
          ) : null}
          <line className={styles.limit} vectorEffect="non-scaling-stroke" x1="0" x2={WIDTH} y1={limitY} y2={limitY} />
          {notes.map((note) => (
            <line key={note.id} className={styles.note} vectorEffect="non-scaling-stroke" x1={x(note.atMs)} x2={x(note.atMs)} y1="0" y2={height} />
          ))}
        </svg>
        {entry ? <span ref={first} aria-hidden="true" data-line-entry className={styles.entry} style={{ top: `${top(opening.value) * 100}%` }} /> : null}
        <span className={styles.limitWord} style={{ top: `${top(limit) * 100}%` }}>
          Limit, {withUnit(limit, unit)}
        </span>
        {savedLimit !== undefined && savedLimit !== limit ? (
          <span className={`${styles.limitWord} ${styles.savedWord}`} style={{ top: `${top(savedLimit) * 100}%` }}>
            Now, {withUnit(savedLimit, unit)}
          </span>
        ) : null}
        <span
          aria-hidden="true"
          className={styles.end}
          data-live={(live && past) || undefined}
          style={{ left: `${across(latest.timestampMs) * 100}%`, top: `${top(latest.value) * 100}%` }}
        />
        {notes.map((note, index) => (
          <span
            key={note.id}
            className={styles.noteWord}
            data-left={across(note.atMs) > 0.6 || undefined}
            style={{ "--at": `${across(note.atMs) * 100}%`, bottom: `${(index % 4) * 22}px` } as CSSProperties}
          >
            <b>{clock(note.atMs)}</b> {note.text}
          </span>
        ))}
      </div>
      <figcaption className={styles.times} aria-hidden="true">
        <span>{clock(from)}</span>
        <span>{clock((from + to) / 2)}</span>
        <span>{clock(to)}</span>
      </figcaption>
    </figure>
  )
}
