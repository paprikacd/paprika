import type { RecordedEvent } from "./annotation-events"

export type WorkspaceEventCategory =
  | "deployment"
  | "incident"
  | "alert"
  | "release"
  | "maintenance"
  | "annotation"

export type WorkspaceEventSeverity = "info" | "warning" | "critical"

export type WorkspaceEventSource = "manual" | "alert" | "deploy" | "system" | "webhook"

export interface EventApplicationRef {
  namespace: string
  name: string
}

export interface StoredEvent {
  id: string
  title: string
  description?: string
  category: WorkspaceEventCategory
  severity: WorkspaceEventSeverity
  /** ISO-8601 UTC timestamp for the event instant or range start. */
  timestamp: string
  /** Optional ISO-8601 UTC timestamp for range events. */
  endTimestamp?: string
  tags: string[]
  /** When set, scopes the event to one primary dashboard; omitted or empty means workspace-wide. */
  dashboardId?: string
  /** Optional list of explicitly mapped dashboard IDs this event renders on and links to. */
  dashboardIds?: string[]
  /** Optional explicitly linked alert rule IDs pinned to this event (in addition to auto-correlation). */
  linkedAlertIds?: string[]
  /** Canonical Paprika Application (`namespace/name`) this event belongs to. */
  application?: EventApplicationRef
  service?: string
  author?: string
  source: WorkspaceEventSource
  createdAt: string
}

export interface StoredEventDraft {
  id?: string
  title: string
  description?: string
  category: WorkspaceEventCategory
  severity: WorkspaceEventSeverity
  timestamp: string
  endTimestamp?: string
  tags?: string[]
  dashboardId?: string
  dashboardIds?: string[]
  linkedAlertIds?: string[]
  application?: EventApplicationRef
  service?: string
  author?: string
  source?: WorkspaceEventSource
}

export interface EventFilterCriteria {
  dashboardId?: string
  /** Filter strictly to events belonging to a specific Paprika Application. */
  application?: EventApplicationRef
  /** Applications covered by the active dashboard; events scoped to these apps auto-surface on the dashboard. */
  coveredApplications?: readonly EventApplicationRef[]
  categories?: readonly WorkspaceEventCategory[]
  severities?: readonly WorkspaceEventSeverity[]
  search?: string
  includeGlobal?: boolean
}

export const EVENT_CATEGORY_META: Record<
  WorkspaceEventCategory,
  { label: string; shortLabel: string; defaultSeverity: WorkspaceEventSeverity }
> = {
  deployment: { label: "Deployment", shortLabel: "Deploy", defaultSeverity: "info" },
  release: { label: "Release / Canary", shortLabel: "Release", defaultSeverity: "info" },
  incident: { label: "Incident", shortLabel: "Incident", defaultSeverity: "critical" },
  alert: { label: "Alert Firing", shortLabel: "Alert", defaultSeverity: "warning" },
  maintenance: { label: "Maintenance", shortLabel: "Maint", defaultSeverity: "info" },
  annotation: { label: "Annotation", shortLabel: "Note", defaultSeverity: "info" },
}

export function validateStoredEventDraft(draft: StoredEventDraft): string | undefined {
  const title = draft.title.trim()
  if (!title) return "Enter a title for this event."
  if (title.length > 100) return "Event title must be 100 characters or fewer."
  const startMs = Date.parse(draft.timestamp)
  if (!Number.isFinite(startMs) || startMs <= 0) {
    return "Enter a valid start date and time."
  }
  if (draft.endTimestamp && draft.endTimestamp.trim()) {
    const endMs = Date.parse(draft.endTimestamp)
    if (!Number.isFinite(endMs) || endMs <= 0) {
      return "Enter a valid end date and time."
    }
    if (endMs < startMs) {
      return "End time must be after the start time."
    }
  }
  if (draft.description && draft.description.length > 500) {
    return "Event description must be 500 characters or fewer."
  }
  return undefined
}

export function normalizeStoredEvent(draft: StoredEventDraft, nowMs = Date.now()): StoredEvent {
  const startIso = new Date(Date.parse(draft.timestamp)).toISOString()
  const endIso =
    draft.endTimestamp && draft.endTimestamp.trim() && Date.parse(draft.endTimestamp) > Date.parse(draft.timestamp)
      ? new Date(Date.parse(draft.endTimestamp)).toISOString()
      : undefined
  const tags = Array.from(
    new Set(
      (draft.tags ?? [])
        .map((t) => t.trim().toLowerCase())
        .filter((t) => t.length > 0)
        .slice(0, 12),
    ),
  )
  const normalizedApp =
    draft.application?.namespace?.trim() && draft.application?.name?.trim()
      ? {
          namespace: draft.application.namespace.trim(),
          name: draft.application.name.trim(),
        }
      : undefined
  const mergedDashboardIds = Array.from(
    new Set(
      [
        ...(draft.dashboardIds ?? []),
        ...(draft.dashboardId ? [draft.dashboardId] : []),
      ]
        .map((id) => id.trim())
        .filter(Boolean),
    ),
  )
  const primaryDashboardId = draft.dashboardId?.trim() || mergedDashboardIds[0]
  const normalizedLinkedAlertIds = Array.from(
    new Set((draft.linkedAlertIds ?? []).map((id) => id.trim()).filter(Boolean)),
  )
  return {
    id: draft.id?.trim() || `evt-${nowMs}-${Math.random().toString(36).slice(2, 8)}`,
    title: draft.title.trim(),
    ...(draft.description?.trim() ? { description: draft.description.trim() } : {}),
    category: draft.category,
    severity: draft.severity,
    timestamp: startIso,
    ...(endIso ? { endTimestamp: endIso } : {}),
    tags,
    ...(primaryDashboardId ? { dashboardId: primaryDashboardId } : {}),
    ...(mergedDashboardIds.length > 0 ? { dashboardIds: mergedDashboardIds } : {}),
    ...(normalizedLinkedAlertIds.length > 0 ? { linkedAlertIds: normalizedLinkedAlertIds } : {}),
    ...(normalizedApp ? { application: normalizedApp } : {}),
    ...(draft.service?.trim() ? { service: draft.service.trim() } : normalizedApp ? { service: normalizedApp.name } : {}),
    author: draft.author?.trim() || "operator@paprika.local",
    source: draft.source ?? "manual",
    createdAt: new Date(nowMs).toISOString(),
  }
}

export function sortStoredEvents(events: readonly StoredEvent[]): StoredEvent[] {
  return [...events].sort((a, b) => Date.parse(b.timestamp) - Date.parse(a.timestamp))
}

export function getEventMappedDashboardIds(
  event: Pick<StoredEvent, "dashboardId" | "dashboardIds">,
): string[] {
  const out: string[] = []
  const seen = new Set<string>()
  const add = (id?: string) => {
    const trimmed = id?.trim()
    if (!trimmed || seen.has(trimmed)) return
    seen.add(trimmed)
    out.push(trimmed)
  }
  add(event.dashboardId)
  for (const id of event.dashboardIds ?? []) add(id)
  return out
}

function matchesAppRef(event: StoredEvent, app: EventApplicationRef): boolean {
  if (event.application) {
    return (
      event.application.namespace.toLowerCase() === app.namespace.toLowerCase() &&
      event.application.name.toLowerCase() === app.name.toLowerCase()
    )
  }
  return Boolean(event.service && event.service.toLowerCase() === app.name.toLowerCase())
}

export function filterStoredEvents(
  events: readonly StoredEvent[],
  criteria: EventFilterCriteria = {},
): StoredEvent[] {
  const {
    dashboardId,
    application,
    coveredApplications,
    categories,
    severities,
    search,
    includeGlobal = true,
  } = criteria
  const query = search?.trim().toLowerCase() ?? ""
  const categorySet = categories && categories.length > 0 ? new Set(categories) : null
  const severitySet = severities && severities.length > 0 ? new Set(severities) : null

  return sortStoredEvents(
    events.filter((event) => {
      if (application && !matchesAppRef(event, application)) {
        return false
      }
      if (dashboardId) {
        const mappedIds = getEventMappedDashboardIds(event)
        const isGlobal = mappedIds.length === 0 && !event.application
        const matchesDash = mappedIds.includes(dashboardId)
        const matchesCoveredApp =
          Boolean(coveredApplications && coveredApplications.length > 0) &&
          coveredApplications!.some((app) => matchesAppRef(event, app))
        if (!matchesDash && !matchesCoveredApp && !(includeGlobal && isGlobal)) {
          return false
        }
      }
      if (categorySet && !categorySet.has(event.category)) return false
      if (severitySet && !severitySet.has(event.severity)) return false
      if (query) {
        const hay = [
          event.title,
          event.description ?? "",
          event.category,
          event.service ?? "",
          event.application ? `${event.application.namespace}/${event.application.name}` : "",
          ...event.tags,
        ]
          .join(" ")
          .toLowerCase()
        if (!hay.includes(query)) return false
      }
      return true
    }),
  )
}

/**
 * Converts stored workspace events into RecordedEvents understood by all chart renderers.
 * Enriches the record with optional category, description, tags, and id fields cleanly.
 */
export function toRecordedEvents(events: readonly StoredEvent[]): RecordedEvent[] {
  return events.map((event) => {
    const alertRuleId = event.id.startsWith("evt-alert-rule-")
      ? event.id.slice("evt-alert-rule-".length)
      : undefined
    return {
      id: event.id,
      timestamp: event.timestamp,
      ...(event.endTimestamp ? { endTimestamp: event.endTimestamp } : {}),
      label: event.title,
      severity: event.severity,
      category: event.category,
      ...(event.description ? { description: event.description } : {}),
      ...(event.service ? { service: event.service } : {}),
      ...(event.dashboardId ? { dashboardId: event.dashboardId } : {}),
      ...(event.application ? { application: event.application } : {}),
      ...(alertRuleId ? { alertRuleId } : {}),
      ...(event.tags.length ? { tags: event.tags } : {}),
      source: event.source,
    }
  })
}

/**
 * Merges two sets of RecordedEvents without duplicating identical timestamp+label records.
 */
export function mergeRecordedEvents(
  primary: readonly RecordedEvent[],
  secondary: readonly RecordedEvent[],
): RecordedEvent[] {
  if (primary.length === 0) return [...secondary]
  if (secondary.length === 0) return [...primary]
  const seen = new Set<string>()
  const merged: RecordedEvent[] = []
  for (const list of [primary, secondary]) {
    for (const item of list) {
      const key = `${item.timestamp}|${item.endTimestamp ?? ""}|${item.label}`
      if (seen.has(key)) continue
      seen.add(key)
      merged.push(item)
    }
  }
  return merged.sort((a, b) => Date.parse(a.timestamp) - Date.parse(b.timestamp))
}
