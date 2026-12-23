"use client"

import { useMemo, useRef, useState } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Station } from "@/components/line/station"
import { cn } from "@/lib/utils"

import { flowRanks } from "./flow-layout"
import { outlinePipelineYaml, type OutlineStep } from "./pipeline-yaml-outline"

const LINE = 20
const TOP = 12
const LANE = 40
const BEND = 36
/** Where the line comes down beside the code, from the left of its column. */
const TRACK = 14

interface Stop extends OutlineStep {
  wave: number
  lane: number
  together: boolean
}

/** One lane per step that runs at the same time, the first of them on the main line. */
function placeSteps(steps: readonly OutlineStep[]): Stop[] {
  const ranks = flowRanks(
    steps.map((step) => ({ id: step.name, label: step.name, after: step.after })),
  )
  const inWave = new Map<number, number>()
  const placed = steps.map((step) => {
    const wave = ranks.get(step.name) ?? 0
    const lane = inWave.get(wave) ?? 0
    inWave.set(wave, lane + 1)
    return { ...step, wave: wave + 1, lane: Math.min(lane, 3), together: false }
  })
  return placed.map((step) => ({ ...step, together: (inWave.get(step.wave - 1) ?? 0) > 1 }))
}

const middle = (line: number) => TOP + line * LINE + LINE / 2

function linkPath(from: Stop, to: Stop): string {
  const x1 = TRACK + from.lane * LANE
  const x2 = TRACK + to.lane * LANE
  const y1 = middle(from.line)
  const y2 = middle(to.line)
  if (x1 === x2) return `M${x1} ${y1}V${y2}`
  const down = y2 > y1 ? 1 : -1
  const bend = Math.min(BEND, Math.abs(y2 - y1)) * down
  // Leave the main line at once, and come back to it at the last moment.
  return x2 > x1
    ? `M${x1} ${y1}C${x1} ${y1 + bend / 2} ${x2} ${y1 + bend / 2} ${x2} ${y1 + bend}V${y2}`
    : `M${x1} ${y1}V${y2 - bend}C${x1} ${y2 - bend / 2} ${x2} ${y2 - bend / 2} ${x2} ${y2}`
}

/** The manifest, with its steps drawn beside the lines that make them. */
export function PipelineYamlSource({
  value,
  onChange,
}: {
  value: string
  onChange: (value: string) => void
}) {
  const entryRef = useRef<HTMLDivElement>(null)
  const textRef = useRef<HTMLTextAreaElement>(null)
  useLineEntry(entryRef)
  const [caretLine, setCaretLine] = useState(-1)

  const count = value.split("\n").length
  const stops = useMemo(() => placeSteps(outlinePipelineYaml(value)), [value])
  const byName = new Map(stops.map((stop) => [stop.name, stop]))
  const current = stops.find((stop) => caretLine >= stop.line && caretLine <= stop.lastLine)
  const lanes = Math.max(0, ...stops.map((stop) => stop.lane)) + 1
  const last = stops.length > 0 ? middle(Math.max(...stops.map((stop) => stop.line))) : 0

  const readCaret = () => {
    const at = textRef.current?.selectionStart ?? 0
    setCaretLine(value.slice(0, at).split("\n").length - 1)
  }
  const goTo = (stop: Stop) => {
    const at = value.split("\n").slice(0, stop.line).join("\n").length + (stop.line > 0 ? 1 : 0)
    textRef.current?.focus()
    textRef.current?.setSelectionRange(at, at)
    setCaretLine(stop.line)
  }

  return (
    <div>
      <div className="flex lg:-ml-2">
        <div
          ref={entryRef}
          aria-hidden="true"
          data-line-entry
          className="h-[5px] flex-1 bg-line"
        />
        <svg
          aria-hidden="true"
          width={200}
          height={20}
          fill="none"
          className="-mb-5 hidden flex-none overflow-visible lg:block"
        >
          <path d={`M0 2.5Q${TRACK} 2.5 ${TRACK} 18V24`} className="stroke-line" strokeWidth={5} />
        </svg>
      </div>
      <div className="flex max-h-[max(480px,calc(100dvh-260px))] overflow-y-auto max-lg:max-h-none">
        <div className="relative min-w-0 flex-1" style={{ height: TOP + count * LINE + 24 }}>
          {current ? (
            <i
              aria-hidden="true"
              className="absolute inset-x-0 bg-selected"
              style={{
                top: TOP + current.line * LINE,
                height: (current.lastLine - current.line + 1) * LINE,
              }}
            />
          ) : null}
          <div
            aria-hidden="true"
            className="absolute top-3 left-0 w-7 text-right font-mono text-meta leading-5 text-muted-foreground select-none"
          >
            {Array.from({ length: count }, (_, index) => (
              <div key={index}>{index + 1}</div>
            ))}
          </div>
          <textarea
            ref={textRef}
            aria-label="The pipeline as YAML"
            value={value}
            onChange={(event) => onChange(event.target.value)}
            onSelect={readCaret}
            onBlur={() => setCaretLine(-1)}
            spellCheck={false}
            wrap="off"
            className="absolute inset-y-0 right-0 left-10 resize-none overflow-x-auto overflow-y-hidden border-0 bg-transparent py-3 font-mono text-note leading-5 whitespace-pre text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
          />
        </div>
        <div className="relative hidden w-[200px] flex-none lg:block">
          <svg
            aria-hidden="true"
            className="absolute top-0 left-0 overflow-visible"
            width={200}
            height={Math.max(last, 24)}
            fill="none"
          >
            {stops[0] ? (
              <path
                d={`M${TRACK} 0V${middle(stops[0].line)}`}
                className="stroke-line"
                strokeWidth={5}
              />
            ) : (
              <path d={`M${TRACK} 0V24`} className="stroke-line" strokeWidth={5} />
            )}
            {stops.flatMap((stop) =>
              stop.after.flatMap((name) => {
                const from = byName.get(name)
                return from
                  ? [
                      <path
                        key={`${name}>${stop.name}`}
                        d={linkPath(from, stop)}
                        className="stroke-line"
                        strokeWidth={5}
                      />,
                    ]
                  : []
              }),
            )}
          </svg>
          {stops.map((stop) => {
            const on = current?.name === stop.name
            return (
              <button
                key={`${stop.name}-${stop.line}`}
                type="button"
                title={stop.name}
                onClick={() => goTo(stop)}
                className="group absolute right-0 left-0 h-9 cursor-pointer text-left"
                style={{ top: middle(stop.line) - 11 }}
              >
                <span className="absolute top-[2px]" style={{ left: TRACK - 9 + stop.lane * LANE }}>
                  <Station state="done" className={on ? "-m-[3px] size-6" : undefined} />
                </span>
                <span
                  className="absolute right-0 block"
                  style={{ left: TRACK + 20 + (lanes - 1) * LANE }}
                >
                  <b
                    className={cn(
                      "block truncate font-cond text-[18px] leading-[22px] font-semibold group-hover:underline",
                      on && "underline decoration-[3px] underline-offset-4",
                    )}
                  >
                    {stop.name}
                  </b>
                  <span className="block truncate text-note leading-4 text-muted-foreground">
                    wave {stop.wave}
                    {stop.together ? ", side by side" : ""}
                  </span>
                </span>
              </button>
            )
          })}
        </div>
      </div>
    </div>
  )
}
