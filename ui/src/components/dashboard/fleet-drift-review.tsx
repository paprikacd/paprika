"use client"

import { useQuery } from "@tanstack/react-query"
import { useMemo, useState, type ReactNode } from "react"

import {
  clusterLook,
  fleetSay,
  resourceRowKey,
} from "@/components/dashboard/drift/fleet-model"
import { FleetResource } from "@/components/dashboard/drift/fleet-resource"
import { FleetTable } from "@/components/dashboard/drift/fleet-table"
import { StationLine } from "@/components/dashboard/station-line"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { SearchField } from "@/components/ui/search-field"
import { StatusPill } from "@/components/ui/status-chip"
import {
  DataState,
  type FleetDriftClusterCell,
  type FleetDriftRecurrenceGroup,
  type FleetDriftResourceEntry,
  type GetFleetDriftReviewResponse,
} from "@/gen/paprika/v1/api_pb"
import { getFleetClient } from "@/lib/fleet-client"
import { STATUS_TONES } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

export interface FleetDriftReviewClient {
  getFleetDriftReview: (request: {
    namespace: string
    cluster: string
    project: string
    search: string
    includeFields: boolean
    pageSize: number
  }) => Promise<GetFleetDriftReviewResponse>
}

const defaultFleetDriftClient: FleetDriftReviewClient = {
  getFleetDriftReview: (request) => getFleetClient().getFleetDriftReview(request),
}

interface FleetDriftReviewProps {
  client?: FleetDriftReviewClient
  namespace?: string
  project?: string
  /** Switches between one application and all of them. */
  scopeSwitch?: ReactNode
  onOpenApplication?: (namespace: string, name: string) => void
}

const TITLE = "What differs from Git"

/**
 * Every application against Git at once. Each cluster is a stop on the line,
 * and pressing one keeps only its objects in the list under it.
 */
export function FleetDriftReview({
  client = defaultFleetDriftClient,
  namespace = "",
  project = "",
  scopeSwitch,
  onOpenApplication,
}: FleetDriftReviewProps) {
  const [selectedCluster, setSelectedCluster] = useState("")
  const [searchInput, setSearchInput] = useState("")
  const [selectedKey, setSelectedKey] = useState("")

  const query = useQuery({
    queryKey: ["fleet-drift-review", namespace, project],
    queryFn: () =>
      client.getFleetDriftReview({
        namespace,
        cluster: "",
        project,
        search: "",
        includeFields: true,
        pageSize: 100,
      }),
    refetchOnWindowFocus: false,
  })

  const data = query.data
  const clusters = useMemo(() => data?.clusters ?? [], [data])
  const allResources = useMemo(() => data?.resources ?? [], [data])
  const recurring = useMemo(() => data?.recurringDifferences ?? [], [data])

  const filteredResources = useMemo(() => {
    const q = searchInput.trim().toLowerCase()
    return allResources.filter((r) => {
      if (selectedCluster && r.clusterLabel !== selectedCluster) return false
      if (!q) return true
      return (
        r.resourceName.toLowerCase().includes(q) ||
        r.applicationName.toLowerCase().includes(q) ||
        r.kind.toLowerCase().includes(q) ||
        r.clusterLabel.toLowerCase().includes(q) ||
        r.applicationNamespace.toLowerCase().includes(q)
      )
    })
  }, [allResources, selectedCluster, searchInput])

  const selected: FleetDriftResourceEntry | undefined = useMemo(() => {
    if (filteredResources.length === 0) return undefined
    return (
      filteredResources.find((r) => resourceRowKey(r) === selectedKey) ??
      filteredResources[0]
    )
  }, [filteredResources, selectedKey])

  if (!data) {
    return (
      <>
        <PageHead title={TITLE} line={false} actions={scopeSwitch} />
        {query.isError ? (
          <LineState
            kind="error"
            title="The clusters could not be compared"
            className="mt-6"
            action={
              <ConsoleButton onClick={() => void query.refetch()}>Try again</ConsoleButton>
            }
          >
            {query.error instanceof Error
              ? query.error.message
              : "Could not load fleet drift review."}
          </LineState>
        ) : (
          <LineState kind="loading" title="Comparing every cluster" className="mt-6" />
        )}
      </>
    )
  }

  if (data.state === DataState.NOT_CONFIGURED) {
    return (
      <>
        <PageHead title={TITLE} line={false} actions={scopeSwitch} />
        <LineState kind="empty" title="Nothing compares the clusters yet" className="mt-6">
          {data.unavailableReason ||
            "Per-resource drift detail collection is not configured on this control plane."}
        </LineState>
      </>
    )
  }

  return (
    <>
      <PageHead
        title={TITLE}
        line={false}
        say={fleetSay(data)}
        actions={
          <>
            {scopeSwitch}
            <ConsoleButton
              disabled={query.isFetching}
              onClick={() => void query.refetch()}
            >
              {query.isFetching ? "Looking…" : "Look again"}
            </ConsoleButton>
          </>
        }
      />
      {clusters.length > 0 ? (
        <ClusterLine
          clusters={clusters}
          selected={selectedCluster}
          onSelect={setSelectedCluster}
        />
      ) : (
        <LineState kind="empty" title="No cluster was seen" className="mt-6">
          Nothing in this scope runs on a cluster Paprika knows.
        </LineState>
      )}

      <div className="grid min-w-0 gap-x-10 gap-y-8 pt-8 lg:grid-cols-[minmax(0,8fr)_minmax(0,5fr)] lg:grid-rows-[auto_1fr]">
        <div className="min-w-0">
          <Section
            title={selectedCluster ? `Objects on ${selectedCluster}` : "Objects"}
            meta={`${filteredResources.length} of ${allResources.length}`}
            actions={
              <>
                {selectedCluster ? (
                  <ConsoleButton tone="quiet" onClick={() => setSelectedCluster("")}>
                    Every cluster
                  </ConsoleButton>
                ) : null}
                <SearchField
                  label="Find an object"
                  hideLabel
                  placeholder="Object, application or kind"
                  value={searchInput}
                  onChange={setSearchInput}
                  className="w-full sm:w-[230px]"
                />
              </>
            }
          >
            <FleetTable
              resources={filteredResources}
              selectedKey={selected ? resourceRowKey(selected) : ""}
              onSelect={setSelectedKey}
            />
          </Section>
        </div>
        {selected ? (
          <div className="min-w-0 lg:col-start-2 lg:row-span-2 lg:row-start-1">
            <FleetResource entry={selected} onOpenApplication={onOpenApplication} />
          </div>
        ) : null}
        <div className="min-w-0 lg:col-start-1">
          <Recurring groups={recurring} notice={data.recurrenceNotice} />
        </div>
      </div>
      <p className="pt-6 text-note text-muted-foreground">
        {evaluatedSay(data.evaluatedAtUnixMs)}
      </p>
    </>
  )
}

function evaluatedSay(unixMs: bigint): string {
  if (!unixMs) return "When this was looked at was not reported."
  const at = new Date(Number(unixMs)).toISOString()
  return `Looked at ${at.replace("T", " ").slice(0, 19)} UTC.`
}

function ClusterLine({
  clusters,
  selected,
  onSelect,
}: {
  clusters: readonly FleetDriftClusterCell[]
  selected: string
  onSelect: (clusterLabel: string) => void
}) {
  return (
    <StationLine
      label="Clusters"
      className="mt-8"
      stops={clusters.map((cluster) => {
        const look = clusterLook(cluster.status)
        const active = selected !== "" && selected === cluster.clusterLabel
        return {
          key: `${cluster.clusterNamespace}/${cluster.clusterName}`,
          name: cluster.clusterLabel || cluster.clusterName,
          state: look.station,
          selected: active,
          onSelect: () => onSelect(active ? "" : cluster.clusterLabel),
          lines: (
            <>
              <span className={cn("block font-medium", STATUS_TONES[look.tone].text)}>
                {look.label}
              </span>
              <span className="block text-muted-foreground">{clusterDetail(cluster)}</span>
            </>
          ),
        }
      })}
    />
  )
}

function clusterDetail(cluster: FleetDriftClusterCell): string {
  if (cluster.statusReason) return cluster.statusReason
  if (cluster.totalApplications === 0) return ""
  if (cluster.driftedApplications > 0) {
    return `${cluster.driftedApplications} of ${cluster.totalApplications} applications`
  }
  return `${cluster.totalApplications} ${
    cluster.totalApplications === 1 ? "application" : "applications"
  }`
}

/** The same change in several places, right now. It is not a history. */
function Recurring({
  groups,
  notice,
}: {
  groups: readonly FleetDriftRecurrenceGroup[]
  notice: string
}) {
  return (
    <Section title="The same change in several places" meta={String(groups.length)}>
      {groups.length > 0 ? (
        <ul>
          {groups.map((group) => (
            <li
              key={`${group.kind}:${group.fieldPath}:${group.desired}:${group.live}`}
              className="flex items-start gap-3 border-b border-rule py-2 last:border-b-0"
            >
              <div className="min-w-0 flex-1 text-note">
                <p className="break-all">
                  {group.kind} <span className="font-mono">{group.fieldPath}</span>
                </p>
                <p className="break-all text-muted-foreground">
                  Git says <span className="font-mono">{group.desired || "nothing"}</span>,
                  they have <span className="font-mono">{group.live || "nothing"}</span>
                </p>
                <p className="break-words text-muted-foreground">
                  {[
                    group.applications.length > 0
                      ? `In ${group.applications.join(", ")}`
                      : "",
                    group.clusters.length > 0 ? `on ${group.clusters.join(", ")}` : "",
                  ]
                    .filter(Boolean)
                    .join(", ")}
                </p>
              </div>
              <StatusPill
                tone={group.ignored ? "pending" : "degraded"}
                label={`${group.occurrenceCount} times${group.ignored ? ", kept" : ""}`}
              />
            </li>
          ))}
        </ul>
      ) : (
        <p className="py-1 text-label text-(--text-secondary)">
          No change shows up in more than one place right now.
        </p>
      )}
      {notice ? <p className="pt-2 text-note text-muted-foreground">{notice}</p> : null}
    </Section>
  )
}
