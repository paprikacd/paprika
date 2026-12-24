"use client"

import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import type { ComputePod } from "@/gen/paprika/v1/workloads_pb"
import { cn } from "@/lib/utils"
import { cpu, memory } from "../../workloads/workload-model"
import { providerName, runtimeName } from "../compute-model"
import { startupDuration } from "../provider-evidence"
import { ProviderMark } from "../provider-mark"
import { startupMs, startupSteps, ticks } from "../startup-steps"
import { branches, type Lane, type Metric } from "./race"

const format: Record<Metric, (value: number) => string> = {
  startup: startupDuration,
  cpu: value => cpu(BigInt(Math.round(value))),
  memory: value => memory(BigInt(Math.round(value))),
}

/** The line splits, and every provider runs its own track from the same start. */
export function RaceDrawing({ lanes, metric, selected, onSelect }: {
  lanes: Lane[]; metric: Metric; selected: string; onSelect: (uid: string) => void
}) {
  const entry = useRef<HTMLSpanElement>(null)
  useLineEntry(entry)
  const { total, start, path } = branches(lanes.map(lane => lane.height))
  const most = Math.max(0, ...lanes.flatMap(lane => [lane.value ?? 0, ...lane.pods.map(pod => startupMs(pod) ?? 0)]))
  // Memory reads in powers of two, so its marks do too.
  const unit = metric === "memory" ? 1024 ** Math.floor(Math.log(Math.max(most, 1)) / Math.log(1024)) : 1
  const marks = ticks(most / unit).map(mark => mark * unit)
  const max = marks[marks.length - 1] || 1
  const at = (value: number) => `${(100 * value) / max}%`

  return <div className="lg:-ml-2">
    <div aria-hidden="true" className="relative hidden h-[22px] text-meta leading-4 text-muted-foreground lg:mr-[190px] lg:ml-[298px] lg:block">
      {marks.map((mark, index) => <span key={mark} className="absolute top-0 -translate-x-1/2 whitespace-nowrap" style={{ left: at(mark) }}>{index ? format[metric](mark) : metric === "startup" ? "asked for" : "0"}</span>)}
    </div>
    <div className="relative">
      <span ref={entry} data-line-entry aria-hidden="true" className="absolute left-0 hidden h-[5px] w-px lg:block" style={{ top: start - 2.5 }}/>
      <svg aria-hidden="true" width="90" height={total} viewBox={`0 0 90 ${total}`} className="absolute top-0 left-0 hidden fill-none stroke-line lg:block" strokeWidth={5}><path d={path}/></svg>
      <div aria-hidden="true" className="absolute inset-y-0 right-[190px] left-[298px] hidden lg:block">
        {marks.map((mark, index) => <i key={mark} className={cn("absolute inset-y-0", index ? "w-px bg-rule" : "-ml-0.5 w-[5px] bg-line")} style={{ left: at(mark) }}/>)}
      </div>
      {lanes.map(lane => <LaneRow key={lane.key} lane={lane} metric={metric} at={at} selected={selected} onSelect={onSelect}/>)}
    </div>
  </div>
}

function LaneRow({ lane, metric, at, selected, onSelect }: { lane: Lane; metric: Metric; at: (value: number) => string; selected: string; onSelect: (uid: string) => void }) {
  const { row, pods, value } = lane
  const { p50Ms, p95Ms, samples } = row.startup
  const nothing = metric === "startup" ? row.pods ? "None of its pods were timed" : "Runs no pods here now"
    : row.workers ? "Not every machine reported, so there is no total to draw" : "No machine to measure"
  return <div className="relative py-3 lg:h-(--lane) lg:py-0" style={{ "--lane": `${lane.height}px` } as React.CSSProperties}>
    <div className="lg:absolute lg:top-1/2 lg:left-[90px] lg:h-0 lg:w-[208px]">
      <p className="flex items-center gap-2 font-cond text-board leading-[26px] font-semibold lg:absolute lg:bottom-[5px] lg:left-2"><ProviderMark provider={row.provider}/><span className="whitespace-nowrap">{row.provider ? providerName(row.provider) : "No provider"}</span><span className="font-sans text-note font-normal text-muted-foreground">{row.runtime ? runtimeName(row.runtime) : ""}</span></p>
      <i aria-hidden="true" className="block h-[5px] bg-line max-lg:mt-1 lg:absolute lg:inset-x-0 lg:-top-[2.5px]"/>
      <p className="pt-1 text-note leading-[18px] text-(--text-secondary) lg:absolute lg:top-1 lg:left-2 lg:pt-0">{metric === "startup" && samples > 0
        ? `half by ${startupDuration(p50Ms)}, 95% by ${startupDuration(p95Ms)}`
        : row.workers ? `${row.ready} of ${row.workers} machines ready` : "no machine yet"}</p>
    </div>
    <div className="relative mr-[110px] lg:absolute lg:inset-y-0 lg:right-[190px] lg:left-[298px] lg:mr-0">
      {pods.length > 0 ? <ul className="flex h-full flex-col justify-center max-lg:pt-2">
        {lane.quicker > 0 && <li className="h-4 pl-3.5 text-meta leading-4 text-muted-foreground">{lane.quicker} quicker, not drawn</li>}
        {pods.map(pod => <PodBar key={pod.uid} pod={pod} at={at} selected={pod.uid === selected} onSelect={() => onSelect(pod.uid)}/>)}
      </ul> : value !== undefined && metric !== "startup" ? <p className="flex h-full items-center max-lg:pt-2">
        <i aria-hidden="true" className="ml-0.5 h-[30px] bg-line" style={{ width: at(value) }}/><b className="ml-3 flex-none font-cond text-board leading-8 font-semibold whitespace-nowrap">{format[metric](value)}</b>
      </p> : <p className="flex h-full flex-col justify-center max-lg:mr-[-110px] max-lg:pt-2 lg:pt-[23px]">
        <i aria-hidden="true" className="hidden h-[5px] border-y border-line lg:block"/><span className="text-note leading-[18px] text-muted-foreground lg:pt-[5px] lg:pl-3.5">{nothing}</span>
      </p>}
    </div>
  </div>
}

function PodBar({ pod, at, selected, onSelect }: { pod: ComputePod; at: (value: number) => string; selected: boolean; onSelect: () => void }) {
  const steps = startupSteps(pod)
  const total = startupMs(pod) ?? 0
  return <li className="relative h-4 pointer-coarse:h-11">
    <button type="button" aria-pressed={selected} aria-label={`${pod.name}, ${startupDuration(total)}`} onClick={onSelect}
      className="group absolute inset-y-0 left-0.5 flex min-w-3 cursor-pointer items-center text-(--text-secondary) focus-visible:z-10" style={{ width: at(total) }}>
      {steps.map((step, index) => <i key={step.name} aria-hidden="true" style={{ width: `${total ? (100 * (step.to - step.from)) / total : 100}%` }}
        className={cn(selected ? "h-2.5" : "h-1.5", steps.length > 1 && index === 0 ? "bg-chart-5" : "bg-line")}/>)}
      <i aria-hidden="true" className={cn("absolute rounded-full", selected ? "-right-2 size-4 border-4 border-line bg-background" : "-right-1.5 size-3 bg-line")}/>
      <span aria-hidden="true" className={cn("absolute left-full ml-2.5 max-w-[176px] truncate bg-background px-0.5 text-meta leading-4 group-hover:text-foreground group-hover:underline max-lg:max-w-[100px]", selected && "font-semibold text-foreground")}>{pod.name}, {startupDuration(total)}</span>
    </button>
  </li>
}
