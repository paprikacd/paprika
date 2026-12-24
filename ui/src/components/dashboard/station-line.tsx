"use client"

import { useRef, type ReactNode } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Station, type StationState } from "@/components/line/station"
import { cn } from "@/lib/utils"

/** The track after a stop: laid, still to come, or cut. */
export type TrackState = "done" | "ahead" | "cut"

export interface LineStop {
  key: string
  name: string
  state: StationState
  /** What the track does between this stop and the next. */
  track?: TrackState
  /** Under the stop: what it is, then how it stands. */
  lines: ReactNode
  /** Where the line goes, set larger and quieter than the stops on it. */
  end?: boolean
  selected?: boolean
  onSelect?: () => void
}

const TRACK: Record<TrackState, string> = {
  done: "sm:h-[5px] sm:bg-line max-sm:w-[5px] max-sm:bg-line",
  ahead:
    "bg-background border-line sm:h-[5px] sm:border-y-[1.25px] max-sm:w-[5px] max-sm:border-x-[1.25px]",
  cut: "border-ahead border-dotted sm:h-0 sm:border-t-[5px] max-sm:w-0 max-sm:border-l-[5px]",
}

/**
 * A page's line with its stops on it. It takes the line from the menu. More
 * stops than fit scroll inside the drawing; on a phone the line runs down.
 */
export function StationLine({
  label,
  stops,
  className,
}: {
  label: string
  stops: readonly LineStop[]
  className?: string
}) {
  const entryRef = useRef<HTMLDivElement>(null)
  useLineEntry(entryRef)
  return (
    <div className={cn("overflow-x-auto [scrollbar-width:thin] lg:-ml-2", className)}>
      <ol
        aria-label={label}
        className="grid max-sm:block"
        style={{
          gridTemplateColumns: stops
            .map((stop) => `minmax(118px, ${stop.end ? "1.1fr" : "1fr"})`)
            .join(" "),
        }}
      >
        {stops.map((stop, index) => (
          <Stop
            key={stop.key}
            stop={stop}
            last={index === stops.length - 1}
            entryRef={index === 0 ? entryRef : undefined}
          />
        ))}
      </ol>
    </div>
  )
}

function Stop({
  stop,
  last,
  entryRef,
}: {
  stop: LineStop
  last: boolean
  entryRef?: React.RefObject<HTMLDivElement | null>
}) {
  const name = (
    <span
      title={stop.name}
      className={cn(
        "block truncate font-cond font-semibold sm:pr-2.5 lg:pl-2",
        stop.end
          ? "-mt-1 text-stat leading-[30px]"
          : "text-count leading-[26px] group-hover:underline group-hover:decoration-2 group-hover:underline-offset-[3px]",
        stop.end && stop.state !== "done" && "text-muted-foreground",
        stop.selected && "underline decoration-2 underline-offset-[3px]",
      )}
    >
      {stop.name}
    </span>
  )
  const track = (
    <span
      ref={entryRef}
      aria-hidden="true"
      data-line-entry={entryRef ? "" : undefined}
      className="relative flex max-sm:absolute max-sm:inset-y-0 max-sm:left-1.5 max-sm:w-[18px] max-sm:justify-center max-sm:pt-1 sm:h-[38px] sm:items-center lg:pl-2"
    >
      {/* The menu's line arrives 8px before the first stop. */}
      {entryRef ? (
        <i className="absolute left-0 hidden h-[5px] w-3 bg-line lg:block" />
      ) : null}
      {last ? null : (
        <i
          data-track={stop.track ?? "done"}
          className={cn(
            "absolute sm:inset-x-0 sm:left-[9px] lg:left-[17px] sm:-right-[9px] lg:-right-[17px] max-sm:top-[13px] max-sm:-bottom-[13px]",
            TRACK[stop.track ?? "done"],
          )}
        />
      )}
      <Station
        state={stop.state}
        className={cn(
          "z-[1]",
          stop.state === "fail" && "shadow-[0_0_0_4px_var(--background)]",
        )}
      />
    </span>
  )
  const lines = (
    <span className="block text-note leading-5 break-words sm:pr-2.5 lg:pl-2">
      {stop.lines}
    </span>
  )
  const body = (
    <>
      {name}
      {track}
      {lines}
    </>
  )
  return (
    <li className="relative min-w-0 max-sm:pb-4 max-sm:pl-9">
      {stop.onSelect ? (
        <button
          type="button"
          aria-pressed={stop.selected ?? false}
          onClick={stop.onSelect}
          className="group block w-full cursor-pointer border-0 bg-transparent p-0 text-left focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
        >
          {body}
        </button>
      ) : (
        body
      )}
    </li>
  )
}
