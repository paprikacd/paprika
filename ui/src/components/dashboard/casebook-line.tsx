import type { CSSProperties } from "react"

import { LineEntry } from "@/components/dashboard/application-parts"
import { clock, curvesOf, day, evidenceKind, placeEvidence, type EvidenceCurve } from "@/components/dashboard/casebook-words"
import type { CasebookCaptureSnapshot, CasebookEvidenceItem } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

/** How far each label hangs below the one after it. */
const STEP = 34
/** The room for the saved curve over the line. */
const ABOVE = 96

const vars = (values: Record<string, string>) => values as CSSProperties

/** A stretch of time cut out and kept between two brackets, with its evidence where it was seen. */
export function CasebookLine({
  capture,
  selected,
  onSelect,
}: {
  capture: CasebookCaptureSnapshot
  selected: CasebookEvidenceItem | undefined
  onSelect: (evidenceId: string) => void
}) {
  const { windowStartUnixMs: start, windowEndExclusiveUnixMs: end } = capture
  const placed = placeEvidence(capture.items, start, end)
  const curves = curvesOf(selected, start, end)
  const depth = placed.length * STEP

  return (
    <section
      aria-label={`What was kept from ${clock(start)} to ${clock(end)}`}
      style={vars({ "--depth": `${depth}px`, "--above": `${ABOVE}px` })}
      className="mt-5 lg:-ml-2 lg:grid lg:grid-cols-[116px_minmax(0,1fr)_116px]"
    >
      <End className="lg:pl-2" time={clock(start)} word={day(start)} arrives />
      <div className="@container relative max-lg:py-4 lg:h-[calc(var(--above)+var(--depth)+30px)]">
        {/* The brackets, and the line through them. */}
        <i aria-hidden="true" className="absolute top-0 left-0 h-[194px] w-[22px] border-y-[5px] border-l-[5px] border-line max-lg:hidden" />
        <i aria-hidden="true" className="absolute top-0 right-0 h-[194px] w-[22px] border-y-[5px] border-r-[5px] border-line max-lg:hidden" />
        <i aria-hidden="true" className="absolute inset-x-0 top-(--above) h-[5px] bg-line max-lg:hidden" />
        {curves.length ? <Curves curves={curves} unit={selected?.units ?? ""} /> : null}
        <ol className="list-none">
          {placed.map(({ item, at }, index) => {
            const on = item === selected
            const drop = (placed.length - index) * STEP
            const back = at > 0.86
            return (
              <li
                key={item.evidenceId}
                style={vars({ "--x": `${at * 100}%`, "--drop": `${drop}px`, "--room": `calc(100cqw * ${1 - at} - 28px)` })}
                className="relative max-lg:border-b max-lg:border-rule lg:absolute lg:top-[calc(var(--above)-8px)] lg:left-(--x)"
              >
                <i
                  aria-hidden="true"
                  className={cn(
                    "absolute top-[10px] -left-[1.5px] h-(--drop) w-[3px] max-lg:hidden",
                    on ? "bg-line" : "bg-ahead",
                  )}
                />
                <i
                  aria-hidden="true"
                  className={cn(
                    "absolute size-[19px] rounded-full border-[5px] border-line max-lg:top-3 max-lg:left-0 lg:top-px lg:-left-[9.5px]",
                    on ? "bg-line" : "bg-background",
                  )}
                />
                <button
                  type="button"
                  aria-pressed={on}
                  onClick={() => onSelect(item.evidenceId)}
                  className={cn(
                    "flex cursor-pointer flex-wrap items-baseline gap-x-2.5 text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
                    "max-lg:min-h-11 max-lg:w-full max-lg:py-2 max-lg:pl-8",
                    "lg:absolute lg:top-[calc(var(--drop)-16px)] lg:w-max lg:max-w-(--room) lg:flex-nowrap lg:whitespace-nowrap",
                    back ? "lg:right-3 lg:max-w-[440px] lg:flex-row-reverse" : "lg:left-3",
                  )}
                >
                  <span className={cn("font-cond text-count leading-6 font-semibold", on && "underline decoration-2 underline-offset-4")}>
                    {evidenceKind(item.kind)}
                  </span>
                  <span className="min-w-0 text-note text-(--text-secondary) lg:truncate" title={item.summary || item.sourceQueryIdentity}>
                    {item.summary || item.unavailableReason || item.sourceQueryIdentity}
                  </span>
                </button>
              </li>
            )
          })}
        </ol>
      </div>
      <End className="lg:text-right" time={clock(end)} word={`captured ${clock(capture.capturedAtUnixMs)}`} after />
    </section>
  )
}

/** A time at either end. Before the bracket the line comes in, after it the time runs on unsaved. */
function End({ time, word, arrives, after, className }: { time: string; word: string; arrives?: boolean; after?: boolean; className?: string }) {
  return (
    <div className="max-lg:flex max-lg:items-baseline max-lg:gap-2.5">
      <p className={cn("font-cond text-[34px] leading-9 font-semibold tabular-nums lg:flex lg:h-(--above) lg:flex-col lg:justify-end lg:pb-1.5", className)}>{time}</p>
      {arrives ? <LineEntry className="h-[5px] bg-line max-lg:hidden" /> : null}
      {after ? <i aria-hidden="true" className="block h-[5px] bg-ahead max-lg:hidden" /> : null}
      <p className={cn("text-note text-(--text-secondary) lg:pt-2", className)}>{word}</p>
    </div>
  )
}

function Curves({ curves, unit }: { curves: readonly EvidenceCurve[]; unit: string }) {
  const values = curves.flatMap((curve) => curve.points.map((point) => point.value))
  const low = Math.min(...values)
  const high = Math.max(...values)
  const y = (value: number) => (high === low ? 24 : 44 - ((value - low) / (high - low)) * 40)
  const shown = curves.slice(0, 4)
  const last = (curve: EvidenceCurve) => curve.points[curve.points.length - 1].value
  const amount = (value: number) => `${value.toLocaleString(undefined, { maximumFractionDigits: 2 })}${unit && unit !== "—" ? ` ${unit}` : ""}`
  return (
    <figure className="absolute inset-x-[5px] top-0 h-(--above) max-lg:static max-lg:h-auto max-lg:pb-3">
      <figcaption className="px-7 pt-1 text-right text-note text-(--text-secondary) max-lg:px-0 max-lg:text-left">
        {shown.map((curve) => `${curve.name} at ${amount(last(curve))}`).join(", ")}
        {curves.length > shown.length ? `, and ${curves.length - shown.length} more` : ""}
      </figcaption>
      <svg aria-hidden="true" viewBox="0 0 1000 48" preserveAspectRatio="none" className="absolute inset-x-0 bottom-3 h-12 w-full max-lg:static">
        {[...shown].reverse().map((curve, index) => (
          <polyline
            key={curve.name}
            points={curve.points.map((point) => `${(point.at * 1000).toFixed(1)},${y(point.value).toFixed(1)}`).join(" ")}
            fill="none"
            stroke={index === shown.length - 1 ? "var(--route-line)" : "var(--ahead)"}
            strokeWidth="2"
            vectorEffect="non-scaling-stroke"
          />
        ))}
      </svg>
    </figure>
  )
}
