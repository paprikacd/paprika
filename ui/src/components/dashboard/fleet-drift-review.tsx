"use client"

import { useQuery } from "@tanstack/react-query"
import Link from "next/link"
import { useMemo, useState } from "react"
import {
  AlertTriangle,
  Box,
  CheckCircle2,
  ExternalLink,
  HelpCircle,
  Info,
  RefreshCw,
  Search,
  ShieldCheck,
  XCircle,
} from "lucide-react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { StatusPill } from "@/components/ui/status-chip"
import {
  DataState,
  DriftReason,
  FleetDriftClusterStatus,
  FleetSyncState,
  type FleetDriftClusterCell,
  type FleetDriftFieldEntry,
  type FleetDriftResourceEntry,
  type GetFleetDriftReviewResponse,
} from "@/gen/paprika/v1/api_pb"
import { getFleetClient } from "@/lib/fleet-client"
import type { StatusTone } from "@/lib/status-tone"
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
  onOpenApplication?: (namespace: string, name: string) => void
  className?: string
}

function resourceRowKey(r: FleetDriftResourceEntry): string {
  return [
    r.clusterNamespace,
    r.clusterName,
    r.applicationNamespace,
    r.applicationName,
    r.group,
    r.version,
    r.kind,
    r.resourceNamespace,
    r.resourceName,
  ].join("/")
}

function formatUtcTimestamp(unixMs?: bigint): string {
  if (!unixMs || unixMs === BigInt(0)) return "—"
  const d = new Date(Number(unixMs))
  return (
    d.toISOString().replace("T", " ").slice(0, 19) + " UTC"
  )
}

function shortFieldLabel(pointer: string): string {
  const parts = pointer.split("/").filter(Boolean)
  if (parts.length === 0) return pointer
  if (parts.length >= 2 && (parts[parts.length - 2] === "requests" || parts[parts.length - 2] === "limits")) {
    return `${parts[parts.length - 1]} ${parts[parts.length - 2].replace(/s$/, "")}`
  }
  return parts[parts.length - 1]
}

function clusterStatusMeta(status: FleetDriftClusterStatus): {
  label: string
  tone: StatusTone
  icon: React.ReactNode
} {
  switch (status) {
    case FleetDriftClusterStatus.ALIGNED:
      return {
        label: "Aligned",
        tone: "healthy",
        icon: <CheckCircle2 className="size-3.5 shrink-0 text-status-healthy-text" />,
      }
    case FleetDriftClusterStatus.DRIFTED:
      return {
        label: "Drifted",
        tone: "failed",
        icon: <XCircle className="size-3.5 shrink-0 text-status-failed-text" />,
      }
    case FleetDriftClusterStatus.UNREACHABLE:
    case FleetDriftClusterStatus.UNKNOWN:
    default:
      return {
        label: "Unreachable / Unknown",
        tone: "unknown",
        icon: <HelpCircle className="size-3.5 shrink-0 text-neutral-600" />,
      }
  }
}

function entryStatusMeta(r: FleetDriftResourceEntry): {
  label: string
  tone: StatusTone
} {
  if (
    r.syncState === FleetSyncState.UNKNOWN ||
    (r.detailState !== DataState.OK && r.detailState !== DataState.STALE)
  ) {
    return { label: "Unknown", tone: "unknown" }
  }
  if (r.syncState === FleetSyncState.OUT_OF_SYNC) {
    return { label: "Drifted", tone: "failed" }
  }
  if (r.reason === DriftReason.IGNORED || r.ignoredFieldCount > 0) {
    return { label: "Ignored", tone: "pending" }
  }
  return { label: "Aligned", tone: "healthy" }
}

function actionabilitySummary(r: FleetDriftResourceEntry): {
  label: string
  tone: StatusTone
} {
  if (r.detailState !== DataState.OK && r.detailState !== DataState.STALE) {
    return { label: "Unavailable", tone: "unknown" }
  }
  if (r.actionableFieldCount > 0) {
    return {
      label: `${r.actionableFieldCount} actionable${
        r.ignoredFieldCount > 0 ? ` · ${r.ignoredFieldCount} ignored` : ""
      }`,
      tone: "degraded",
    }
  }
  if (r.ignoredFieldCount > 0) {
    return { label: `Covered by ignore rules (${r.ignoredFieldCount})`, tone: "pending" }
  }
  if (r.reason === DriftReason.RESOURCE_MISSING) {
    return { label: "Missing in cluster", tone: "failed" }
  }
  if (r.reason === DriftReason.PRUNE_PENDING) {
    return { label: "Pending prune", tone: "degraded" }
  }
  return { label: "Aligned", tone: "healthy" }
}

function gvkString(r: FleetDriftResourceEntry): string {
  const gv = r.group ? `${r.group}/${r.version}` : r.version
  return gv ? `${gv} ${r.kind}` : r.kind
}

function DriftSchematic({
  resourceName,
  fields,
}: {
  resourceName: string
  fields: readonly FleetDriftFieldEntry[]
}) {
  if (fields.length === 0) return null
  const top = fields.slice(0, 2)
  return (
    <div className="rounded-[2px] border border-rule-faint bg-inset p-3">
      <p className="font-mono text-kicker tracking-[0.06em] text-neutral-600 uppercase">
        Schematic
      </p>
      <div className="mt-2 flex flex-col items-center">
        <div className="max-w-full rounded-[2px] border border-rule bg-card px-3 py-1.5 text-center font-mono text-meta font-semibold text-foreground">
          <span className="break-all">{resourceName}</span>
        </div>
        <div className="h-3 w-px bg-rule" aria-hidden="true" />
        <div
          className={cn(
            "relative grid w-full gap-2 pt-2",
            top.length === 1 ? "grid-cols-1" : "grid-cols-2"
          )}
        >
          {top.length > 1 ? (
            <div
              className="pointer-events-none absolute top-0 right-1/4 left-1/4 h-px bg-rule"
              aria-hidden="true"
            />
          ) : null}
          {top.map((field) => (
            <div
              key={field.path}
              className="min-w-0 rounded-[2px] border border-rule bg-card px-2 py-1.5 text-center"
            >
              <p
                className="truncate font-mono text-kicker font-semibold text-neutral-700"
                title={field.path}
              >
                {shortFieldLabel(field.path)}
              </p>
              <p
                className="mt-0.5 truncate font-mono text-[11px] text-neutral-600"
                title={`${field.desired || "—"} → ${field.live || "—"}`}
              >
                {field.desired || "—"} → {field.live || "—"}
              </p>
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}

export function FleetDriftReview({
  client = defaultFleetDriftClient,
  namespace = "",
  project = "",
  onOpenApplication,
  className,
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

  if (query.isPending && !data) {
    return (
      <Blueprint className={className}>
        <BoardHeader title="Fleet drift review" />
        <p role="status" aria-busy="true" className="px-4 py-8 text-note text-muted-foreground">
          Collecting bounded fleet drift details…
        </p>
      </Blueprint>
    )
  }

  if (query.isError && !data) {
    return (
      <Blueprint className={className}>
        <BoardHeader
          title="Fleet drift review"
          actions={
            <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
              <RefreshCw className="size-3.5" />
              Retry
            </Button>
          }
        />
        <div
          role="alert"
          className="flex items-start gap-2.5 bg-status-failed-fill px-4 py-3 text-note text-status-failed-text"
        >
          <XCircle className="mt-0.5 size-4 shrink-0" />
          <p>
            {query.error instanceof Error
              ? query.error.message
              : "Could not load fleet drift review."}
          </p>
        </div>
      </Blueprint>
    )
  }

  if (!data) return null

  if (data.state === DataState.NOT_CONFIGURED) {
    return (
      <Blueprint className={className}>
        <BoardHeader title="Fleet drift review" />
        <div className="p-4">
          <div className="flex items-start gap-2.5 rounded-[2px] border border-rule bg-inset px-3.5 py-3 text-note text-neutral-700">
            <Info className="mt-0.5 size-4 shrink-0 text-neutral-600" />
            <div>
              <p className="font-semibold text-foreground">
                Drift detail collector is not configured
              </p>
              <p className="mt-0.5 text-muted-foreground">
                {data.unavailableReason ||
                  "Per-resource drift detail collection is not configured on this control plane."}
              </p>
            </div>
          </div>
        </div>
      </Blueprint>
    )
  }

  const openDiffHref = selected
    ? `/dashboard/diff/?namespace=${encodeURIComponent(selected.applicationNamespace)}&name=${encodeURIComponent(selected.applicationName)}`
    : "/dashboard/diff/"
  const reviewExceptionHref = selected
    ? `/dashboard/diff/?namespace=${encodeURIComponent(selected.applicationNamespace)}&name=${encodeURIComponent(selected.applicationName)}`
    : "/dashboard/diff/"

  return (
    <div className={cn("space-y-4", className)}>
      {/* ── Top review bar ─────────────────────────────────────────── */}
      <Blueprint>
        <BoardHeader
          title="Fleet drift review"
          meta={`${formatUtcTimestamp(data.evaluatedAtUnixMs)} · ${data.totalApplicationsScanned} apps${data.truncated ? " (capped)" : ""}`}
        />

        <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
            <label className="relative flex min-w-0 flex-1 items-center sm:max-w-xs">
              <Search className="pointer-events-none absolute left-2.5 size-3.5 text-neutral-500" />
              <input
                type="search"
                aria-label="Filter drift resources"
                placeholder="Filter app, resource, kind, cluster…"
                value={searchInput}
                onChange={(e) => setSearchInput(e.target.value)}
                className="h-8 w-full min-w-0 rounded-[2px] border border-rule bg-card pr-2.5 pl-8 font-mono text-meta text-foreground placeholder:text-neutral-500 focus-visible:outline-2 focus-visible:outline-ring"
              />
            </label>
            {selectedCluster ? (
              <button
                type="button"
                onClick={() => setSelectedCluster("")}
                className="inline-flex h-8 items-center gap-1.5 rounded-[2px] border border-primary/40 bg-primary/10 px-2.5 font-mono text-meta font-semibold text-foreground hover:bg-primary/15"
              >
                cluster: {selectedCluster} ×
              </button>
            ) : null}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {selected && onOpenApplication ? (
              <Button
                type="button"
                variant="default"
                size="sm"
                onClick={() =>
                  onOpenApplication(selected.applicationNamespace, selected.applicationName)
                }
                className="gap-1.5 text-primary-foreground"
              >
                <Search className="size-3.5" />
                Open resource diff
              </Button>
            ) : (
              <Link
                href={openDiffHref}
                className="inline-flex h-8 items-center gap-1.5 rounded-[2px] border border-primary bg-primary px-3 text-xs font-medium text-primary-foreground no-underline hover:bg-primary/90"
              >
                <Search className="size-3.5" />
                Open resource diff
              </Link>
            )}

            <Link
              href={reviewExceptionHref}
              className="inline-flex h-8 items-center gap-1.5 rounded-[2px] border border-rule bg-card px-2.5 text-xs font-medium text-foreground no-underline hover:bg-inset"
            >
              <ExternalLink className="size-3.5" />
              Review scoped exception
            </Link>

            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={query.isFetching}
              onClick={() => void query.refetch()}
              className="gap-1.5"
            >
              <RefreshCw className={cn("size-3.5", query.isFetching && "animate-spin")} />
              Refresh
            </Button>
          </div>
        </div>
      </Blueprint>

      {/* ── Main two-column workspace ───────────────────────────────── */}
      <div className="grid grid-cols-1 gap-4 xl:grid-cols-[minmax(0,1fr)_360px]">
        {/* Left column: Cluster Matrix, Resources list, Cross-fleet Recurrence */}
        <div className="min-w-0 space-y-4">
          {/* Cluster Matrix */}
          <Blueprint>
            <BoardHeader
              title={`Cluster matrix (${data.totalClusters})`}
              meta={`Aligned ${data.alignedClusters} · Drifted ${data.driftedClusters} · Unknown ${data.unreachableClusters}`}
            />

            {clusters.length === 0 ? (
              <p className="px-4 py-6 text-note text-muted-foreground">
                No clusters observed in the current scope.
              </p>
            ) : (
              <div className="grid grid-cols-1 gap-2 p-3.5 sm:grid-cols-2 lg:grid-cols-4">
                {clusters.map((cell: FleetDriftClusterCell) => {
                  const meta = clusterStatusMeta(cell.status)
                  const isActive = selectedCluster === cell.clusterLabel
                  return (
                    <button
                      key={`${cell.clusterNamespace}/${cell.clusterName}`}
                      type="button"
                      aria-pressed={isActive}
                      onClick={() =>
                        setSelectedCluster(isActive ? "" : cell.clusterLabel)
                      }
                      className={cn(
                        "flex min-w-0 flex-col items-start rounded-[2px] border px-3 py-2.5 text-left transition-colors focus-visible:outline-2 focus-visible:outline-ring",
                        isActive
                          ? "border-primary bg-primary/10"
                          : "border-rule bg-card hover:bg-inset"
                      )}
                    >
                      <span className="w-full truncate font-mono text-note font-semibold text-foreground">
                        {cell.clusterLabel || cell.clusterName}
                      </span>
                      <span className="mt-1 inline-flex items-center gap-1.5 text-meta font-medium text-neutral-800">
                        {meta.icon}
                        <span>{meta.label}</span>
                      </span>
                      {cell.statusReason ? (
                        <span
                          className="mt-0.5 line-clamp-1 w-full text-kicker text-muted-foreground"
                          title={cell.statusReason}
                        >
                          {cell.statusReason}
                        </span>
                      ) : cell.totalApplications > 0 ? (
                        <span className="mt-0.5 font-mono text-kicker text-muted-foreground tabular-nums">
                          {cell.driftedApplications > 0
                            ? `${cell.driftedApplications}/${cell.totalApplications} drifted`
                            : `${cell.totalApplications} ${cell.totalApplications === 1 ? "app" : "apps"}`}
                        </span>
                      ) : null}
                    </button>
                  )
                })}
              </div>
            )}
          </Blueprint>

          {/* Resources table / mobile cards */}
          <Blueprint>
            <BoardHeader
              title={`Resources (${filteredResources.length})`}
              meta="Select a resource to inspect"
            />

            {filteredResources.length === 0 ? (
              <p className="px-4 py-6 text-note text-muted-foreground">
                No managed resources match the current filter.
              </p>
            ) : (
              <>
                {/* Desktop table */}
                <div className="hidden overflow-x-auto md:block">
                  <table className="w-full border-collapse text-left">
                    <thead>
                      <tr className="border-b border-rule bg-inset font-mono text-kicker text-neutral-600 uppercase">
                        <th className="px-3.5 py-2 font-semibold">Resource</th>
                        <th className="px-3.5 py-2 font-semibold">Cluster</th>
                        <th className="px-3.5 py-2 font-semibold">Application</th>
                        <th className="px-3.5 py-2 font-semibold">Drift status</th>
                        <th className="px-3.5 py-2 font-semibold">Fields</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-rule-faint text-note">
                      {filteredResources.map((r) => {
                        const key = resourceRowKey(r)
                        const isSelected = selected ? resourceRowKey(selected) === key : false
                        const status = entryStatusMeta(r)
                        return (
                          <tr
                            key={key}
                            onClick={() => setSelectedKey(key)}
                            className={cn(
                              "cursor-pointer transition-colors",
                              isSelected ? "bg-primary/10" : "bg-card hover:bg-inset"
                            )}
                          >
                            <td className="px-3.5 py-2.5">
                              <button
                                type="button"
                                onClick={() => setSelectedKey(key)}
                                aria-pressed={isSelected}
                                className="flex min-w-0 items-center gap-2 text-left font-medium text-foreground focus-visible:outline-2 focus-visible:outline-ring"
                              >
                                <Box className="size-3.5 shrink-0 text-neutral-600" />
                                <span className="min-w-0">
                                  <span className="block truncate font-mono text-meta font-semibold">
                                    {r.resourceName}
                                  </span>
                                  <span className="block truncate font-mono text-kicker text-muted-foreground">
                                    {gvkString(r)}
                                  </span>
                                </span>
                              </button>
                            </td>
                            <td className="px-3.5 py-2.5 font-mono text-meta text-neutral-700">
                              {r.clusterLabel || "—"}
                            </td>
                            <td className="px-3.5 py-2.5 font-mono text-meta text-neutral-700">
                              {r.applicationNamespace}/{r.applicationName}
                            </td>
                            <td className="px-3.5 py-2.5 whitespace-nowrap">
                              <StatusPill
                                tone={status.tone}
                                label={status.label}
                                className="text-kicker"
                              />
                            </td>
                            <td className="px-3.5 py-2.5 font-mono text-kicker text-neutral-700 tabular-nums">
                              {r.detailState !== DataState.OK && r.detailState !== DataState.STALE
                                ? "—"
                                : r.changedFieldCount > 0
                                  ? `${r.actionableFieldCount} act · ${r.ignoredFieldCount} ign`
                                  : "0"}
                            </td>
                          </tr>
                        )
                      })}
                    </tbody>
                  </table>
                </div>

                {/* Mobile stacked cards (0 horizontal overflow at 390px) */}
                <ul className="divide-y divide-rule-faint md:hidden">
                  {filteredResources.map((r) => {
                    const key = resourceRowKey(r)
                    const isSelected = selected ? resourceRowKey(selected) === key : false
                    const status = entryStatusMeta(r)
                    return (
                      <li key={key}>
                        <button
                          type="button"
                          aria-pressed={isSelected}
                          onClick={() => setSelectedKey(key)}
                          className={cn(
                            "w-full space-y-1.5 px-3.5 py-3 text-left transition-colors",
                            isSelected ? "bg-primary/10" : "bg-card hover:bg-inset"
                          )}
                        >
                          <div className="flex items-center justify-between gap-2">
                            <span className="min-w-0 truncate font-mono text-meta font-semibold text-foreground">
                              {r.resourceName}
                            </span>
                            <StatusPill
                              tone={status.tone}
                              label={status.label}
                              className="shrink-0 text-kicker"
                            />
                          </div>
                          <p className="truncate font-mono text-kicker text-muted-foreground">
                            {gvkString(r)} · {r.clusterLabel || "—"} · {r.applicationNamespace}/{r.applicationName}
                          </p>
                        </button>
                      </li>
                    )
                  })}
                </ul>
              </>
            )}
          </Blueprint>

          {/* Current-snapshot recurring differences + honesty notice */}
          <Blueprint>
            <BoardHeader
              title={`Cross-fleet recurring differences (${recurring.length})`}
              meta="Grouped across current snapshot"
            />
            <div className="space-y-2.5 p-3.5">
              {recurring.length > 0 ? (
                <ul className="divide-y divide-rule-faint rounded-[2px] border border-rule-faint">
                  {recurring.map((g) => (
                    <li
                      key={`${g.kind}:${g.fieldPath}:${g.desired}:${g.live}`}
                      className="flex flex-wrap items-center justify-between gap-2 bg-card px-3 py-2 text-meta"
                    >
                      <div className="min-w-0 flex-1">
                        <p className="font-mono font-semibold break-all text-foreground">
                          {g.kind} {g.fieldPath}
                        </p>
                        <p className="mt-0.5 font-mono text-kicker text-muted-foreground break-all">
                          desired {g.desired || "—"} → observed {g.live || "—"} · clusters:{" "}
                          {g.clusters.join(", ") || "—"}
                        </p>
                      </div>
                      <StatusPill
                        tone={g.ignored ? "pending" : "degraded"}
                        label={`${g.occurrenceCount}× ${g.ignored ? "ignored" : "drifted"}`}
                        className="shrink-0 text-kicker"
                      />
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="text-note text-muted-foreground">
                  No identical field differences recurred across multiple resources in this snapshot.
                </p>
              )}
              {data.recurrenceNotice ? (
                <p className="text-kicker leading-relaxed text-muted-foreground">
                  {data.recurrenceNotice}
                </p>
              ) : null}
            </div>
          </Blueprint>
        </div>

        {/* Right rail: Selected Resource Semantic Diff, Ownership & Ignore-Rule Context */}
        <div className="min-w-0 space-y-4">
          {selected ? (
            <Blueprint>
              <BoardHeader
                title={`${selected.kind}: ${selected.resourceName}`}
                meta={`Cluster: ${selected.clusterLabel || "—"} · ${selected.applicationNamespace}/${selected.applicationName}`}
              />
              <div className="space-y-4 p-3.5">
                {/* Summary facts */}
                <dl className="space-y-1.5 text-meta">
                  <div className="flex items-center justify-between gap-2">
                    <dt className="text-neutral-600">Drift status</dt>
                    <dd>
                      <StatusPill
                        tone={entryStatusMeta(selected).tone}
                        label={entryStatusMeta(selected).label}
                        className="text-kicker"
                      />
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <dt className="text-neutral-600">Actionability</dt>
                    <dd>
                      <StatusPill
                        tone={actionabilitySummary(selected).tone}
                        label={actionabilitySummary(selected).label}
                        className="text-kicker"
                      />
                    </dd>
                  </div>
                  <div className="flex items-baseline justify-between gap-2">
                    <dt className="shrink-0 text-neutral-600">GVK</dt>
                    <dd className="truncate text-right font-mono text-foreground" title={gvkString(selected)}>
                      {gvkString(selected)}
                    </dd>
                  </div>
                  <div className="flex items-baseline justify-between gap-2">
                    <dt className="shrink-0 text-neutral-600">Namespace</dt>
                    <dd className="truncate text-right font-mono text-foreground">
                      {selected.resourceNamespace || "cluster-scoped"}
                    </dd>
                  </div>
                  {selected.resourceVersion ? (
                    <div className="flex items-baseline justify-between gap-2">
                      <dt className="shrink-0 text-neutral-600">ResourceVersion</dt>
                      <dd className="font-mono text-foreground tabular-nums">
                        {selected.resourceVersion}
                      </dd>
                    </div>
                  ) : null}
                  {selected.desiredRevision ? (
                    <div className="flex items-baseline justify-between gap-2">
                      <dt className="shrink-0 text-neutral-600">Desired revision</dt>
                      <dd className="truncate text-right font-mono text-foreground" title={selected.desiredRevision}>
                        {selected.desiredRevision}
                      </dd>
                    </div>
                  ) : null}
                  <div className="flex items-baseline justify-between gap-2">
                    <dt className="shrink-0 text-neutral-600">Last writer</dt>
                    <dd className="truncate text-right font-mono text-foreground" title={selected.lastAppliedBy || "Unknown"}>
                      {selected.lastAppliedBy || "Unknown"}
                    </dd>
                  </div>
                </dl>

                {/* Unavailable / unreachable state */}
                {selected.detailState !== DataState.OK &&
                selected.detailState !== DataState.STALE ? (
                  <div className="flex items-start gap-2 rounded-[2px] border border-status-degraded-line bg-status-degraded-fill px-3 py-2.5 text-meta text-status-degraded-text">
                    <AlertTriangle className="mt-0.5 size-4 shrink-0" />
                    <p className="min-w-0 leading-relaxed">
                      {selected.unavailableReason ||
                        "Live drift details are unavailable for this resource."}
                    </p>
                  </div>
                ) : null}

                {/* Desired / Observed changes */}
                {selected.fields.length > 0 ? (
                  <div className="space-y-2 border-t border-rule-faint pt-3">
                    <p className="font-mono text-kicker font-semibold tracking-[0.06em] text-neutral-600 uppercase">
                      Desired / observed changes ({selected.changedFieldCount}
                      {selected.fieldsTruncated ? "+" : ""})
                    </p>
                    <div className="overflow-x-auto rounded-[2px] border border-rule-faint">
                      <table className="w-full border-collapse text-left text-meta">
                        <thead>
                          <tr className="border-b border-rule-faint bg-inset font-mono text-kicker text-neutral-600 uppercase">
                            <th className="px-2 py-1.5 font-semibold">Field</th>
                            <th className="px-2 py-1.5 font-semibold">Desired</th>
                            <th className="px-2 py-1.5 font-semibold">Observed</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-rule-faint bg-card">
                          {selected.fields.map((f) => (
                            <tr key={f.path}>
                              <td className="max-w-[140px] px-2 py-1.5 align-top">
                                <div
                                  className="font-mono text-kicker font-semibold break-all text-foreground"
                                  title={f.path}
                                >
                                  {shortFieldLabel(f.path)}
                                </div>
                                <div className="mt-0.5 flex flex-wrap items-center gap-1">
                                  <span
                                    className={cn(
                                      "rounded-[2px] px-1 py-px font-mono text-[10px]",
                                      f.ignored
                                        ? "bg-inset text-neutral-600"
                                        : "bg-status-degraded-fill text-status-degraded-text"
                                    )}
                                  >
                                    {f.ignored ? "ignored" : "actionable"}
                                  </span>
                                  {f.fieldManager ? (
                                    <span
                                      className="truncate font-mono text-[10px] text-muted-foreground"
                                      title={`managedFields: ${f.fieldManager}`}
                                    >
                                      {f.fieldManager}
                                    </span>
                                  ) : null}
                                </div>
                              </td>
                              <td className="px-2 py-1.5 align-top font-mono text-kicker break-all text-diff-add-text">
                                {f.desired || "—"}
                              </td>
                              <td className="px-2 py-1.5 align-top font-mono text-kicker break-all text-diff-del-text">
                                {f.live || "—"}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                    {selected.fieldsTruncated ? (
                      <p className="font-mono text-kicker text-muted-foreground">
                        Showing {selected.fields.length} of {selected.changedFieldCount} changed fields (capped).
                      </p>
                    ) : null}
                  </div>
                ) : null}

                {/* Ownership */}
                <div className="space-y-1.5 border-t border-rule-faint pt-3 text-meta">
                  <p className="font-mono text-kicker font-semibold tracking-[0.06em] text-neutral-600 uppercase">
                    Ownership
                  </p>
                  {selected.owner || selected.ownerLabel || selected.onCall ? (
                    <dl className="space-y-1">
                      {selected.owner ? (
                        <div className="flex justify-between gap-2">
                          <dt className="text-neutral-600">Owner</dt>
                          <dd className="font-mono text-foreground">{selected.owner}</dd>
                        </div>
                      ) : null}
                      {selected.ownerLabel ? (
                        <div className="flex justify-between gap-2">
                          <dt className="text-neutral-600">Team</dt>
                          <dd className="font-mono text-foreground">{selected.ownerLabel}</dd>
                        </div>
                      ) : null}
                      {selected.onCall ? (
                        <div className="flex justify-between gap-2">
                          <dt className="text-neutral-600">Contact</dt>
                          <dd className="font-mono text-foreground">{selected.onCall}</dd>
                        </div>
                      ) : null}
                    </dl>
                  ) : (
                    <p className="text-kicker text-muted-foreground">
                      No operational ownership configured on this Application.
                    </p>
                  )}
                </div>

                {/* Ignore-rule context */}
                <div className="space-y-1.5 border-t border-rule-faint pt-3 text-meta">
                  <p className="font-mono text-kicker font-semibold tracking-[0.06em] text-neutral-600 uppercase">
                    Ignore-rule context
                  </p>
                  {selected.existingIgnoreRules.length > 0 ? (
                    <div className="space-y-1.5">
                      <p className="inline-flex items-center gap-1.5 font-mono text-kicker font-semibold text-status-healthy-text">
                        <ShieldCheck className="size-3.5" />
                        Present ({selected.existingIgnoreRules.length})
                      </p>
                      <ul className="space-y-1.5">
                        {selected.existingIgnoreRules.map((rule, idx) => (
                          <li
                            key={`${rule.kind}-${rule.name}-${idx}`}
                            className="rounded-[2px] border border-rule-faint bg-inset px-2.5 py-2 text-kicker"
                          >
                            <p className="font-mono font-semibold break-all text-foreground">
                              {rule.jsonPointers.join(", ")}
                            </p>
                            {rule.reason ? (
                              <p className="mt-0.5 text-muted-foreground">{rule.reason}</p>
                            ) : null}
                          </li>
                        ))}
                      </ul>
                    </div>
                  ) : (
                    <p className="text-kicker text-muted-foreground">
                      No matching ignoreDifferences rules on this resource.
                    </p>
                  )}
                </div>

                {/* Schematic */}
                <DriftSchematic
                  resourceName={selected.resourceName}
                  fields={selected.fields}
                />
              </div>
            </Blueprint>
          ) : (
            <Blueprint>
              <BoardHeader title="Resource detail" />
              <p className="px-4 py-6 text-note text-muted-foreground">
                Select a resource to inspect its desired vs observed field differences and ignore-rule context.
              </p>
            </Blueprint>
          )}
        </div>
      </div>
    </div>
  )
}
