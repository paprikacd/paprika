"use client"

import type { QueryClient } from "@tanstack/react-query"
import { Code, ConnectError } from "@connectrpc/connect"

import {
  ATTENTION_LIMIT,
  defaultOverviewClient,
  OVERVIEW_SAMPLE_SIZE,
  type OverviewClient,
} from "@/components/overview/use-overview-data"
import {
  GetClusterRequest,
  GetClusterResponse,
  GetRolloutRequest,
  GetRolloutResponse,
  ListClustersRequest,
  ListRolloutsRequest,
  type Cluster,
  type Rollout,
} from "@/gen/paprika/v1/api_pb"
import { DATA_SOURCES_QUERY_KEY, indexDataSources } from "@/lib/data-state"
import {
  getFleetClient,
  queryApplications,
  toQueryApplicationsRequest,
  type FleetApplicationSummary,
  type FleetApplicationsPage,
} from "@/lib/fleet-client"
import { mergeFleetApplicationPages } from "@/lib/fleet-pages"
import {
  DEFAULT_FLEET_QUERY,
  mergeFleetQuery,
  serializeFleetQuery,
} from "@/lib/fleet-query"
import { QUERY_STALE_TIME } from "@/lib/query-provider"
import {
  applicationClient,
  applicationQueryKey,
  queryApplicationObservation,
} from "@/lib/use-application-data"

const FLEET_TABLE_PAGE_SIZE = 100

function shouldSkipPrefetch(): boolean {
  if (typeof window === "undefined") return true
  if (Boolean(process.env.NEXT_PUBLIC_PAPRIKA_DEMO_HOME)) return true
  const nav = typeof navigator !== "undefined"
    ? (navigator as Navigator & { connection?: { saveData?: boolean } })
    : undefined
  return Boolean(nav?.connection?.saveData)
}

function normalizeRoutePath(href: string): string {
  const path = href.split("?")[0]?.split("#")[0] ?? ""
  return path.replace(/\/+$/, "") || "/"
}

export interface PrefetchDependencies {
  overviewClient?: OverviewClient
  fetchFleetPage?: (signal?: AbortSignal) => Promise<FleetApplicationsPage>
  fetchApplication?: (
    namespace: string,
    name: string,
    signal?: AbortSignal,
  ) => Promise<unknown>
  fetchObservation?: (
    namespace: string,
    name: string,
    signal?: AbortSignal,
  ) => Promise<unknown>
  /** Pre-fetched summary already in memory (e.g. from Overview or Fleet Table). */
  seedSummary?: FleetApplicationSummary
  /** Snapshot generation associated with `seedSummary` (default 0). */
  indexGeneration?: bigint
  /** Optional cluster fetcher overrides for unit tests. */
  fetchConsoleClusters?: (signal?: AbortSignal) => Promise<{ clusters: Cluster[]; includesUnreferenced: boolean }>
  fetchCluster?: (namespace: string, name: string, signal?: AbortSignal) => Promise<GetClusterResponse>
  seedCluster?: Cluster
  /** Optional rollout fetcher overrides for unit tests. */
  fetchRollouts?: (signal?: AbortSignal) => Promise<unknown>
  fetchRollout?: (namespace: string, name: string, signal?: AbortSignal) => Promise<GetRolloutResponse>
  seedRollout?: Rollout
  /** Optional workloads / compute / observability fetcher overrides for unit tests. */
  fetchWorkloads?: (signal?: AbortSignal) => Promise<unknown>
  fetchCompute?: (signal?: AbortSignal) => Promise<unknown>
  fetchObservabilityProviders?: (signal?: AbortSignal) => Promise<unknown>
  fetchObservabilityProviderTypes?: (signal?: AbortSignal) => Promise<unknown>
}

interface ApplicationObservationCacheEntry {
  summary: FleetApplicationSummary | undefined
  indexGeneration: bigint
}

/**
 * Seeds the application detail fleet-observation cache entry from a summary
 * already fetched by Overview or Fleet Table, avoiding a redundant
 * `QueryApplications` round trip on navigation while never overwriting a newer
 * snapshot generation.
 */
export function seedApplicationObservation(
  queryClient: QueryClient,
  summary: FleetApplicationSummary,
  indexGeneration: bigint = BigInt(0),
): void {
  const identity = summary.identity
  if (!identity?.namespace || !identity.name) return
  const key = [...applicationQueryKey(identity.namespace, identity.name), "fleet"] as const
  queryClient.setQueryData<ApplicationObservationCacheEntry>(key, (existing) => {
    if (existing?.summary && existing.indexGeneration > indexGeneration) {
      return existing
    }
    return {
      summary,
      indexGeneration:
        indexGeneration > BigInt(0)
          ? indexGeneration
          : (existing?.indexGeneration ?? BigInt(0)),
    }
  })
}

/**
 * Warms TanStack Query caches on navigation hover/focus for primary fleet
 * routes. Uses the exact same query keys and shapes as the target views so
 * already-fresh caches incur zero network traffic.
 */
export function prefetchRouteData(
  queryClient: QueryClient,
  href: string,
  deps: PrefetchDependencies = {},
): void {
  if (shouldSkipPrefetch()) return

  const overview = deps.overviewClient ?? defaultOverviewClient
  const route = normalizeRoutePath(href)

  if (route === "/dashboard") {
    const sampleState = mergeFleetQuery(DEFAULT_FLEET_QUERY, {
      view: "table",
      sort: "impact",
      direction: "desc",
    })
    const scopeKey = serializeFleetQuery(sampleState).toString()

    void queryClient.prefetchQuery({
      queryKey: DATA_SOURCES_QUERY_KEY,
      staleTime: QUERY_STALE_TIME.STATIC_META_MS,
      queryFn: async ({ signal }) => {
        const response = await overview.getDataSources(signal)
        return {
          index: indexDataSources(response.sources),
          indexGeneration: response.indexGeneration ?? BigInt(0),
        }
      },
    })
    void queryClient.prefetchQuery({
      queryKey: ["overview", "system-status"],
      staleTime: QUERY_STALE_TIME.STANDARD_MS,
      queryFn: ({ signal }) => overview.getSystemStatus(ATTENTION_LIMIT, signal),
    })
    void queryClient.prefetchQuery({
      queryKey: ["overview", "applications", scopeKey],
      staleTime: QUERY_STALE_TIME.STANDARD_MS,
      queryFn: ({ signal }) =>
        overview.queryApplications(sampleState, OVERVIEW_SAMPLE_SIZE, signal),
    })
    return
  }

  if (route === "/dashboard/applications") {
    const tableState = mergeFleetQuery(DEFAULT_FLEET_QUERY, { view: "table" })
    const requestJson = toQueryApplicationsRequest(tableState, {
      pageSize: FLEET_TABLE_PAGE_SIZE,
    }).toJsonString()
    const fetchPage =
      deps.fetchFleetPage ??
      ((signal?: AbortSignal) =>
        queryApplications(tableState, {
          pageSize: FLEET_TABLE_PAGE_SIZE,
          signal,
        }))

    void queryClient.prefetchQuery({
      queryKey: ["fleet", "applications", "table", requestJson],
      staleTime: QUERY_STALE_TIME.STANDARD_MS,
      queryFn: async ({ signal }) => {
        const page = await fetchPage(signal)
        const pages = [page]
        return {
          kind: "applications" as const,
          view: "table" as const,
          pages,
          applications: mergeFleetApplicationPages(pages),
          facets: page.facets,
          total: page.total,
          indexGeneration: page.indexGeneration,
        }
      },
    })
    return
  }

  if (route === "/dashboard/clusters") {
    const fetchClusters =
      deps.fetchConsoleClusters ??
      (async (signal?: AbortSignal) => {
        const client = getFleetClient()
        try {
          const response = await client.listClusters(
            new ListClustersRequest({ includeCapacity: true, includeUnreferenced: true }),
            { signal },
          )
          return { clusters: response.clusters, includesUnreferenced: true }
        } catch (error) {
          if (error instanceof ConnectError && error.code === Code.PermissionDenied) {
            const response = await client.listClusters(
              new ListClustersRequest({ includeCapacity: true }),
              { signal },
            )
            return { clusters: response.clusters, includesUnreferenced: false }
          }
          throw error
        }
      })

    void queryClient.prefetchQuery({
      queryKey: ["console", "clusters"],
      staleTime: QUERY_STALE_TIME.STANDARD_MS,
      queryFn: ({ signal }) => fetchClusters(signal),
    })
    return
  }

  if (route === "/dashboard/rollouts") {
    const fetchRollouts =
      deps.fetchRollouts ??
      ((signal?: AbortSignal) =>
        getFleetClient().listRollouts(new ListRolloutsRequest({}), { signal }))

    void queryClient.prefetchQuery({
      queryKey: ["rollouts", "list", ""],
      staleTime: QUERY_STALE_TIME.STANDARD_MS,
      queryFn: ({ signal }) => fetchRollouts(signal),
    })
    return
  }

  if (route === "/dashboard/workloads") {
    const fetchWorkloads =
      deps.fetchWorkloads ??
      ((signal?: AbortSignal) =>
        getFleetClient().listWorkloads({ namespace: "" }, { signal }))

    void queryClient.prefetchQuery({
      queryKey: ["workloads", "inventory", ""],
      staleTime: QUERY_STALE_TIME.LIVE_DETAIL_MS,
      queryFn: ({ signal }) => fetchWorkloads(signal),
    })
    return
  }

  if (route === "/dashboard/compute") {
    const fetchCompute =
      deps.fetchCompute ??
      ((signal?: AbortSignal) =>
        getFleetClient().listCompute({ namespace: "" }, { signal }))

    void queryClient.prefetchQuery({
      queryKey: ["compute", "inventory", ""],
      staleTime: QUERY_STALE_TIME.LIVE_DETAIL_MS,
      queryFn: ({ signal }) => fetchCompute(signal),
    })
    return
  }

  if (route === "/dashboard/observability") {
    const fetchProviders =
      deps.fetchObservabilityProviders ??
      ((signal?: AbortSignal) =>
        getFleetClient().listObservabilityProviders({}, { signal }))
    const fetchProviderTypes =
      deps.fetchObservabilityProviderTypes ??
      ((signal?: AbortSignal) =>
        getFleetClient().listObservabilityProviderTypes({}, { signal }))

    void queryClient.prefetchQuery({
      queryKey: ["console", "observability-providers"],
      staleTime: QUERY_STALE_TIME.STANDARD_MS,
      queryFn: ({ signal }) => fetchProviders(signal),
    })
    void queryClient.prefetchQuery({
      queryKey: ["console", "observability-provider-types"],
      staleTime: QUERY_STALE_TIME.STATIC_META_MS,
      queryFn: ({ signal }) => fetchProviderTypes(signal),
    })
  }
}

/**
 * Seeds and warms `["console", "cluster", namespace, name]` on cluster link
 * hover/focus so opening a cluster detail view renders immediately from the
 * list payload while refreshing live capacity/detail in the background.
 */
export function prefetchClusterDetail(
  queryClient: QueryClient,
  namespace: string,
  name: string,
  deps: Pick<PrefetchDependencies, "fetchCluster" | "seedCluster"> = {},
): void {
  if (!namespace || !name || shouldSkipPrefetch()) return
  const key = ["console", "cluster", namespace, name] as const
  if (deps.seedCluster) {
    queryClient.setQueryData<GetClusterResponse>(key, (existing) =>
      existing?.cluster ? existing : new GetClusterResponse({ cluster: deps.seedCluster }),
    )
  }
  const fetchCluster =
    deps.fetchCluster ??
    ((ns: string, clusterName: string, signal?: AbortSignal) =>
      getFleetClient().getCluster(new GetClusterRequest({ namespace: ns, name: clusterName }), { signal }))
  void queryClient.prefetchQuery({
    queryKey: key,
    staleTime: QUERY_STALE_TIME.LIVE_DETAIL_MS,
    queryFn: ({ signal }) => fetchCluster(namespace, name, signal),
  })
}

/**
 * Seeds and warms `["rollouts", "detail", namespace, name]` on rollout link
 * hover/focus so opening a rollout detail view renders immediately from the
 * list payload while fetching fresh step/analysis state.
 */
export function prefetchRolloutDetail(
  queryClient: QueryClient,
  namespace: string,
  name: string,
  deps: Pick<PrefetchDependencies, "fetchRollout" | "seedRollout"> = {},
): void {
  if (!namespace || !name || shouldSkipPrefetch()) return
  const key = ["rollouts", "detail", namespace, name] as const
  if (deps.seedRollout) {
    queryClient.setQueryData<GetRolloutResponse>(key, (existing) =>
      existing?.rollout ? existing : new GetRolloutResponse({ rollout: deps.seedRollout }),
    )
  }
  const fetchRollout =
    deps.fetchRollout ??
    ((ns: string, rolloutName: string, signal?: AbortSignal) =>
      getFleetClient().getRollout(new GetRolloutRequest({ namespace: ns, name: rolloutName }), { signal }))
  void queryClient.prefetchQuery({
    queryKey: key,
    staleTime: QUERY_STALE_TIME.LIVE_DETAIL_MS,
    queryFn: ({ signal }) => fetchRollout(namespace, name, signal),
  })
}

/**
 * Warms the primary application detail and fleet observation queries on link
 * hover/focus so opening an application renders without an empty loading beat.
 */
export function prefetchApplicationDetail(
  queryClient: QueryClient,
  namespace: string,
  name: string,
  deps: PrefetchDependencies = {},
): void {
  if (!namespace || !name || shouldSkipPrefetch()) return
  const key = applicationQueryKey(namespace, name)
  const fetchApp =
    deps.fetchApplication ??
    ((ns: string, appName: string, signal?: AbortSignal) =>
      applicationClient.getApplication({ namespace: ns, name: appName }, { signal }))

  if (deps.seedSummary) {
    seedApplicationObservation(queryClient, deps.seedSummary, deps.indexGeneration)
  } else {
    const fetchObs =
      deps.fetchObservation ??
      ((ns: string, appName: string, signal?: AbortSignal) =>
        queryApplicationObservation(ns, appName, signal))
    void queryClient.prefetchQuery({
      queryKey: [...key, "fleet"],
      staleTime: QUERY_STALE_TIME.LIVE_DETAIL_MS,
      queryFn: ({ signal }) => fetchObs(namespace, name, signal),
    })
  }

  void queryClient.prefetchQuery({
    queryKey: [...key, "application"],
    staleTime: QUERY_STALE_TIME.LIVE_DETAIL_MS,
    queryFn: ({ signal }) => fetchApp(namespace, name, signal),
  })
}
