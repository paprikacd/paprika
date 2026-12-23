import { Roster, RosterCell, RosterHead, RosterRow } from "@/components/line/roster"
import type { Cluster, ClusterProvider, ResourceMeter } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"
import { count, meterText, readMeter, since } from "./cluster-model"

/** Above this share of what a cluster can hand out, what is reserved needs a look. */
const tight = 85

export function ClusterUse({ label, meter }: { label: string; meter: ResourceMeter }) {
  const reading = readMeter(meter)
  const { usedShare, requestedShare } = reading
  const hot = requestedShare !== undefined && requestedShare > tight
  return <div className="pt-3">
    <p className="mb-2 flex flex-wrap items-baseline justify-between gap-x-4">
      <span className="font-cond text-count leading-6 font-semibold">{label}</span>
      <span className={cn("text-note tabular-nums", hot ? "font-medium text-status-degraded-text" : "text-(--text-secondary)")}>{meterText(reading)}</span>
    </p>
    {reading.allocatable !== undefined && <div role="meter" aria-valuemin={0} aria-valuemax={100} aria-valuenow={usedShare}
      aria-label={`${label}: ${usedShare === undefined ? "use not measured" : `${usedShare} percent in use`}, ${requestedShare === undefined ? "reserved not known" : `${requestedShare} percent reserved`}`}
      className="relative h-2.5 bg-inset">
      {usedShare !== undefined && <i className="absolute inset-y-0 left-0 bg-line" style={{ width: `${Math.min(100, usedShare)}%` }}/>}
      {requestedShare !== undefined && <i className={cn("absolute -inset-y-1 w-0.5", hot ? "bg-status-degraded-text" : "bg-line")} style={{ left: `calc(${Math.min(100, requestedShare)}% - 1px)` }}/>}
    </div>}
    {reading.reason && (reading.used === undefined || reading.allocatable === undefined) && <p className="pt-1.5 text-note text-muted-foreground">{reading.reason}</p>}
  </div>
}

export function NodePools({ provider }: { provider: ClusterProvider }) {
  return <Roster label="Node pools">
    <thead><tr><RosterHead>Pool</RosterHead><RosterHead end>Machines</RosterHead><RosterHead>Size</RosterHead><RosterHead end>Grows</RosterHead></tr></thead>
    <tbody>{provider.nodePools.map(pool => <RosterRow key={pool.name}>
      <th scope="row" className="h-11 border-b border-rule pr-4 text-left font-cond text-count font-semibold [overflow-wrap:anywhere]">{pool.name}</th>
      <RosterCell end>{count.format(pool.nodeCount)}</RosterCell>
      <RosterCell className="font-mono text-note [overflow-wrap:anywhere]">{pool.machineType || "not reported"}</RosterCell>
      <RosterCell end className="whitespace-nowrap">{!pool.autoScaled ? "Fixed" : pool.maxNodes > 0 ? `${pool.minNodes} to ${pool.maxNodes}` : "By itself"}</RosterCell>
    </RosterRow>)}</tbody>
  </Roster>
}

/** What the agent on the cluster last said. A state it never sent is named as missing. */
export function satelliteFacts(satellite: NonNullable<Cluster["satellite"]>, now: number) {
  const seen = since(satellite.lastSeenUnixMs, now)
  return [
    { label: "Autonomy", value: satellite.autonomy || "not reported" },
    { label: "Operating state", value: satellite.operatingState || "not reported" },
    { label: "Last seen", value: seen ? `${seen} ago` : "never" },
    { label: "On its own since", value: satellite.autonomousSinceUnixMs > 0n ? new Date(Number(satellite.autonomousSinceUnixMs)).toLocaleString() : "It is not on its own" },
  ]
}
