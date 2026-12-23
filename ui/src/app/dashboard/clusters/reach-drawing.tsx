"use client"

import Link from "next/link"
import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Station, type StationState } from "@/components/line/station"
import { StatusPill } from "@/components/ui/status-chip"
import type { Cluster } from "@/gen/paprika/v1/api_pb"
import { numbersAreReal } from "@/lib/data-state"
import { cn } from "@/lib/utils"
import { applicationsHref, clusterDetailHref, clusterName, connectionMark, count, modeWord, policyLanes, since } from "./cluster-model"

const laneHeight = 36
const top = 22

/**
 * The line splits into what Paprika may do and meets again at the cluster. A
 * thing it may not do is a dotted lane, so the limit is as plain as the rest.
 */
export function ReachDrawing({ cluster, inventoryReason, now }: { cluster: Cluster; inventoryReason?: string; now: number }) {
  const entry = useRef<HTMLSpanElement>(null)
  useLineEntry(entry)
  const lanes = policyLanes(cluster.managementPolicies)
  const middle = top + ((lanes.length - 1) * laneHeight) / 2
  const height = top * 2 + (lanes.length - 1) * laneHeight
  const y = (index: number) => top + index * laneHeight
  const mark = connectionMark(cluster)
  const station: StationState = mark.tone === "failed" ? "fail" : mark.tone === "degraded" ? "warn" : mark.tone === "healthy" ? "done" : "open"
  const { inventory, satellite } = cluster
  const counted = numbersAreReal(inventory?.state) ? inventory : undefined
  const seen = satellite && since(satellite.lastSeenUnixMs, now)
  const fan = (allowed: boolean, side: "from" | "to") => lanes.map((lane, index) => lane.allowed !== allowed ? ""
    : side === "from" ? `M114 ${middle}C152 ${middle} 146 ${y(index)} 188 ${y(index)}` : `M0 ${y(index)}C42 ${y(index)} 36 ${middle} 74 ${middle}`).join("")

  return <section aria-label={`${clusterName(cluster)}, and what Paprika may do on it`} className="mt-4 lg:-ml-2 lg:grid lg:grid-cols-[188px_minmax(170px,420px)_90px_minmax(0,1fr)]" style={{ "--reach": `${height}px` } as React.CSSProperties}>
    <div className="relative hidden h-(--reach) lg:block">
      <span ref={entry} data-line-entry aria-hidden="true" className="absolute left-0 h-[5px] w-[116px] bg-line" style={{ top: middle - 2.5 }}/>
      <svg aria-hidden="true" width="188" height={height} className="absolute inset-0 fill-none" strokeWidth={4}><path d={fan(false, "from")} className="stroke-ahead" strokeDasharray="4 6"/><path d={fan(true, "from")} className="stroke-line"/></svg>
      <span className="absolute left-2" style={{ top: middle - 9 }}><Station state="done"/></span>
      <p className="absolute left-[34px] font-cond text-[26px] leading-7 font-semibold" style={{ top: middle + 14 }}>Paprika</p>
    </div>
    <div className="pt-1 lg:pt-0">
      <ul aria-label="Management policies" className="lg:relative lg:h-(--reach)">{lanes.map((lane, index) => <li key={lane.policy} className="max-lg:border-l-[5px] max-lg:border-line max-lg:pl-4 lg:absolute lg:inset-x-0" style={{ top: y(index) - 26 }}>
        <p className={cn("flex h-[26px] items-center justify-between gap-3 pr-2 text-[15px] leading-5 lg:pl-2", lane.allowed ? "font-medium" : "text-muted-foreground")}>
          <span className="truncate">{lane.words}</span>
          {lane.allowed ? <span className="flex-none font-mono text-meta font-normal text-muted-foreground">{lane.policy}</span> : <span className="flex-none text-note">Not allowed</span>}
        </p>
        <i aria-hidden="true" className={cn("hidden lg:block", lane.allowed ? "h-1 bg-line" : "mt-0 border-t-4 border-dotted border-ahead")}/>
      </li>)}</ul>
      <p className="pt-1 text-note text-(--text-secondary) lg:pl-2">{cluster.managementPolicies.length === 0
        ? "Paprika may do nothing here. It will not read or write this cluster." : "A stage may ask for less than this, and never for more."}</p>
    </div>
    <div className="relative hidden h-(--reach) lg:block">
      <svg aria-hidden="true" width="90" height={height} className="absolute inset-0 fill-none" strokeWidth={4}><path d={fan(false, "to")} className="stroke-ahead" strokeDasharray="4 6"/><path d={fan(true, "to")} className="stroke-line"/></svg>
      <span className="absolute left-[66px]" style={{ top: middle - 9 }}><Station state={station}/></span>
    </div>
    <div className="min-w-0 max-lg:pt-5 lg:pl-3" style={{ "--at": `${Math.max(0, middle - 58)}px` } as React.CSSProperties}>
      <h2 className="font-cond text-[52px] leading-[52px] font-semibold tracking-[-1.2px] [overflow-wrap:anywhere] lg:mt-(--at) xl:text-[72px] xl:leading-[68px] xl:tracking-[-1.8px]">
        <Link href={clusterDetailHref(cluster)} className="text-foreground hover:text-foreground">{clusterName(cluster)}</Link>
      </h2>
      <p className="flex flex-wrap items-center gap-x-3.5 gap-y-1 pt-2 text-(--text-secondary)"><StatusPill {...mark}/>
        <span>{modeWord(cluster.mode)}, {cluster.kubernetesVersion ? `Kubernetes ${cluster.kubernetesVersion}` : "version not reported"}</span></p>
      <dl className="flex flex-wrap gap-x-8 gap-y-3 pt-4">
        {counted && <Figure value={count.format(counted.nodeCount)} label={counted.readyNodeCount === counted.nodeCount ? "nodes, all ready" : `nodes, ${count.format(counted.readyNodeCount)} ready`}/>}
        <Figure value={count.format(cluster.applicationCount)} label="applications" href={applicationsHref(cluster)}/>
        <Figure value={count.format(cluster.targetCount)} label="targets"/>
        {counted && <Figure value={count.format(counted.runningPodCount)} label={`of ${count.format(counted.podCount)} pods run`}/>}
      </dl>
      {!counted && (inventory?.unavailableReason || inventoryReason) && <p className="pt-3 text-note text-muted-foreground">Nodes and pods cannot be counted: {inventory?.unavailableReason || inventoryReason}</p>}
      {satellite && <p className="pt-3 text-note text-(--text-secondary)">
        Its agent: {[satellite.autonomy && `autonomy ${satellite.autonomy}`, satellite.operatingState || "state not reported", seen ? `seen ${seen} ago` : "never seen"].filter(Boolean).join(", ")}.
      </p>}
    </div>
  </section>
}

function Figure({ value, label, href }: { value: string; label: string; href?: string }) {
  return <div className="flex flex-col-reverse">
    <dt className="text-note text-(--text-secondary)">{href ? <Link href={href} className="text-(--text-secondary)">{label}</Link> : label}</dt>
    <dd className="font-cond text-[36px] leading-9 font-semibold tabular-nums">{value}</dd>
  </div>
}
