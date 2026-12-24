import { useQuery } from "@tanstack/react-query"

import {
  DataClass,
  FleetConnectionState,
  ListClustersRequest,
  type Cluster,
  type ResourceMeter,
} from "@/gen/paprika/v1/api_pb"
import { numbersAreReal, surfaceExists, useDataSourceIndex } from "@/lib/data-state"
import { getFleetClient } from "@/lib/fleet-client"
import type { FleetMatrixHeader } from "@/lib/fleet-client"

/** Reservations past this share of a cluster are worth a look. */
const NEARLY_FULL = 0.85

/** The clusters with their capacity, once the server says it knows any. */
export function useMapClusters(): readonly Cluster[] {
  const client = getFleetClient()
  const probe = useDataSourceIndex(client)
  const known = [DataClass.CLUSTER_CAPACITY, DataClass.CLUSTER_INVENTORY].some(
    (dataClass) => surfaceExists(probe.reading(dataClass)?.state)
  )
  const clusters = useQuery({
    queryKey: ["fleet", "map-clusters"],
    queryFn: async ({ signal }) =>
      (
        await client.listClusters(
          new ListClustersRequest({ includeCapacity: true }),
          { signal }
        )
      ).clusters,
    enabled: known,
    staleTime: 30_000,
  })
  return clusters.data ?? []
}

export function clusterOf(
  column: FleetMatrixHeader,
  clusters: readonly Cluster[]
): Cluster | undefined {
  const { object } = column
  if (!object) return undefined
  return clusters.find(
    ({ identity }) =>
      identity?.namespace === object.namespace && identity.name === object.name
  )
}

export type Measure = "used" | "requested"

/**
 * One drawing, one measure: what is in use if any cluster reports that,
 * otherwise what is reserved. Bars of different things beside each other would
 * compare nothing.
 */
export function measureFor(clusters: readonly Cluster[]): Measure | undefined {
  const meters = clusters.flatMap(({ capacity }) =>
    [capacity?.cpu, capacity?.memory].filter((meter) => meter !== undefined)
  )
  if (meters.some((meter) => shareOf(meter, "used") !== undefined)) return "used"
  if (meters.some((meter) => shareOf(meter, "requested") !== undefined)) {
    return "requested"
  }
  return undefined
}

/** A share of what the cluster can give, or `undefined` when it is not known. */
export function shareOf(
  meter: ResourceMeter | undefined,
  measure: Measure
): number | undefined {
  if (!meter || meter.allocatable <= 0 || !numbersAreReal(meter.allocatableState)) {
    return undefined
  }
  const state = measure === "used" ? meter.usedState : meter.requestedState
  if (!numbersAreReal(state)) return undefined
  return meter[measure] / meter.allocatable
}

export interface WatchItem {
  key: string
  cluster: Cluster
  name: string
  title: string
  detail: string
  tone: "failed" | "degraded"
}

/** What on the map is worth a look, from what the clusters themselves report. */
export function toWatch(clusters: readonly Cluster[]): WatchItem[] {
  return clusters.flatMap((cluster) => {
    const name = cluster.displayName || cluster.identity?.name || "A cluster"
    const key = `${cluster.identity?.namespace ?? ""}/${cluster.identity?.name ?? cluster.server}`
    const items: WatchItem[] = []
    if (cluster.connection === FleetConnectionState.UNHEALTHY) {
      const why = cluster.conditions.find(
        (condition) => condition.type === "Ready" && condition.status === "False"
      )?.message
      items.push({
        key: `${key}/connection`,
        cluster,
        name,
        title: `${name} does not answer`,
        detail: why ? `${why.replace(/\.$/, "")}.` : "Its last health check failed.",
        tone: "failed",
      })
    }
    for (const [what, meter] of [
      ["memory", cluster.capacity?.memory],
      ["processor", cluster.capacity?.cpu],
    ] as const) {
      const share = shareOf(meter, "requested")
      if (share === undefined || share <= NEARLY_FULL) continue
      items.push({
        key: `${key}/${what}`,
        cluster,
        name,
        title: `${name} is nearly full`,
        detail: `${Math.round(share * 100)}% of its ${what} is reserved.`,
        tone: "degraded",
      })
    }
    return items
  })
}
