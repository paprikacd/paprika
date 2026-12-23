"use client"

import { useCallback, useDeferredValue, useEffect, useMemo, useState } from "react"

import { StreamSeverity, type SavedStreamQuery } from "@/gen/paprika/stream/v1/stream_pb"
import { savedQueryToKindValue, savedQueryToSignalFilter } from "./saved-search-model"
import {
  SIGNAL_FILTER_OPTIONS,
  type SignalFilterKey,
  type StreamServerFilter,
  type StreamViewFilters,
} from "./stream-model"

export interface StreamFilters {
  cluster: string
  namespace: string
  kind: string
  signal: SignalFilterKey
  minSeverity: StreamSeverity
  /** One application or object, by its focus key. */
  entityKey: string
  search: string
}

const NO_FILTERS: StreamFilters = {
  cluster: "",
  namespace: "",
  kind: "",
  signal: "all",
  minSeverity: StreamSeverity.UNSPECIFIED,
  entityKey: "",
  search: "",
}

/** Typing should not open a new stream for each letter. */
const SETTLE_MS = 180

function filtersFrom(params: { get: (key: string) => string | null }): StreamFilters {
  const signal = params.get("signal")
  return {
    ...NO_FILTERS,
    cluster: params.get("cluster") ?? "",
    namespace: params.get("namespace") ?? "",
    kind: params.get("crd") ?? params.get("kind") ?? "",
    signal: SIGNAL_FILTER_OPTIONS.find((option) => option.key === signal)?.key ?? "all",
    entityKey: params.get("app") ?? "",
    search: params.get("q") ?? "",
  }
}

type Settled = Pick<StreamFilters, "signal" | "minSeverity" | "search">
const settledPart = ({ signal, minSeverity, search }: StreamFilters): Settled => ({ signal, minSeverity, search })

/**
 * What the stream is filtered by. Records on screen follow at once; the
 * server is asked again when the choice has settled.
 */
export function useStreamFilters(params: { get: (key: string) => string | null }) {
  const [filters, setFilters] = useState<StreamFilters>(() => filtersFrom(params))
  const [settled, setSettled] = useState<Settled>(() => settledPart(filters))
  const { cluster, namespace, kind, signal, minSeverity, entityKey, search } = filters
  const deferredSearch = useDeferredValue(search)

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setSettled((prev) =>
        prev.signal === signal && prev.minSeverity === minSeverity && prev.search === search
          ? prev
          : { signal, minSeverity, search })
    }, SETTLE_MS)
    return () => window.clearTimeout(timer)
  }, [minSeverity, search, signal])

  const change = useCallback((changes: Partial<StreamFilters>) => setFilters((prev) => ({ ...prev, ...changes })), [])
  const changeSearch = useCallback((next: (search: string) => string) => setFilters((prev) => ({ ...prev, search: next(prev.search) })), [])

  const replace = useCallback((next: StreamFilters) => {
    setFilters(next)
    setSettled(settledPart(next))
  }, [])
  const reset = useCallback(() => replace(NO_FILTERS), [replace])
  const applySaved = useCallback((query: SavedStreamQuery) => replace({
    ...NO_FILTERS,
    cluster: query.filter?.clusters[0] ?? "",
    namespace: query.filter?.namespaces[0] ?? "",
    kind: savedQueryToKindValue(query),
    signal: savedQueryToSignalFilter(query),
    minSeverity: query.filter?.minSeverity ?? StreamSeverity.UNSPECIFIED,
    search: query.filter?.search ?? "",
  }), [replace])

  const server: StreamServerFilter = useMemo(
    () => ({ cluster, namespace, kind, ...settled }),
    [cluster, kind, namespace, settled],
  )
  const client: StreamViewFilters = useMemo(
    () => ({ cluster, namespace, kind, signal, minSeverity, entityKey, search: deferredSearch }),
    [cluster, deferredSearch, entityKey, kind, minSeverity, namespace, signal],
  )

  return {
    filters,
    server,
    client,
    /** Changes when the list should start from the top again. */
    listKey: [cluster, namespace, kind, signal, minSeverity, entityKey, settled.search].join("|"),
    change,
    changeSearch,
    applySaved,
    reset,
  }
}

/** How many of the choices behind the Filters button are in use. */
export function hiddenFilterCount({ cluster, namespace, kind, minSeverity }: StreamFilters): number {
  return [cluster, namespace, kind, minSeverity !== StreamSeverity.UNSPECIFIED].filter(Boolean).length
}

export function hasFilters(filters: StreamFilters): boolean {
  return hiddenFilterCount(filters) > 0 || filters.signal !== "all" || Boolean(filters.entityKey) || Boolean(filters.search)
}
