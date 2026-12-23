"use client"

import Link from "next/link"
import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Station, type StationState } from "@/components/line/station"
import type { ApplicationSet } from "@/gen/paprika/v1/api_pb"
import { StatusPill } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

import { Branches } from "./branches"
import {
  appCount,
  appHref,
  parseAppRef,
  setHref,
  standingOf,
  type SetState,
} from "./set-standing"

const APP_ROW = 40
/** Names beside a set; its own page has them all. */
const MAX_PENDING = 5

const STATION: Record<SetState, StationState> = {
  moving: "live",
  held: "warn",
  broken: "warn",
  empty: "next",
  ready: "done",
}

/** What needs a look comes first; the rest keep their names' order. */
const ORDER: Record<SetState, number> = {
  held: 0,
  broken: 1,
  moving: 2,
  empty: 3,
  ready: 4,
}

/**
 * Every set as a branch off one upright: its name on the track, and at the end
 * what it makes. Only what still waits for an update is known by name; the
 * rest of a set is a count.
 */
export function SetList({ sets }: { sets: readonly ApplicationSet[] }) {
  const entryRef = useRef<HTMLSpanElement>(null)
  useLineEntry(entryRef)
  const ordered = [...sets].sort(
    (left, right) =>
      ORDER[standingOf(left).state] - ORDER[standingOf(right).state] ||
      left.name.localeCompare(right.name)
  )

  return (
    <ul className="list-none lg:-ml-2">
      {ordered.map((set, index) => (
        <SetRow
          key={`${set.namespace}/${set.name}`}
          set={set}
          first={index === 0}
          last={index === ordered.length - 1}
          entryRef={index === 0 ? entryRef : undefined}
        />
      ))}
    </ul>
  )
}

function SetRow({
  set,
  first,
  last,
  entryRef,
}: {
  set: ApplicationSet
  first: boolean
  last: boolean
  entryRef?: React.RefObject<HTMLSpanElement | null>
}) {
  const standing = standingOf(set)
  const pending = set.rollingSync?.pending ?? []
  const waitingFor = set.rollingSync?.waitingFor ?? ""
  const rolling = standing.state === "moving" || standing.state === "held"
  const shown = pending.slice(0, MAX_PENDING)
  const more = pending.length - shown.length
  const branches = shown.length + (more > 0 ? 1 : 0)
  const ink = rolling || first ? "bg-line" : "bg-ahead"

  return (
    <li
      style={{ "--height": `${Math.max(108, branches * APP_ROW + 24)}px` } as React.CSSProperties}
      className="relative py-4 pl-[34px] md:grid md:h-(--height) md:grid-cols-[48px_minmax(180px,250px)_minmax(60px,220px)_minmax(0,1fr)] md:items-center md:py-0 md:pl-0"
    >
      <span aria-hidden="true" className="hidden h-full md:block">
        {first ? (
          <span
            ref={entryRef}
            data-line-entry
            className="absolute top-[calc(50%-2.5px)] left-0 h-[5px] w-12 bg-line"
          />
        ) : (
          <span className="absolute top-0 left-5 h-[calc(50%+2.5px)] w-7 rounded-bl-[14px] border-b-[5px] border-l-[5px] border-ahead" />
        )}
        {last ? null : (
          <span
            className={cn(
              "absolute bottom-0 left-5 w-[5px] bg-ahead",
              first ? "top-[calc(50%+2.5px)]" : "top-0"
            )}
          />
        )}
      </span>
      {/* On a phone the sets hang from one upright instead. */}
      <span
        aria-hidden="true"
        className={cn("absolute left-[7px] w-[5px] bg-ahead md:hidden", first ? "top-7" : "top-0", last ? "h-7" : "bottom-0")}
      />
      <span aria-hidden="true" className="absolute top-[19px] left-[1px] md:hidden">
        <Station state={STATION[standing.state]} />
      </span>

      <div className="relative min-w-0 md:h-full">
        <h2 className="min-w-0 md:absolute md:right-3 md:bottom-[calc(50%+7px)] md:left-0">
          <Link
            href={setHref(set)}
            title={`${set.namespace}/${set.name}`}
            className="block truncate font-cond text-board leading-7 font-semibold text-foreground"
          >
            {set.name}
          </Link>
        </h2>
        <span
          aria-hidden="true"
          className={cn("absolute top-[calc(50%-2.5px)] left-0 hidden h-[5px] w-full md:block", ink)}
        />
        <span aria-hidden="true" className="absolute top-[calc(50%-9px)] -right-[9px] z-1 hidden md:block">
          <Station
            state={STATION[standing.state]}
            className={standing.state === "ready" && !first ? "bg-ahead" : undefined}
          />
        </span>
        <p
          data-testid={rolling ? `applicationset-rollingsync-badge-${set.name}` : undefined}
          className="flex flex-wrap gap-x-2 text-note text-muted-foreground md:absolute md:top-[calc(50%+9px)] md:right-3 md:left-0"
        >
          {standing.tone === "healthy" ? (
            standing.words
          ) : (
            <StatusPill tone={standing.tone} label={standing.words} />
          )}
          <span className="truncate">in {set.namespace}</span>
        </p>
      </div>

      {set.applications === 0 && !rolling ? (
        <span
          aria-hidden="true"
          className="hidden border-t-[5px] border-dotted border-ahead md:mx-3 md:block"
        />
      ) : branches > 1 ? (
        <Branches count={branches} row={APP_ROW} ahead className="hidden md:block" />
      ) : (
        <span aria-hidden="true" className={cn("hidden h-[5px] md:block", ink)} />
      )}

      <div className="min-w-0 pt-1.5 md:pt-0 md:pl-4">
        {branches > 0 ? (
          <ul className="list-none">
            {shown.map((entry) => {
              const ref = parseAppRef(entry, set.namespace)
              const holds = entry === waitingFor
              return (
                <li key={entry} className="flex h-10 items-center gap-3">
                  <Link href={appHref(ref)} className="min-w-0 truncate font-cond text-count font-semibold text-foreground">
                    {ref.display}
                  </Link>
                  <span className={cn("flex-none text-note", holds ? "text-status-degraded-text" : "text-muted-foreground")}>
                    {holds ? "Holds the others" : "Waits for its update"}
                  </span>
                </li>
              )
            })}
            {more > 0 ? (
              <li className="flex h-10 items-center">
                <Link href={setHref(set)}>{more.toLocaleString()} more</Link>
              </li>
            ) : null}
          </ul>
        ) : (
          <p className="font-cond text-count leading-6 font-semibold">
            {set.applications === 0 ? "No applications yet" : appCount(set.applications)}
          </p>
        )}
        {rolling ? (
          <p className="text-note text-muted-foreground md:hidden">
            {appCount(set.applications)}
          </p>
        ) : null}
        {waitingFor && !pending.includes(waitingFor) ? (
          <p className="truncate text-note text-status-degraded-text">
            Waits for {waitingFor} to be healthy
          </p>
        ) : null}
      </div>
    </li>
  )
}
