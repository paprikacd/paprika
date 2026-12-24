import { counted } from "@/components/dashboard/application-parts"
import {
  ExecutionJournalEventCategory as Category,
  ExecutionJournalEventStatus as Status,
  ExecutionResourceRetentionState,
  type ExecutionJournalEvent,
  type ExecutionJournalGap,
  type GetDeploymentExecutionJournalResponse,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"

const time = (unixMs: bigint | undefined, options: Intl.DateTimeFormatOptions) =>
  unixMs ? new Date(Number(unixMs)).toLocaleString([], { hour12: false, ...options }) : ""

/** To the second: events of one deploy are close together. */
export const clock = (unixMs?: bigint) => time(unixMs, { hour: "2-digit", minute: "2-digit", second: "2-digit" }) || "No time"

export const clockShort = (unixMs?: bigint) => time(unixMs, { hour: "2-digit", minute: "2-digit" }) || "No time"

export const moment = (unixMs?: bigint) =>
  time(unixMs, {
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    timeZoneName: "short",
  }) || "not reported"

export const day = (unixMs?: bigint) => time(unixMs, { day: "numeric", month: "short", year: "numeric" })

export function statusLabel(status: Status): string {
  switch (status) {
    case Status.STARTED:
      return "Started"
    case Status.PASSED:
      return "Passed"
    case Status.ELIGIBLE:
      return "Allowed"
    case Status.FAILED:
      return "Failed"
    case Status.PENDING:
      return "Waiting"
    case Status.ABORTED:
      return "Stopped"
    default:
      return "Unknown"
  }
}

export function categoryLabel(category: Category): string {
  switch (category) {
    case Category.SOURCE:
      return "Source"
    case Category.CANDIDATE:
      return "Release"
    case Category.VERIFICATION:
      return "Check"
    case Category.APPROVAL:
      return "Approval"
    case Category.WINDOW:
      return "Deploy hours"
    case Category.APPLY:
      return "Change"
    case Category.HEALTH:
      return "Health"
    case Category.ROLLBACK_PREVIEW:
      return "Rollback preview"
    case Category.ROLLBACK:
      return "Rollback"
    case Category.ROLLOUT_GATE:
      return "Traffic"
    case Category.PIPELINE_RUN:
      return "Pipeline"
    default:
      return "Event"
  }
}

export type JournalFilter = "all" | "checks" | "traffic" | "changes"

/** Which filter an event answers to. An event Paprika cannot name is only under Everything. */
export function filterOf(category: Category): JournalFilter {
  switch (category) {
    case Category.VERIFICATION:
    case Category.APPROVAL:
    case Category.WINDOW:
    case Category.HEALTH:
      return "checks"
    case Category.ROLLOUT_GATE:
      return "traffic"
    case Category.UNSPECIFIED:
      return "all"
    default:
      return "changes"
  }
}

export function retentionWords(state: ExecutionResourceRetentionState): { tone: StatusTone; label: string } {
  switch (state) {
    case ExecutionResourceRetentionState.RETAINED:
      return { tone: "healthy", label: "Still there" }
    case ExecutionResourceRetentionState.EXPIRED:
      return { tone: "degraded", label: "No longer kept" }
    case ExecutionResourceRetentionState.MISSING_EVIDENCE:
      return { tone: "unknown", label: "Not verified" }
    default:
      return { tone: "unknown", label: "Not known" }
  }
}

const GAP_REASONS: Record<string, string> = {
  recorder_restart: "The recorder restarted",
}

export const gapReason = (gap: ExecutionJournalGap) => GAP_REASONS[gap.reason] ?? (gap.reason.replace(/_/g, " ") || "Nothing was written down")

/** How long nothing was written down. */
export function gapLength(gap: ExecutionJournalGap): string {
  const seconds = Math.round(Number(gap.endAtUnixMs - gap.startAtUnixMs) / 1000)
  if (seconds <= 0) return "A moment is missing"
  if (seconds < 60) return `${counted(seconds, "second")} ${seconds === 1 ? "is" : "are"} missing`
  const minutes = Math.round(seconds / 60)
  if (minutes < 90) return `${counted(minutes, "minute")} ${minutes === 1 ? "is" : "are"} missing`
  return `${counted(Math.round(minutes / 60), "hour")} are missing`
}

export type JournalEntry = { kind: "event"; event: ExecutionJournalEvent } | { kind: "gap"; gap: ExecutionJournalGap }

/** Events and holes in one list, newest first, each hole where it falls. */
export function journalEntries(
  events: readonly ExecutionJournalEvent[],
  gaps: readonly ExecutionJournalGap[],
): JournalEntry[] {
  const at = (entry: JournalEntry) => (entry.kind === "event" ? entry.event.occurredAtUnixMs : entry.gap.startAtUnixMs)
  const entries: JournalEntry[] = [
    ...events.map((event): JournalEntry => ({ kind: "event", event })),
    ...gaps.map((gap): JournalEntry => ({ kind: "gap", gap })),
  ]
  return entries
    .map((entry, index) => ({ entry, index }))
    .sort((a, b) => Number(at(b.entry) - at(a.entry)) || b.index - a.index)
    .map(({ entry }) => entry)
}

/** What led to an event, oldest first, as far as the record links it. */
export function causesOf(event: ExecutionJournalEvent, events: readonly ExecutionJournalEvent[]): ExecutionJournalEvent[] {
  const byId = new Map(events.map((item) => [item.eventId, item]))
  const seen = new Set([event.eventId])
  const chain: ExecutionJournalEvent[] = []
  let parent = byId.get(event.causalParentId)
  while (parent && !seen.has(parent.eventId)) {
    seen.add(parent.eventId)
    chain.unshift(parent)
    parent = byId.get(parent.causalParentId)
  }
  return chain
}

/** How much is written down, and what in it wants a look. */
export function journalSay(data: GetDeploymentExecutionJournalResponse): string {
  const { events, gaps } = data
  const whose = data.releaseName ? `${data.releaseName} in` : "All releases,"
  if (events.length === 0) return data.releaseName ? `Nothing is written down for ${data.releaseName} yet.` : "Nothing is written down yet."
  const count = (test: (event: ExecutionJournalEvent) => boolean) => events.filter(test).length
  const notes: string[] = []
  const add = (n: number, one: string, many: string) => {
    if (n) notes.push(n === 1 ? `one ${one}` : `${n} ${many}`)
  }
  add(count((event) => event.status === Status.FAILED), "failed", "failed")
  add(count((event) => event.status === Status.PENDING), "waits", "wait")
  add(count((event) => event.outOfOrder), "is out of order", "are out of order")
  add(gaps.length, "stretch is missing", "stretches are missing")
  const rest = notes.join(", ")
  return `${whose} ${data.nextCursor ? "more than " : ""}${counted(events.length, "event")}.${rest ? ` ${rest.charAt(0).toUpperCase()}${rest.slice(1)}.` : ""}`
}

export function serializeJournalExport(data: GetDeploymentExecutionJournalResponse): string {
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
              retentionState: retentionWords(ev.resourceRef.retentionState).label,
            }
          : null,
      })),
      chronologyNotice: data.chronologyNotice,
    },
    null,
    2
  )
}
