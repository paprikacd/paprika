"use client"

import Link from "next/link"
import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Section } from "@/components/line/section"
import { Station } from "@/components/line/station"
import { consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { ApplicationSet } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import { Branches } from "./branches"
import {
  appCount,
  appHref,
  isRollingSyncActive,
  parseAppRef,
  standingOf,
} from "./set-standing"

const ROW = 84
const MAX_TRACKS = 4

/**
 * A rolling sync as the line runs it: what already has its update, the gate of
 * the step it is at, and what waits behind the gate. Without one the line runs
 * straight from the set to what it makes.
 */
export function SetDrawing({ applicationSet }: { applicationSet: ApplicationSet }) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  const progress = applicationSet.rollingSync
  const active = isRollingSyncActive(progress)
  const pending = active ? (progress?.pending ?? []) : []
  const waitingFor = active ? (progress?.waitingFor ?? "") : ""
  const shown = pending.slice(0, pending.length > MAX_TRACKS ? MAX_TRACKS - 1 : MAX_TRACKS)
  const more = pending.length - shown.length
  const tracks = shown.length + (more > 0 ? 1 : 0)
  const empty = applicationSet.applications === 0
  const broken = standingOf(applicationSet).state === "broken"
  const updated = Math.max(0, applicationSet.applications - pending.length)
  const step = progress && progress.step > 0 ? `Step ${progress.step}` : "This step"

  return (
    <section
      aria-label={active ? "The rolling sync" : "What this set makes"}
      style={{ "--height": `${Math.max(2, tracks) * ROW}px` } as React.CSSProperties}
      className="relative flex flex-col md:h-(--height) md:flex-row md:items-center lg:-ml-2"
    >
      <span
        aria-hidden="true"
        className="absolute top-2 bottom-2 left-[7px] w-[5px] bg-line md:hidden"
      />
      <div
        ref={ref}
        data-line-entry
        aria-hidden="true"
        className="hidden h-[5px] w-16 flex-none bg-line md:block"
      />
      <Stop
        state={empty ? "next" : broken ? "warn" : "done"}
        title={
          empty ? "No applications yet" : appCount(active ? updated : applicationSet.applications)
        }
        note={
          active
            ? "Already updated"
            : broken
              ? "The set is not ready"
              : empty
                ? "The set has made nothing yet"
                : "Nothing is moving"
        }
      />
      {active ? (
        <>
          <Gate shut={waitingFor !== ""} step={step} />
          {tracks > 1 ? (
            <span className="hidden w-24 flex-none md:block xl:w-36">
              <Branches count={tracks} row={ROW} ahead />
            </span>
          ) : null}
          <ul className="min-w-0 list-none md:w-[34%]">
            {tracks === 0 ? (
              <li>
                <Stop state="live" title="All sent out" note="Every application in this step has its update" />
              </li>
            ) : null}
            {shown.map((entry) => {
              const app = parseAppRef(entry, applicationSet.namespace)
              return (
                <li key={entry} style={{ "--row": `${ROW}px` } as React.CSSProperties} className="md:flex md:h-(--row) md:items-center">
                  <Stop
                    state={entry === waitingFor ? "warn" : "next"}
                    title={app.display}
                    href={appHref(app)}
                    note={entry === waitingFor ? "Not healthy yet" : "Waits for its update"}
                    ahead
                  />
                </li>
              )
            })}
            {more > 0 ? (
              <li style={{ "--row": `${ROW}px` } as React.CSSProperties} className="md:flex md:h-(--row) md:items-center">
                <Stop state="next" title={`${more.toLocaleString()} more`} href="#waiting" note="Listed below" ahead />
              </li>
            ) : null}
          </ul>
        </>
      ) : (
        <span aria-hidden="true" className="hidden h-[5px] flex-1 bg-line md:block" />
      )}
    </section>
  )
}

/** One stop with its name over the track and its state under it. */
function Stop({
  state,
  title,
  note,
  href,
  ahead = false,
}: {
  state: "done" | "next" | "warn" | "live"
  title: string
  note: string
  href?: string
  ahead?: boolean
}) {
  return (
    <div className="relative min-w-0 flex-1 py-2.5 pl-[34px] md:h-[84px] md:py-0 md:pl-0">
      <span
        aria-hidden="true"
        className={cn("absolute top-[calc(50%-2.5px)] left-0 hidden h-[5px] w-full md:block", ahead ? "bg-ahead" : "bg-line")}
      />
      <Station state={state} className="absolute! top-[15px] left-[1px] md:top-[calc(50%-9px)] md:left-0" />
      <p className="truncate font-cond text-xl leading-6 font-semibold md:absolute md:right-3 md:bottom-[calc(50%+14px)] md:left-0">
        {href ? (
          <Link href={href} title={title} className="text-foreground">
            {title}
          </Link>
        ) : (
          title
        )}
      </p>
      <p
        className={cn(
          "truncate text-note md:absolute md:top-[calc(50%+14px)] md:right-3 md:left-0",
          state === "warn" ? "text-status-degraded-text" : "text-(--text-secondary)"
        )}
      >
        {note}
      </p>
    </div>
  )
}

/** Open lets the line through; shut, it stands across it. */
function Gate({ shut, step }: { shut: boolean; step: string }) {
  const colour = shut ? "bg-status-degraded-line" : "bg-line"
  return (
    <div className="relative py-2 pl-[34px] md:h-[116px] md:w-14 md:flex-none md:p-0">
      <span
        aria-hidden="true"
        className="absolute top-[calc(50%-2.5px)] left-0 hidden h-[5px] w-full bg-line md:block"
      />
      <span aria-hidden="true" className={cn("absolute left-[25px] hidden w-1.5 md:block", colour, shut ? "top-0 h-full" : "top-0 h-[42px]")} />
      {shut ? null : (
        <span aria-hidden="true" className={cn("absolute bottom-0 left-[25px] hidden h-[42px] w-1.5 md:block", colour)} />
      )}
      <span aria-hidden="true" className={cn("absolute top-[15px] left-0 h-1.5 w-[19px] md:hidden", colour)} />
      <p
        className={cn(
          "text-note font-medium whitespace-nowrap md:absolute md:top-[calc(100%+6px)] md:left-7 md:-translate-x-1/2",
          shut ? "text-status-degraded-text" : "text-(--text-secondary)"
        )}
      >
        {step}, {shut ? "held" : "open"}
      </p>
    </div>
  )
}

/** What holds the update, and everything that waits for it. */
export function ApplicationSetRollingSync({
  applicationSet,
}: {
  applicationSet: ApplicationSet
}) {
  const progress = applicationSet.rollingSync
  if (!progress || !isRollingSyncActive(progress)) {
    return (
      <Section
        data-testid="applicationset-rolling-sync"
        title="Nothing is moving"
        aria-label="Rolling sync"
      >
        <p className="pt-2 text-name leading-6 text-(--text-secondary)">
          No rolling sync is running. When one starts, the step it is at, what
          holds it and what still waits show up here.
        </p>
      </Section>
    )
  }

  const { step, pending, waitingFor } = progress
  const gate = waitingFor ? parseAppRef(waitingFor, applicationSet.namespace) : undefined
  return (
    <Section
      data-testid="applicationset-rolling-sync"
      aria-label="Rolling sync"
      title={gate ? `${gate.name} holds it` : "Nothing holds it"}
      actions={
        <StatusPill
          tone={gate ? "degraded" : "live"}
          label={gate ? `Step ${step}, held` : `Step ${step}, moving`}
        />
      }
    >
      <p className="pt-2 text-name leading-6">
        {gate ? (
          <>
            The set stays at step {step} until{" "}
            <strong className="font-semibold">{gate.display}</strong> says it is
            healthy.
          </>
        ) : pending.length > 0 ? (
          `Step ${step} is taking its update. The next ones go as these get healthy.`
        ) : (
          `Every application in step ${step} has its update.`
        )}
      </p>
      {gate ? (
        <p className="pt-3">
          <Link href={appHref(gate)} className={consoleButtonClass()}>
            Inspect {gate.display}
          </Link>
        </p>
      ) : null}

      {pending.length > 0 ? (
        <>
          <h3 id="waiting" className="scroll-mt-20 pt-5 font-sans text-note font-medium text-muted-foreground">
            {pending.length.toLocaleString()} {pending.length === 1 ? "waits" : "wait"} for the update
          </h3>
          <ul className="list-none">
            {pending.map((entry) => {
              const app = parseAppRef(entry, applicationSet.namespace)
              const holds = waitingFor === entry
              return (
                <li
                  key={entry}
                  className="flex min-h-11 items-center justify-between gap-3 border-b border-rule last:border-b-0"
                >
                  <Link
                    href={appHref(app)}
                    className="min-w-0 truncate font-cond text-count font-semibold text-foreground"
                  >
                    {app.display}
                  </Link>
                  <StatusPill
                    tone={holds ? "degraded" : "pending"}
                    label={holds ? "Holds the others" : "Queued"}
                  />
                </li>
              )
            })}
          </ul>
        </>
      ) : null}
    </Section>
  )
}
