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

/**
 * Generates realistic recent operational events anchored relative to `nowMs` so charts
 * immediately show rich deployment markers, canary rollouts, and incident windows.
 */
export function createDefaultWorkspaceEvents(nowMs = Date.now()): StoredEvent[] {
  const min = 60_000
  const iso = (offsetMinutes: number) => new Date(nowMs - offsetMinutes * min).toISOString()
  return [
    {
      id: "evt-release-hpa-tuning",
      title: "HPA floor raised to 12 pods",
      description: "Configuration update stabilizing tail latency ahead of peak checkout traffic.",
      category: "release",
      severity: "info",
      timestamp: iso(8),
      tags: ["config", "autoscaling", "api-gateway"],
      application: { namespace: "paprika-prod", name: "api-gateway" },
      dashboardId: "example-paprika-storefront-edge",
      service: "api-gateway",
      author: "ben@paprika.dev",
      source: "manual",
      createdAt: iso(8),
    },
    {
      id: "evt-incident-auth-jwks",
      title: "Auth JWKS rotation handshake errors",
      description: "New signing key published before edge caches refreshed; 5xx spikes on token verification.",
      category: "incident",
      severity: "critical",
      timestamp: iso(15),
      endTimestamp: iso(4),
      tags: ["incident", "auth", "tls", "jwks"],
      application: { namespace: "security-core", name: "auth-service" },
      dashboardId: "service-overview",
      service: "auth-service",
      author: "oncall-security",
      source: "webhook",
      createdAt: iso(15),
    },
    {
      id: "evt-alert-p95-burn",
      title: "Alert: Checkout P95 > 75ms",
      description: "Automated SLO burn rule fired during traffic surge; auto-scaled +4 replicas.",
      category: "alert",
      severity: "warning",
      timestamp: iso(17),
      tags: ["alert", "slo", "latency"],
      application: { namespace: "paprika-prod", name: "checkout" },
      dashboardId: "service-overview",
      service: "checkout",
      author: "paprika-alerts",
      source: "alert",
      createdAt: iso(17),
    },
    {
      id: "evt-orders-dlq-rebalance",
      title: "Orders consumer group rebalance",
      description: "Partition leadership moved after worker-3 OOMKill; DLQ depth climbed past 120 messages.",
      category: "incident",
      severity: "warning",
      timestamp: iso(22),
      tags: ["kafka", "orders", "dlq", "oom"],
      application: { namespace: "paprika-prod", name: "orders-worker" },
      dashboardId: "example-paprika-storefront-service",
      service: "orders-worker",
      author: "paprika-controller",
      source: "system",
      createdAt: iso(22),
    },
    {
      id: "evt-clickhouse-merge-spike",
      title: "ClickHouse background merge saturation",
      description: "High ingestion burst from telemetry backfill increased active mutation parts to 412.",
      category: "alert",
      severity: "warning",
      timestamp: iso(26),
      tags: ["clickhouse", "merges", "storage"],
      application: { namespace: "data-infra", name: "clickhouse-analytics" },
      dashboardId: "example-paprika-postgres-analytics",
      service: "clickhouse-analytics",
      author: "paprika-alerts",
      source: "alert",
      createdAt: iso(26),
    },
    {
      id: "evt-incident-payments-pool",
      title: "Payments pool saturation",
      description: "Elevated p95 latency and transient connection pool queueing on payments-db primary.",
      category: "incident",
      severity: "critical",
      timestamp: iso(31),
      endTimestamp: iso(23),
      tags: ["incident", "payments", "postgres"],
      application: { namespace: "paprika-prod", name: "payments" },
      dashboardId: "service-overview",
      dashboardIds: ["service-overview", "example-paprika-storefront-reliability"],
      service: "payments",
      author: "oncall-sre",
      source: "manual",
      createdAt: iso(30),
    },
    {
      id: "evt-kafka-partition-expand",
      title: "Kafka orders.v2 expanded to 48 partitions",
      description: "Progressive partition expansion running across broker-0..5 with throttled replication.",
      category: "release",
      severity: "info",
      timestamp: iso(37),
      tags: ["kafka", "partitions", "scaling"],
      application: { namespace: "data-infra", name: "kafka-ingest" },
      dashboardId: "example-paprika-platform-command",
      service: "kafka-ingest",
      author: "team-data-infra",
      source: "deploy",
      createdAt: iso(37),
    },
    {
      id: "evt-vllm-kv-rebalance",
      title: "vLLM KV-cache shard rollout (v0.8.4)",
      description: "Progressive rollout updating prefix-cache block size on gpu-pool-a.",
      category: "deployment",
      severity: "info",
      timestamp: iso(42),
      tags: ["vllm", "gpu", "rollout"],
      application: { namespace: "ml-platform", name: "vllm-inference" },
      dashboardId: "example-paprika-studies-inference",
      service: "vllm-inference",
      author: "paprika-controller",
      source: "deploy",
      createdAt: iso(42),
    },
    {
      id: "evt-deploy-checkout-v218",
      title: "Deploy checkout v2.18.4",
      description: "Rolling canary promotion to 25% of us-east checkout traffic via Paprika GitOps.",
      category: "deployment",
      severity: "info",
      timestamp: iso(44),
      tags: ["deploy", "checkout", "canary"],
      application: { namespace: "paprika-prod", name: "checkout" },
      dashboardId: "service-overview",
      service: "checkout",
      author: "paprika-controller",
      source: "deploy",
      createdAt: iso(44),
    },
    {
      id: "evt-deploy-embedding-bge",
      title: "Deploy embedding-router BGE-M3 quantized weights",
      description: "FP8 tensor-parallel rollout cut median embedding latency by 28%.",
      category: "deployment",
      severity: "info",
      timestamp: iso(64),
      tags: ["embeddings", "fp8", "ml-platform"],
      application: { namespace: "ml-platform", name: "embedding-router" },
      dashboardId: "example-paprika-studies-inference",
      service: "embedding-router",
      author: "paprika-controller",
      source: "deploy",
      createdAt: iso(64),
    },
    {
      id: "evt-waf-rule-push",
      title: "Edge WAF bot-mitigation ruleset v44",
      description: "Pushed updated rate-limit policies to global CDN origin shield POPs.",
      category: "release",
      severity: "info",
      timestamp: iso(82),
      tags: ["waf", "edge", "security"],
      application: { namespace: "edge-routing", name: "cdn-origin-shield" },
      dashboardId: "example-paprika-storefront-edge",
      service: "cdn-origin-shield",
      author: "team-edge",
      source: "webhook",
      createdAt: iso(82),
    },
    {
      id: "evt-inventory-snapshot",
      title: "Inventory ERP delta sync completed",
      description: "Reconciled 1.42M SKUs across 18 warehouses with zero drift.",
      category: "annotation",
      severity: "info",
      timestamp: iso(98),
      tags: ["inventory", "erp", "sync"],
      application: { namespace: "paprika-prod", name: "inventory-sync" },
      dashboardId: "example-paprika-storefront-service",
      service: "inventory-sync",
      author: "erp-sync-bot",
      source: "webhook",
      createdAt: iso(98),
    },
    {
      id: "evt-feature-store-backfill",
      title: "Feature store online Redis hydration",
      description: "Refreshed 48M user-embedding vectors with sub-2ms p99 read impact.",
      category: "maintenance",
      severity: "info",
      timestamp: iso(118),
      endTimestamp: iso(106),
      tags: ["redis", "features", "hydration"],
      application: { namespace: "ml-platform", name: "feature-store" },
      dashboardId: "example-paprika-studies-grid",
      service: "feature-store",
      author: "team-ml-platform",
      source: "system",
      createdAt: iso(118),
    },
    {
      id: "evt-maint-pg-vacuum",
      title: "Postgres autovacuum window",
      description: "Scheduled aggressive vacuum pass on analytics.saas_cohorts partition.",
      category: "maintenance",
      severity: "info",
      timestamp: iso(145),
      endTimestamp: iso(125),
      tags: ["maintenance", "postgresql"],
      application: { namespace: "data-infra", name: "postgres-primary" },
      dashboardId: "example-paprika-postgres-analytics",
      service: "postgres-primary",
      author: "dba-automation",
      source: "system",
      createdAt: iso(145),
    },
  ]
}
