import { useId, type KeyboardEvent, type MouseEvent, type RefObject } from "react"
import {
  formatErrorRatioPct,
  formatInvestigationTime,
  formatLatencyMs,
  type InvestigationReading,
  type PlotSegmentPoint,
  type ServiceInvestigationModel,
} from "../service-investigation-data"
import { LineStart } from "./bench"
import "../lazy-style-boundary.css?service-tracks"
import styles from "./service-tracks.module.css"

const WIDTH = 1000

interface Track {
  id: "latency" | "requests" | "failures"
  top: number
  height: number
  max: (model: ServiceInvestigationModel) => number
  lines: { id: string; label: string; segments: (model: ServiceInvestigationModel) => PlotSegmentPoint[][]; value: (reading: InvestigationReading) => number | null }[]
}

/** Three tracks under one line, on one clock. `top` and `height` are the plot's own, under its words. */
const TRACKS: Track[] = [
  {
    id: "latency",
    top: 66,
    height: 104,
    max: (model) => model.domains.latencyMaxMs,
    lines: [
      { id: "p99", label: "slowest 1%", segments: (model) => model.segments.p99, value: (reading) => reading.p99Ms },
      { id: "p95", label: "slowest 5%", segments: (model) => model.segments.p95, value: (reading) => reading.p95Ms },
      { id: "p50", label: "half", segments: (model) => model.segments.p50, value: (reading) => reading.p50Ms },
    ],
  },
  {
    id: "requests",
    top: 218,
    height: 34,
    max: (model) => model.domains.requestsMax,
    lines: [{ id: "requests", label: "", segments: (model) => model.segments.requests, value: (reading) => reading.requestsPerSec }],
  },
  {
    id: "failures",
    top: 300,
    height: 34,
    max: (model) => model.domains.errorRatioMaxPct,
    lines: [{ id: "failures", label: "", segments: (model) => model.segments.errorRatio, value: (reading) => reading.errorRatioPct }],
  },
]
const HEIGHT = 342
const RULES = [182, 264, 341]

const perSecond = (value: number | null) => (value === null ? "No reading" : Math.round(value).toLocaleString("en-US"))
const orNone = (value: number | null, text: string) => (value === null ? "No reading" : text)

export function ServiceTracks({
  model,
  shown,
  atMs,
  selectedMs,
  label,
  plotRef,
  onHover,
  onSelect,
  onKeyDown,
}: {
  model: ServiceInvestigationModel
  /** The reading whose figures are written on the tracks. */
  shown: InvestigationReading | null
  atMs: number | null
  selectedMs: number | null
  label: string
  plotRef: RefObject<SVGSVGElement | null>
  onHover: (timestampMs: number | null) => void
  onSelect: (timestampMs: number) => void
  onKeyDown: (event: KeyboardEvent<SVGSVGElement>) => void
}) {
  const hatch = useId().replace(/:/g, "")
  const span = Math.max(1, model.rangeEndMs - model.rangeStartMs)
  const x = (at: number) => (Math.min(1, Math.max(0, (at - model.rangeStartMs) / span)) * WIDTH).toFixed(1)
  const time = (at: number) => formatInvestigationTime(at, model.timeZone)
  const selectedLeft = selectedMs === null ? null : `${Number(x(selectedMs)) / 10}%`

  const nearest = (event: MouseEvent<SVGSVGElement>): number | null => {
    const box = event.currentTarget.getBoundingClientRect()
    const target = model.rangeStartMs + (box.width > 0 ? (event.clientX - box.left) / box.width : 0) * span
    const best = model.grid.reduce<InvestigationReading | null>(
      (found, row) => (!found || Math.abs(row.timestampMs - target) < Math.abs(found.timestampMs - target) ? row : found),
      null,
    )
    return best?.timestampMs ?? null
  }

  return (
    <div className={styles.tracks}>
      <div className={styles.line}>
        <LineStart top="50%" />
        {selectedLeft ? (
          <>
            <span className={styles.point} style={{ left: selectedLeft }} />
            <b style={{ left: selectedLeft }}>{time(selectedMs!)}</b>
          </>
        ) : null}
      </div>
      <div className={styles.plot} style={{ height: HEIGHT }}>
        <svg
          ref={plotRef}
          viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
          preserveAspectRatio="none"
          role="group"
          tabIndex={0}
          aria-label={label}
          onMouseMove={(event) => onHover(nearest(event))}
          onMouseLeave={() => onHover(null)}
          onClick={(event) => {
            const at = nearest(event)
            if (at !== null) onSelect(at)
          }}
          onKeyDown={onKeyDown}
        >
          <defs>
            <pattern id={hatch} width="7" height="7" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
              <line x1="0" x2="0" y1="0" y2="7" className={styles.hatch} />
            </pattern>
          </defs>
          {TRACKS.map((track, index) => {
            const max = Math.max(track.max(model), 1e-6)
            const y = (value: number) => (track.top + (1 - Math.min(1, Math.max(0, value / max))) * track.height).toFixed(1)
            return (
              <g key={track.id}>
                {model.metricCoverage.missingIntervals.map((gap) => {
                  const from = Number(x(gap.startMs - model.stepMs / 2))
                  return (
                    <rect
                      key={gap.startMs}
                      data-testid="missing-sample-band"
                      x={from}
                      y={track.top - 4}
                      width={Math.max(4, Number(x(gap.endMs + model.stepMs / 2)) - from)}
                      height={track.height + 8}
                      fill={`url(#${hatch})`}
                    />
                  )
                })}
                {track.lines.map((line) =>
                  line.segments(model).map((points) => (
                    <path
                      key={`${line.id}-${points[0]?.timestampMs}`}
                      className={styles.reading}
                      data-line={line.id}
                      vectorEffect="non-scaling-stroke"
                      d={points.map((point, i) => `${i ? "L" : "M"}${x(point.timestampMs)} ${y(point.value)}`).join("")}
                    />
                  )),
                )}
                <line className={styles.rule} vectorEffect="non-scaling-stroke" x1="0" x2={WIDTH} y1={RULES[index]} y2={RULES[index]} />
              </g>
            )
          })}
          {model.annotations.map((note) => (
            <line key={note.id} className={styles.event} vectorEffect="non-scaling-stroke" x1={x(note.timestampMs)} x2={x(note.timestampMs)} y1="0" y2={HEIGHT} />
          ))}
          {atMs !== null && atMs !== selectedMs ? (
            <line className={styles.hover} vectorEffect="non-scaling-stroke" x1={x(atMs)} x2={x(atMs)} y1="0" y2={HEIGHT} />
          ) : null}
          {selectedMs !== null ? <line className={styles.cut} vectorEffect="non-scaling-stroke" x1={x(selectedMs)} x2={x(selectedMs)} y1="0" y2={HEIGHT} /> : null}
        </svg>
        <div className={styles.words}>
          <p style={{ top: 10 }}>
            <b>{orNone(shown?.p95Ms ?? null, formatLatencyMs(shown?.p95Ms ?? null))}</b>
            <span>
              for the slowest 5%. Half took {formatLatencyMs(shown?.p50Ms ?? null)}, the slowest 1% {formatLatencyMs(shown?.p99Ms ?? null)}
            </span>
          </p>
          <p style={{ top: 188 }} data-small>
            <b>{perSecond(shown?.requestsPerSec ?? null)}</b>
            <span>requests a second</span>
          </p>
          <p style={{ top: 270 }} data-small>
            <b>{orNone(shown?.errorRatioPct ?? null, formatErrorRatioPct(shown?.errorRatioPct ?? null))}</b>
            <span>failing</span>
          </p>
          {model.annotations.map((note) => (
            <span
              key={note.id}
              className={styles.note}
              data-testid={`annotation-${note.id}`}
              data-left={Number(x(note.timestampMs)) > 700 || undefined}
              style={{ left: `${Number(x(note.timestampMs)) / 10}%` }}
              title={note.detail}
            >
              {note.label}
            </span>
          ))}
        </div>
        {model.latest ? (
          <div className={styles.names} aria-hidden="true">
            {TRACKS[0]!.lines.map((line) => {
              const value = line.value(model.latest!)
              if (value === null) return null
              const track = TRACKS[0]!
              return (
                <span key={line.id} style={{ top: track.top + (1 - value / Math.max(track.max(model), 1e-6)) * track.height }}>
                  {line.label}
                </span>
              )
            })}
          </div>
        ) : null}
      </div>
      <div className={styles.times} aria-hidden="true">
        {[0, 0.25, 0.5, 0.75, 1].map((share) => (
          <span key={share}>{time(model.rangeStartMs + share * span)}</span>
        ))}
      </div>
    </div>
  )
}
