import type { ReactNode } from "react"

import { LineEntry } from "@/components/dashboard/application-parts"
import {
  categoryLabel,
  clock,
  clockShort,
  gapLength,
  gapReason,
  statusLabel,
  type JournalEntry,
} from "@/components/dashboard/journal-words"
import { Station, type StationState } from "@/components/line/station"
import { StatusPill } from "@/components/ui/status-chip"
import { ExecutionJournalEventStatus as Status, type ExecutionJournalEvent } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

const GRID = "grid grid-cols-[66px_30px_minmax(0,1fr)] sm:grid-cols-[88px_56px_minmax(0,1fr)]"
/** The trunk runs through the middle of the second column. */
const TRUNK = "left-[78.5px] sm:left-[113.5px]"

function stationOf(event: ExecutionJournalEvent, newest: boolean): StationState {
  switch (event.status) {
    case Status.FAILED:
    case Status.ABORTED:
      return "fail"
    case Status.PENDING:
      return "next"
    case Status.STARTED:
      return newest ? "live" : "done"
    default:
      return "done"
  }
}

/** Events hang on one line, newest at the top. Where nothing was written down, the line is broken. */
export function JournalLine({
  entries,
  newest,
  selected,
  onSelect,
  head,
  foot,
}: {
  entries: readonly JournalEntry[]
  /** The last thing that happened. Only that one can still be running. */
  newest: string
  selected: string
  onSelect: (eventId: string) => void
  head: ReactNode
  foot: ReactNode
}) {
  return (
    <>
      <div className={cn(GRID, "relative")}>
        {/* From the menu into the first event. */}
        <i
          aria-hidden="true"
          className="absolute top-[21px] -bottom-3 left-0 w-[83.5px] rounded-tr-[18px] border-t-[5px] border-r-[5px] border-line sm:w-[118.5px] lg:-left-2 lg:w-[126.5px]"
        />
        <LineEntry className="absolute top-[11px] left-0 h-[25px] w-2 lg:-left-2" />
        <div className="col-start-3 flex min-h-12 flex-wrap items-center gap-x-4 gap-y-2">{head}</div>
      </div>
      <ol className="list-none">
        {entries.map((entry, index) => {
          const last = index === entries.length - 1
          if (entry.kind === "gap") {
            const { gap } = entry
            return (
              <li key={gap.gapId} data-testid="journal-recorder-gaps" className={cn(GRID, "relative pt-4 pb-7")}>
                <i aria-hidden="true" className={cn("absolute top-0 h-[5px] w-[19px] -translate-x-[7px] bg-line", TRUNK)} />
                {last ? null : <i aria-hidden="true" className={cn("absolute bottom-0 h-[5px] w-[19px] -translate-x-[7px] bg-line", TRUNK)} />}
                <span className="text-(--text-secondary) tabular-nums">{clockShort(gap.startAtUnixMs)}</span>
                <span />
                <div>
                  <StatusPill tone="degraded" label={gapLength(gap)} />
                  <p className="text-note leading-[18px] text-(--text-secondary)" title={gap.reason}>
                    {gapReason(gap)} between {clockShort(gap.startAtUnixMs)} and {clockShort(gap.endAtUnixMs)}. {gap.detail} Paprika does not guess what
                    happened then.
                  </p>
                </div>
              </li>
            )
          }
          const { event } = entry
          const on = event.eventId === selected
          const state = stationOf(event, event.eventId === newest)
          return (
            <li key={event.eventId} className="relative">
              <i aria-hidden="true" className={cn("absolute top-0 w-[5px] bg-line", TRUNK, last ? "h-5" : "bottom-0")} />
              {event.outOfOrder ? (
                <i aria-hidden="true" className="absolute top-[17px] left-[84px] w-3 border-t-[3px] border-dotted border-status-degraded-line sm:left-[119px] sm:w-6" />
              ) : null}
              <button
                type="button"
                aria-pressed={on}
                data-testid={`journal-row-${event.eventId}`}
                onClick={() => onSelect(event.eventId)}
                className={cn(
                  GRID,
                  "relative min-h-[39px] w-full cursor-pointer items-start py-1.5 text-left focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring pointer-coarse:min-h-11",
                )}
              >
                <span className="pt-0.5 text-note text-(--text-secondary) tabular-nums sm:text-console">{clock(event.occurredAtUnixMs)}</span>
                <span className={cn("flex h-6 items-center justify-center", event.outOfOrder && "translate-x-4 sm:translate-x-9")}>
                  <Station state={event.outOfOrder && state === "done" ? "warn" : state} className="size-[15px]" />
                </span>
                <span className={cn("flex min-w-0 flex-wrap items-baseline gap-x-5 pl-1.5 sm:pl-0", event.outOfOrder && "pl-6 sm:pl-9")}>
                  <span
                    className={cn(
                      "min-w-0 flex-1 basis-40 font-cond text-count leading-6 font-semibold break-words",
                      on && "underline decoration-2 underline-offset-4",
                    )}
                  >
                    {event.title}
                  </span>
                  <span className={cn("text-note", event.outOfOrder || event.delayed ? "text-status-degraded-text" : "text-muted-foreground")}>
                    {event.outOfOrder ? "written down out of order" : event.delayed ? lateBy(event) : categoryLabel(event.category)}
                  </span>
                  <span
                    className={cn(
                      "min-w-[62px] text-note sm:text-right",
                      state === "fail"
                        ? "font-medium text-status-failed-text"
                        : state === "next" || state === "live"
                          ? "font-medium"
                          : "text-(--text-secondary)",
                    )}
                  >
                    {statusLabel(event.status)}
                  </span>
                </span>
              </button>
            </li>
          )
        })}
      </ol>
      <div className={cn(GRID, "pt-3")}>
        <div className="col-start-3 flex flex-wrap items-center gap-x-3 gap-y-2 pl-1.5 sm:pl-0">{foot}</div>
      </div>
    </>
  )
}

function lateBy(event: ExecutionJournalEvent): string {
  const seconds = Math.round(Number(event.recordedAtUnixMs - event.occurredAtUnixMs) / 1000)
  if (seconds <= 0) return "arrived late"
  return seconds < 120 ? `arrived ${seconds} s late` : `arrived ${Math.round(seconds / 60)} min late`
}
