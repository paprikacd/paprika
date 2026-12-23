"use client"

import Link from "next/link"

import { StatusPill } from "@/components/ui/status-chip"
import {
  ClusterMode,
  CostBasis,
  FleetConnectionState,
  type Cluster,
  type CostSummary,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"

import { UnavailableNote } from "./data-notice"
import { numbersAreReal, plural } from "./data-state"
import { BoardEmpty, BoardFootnote } from "./overview-board"
import { RoomMeter } from "./room-meter"

const MODE_LABELS: Record<ClusterMode, string> = {
  [ClusterMode.UNSPECIFIED]: "",
  [ClusterMode.IN_CLUSTER]: "in-cluster",
  [ClusterMode.DIRECT]: "reached directly",
  [ClusterMode.AGENT]: "reached by its agent",
}

function connectionPill(
  connection: FleetConnectionState
): { tone: StatusTone; label: string } | null {
  switch (connection) {
    case FleetConnectionState.HEALTHY:
      return { tone: "healthy", label: "Connected" }
    case FleetConnectionState.UNHEALTHY:
      return { tone: "degraded", label: "Not answering" }
    case FleetConnectionState.DISABLED:
      return { tone: "unknown", label: "Disabled" }
    default:
      return null
  }
}

/**
 * Spend is only ever shown with its basis attached. A rate-card figure is an
 * estimate derived from requests or allocatable capacity; a billing figure is
 * what the invoice said. Rendering them identically would make an estimate
 * indistinguishable from a measurement.
 */
export function formatCost(cost: CostSummary | undefined): string | null {
  if (!cost || !numbersAreReal(cost.state)) return null
  const amount = new Intl.NumberFormat("en", {
    style: "currency",
    currency: cost.currency || "USD",
    notation: "compact",
    minimumFractionDigits: 0,
    maximumFractionDigits: 1,
  }).format(cost.monthlyAmount)
  const estimate =
    cost.basis === CostBasis.RATE_CARD_REQUESTED ||
    cost.basis === CostBasis.RATE_CARD_ALLOCATABLE
  return `${estimate ? "about " : ""}${amount} a month`
}

/**
 * A control plane can drive more clusters than a summary column should draw.
 * The first shows its meters, a few more get a line each, and the full list
 * is a page of its own.
 */
const MAX_CLUSTERS = 5
const MAX_METERED = 1

/** Degraded first, then disabled, then healthy: the ones needing a look lead. */
const CONNECTION_ORDER: Record<number, number> = {
  [FleetConnectionState.UNHEALTHY]: 0,
  [FleetConnectionState.DISABLED]: 1,
  [FleetConnectionState.HEALTHY]: 2,
}

function connectionRank(cluster: Cluster): number {
  return CONNECTION_ORDER[cluster.connection] ?? 3
}

/**
 * How much room the clusters have left.
 *
 * The column exists only when a cluster projection does. Within it, every
 * figure is gated separately: node and pod counts come from the inventory
 * collector, the meters from the capacity collector, spend from a cost source.
 * A cluster whose node RBAC is denied still shows its name, its connection and
 * its application count; it just does not claim to know how many nodes it has.
 */
export function ClustersBoard({
  clusters,
  total = clusters.length,
}: {
  clusters: readonly Cluster[]
  /** Clusters the server knows, when it sent only some of them. */
  total?: number
}) {
  if (clusters.length === 0) {
    return <BoardEmpty>No cluster is registered here.</BoardEmpty>
  }

  const ordered = [...clusters].sort(
    (left, right) => connectionRank(left) - connectionRank(right)
  )
  const shown = ordered.slice(0, MAX_CLUSTERS)
  const names = shown.map(clusterName)

  return (
    <>
      <ul className="list-none">
        {shown.map((cluster, index) => (
          <ClusterRow
            key={clusterKey(cluster)}
            cluster={cluster}
            // Two clusters may carry one display name; the namespace tells them apart.
            named={names.indexOf(names[index]) !== names.lastIndexOf(names[index])}
            metered={index < MAX_METERED}
          />
        ))}
      </ul>
      {shown.length < total ? (
        <BoardFootnote>
          {shown.length} of {total} clusters, the ones in trouble first.{" "}
          <Link href="/dashboard/clusters/">See them all</Link>
        </BoardFootnote>
      ) : null}
    </>
  )
}

function clusterKey(cluster: Cluster): string {
  const identity = cluster.identity
  return identity ? `${identity.namespace}/${identity.name}` : cluster.server
}

function clusterName(cluster: Cluster): string {
  return cluster.displayName || cluster.identity?.name || "name not reported"
}

function clusterHref(cluster: Cluster): string {
  const identity = cluster.identity
  if (!identity) return "/dashboard/clusters/"
  const params = new URLSearchParams({
    namespace: identity.namespace,
    name: identity.name,
  })
  return `/dashboard/clusters/detail/?${params.toString()}`
}

function ClusterRow({
  cluster,
  named,
  metered,
}: {
  cluster: Cluster
  named: boolean
  metered: boolean
}) {
  const pill = connectionPill(cluster.connection)
  const capacity = cluster.capacity
  const facts = clusterFacts(cluster).join(", ")
  const inventory = cluster.inventory
  const meters = metered ? [capacity?.cpu, capacity?.memory] : []
  const missing = new Set(
    [
      ...meters.map((meter) => meter?.unavailableReason),
      inventory && !numbersAreReal(inventory.state) ? inventory.unavailableReason : "",
    ].filter(Boolean)
  )

  return (
    <li className="border-b border-rule py-2.5 last:border-b-0">
      <p className="flex items-baseline gap-2.5">
        <Link
          href={clusterHref(cluster)}
          title={clusterKey(cluster)}
          className="min-w-0 truncate font-cond text-count leading-6 font-semibold text-foreground"
        >
          {clusterName(cluster)}
        </Link>
        <span className="mr-auto text-note text-muted-foreground">
          {named ? cluster.identity?.namespace : null}
        </span>
        {pill ? <StatusPill tone={pill.tone} label={pill.label} /> : null}
      </p>
      {metered && capacity?.cpu ? <RoomMeter label="Processor" meter={capacity.cpu} /> : null}
      {metered && capacity?.memory ? (
        <RoomMeter label="Memory" meter={capacity.memory} />
      ) : null}
      <p className="mt-1 text-note text-muted-foreground">{facts}</p>
      {[...missing].map((reason) => (
        <UnavailableNote key={reason} reason={reason ?? ""} />
      ))}
    </li>
  )
}

function clusterFacts(cluster: Cluster): string[] {
  const inventory = cluster.inventory
  const facts: string[] = []
  if (inventory && numbersAreReal(inventory.state)) {
    facts.push(
      `${inventory.nodeCount} ${plural(inventory.nodeCount, "node")}`,
      `${inventory.podCount} ${plural(inventory.podCount, "pod")}`
    )
  }
  const applications = Number(cluster.applicationCount)
  const targets = Number(cluster.targetCount)
  facts.push(`${applications} ${plural(applications, "app")}`)
  if (targets !== applications) facts.push(`${targets} ${plural(targets, "target")}`)
  const cost = formatCost(cluster.cost)
  if (cost) facts.push(cost)
  if (cluster.kubernetesVersion) facts.push(cluster.kubernetesVersion)
  if (MODE_LABELS[cluster.mode]) facts.push(MODE_LABELS[cluster.mode])
  return facts
}
