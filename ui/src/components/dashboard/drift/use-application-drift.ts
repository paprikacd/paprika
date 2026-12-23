"use client"

import { useQuery } from "@tanstack/react-query"
import { useMemo } from "react"

import { DataClass, DataState, type ResourceDriftDetail } from "@/gen/paprika/v1/api_pb"
import { useDataSourceIndex } from "@/lib/data-state"

import type { SyncDiffWorkbenchClient } from "./client"
import { driftQueueItemFromResource, driftReasonText, type DriftQueueItem } from "./model"

/** Enough drift detail to fill one page of the queue; the server caps the page anyway. */
const DRIFT_DETAIL_PAGE_SIZE = 100

/** The objects of one application, with field detail where it can be read. */
export function useApplicationDrift(
  client: SyncDiffWorkbenchClient,
  namespace: string,
  name: string,
) {
  const enabled = namespace !== "" && name !== ""

  // The console-wide capability probe: one query, one cache entry, shared with
  // every other view rather than refetched per route.
  const dataSources = useDataSourceIndex(client)

  const driftDetailSource = dataSources.reading(DataClass.DRIFT_DETAIL)
  const driftDetailState = driftDetailSource?.state ?? DataState.UNSPECIFIED
  // Only OK and STALE carry numbers. Everything else must not produce a count,
  // a patch, or an explanation, so the RPC behind them is not even called.
  const driftDetailReadable =
    driftDetailState === DataState.OK || driftDetailState === DataState.STALE

  const application = useQuery({
    queryKey: ["diff", "application", namespace, name],
    queryFn: () => client.getApplication({ namespace, name }),
    enabled,
  })

  const driftDetails = useQuery({
    queryKey: ["diff", "drift-details", namespace, name],
    queryFn: () =>
      client.listDriftDetails({
        namespace,
        application: name,
        includeFields: true,
        pageSize: DRIFT_DETAIL_PAGE_SIZE,
      }),
    enabled: enabled && driftDetailReadable,
  })

  // The response can still downgrade what the probe promised.
  const detailsUsable =
    driftDetailReadable &&
    (driftDetails.data?.state === DataState.OK ||
      driftDetails.data?.state === DataState.STALE)

  const detailByKey = useMemo(() => {
    if (!detailsUsable) return new Map<string, ResourceDriftDetail>()
    const entries = new Map<string, ResourceDriftDetail>()
    for (const detail of driftDetails.data?.resources ?? []) {
      if (
        detail.detailState !== DataState.OK &&
        detail.detailState !== DataState.STALE
      ) {
        continue
      }
      entries.set(`${detail.kind}/${detail.namespace}/${detail.name}`, detail)
    }
    return entries
  }, [detailsUsable, driftDetails.data])

  const items = useMemo<DriftQueueItem[]>(() => {
    const record = application.data?.application
    if (!record) return []
    const health = new Map(
      record.resourceHealth.map((entry) => [
        `${entry.kind}/${entry.name}`,
        { health: entry.health, message: entry.message },
      ]),
    )
    return record.resources.map((resource) => {
      const observed = health.get(`${resource.kind}/${resource.name}`)
      const base = driftQueueItemFromResource({
        kind: resource.kind,
        name: resource.name,
        namespace: resource.namespace,
        syncStatus: resource.status,
        health: observed?.health ?? "Unknown",
        healthMessage: observed?.message ?? "",
      })
      const detail = detailByKey.get(base.key)
      if (!detail) return base
      return {
        ...base,
        reason: driftReasonText(detail) || base.reason,
        fieldCount: detail.changedFieldCount,
        fieldsTruncated: detail.fieldsTruncated,
      }
    })
  }, [application.data, detailByKey])

  return {
    application,
    driftDetails,
    driftDetailSource,
    driftDetailState,
    detailByKey,
    items,
  }
}
