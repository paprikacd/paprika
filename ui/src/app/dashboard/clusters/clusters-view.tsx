"use client"

import { Code, ConnectError, type PromiseClient } from "@connectrpc/connect"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import Link from "next/link"
import { useSearchParams } from "next/navigation"
import { useMemo, useState } from "react"

import { useDataSources } from "@/app/dashboard/clusters/data-sources"
import { FleetStateNotice } from "@/components/fleet/fleet-states"
import { usePublishConsoleScope } from "@/components/layout/console-header"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Roster, RosterCell, RosterHead, RosterName, rosterNameClass, RosterRow, UseBar } from "@/components/line/roster"
import { Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { PaprikaService } from "@/gen/paprika/v1/api_connect"
import { DataClass, DataState, ListClustersRequest, type Cluster } from "@/gen/paprika/v1/api_pb"
import { numbersAreReal } from "@/lib/data-state"
import { getFleetClient, type FleetFacetBucket } from "@/lib/fleet-client"
import { mergeFleetQuery, parseFleetQuery, serializeFleetQuery, type FleetQueryState } from "@/lib/fleet-query"
import { FLEET_REFRESH_INTERVAL_MS, useFleetRefresh } from "@/lib/fleet-refresh"
import { useConnection } from "@/lib/connection-context"
import { prefetchClusterDetail } from "@/lib/prefetch"
import { getBrowserQueryClient } from "@/lib/query-provider"
import { cn } from "@/lib/utils"
import { useFleetData } from "@/lib/use-fleet-data"
import { clusterDetailHref, clusterKey, clusterName, clustersSay, connectionMark, count, modeWord, readMeter, since, sortClusters } from "./cluster-model"
import { ClusterUse, NodePools } from "./cluster-parts"
import { ReachDrawing } from "./reach-drawing"

/**
 * Clusters, as this server can actually describe them.
 *
 * Two very different things are called "the cluster list" and this page keeps
 * them apart on purpose.
 *
 * The first is the set of clusters the fleet index has applications in. It is
 * derived from the same facet buckets the scope bar uses, it is fleet-wide and
 * exact, and it is available today.
 *
 * The second is the registered `Cluster` objects themselves: mode, phase,
 * connection, management policies, node and pod counts, capacity meters, and
 * what a satellite last reported. `ListClusters` serves those for real, so the
 * board draws them — but each figure is gated on its own data class, because a
 * cluster whose node RBAC is denied still has a name and a policy set.
 */

export type ClustersClient = Pick<
  PromiseClient<typeof PaprikaService>,
  "getDataSources" | "listClusters"
>

export interface ClustersViewProps {
  client?: ClustersClient
}

const MAX_LISTED_CLUSTERS = 60

export function ClustersView({ client }: ClustersViewProps) {
  const resolved = useMemo(() => client ?? getFleetClient(), [client])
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

  const referenced = useMemo(
    () =>
      fleet.applicationFacets.filter((facet) => facet.dimension === "cluster"),
    [fleet.applicationFacets]
  )

  const probe = useDataSources(resolved)
  const inventory = probe.reading(DataClass.CLUSTER_INVENTORY)

  const clusters = useQuery({
    queryKey: CONSOLE_CLUSTERS_QUERY_KEY,
    queryFn: ({ signal }) => fetchConsoleClusters(resolved, signal),
    placeholderData: keepPreviousData,
  })
  const [picked, setPicked] = useState("")

  const rows = sortClusters(clusters.data?.clusters ?? [])
  const shown = rows.find(cluster => clusterKey(cluster) === picked) ?? rows[0]
  const now = clusters.dataUpdatedAt
  const reading = clusters.isPending || probe.isLoading
  const everything = clusters.data?.includesUnreferenced ?? false
  const stale = inventory?.state === DataState.STALE ? since(inventory.observedAtUnixMs, now) : undefined
  const meters = shown?.capacity
  const beside = Boolean(meters?.cpu || meters?.memory || shown?.provider?.nodePools.length)

  return <div>
    <PageHead
      title="Clusters"
      line={false}
      say={clusters.isSuccess ? clustersSay(rows) : undefined}
      actions={<Link href="/dashboard/map/" className={consoleButtonClass("quiet")}>Fleet map</Link>}
    />
    {clusters.isError ? <LineState kind="error" title="The registered clusters could not be read" className="mt-6"
      action={<ConsoleButton onClick={() => void clusters.refetch()}>Try again</ConsoleButton>}>They may well be there. This page cannot tell.</LineState>
      : reading ? <LineState kind="loading" title="Reading clusters" className="mt-6"/>
      : !shown ? <LineState kind="empty" title={everything ? "No cluster is registered" : "No cluster here that you can see"} className="mt-6">
        {everything ? "Register one, and Paprika can release to it." : "Only clusters that one of your applications targets are shown."}
      </LineState>
      : <>
        <ReachDrawing cluster={shown} inventoryReason={inventory?.unavailableReason} now={now}/>
        <div className={cn("mt-7 grid gap-10", beside && "lg:grid-cols-[minmax(0,7.6fr)_minmax(0,4.4fr)]")}>
          <Section title="Registered clusters" meta={stale ? <StatusPill tone="degraded" label={`The machine counts are ${stale} old`}/> : count.format(rows.length)}>
            <RegisteredTable rows={rows} shown={clusterKey(shown)} onShow={setPicked}/>
            {!everything && <p className="pt-2.5 text-note text-muted-foreground">Only clusters that one of your applications targets are listed. The whole list takes an administrator.</p>}
          </Section>
          {beside && <div className="flex min-w-0 flex-col gap-8">
            {meters?.cpu || meters?.memory ? <Section title={`How full ${clusterName(shown)} is`}>
              {meters.cpu && <ClusterUse label="Processor" meter={meters.cpu}/>}
              {meters.memory && <ClusterUse label="Memory" meter={meters.memory}/>}
            </Section> : null}
            {shown.provider?.nodePools.length ? <Section title="Its machines" meta={[shown.provider.type, shown.provider.region].filter(Boolean).join(", ") || undefined}><NodePools provider={shown.provider}/></Section> : null}
          </div>}
        </div>
      </>}
    <div className="mt-8"><FleetStateNotice status={fleet.status}/></div>
    {result ? <Section title="Where applications point" meta={`${count.format(referenced.length)} in the fleet index, generation ${result.indexGeneration.toString()}`}>
      <IndexTable referenced={referenced} state={state}/>
    </Section> : null}
  </div>
}

function RegisteredTable({ rows, shown, onShow }: { rows: Cluster[]; shown: string; onShow: (key: string) => void }) {
  return <Roster label="Registered clusters">
    <thead><tr>
      <RosterHead className="md:w-[30%]">Cluster</RosterHead><RosterHead className="max-md:text-right">State</RosterHead><RosterHead wide>Version</RosterHead>
      <RosterHead wide end>Applications</RosterHead><RosterHead wide end>Nodes ready</RosterHead><RosterHead wide className="w-[16%]">Processor reserved</RosterHead>
      {rows.length > 1 && <RosterHead><span className="sr-only">Show it above</span></RosterHead>}
    </tr></thead>
    <tbody>{rows.map(cluster => {
      const key = clusterKey(cluster)
      const { inventory } = cluster
      return <RosterRow key={key} data-state={rows.length > 1 && key === shown ? "selected" : undefined}>
        <RosterName note={`${modeWord(cluster.mode)}, ${count.format(cluster.applicationCount)} applications`}>
          <Link
            href={clusterDetailHref(cluster)}
            className={rosterNameClass}
            onMouseEnter={() => {
              const id = cluster.identity
              if (id?.namespace && id.name) {
                prefetchClusterDetail(getBrowserQueryClient(), id.namespace, id.name, {
                  seedCluster: cluster,
                })
              }
            }}
            onFocus={() => {
              const id = cluster.identity
              if (id?.namespace && id.name) {
                prefetchClusterDetail(getBrowserQueryClient(), id.namespace, id.name, {
                  seedCluster: cluster,
                })
              }
            }}
          >
            {clusterName(cluster)}
          </Link>
          <span className="block font-mono text-meta text-muted-foreground [overflow-wrap:anywhere]">{key}</span>
        </RosterName>
        <RosterCell className="max-md:text-right"><StatusPill {...connectionMark(cluster)} className="whitespace-normal"/></RosterCell>
        <RosterCell wide>{cluster.kubernetesVersion || <span className="text-muted-foreground">Not reported</span>}</RosterCell>
        <RosterCell wide end>{count.format(cluster.applicationCount)}</RosterCell>
        <RosterCell wide end>{inventory && numbersAreReal(inventory.state) ? `${count.format(inventory.readyNodeCount)} of ${count.format(inventory.nodeCount)}` : <span className="text-muted-foreground">Not known</span>}</RosterCell>
        <RosterCell wide><UseBar percent={cluster.capacity?.cpu && readMeter(cluster.capacity.cpu).requestedShare} missing="Not known"/></RosterCell>
        {rows.length > 1 && <RosterCell end><button type="button" aria-pressed={key === shown} aria-label={`Show ${clusterName(cluster)} above`} onClick={() => onShow(key)}
          className="cursor-pointer text-note font-medium text-(--text-link) hover:underline aria-pressed:text-foreground pointer-coarse:min-h-11">{key === shown ? "Above" : "Show"}</button></RosterCell>}
      </RosterRow>
    })}</tbody>
  </Roster>
}

function IndexTable({ referenced, state }: { referenced: FleetFacetBucket[]; state: FleetQueryState }) {
  if (referenced.length === 0) return <p role="status" className="pt-1 text-muted-foreground">No application in this scope targets a cluster.</p>
  return <>
    <Roster label="Clusters in the fleet index">
      <thead><tr><RosterHead>Cluster</RosterHead><RosterHead>Namespace</RosterHead><RosterHead end>Applications</RosterHead></tr></thead>
      <tbody>{referenced.slice(0, MAX_LISTED_CLUSTERS).map(facet => {
        // Two clusters in different namespaces can share a name, so the key is the whole identity.
        const key = facet.object ? `${facet.object.namespace}/${facet.object.name}` : facet.label
        return <RosterRow key={key}>
          <RosterName><Link href={clusterHref(state, facet.object)} className={rosterNameClass}>{facet.label}</Link></RosterName>
          <RosterCell className="font-mono text-note">{facet.object?.namespace}</RosterCell>
          <RosterCell end>{count.format(facet.count)}</RosterCell>
        </RosterRow>
      })}</tbody>
    </Roster>
    {referenced.length > MAX_LISTED_CLUSTERS ? <p className="pt-2.5 text-note text-muted-foreground">The first {count.format(MAX_LISTED_CLUSTERS)} of {count.format(referenced.length)} clusters.</p> : null}
  </>
}

export const CONSOLE_CLUSTERS_QUERY_KEY = ["console", "clusters"] as const

export interface ClusterPage {
  clusters: Cluster[]
  includesUnreferenced: boolean
}

/**
 * `ListClusters` is asked for capacity and for unreferenced registrations.
 * Unreferenced is an admin read — an inventory of clusters nobody the caller
 * can see deploys to is a fact about the install, not about their workloads —
 * so a refusal downgrades the request instead of failing the page.
 */
export async function fetchConsoleClusters(
  client: Pick<ClustersClient, "listClusters">,
  signal?: AbortSignal
): Promise<ClusterPage> {
  const full = new ListClustersRequest({
    includeCapacity: true,
    includeUnreferenced: true,
  })
  try {
    const response = await client.listClusters(full, { signal })
    return { clusters: response.clusters, includesUnreferenced: true }
  } catch (error) {
    if (error instanceof ConnectError && error.code === Code.PermissionDenied) {
      const response = await client.listClusters(
        new ListClustersRequest({ includeCapacity: true }),
        { signal }
      )
      return { clusters: response.clusters, includesUnreferenced: false }
    }
    throw error
  }
}

/**
 * A cluster facet always carries its object identity, which is what the
 * application list filters on. Without one there is nothing to narrow by, so
 * the link opens the unfiltered list rather than inventing a filter.
 */
function clusterHref(
  state: FleetQueryState,
  object: { namespace: string; name: string } | undefined
): string {
  const params = serializeFleetQuery(
    mergeFleetQuery(state, {
      view: "table",
      clusters: object ? [object] : [],
    })
  )
  return `/dashboard/applications/?${params.toString()}`
}
