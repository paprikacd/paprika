"use client"

import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Station } from "@/components/line/station"
import type { ComputePod } from "@/gen/paprika/v1/workloads_pb"
import { startupDuration } from "./provider-evidence"
import { startupSteps, ticks } from "./startup-steps"

const reach = 94
const time = (at: number) => new Date(at).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit" })

/** The pod's start as stairs: each step down is something that finished. */
export function PodStartup({ pod }: { pod: ComputePod }) {
  const entry = useRef<HTMLSpanElement>(null)
  useLineEntry(entry)
  const steps = startupSteps(pod)
  const total = steps.at(-1)?.to ?? 0
  const longest = steps.reduce((a, b) => (b.to - b.from > a.to - a.from ? b : a))
  // Two steps on the same second still need to be told apart.
  const at = (ms: number) => 3 + (reach - 3) * (total ? ms / total : 1)
  const placed = steps.length > 1 ? at(steps[0].to) : undefined
  const asked = Date.parse(pod.createdAt)
  const [figure, unit] = startupDuration(total).split(" ")
  const marks = ticks(total, 4).slice(1).filter(mark => mark < total * 0.92)

  return <section aria-label="From asked for to started, step by step" className="mt-3.5 lg:-ml-2">
    <div className="relative hidden h-[300px] sm:block" aria-hidden="true">
      <span ref={entry} data-line-entry className="absolute top-[9.5px] left-0 h-[5px] bg-line" style={{ width: placed === undefined ? `${at(total)}%` : `${placed}%` }}/>
      {placed !== undefined && <>
        <span className="absolute top-[9.5px] w-[5px] bg-line" style={{ left: `calc(${placed}% - 5px)`, height: 74 }}/>
        <span className={longest === steps[1] ? "absolute top-[77px] h-[13px] bg-line" : "absolute top-[81px] h-[5px] bg-line"} style={{ left: `calc(${placed}% - 5px)`, width: `calc(${at(total) - placed}% + 5px)` }}/>
      </>}
      <span className="absolute w-[5px] bg-line" style={{ left: `calc(${at(total)}% - 5px)`, top: placed === undefined ? 9.5 : 77, bottom: 36 }}/>
      <span className="absolute bottom-[33px] h-[5px] bg-line" style={{ left: `calc(${at(total)}% - 5px)`, width: "3%" }}/>
      <Station state={pod.ready ? "done" : "open"} className="absolute bottom-[26.5px] right-[calc(3%-9px)]"/>
      {steps.map((step, index) => <p key={step.name} className={index === steps.length - 1
        ? "absolute font-cond text-[26px] leading-[34px] font-semibold whitespace-nowrap" : "absolute text-console leading-7 whitespace-nowrap text-(--text-secondary)"}
        style={{ left: index === 0 && steps.length > 1 ? `calc(${placed}% + 14px)` : index ? `calc(${placed}% + 4px)` : "8px", top: steps.length > 1 && index === 0 ? -2 : steps.length > 1 ? 94 : 20 }}>
        {step.name} <b className="ml-1.5 font-cond text-count font-semibold text-foreground" style={index === steps.length - 1 ? { fontSize: 26 } : undefined}>{startupDuration(step.to - step.from)}</b>
      </p>)}
      <div className="absolute inset-x-0 bottom-0 h-[18px] border-t border-rule text-meta leading-4 text-muted-foreground">
        <span className="absolute top-[3px] left-2">{Number.isFinite(asked) ? time(asked) : "Asked for"}</span>
        {marks.map(mark => <span key={mark} className="absolute top-[3px] -translate-x-1/2" style={{ left: `${at(mark)}%` }}>{startupDuration(mark)}</span>)}
        <span className="absolute top-[3px] right-0">{Number.isFinite(asked) ? time(asked + total) : "Started"}</span>
      </div>
      <Figure figure={figure} unit={unit} pod={pod} className="absolute bottom-[34px] left-1 flex"/>
    </div>
    <div className="border-l-[5px] border-line pl-5 sm:hidden">
      <dl>{steps.map(step => <div key={step.name} className="flex items-baseline justify-between border-b border-rule py-2">
        <dt className="text-(--text-secondary)">{step.name}</dt><dd className="font-cond text-count font-semibold">{startupDuration(step.to - step.from)}</dd>
      </div>)}</dl>
      <Figure figure={figure} unit={unit} pod={pod} className="pt-4"/>
    </div>
  </section>
}

function Figure({ figure, unit, pod, className }: { figure: string; unit: string; pod: ComputePod; className: string }) {
  return <div className={className}>
    <p className="flex items-end gap-2.5 font-cond font-semibold">
      <span className="text-[104px] leading-[80px] tracking-[-4px] tabular-nums sm:text-[150px] sm:leading-[110px] sm:tracking-[-5px]">{figure}</span>
      <span className="text-[44px] leading-9 text-muted-foreground sm:text-[60px] sm:leading-[50px]">{unit}</span>
    </p>
    <p className="max-w-[270px] pt-3 text-name leading-[22px] text-(--text-secondary) sm:self-end sm:pt-0 sm:pl-8">
      from asked for to {pod.containers.length === 1 ? "its container" : "all its containers"} started. Restarts are not counted.
    </p>
  </div>
}
