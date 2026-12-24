"use client"

import Link from "next/link"
import { useRef, type ReactNode } from "react"

import { useLineEntry } from "@/components/line/line-link"
import type { FleetQueryState } from "@/lib/fleet-query"
import { cn } from "@/lib/utils"

import { plural } from "./data-state"
import {
  STOPS_PER_ROW,
  type FleetTrack,
  type FleetTracks,
  type StopMark,
} from "./fleet-tracks"
import { applicationHref, inventoryHref } from "./overview-links"

const ROW = 62
/** The middle of the track inside a row. */
const ROW_MIDDLE = 38
const FAN = 124

/**
 * The fleet, drawn as the line itself: what arrives, then one track for each
 * stage with an application on every stop. On a phone the tracks stand
 * upright; on a wide screen the line fans out into them.
 */
export function FleetDrawing({
  layout,
  shown,
  total,
  arriving,
  state,
}: {
  layout: FleetTracks
  /** Applications on the drawing, and in the scope it was drawn from. */
  shown: number
  total: number
  arriving?: ReactNode
  state: FleetQueryState
}) {
  const trunkRef = useRef<HTMLDivElement>(null)
  useLineEntry(trunkRef)

  const tracks = layout.singles ? [...layout.tracks, layout.singles] : layout.tracks
  const starts: number[] = []
  let rows = 0
  for (const track of tracks) {
    starts.push(rows)
    rows += track.rows
  }
  // With more than one track the line comes in at the second row and fans
  // both ways; with one it runs straight on.
  const trunk = tracks.length > 1 ? ROW + ROW_MIDDLE : ROW_MIDDLE
  const place = layout.by === "stage" ? "stage" : "cluster"

  return (
    <section
      aria-label={`Applications, by the ${place} they run in`}
      className="min-w-0 lg:-ml-2"
    >
      <div className="xl:flex">
        <div
          className={cn(
            "min-w-0",
            arriving ? "xl:w-[236px] xl:flex-none" : "xl:w-14 xl:flex-none"
          )}
        >
          {arriving ? (
            <h2
              style={{ "--trunk": `${trunk - 34.5}px` } as React.CSSProperties}
              className="pb-2 font-cond text-count leading-6 font-semibold lg:pl-2 xl:pt-(--trunk)"
            >
              Arriving
            </h2>
          ) : (
            <div
              aria-hidden="true"
              style={{ height: trunk - 2.5 }}
              className="hidden xl:block"
            />
          )}
          <div
            ref={trunkRef}
            data-line-entry
            aria-hidden="true"
            className="h-[5px] bg-line"
          />
          {arriving ? (
            <div className="border-line pt-2.5 md:border-l-[5px] md:pb-3 md:pl-5 xl:border-l-0 xl:pr-3 xl:pb-0 xl:pl-2">
              {arriving}
            </div>
          ) : null}
        </div>

        <Fan ends={starts} height={rows * ROW} trunk={trunk} />

        <div className="relative min-w-0 flex-1 pt-3 md:pt-0 md:pl-6 xl:pl-0">
          {/* Between a phone and a wide screen the tracks branch off one upright. */}
          <span
            aria-hidden="true"
            style={{ height: (starts.at(-1) ?? 0) * ROW + ROW_MIDDLE + 2.5 }}
            className="absolute top-0 left-0 hidden w-[5px] bg-line md:block xl:hidden"
          />
          {tracks.map((track) => (
            <Track key={track.key} track={track} place={place} state={state} />
          ))}
        </div>
      </div>

      {shown < total ? (
        <p className="mt-3 text-note text-muted-foreground lg:pl-2 xl:pl-[368px]">
          The {shown.toLocaleString()} that matter most, of{" "}
          {total.toLocaleString()} {plural(total, "application")}
          {layout.hiddenPlaces > 0
            ? `. ${layout.hiddenPlaces} more ${plural(layout.hiddenPlaces, place)} not drawn`
            : ""}
          . <Link href={inventoryHref(state)}>See them all</Link>
        </p>
      ) : null}
    </section>
  )
}

function Fan({
  ends,
  height,
  trunk,
}: {
  ends: readonly number[]
  height: number
  trunk: number
}) {
  return (
    <svg
      aria-hidden="true"
      width={FAN}
      height={height}
      viewBox={`0 0 ${FAN} ${height}`}
      fill="none"
      strokeWidth={5}
      className="hidden flex-none overflow-visible stroke-line xl:block"
    >
      {ends.map((row) => {
        const y = row * ROW + ROW_MIDDLE
        return (
          <path key={row} d={`M-1 ${trunk}C62 ${trunk} 58 ${y} ${FAN + 1} ${y}`} />
        )
      })}
    </svg>
  )
}

function Track({
  track,
  place,
  state,
}: {
  track: FleetTrack
  place: string
  state: FleetQueryState
}) {
  const cells = track.stops.length + (track.more > 0 ? 1 : 0)
  const gathers = track.key === "one-each"
  return (
    <div className="relative pb-2 pl-[34px] md:flex md:pr-8 md:pb-0 md:pl-0">
      <span
        aria-hidden="true"
        className="absolute top-0 bottom-0 left-[7px] w-[5px] bg-line md:hidden"
      />
      <h3 className="min-w-0 pt-2 pb-1 font-cond text-board leading-7 font-semibold md:w-34 md:flex-none md:pt-0.5 md:pr-3 md:pb-0 md:pl-2 md:text-count md:leading-6">
        {track.filter ? (
          <Link
            href={inventoryHref(state, track.filter)}
            title={track.label}
            className="flex min-w-0 gap-1.5 text-foreground"
          >
            <span className="truncate">{track.label}</span>
            <span className="flex-none font-medium text-muted-foreground tabular-nums">
              {track.count.toLocaleString()}
              <span className="sr-only"> {plural(track.count, "application")}</span>
            </span>
          </Link>
        ) : (
          <span className="block truncate font-medium text-muted-foreground">
            {track.label}
          </span>
        )}
        <span
          aria-hidden="true"
          className={cn(TRACK_LINE, "top-[35.5px] -left-6 w-40 xl:left-0 xl:w-34")}
        />
      </h3>
      <div className="relative min-w-0 md:flex-1">
        <TrackLines rows={track.rows} cells={cells} />
        <ul className="list-none md:grid md:auto-rows-[62px] md:grid-cols-5">
          {track.stops.map((stop) =>
            stop.place === undefined ? (
              <Stop
                key={stop.key}
                href={applicationHref(stop.identity)}
                mark={stop.mark}
                name={stop.name}
                note={stop.note}
                title={stop.identity ? `${stop.identity.namespace}/${stop.identity.name}` : undefined}
              />
            ) : (
              <Stop
                key={stop.key}
                href={applicationHref(stop.identity)}
                mark={stop.mark}
                name={stop.place}
                note={stop.name}
                detail={stop.note}
                title={stop.identity ? `${stop.identity.namespace}/${stop.identity.name}` : undefined}
                strong
              />
            )
          )}
          {track.more > 0 ? (
            <Stop
              href={inventoryHref(state, track.filter)}
              mark="more"
              name={
                gathers
                  ? `${track.more.toLocaleString()} more ${plural(track.more, place)}`
                  : `${track.more.toLocaleString()} more`
              }
              note=""
            />
          ) : null}
        </ul>
      </div>
    </div>
  )
}

const TRACK_LINE = "absolute hidden h-[5px] bg-line md:block"

/** A long track turns back on itself: even rows run right, odd rows left. */
function TrackLines({ rows, cells }: { rows: number; cells: number }) {
  return Array.from({ length: rows }, (_value, row) => {
    const top = row * ROW + ROW_MIDDLE - 2.5
    const last = row === rows - 1
    const back = row % 2 === 1
    const used = last && !back ? cells - row * STOPS_PER_ROW : STOPS_PER_ROW
    return (
      <span key={row} aria-hidden="true">
        <span
          style={{ top, width: `${(used / STOPS_PER_ROW) * 100}%` }}
          className={cn(TRACK_LINE, "left-0")}
        />
        {last ? null : (
          <span
            style={{ top, height: ROW + 5 }}
            className={cn(
              "absolute hidden w-[30px] border-[5px] border-line md:block",
              back
                ? "right-full rounded-l-full border-r-0"
                : "left-full rounded-r-full border-l-0"
            )}
          />
        )}
      </span>
    )
  })
}

const NOTE_COLOUR: Record<StopMark, string> = {
  open: "text-muted-foreground",
  live: "text-live-text",
  warn: "text-status-degraded-text",
  fail: "text-status-failed-text",
  unknown: "text-muted-foreground",
}

function Stop({
  href,
  mark,
  name,
  note,
  detail = "",
  title,
  strong = false,
}: {
  href: string
  mark: StopMark | "more"
  name: string
  note: string
  /** The state of an application whose name already takes the note's place. */
  detail?: string
  title?: string
  strong?: boolean
}) {
  const colour = mark === "more" ? "text-muted-foreground" : NOTE_COLOUR[mark]
  return (
    <li className="relative flex h-11 items-center gap-3 md:block md:h-[62px]">
      <Link
        href={href}
        title={[title, detail].filter(Boolean).join(": ") || undefined}
        className="group min-w-0 flex-1 text-foreground no-underline hover:no-underline md:absolute md:inset-0"
      >
        <span
          className={cn(
            "block truncate text-name leading-[44px] font-medium group-hover:underline md:absolute md:right-1.5 md:left-0",
            mark === "live" || mark === "fail" ? "md:top-[5px]" : "md:top-2.5",
            strong
              ? "md:font-cond md:text-name md:leading-[18px] md:font-semibold"
              : "md:text-note md:leading-[18px]",
            mark === "more" && "text-(--text-link)"
          )}
        >
          {name}
        </span>
        <StopDot mark={mark} />
        {note || detail ? (
          <span
            className={cn(
              "absolute top-3 right-0 max-w-[55%] truncate text-note leading-5 md:top-[43px] md:right-1.5 md:left-6 md:max-w-none md:leading-4",
              colour
            )}
          >
            {note}
            {detail ? <span className="sr-only">, {detail}</span> : null}
          </span>
        ) : null}
      </Link>
    </li>
  )
}

function StopDot({ mark }: { mark: StopMark | "more" }) {
  const small = "left-[-31px] top-[15px] size-[14px] md:left-0 md:top-[31px]"
  const large = "left-[-33px] top-[13px] size-[18px] md:left-[-2px] md:top-[29px]"
  return (
    <i
      aria-hidden="true"
      data-stop={mark}
      className={cn(
        "absolute z-1 block rounded-full bg-background",
        mark === "open" && cn(small, "border-4 border-line"),
        mark === "more" && cn(small, "border-2 border-line"),
        mark === "unknown" &&
          cn(small, "border-[3px] border-dotted border-line"),
        mark === "warn" && cn(small, "border-4 border-status-degraded-line"),
        mark === "live" &&
          cn(
            large,
            "bg-live shadow-[0_0_0_3px_var(--background),0_0_0_6px_var(--route-live)]"
          ),
        mark === "fail" &&
          cn(
            large,
            "rotate-45 border-[2.5px] border-status-failed-text shadow-[0_0_0_4px_var(--background)] before:absolute before:inset-x-[2px] before:top-1/2 before:h-0.5 before:-translate-y-1/2 before:bg-status-failed-text after:absolute after:inset-y-[2px] after:left-1/2 after:w-0.5 after:-translate-x-1/2 after:bg-status-failed-text"
          )
      )}
    />
  )
}
