"use client"

import { useMemo, useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Station, type StationState } from "@/components/line/station"
import { cn } from "@/lib/utils"

import { layoutFlow, type FlowNode } from "./flow-layout"

export interface FlowStop extends FlowNode {
  state: StationState
  /** The state in words, for the button's name. */
  stateLabel: string
  /** A short fact under the stop. */
  note?: string
}

/** "deploy, Failed, 9m 48s", without saying the state twice. */
function stopName({ label, stateLabel, note = "" }: FlowStop): string {
  const said = note.toLowerCase().includes(stateLabel.toLowerCase())
  return [label, said ? "" : stateLabel, note].filter(Boolean).join(", ")
}

/** How a piece of track is known: seen, only written down, or a guess. */
export type FlowTie = "solid" | "dashed" | "dotted"

const TIE_ORDER: readonly FlowTie[] = ["dotted", "dashed", "solid"]

const TIE_DASH: Record<FlowTie, string | undefined> = {
  solid: undefined,
  dashed: "12 7",
  dotted: "0.1 9",
}

/** The line has been there. */
function reached(state: StationState): boolean {
  return state !== "next"
}

/** "lint and test", or how many when that would be a list. */
function before(names: readonly string[]): string {
  return names.length > 3 ? `${names.length} others` : [...new Set(names)].join(" and ")
}

/** The first piece of track, where the line from the menu arrives. */
function Entry({ y }: { y: number }) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  return (
    <div
      ref={ref}
      aria-hidden="true"
      data-line-entry
      className="absolute left-0 h-[5px] w-2 bg-line max-sm:hidden"
      style={{ top: y - 2.5 }}
    />
  )
}

/**
 * A flow drawn as the page's line: solid as far as it got, hollow for what is
 * ahead, with a stop to press for each step. It stretches to the page and
 * scrolls on its own when the flow is longer than that. On a small screen the
 * same stops run down the page.
 */
export function FlowTrack({
  stops,
  selected,
  onSelect,
  label,
  entry = true,
  tieOf,
  className,
  ...props
}: {
  stops: readonly FlowStop[]
  selected: string | null
  onSelect: (id: string) => void
  label: string
  /** Off for a flow further down, which does not take the line from the menu. */
  entry?: boolean
  /**
   * For a drawing of what is tied to what, where nothing runs along the line:
   * how each tie is known. `from` is null for the piece that leads in.
   */
  tieOf?: (from: string | null, to: string) => FlowTie
  className?: string
} & Omit<React.ComponentProps<"div">, "onSelect">) {
  // Only the shape of the flow moves the drawing; time and state do not.
  const shape = JSON.stringify(stops.map((stop) => [stop.id, stop.label, stop.after]))
  const placed = useMemo(
    () =>
      layoutFlow(
        (JSON.parse(shape) as [string, string, string[]][]).map(([id, name, after]) => ({
          id,
          label: name,
          after,
        })),
      ),
    [shape],
  )

  const byId = new Map(stops.map((stop) => [stop.id, stop]))
  const lines = [
    ...(entry || placed.entries.length > 1 ? placed.entries : []).map((way) => ({
      key: `>${way.to}`,
      from: null,
      ...way,
    })),
    ...placed.links.map((link) => ({ key: `${link.from}>${link.to}`, ...link })),
  ].map((line) => ({
    ...line,
    solid: tieOf !== undefined || reached(byId.get(line.to)?.state ?? "next"),
    tie: tieOf?.(line.from, line.to) ?? "solid",
  }))

  return (
    <div
      role="group"
      aria-label={label}
      className={cn("max-h-[560px] overflow-auto max-sm:max-h-none max-sm:overflow-visible lg:-ml-2", className)}
      {...props}
    >
      <div
        className="relative max-sm:h-auto! max-sm:min-w-0!"
        style={{ minWidth: placed.width, height: placed.height }}
      >
        {entry ? <Entry y={placed.entryY} /> : null}
        <svg
          aria-hidden="true"
          className="absolute inset-0 size-full max-sm:hidden"
          viewBox={`0 0 ${placed.width || 1} ${placed.height || 1}`}
          preserveAspectRatio="none"
          fill="none"
        >
          {lines
            .filter((line) => !line.solid)
            .map((line) => (
              <g key={line.key} data-flow-link="ahead">
                <path d={line.path} className="stroke-line" strokeWidth={5} vectorEffect="non-scaling-stroke" />
                <path d={line.path} className="stroke-background" strokeWidth={2.5} vectorEffect="non-scaling-stroke" />
              </g>
            ))}
          {lines
            .filter((line) => line.solid)
            // A surer tie goes on top where two share a piece of track.
            .sort((a, b) => TIE_ORDER.indexOf(a.tie) - TIE_ORDER.indexOf(b.tie))
            .map((line) => (
              <path
                key={line.key}
                data-flow-link="done"
                d={line.path}
                className={line.tie === "dotted" ? "stroke-ahead" : "stroke-line"}
                strokeWidth={line.tie === "dashed" ? 3 : 5}
                strokeDasharray={TIE_DASH[line.tie]}
                strokeLinecap={line.tie === "dotted" ? "round" : undefined}
                vectorEffect="non-scaling-stroke"
              />
            ))}
        </svg>
        {placed.stops.map((place, index) => {
          const stop = byId.get(place.id)
          if (!stop) return null
          const on = selected === stop.id
          const last = index === placed.stops.length - 1
          // Down the page there are no lanes, so a branch says where it comes from.
          const previous = placed.stops[index - 1]?.id
          const branch =
            stop.after.length > 1 || (stop.after.length === 1 && stop.after[0] !== previous)
              ? `after ${before(stop.after.map((id) => byId.get(id)?.label ?? id))}`
              : ""
          return (
            <button
              key={stop.id}
              type="button"
              title={stop.label}
              aria-label={stopName(stop)}
              aria-pressed={on}
              onClick={() => onSelect(stop.id)}
              style={{
                left: `${(place.x / placed.width) * 100}%`,
                top: place.y - 46,
                width: `${(place.width / placed.width) * 100}%`,
              }}
              className={cn(
                "group absolute h-[84px] cursor-pointer rounded-[2px] text-left focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
                "max-sm:relative! max-sm:top-0! max-sm:left-0! max-sm:flex max-sm:h-auto max-sm:flex-col max-sm:min-h-[62px] max-sm:w-full! max-sm:pb-3 max-sm:pl-[38px]",
                !last &&
                  "max-sm:before:absolute max-sm:before:top-3 max-sm:before:bottom-[-12px] max-sm:before:left-[6.5px] max-sm:before:w-[5px] max-sm:before:bg-line",
              )}
            >
              <span
                className={cn(
                  "absolute top-0.5 left-0 block max-w-full truncate pb-2 font-cond text-[22px] leading-[26px] font-semibold group-hover:underline max-sm:static max-sm:pb-0 max-sm:text-[20px]",
                  stop.state === "next" ? "text-muted-foreground" : "text-foreground",
                  on && "underline decoration-[3px]",
                  on && (stop.state === "live" ? "underline-offset-1" : "underline-offset-4"),
                )}
              >
                {stop.label}
              </span>
              <Station
                state={stop.state}
                className={cn(
                  "absolute! top-[37px] left-0 max-sm:top-1",
                  stop.state === "live" && "top-[34px] left-[-3px] size-6 max-sm:top-0.5",
                )}
              />
              <span className="absolute top-[64px] left-0 block max-w-full truncate text-note leading-[18px] text-(--text-secondary) max-sm:static">
                {stop.note}
                {branch ? (
                  <span className="sm:hidden">
                    {stop.note ? ", " : ""}
                    {branch}
                  </span>
                ) : null}
              </span>
            </button>
          )
        })}
      </div>
    </div>
  )
}
