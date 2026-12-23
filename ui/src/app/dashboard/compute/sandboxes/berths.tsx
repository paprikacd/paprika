"use client"

import Link from "next/link"
import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { StatusPill } from "@/components/ui/status-chip"
import type { ComputePod, ComputeWorker } from "@/gen/paprika/v1/workloads_pb"
import { cn } from "@/lib/utils"
import { providerName } from "../compute-model"
import { computeHref } from "../compute-route"
import { machineMark, machineUse, places } from "../machine-model"
import { ProviderMark } from "../provider-mark"

/** More places than this cannot be told apart, so the machine says it in words. */
const drawable = 12
/** Reads from the top of the berth down. */
const sideways = "absolute top-3 left-1/2 -mt-2 w-[138px] origin-[0_50%] rotate-90 truncate"

/**
 * The line is the machines. Each one is a stretch of it with a berth for every
 * pod it can take, and it is dotted while the machine is silent.
 */
export function Berths({ machines, pods, now, namespace, selected, onSelect }: {
  machines: ComputeWorker[]; pods: ComputePod[]; now: number; namespace: string; selected: string; onSelect: (name: string) => void
}) {
  return <section aria-label="Machines and their places" className="flex flex-wrap gap-y-8 lg:-ml-2">
    {machines.map((worker, index) => <Machine key={worker.name} worker={worker} pods={pods} now={now} namespace={namespace}
      first={index === 0} selected={worker.name === selected} onSelect={() => onSelect(worker.name)}/>)}
  </section>
}

function Machine({ worker, pods, now, namespace, first, selected, onSelect }: {
  worker: ComputeWorker; pods: ComputePod[]; now: number; namespace: string; first: boolean; selected: boolean; onSelect: () => void
}) {
  const room = places(worker, pods)
  const use = machineUse(worker, now)
  const mark = machineMark(worker, now)
  const quiet = worker.health !== "Ready"
  const drawn = room.total > 0 && room.total <= drawable
  const size = drawn ? Math.max(room.total, 4) : 6
  const waiting = "border-2 border-dashed border-line text-foreground"
  return <div className="min-w-0 max-sm:w-full" style={{ flex: `${size} 1 ${size * 38 + 20}px` }}>
    <div className="pb-1.5 lg:pl-2">
      <button type="button" aria-pressed={selected} aria-label={`Inspect ${worker.name}`} onClick={onSelect}
        className={cn("max-w-full cursor-pointer truncate text-left font-cond text-board leading-[26px] font-semibold decoration-[3px] underline-offset-4 hover:underline pointer-coarse:py-2", selected && "underline")}>{worker.name}</button>
      <p className="mt-1 flex flex-wrap items-center gap-x-2 text-note text-muted-foreground"><StatusPill {...mark}/><ProviderMark provider={worker.provider}/>{providerName(worker.provider)}</p>
    </div>
    {first ? <Track dotted={quiet}/> : <div aria-hidden="true" className={cn("border-t-[5px]", quiet ? "border-dotted border-line" : "border-line")}/>}
    <div className="mr-8 max-sm:mr-0 lg:ml-2">
      {drawn ? <ul aria-label={`Places on ${worker.name}`} className={cn("flex h-44 border-l-2", quiet ? "border-ahead" : "border-line")}>
        {Array.from({ length: room.total }, (_, place) => {
          const pod = room.here[place]
          const hidden = !pod && place < room.here.length + room.hidden
          return <li key={pod?.uid ?? place} className={cn("relative min-w-0 flex-1 border-r-2", quiet ? "border-ahead" : "border-line")}>
            {pod ? <Link href={computeHref({ namespace, pod: pod.uid })} title={`${pod.namespace}/${pod.name}`}
              className={cn("absolute inset-x-[5px] inset-y-1.5 mx-auto block max-w-[62px] rounded-t-[3px] rounded-b-[22px] text-note leading-4 font-medium",
                quiet || !pod.ready ? cn(waiting, "hover:text-foreground") : "bg-line text-background hover:text-background")}>
              <span className={sideways}>{pod.name}</span>
            </Link> : hidden ? <span className="absolute inset-x-[5px] inset-y-1.5 mx-auto block max-w-[62px] rounded-t-[3px] rounded-b-[22px] bg-ahead-band text-note leading-4 text-foreground">
              <span className={sideways}>Another namespace</span>
            </span> : <span className="sr-only">{room.used === undefined ? "Not reported" : "Free"}</span>}
          </li>
        })}
      </ul> : <p className="flex h-44 items-center border-b border-rule text-(--text-secondary)">{room.used === undefined ? `Room for ${room.total} pods.` : `${room.used} of ${room.total} places taken.`} Too many to draw.</p>}
      <p className="pt-2 text-note text-(--text-secondary)">{room.free === undefined ? "Free places not reported" : <><b className="font-cond text-count leading-5 font-semibold text-foreground">{room.free}</b> free</>}</p>
      <dl className="grid gap-[3px] pt-1.5">
        {([["Processor", use.cpu.percent], ["Memory", use.memory.percent], ["Disk", use.disk.percent]] as const).map(([label, percent]) =>
          <div key={label} className="grid grid-cols-[66px_minmax(0,1fr)_40px] items-center gap-2 text-note leading-[18px] text-(--text-secondary)">
            <dt>{label}</dt>
            <dd aria-hidden="true" className="h-1.5 bg-inset">{percent !== undefined && <i className={cn("block h-full", percent >= 90 ? "bg-status-failed-text" : "bg-line")} style={{ width: `${percent}%` }}/>}</dd>
            <dd className={cn("text-right tabular-nums", percent !== undefined && percent >= 90 && "font-semibold text-status-failed-text")}>{percent === undefined ? <><span aria-hidden="true">?</span><span className="sr-only">No reading</span></> : `${percent}%`}</dd>
          </div>)}
      </dl>
    </div>
  </div>
}

function Track({ dotted }: { dotted: boolean }) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  return <div ref={ref} data-line-entry aria-hidden="true" className={cn("border-t-[5px] border-line", dotted && "border-dotted")}/>
}
