"use client"

import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Station, type StationState } from "@/components/line/station"
import type { Workload, WorkloadRun } from "@/gen/paprika/v1/workloads_pb"
import { cn } from "@/lib/utils"
import { lasted, lifeOf, runMark } from "./life"
import { timestamp } from "./workload-model"

const nowStation: Record<string, StationState> = { Ready: "live", Failed: "fail", Degraded: "warn", Terminating: "done" }
const clock = (time: number, long: boolean) => new Date(time).toLocaleString(undefined, long
  ? { month: "short", day: "numeric" } : { hour: "2-digit", minute: "2-digit" })

/**
 * The sandbox's life is the line: solid from when it was made to now, open
 * from now to when it ends. Its runs hang from the moment they started, and
 * the longer one took the deeper it hangs.
 */
export function WorkloadLife({ workload, runs, now, selected, onSelect }: {
  workload: Workload; runs: WorkloadRun[]; now: number; selected?: string; onSelect: (name: string) => void
}) {
  const entry = useRef<HTMLSpanElement>(null)
  useLineEntry(entry)
  const life = lifeOf(workload, runs, now)
  if (!life) return null
  const { born, ends, last, place } = life
  const over = ends !== undefined && ends <= now
  const long = last - born > 48 * 3_600_000
  const left = ends === undefined ? undefined : over ? "Time is up" : lasted(ends - now)
  return <section aria-label="Its life, from when it was made until it ends" className="relative mt-4 h-[250px] lg:-ml-2">
    <p className="absolute top-0 left-0 text-note text-muted-foreground lg:left-2">Created {timestamp(workload.createdAt)}</p>
    {left && <p className="absolute right-0 bottom-[164px] font-cond text-[48px] leading-[44px] font-semibold tracking-[-1px] whitespace-nowrap sm:text-[72px] sm:leading-[56px] sm:tracking-[-1.6px]">
      {left}{!over && <small className="ml-1.5 text-[17px] leading-5 font-medium tracking-normal text-muted-foreground">left</small>}
    </p>}
    <span ref={entry} data-line-entry aria-hidden="true" className="absolute top-[101.5px] left-0 h-[5px] bg-line" style={{ width: `${life.now}%` }}/>
    {!over && ends !== undefined && <span aria-hidden="true" className="absolute top-[101.5px] right-2.5 h-[5px] border-y border-line" style={{ left: `${life.now}%` }}/>}
    <ul aria-label="Runs on the line">{life.runs.map(({ run, took, left: x, depth }) => {
      const mark = runMark(run.phase)
      const on = run.name === selected
      return <li key={run.name}>
        <button type="button" aria-pressed={on} aria-label={`${run.name}, ${mark.label.toLowerCase()}, ${lasted(took)}`} title={`${run.name}, ${lasted(took)}`} onClick={() => onSelect(run.name)}
          className="group absolute top-[106px] w-4 -translate-x-1/2 cursor-pointer" style={{ left: `calc(${x}% + ${x < 1 ? 8 : 0}px)`, height: 24 + 66 * depth }}>
          <i aria-hidden="true" className={cn("absolute inset-y-0 rounded-b-[4px]", on ? "inset-x-0.5" : "inset-x-[3px]",
            mark.tone === "failed" ? "bg-status-failed-text" : run.phase === "Running" ? "bg-status-progressing-text" : on ? "bg-line" : "bg-ahead group-hover:bg-line")}/>
          {mark.tone === "failed" && <i aria-hidden="true" className="absolute -bottom-3.5 left-[3px] size-2.5 rotate-45 bg-status-failed-text"/>}
          {on && <i aria-hidden="true" className={cn("absolute top-full left-[5px] size-1.5 rounded-full bg-line", mark.tone === "failed" ? "mt-5" : "mt-1.5")}/>}
        </button>
      </li>
    })}</ul>
    <span aria-hidden="true" className="absolute top-[95px] -translate-x-1/2" style={{ left: `${Math.min(99, Math.max(1, life.now))}%` }}><Station state={nowStation[workload.phase] ?? "open"}/></span>
    {!over && ends !== undefined && <Station state="next" className="absolute top-[95px] right-0"/>}
    {/* The runs that led here hang to its left, so the word goes right. */}
    {life.now <= 92 && <b className={cn("absolute top-[114px] font-cond text-count leading-6 font-semibold", workload.phase === "Ready" ? "text-live-text" : "text-(--text-secondary)")} style={{ left: `calc(${Math.max(1, life.now)}% + 16px)` }}>Now</b>}
    {ends !== undefined && !over && life.now < 70 && <p className="absolute top-[146px] right-0 text-(--text-secondary) sm:top-[124px]">Ends itself {timestamp(workload.expiresAt)}</p>}
    <div aria-hidden="true" className="absolute inset-x-0 bottom-0 h-4 text-meta leading-4 text-muted-foreground">
      <span className="absolute left-0 lg:left-2">{clock(born, long)}</span>
      {[25, 50, 75].map(point => <span key={point} className="absolute -translate-x-1/2" style={{ left: `${place(born + ((last - born) * point) / 100)}%` }}>{clock(born + ((last - born) * point) / 100, long)}</span>)}
      <span className="absolute right-0">{clock(last, long)}</span>
    </div>
  </section>
}
