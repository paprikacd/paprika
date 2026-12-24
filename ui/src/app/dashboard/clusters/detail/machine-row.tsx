"use client"

import { useRef, useState } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Seg } from "@/components/ui/seg"
import type { Cluster } from "@/gen/paprika/v1/api_pb"
import { numbersAreReal } from "@/lib/data-state"
import { count, meterText, readMeter } from "../cluster-model"

type Resource = "cpu" | "memory"

/** More machines than this are drawn as one box for each pool. */
const drawable = 24

export interface MachineGroup {
  name: string
  note: string
  machines: number
  /** How wide each machine is beside the others. */
  weight: number
}

/** The cluster's machines by pool, or as one group when no pool is reported. */
export function machineGroups(cluster: Cluster, resource: Resource): MachineGroup[] {
  const pools = cluster.provider?.nodePools.filter(pool => pool.nodeCount > 0) ?? []
  const size = (pool: (typeof pools)[number]) => Number(resource === "cpu" ? pool.allocatableCpuMillis : pool.allocatableMemoryBytes) / pool.nodeCount
  // Without a size for every pool the widths would lie, so all are the same.
  const sized = pools.length > 0 && pools.every(pool => size(pool) > 0)
  const smallest = sized ? Math.min(...pools.map(size)) : 1
  if (pools.length) {
    return pools.map(pool => ({
      name: pool.name, machines: pool.nodeCount, weight: sized ? size(pool) / smallest : 1,
      note: [`${count.format(pool.nodeCount)} ${pool.nodeCount === 1 ? "machine" : "machines"}`, pool.autoScaled && pool.maxNodes > 0 ? `grows from ${pool.minNodes} to ${pool.maxNodes}` : "", pool.machineType].filter(Boolean).join(", "),
    }))
  }
  const nodes = numbersAreReal(cluster.inventory?.state) ? cluster.inventory?.nodeCount ?? 0 : 0
  return nodes > 0 ? [{ name: "", machines: nodes, weight: 1, note: `${count.format(nodes)} ${nodes === 1 ? "machine" : "machines"}. No pool is reported.` }] : []
}

/**
 * The line runs through the cluster's machines. How full they are is only
 * reported for the cluster as a whole, so the level goes across all of them
 * and not into each one.
 */
export function MachineRow({ cluster }: { cluster: Cluster }) {
  const track = useRef<HTMLDivElement>(null)
  useLineEntry(track)
  const [resource, setResource] = useState<Resource>("cpu")
  const meter = cluster.capacity?.[resource]
  const reading = meter && readMeter(meter)
  const groups = machineGroups(cluster, resource)
  const each = groups.reduce((sum, group) => sum + group.machines, 0) <= drawable
  const { usedShare, requestedShare } = reading ?? {}

  return <section aria-label="Its machines, and how full they are together">
    <div className="flex flex-wrap items-center gap-x-[18px] gap-y-2 pt-3.5">
      <Seg label="Measure" value={resource} onValueChange={setResource} options={[{ value: "cpu", label: "Processor" }, { value: "memory", label: "Memory" }]}/>
      <p className="text-[15px] leading-[22px] tabular-nums">{reading ? meterText(reading) : "How full it is was not reported."}</p>
    </div>
    <div className="relative mt-4 h-[148px] lg:-ml-2" role="img" aria-label={[groups.map(group => `${group.name} ${group.note}`).join("; "), usedShare === undefined ? "" : `${usedShare} percent in use`, requestedShare === undefined ? "" : `${requestedShare} percent reserved`].filter(Boolean).join(". ")}>
      <div ref={track} data-line-entry className="absolute inset-x-0 top-[71.5px] h-[5px] bg-line"/>
      <div className="absolute inset-y-0 right-0 left-3 flex gap-3 sm:left-6">
        {groups.flatMap(group => each
          ? Array.from({ length: group.machines }, (_, index) => <Box key={`${group.name}:${index}`} grow={group.weight}/>)
          : [<Box key={group.name} grow={group.machines * group.weight}><b className="font-cond text-count font-semibold">{count.format(group.machines)}</b></Box>])}
      </div>
      {usedShare !== undefined && <div className="absolute right-0 bottom-0 left-3 bg-line text-background sm:left-6" style={{ height: `${Math.min(100, usedShare)}%` }}>
        {usedShare >= 18 && <b className="absolute bottom-1.5 left-3 font-cond text-board leading-7 font-semibold">{usedShare}% in use, over all of them</b>}
      </div>}
      {requestedShare !== undefined && <i className="absolute right-0 left-1 border-t-2 border-dashed border-chart-2 sm:left-4" style={{ bottom: `${Math.min(100, requestedShare)}%` }}/>}
    </div>
    <div className="flex flex-wrap gap-x-7 gap-y-1 pt-2.5 text-note text-(--text-secondary) lg:pl-4">
      {groups.map(group => <p key={group.name}>{group.name && <b className="mr-2 font-cond text-count leading-6 font-semibold text-foreground">{group.name}</b>}{group.note}</p>)}
      {usedShare !== undefined && usedShare < 18 && <p>{usedShare}% in use, over all of them</p>}
      {requestedShare !== undefined && <p className="flex items-center gap-2"><i aria-hidden="true" className="w-[22px] border-t-2 border-dashed border-chart-2"/>{requestedShare}% reserved, over all of them</p>}
    </div>
  </section>
}

function Box({ grow, children }: { grow: number; children?: React.ReactNode }) {
  return <div className="flex min-w-0 items-start justify-center rounded-[4px] border-2 border-line bg-background pt-2" style={{ flexGrow: grow, flexBasis: 0 }}>{children}</div>
}
