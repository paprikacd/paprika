import { QueryClient } from "@tanstack/react-query"
import { afterEach, describe, expect, it, vi } from "vitest"

import {
  ApplicationSummary,
  Cluster,
  GetClusterResponse,
  GetDataSourcesResponse,
  GetRolloutResponse,
  GetSystemStatusResponse,
  ListClustersResponse,
  ListRolloutsResponse,
  QueryApplicationsResponse,
  Rollout,
} from "@/gen/paprika/v1/api_pb"
import type { OverviewClient } from "@/components/overview/use-overview-data"
import { DATA_SOURCES_QUERY_KEY } from "@/lib/data-state"
import {
  fromApplicationSummary,
  toQueryApplicationsRequest,
  type FleetApplicationsPage,
} from "@/lib/fleet-client"
import { DEFAULT_FLEET_QUERY, mergeFleetQuery, serializeFleetQuery } from "@/lib/fleet-query"
import {
  prefetchApplicationDetail,
  prefetchClusterDetail,
  prefetchRolloutDetail,
  prefetchRouteData,
  seedApplicationObservation,
} from "./prefetch"
import { applicationQueryKey } from "./use-application-data"

function stubOverviewClient(): OverviewClient {
  return {
    getDataSources: vi.fn(async () => new GetDataSourcesResponse({ sources: [], indexGeneration: BigInt(9) })),
    getSystemStatus: vi.fn(async () => new GetSystemStatusResponse({ total: BigInt(12), indexGeneration: BigInt(9) })),
    queryApplications: vi.fn(async () => new QueryApplicationsResponse({ total: BigInt(12), indexGeneration: BigInt(9) })),
    listRollouts: vi.fn(),
    listRolloutHistory: vi.fn(),
    listSourceEvents: vi.fn(),
    listClusters: vi.fn(async () => new ListClustersResponse({ clusters: [], total: BigInt(3) })),
  }
}

describe("route and application prefetch helpers", () => {
  const originalConnection = (navigator as Navigator & { connection?: unknown }).connection

  afterEach(() => {
    Object.defineProperty(navigator, "connection", {
      configurable: true,
      value: originalConnection,
    })
  })

  it("warms overview query keys matching useOverviewData", async () => {
    const queryClient = new QueryClient()
    const overviewClient = stubOverviewClient()

    prefetchRouteData(queryClient, "/dashboard/", { overviewClient })

    await vi.waitFor(() => {
      expect(queryClient.getQueryData(DATA_SOURCES_QUERY_KEY)).toBeDefined()
      expect(queryClient.getQueryData(["overview", "system-status"])).toBeDefined()
      const sampleState = mergeFleetQuery(DEFAULT_FLEET_QUERY, {
        view: "table",
        sort: "impact",
        direction: "desc",
      })
      const scopeKey = serializeFleetQuery(sampleState).toString()
      expect(queryClient.getQueryData(["overview", "applications", scopeKey])).toBeDefined()
    })
    expect(overviewClient.getSystemStatus).toHaveBeenCalledTimes(1)
  })

  it("warms fleet applications table query key matching useFleetData", async () => {
    const queryClient = new QueryClient()
    const page: FleetApplicationsPage = {
      applications: [],
      facets: [],
      total: BigInt(5),
      nextCursor: "",
      indexGeneration: BigInt(11),
    }
    const fetchFleetPage = vi.fn(async () => page)

    prefetchRouteData(queryClient, "/dashboard/applications/", { fetchFleetPage })

    const tableState = mergeFleetQuery(DEFAULT_FLEET_QUERY, { view: "table" })
    const requestJson = toQueryApplicationsRequest(tableState, { pageSize: 100 }).toJsonString()
    await vi.waitFor(() => {
      expect(queryClient.getQueryData(["fleet", "applications", "table", requestJson])).toMatchObject({
        kind: "applications",
        view: "table",
        total: BigInt(5),
      })
    })
  })

  it("warms application detail and fleet observation queries", async () => {
    const queryClient = new QueryClient()
    const fetchApplication = vi.fn(async () => ({ application: { name: "checkout" } }))
    const fetchObservation = vi.fn(async () => ({ summary: undefined, indexGeneration: BigInt(4) }))

    prefetchApplicationDetail(queryClient, "prod", "checkout", {
      fetchApplication,
      fetchObservation,
    })

    const key = applicationQueryKey("prod", "checkout")
    await vi.waitFor(() => {
      expect(queryClient.getQueryData([...key, "application"])).toEqual({ application: { name: "checkout" } })
      expect(queryClient.getQueryData([...key, "fleet"])).toEqual({ summary: undefined, indexGeneration: BigInt(4) })
    })
  })

  it("skips prefetching when navigator.connection.saveData is enabled", () => {
    Object.defineProperty(navigator, "connection", {
      configurable: true,
      value: { saveData: true },
    })
    const queryClient = new QueryClient()
    const overviewClient = stubOverviewClient()

    prefetchRouteData(queryClient, "/dashboard/", { overviewClient })
    expect(overviewClient.getSystemStatus).not.toHaveBeenCalled()
    expect(overviewClient.getDataSources).not.toHaveBeenCalled()
  })

  it("seeds application observation from an in-memory summary without refetching and preserves newer generations", async () => {
    const queryClient = new QueryClient()
    const summaryV5 = fromApplicationSummary(
      new ApplicationSummary({
        identity: { namespace: "prod", name: "checkout" },
        currentStage: "prod",
      }),
    )
    const summaryV3 = fromApplicationSummary(
      new ApplicationSummary({
        identity: { namespace: "prod", name: "checkout" },
        currentStage: "staging",
      }),
    )
    const fetchApplication = vi.fn(async () => ({ application: { name: "checkout" } }))
    const fetchObservation = vi.fn(async () => ({ summary: undefined, indexGeneration: BigInt(99) }))

    prefetchApplicationDetail(queryClient, "prod", "checkout", {
      fetchApplication,
      fetchObservation,
      seedSummary: summaryV5,
      indexGeneration: BigInt(5),
    })

    const key = applicationQueryKey("prod", "checkout")
    expect(queryClient.getQueryData([...key, "fleet"])).toEqual({
      summary: summaryV5,
      indexGeneration: BigInt(5),
    })
    expect(fetchObservation).not.toHaveBeenCalled()

    // Older generation seed must not regress a newer cached generation.
    seedApplicationObservation(queryClient, summaryV3, BigInt(3))
    expect(queryClient.getQueryData([...key, "fleet"])).toEqual({
      summary: summaryV5,
      indexGeneration: BigInt(5),
    })

    await vi.waitFor(() => {
      expect(queryClient.getQueryData([...key, "application"])).toEqual({ application: { name: "checkout" } })
    })
  })

  it("warms clusters and rollouts route queries and seeds detail views on hover", async () => {
    const queryClient = new QueryClient()
    const cluster = new Cluster({ identity: { namespace: "paprika-system", name: "prod-eu" } })
    const rollout = new Rollout({ namespace: "prod", name: "checkout-rollout" })

    const fetchConsoleClusters = vi.fn(async () => ({ clusters: [cluster], includesUnreferenced: true }))
    const fetchRollouts = vi.fn(async () => new ListRolloutsResponse({ rollouts: [rollout] }))

    prefetchRouteData(queryClient, "/dashboard/clusters/", { fetchConsoleClusters })
    prefetchRouteData(queryClient, "/dashboard/rollouts/", { fetchRollouts })

    await vi.waitFor(() => {
      expect(queryClient.getQueryData(["console", "clusters"])).toMatchObject({
        clusters: [cluster],
        includesUnreferenced: true,
      })
      expect(queryClient.getQueryData(["rollouts", "list", ""])).toBeDefined()
    })

    const fetchCluster = vi.fn(async () => new GetClusterResponse({ cluster }))
    const fetchRollout = vi.fn(async () => new GetRolloutResponse({ rollout }))
    prefetchClusterDetail(queryClient, "paprika-system", "prod-eu", { seedCluster: cluster, fetchCluster })
    prefetchRolloutDetail(queryClient, "prod", "checkout-rollout", { seedRollout: rollout, fetchRollout })

    expect(queryClient.getQueryData<GetClusterResponse>(["console", "cluster", "paprika-system", "prod-eu"])?.cluster).toBe(cluster)
    expect(queryClient.getQueryData<GetRolloutResponse>(["rollouts", "detail", "prod", "checkout-rollout"])?.rollout).toBe(rollout)
  })

  it("warms workloads, compute, and observability route queries on hover", async () => {
    const queryClient = new QueryClient()
    const fetchWorkloads = vi.fn(async () => ({ workloads: [] }))
    const fetchCompute = vi.fn(async () => ({ nodes: [], pods: [] }))
    const fetchObservabilityProviders = vi.fn(async () => ({ items: [], total: 0 }))
    const fetchObservabilityProviderTypes = vi.fn(async () => ({ types: [] }))

    prefetchRouteData(queryClient, "/dashboard/workloads/", { fetchWorkloads })
    prefetchRouteData(queryClient, "/dashboard/compute/", { fetchCompute })
    prefetchRouteData(queryClient, "/dashboard/observability/", {
      fetchObservabilityProviders,
      fetchObservabilityProviderTypes,
    })

    await vi.waitFor(() => {
      expect(queryClient.getQueryData(["workloads", "inventory", ""])).toEqual({ workloads: [] })
      expect(queryClient.getQueryData(["compute", "inventory", ""])).toEqual({ nodes: [], pods: [] })
      expect(queryClient.getQueryData(["console", "observability-providers"])).toEqual({ items: [], total: 0 })
      expect(queryClient.getQueryData(["console", "observability-provider-types"])).toEqual({ types: [] })
    })
  })
})
