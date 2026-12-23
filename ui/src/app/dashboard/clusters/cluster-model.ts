import {
  ClusterMode,
  ClusterPhase,
  FleetConnectionState,
  ResourceUnit,
  type Cluster,
  type ResourceMeter,
} from "@/gen/paprika/v1/api_pb"
import { numbersAreReal } from "@/lib/data-state"
import { mergeFleetQuery, parseFleetQuery, serializeFleetQuery } from "@/lib/fleet-query"
import type { StatusTone } from "@/lib/status-tone"

export const count = new Intl.NumberFormat("en-US")

export const clusterName = (cluster: Cluster) => cluster.displayName || cluster.identity?.name || "Unnamed cluster"
export const clusterKey = (cluster: Cluster) =>
  cluster.identity ? `${cluster.identity.namespace}/${cluster.identity.name}` : cluster.server

const modeWords: Partial<Record<ClusterMode, string>> = {
  [ClusterMode.IN_CLUSTER]: "in-cluster", [ClusterMode.DIRECT]: "direct", [ClusterMode.AGENT]: "agent",
}
export const modeWord = (mode: ClusterMode) => modeWords[mode] ?? "mode unknown"

/** The connection in one mark. A cluster can answer and still be unwell. */
export function connectionMark({ connection, phase }: Pick<Cluster, "connection" | "phase">): { tone: StatusTone; label: string } {
  switch (connection) {
    case FleetConnectionState.HEALTHY:
      return phase === ClusterPhase.UNHEALTHY ? { tone: "degraded", label: "Connected, not healthy" } : { tone: "healthy", label: "Connected" }
    case FleetConnectionState.UNHEALTHY:
      return { tone: "failed", label: "Cannot be reached" }
    case FleetConnectionState.DISABLED:
      return { tone: "pending", label: "Switched off" }
    case FleetConnectionState.NOT_CONFIGURED:
      return { tone: "unknown", label: "Not configured" }
    default:
      return { tone: "unknown", label: "Unknown" }
  }
}

/** What Paprika can be allowed to do on a cluster, in the order it happens. */
const policies = [
  ["Observe", "Look"],
  ["Apply", "Create and change"],
  ["Prune", "Remove what Git dropped"],
  ["SelfHeal", "Undo changes made by hand"],
  ["Rollout", "Move traffic"],
  ["Delete", "Delete"],
] as const

export function policyLanes(granted: readonly string[]) {
  const known = policies.map(([policy, words]) => ({ policy: policy as string, words: words as string, allowed: granted.includes(policy) }))
  const names = new Set(known.map(lane => lane.policy))
  // A newer server can grant something this page has no words for.
  return [...known, ...granted.filter(policy => !names.has(policy)).map(policy => ({ policy, words: policy, allowed: true }))]
}

export interface MeterReading {
  unit: string
  used?: number
  requested?: number
  allocatable?: number
  /** Percent of what the cluster can hand out. */
  usedShare?: number
  requestedShare?: number
  reason: string
}

/** Each part of a meter has a source of its own, so each can be missing on its own. */
export function readMeter(meter: ResourceMeter): MeterReading {
  const bytes = meter.unit === ResourceUnit.BYTES
  const read = (state: ResourceMeter["usedState"], value: number) => numbersAreReal(state) ? value / (bytes ? 2 ** 30 : 1000) : undefined
  const allocatable = read(meter.allocatableState, meter.allocatable)
  const used = read(meter.usedState, meter.used)
  const requested = read(meter.requestedState, meter.requested)
  const share = (value?: number) => value === undefined || !allocatable ? undefined : Math.round((100 * value) / allocatable)
  return { unit: bytes ? "GiB" : "cores", used, requested, allocatable, usedShare: share(used), requestedShare: share(requested), reason: meter.unavailableReason }
}

export const amount = (value: number, unit: string) => unit === "GiB" && value >= 10 ? count.format(Math.round(value)) : value.toFixed(1)

export function meterText({ unit, used, requested, allocatable }: MeterReading) {
  if (allocatable === undefined) return "Not known"
  const parts = [used === undefined ? "" : `${amount(used, unit)} in use`, requested === undefined ? "" : `${amount(requested, unit)} reserved`].filter(Boolean)
  return `${parts.length ? parts.join(", ") + ", " : ""}of ${amount(allocatable, unit)} ${unit}`
}

export const needsLook = (cluster: Cluster) =>
  cluster.connection === FleetConnectionState.UNHEALTHY || connectionMark(cluster).tone === "degraded"

/** What cannot be reached first, then the cluster most applications target. */
export const sortClusters = (clusters: readonly Cluster[]) => [...clusters].sort((a, b) =>
  Number(needsLook(b)) - Number(needsLook(a)) || Number(b.applicationCount - a.applicationCount) || clusterName(a).localeCompare(clusterName(b)) || clusterKey(a).localeCompare(clusterKey(b)))

export function clustersSay(clusters: readonly Cluster[]) {
  if (!clusters.length) return "No cluster is registered here."
  const connected = clusters.filter(cluster => cluster.connection === FleetConnectionState.HEALTHY).length
  const applications = clusters.reduce((sum, cluster) => sum + Number(cluster.applicationCount), 0)
  const first = connected === clusters.length
    ? clusters.length === 1 ? "One cluster is connected" : `All ${count.format(clusters.length)} clusters are connected`
    : `${count.format(connected)} of ${count.format(clusters.length)} ${clusters.length === 1 ? "cluster" : "clusters"} ${connected === 1 ? "is" : "are"} connected`
  const sick = clusters.filter(cluster => connectionMark(cluster).tone === "degraded").length
  const lives = applications === 0 ? "no application targets " + (clusters.length === 1 ? "it" : "them")
    : `${count.format(applications)} ${applications === 1 ? "application targets" : "applications target"} ${clusters.length === 1 ? "it" : "them"}`
  return `${first}, and ${lives}.${sick ? ` ${count.format(sick)} ${sick === 1 ? "is" : "are"} connected but not healthy.` : ""}`
}

/** The detail page is scoped by the cluster's own identity. */
export function clusterDetailHref(cluster: Cluster) {
  const { identity } = cluster
  if (!identity) return "/dashboard/clusters/"
  return `/dashboard/clusters/detail/?${new URLSearchParams({ namespace: identity.namespace, name: identity.name }).toString()}`
}

export function applicationsHref(cluster: Cluster) {
  const params = serializeFleetQuery(mergeFleetQuery(parseFleetQuery("").state, { view: "table", clusters: cluster.identity ? [cluster.identity] : [] }))
  return `/dashboard/applications/?${params.toString()}`
}

/** 30 s, 2 min, 3 h or 4 days since a moment, or nothing when it never came. */
export function since(epochMs: bigint, now: number) {
  if (!(epochMs > 0n)) return undefined
  const seconds = Math.max(0, Math.round((now - Number(epochMs)) / 1000))
  if (seconds < 60) return `${seconds} s`
  if (seconds < 3600) return `${Math.floor(seconds / 60)} min`
  if (seconds < 48 * 3600) return `${Math.floor(seconds / 3600)} h`
  return `${Math.floor(seconds / 86_400)} days`
}
