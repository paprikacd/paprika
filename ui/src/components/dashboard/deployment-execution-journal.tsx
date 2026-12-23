"use client"

import { useQuery } from "@tanstack/react-query"
import Link from "next/link"
import { useMemo, useState } from "react"
import {
  AlertTriangle,
  Box,
  CheckCircle2,
  Clock,
  Download,
  ExternalLink,
  Info,
  Loader2,
  RefreshCw,
  Search,
  ShieldAlert,
  XCircle,
} from "lucide-react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { CopyField } from "@/components/ui/copy-field"
import { StatusPill } from "@/components/ui/status-chip"
import {
  DataState,
  ExecutionJournalEventCategory,
  ExecutionJournalEventStatus,
  ExecutionResourceRetentionState,
  type ExecutionJournalComponent,
  type ExecutionJournalEvent,
  type GetDeploymentExecutionJournalResponse,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"
import { applicationClient } from "@/lib/use-application-data"
import { cn } from "@/lib/utils"

interface DeploymentExecutionJournalProps {
  namespace: string
  name: string
  defaultReleaseName?: string
  className?: string
}

function formatTimeShort(unixMs?: bigint): string {
  if (!unixMs || unixMs === BigInt(0)) return "—"
  return new Date(Number(unixMs)).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  })
}

function formatDateBadge(unixMs?: bigint): string {
  if (!unixMs || unixMs === BigInt(0)) return "—"
  return new Date(Number(unixMs)).toLocaleDateString([], {
    day: "2-digit",
    month: "short",
    year: "numeric",
  })
}

function formatTimestampFull(unixMs?: bigint): string {
  if (!unixMs || unixMs === BigInt(0)) return "—"
  return new Date(Number(unixMs)).toLocaleString([], {
    day: "2-digit",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
    timeZoneName: "short",
  })
}

function shortDigest(digest?: string): string {
  if (!digest) return "—"
  const raw = digest.replace(/^sha256:/, "")
  if (raw.length <= 10) return raw
  return `${raw.slice(0, 4)}…${raw.slice(-4)}`
}

function statusLabel(status: ExecutionJournalEventStatus): string {
  switch (status) {
    case ExecutionJournalEventStatus.STARTED:
      return "Started"
    case ExecutionJournalEventStatus.PASSED:
      return "Passed"
    case ExecutionJournalEventStatus.ELIGIBLE:
      return "Eligible"
    case ExecutionJournalEventStatus.FAILED:
      return "Failed"
    case ExecutionJournalEventStatus.PENDING:
      return "Pending"
    case ExecutionJournalEventStatus.ABORTED:
      return "Aborted"
    default:
      return "Unknown"
  }
}

function categoryTypeLabel(cat: ExecutionJournalEventCategory): string {
  switch (cat) {
    case ExecutionJournalEventCategory.SOURCE:
      return "Source observation"
    case ExecutionJournalEventCategory.CANDIDATE:
      return "Candidate artifact"
    case ExecutionJournalEventCategory.VERIFICATION:
      return "Verification check"
    case ExecutionJournalEventCategory.APPROVAL:
      return "Approval binding"
    case ExecutionJournalEventCategory.WINDOW:
      return "Sync window evaluation"
    case ExecutionJournalEventCategory.APPLY:
      return "Resource application"
    case ExecutionJournalEventCategory.HEALTH:
      return "Workload health observation"
    case ExecutionJournalEventCategory.ROLLBACK_PREVIEW:
      return "Rollback preview (read-only)"
    case ExecutionJournalEventCategory.ROLLBACK:
      return "Rollback execution"
    case ExecutionJournalEventCategory.ROLLOUT_GATE:
      return "Rollout gate receipt"
    case ExecutionJournalEventCategory.PIPELINE_RUN:
      return "Pipeline execution"
    default:
      return "Execution event"
  }
}

function retentionLabel(state: ExecutionResourceRetentionState): string {
  switch (state) {
    case ExecutionResourceRetentionState.RETAINED:
      return "Retained"
    case ExecutionResourceRetentionState.EXPIRED:
      return "No longer retained"
    case ExecutionResourceRetentionState.MISSING_EVIDENCE:
      return "Unverified"
    default:
      return "N/A"
  }
}

function retentionTone(state: ExecutionResourceRetentionState): StatusTone {
  switch (state) {
    case ExecutionResourceRetentionState.RETAINED:
      return "healthy"
    case ExecutionResourceRetentionState.EXPIRED:
      return "degraded"
    default:
      return "unknown"
  }
}

function EventStatusIcon({ status }: { status: ExecutionJournalEventStatus }) {
  switch (status) {
    case ExecutionJournalEventStatus.PASSED:
    case ExecutionJournalEventStatus.ELIGIBLE:
      return <CheckCircle2 className="h-4 w-4 shrink-0 text-status-healthy-text" aria-hidden="true" />
    case ExecutionJournalEventStatus.FAILED:
    case ExecutionJournalEventStatus.ABORTED:
      return <XCircle className="h-4 w-4 shrink-0 text-status-failed-text" aria-hidden="true" />
    case ExecutionJournalEventStatus.PENDING:
      return <Clock className="h-4 w-4 shrink-0 text-status-degraded-text" aria-hidden="true" />
    default:
      return <Clock className="h-4 w-4 shrink-0 text-neutral-500" aria-hidden="true" />
  }
}

function ApplicationCompositionSchematic({
  appName,
  components,
}: {
  appName: string
  components: ExecutionJournalComponent[]
}) {
  const shown = components.slice(0, 2)
  const extra = Math.max(0, components.length - 2)

  return (
    <div className="rounded-[4px] border border-border bg-muted/30 p-3">
      <div className="mb-1 text-meta font-medium text-muted-foreground">Schematic</div>
      <svg
        viewBox="0 0 320 136"
        className="mx-auto h-auto w-full max-w-[320px]"
        role="img"
        aria-label={`Application composition for ${appName} with ${components.length} component(s)`}
      >
        <rect
          x="84"
          y="8"
          width="152"
          height="36"
          rx="6"
          fill="var(--surface-inset)"
          stroke="var(--muted-foreground)"
          strokeWidth="1.25"
        />
        <text x="160" y="30" textAnchor="middle" fontSize="12" fontWeight="600" fill="var(--foreground)">
          {appName.length > 22 ? `${appName.slice(0, 21)}…` : appName}
        </text>

        {shown.length === 1 ? (
          <>
            <line x1="160" y1="44" x2="160" y2="74" stroke="var(--muted-foreground)" strokeWidth="1.25" />
            <rect
              x="64"
              y="74"
              width="192"
              height="48"
              rx="6"
              fill="var(--surface-inset)"
              stroke="var(--muted-foreground)"
              strokeWidth="1.25"
            />
            <text x="160" y="94" textAnchor="middle" fontSize="11.5" fontWeight="600" fill="var(--foreground)">
              {shown[0].name}
            </text>
            <text
              x="160"
              y="110"
              textAnchor="middle"
              fontSize="10.5"
              fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
              fill="var(--foreground)"
            >
              {shortDigest(shown[0].digest)}
            </text>
          </>
        ) : (
          <>
            <line x1="160" y1="44" x2="160" y2="60" stroke="var(--muted-foreground)" strokeWidth="1.25" />
            <line x1="80" y1="60" x2="240" y2="60" stroke="var(--muted-foreground)" strokeWidth="1.25" />
            <line x1="80" y1="60" x2="80" y2="74" stroke="var(--muted-foreground)" strokeWidth="1.25" />
            <line x1="240" y1="60" x2="240" y2="74" stroke="var(--muted-foreground)" strokeWidth="1.25" />
            {shown.map((comp, idx) => {
              const x = idx === 0 ? 10 : 170
              const cx = x + 70
              return (
                <g key={comp.name}>
                  <rect
                    x={x}
                    y="74"
                    width="140"
                    height="48"
                    rx="6"
                    fill="var(--surface-inset)"
                    stroke="var(--muted-foreground)"
                    strokeWidth="1.25"
                  />
                  <text
                    x={cx}
                    y="94"
                    textAnchor="middle"
                    fontSize="11"
                    fontWeight="600"
                    fill="var(--foreground)"
                  >
                    {comp.name.length > 18 ? `${comp.name.slice(0, 17)}…` : comp.name}
                  </text>
                  <text
                    x={cx}
                    y="110"
                    textAnchor="middle"
                    fontSize="10.5"
                    fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
                    fill="var(--foreground)"
                  >
                    {shortDigest(comp.digest)}
                  </text>
                </g>
              )
            })}
          </>
        )}
      </svg>
      {extra > 0 ? (
        <div className="mt-1 text-center text-meta text-muted-foreground">
          + {extra} more component{extra === 1 ? "" : "s"}
        </div>
      ) : null}
    </div>
  )
}

function serializeJournalExport(data: GetDeploymentExecutionJournalResponse): string {
  return JSON.stringify(
    {
      application: data.application
        ? { namespace: data.application.namespace, name: data.application.name }
        : null,
      releaseName: data.releaseName,
      configId: data.configId,
      targetLabel: data.targetLabel,
      retentionLimit: data.retentionLimit,
      evictedCount: Number(data.evictedCount),
      retentionHorizon: data.retentionHorizonUnixMs
        ? new Date(Number(data.retentionHorizonUnixMs)).toISOString()
        : null,
      gaps: data.gaps.map((g) => ({
        gapId: g.gapId,
        reason: g.reason,
        startAt: new Date(Number(g.startAtUnixMs)).toISOString(),
        endAt: new Date(Number(g.endAtUnixMs)).toISOString(),
        detail: g.detail,
      })),
      events: data.events.map((ev) => ({
        eventId: ev.eventId,
        ingestionSeq: Number(ev.ingestionSeq),
        occurredAt: new Date(Number(ev.occurredAtUnixMs)).toISOString(),
        recordedAt: new Date(Number(ev.recordedAtUnixMs)).toISOString(),
        outOfOrder: ev.outOfOrder,
        delayed: ev.delayed,
        releaseName: ev.releaseName,
        attemptId: ev.attemptId,
        causalParentId: ev.causalParentId,
        operation: ev.operation,
        title: ev.title,
        status: statusLabel(ev.status),
        resultSummary: ev.resultSummary,
        resourceRef: ev.resourceRef
          ? {
              kind: ev.resourceRef.kind,
              namespace: ev.resourceRef.namespace,
              name: ev.resourceRef.name,
              retentionState: retentionLabel(ev.resourceRef.retentionState),
            }
          : null,
      })),
      chronologyNotice: data.chronologyNotice,
    },
    null,
    2
  )
}

export function DeploymentExecutionJournal({
  namespace,
  name,
  defaultReleaseName = "",
  className,
}: DeploymentExecutionJournalProps) {
  const [releaseFilter, setReleaseFilter] = useState(defaultReleaseName)
  const [selectedEventId, setSelectedEventId] = useState<string | null>(null)
  const [cursor, setCursor] = useState("")
  const [exportNotice, setExportNotice] = useState<string | null>(null)

  const journalQuery = useQuery({
    queryKey: ["deployment-execution-journal", namespace, name, releaseFilter, cursor],
    queryFn: () =>
      applicationClient.getDeploymentExecutionJournal({
        namespace,
        name,
        releaseName: releaseFilter,
        pageSize: 50,
        cursor,
      }),
    enabled: Boolean(namespace && name),
    retry: false,
  })

  const data = journalQuery.data

  const defaultSelectedEvent = useMemo(() => {
    const list = data?.events ?? []
    if (list.length === 0) return null
    return (
      list.find((ev) => ev.category === ExecutionJournalEventCategory.APPLY) ??
      list[list.length - 1]
    )
  }, [data])

  const selectedEvent: ExecutionJournalEvent | null = useMemo(() => {
    const list = data?.events ?? []
    if (selectedEventId) {
      const found = list.find((ev) => ev.eventId === selectedEventId)
      if (found) return found
    }
    return defaultSelectedEvent
  }, [data, selectedEventId, defaultSelectedEvent])

  const handleInspectSelected = () => {
    if (selectedEvent) {
      setSelectedEventId(selectedEvent.eventId)
    }
  }

  const handleExportJournal = () => {
    if (!data) return
    const text = serializeJournalExport(data)
    if (
      typeof window !== "undefined" &&
      typeof URL !== "undefined" &&
      typeof URL.createObjectURL === "function"
    ) {
      const blob = new Blob([text], { type: "application/json" })
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement("a")
      anchor.href = url
      anchor.download = `${name}-execution-journal.json`
      anchor.click()
      URL.revokeObjectURL(url)
    }
    setExportNotice("Exported durable execution journal JSON snapshot (read-only).")
  }

  if (journalQuery.isPending) {
    return (
      <Blueprint className={cn("p-6", className)}>
        <div className="flex items-center gap-2 text-sm text-muted-foreground">
          <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
          Loading deployment execution journal…
        </div>
      </Blueprint>
    )
  }

  if (journalQuery.isError || !data) {
    return (
      <Blueprint className={cn("p-6", className)}>
        <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-start gap-2.5 text-sm text-status-failed-text">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-status-failed-text" aria-hidden="true" />
            <div>
              <div className="font-semibold">Unable to load deployment execution journal</div>
              <p className="mt-0.5 text-note text-muted-foreground">
                {journalQuery.error instanceof Error
                  ? journalQuery.error.message
                  : "Check control-plane access and retry."}
              </p>
            </div>
          </div>
          <Button variant="outline" size="sm" onClick={() => void journalQuery.refetch()}>
            <RefreshCw className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
            Retry
          </Button>
        </div>
      </Blueprint>
    )
  }

  if (data.state === DataState.NOT_CONFIGURED) {
    return (
      <Blueprint className={cn("p-6", className)} data-testid="journal-not-configured">
        <div className="flex items-start gap-2.5 text-sm text-foreground">
          <Info className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div className="space-y-1">
            <div className="font-semibold">Execution journal recorder is not configured</div>
            <p className="text-note text-muted-foreground">
              {data.unavailableReason ||
                "Enable --execution-journal-dir on the control plane to persist durable causal execution history."}
            </p>
            <p className="text-meta text-muted-foreground">{data.chronologyNotice}</p>
          </div>
        </div>
      </Blueprint>
    )
  }

  const headerRelease = data.releaseName || "all releases"

  return (
    <div className={cn("space-y-4", className)} data-testid="deployment-execution-journal">
      {/* Top identity bar — read-only recorded history, NO action authority */}
      <Blueprint className="p-4">
        <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
          <div className="min-w-0 space-y-1">
            <h2 className="truncate text-lg font-semibold tracking-tight text-foreground">
              Execution journal: {name} / {headerRelease}
            </h2>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-note text-muted-foreground">
              <span>
                Config:{" "}
                <span className="font-mono font-medium text-foreground">
                  {data.configId || "—"}
                </span>
              </span>
              <span>
                Target:{" "}
                <span className="font-medium text-foreground">{data.targetLabel || "—"}</span>
              </span>
              <span>
                Date:{" "}
                <span className="font-medium text-foreground">
                  {formatDateBadge(data.windowStartUnixMs || data.observedAtUnixMs)}
                </span>
              </span>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <span
              className="inline-flex items-center gap-1.5 rounded-[4px] border border-border bg-card px-2.5 py-1.5 text-note font-medium text-foreground"
              data-testid="journal-recorded-history-badge"
            >
              <Info className="h-3.5 w-3.5 text-neutral-500" aria-hidden="true" />
              Recorded history
            </span>
            <Button
              size="sm"
              variant="default"
              disabled={!selectedEvent}
              onClick={handleInspectSelected}
            >
              <Search className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
              Inspect event
            </Button>
            <Button size="sm" variant="outline" onClick={handleExportJournal}>
              <Download className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
              Export journal
            </Button>
            {releaseFilter ? (
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setReleaseFilter("")
                  setCursor("")
                }}
              >
                All releases
              </Button>
            ) : null}
          </div>
        </div>

        {exportNotice ? (
          <div className="mt-2.5 rounded-[4px] border border-status-progressing-line bg-status-progressing-fill px-3 py-1.5 text-note text-status-progressing-text">
            {exportNotice}
          </div>
        ) : null}
      </Blueprint>

      {/* Explicit completeness gaps banner — never guesses missing history */}
      {data.gaps.length > 0 ? (
        <div
          className="rounded-lg border border-status-degraded-line bg-status-degraded-fill px-4 py-3 text-status-degraded-text"
          role="status"
          data-testid="journal-recorder-gaps"
        >
          <div className="flex items-start gap-2.5">
            <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0 text-status-degraded-text" aria-hidden="true" />
            <div className="min-w-0 space-y-1">
              <div className="text-note font-semibold text-status-degraded-text">
                Recorder completeness gaps ({data.gaps.length})
              </div>
              <ul className="list-disc space-y-0.5 pl-4 text-note">
                {data.gaps.map((g) => (
                  <li key={g.gapId}>
                    <span className="font-mono font-semibold">[{g.reason}]</span>{" "}
                    {formatTimeShort(g.startAtUnixMs)}–{formatTimeShort(g.endAtUnixMs)}: {g.detail}
                  </li>
                ))}
              </ul>
              <p className="text-meta text-status-degraded-text">
                Gaps are never backfilled by guessing from current workload health.
              </p>
            </div>
          </div>
        </div>
      ) : null}

      {/* Main two-column ledger + typed fact inspector */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        {/* Left: EVENT LEDGER */}
        <div className="min-w-0 space-y-4 lg:col-span-7">
          <Blueprint>
            <BoardHeader
              title="Event ledger"
              meta={`${data.events.length} event${data.events.length === 1 ? "" : "s"}`}
            />
            {data.events.length === 0 ? (
              <div className="p-4 text-note text-muted-foreground">
                No execution journal events recorded in this retention window yet.
              </div>
            ) : (
              <>
                <div className="hidden overflow-x-auto sm:block">
                  <table className="w-full border-collapse text-left text-note">
                    <thead>
                      <tr className="border-b border-border bg-muted/30 text-meta font-medium text-muted-foreground">
                        <th className="px-4 py-2.5">Time</th>
                        <th className="px-3 py-2.5">Event</th>
                        <th className="px-4 py-2.5">Status</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-border">
                      {data.events.map((ev) => {
                        const isSelected = selectedEvent?.eventId === ev.eventId
                        return (
                          <tr
                            key={ev.eventId}
                            onClick={() => setSelectedEventId(ev.eventId)}
                            className={cn(
                              "cursor-pointer transition-colors hover:bg-muted/40",
                              isSelected && "bg-status-progressing-fill shadow-[inset_3px_0_0_0_var(--route-line)]"
                            )}
                            data-testid={`journal-row-${ev.eventId}`}
                          >
                            <td className="whitespace-nowrap px-4 py-2.5 font-mono text-foreground">
                              {formatTimeShort(ev.occurredAtUnixMs)}
                            </td>
                            <td className="px-3 py-2.5">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <span
                                  className={cn(
                                    "text-foreground",
                                    isSelected ? "font-semibold" : "font-medium"
                                  )}
                                >
                                  {ev.title}
                                </span>
                                {ev.outOfOrder ? (
                                  <span className="rounded border border-status-degraded-line bg-status-degraded-fill px-1.5 py-0.5 text-meta font-medium text-status-degraded-text">
                                    Out of order
                                  </span>
                                ) : null}
                                {ev.delayed ? (
                                  <span className="rounded border border-neutral-300 bg-neutral-100 px-1.5 py-0.5 text-meta font-medium text-neutral-700">
                                    Delayed
                                  </span>
                                ) : null}
                              </div>
                            </td>
                            <td className="whitespace-nowrap px-4 py-2.5">
                              <div className="flex items-center gap-1.5 font-medium text-foreground">
                                <EventStatusIcon status={ev.status} />
                                <span>{statusLabel(ev.status)}</span>
                              </div>
                            </td>
                          </tr>
                        )
                      })}
                    </tbody>
                  </table>
                </div>

                {/* Mobile stacked ledger */}
                <div className="divide-y divide-border sm:hidden">
                  {data.events.map((ev) => {
                    const isSelected = selectedEvent?.eventId === ev.eventId
                    return (
                      <button
                        key={ev.eventId}
                        type="button"
                        onClick={() => setSelectedEventId(ev.eventId)}
                        className={cn(
                          "flex w-full items-start justify-between gap-2 px-3.5 py-3 text-left transition-colors",
                          isSelected
                            ? "bg-status-progressing-fill shadow-[inset_3px_0_0_0_var(--route-line)]"
                            : "bg-card hover:bg-muted/40"
                        )}
                      >
                        <div className="min-w-0 space-y-0.5">
                          <div className="font-mono text-meta text-muted-foreground">
                            {formatTimeShort(ev.occurredAtUnixMs)} · #{Number(ev.ingestionSeq)}
                          </div>
                          <div className="text-note font-semibold text-foreground">{ev.title}</div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1 text-meta font-medium text-foreground">
                          <EventStatusIcon status={ev.status} />
                          <span>{statusLabel(ev.status)}</span>
                        </div>
                      </button>
                    )
                  })}
                </div>
              </>
            )}

            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border bg-muted/20 px-4 py-2.5 text-meta text-muted-foreground">
              <span>
                Retention limit: <span className="font-mono text-foreground">{data.retentionLimit}</span> ·
                Evicted: <span className="font-mono text-foreground">{Number(data.evictedCount)}</span>
              </span>
              {data.nextCursor ? (
                <Button size="sm" variant="outline" onClick={() => setCursor(data.nextCursor)}>
                  Next page
                </Button>
              ) : null}
            </div>
          </Blueprint>

          <p className="px-1 text-meta leading-relaxed text-muted-foreground">
            {data.chronologyNotice}
          </p>
        </div>

        {/* Right: Selected Event Inspector */}
        <div className="min-w-0 space-y-4 lg:col-span-5">
          {selectedEvent ? (
            <Blueprint className="p-4" data-testid="journal-event-inspector">
              <div className="flex items-start gap-2.5 border-b border-border pb-3">
                <div className="mt-0.5 rounded-[4px] border border-border bg-muted/40 p-1.5">
                  <Box className="h-4 w-4 text-neutral-700" aria-hidden="true" />
                </div>
                <div className="min-w-0">
                  <h3 className="text-base font-semibold text-foreground">
                    Event: {selectedEvent.title}
                  </h3>
                  <p className="text-note text-muted-foreground">
                    {categoryTypeLabel(selectedEvent.category)}
                  </p>
                </div>
              </div>

              <dl className="mt-3 space-y-2 text-note">
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Time</dt>
                  <dd className="col-span-2 font-mono text-foreground">
                    {formatTimestampFull(selectedEvent.occurredAtUnixMs)}
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Recorded</dt>
                  <dd className="col-span-2 font-mono text-muted-foreground">
                    {formatTimestampFull(selectedEvent.recordedAtUnixMs)} (#
                    {Number(selectedEvent.ingestionSeq)})
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Operation</dt>
                  <dd className="col-span-2 font-mono font-medium text-foreground">
                    {selectedEvent.operation || "—"}
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Scope</dt>
                  <dd className="col-span-2 font-mono text-foreground">{name}</dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Config</dt>
                  <dd className="col-span-2 font-mono text-foreground">
                    {selectedEvent.configId || data.configId || "—"}
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Target</dt>
                  <dd className="col-span-2 font-mono text-foreground">
                    {selectedEvent.clusterLabel || selectedEvent.targetNamespace
                      ? [selectedEvent.clusterLabel, selectedEvent.targetNamespace]
                          .filter(Boolean)
                          .join(" / ")
                      : data.targetLabel || "—"}
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Status</dt>
                  <dd className="col-span-2 flex items-center gap-1.5 font-medium text-foreground">
                    <EventStatusIcon status={selectedEvent.status} />
                    <span>{statusLabel(selectedEvent.status)}</span>
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Type</dt>
                  <dd className="col-span-2 text-foreground">
                    {categoryTypeLabel(selectedEvent.category)}
                  </dd>
                </div>
                <div className="grid grid-cols-3 gap-2">
                  <dt className="text-muted-foreground">Event ID</dt>
                  <dd className="col-span-2">
                    <CopyField
                      value={selectedEvent.eventId}
                      label="event id"
                      className="max-w-full"
                    />
                  </dd>
                </div>
                {selectedEvent.causalParentId ? (
                  <div className="grid grid-cols-3 gap-2">
                    <dt className="text-muted-foreground">Caused by</dt>
                    <dd className="col-span-2">
                      <button
                        type="button"
                        onClick={() => setSelectedEventId(selectedEvent.causalParentId)}
                        className="font-mono text-status-progressing-text underline decoration-status-progressing-text underline-offset-2 hover:text-status-progressing-text"
                      >
                        {selectedEvent.causalParentId}
                      </button>
                    </dd>
                  </div>
                ) : null}
              </dl>

              {/* Execution Resource Reference with honest retention status */}
              {selectedEvent.resourceRef ? (
                <div className="mt-4 border-t border-border pt-3">
                  <div className="mb-2 flex items-center justify-between gap-2">
                    <span className="text-meta font-semibold text-muted-foreground">
                      Execution resource
                    </span>
                    <StatusPill
                      tone={retentionTone(selectedEvent.resourceRef.retentionState)}
                      label={retentionLabel(selectedEvent.resourceRef.retentionState)}
                    />
                  </div>
                  <div className="font-mono text-note text-foreground">
                    {selectedEvent.resourceRef.kind}/{selectedEvent.resourceRef.name}
                  </div>
                  {selectedEvent.resourceRef.retentionDetail ? (
                    <p className="mt-1 text-meta text-muted-foreground">
                      {selectedEvent.resourceRef.retentionDetail}
                    </p>
                  ) : null}
                </div>
              ) : null}

              {/* Linked #235 Rollout Decision Receipt */}
              {selectedEvent.linkedReceipt ? (
                <div className="mt-3 rounded-[4px] border border-border bg-muted/20 p-2.5 text-note">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-medium text-foreground">Linked rollout receipt</span>
                    <Link
                      href={`/dashboard/rollouts/detail/?namespace=${encodeURIComponent(
                        selectedEvent.linkedReceipt.rolloutNamespace
                      )}&name=${encodeURIComponent(selectedEvent.linkedReceipt.rolloutName)}`}
                      className="inline-flex items-center gap-1 font-mono text-meta text-status-progressing-text hover:underline"
                    >
                      {selectedEvent.linkedReceipt.receiptId}
                      <ExternalLink className="h-3 w-3" aria-hidden="true" />
                    </Link>
                  </div>
                </div>
              ) : null}

              {/* APPLICATION COMPOSITION schematic */}
              {selectedEvent.components.length > 0 ? (
                <div className="mt-4 border-t border-border pt-3">
                  <div className="mb-2 text-meta font-semibold text-muted-foreground">
                    Application composition
                  </div>
                  <ApplicationCompositionSchematic
                    appName={name}
                    components={selectedEvent.components}
                  />
                </div>
              ) : null}

              {/* DETAILS section */}
              <div className="mt-4 border-t border-border pt-3">
                <div className="mb-2 text-meta font-semibold text-muted-foreground">
                  Details
                </div>
                <dl className="space-y-1.5 text-note">
                  <div className="grid grid-cols-3 gap-2">
                    <dt className="text-muted-foreground">Result</dt>
                    <dd className="col-span-2 text-foreground">
                      {selectedEvent.resultSummary || statusLabel(selectedEvent.status)}
                    </dd>
                  </div>
                  {selectedEvent.manifestRef ? (
                    <div className="grid grid-cols-3 gap-2">
                      <dt className="text-muted-foreground">Manifest</dt>
                      <dd className="col-span-2 font-mono text-foreground">
                        {selectedEvent.manifestRef}
                      </dd>
                    </div>
                  ) : null}
                  {selectedEvent.components.length > 0 ? (
                    <div className="grid grid-cols-3 gap-2">
                      <dt className="text-muted-foreground">Components</dt>
                      <dd className="col-span-2 font-mono text-foreground">
                        {selectedEvent.components.length}
                      </dd>
                    </div>
                  ) : null}
                  {selectedEvent.detail ? (
                    <div className="grid grid-cols-3 gap-2">
                      <dt className="text-muted-foreground">Notes</dt>
                      <dd className="col-span-2 break-words text-muted-foreground">
                        {selectedEvent.detail}
                      </dd>
                    </div>
                  ) : null}
                </dl>
              </div>

              {selectedEvent.scopeNote ? (
                <div className="mt-4 flex items-start gap-2 rounded-[4px] border border-border bg-muted/30 px-3 py-2.5 text-meta leading-relaxed text-muted-foreground">
                  <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-neutral-500" aria-hidden="true" />
                  <span>{selectedEvent.scopeNote}</span>
                </div>
              ) : null}
            </Blueprint>
          ) : null}
        </div>
      </div>
    </div>
  )
}
