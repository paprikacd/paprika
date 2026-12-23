import { clock } from "../alerts/alert-words"
import "../lazy-style-boundary.css?plain-line"
import styles from "./plain-line.module.css"

export interface PlainReading {
  timestampMs: number
  value: number | null
}

const WIDTH = 1000
const short = (value: number) => value.toLocaleString("en-US", { maximumFractionDigits: Math.abs(value) >= 100 ? 0 : 2 })

/** The readings as one path, lifted wherever one did not come. */
function trace(readings: readonly PlainReading[], x: (at: number) => string, y: (value: number) => string): string {
  let path = ""
  let open = false
  for (const { timestampMs, value } of readings) {
    if (value !== null) path += `${open ? "L" : "M"}${x(timestampMs)} ${y(value)}`
    open = value !== null
  }
  return path
}

/** One signal over time with its own highest and lowest written on it. Readings that did not come leave a gap. */
export function PlainLine({
  readings,
  label,
  unit = "",
  height = 220,
  zero = false,
  marks = [],
}: {
  readings: readonly PlainReading[]
  label: string
  unit?: string
  height?: number
  /** Starts the scale at zero. */
  zero?: boolean
  /** Moments to draw across it. */
  marks?: readonly number[]
}) {
  const known = readings.flatMap((reading) => (reading.value === null ? [] : [reading.value]))
  if (known.length < 2) return null
  const high = Math.max(...known)
  const low = zero ? Math.min(0, ...known) : Math.min(...known)
  const from = readings[0]!.timestampMs
  const to = readings.at(-1)!.timestampMs
  const x = (at: number) => (((at - from) / Math.max(1, to - from)) * WIDTH).toFixed(1)
  const y = (value: number) => (8 + (1 - (value - low) / (high - low || 1)) * (height - 16)).toFixed(1)
  const path = trace(readings, x, y)
  const latest = readings.findLast((reading) => reading.value !== null)!

  return (
    <figure className={styles.figure}>
      <div className={styles.plot} style={{ height }}>
        <svg viewBox={`0 0 ${WIDTH} ${height}`} preserveAspectRatio="none" role="img" aria-label={label}>
          {marks
            .filter((at) => at >= from && at <= to)
            .map((at, index) => (
              <line key={`${at}-${index}`} className={styles.mark} vectorEffect="non-scaling-stroke" x1={x(at)} x2={x(at)} y1="0" y2={height} />
            ))}
          <path className={styles.line} vectorEffect="non-scaling-stroke" d={path} />
        </svg>
        <span className={styles.high}>
          {short(high)}
          {unit}
        </span>
        <span className={styles.low}>
          {short(low)}
          {unit}
        </span>
        <span aria-hidden="true" className={styles.end} style={{ top: `${(Number(y(latest.value!)) / height) * 100}%`, left: `${Number(x(latest.timestampMs)) / 10}%` }} />
      </div>
      <figcaption className={styles.times} aria-hidden="true">
        <span>{clock(from)}</span>
        <span>{clock((from + to) / 2)}</span>
        <span>{clock(to)}</span>
      </figcaption>
    </figure>
  )
}
