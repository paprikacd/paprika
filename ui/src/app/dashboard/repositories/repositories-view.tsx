"use client"

import Link from "next/link"
import { useSearchParams } from "next/navigation"
import { useMemo } from "react"

import { FleetStateNotice } from "@/components/fleet/fleet-states"
import { usePublishConsoleScope } from "@/components/layout/console-header"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Roster, RosterCell, RosterHead, RosterName, rosterNameClass, RosterRow } from "@/components/line/roster"
import { Section } from "@/components/line/section"
import { consoleButtonClass } from "@/components/ui/console-button"
import { useConnection } from "@/lib/connection-context"
import type { FleetFacetBucket } from "@/lib/fleet-client"
import {
  FLEET_SOURCE_VALUES,
  mergeFleetQuery,
  parseFleetQuery,
  serializeFleetQuery,
  type FleetQueryState,
  type FleetSource,
} from "@/lib/fleet-query"
import { FLEET_REFRESH_INTERVAL_MS, useFleetRefresh } from "@/lib/fleet-refresh"
import { useFleetData } from "@/lib/use-fleet-data"

/**
 * Repositories, honestly scoped.
 *
 * There is no repository inventory on this API. A repository exists on the
 * wire only as a field of an application, and the index publishes facets by
 * *source type*, not by repository — so the fleet-wide question this page can
 * answer is "what kind of source does the fleet deploy from, and how much of
 * it", not "here are your 41 repositories". Counting distinct repositories
 * from a page of applications would produce a number that changes with the
 * page size, which is exactly the sort of figure this console does not print.
 *
 * So the board reports the source-type facets, which are exact and fleet-wide,
 * each one a way into the application list; and the page says plainly what it
 * cannot tell you.
 */

const counter = new Intl.NumberFormat("en-US")

const SOURCE_LABELS: Record<FleetSource, string> = {
  git: "Git",
  helm: "Helm",
  kustomize: "Kustomize",
  s3: "S3",
  oci: "OCI",
  inline: "Inline",
}

export function RepositoriesView() {
  const searchParams = useSearchParams()
  const { reportRequestOutcome } = useConnection()

  const raw = searchParams.toString()
  const state = useMemo(
    () =>
      mergeFleetQuery(parseFleetQuery(raw).state, {
        view: "matrix",
        rows: "project",
        columns: "cluster",
      }),
    [raw]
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

  const sources = useMemo(
    () =>
      fleet.applicationFacets.filter(
        (facet) => facet.dimension === "source_type"
      ),
    [fleet.applicationFacets]
  )

  const largest = sources.reduce((most, facet) => (facet.count > most ? facet.count : most), 0n)

  return <>
    <PageHead title="Repositories" line={!!result && sources.length > 0} say={result ? sourcesSay(result.total, sources) : undefined}
      actions={<Link href="/dashboard/applications/" className={consoleButtonClass()}>All applications</Link>}/>
    {fleet.status === "ready" ? null : <div className="pt-6"><FleetStateNotice status={fleet.status}/></div>}
    {result && (sources.length === 0
      ? <LineState kind="empty" title="No application in this scope says where it comes from" className="mt-6"/>
      : <>
        <Roster label="Applications by source type">
          <thead><tr><RosterHead className="w-[34%]">Kind of source</RosterHead><RosterHead>Applications</RosterHead><RosterHead end>Count</RosterHead></tr></thead>
          <tbody>{sources.map(facet => <RosterRow key={facet.label}>
            <RosterName><SourceName state={state} facet={facet}/></RosterName>
            <RosterCell><span aria-hidden="true" className="block h-2 bg-inset"><span className="block h-full bg-chart-2" style={{ width: `${largest ? (100 * Number(facet.count)) / Number(largest) : 0}%` }}/></span></RosterCell>
            <RosterCell end>{counter.format(facet.count)}</RosterCell>
          </RosterRow>)}</tbody>
        </Roster>
        <p className="pt-4 text-note text-muted-foreground">Counted from the fleet index, generation {result.indexGeneration.toString()}.</p>
      </>)}
    <Section title="There is no list of repositories" className="mt-8 max-w-[860px]">
      <p className="text-(--text-secondary)">
        A repository is something an application names, not something Paprika keeps a list of. Counting the ones on screen
        would give a number that changes with the page, so it is left out. Open an application to see its repository and the
        revision it runs.
      </p>
    </Section>
  </>
}

/** Where most of it comes from, in one sentence. */
export function sourcesSay(total: bigint, sources: readonly FleetFacetBucket[]) {
  const count = `${counter.format(total)} ${total === 1n ? "application" : "applications"}`
  if (!sources.length) return `${count} in this scope.`
  const top = sources.reduce((a, b) => (b.count > a.count ? b : a))
  if (sources.length === 1) return `${count}, all from ${sourceLabel(top)}.`
  return `${count} from ${sources.length} kinds of source. ${counter.format(top.count)} come from ${sourceLabel(top)}.`
}

function sourceLabel(facet: FleetFacetBucket) {
  const source = asFleetSource(facet.value)
  return source ? SOURCE_LABELS[source] : facet.label
}

/**
 * A facet is only a filter if the console can express it. Where the bucket
 * carries a source type the console models, the name is a link into the
 * filtered application list; otherwise it stays plain text rather than a link
 * that would quietly drop the filter.
 */
function SourceName({
  state,
  facet,
}: {
  state: FleetQueryState
  facet: FleetFacetBucket
}) {
  const source = asFleetSource(facet.value)
  if (!source) {
    return <span className="font-cond text-[20px] leading-6 font-semibold">{facet.label}</span>
  }
  const params = serializeFleetQuery(
    mergeFleetQuery(state, { view: "table", sources: [source] })
  )
  return (
    <Link
      href={`/dashboard/applications/?${params.toString()}`}
      className={rosterNameClass}
    >
      {SOURCE_LABELS[source]}
    </Link>
  )
}

function asFleetSource(value: string | undefined): FleetSource | undefined {
  return FLEET_SOURCE_VALUES.find((candidate) => candidate === value)
}
