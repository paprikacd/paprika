"use client"

import { createContext, useContext, type ReactNode } from "react"
import type { QueryResult } from "./schema"

// The trace fetcher context and span types, apart from trace-waterfall.tsx: the canvas and trace lists need them on
// first paint, while the waterfall itself loads on demand (see renderers/trace-list.tsx).
export type FetchTrace = (id: string, signal: AbortSignal) => Promise<QueryResult>
const TraceFetcherContext = createContext<FetchTrace | undefined>(undefined)
export function TraceFetcherProvider({ fetchTrace, children }: { fetchTrace: FetchTrace; children: ReactNode }) {
  return <TraceFetcherContext.Provider value={fetchTrace}>{children}</TraceFetcherContext.Provider>
}
export function useTraceFetcher() { return useContext(TraceFetcherContext) }

export type Span = NonNullable<QueryResult["spans"]>[number]
export type TraceColorMode = "service" | "status" | "duration"
