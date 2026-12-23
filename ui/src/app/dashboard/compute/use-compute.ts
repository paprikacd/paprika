"use client"

import { useQuery } from "@tanstack/react-query"

import { getFleetClient } from "@/lib/fleet-client"
import { FOCUSED_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"

export function useInventory(namespace: string) {
  return useQuery({
    queryKey: ["compute", "inventory", namespace],
    queryFn: ({ signal }) => getFleetClient().listCompute({ namespace }, { signal }),
    refetchInterval: FOCUSED_REFRESH_INTERVAL_MS, retry: false,
  })
}

/** What the sandboxes have cost so far. It comes with the workloads. */
export function useCharges(namespace: string, enabled: boolean) {
  return useQuery({
    queryKey: ["workloads", "inventory", namespace],
    queryFn: ({ signal }) => getFleetClient().listWorkloads({ namespace }, { signal }),
    enabled,
    refetchInterval: FOCUSED_REFRESH_INTERVAL_MS, retry: false,
  })
}
