"use client"

import { usePathname, useSearchParams } from "next/navigation"
import { useCallback, useMemo } from "react"
import Link from "next/link"

import { FleetMatrix } from "@/components/fleet/fleet-matrix"
import { FleetStateNotice } from "@/components/fleet/fleet-states"
import { usePublishConsoleScope } from "@/components/layout/console-header"
import { Seg } from "@/components/ui/seg"
import { StatusGlyph } from "@/components/ui/status-chip"
import { useConnection } from "@/lib/connection-context"
import { useRouter } from "@/lib/console-router"
import type {
  FleetHealthStatus,
  FleetMatrixHeader,
  FleetMatrixResult,
} from "@/lib/fleet-client"
import {
  mergeFleetQuery,
  parseFleetQuery,
  serializeFleetQuery,
  type FleetQueryState,
} from "@/lib/fleet-query"
import { FLEET_REFRESH_INTERVAL_MS, useFleetRefresh } from "@/lib/fleet-refresh"
import { STATUS_TONES, toneRank, type StatusTone } from "@/lib/status-tone"
import { useFleetData } from "@/lib/use-fleet-data"
import {
  clusterOf,
  measureFor,
  shareOf,
  toWatch,
  useMapClusters,
  type Measure,
  type WatchItem,
} from "@/app/dashboard/map/map-capacity"
import { PageHead } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import type { Cluster } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

/**
 * The fleet map: stages or projects down the side, clusters across the top,
 * and the health mix of every intersection in between. It is `QueryFleetMatrix`
 * rendered directly — rows, columns and cells map onto the grid one for one —
 * so the page never has to reconcile two sources of truth.
 *
 * The API returns aggregates, not identities, so a mark here stands for one
 * target of a known health rather than a named application, and a cell links to
 * the application list filtered to that intersection. That is also what keeps
 * the page bounded: see `FleetMatrix` for the caps.
 *
 * The clusters are the stops on the page's line, with how full each one is
 * standing on them when the capacity collector says so.
 */

const ROW_OPTIONS = [
  { value: "stage" as const, label: "Stage" },
  { value: "project" as const, label: "Project" },
]

type RowDimension = (typeof ROW_OPTIONS)[number]["value"]

const HEALTH_TONE: Record<FleetHealthStatus, StatusTone> = {
  healthy: "healthy",
  progressing: "progressing",
  degraded: "degraded",
  failed: "failed",
  missing: "missing",
  unknown: "unknown",
  unspecified: "unknown",
}

export function FleetMapView() {
  const router = useRouter()
  const pathname = usePathname()
  const searchParams = useSearchParams()
  const { reportRequestOutcome } = useConnection()

  const raw = searchParams.toString()
  // The stage axis is this view's default, which is not the shared default for
  // the `rows` parameter, so an absent parameter is read as "stage" and every
  // change writes the value back explicitly.
  const rowsBy: RowDimension =
    searchParams.get("rows") === "project" ? "project" : "stage"
  const state = useMemo<FleetQueryState>(
    () =>
      mergeFleetQuery(parseFleetQuery(raw).state, {
        view: "matrix",
        rows: rowsBy,
        columns: "cluster",
      }),
    [raw, rowsBy]
  )

  const fleet = useFleetData(state)
  useFleetRefresh(fleet.refresh, {
    onRequestOutcome: reportRequestOutcome,
    refreshOnMount: false,
  })

  const result =
    fleet.displayData?.kind === "matrix" ? fleet.displayData.result : undefined
  usePublishConsoleScope({
    facets: result?.facets,
    indexGeneration: result?.indexGeneration,
    // No `refreshedAt`: `useFleetData` does not surface the moment its query
    // resolved, and reading the clock during render would make the age a
    // property of the paint rather than of the data. The header falls back to
    // reporting the poll cadence, which is true either way.
    isRefreshing: fleet.isLoading || fleet.isStale,
    intervalMs: FLEET_REFRESH_INTERVAL_MS,
  })

  const setRows = useCallback(
    (next: RowDimension) => {
      const params = serializeFleetQuery(mergeFleetQuery(state, { rows: next }))
      params.set("rows", next)
      router.replace(`${pathname}?${params.toString()}`, { scroll: false })
    },
    [pathname, router, state]
  )

  const cellHref = useCallback(
    (row: FleetMatrixHeader, column: FleetMatrixHeader) => {
      const params = serializeFleetQuery(
        mergeFleetQuery(state, {
          view: "table",
          clusters: column.object ? [column.object] : [],
          stages: rowsBy === "stage" && row.value ? [row.value] : [],
          projects: rowsBy === "project" && row.object ? [row.object] : [],
        })
      )
      return `/dashboard/applications/?${params.toString()}`
    },
    [rowsBy, state]
  )

  const legend = useMemo(() => legendTones(result?.cells ?? []), [result])
  const clusters = useMapClusters()
  const onMap = useMemo(
    () =>
      (result?.columns ?? []).flatMap(
        (column) => clusterOf(column, clusters) ?? []
      ),
    [clusters, result]
  )
  const measure = measureFor(onMap)
  const watch = toWatch(onMap)

  const drawn = result !== undefined && result.cells.length > 0

  return (
    <div>
      <PageHead
        title="Fleet map"
        say={result ? mapSentence(result) : undefined}
        line={!drawn}
        actions={
          <Seg
            label="Group rows by"
            options={ROW_OPTIONS}
            value={rowsBy}
            onValueChange={setRows}
          />
        }
      />
      <FleetStateNotice status={fleet.status} />

      {result ? (
        <div
          className={cn(
            "mt-6 grid gap-x-10 gap-y-8",
            watch.length > 0 && "xl:grid-cols-[minmax(0,1fr)_340px]"
          )}
        >
          <div className="min-w-0">
            <FleetMatrix
              result={result}
              label={rowsBy === "stage" ? "Stages by cluster" : "Projects by cluster"}
              cellHref={cellHref}
              line={{
                markHeight: measure ? BAR + 8 : 0,
                mark: measure
                  ? (column) => (
                      <CapacityBars
                        cluster={clusterOf(column, clusters)}
                        measure={measure}
                      />
                    )
                  : undefined,
              }}
            />
            {drawn ? (
              <div className="flex flex-wrap items-center gap-x-5 gap-y-1.5 pt-3 text-note text-muted-foreground">
                <ul
                  aria-label="Health legend"
                  className="flex list-none flex-wrap items-center gap-x-4 gap-y-1"
                >
                  {legend.map((tone) => (
                    <li key={tone} className="inline-flex items-center gap-1.5">
                      <StatusGlyph tone={tone} aria-hidden />
                      {STATUS_TONES[tone].label}
                    </li>
                  ))}
                </ul>
                {measure ? (
                  <ul aria-label="Capacity legend" className="flex list-none gap-x-4">
                    {[
                      ["Processor", "bg-line"],
                      ["Memory", "bg-chart-2"],
                    ].map(([what, colour]) => (
                      <li key={what} className="inline-flex items-center gap-1.5">
                        <span aria-hidden="true" className={cn("size-2.5", colour)} />
                        {what} {measure === "used" ? "in use" : "reserved"}
                      </li>
                    ))}
                  </ul>
                ) : null}
                <span className="sm:ml-auto">
                  Each mark is one target. Pick a cell to see what is in it.
                </span>
              </div>
            ) : null}
          </div>

          {watch.length > 0 ? <Watch items={watch} /> : null}
        </div>
      ) : null}
    </div>
  )
}

const BAR = 110

/** How full one cluster is: processor and memory, side by side on its stop. */
function CapacityBars({
  cluster,
  measure,
}: {
  cluster: Cluster | undefined
  measure: Measure
}) {
  const bars = [
    ["Processor", shareOf(cluster?.capacity?.cpu, measure), "bg-line"],
    ["Memory", shareOf(cluster?.capacity?.memory, measure), "bg-chart-2"],
  ] as const
  const words = bars
    .map(
      ([what, share]) =>
        `${what} ${share === undefined ? "not reported" : `${Math.round(share * 100)}% ${measure === "used" ? "in use" : "reserved"}`}`
    )
    .join(", ")
  return (
    <span title={words} style={{ height: BAR + 8 }} className="flex items-end gap-1 pb-2">
      <span className="sr-only">{words}</span>
      {bars.map(([what, share, colour]) =>
        share === undefined ? (
          <span
            key={what}
            aria-hidden="true"
            className="h-0 w-[26px] border-b-2 border-dotted border-ahead"
          />
        ) : (
          <span
            key={what}
            aria-hidden="true"
            style={{ height: Math.max(2, Math.min(1, share) * BAR) }}
            className={cn("w-[26px]", colour)}
          />
        )
      )}
    </span>
  )
}

const MAX_WATCHED = 6

function Watch({ items }: { items: readonly WatchItem[] }) {
  return (
    <Section title="Watch" aria-label="Watch" className="self-start">
      <ul className="list-none">
        {items.slice(0, MAX_WATCHED).map((item) => (
          <li key={item.key} className="flex gap-3 border-b border-rule py-2.5 last:border-b-0">
            <StatusGlyph tone={item.tone} aria-hidden className="mt-1" />
            <span className="min-w-0">
              <Link
                href={`/dashboard/clusters/detail/?${new URLSearchParams({
                  namespace: item.cluster.identity?.namespace ?? "",
                  name: item.cluster.identity?.name ?? "",
                }).toString()}`}
                className="font-cond text-count leading-6 font-semibold text-foreground"
              >
                {item.title}
              </Link>
              <span className="block text-note text-muted-foreground">
                {item.detail} In {item.cluster.identity?.namespace}.
              </span>
            </span>
          </li>
        ))}
      </ul>
      {items.length > MAX_WATCHED ? (
        <p className="pt-2.5 text-note text-muted-foreground">
          {items.length - MAX_WATCHED} more.{" "}
          <Link href="/dashboard/clusters/">See the clusters</Link>
        </p>
      ) : null}
    </Section>
  )
}

/** The state of the map in one sentence, counted from its own cells. */
export function mapSentence(result: FleetMatrixResult): string {
  const count = (value: number, noun: string) =>
    `${value.toLocaleString()} ${noun}${value === 1 ? "" : "s"}`
  const clusters = new Set(result.cells.map((cell) => cell.columnId)).size
  if (clusters === 0) return "Nothing is placed on a cluster yet."
  const tones = result.cells.flatMap((cell) =>
    cell.health.map((bucket) => [HEALTH_TONE[bucket.health], Number(bucket.count)] as const)
  )
  const sum = (match: (tone: StatusTone) => boolean) =>
    tones.reduce((total, [tone, value]) => (match(tone) ? total + value : total), 0)
  const unhealthy = sum((tone) => ["failed", "missing", "degraded"].includes(tone))
  const healthy = sum((tone) => tone === "healthy")
  const all = sum(() => true)
  const start = `${count(Number(result.total), "application")} on ${count(clusters, "cluster")}.`
  if (unhealthy > 0) {
    return `${start} ${unhealthy.toLocaleString()} of ${count(all, "target")} ${unhealthy === 1 ? "is" : "are"} unhealthy.`
  }
  return healthy === all
    ? `${start} Every target is healthy.`
    : `${start} No target is unhealthy, and ${(all - healthy).toLocaleString()} ${all - healthy === 1 ? "is" : "are"} still settling or not reported.`
}

/**
 * The legend names the states actually on screen. A fixed legend would claim
 * the fleet has a state it does not, and hide one it does.
 */
function legendTones(
  cells: readonly { health: readonly { health: FleetHealthStatus; count: bigint }[] }[]
): StatusTone[] {
  const present = new Set<StatusTone>()
  for (const cell of cells) {
    for (const bucket of cell.health) {
      if (bucket.count > BigInt(0)) present.add(HEALTH_TONE[bucket.health] ?? "unknown")
    }
  }
  return [...present].sort((left, right) => toneRank(left) - toneRank(right))
}
