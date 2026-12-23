"use client"

import type { PromiseClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import Link from "next/link"
import { useSearchParams } from "next/navigation"
import { useMemo } from "react"

import {
  CapacityScenarioPlanner,
  type CapacityScenarioClient,
} from "@/components/dashboard/capacity-scenario-planner"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Facts, Section } from "@/components/line/section"
import { consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { PaprikaService } from "@/gen/paprika/v1/api_connect"
import { DataState, GetClusterRequest, type Cluster } from "@/gen/paprika/v1/api_pb"
import { numbersAreReal } from "@/lib/data-state"
import { getFleetClient } from "@/lib/fleet-client"
import { applicationsHref, clusterName, connectionMark, modeWord, policyLanes, since } from "../cluster-model"
import { ClusterUse, NodePools, satelliteFacts } from "../cluster-parts"
import { MachineRow, machineGroups } from "./machine-row"

/**
 * One cluster registration, in full.
 *
 * The page exists because the board can only show a summary: a cluster's
 * management ceiling, what its satellite last reported, its node-pool shape and
 * its capacity meter each answer a different question, and an operator
 * debugging "why will nothing deploy here" needs all of them in one place.
 *
 * Every value renders from what the server sent. A field the control plane has
 * not observed stays absent with its state beside it — the page never fills a
 * gap with a zero.
 */

export type ClusterDetailClient = Pick<
  PromiseClient<typeof PaprikaService>,
  "getCluster"
> &
  Partial<CapacityScenarioClient>

export interface ClusterDetailViewProps {
  client?: ClusterDetailClient
}

export function ClusterDetailView({ client }: ClusterDetailViewProps) {
  const resolved = useMemo(() => client ?? getFleetClient(), [client])
  const searchParams = useSearchParams()
  const namespace = searchParams.get("namespace") ?? ""
  const name = searchParams.get("name") ?? ""

  const cluster = useQuery({
    queryKey: ["console", "cluster", namespace, name],
    queryFn: ({ signal }) =>
      resolved.getCluster(new GetClusterRequest({ namespace, name }), {
        signal,
      }),
    enabled: namespace !== "" && name !== "",
  })

  if (namespace === "" || name === "") {
    return (
      <Notice
        kind="empty"
        title="No cluster named"
        body="Open a cluster from the clusters page, or add ?namespace= and ?name= to the URL."
      />
    )
  }

  if (cluster.isError) {
    return (
      <Notice
        kind="error"
        title="This cluster could not be read"
        body="It may well be fine. This page cannot tell."
      />
    )
  }

  const record = cluster.data?.cluster
  if (!record) {
    return <Notice kind="loading" title="Reading the cluster" body={`Reading ${namespace}/${name}.`} />
  }

  return <ClusterDetail cluster={record} client={resolved} now={cluster.dataUpdatedAt} />
}

function ClusterDetail({ cluster, client, now }: { cluster: Cluster; client: ClusterDetailClient; now: number }) {
  const { identity, inventory, satellite, capacity, provider } = cluster
  const name = clusterName(cluster)
  const drawn = machineGroups(cluster, "cpu").length > 0
  const counted = inventory && numbersAreReal(inventory.state) ? inventory : undefined
  const lanes = policyLanes(cluster.managementPolicies)
  const list = (values: readonly string[]) => values.join(", ") || "not reported"

  return <>
    <PageHead
      title={name}
      crumbs={[{ label: name }]}
      line={!drawn}
      say={detailSay(cluster)}
      actions={<Link href={applicationsHref(cluster)} className={consoleButtonClass()}>Its applications</Link>}
    />
    {drawn && <MachineRow cluster={cluster}/>}
    <div className={`${drawn ? "mt-6" : "pt-4 [&>div>section:first-child]:border-t-0"} grid gap-10 lg:grid-cols-[minmax(0,8fr)_minmax(0,4fr)]`}>
      <div className="flex min-w-0 flex-col gap-9">
        {identity && <CapacityScenarioPlanner namespace={identity.namespace} clusterName={identity.name} client={client}/>}
        {provider?.nodePools.length ? <Section title={provider.type ? `${provider.type} node pools` : "Node pools"} meta={provider.region || undefined}><NodePools provider={provider}/></Section> : null}
      </div>
      <div className="flex min-w-0 flex-col gap-9">
        <Section title="How full it is" meta={capacity?.usageProvider ? `Measured by ${capacity.usageProvider}` : undefined}>
          {capacity?.cpu || capacity?.memory ? <>
            {capacity.cpu && <ClusterUse label="Processor" meter={capacity.cpu}/>}
            {capacity.memory && <ClusterUse label="Memory" meter={capacity.memory}/>}
          </> : <p className="text-muted-foreground">Nothing measures this cluster.</p>}
        </Section>
        <Section title="Allowed" meta={`${cluster.managementPolicies.length} of ${lanes.length}`}>
          {cluster.managementPolicies.length === 0 && <p className="text-status-degraded-text">Paprika may do nothing here. It will not read or write this cluster.</p>}
          <ul aria-label="Management policies">{lanes.map(lane => <li key={lane.policy} className="flex items-baseline justify-between gap-3 border-b border-rule py-2 last:border-b-0">
            <span className={lane.allowed ? "font-medium" : "text-muted-foreground"}>{lane.words}</span>
            {lane.allowed ? <span className="font-mono text-meta text-muted-foreground">{lane.policy}</span> : <span className="text-note text-muted-foreground">Not allowed</span>}
          </li>)}</ul>
          <p className="pt-1.5 text-note text-muted-foreground">A stage may ask for less than this, and never for more.</p>
        </Section>
        {satellite && <Section title="Its agent">
          <Facts className="pt-1" items={satelliteFacts(satellite, now)}/>
          {satellite.activeOverrides > 0 && <p className="pt-2.5 text-status-degraded-text">{satellite.activeOverrides} local {satellite.activeOverrides === 1 ? "override" : "overrides"} taken during an outage {satellite.activeOverrides === 1 ? "has" : "have"} not been acknowledged.</p>}
        </Section>}
        <Section title="Facts" meta={inventory?.state === DataState.STALE ? <StatusPill tone="degraded" label={`Counted ${since(inventory.observedAtUnixMs, now) ?? "some time"} ago`}/> : undefined}>
          <Facts className="pt-1" items={[
            ...(identity ? [{ label: "Kept as", value: <span className="font-mono text-note [overflow-wrap:anywhere]">{identity.namespace}/{identity.name}</span> }] : []),
            ...(cluster.server ? [{ label: "Reached at", value: <span className="font-mono text-note [overflow-wrap:anywhere]">{cluster.server}</span> }] : []),
            { label: "Mode", value: modeWord(cluster.mode) },
            { label: "Version", value: cluster.kubernetesVersion || "not reported" },
            ...(counted ? [
              { label: "Nodes", value: `${counted.readyNodeCount} ready of ${counted.nodeCount}` },
              { label: "Pods", value: `${counted.runningPodCount} running of ${counted.podCount}` },
              { label: "Namespaces", value: counted.namespaceCount },
              { label: "Regions", value: list(counted.regions) },
              { label: "Zones", value: list(counted.zones) },
              { label: "Kubelets", value: list(counted.kubeletVersions) },
            ] : []),
          ]}/>
          {!counted && <p className="pt-2.5 text-note text-muted-foreground">{inventory?.unavailableReason || "The nodes and pods of this cluster cannot be counted."}</p>}
        </Section>
      </div>
    </div>
  </>
}

function detailSay(cluster: Cluster) {
  const mark = connectionMark(cluster)
  const where = cluster.provider?.region ? ` in ${cluster.provider.region}` : ""
  const version = cluster.kubernetesVersion ? `Kubernetes ${cluster.kubernetesVersion}${where}.` : ""
  const { inventory } = cluster
  const nodes = inventory && numbersAreReal(inventory.state) ? ` ${inventory.readyNodeCount} of ${inventory.nodeCount} machines are ready.` : ""
  return <><StatusPill {...mark} className="mr-3 text-name"/>{version}{nodes}</>
}

function Notice({
  kind,
  title,
  body,
}: {
  kind: "loading" | "empty" | "error"
  title: string
  body: string
}) {
  return (
    <>
      <PageHead title="Cluster" line={false} />
      <LineState kind={kind} title={title} className="mt-6">
        {body}
      </LineState>
    </>
  )
}
