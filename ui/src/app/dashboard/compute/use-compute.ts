"use client"

import { keepPreviousData, useQuery } from "@tanstack/react-query"

import { getFleetClient } from "@/lib/fleet-client"
import { FOCUSED_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"
import { QUERY_STALE_TIME } from "@/lib/query-provider"

export function useInventory(namespace: string) {
  return useQuery({
    queryKey: ["compute", "inventory", namespace],
    queryFn: ({ signal }) => getFleetClient().listCompute({ namespace }, { signal }),
    staleTime: QUERY_STALE_TIME.LIVE_DETAIL_MS,
    placeholderData: keepPreviousData,
    refetchInterval: FOCUSED_REFRESH_INTERVAL_MS, retry: false,
  })
}

/** What the sandboxes have cost so far. It comes with the workloads. */
export function useCharges(namespace: string, enabled: boolean) {
  return useQuery({
    queryKey: ["workloads", "inventory", namespace],
    queryFn: ({ signal }) => getFleetClient().listWorkloads({ namespace }, { signal }),
    enabled,
    staleTime: QUERY_STALE_TIME.LIVE_DETAIL_MS,
    placeholderData: keepPreviousData,
    refetchInterval: FOCUSED_REFRESH_INTERVAL_MS, retry: false,
  })
}
