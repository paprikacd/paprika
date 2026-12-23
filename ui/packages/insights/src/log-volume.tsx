import { useMemo, useRef } from "react"
import type { LogHistogramBucket } from "./log-explorer"
import { useLineEntry } from "./page/page"
import "./lazy-style-boundary.css?log-explorer-view"
import styles from "./log-explorer-view.module.css"

const WIDTH = 1000
const HEIGHT = 120
/** The middle of the track the line runs in on. */
const BASE = HEIGHT - 2.5

/**
 * How many lines came in over time. The console's line runs into it and becomes the count of every line; errors are
 * drawn over it. Clicking goes to a moment; the list's Earlier and Later do the same from the keyboard.
 */
export function LogVolume({
  buckets,
  label,
  onlyErrors,
  cursorMs,
  live,
  clock,
  onPick,
}: {
  buckets: readonly LogHistogramBucket[]
  /** What the ink line counts, such as "All lines". */
  label: string
  onlyErrors: boolean
  cursorMs?: number
  live: boolean
  clock: (timestampMs: number) => string
  onPick: (timestampMs: number) => void
}) {
  const entry = useRef<HTMLElement>(null)
  useLineEntry(entry)
  const startMs = buckets[0].startMs
  const endMs = buckets[buckets.length - 1].endMs
  const span = Math.max(1, endMs - startMs)
  const { line, errors, total, errorTotal } = useMemo(() => {
    const max = Math.max(1, ...buckets.map((bucket) => bucket.total))
    const points = (count: (bucket: LogHistogramBucket) => number) =>
      buckets
        .map((bucket, index) => {
          const x = ((index + 0.5) / buckets.length) * WIDTH
          return `L${x.toFixed(1)} ${(BASE - (count(bucket) / max) * (BASE - 8)).toFixed(1)}`
        })
        .join("")
    return {
      line: points((bucket) => bucket.total),
      errors: points((bucket) => bucket.error),
      total: buckets.reduce((sum, bucket) => sum + bucket.total, 0),
      errorTotal: buckets.reduce((sum, bucket) => sum + bucket.error, 0),
    }
  }, [buckets])
  const cursor = cursorMs === undefined ? undefined : Math.min(1, Math.max(0, (cursorMs - startMs) / span))

  return (
    <div className={styles.volume}>
      <div
        className={styles.plot}
        onClick={(event) => {
          const box = event.currentTarget.getBoundingClientRect()
          if (box.width) onPick(startMs + Math.min(1, Math.max(0, (event.clientX - box.left) / box.width)) * span)
        }}
      >
        <i ref={entry} aria-hidden="true" data-line-entry className={styles.entry} />
        <svg
          viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
          preserveAspectRatio="none"
          role="img"
          aria-label={`Log volume over time: ${total} lines, ${errorTotal} errors`}
        >
          <path d={`M0 ${HEIGHT}V${BASE}${line}V${HEIGHT}Z`} className={styles.ground} />
          <path d={`M0 ${HEIGHT}V${BASE}${errors}L${WIDTH} ${BASE}V${HEIGHT}Z`} className={styles.errors} />
          <path d={onlyErrors ? `M0 ${BASE}H${WIDTH}` : `M0 ${BASE}H8${line}`} className={styles.line} />
        </svg>
        {cursor === undefined || cursorMs === undefined ? null : (
          <>
            <i aria-hidden="true" className={styles.cursor} style={{ left: `${cursor * 100}%` }} />
            <span className={styles.cursorTime} data-before={cursor > 0.85 || undefined} style={{ left: `${cursor * 100}%` }}>
              {clock(cursorMs)}
            </span>
          </>
        )}
        {live ? <i aria-hidden="true" className={styles.live} /> : null}
      </div>
      {onlyErrors ? null : <span className={styles.volumeLabel}>{label}</span>}
      <span className={`${styles.volumeLabel} ${styles.errorLabel}`}>Errors</span>
      <div className={styles.ticks} aria-hidden="true">
        {[0, 0.25, 0.5, 0.75, 1].map((at) => (
          <span key={at}>{clock(startMs + at * span)}</span>
        ))}
      </div>
    </div>
  )
}
