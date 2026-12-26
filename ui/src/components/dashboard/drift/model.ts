import { Code, ConnectError } from "@connectrpc/connect"

import type { MergedResource } from "@/components/dashboard/resource-list-table"
import {
  AccessRefusal,
  DriftReason,
  type DriftedField,
  type IgnoredFieldRule,
  type ResourceDriftDetail,
} from "@/gen/paprika/v1/api_pb"
import { STATUS_TONES, toneRank, type StatusTone } from "@/lib/status-tone"

export type DriftFilter = "all" | "drifted" | "missing" | "degraded" | "pruned"

/**
 * One object of an application. Everything here is reported by the control
 * plane: the kind, name and sync state come from the application's resource
 * status, and `fieldCount` is absent, not zero, whenever per-resource drift
 * detail is not readable, so an unconfigured collector can never be mistaken
 * for a clean object.
 */
export interface DriftQueueItem {
  key: string
  kind: string
  name: string
  namespace: string
  syncStatus: string
  health: string
  tone: StatusTone
  toneLabel: string
  /** The line under the name. A real health message, real field paths, or the sync state. */
  reason: string
  /** Present only when the DRIFT_DETAIL data class is readable. */
  fieldCount?: number
  fieldsTruncated?: boolean
}

export const DRIFT_FILTERS: { id: DriftFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "drifted", label: "Differ" },
  { id: "missing", label: "Missing" },
  { id: "degraded", label: "Degraded" },
  { id: "pruned", label: "Pruned" },
]

/** The queue never renders one node per fleet application; it is one application's objects, capped. */
export const DRIFT_QUEUE_LIMIT = 200

const SYNC_WORDS: Record<string, string> = {
  OutOfSync: "Differs from Git",
  Synced: "Matches Git",
}

const DEGRADED_HEALTH = new Set(["Degraded", "Failed"])

export function resourceTone(syncStatus: string, health: string): StatusTone {
  if (syncStatus === "Missing") return "missing"
  if (health === "Failed") return "failed"
  if (health === "Degraded") return "degraded"
  if (syncStatus === "Pruned") return "pending"
  if (syncStatus === "OutOfSync") return "degraded"
  if (syncStatus === "Synced" && health === "Healthy") return "healthy"
  if (health === "Progressing") return "progressing"
  return "unknown"
}

function stateNotReported(item: DriftQueueItem): boolean {
  return item.syncStatus === "" || item.syncStatus === "Unknown"
}

/** An object with no sync state is not known to differ, so it is not counted. */
export function differsFromGit(item: DriftQueueItem): boolean {
  return !stateNotReported(item) && item.syncStatus !== "Synced"
}

export function matchesDriftFilter(item: DriftQueueItem, filter: DriftFilter): boolean {
  if (filter === "all") return true
  if (filter === "missing") return item.syncStatus === "Missing"
  if (filter === "pruned") return item.syncStatus === "Pruned"
  if (filter === "degraded") return DEGRADED_HEALTH.has(item.health)
  return differsFromGit(item)
}

export function driftFilterCounts(
  items: readonly DriftQueueItem[],
): Record<DriftFilter, number> {
  return DRIFT_FILTERS.reduce(
    (counts, filter) => {
      counts[filter.id] = items.filter((item) => matchesDriftFilter(item, filter.id)).length
      return counts
    },
    {} as Record<DriftFilter, number>,
  )
}

/** Worst first: the object most likely to be an incident is what the eye lands on. */
export function sortDriftQueue(items: readonly DriftQueueItem[]): DriftQueueItem[] {
  return [...items].sort(
    (a, b) =>
      toneRank(a.tone) - toneRank(b.tone) ||
      a.kind.localeCompare(b.kind) ||
      a.name.localeCompare(b.name),
  )
}

export function driftQueueItemFromResource(resource: MergedResource): DriftQueueItem {
  const tone = resourceTone(resource.syncStatus, resource.health)
  return {
    key: `${resource.kind}/${resource.namespace}/${resource.name}`,
    kind: resource.kind,
    name: resource.name,
    namespace: resource.namespace,
    syncStatus: resource.syncStatus,
    health: resource.health,
    tone,
    toneLabel: STATUS_TONES[tone].label,
    reason:
      resource.healthMessage ||
      (SYNC_WORDS[resource.syncStatus] ?? resource.syncStatus) ||
      "No sync state reported",
  }
}

/**
 * The accessible name of a queue row. Built from the same facts the row shows,
 * so a screen reader hears the object, its state, its changed-field count when
 * one exists, and the reason, in that order rather than in layout order.
 */
export function defaultDriftItemLabel(item: DriftQueueItem): string {
  const parts = [`${item.kind} ${item.name}`, item.toneLabel]
  if (item.fieldCount !== undefined) {
    parts.push(
      `${item.fieldCount}${item.fieldsTruncated ? " or more" : ""} changed ${
        item.fieldCount === 1 ? "field" : "fields"
      }`,
    )
  }
  if (item.reason && item.reason !== item.toneLabel) parts.push(item.reason)
  return parts.join(", ")
}

/** Whether a rule that keeps a change covers this object. */
export function ruleMatchesResource(
  rule: IgnoredFieldRule,
  target: { group?: string; kind: string; name: string; namespace: string },
): boolean {
  if (rule.group && target.group && rule.group !== target.group) return false
  if (rule.kind && rule.kind !== target.kind) return false
  if (rule.name && rule.name !== target.name) return false
  if (rule.namespace && rule.namespace !== target.namespace) return false
  return true
}

/** The sentence under the title, once an application is picked. */
export function driftSay(
  application: string,
  items: readonly DriftQueueItem[],
): string {
  if (items.length === 0) {
    return `${application} has not reported the state of its objects yet.`
  }
  const differ = items.filter(differsFromGit).length
  const unknown = items.filter(stateNotReported).length
  const rest = unknown ? ` ${unknown} did not report a state.` : ""
  if (differ === 0) {
    return unknown
      ? `${application}. No object is known to differ from Git.${rest}`
      : `${application}. ${
          items.length === 1 ? "Its one object matches" : `All ${items.length} objects match`
        } Git.`
  }
  return `${application}. ${differ} of ${items.length} ${
    items.length === 1 ? "object" : "objects"
  } ${differ === 1 ? "differs" : "differ"} from Git.${rest}`
}

/** The queue's one-line reason, built only from paths the server reported. */
export function driftReasonText(detail: ResourceDriftDetail): string {
  const paths = detail.fields
    .map((field: DriftedField) => field.path)
    .filter((path) => path !== "")
  if (paths.length === 0) return driftReasonSentence(detail.reason)
  const head = paths.slice(0, 3).join(", ")
  const rest = detail.changedFieldCount - Math.min(paths.length, 3)
  return rest > 0 ? `${head} +${rest} more` : head
}

export function driftReasonSentence(reason: DriftReason): string {
  switch (reason) {
    case DriftReason.FIELD_CHANGED:
      return "A field was changed."
    case DriftReason.RESOURCE_MISSING:
      return "Git has it, and the cluster does not."
    case DriftReason.RESOURCE_UNMANAGED:
      return "The cluster has it, and it is not managed here."
    case DriftReason.PRUNE_PENDING:
      return "It is waiting to be pruned."
    case DriftReason.IGNORED:
      return "Someone chose to keep this change."
    default:
      return "The reason was not reported."
  }
}

export function refusal(action: string, error: unknown): { tone: "refused"; message: string } {
  const connect = ConnectError.from(error)
  if (connect.code === Code.Unimplemented) {
    return {
      tone: "refused",
      message: `${action} is not implemented on this control plane; no change was made.`,
    }
  }
  if (connect.code === Code.PermissionDenied) {
    const why = connect.findDetails(AccessRefusal).length > 0 ? connect.rawMessage : "You are not permitted to do this."
    return { tone: "refused", message: `${action} was refused. ${why}` }
  }
  return { tone: "refused", message: `${action} failed; no change was made.` }
}

export function countLabel(value: number, word: string): string {
  return `${value} ${word}${value === 1 ? "" : "s"}`
}

export function formatAgo(unixMs: number): string {
  const seconds = Math.max(0, Math.round((Date.now() - unixMs) / 1000))
  if (seconds < 60) return `${seconds}s ago`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m ago`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours}h ago`
  return `${Math.floor(hours / 24)}d ago`
}
