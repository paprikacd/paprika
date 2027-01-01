"use client"

import { Code, ConnectError } from "@connectrpc/connect"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import type { ReactNode } from "react"
import { clearInFlightReads } from "./transport"

/** Shared TanStack Query freshness tiers tuned to live ConnectRPC invalidation. */
export const QUERY_STALE_TIME = {
  /** Capabilities, schemas, provider catalogs, and immutable commit metadata. */
  STATIC_META_MS: 5 * 60_000,
  /** Standard fleet and overview reads, kept fresh by StreamFleetEvents. */
  STANDARD_MS: 30_000,
  /** Fast-changing application detail, resource tree, and active rollout reads. */
  LIVE_DETAIL_MS: 15_000,
} as const

const TEN_MINUTES = 10 * 60_000

export function createEnterpriseQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: QUERY_STALE_TIME.STANDARD_MS,
        gcTime: TEN_MINUTES,
        retry: (failures, error) => failures < 2 && ![Code.Unauthenticated, Code.PermissionDenied, Code.NotFound].includes(ConnectError.from(error).code),
        refetchOnWindowFocus: false,
        refetchOnReconnect: true,
      },
      mutations: {
        retry: false,
      },
    },
  })
}

let browserQueryClient: QueryClient | undefined

export function getBrowserQueryClient(): QueryClient {
  if (typeof window === "undefined") {
    return createEnterpriseQueryClient()
  }
  browserQueryClient ??= createEnterpriseQueryClient()
  return browserQueryClient
}

export function QueryProvider({ children }: { children: ReactNode }) {
  return (
    <QueryClientProvider client={getBrowserQueryClient()}>
      {children}
    </QueryClientProvider>
  )
}

/** Drop in-memory application data and in-flight read coalescers when the authenticated session changes. */
export function clearBrowserQueryCache() {
  clearInFlightReads()
  browserQueryClient?.clear()
}
