"use client"

import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Station } from "@/components/line/station"
import { StatusPill } from "@/components/ui/status-chip"
import type { ComputeWorker } from "@/gen/paprika/v1/workloads_pb"
import { cn } from "@/lib/utils"
import { providerName } from "./compute-model"
import { ageOf, ageParts, ageText, guestTrust, trust } from "./machine-model"

const minute = 60_000
const spans = [1, 2, 5, 10, 30, 60, 120, 360, 1440, 2880, 10_080, 43_200].map(value => value * minute)

/** A round stretch of time that leaves the oldest reading well inside it. */
export function spanFor(oldest: number) {
  return spans.find(span => span >= oldest * 2) ?? Math.ceil(oldest * 1.25)
}

const clock = (at: number, span: number) => new Date(at).toLocaleString(undefined,
  span > 1440 * minute ? { month: "short", day: "numeric" }
    : { hour: "2-digit", minute: "2-digit", ...(span <= 5 * minute ? { second: "2-digit" } : {}) })

/**
 * When the machine last spoke. Only the last heartbeat is reported, so the
 * line carries one beat, runs solid up to it and is dotted after it while the
 * machine is silent.
 */
export function LastWord({ worker, now }: { worker: ComputeWorker; now: number }) {
  const entry = useRef<HTMLSpanElement>(null)
  useLineEntry(entry)
  const beat = ageOf(worker.heartbeatAt, now)
  const inside = ageOf(worker.usage?.observedAt, now)
  const provider = ageOf(worker.vm?.providerObservedAt, now)
  const ages = [beat, inside, provider].filter(age => age !== undefined)
  const span = spanFor(Math.max(0, ...ages))
  const at = (age: number) => 100 * (1 - Math.min(age, span) / span)
  const quiet = worker.health !== "Ready"
  const beatAt = beat === undefined ? 0 : at(beat)
  const parts = beat === undefined ? undefined : ageParts(beat)

  return <section aria-label="When it was last heard from" className="relative mt-3.5 lg:-ml-2">
    <div className="relative sm:h-[200px]">
      {parts && beat !== undefined ? <div
        className={cn("pb-2 sm:absolute sm:bottom-[72px] sm:pb-0", quiet ? "text-status-degraded-text" : "text-foreground")}
        style={{ left: quiet && beatAt < 66 ? `calc(${beatAt}% + 34px)` : "8px" }}>
        <p className="flex items-end gap-3 font-cond font-semibold">
          <span className="text-[104px] leading-[84px] tracking-[-3px] tabular-nums sm:text-[150px] sm:leading-[108px] sm:tracking-[-4px]">{parts.value}</span>
          <span className="text-[48px] leading-[42px] sm:text-[72px] sm:leading-[56px]">{parts.unit}</span>
        </p>
      </div> : null}
      <div className="relative h-[70px] sm:absolute sm:inset-x-0 sm:top-[107px]">
        <span ref={entry} data-line-entry aria-hidden="true" className="absolute top-[32px] left-0 h-[5px] bg-line" style={{ width: beat === undefined ? "8px" : `calc(${beatAt}% - 14px)` }}/>
        {beat !== undefined && <svg aria-hidden="true" viewBox="0 0 28 110" className="absolute top-[-41px] h-[110px] w-7 fill-none stroke-line" style={{ left: `calc(${beatAt}% - 14px)` }} strokeWidth={5} strokeLinejoin="round">
          <path d="M0 75.5h5l2.5-7 2.5 13L14 12l4 86 2.5-22.5H28"/>
        </svg>}
        <span aria-hidden="true" className={cn("absolute top-[32px] right-[9px] border-t-[5px]", quiet || beat === undefined ? "border-dotted border-ahead" : "border-solid border-line")} style={{ left: beat === undefined ? "8px" : `calc(${beatAt}% + 14px)` }}/>
        <Station state={quiet ? "warn" : "done"} className="absolute top-[25.5px] right-0"/>
      </div>
      <p className="max-w-[46ch] pb-3 text-(--text-secondary) sm:absolute sm:top-[156px] sm:pb-0" style={{ left: quiet && beatAt < 66 ? `calc(${beatAt}% + 34px)` : "8px" }}>
        {beat === undefined ? "It has never sent a heartbeat." : `since its last beat, at ${new Date(worker.heartbeatAt).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit" })}.`}
      </p>
    </div>
    <Lane label="Readings from inside it" age={inside} limit={guestTrust(worker)} at={at}/>
    {worker.vm && <Lane label={`What ${providerName(worker.provider)} tells us`} age={provider} limit={trust.provider} at={at}/>}
    <div aria-hidden="true" className="relative h-5 text-[12px] leading-4 text-muted-foreground">
      {[25, 50, 75].map(point => <span key={point} className="absolute top-1 -translate-x-1/2" style={{ left: `${point}%` }}>{clock(now - span * (1 - point / 100), span)}</span>)}
      <span className="absolute top-1 right-0">{clock(now, span)}</span>
    </div>
  </section>
}

function Lane({ label, age, limit, at }: { label: string; age?: number; limit: number; at: (age: number) => number }) {
  const old = age !== undefined && age > limit
  return <div className="relative border-b border-rule pt-1 pb-4 lg:pl-2">
    <p className="flex flex-wrap justify-between gap-x-4 text-note leading-[18px]">
      <span className="font-medium text-(--text-secondary)">{label}</span>
      {age === undefined ? <StatusPill tone="unknown" label="Never"/>
        : <StatusPill tone={old ? "degraded" : "healthy"} label={`${ageText(age)} old. We trust ${limit / 1000} s.`} className="[&>span]:normal-case"/>}
    </p>
    {age !== undefined && <i aria-hidden="true" className="absolute bottom-0 h-3 w-0.5 bg-line" style={{ left: `calc(${at(age)}% - 2px)` }}/>}
  </div>
}
