import type { StationState } from "@/components/line/station"
import {
  DataState,
  DriftReason,
  FleetDriftClusterStatus,
  FleetSyncState,
  type FleetDriftResourceEntry,
  type GetFleetDriftReviewResponse,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"

export function resourceRowKey(r: FleetDriftResourceEntry): string {
  return [
    r.clusterNamespace,
    r.clusterName,
    r.applicationNamespace,
    r.applicationName,
    r.group,
    r.version,
    r.kind,
    r.resourceNamespace,
    r.resourceName,
  ].join("/")
}

export function shortFieldLabel(pointer: string): string {
  const parts = pointer.split("/").filter(Boolean)
  if (parts.length === 0) return pointer
  if (parts.length >= 2 && (parts[parts.length - 2] === "requests" || parts[parts.length - 2] === "limits")) {
    return `${parts[parts.length - 1]} ${parts[parts.length - 2].replace(/s$/, "")}`
  }
  return parts[parts.length - 1]
}

export function gvkString(r: FleetDriftResourceEntry): string {
  const gv = r.group ? `${r.group}/${r.version}` : r.version
  return gv ? `${gv} ${r.kind}` : r.kind
}

/** A cluster as a stop: its shape, its words, and the tone of the words. */
export function clusterLook(status: FleetDriftClusterStatus): {
  station: StationState
  label: string
  tone: StatusTone
} {
  switch (status) {
    case FleetDriftClusterStatus.ALIGNED:
      return { station: "done", label: "Matches Git", tone: "healthy" }
    case FleetDriftClusterStatus.DRIFTED:
      return { station: "warn", label: "Differs", tone: "degraded" }
    default:
      return { station: "next", label: "Can't tell", tone: "unknown" }
  }
}

/** Only these two carry field detail that was really read. */
export function detailWasRead(entry: FleetDriftResourceEntry): boolean {
  return entry.detailState === DataState.OK || entry.detailState === DataState.STALE
}

/** How one object stands, in the table. */
export function entryStatus(entry: FleetDriftResourceEntry): {
  label: string
  tone: StatusTone
} {
  if (entry.syncState === FleetSyncState.UNKNOWN || !detailWasRead(entry)) {
    return { label: "Can't tell", tone: "unknown" }
  }
  if (entry.syncState === FleetSyncState.OUT_OF_SYNC) {
    return { label: "Differs", tone: "degraded" }
  }
  if (entry.reason === DriftReason.IGNORED || entry.ignoredFieldCount > 0) {
    return { label: "Kept", tone: "pending" }
  }
  return { label: "Matches", tone: "healthy" }
}

/** What there is to do about it, in the detail. */
export function whatToDo(entry: FleetDriftResourceEntry): {
  label: string
  tone: StatusTone
} {
  if (!detailWasRead(entry)) return { label: "Can't be read", tone: "unknown" }
  if (entry.actionableFieldCount > 0) {
    return {
      label: `${entry.actionableFieldCount} to look at${
        entry.ignoredFieldCount > 0 ? `, ${entry.ignoredFieldCount} kept` : ""
      }`,
      tone: "degraded",
    }
  }
  if (entry.ignoredFieldCount > 0) {
    return {
      label: `Nothing, all ${entry.ignoredFieldCount} are kept on purpose`,
      tone: "pending",
    }
  }
  if (entry.reason === DriftReason.RESOURCE_MISSING) {
    return { label: "Missing in the cluster", tone: "failed" }
  }
  if (entry.reason === DriftReason.PRUNE_PENDING) {
    return { label: "Waiting to be pruned", tone: "degraded" }
  }
  return { label: "Nothing", tone: "healthy" }
}

/** The sentence under the title, for every cluster at once. */
export function fleetSay(data: GetFleetDriftReviewResponse): string {
  const clusters = data.totalClusters
  const looked = `${count(data.totalApplicationsScanned, "application")} looked at${
    data.truncated ? ", which is as many as one look takes" : ""
  }.`
  if (clusters === 0) return `${looked} No cluster was seen.`
  if (data.alignedClusters === clusters) {
    return `${looked} ${
      clusters === 1 ? "The one cluster matches" : `All ${clusters} clusters match`
    } Git.`
  }
  const parts = [
    data.driftedClusters
      ? `${data.driftedClusters} ${data.driftedClusters === 1 ? "differs" : "differ"} from Git`
      : "",
    data.unreachableClusters ? `${data.unreachableClusters} can't be read` : "",
    data.alignedClusters
      ? `${data.alignedClusters} ${data.alignedClusters === 1 ? "matches" : "match"}`
      : "",
  ].filter(Boolean)
  const list =
    parts.length < 2
      ? parts.join("")
      : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`
  return `${looked} Of ${count(clusters, "cluster")}, ${list}.`
}

function count(value: number, word: string): string {
  return `${value} ${word}${value === 1 ? "" : "s"}`
}
