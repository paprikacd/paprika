import type { QueryResult } from "./schema"
import type { StoredEvent } from "./workspace-events"

export type AlertOperator = ">" | ">=" | "<" | "<="
export type AlertSeverity = "info" | "warning" | "critical"
export type AlertState = "normal" | "pending" | "firing" | "silenced"
export type AlertChannel = "slack" | "pagerduty" | "webhook" | "email"

export const ALERT_ICON_NAMES = [
  "flame",
  "shield-alert",
  "database",
  "cpu",
  "activity",
  "server",
  "zap",
  "globe",
  "lock",
  "layers",
  "bell",
  "gauge",
] as const

export type AlertIconName = (typeof ALERT_ICON_NAMES)[number]

export interface AlertVisualConfig {
  /** Emoji glyph rendered as the alert badge (e.g. "🔥", "🔐", "💳"). */
  emoji?: string
  /** Curated icon key rendered via Lucide. */
  icon?: AlertIconName
  /** Optional custom image URL or inline SVG data URI for brand/service alert avatars. */
  imageUrl?: string
}

export interface AlertGroupingConfig {
  /** Label keys used to group and roll up repeated alert instances. */
  groupBy: string[]
  /** Wait window before emitting the initial grouped notification. */
  groupWaitSeconds?: number
  /** Repeat notification cadence when an alert remains firing. */
  repeatIntervalMinutes?: number
  /** Collapse duplicate firing instances matching `groupBy` into a single rollup. */
  deduplicate?: boolean
}

export interface AlertOccurrence {
  id: string
  /** Specific pod, shard, region, or series instance that triggered. */
  instance: string
  labels: Record<string, string>
  state: AlertState
  value: number
  /** Number of times this instance fired within the active rollup window. */
  count: number
  /** Duplicate notifications suppressed by grouping/deduplication policy. */
  suppressedCount?: number
  firstSeenAt: string
  lastSeenAt: string
}

export interface AlertHistoryEntry {
  id: string
  timestamp: string
  fromState: AlertState
  toState: AlertState
  value?: number
  durationMinutes?: number
  summary: string
  actor?: string
}

export interface AlertRule {
  id: string
  name: string
  description?: string
  providerId: string
  query: string
  kind: "metrics" | "records"
  operator: AlertOperator
  threshold: number
  unit?: string
  /** Minutes condition must hold before transitioning pending -> firing. */
  forMinutes: number
  severity: AlertSeverity
  channels: AlertChannel[]
  /** When true, firing alerts automatically render as event markers on dashboard charts. */
  emitChartEvents: boolean
  enabled: boolean
  state: AlertState
  /** Canonical Paprika Application (`namespace/name`) this alert monitors. */
  application?: { namespace: string; name: string }
  /** Optional primary Insights dashboard linked for triage. */
  dashboardId?: string
  /** Optional specific panel/widget ID on the linked dashboard. */
  dashboardPanelId?: string
  service?: string
  owner?: string
  /** Searchable, configurable tags for filtering, routing, and grouping. */
  tags?: string[]
  /** Configurable visual badge (emoji, Lucide icon, or image URL). */
  visual?: AlertVisualConfig
  /** External or wiki runbook link for incident response. */
  runbookUrl?: string
  /** Actionable remediation checklist steps displayed in the alert detail view. */
  runbookSteps?: string[]
  /** Grouping, rollup, and deduplication policy for repeated alert instances. */
  grouping?: AlertGroupingConfig
  /** Rolled-up firing/repeated instances observed for this rule. */
  occurrences?: AlertOccurrence[]
  /** Chronological alert state-transition history. */
  history?: AlertHistoryEntry[]
  labels: Record<string, string>
  /** ISO-8601 timestamp until which notifications are silenced. */
  silencedUntil?: string
  lastValue?: number
  lastSeries?: string
  lastEvaluatedAt?: string
  firingSince?: string
  lastError?: string
}

export interface AlertRuleDraft {
  id?: string
  name: string
  description?: string
  providerId: string
  query: string
  kind: "metrics" | "records"
  operator: AlertOperator
  threshold: number
  unit?: string
  forMinutes: number
  severity: AlertSeverity
  channels: AlertChannel[]
  emitChartEvents: boolean
  enabled?: boolean
  application?: { namespace: string; name: string }
  dashboardId?: string
  dashboardPanelId?: string
  service?: string
  owner?: string
  tags?: string[]
  visual?: AlertVisualConfig
  runbookUrl?: string
  runbookSteps?: string[]
  grouping?: AlertGroupingConfig
  labels?: Record<string, string>
}

export interface AlertEvaluationOutcome {
  state: AlertState
  value?: number
  seriesName?: string
  breached: boolean
  evaluatedAt: string
  firingSince?: string
  summary: string
}

export function compareAlertThreshold(value: number, op: AlertOperator, threshold: number): boolean {
  if (!Number.isFinite(value) || !Number.isFinite(threshold)) return false
  switch (op) {
    case ">":
      return value > threshold
    case ">=":
      return value >= threshold
    case "<":
      return value < threshold
    case "<=":
      return value <= threshold
  }
}

export function isAlertSilenced(rule: AlertRule, nowMs = Date.now()): boolean {
  if (!rule.silencedUntil) return false
  const until = Date.parse(rule.silencedUntil)
  return Number.isFinite(until) && until > nowMs
}

export function validateAlertRuleDraft(draft: AlertRuleDraft): string | undefined {
  if (!draft.name.trim()) return "Enter a name for the alert rule."
  if (draft.name.trim().length > 120) return "Alert rule name must be 120 characters or fewer."
  if (!draft.providerId.trim()) return "Select a data source."
  if (!draft.query.trim()) return "Enter a query expression for this alert."
  if (!Number.isFinite(draft.threshold)) return "Enter a valid numeric threshold."
  if (!Number.isFinite(draft.forMinutes) || draft.forMinutes < 0 || draft.forMinutes > 1440) {
    return "Pending duration must be between 0 and 1440 minutes."
  }
  return undefined
}

/**
 * Extracts the worst (most breached) latest numeric sample from a QueryResult so an alert
 * rule evaluates deterministically against real PromQL or SQL query output.
 */
export function extractLatestMetricSample(
  result: QueryResult,
  op: AlertOperator,
): { value: number; seriesName: string } | null {
  const maximize = op === ">" || op === ">="
  let best: { value: number; seriesName: string } | null = null

  if (result.series && result.series.length > 0) {
    for (const entry of result.series) {
      for (let i = entry.points.length - 1; i >= 0; i--) {
        const val = entry.points[i]?.value
        if (typeof val === "number" && Number.isFinite(val)) {
          if (!best || (maximize ? val > best.value : val < best.value)) {
            best = { value: val, seriesName: entry.name }
          }
          break
        }
      }
    }
    return best
  }

  if (result.records && result.records.rows.length > 0) {
    const numColIdx = result.records.columns.findIndex((col) => col.type === "number")
    if (numColIdx >= 0) {
      const labelColIdx = result.records.columns.findIndex((col) => col.type === "string")
      for (const row of result.records.rows) {
        const val = row[numColIdx]
        if (typeof val === "number" && Number.isFinite(val)) {
          const name = labelColIdx >= 0 && typeof row[labelColIdx] === "string"
            ? String(row[labelColIdx])
            : result.records.columns[numColIdx].label ?? result.records.columns[numColIdx].key
          if (!best || (maximize ? val > best.value : val < best.value)) {
            best = { value: val, seriesName: name }
          }
        }
      }
    }
  }
  return best
}

export function evaluateAlertRuleAgainstResult(
  rule: AlertRule,
  result: QueryResult,
  nowMs = Date.now(),
): AlertEvaluationOutcome {
  const evaluatedAt = new Date(nowMs).toISOString()
  const sample = extractLatestMetricSample(result, rule.operator)
  if (!sample) {
    return {
      state: isAlertSilenced(rule, nowMs) ? "silenced" : "normal",
      breached: false,
      evaluatedAt,
      summary: "No numeric samples returned in window.",
    }
  }

  const breached = compareAlertThreshold(sample.value, rule.operator, rule.threshold)
  const silenced = isAlertSilenced(rule, nowMs)
  const unitSuffix = rule.unit ? ` ${rule.unit}` : ""
  const formattedVal = Number(sample.value.toFixed(2))

  if (!breached) {
    return {
      state: silenced ? "silenced" : "normal",
      value: formattedVal,
      seriesName: sample.seriesName,
      breached: false,
      evaluatedAt,
      summary: `${sample.seriesName} = ${formattedVal}${unitSuffix} (threshold ${rule.operator} ${rule.threshold}${unitSuffix})`,
    }
  }

  if (silenced) {
    return {
      state: "silenced",
      value: formattedVal,
      seriesName: sample.seriesName,
      breached: true,
      evaluatedAt,
      firingSince: rule.firingSince ?? evaluatedAt,
      summary: `Breached (${formattedVal}${unitSuffix}) while silenced until ${rule.silencedUntil}.`,
    }
  }

  const existingSinceMs = rule.firingSince ? Date.parse(rule.firingSince) : NaN
  const holdsEnough =
    rule.forMinutes === 0 ||
    (Number.isFinite(existingSinceMs) && nowMs - existingSinceMs >= rule.forMinutes * 60_000)

  const state: AlertState = holdsEnough ? "firing" : "pending"
  return {
    state,
    value: formattedVal,
    seriesName: sample.seriesName,
    breached: true,
    evaluatedAt,
    firingSince: rule.firingSince ?? evaluatedAt,
    summary:
      state === "firing"
        ? `FIRING: ${sample.seriesName} at ${formattedVal}${unitSuffix} (${rule.operator} ${rule.threshold}${unitSuffix})`
        : `PENDING (${rule.forMinutes}m): ${sample.seriesName} at ${formattedVal}${unitSuffix}`,
  }
}

export function alertRulesToChartEvents(rules: readonly AlertRule[]): StoredEvent[] {
  const events: StoredEvent[] = []
  for (const rule of rules) {
    if (!rule.enabled || !rule.emitChartEvents || rule.state !== "firing") continue
    const stamp = rule.firingSince ?? rule.lastEvaluatedAt ?? new Date().toISOString()
    const mergedTags = Array.from(
      new Set([
        "alert-rule",
        rule.severity,
        ...(rule.service ? [rule.service] : []),
        ...(rule.tags ?? []),
      ]),
    )
    events.push({
      id: `evt-alert-rule-${rule.id}`,
      title: `Alert: ${rule.name}`,
      description: `${rule.lastSeries ?? rule.service ?? rule.providerId} crossed ${rule.operator} ${rule.threshold}${rule.unit ? ` ${rule.unit}` : ""} (last: ${rule.lastValue ?? "—"}).`,
      category: "alert",
      severity: rule.severity,
      timestamp: stamp,
      tags: mergedTags,
      ...(rule.application ? { application: rule.application } : {}),
      ...(rule.dashboardId ? { dashboardId: rule.dashboardId } : {}),
      service: rule.service ?? rule.application?.name,
      author: "paprika-alerts",
      source: "alert",
      createdAt: stamp,
    })
  }
  return events
}

function makeBadgeSvgDataUri(bg: string, fg: string, glyph: string): string {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="6" fill="${bg}"/><text x="16" y="21" text-anchor="middle" font-family="ui-monospace,SFMono-Regular,Menlo,monospace" font-size="13" font-weight="700" fill="${fg}">${glyph}</text></svg>`
  return `data:image/svg+xml;utf8,${encodeURIComponent(svg)}`
}

const CLICKHOUSE_BADGE_URI = makeBadgeSvgDataUri("#2c455d", "#f8c744", "CH")
const ENVOY_BADGE_URI = makeBadgeSvgDataUri("#1e3a5f", "#7dd3fc", "GW")

export function createDefaultAlertRules(nowMs = Date.now()): AlertRule[] {
  const iso = (offsetMinutes: number) => new Date(nowMs - offsetMinutes * 60_000).toISOString()
  return [
    {
      id: "rule-payments-p95-slo",
      name: "Payments P95 Latency SLO Burn",
      description:
        "Fires when payments service P95 request latency exceeds 75ms for 5 consecutive minutes across card authorization and capture routes. Indicates upstream ledger contention or pool saturation.",
      providerId: "example-prometheus",
      query: 'histogram_quantile(0.95, sum by (le, service) (rate(http_request_duration_seconds_bucket{service="payments"}[5m]))) * 1000',
      kind: "metrics",
      operator: ">",
      threshold: 75,
      unit: "ms",
      forMinutes: 5,
      severity: "critical",
      channels: ["pagerduty", "slack"],
      emitChartEvents: true,
      enabled: true,
      state: "firing",
      application: { namespace: "paprika-prod", name: "payments" },
      dashboardId: "service-overview",
      dashboardPanelId: "latency",
      service: "payments",
      owner: "payments-sre",
      tags: ["slo", "latency", "tier-1", "checkout-path"],
      visual: { emoji: "💳" },
      runbookUrl: "https://runbooks.paprika.internal/payments/p95-latency-slo-burn",
      runbookSteps: [
        "Inspect Service Overview (#latency) and verify whether p95 spike correlates with payments-db connection wait.",
        "Check recent canary release payments-rel-412 for increased ledger lock time or retry amplification.",
        "If error budget burn exceeds 6x, initiate automated rollback to payments-rel-411 via Paprika Application view.",
        "Verify p95 latency settles below 60ms for 10m before resolving the PagerDuty incident.",
      ],
      grouping: {
        groupBy: ["service", "cluster", "region"],
        groupWaitSeconds: 30,
        repeatIntervalMinutes: 30,
        deduplicate: true,
      },
      occurrences: [
        {
          id: "occ-pay-1",
          instance: "payments-api-7f8b9c-2xk4",
          labels: { cluster: "vke-prod-us-east", region: "us-east-1", route: "/v2/charges" },
          state: "firing",
          value: 83.4,
          count: 7,
          suppressedCount: 6,
          firstSeenAt: iso(94),
          lastSeenAt: iso(1),
        },
        {
          id: "occ-pay-2",
          instance: "payments-api-7f8b9c-9m2q",
          labels: { cluster: "vke-prod-us-east", region: "us-east-1", route: "/v2/captures" },
          state: "firing",
          value: 79.8,
          count: 5,
          suppressedCount: 4,
          firstSeenAt: iso(62),
          lastSeenAt: iso(2),
        },
        {
          id: "occ-pay-3",
          instance: "payments-api-canary-4d1p",
          labels: { cluster: "vke-prod-us-east", region: "us-east-1", track: "canary" },
          state: "pending",
          value: 76.2,
          count: 3,
          suppressedCount: 2,
          firstSeenAt: iso(18),
          lastSeenAt: iso(1),
        },
      ],
      history: [
        {
          id: "hist-pay-1",
          timestamp: iso(14),
          fromState: "pending",
          toState: "firing",
          value: 83.4,
          summary: "Sustained breach above 75ms for 5m across 3 pods; rolled up 15 repeated triggers into 1 page.",
          actor: "paprika-evaluator",
        },
        {
          id: "hist-pay-2",
          timestamp: iso(19),
          fromState: "normal",
          toState: "pending",
          value: 77.6,
          summary: "payments-api-7f8b9c-2xk4 crossed 75ms threshold following canary traffic shift to 25%.",
          actor: "paprika-evaluator",
        },
        {
          id: "hist-pay-3",
          timestamp: iso(185),
          fromState: "firing",
          toState: "normal",
          value: 54.2,
          durationMinutes: 22,
          summary: "Recovered after pgBouncer pool scale-out; all pods below threshold.",
          actor: "paprika-evaluator",
        },
        {
          id: "hist-pay-4",
          timestamp: iso(207),
          fromState: "pending",
          toState: "firing",
          value: 81.1,
          summary: "Brief latency burst during hourly batch settlement sweep.",
          actor: "paprika-evaluator",
        },
      ],
      labels: { team: "payments", slo: "latency-p95", tier: "tier-1" },
      lastValue: 83.4,
      lastSeries: "payments",
      lastEvaluatedAt: iso(1),
      firingSince: iso(14),
    },
    {
      id: "rule-payments-pool-exhaustion",
      name: "Payments DB Pool Saturation",
      description:
        "Warns when connection pool saturation on payments-db exceeds 85% utilization, risking transaction queuing on checkout writes.",
      providerId: "example-prometheus",
      query: '100 * (sum(pg_pool_active_connections{service="payments"}) / sum(pg_pool_max_connections{service="payments"}))',
      kind: "metrics",
      operator: ">=",
      threshold: 85,
      unit: "%",
      forMinutes: 3,
      severity: "warning",
      channels: ["slack", "webhook"],
      emitChartEvents: true,
      enabled: true,
      state: "firing",
      application: { namespace: "paprika-prod", name: "payments" },
      dashboardId: "example-paprika-storefront-reliability",
      service: "payments",
      owner: "payments-sre",
      tags: ["postgres", "pool", "saturation", "payments"],
      visual: { icon: "database" },
      runbookUrl: "https://runbooks.paprika.internal/payments/pg-pool-saturation",
      runbookSteps: [
        "Run pg_stat_activity check on payments-db-primary to identify idle-in-transaction sessions.",
        "Inspect Storefront Reliability dashboard for sudden checkout retry spikes.",
        "Temporarily raise pgBouncer default_pool_size from 120 to 160 if CPU headroom > 40%.",
      ],
      grouping: {
        groupBy: ["service", "db_instance"],
        groupWaitSeconds: 20,
        repeatIntervalMinutes: 45,
        deduplicate: true,
      },
      occurrences: [
        {
          id: "occ-pool-1",
          instance: "payments-db-primary",
          labels: { role: "primary", pool: "tx-write" },
          state: "firing",
          value: 91.6,
          count: 9,
          suppressedCount: 8,
          firstSeenAt: iso(72),
          lastSeenAt: iso(1),
        },
        {
          id: "occ-pool-2",
          instance: "payments-db-read-01",
          labels: { role: "replica", pool: "ledger-read" },
          state: "firing",
          value: 86.2,
          count: 4,
          suppressedCount: 3,
          firstSeenAt: iso(38),
          lastSeenAt: iso(3),
        },
      ],
      history: [
        {
          id: "hist-pool-1",
          timestamp: iso(11),
          fromState: "pending",
          toState: "firing",
          value: 91.6,
          summary: "Pool utilization held >= 85% for 3m on payments-db-primary (13 repeated alerts grouped).",
          actor: "paprika-evaluator",
        },
        {
          id: "hist-pool-2",
          timestamp: iso(14),
          fromState: "normal",
          toState: "pending",
          value: 87.0,
          summary: "Active connections rose to 104/120 during canary promotion.",
          actor: "paprika-evaluator",
        },
        {
          id: "hist-pool-3",
          timestamp: iso(310),
          fromState: "firing",
          toState: "normal",
          value: 61.4,
          durationMinutes: 15,
          summary: "Connection count normalized after slow query termination.",
          actor: "ops@paprika.local",
        },
      ],
      labels: { team: "payments", resource: "pg-pool" },
      lastValue: 91.6,
      lastSeries: "payments-db-primary",
      lastEvaluatedAt: iso(1),
      firingSince: iso(11),
    },
    {
      id: "rule-auth-token-errors",
      name: "Auth Service JWKS 5xx Burst",
      description:
        "Critical page when token verification error rate crosses 1.5% across auth-service replicas. Typically triggered by JWKS key rotation mismatch or HSM timeout.",
      providerId: "example-prometheus",
      query: '100 * (sum(rate(http_requests_total{service="auth-service",status=~"5.."}[5m])) / sum(rate(http_requests_total{service="auth-service"}[5m])))',
      kind: "metrics",
      operator: ">",
      threshold: 1.5,
      unit: "%",
      forMinutes: 2,
      severity: "critical",
      channels: ["pagerduty", "slack", "email"],
      emitChartEvents: true,
      enabled: true,
      state: "firing",
      application: { namespace: "security-core", name: "auth-service" },
      dashboardId: "service-overview",
      dashboardPanelId: "availability",
      service: "auth-service",
      owner: "security-trust",
      tags: ["security", "oidc", "5xx", "tier-1"],
      visual: { emoji: "🔐" },
      runbookUrl: "https://runbooks.paprika.internal/security/jwks-5xx-burst",
      runbookSteps: [
        "Verify /.well-known/jwks.json returns active and previous signing key IDs (kid).",
        "Check auth-service pod logs for 'signature verification failed' or Vault transit latency.",
        "Flush edge JWKS cache if a rotated key was evicted prematurely.",
        "Confirm 5xx rate drops under 0.2% across all three availability zones.",
      ],
      grouping: {
        groupBy: ["service", "az", "error_code"],
        groupWaitSeconds: 15,
        repeatIntervalMinutes: 15,
        deduplicate: true,
      },
      occurrences: [
        {
          id: "occ-auth-1",
          instance: "auth-service-6c9d4-az1",
          labels: { az: "us-east-1a", error_code: "502" },
          state: "firing",
          value: 4.82,
          count: 11,
          suppressedCount: 10,
          firstSeenAt: iso(48),
          lastSeenAt: iso(1),
        },
        {
          id: "occ-auth-2",
          instance: "auth-service-6c9d4-az2",
          labels: { az: "us-east-1b", error_code: "500" },
          state: "firing",
          value: 3.94,
          count: 7,
          suppressedCount: 6,
          firstSeenAt: iso(45),
          lastSeenAt: iso(1),
        },
      ],
      history: [
        {
          id: "hist-auth-1",
          timestamp: iso(15),
          fromState: "pending",
          toState: "firing",
          value: 4.82,
          summary: "JWKS verification errors crossed 1.5% across 2 AZs (18 repeated triggers aggregated).",
          actor: "paprika-evaluator",
        },
        {
          id: "hist-auth-2",
          timestamp: iso(17),
          fromState: "normal",
          toState: "pending",
          value: 2.15,
          summary: "Initial 5xx spike detected after signing key rotation job.",
          actor: "paprika-evaluator",
        },
        {
          id: "hist-auth-3",
          timestamp: iso(740),
          fromState: "firing",
          toState: "normal",
          value: 0.08,
          durationMinutes: 9,
          summary: "Previous HSM latency transient self-healed.",
          actor: "paprika-evaluator",
        },
      ],
      labels: { team: "security-trust", domain: "oidc", tier: "tier-1" },
      lastValue: 4.82,
      lastSeries: "auth-service",
      lastEvaluatedAt: iso(1),
      firingSince: iso(15),
    },
    {
      id: "rule-orders-dlq-depth",
      name: "Orders Worker DLQ Backlog",
      description:
        "Alerts when failed order fulfillment events queued in the dead-letter topic exceed 100 messages.",
      providerId: "example-prometheus",
      query: 'sum(kafka_consumer_dlq_messages{service="orders-worker"})',
      kind: "metrics",
      operator: ">",
      threshold: 100,
      unit: "msgs",
      forMinutes: 5,
      severity: "warning",
      channels: ["slack"],
      emitChartEvents: true,
      enabled: true,
      state: "firing",
      application: { namespace: "paprika-prod", name: "orders-worker" },
      dashboardId: "example-paprika-storefront-service",
      service: "orders-worker",
      owner: "commerce-core",
      tags: ["kafka", "dlq", "fulfillment", "async"],
      visual: { emoji: "📦" },
      runbookUrl: "https://runbooks.paprika.internal/commerce/orders-dlq-replay",
      runbookSteps: [
        "Sample the latest 5 poison payloads from orders.fulfillment.dlq to classify schema vs downstream failure.",
        "Verify payments webhook connectivity if failures show HTTP 503.",
        "Trigger bounded DLQ replay job once downstream service returns healthy.",
      ],
      grouping: {
        groupBy: ["service", "topic"],
        groupWaitSeconds: 60,
        repeatIntervalMinutes: 60,
        deduplicate: true,
      },
      occurrences: [
        {
          id: "occ-ord-1",
          instance: "orders.fulfillment.dlq (p0..p5)",
          labels: { topic: "orders.fulfillment.dlq", consumer_group: "orders-worker-v3" },
          state: "firing",
          value: 146,
          count: 6,
          suppressedCount: 5,
          firstSeenAt: iso(56),
          lastSeenAt: iso(2),
        },
      ],
      history: [
        {
          id: "hist-ord-1",
          timestamp: iso(19),
          fromState: "pending",
          toState: "firing",
          value: 146,
          summary: "Dead-letter queue reached 146 messages (+46 over budget).",
          actor: "paprika-evaluator",
        },
        {
          id: "hist-ord-2",
          timestamp: iso(24),
          fromState: "normal",
          toState: "pending",
          value: 109,
          summary: "Backlog crossed 100 messages following payments timeout.",
          actor: "paprika-evaluator",
        },
      ],
      labels: { team: "commerce-core", queue: "orders-dlq" },
      lastValue: 146,
      lastSeries: "orders.fulfillment.dlq",
      lastEvaluatedAt: iso(2),
      firingSince: iso(19),
    },
    {
      id: "rule-clickhouse-merge-lag",
      name: "ClickHouse Active Parts High Watermark",
      description:
        "Fires when unmerged MergeTree parts exceed 300 on analytics ingestion shards, threatening INSERT rejections.",
      providerId: "example-prometheus",
      query: 'max(clickhouse_async_metrics_max_part_count_for_partition{service="clickhouse-analytics"})',
      kind: "metrics",
      operator: ">",
      threshold: 300,
      unit: "parts",
      forMinutes: 5,
      severity: "warning",
      channels: ["slack", "webhook"],
      emitChartEvents: true,
      enabled: true,
      state: "firing",
      application: { namespace: "data-infra", name: "clickhouse-analytics" },
      dashboardId: "example-paprika-postgres-analytics",
      service: "clickhouse-analytics",
      owner: "data-infra",
      tags: ["clickhouse", "storage", "mergetree", "ingestion"],
      visual: { imageUrl: CLICKHOUSE_BADGE_URI, icon: "database" },
      runbookUrl: "https://runbooks.paprika.internal/data/clickhouse-too-many-parts",
      runbookSteps: [
        "Query system.merges to verify background merge pool threads are not blocked on NVMe I/O.",
        "Increase batch flush interval on Kafka ClickHouse sink from 1s to 5s to reduce small part creation.",
        "Run OPTIMIZE TABLE analytics.events PARTITION tuple() on shard-02 if parts exceed 450.",
      ],
      grouping: {
        groupBy: ["service", "shard"],
        groupWaitSeconds: 45,
        repeatIntervalMinutes: 60,
        deduplicate: true,
      },
      occurrences: [
        {
          id: "occ-ch-1",
          instance: "clickhouse-shard-02",
          labels: { shard: "shard-02", table: "analytics.events" },
          state: "firing",
          value: 412,
          count: 8,
          suppressedCount: 7,
          firstSeenAt: iso(90),
          lastSeenAt: iso(2),
        },
        {
          id: "occ-ch-2",
          instance: "clickhouse-shard-04",
          labels: { shard: "shard-04", table: "analytics.events" },
          state: "firing",
          value: 334,
          count: 4,
          suppressedCount: 3,
          firstSeenAt: iso(40),
          lastSeenAt: iso(2),
        },
      ],
      history: [
        {
          id: "hist-ch-1",
          timestamp: iso(24),
          fromState: "pending",
          toState: "firing",
          value: 412,
          summary: "Partition parts reached 412 on shard-02 and 334 on shard-04.",
          actor: "paprika-evaluator",
        },
        {
          id: "hist-ch-2",
          timestamp: iso(29),
          fromState: "normal",
          toState: "pending",
          value: 318,
          summary: "High micro-batch ingest rate triggered pending watermark.",
          actor: "paprika-evaluator",
        },
      ],
      labels: { team: "data-infra", engine: "clickhouse" },
      lastValue: 412,
      lastSeries: "shard-02-events",
      lastEvaluatedAt: iso(2),
      firingSince: iso(24),
    },
    {
      id: "rule-gpu-ttft-saturation",
      name: "GPU Inference TTFT Saturation",
      description:
        "Alerts when vLLM time-to-first-token P95 crosses 450ms on H100 inference pool due to KV-cache pressure or batch queuing.",
      providerId: "mock-prometheus-gpu",
      query: "histogram_quantile(0.95, sum by (le, model) (rate(vllm_time_to_first_token_seconds_bucket[5m]))) * 1000",
      kind: "metrics",
      operator: ">",
      threshold: 450,
      unit: "ms",
      forMinutes: 3,
      severity: "warning",
      channels: ["slack", "webhook"],
      emitChartEvents: true,
      enabled: true,
      state: "pending",
      application: { namespace: "ml-platform", name: "vllm-inference" },
      dashboardId: "example-paprika-studies-inference",
      service: "vllm-inference",
      owner: "ml-platform",
      tags: ["gpu", "vllm", "ttft", "ai-serving"],
      visual: { emoji: "⚡" },
      runbookUrl: "https://runbooks.paprika.internal/ml/vllm-ttft-saturation",
      runbookSteps: [
        "Inspect KV-cache utilization and waiting request queue depth on the Inference Studies dashboard.",
        "Confirm prefix-caching hit ratio has not regressed after recent prompt template deploy.",
        "Scale h100-inference nodepool or shed low-priority batch eval jobs.",
      ],
      grouping: {
        groupBy: ["service", "model"],
        groupWaitSeconds: 30,
        repeatIntervalMinutes: 30,
        deduplicate: true,
      },
      occurrences: [
        {
          id: "occ-gpu-1",
          instance: "vllm-llama3-70b-h100-02",
          labels: { model: "llama-3.3-70b", gpu_pool: "h100-sxm" },
          state: "pending",
          value: 468.2,
          count: 3,
          suppressedCount: 2,
          firstSeenAt: iso(16),
          lastSeenAt: iso(2),
        },
      ],
      history: [
        {
          id: "hist-gpu-1",
          timestamp: iso(2),
          fromState: "normal",
          toState: "pending",
          value: 468.2,
          summary: "TTFT crossed 450ms threshold on llama-3.3-70b; waiting 3m hold window.",
          actor: "paprika-evaluator",
        },
        {
          id: "hist-gpu-2",
          timestamp: iso(240),
          fromState: "firing",
          toState: "normal",
          value: 312.5,
          durationMinutes: 11,
          summary: "Recovered after batch eval throttling.",
          actor: "paprika-evaluator",
        },
      ],
      labels: { team: "ml-platform", gpu: "h100" },
      lastValue: 468.2,
      lastSeries: "llama-3.3-70b",
      lastEvaluatedAt: iso(2),
      firingSince: iso(2),
    },
    {
      id: "rule-kafka-consumer-lag",
      name: "Kafka Ingest Consumer Group Lag",
      description:
        "Tracks consumer lag across telemetry and commerce ingestion brokers during partition expansion.",
      providerId: "example-prometheus",
      query: 'sum(kafka_consumergroup_lag{cluster="kafka-ingest"})',
      kind: "metrics",
      operator: ">",
      threshold: 25000,
      unit: "msgs",
      forMinutes: 5,
      severity: "warning",
      channels: ["slack"],
      emitChartEvents: true,
      enabled: true,
      state: "pending",
      application: { namespace: "data-infra", name: "kafka-ingest" },
      dashboardId: "example-paprika-platform-command",
      service: "kafka-ingest",
      owner: "data-infra",
      tags: ["kafka", "streaming", "lag"],
      visual: { icon: "activity" },
      runbookUrl: "https://runbooks.paprika.internal/data/kafka-consumer-lag",
      runbookSteps: [
        "Check whether a consumer group rebalance is currently in progress.",
        "Verify broker disk throughput and ISR count across kafka-ingest brokers.",
        "Scale consumer deployment replicas up to partition count if lag continues climbing.",
      ],
      grouping: {
        groupBy: ["service", "consumer_group"],
        groupWaitSeconds: 60,
        repeatIntervalMinutes: 45,
        deduplicate: true,
      },
      occurrences: [
        {
          id: "occ-kaf-1",
          instance: "orders.v2-consumer",
          labels: { topic: "orders.v2", partitions: "24" },
          state: "pending",
          value: 28410,
          count: 2,
          suppressedCount: 1,
          firstSeenAt: iso(12),
          lastSeenAt: iso(1),
        },
      ],
      history: [
        {
          id: "hist-kaf-1",
          timestamp: iso(2),
          fromState: "normal",
          toState: "pending",
          value: 28410,
          summary: "Consumer lag crossed 25k msgs during partition rebalance.",
          actor: "paprika-evaluator",
        },
      ],
      labels: { team: "data-infra", stream: "orders.v2" },
      lastValue: 28410,
      lastSeries: "orders.v2-consumer",
      lastEvaluatedAt: iso(1),
      firingSince: iso(2),
    },
    {
      id: "rule-checkout-availability",
      name: "Checkout Availability Drop",
      description:
        "Monitors HTTP success ratio across checkout edge pods to protect storefront conversion SLO.",
      providerId: "example-prometheus",
      query: '100 * (1 - sum(rate(http_requests_total{service="checkout",status=~"5.."}[5m])) / sum(rate(http_requests_total{service="checkout"}[5m])))',
      kind: "metrics",
      operator: "<",
      threshold: 99.5,
      unit: "%",
      forMinutes: 2,
      severity: "critical",
      channels: ["pagerduty", "slack", "email"],
      emitChartEvents: true,
      enabled: true,
      state: "normal",
      application: { namespace: "paprika-prod", name: "checkout" },
      dashboardId: "service-overview",
      dashboardPanelId: "availability",
      service: "checkout",
      owner: "commerce-core",
      tags: ["slo", "availability", "tier-1", "checkout-path"],
      visual: { icon: "shield-alert" },
      runbookUrl: "https://runbooks.paprika.internal/commerce/checkout-availability",
      runbookSteps: [
        "Break down 5xx errors by upstream dependency (payments, inventory, tax).",
        "Check if circuit breaker fallback mode is active for non-critical recommendations.",
        "Roll back latest checkout release if error ratio correlates with revision rollout.",
      ],
      grouping: {
        groupBy: ["service", "region"],
        groupWaitSeconds: 15,
        repeatIntervalMinutes: 30,
        deduplicate: true,
      },
      occurrences: [
        {
          id: "occ-chk-1",
          instance: "checkout-edge-us-east",
          labels: { region: "us-east-1" },
          state: "normal",
          value: 99.81,
          count: 1,
          suppressedCount: 0,
          firstSeenAt: iso(360),
          lastSeenAt: iso(1),
        },
      ],
      history: [
        {
          id: "hist-chk-1",
          timestamp: iso(352),
          fromState: "firing",
          toState: "normal",
          value: 99.84,
          durationMinutes: 8,
          summary: "Availability restored above 99.5% target across all regions.",
          actor: "paprika-evaluator",
        },
      ],
      labels: { team: "checkout", tier: "tier-1" },
      lastValue: 99.81,
      lastSeries: "checkout",
      lastEvaluatedAt: iso(1),
    },
    {
      id: "rule-gateway-edge-5xx",
      name: "API Gateway Edge 502 Budget",
      description:
        "Verifies upstream Envoy gateway bad-gateway ratio remains under 0.25% globally across ingress PoPs.",
      providerId: "example-prometheus",
      query: '100 * (sum(rate(envoy_cluster_upstream_rq_5xx{service="api-gateway"}[5m])) / sum(rate(envoy_cluster_upstream_rq_total{service="api-gateway"}[5m])))',
      kind: "metrics",
      operator: ">",
      threshold: 0.25,
      unit: "%",
      forMinutes: 2,
      severity: "critical",
      channels: ["pagerduty", "slack"],
      emitChartEvents: true,
      enabled: true,
      state: "normal",
      application: { namespace: "paprika-prod", name: "api-gateway" },
      dashboardId: "example-paprika-storefront-edge",
      service: "api-gateway",
      owner: "platform-edge",
      tags: ["edge", "envoy", "502", "ingress"],
      visual: { imageUrl: ENVOY_BADGE_URI, icon: "globe" },
      runbookUrl: "https://runbooks.paprika.internal/edge/envoy-502-budget",
      runbookSteps: [
        "Inspect upstream_reset_before_response_started counters by cluster.",
        "Drain unhealthy PoP via global DNS weight if isolated to a single region.",
      ],
      grouping: {
        groupBy: ["service", "pop"],
        groupWaitSeconds: 20,
        repeatIntervalMinutes: 30,
        deduplicate: true,
      },
      occurrences: [
        {
          id: "occ-gw-1",
          instance: "api-gateway-us-east",
          labels: { pop: "iad-01" },
          state: "normal",
          value: 0.03,
          count: 1,
          suppressedCount: 0,
          firstSeenAt: iso(480),
          lastSeenAt: iso(1),
        },
      ],
      history: [
        {
          id: "hist-gw-1",
          timestamp: iso(480),
          fromState: "pending",
          toState: "normal",
          value: 0.04,
          durationMinutes: 2,
          summary: "Transient upstream reset cleared before hold window elapsed.",
          actor: "paprika-evaluator",
        },
      ],
      labels: { team: "platform-edge", ingress: "envoy" },
      lastValue: 0.03,
      lastSeries: "api-gateway-us-east",
      lastEvaluatedAt: iso(1),
    },
    {
      id: "rule-embedding-gpu-util",
      name: "Embedding Router GPU Headroom",
      description:
        "Tracks sustained GPU memory utilization on FP8 BGE-M3 embedding replicas for proactive autoscaling.",
      providerId: "mock-prometheus-gpu",
      query: 'avg(dcgm_gpu_memory_utilization_pct{service="embedding-router"})',
      kind: "metrics",
      operator: ">",
      threshold: 88,
      unit: "%",
      forMinutes: 10,
      severity: "info",
      channels: ["slack"],
      emitChartEvents: false,
      enabled: true,
      state: "normal",
      application: { namespace: "ml-platform", name: "embedding-router" },
      dashboardId: "example-paprika-studies-inference",
      service: "embedding-router",
      owner: "ml-platform",
      tags: ["gpu", "capacity", "embeddings"],
      visual: { icon: "cpu" },
      runbookUrl: "https://runbooks.paprika.internal/ml/embedding-gpu-headroom",
      runbookSteps: [
        "Verify batch size cap and FP8 quantization flags on active replicas.",
        "Increase HPA target replicas if sustained above 85% during peak indexing.",
      ],
      grouping: {
        groupBy: ["service", "model"],
        groupWaitSeconds: 120,
        repeatIntervalMinutes: 120,
        deduplicate: true,
      },
      occurrences: [
        {
          id: "occ-emb-1",
          instance: "bge-m3-fp8-pool",
          labels: { model: "bge-m3" },
          state: "normal",
          value: 62.4,
          count: 1,
          suppressedCount: 0,
          firstSeenAt: iso(600),
          lastSeenAt: iso(3),
        },
      ],
      history: [
        {
          id: "hist-emb-1",
          timestamp: iso(600),
          fromState: "normal",
          toState: "normal",
          value: 62.4,
          summary: "Operating comfortably within 88% GPU memory ceiling.",
          actor: "paprika-evaluator",
        },
      ],
      labels: { team: "ml-platform", model: "bge-m3" },
      lastValue: 62.4,
      lastSeries: "bge-m3-fp8",
      lastEvaluatedAt: iso(3),
    },
    {
      id: "rule-postgres-lock-wait",
      name: "PostgreSQL Active Lock Waiters",
      description:
        "SQL alert querying active blocked sessions on the Analytics Warehouse. Currently silenced during scheduled index rebuild.",
      providerId: "mock-postgres-analytics",
      query: "SELECT pid, blocked_by, wait_event_type, wait_seconds, query_snippet FROM pg_stat_activity WHERE blocked_by IS NOT NULL",
      kind: "records",
      operator: ">=",
      threshold: 10,
      unit: "s",
      forMinutes: 1,
      severity: "warning",
      channels: ["slack"],
      emitChartEvents: false,
      enabled: true,
      state: "silenced",
      application: { namespace: "data-infra", name: "postgres-primary" },
      dashboardId: "example-paprika-postgres-analytics",
      service: "postgres-primary",
      owner: "data-infra",
      tags: ["postgres", "locks", "sql", "maintenance"],
      visual: { emoji: "🐘" },
      runbookUrl: "https://runbooks.paprika.internal/data/postgres-lock-waiters",
      runbookSteps: [
        "Inspect lock tree in PostgreSQL Analytics dashboard to locate root blocking PID.",
        "Confirm whether blocking transaction is an approved DDL migration or runaway BI query.",
        "Run pg_cancel_backend(pid) on unapproved blockers exceeding 30s.",
      ],
      grouping: {
        groupBy: ["service", "wait_event_type"],
        groupWaitSeconds: 30,
        repeatIntervalMinutes: 60,
        deduplicate: true,
      },
      occurrences: [
        {
          id: "occ-pg-1",
          instance: "pid=48219 (RelationLock)",
          labels: { db: "analytics", wait_event_type: "Lock" },
          state: "silenced",
          value: 14.2,
          count: 4,
          suppressedCount: 3,
          firstSeenAt: iso(42),
          lastSeenAt: iso(4),
        },
      ],
      history: [
        {
          id: "hist-pg-1",
          timestamp: iso(15),
          fromState: "firing",
          toState: "silenced",
          value: 14.2,
          summary: "Silenced for 60m during scheduled CONCURRENTLY index rebuild.",
          actor: "ops@paprika.local",
        },
        {
          id: "hist-pg-2",
          timestamp: iso(35),
          fromState: "normal",
          toState: "firing",
          value: 14.2,
          summary: "4 blocked sessions exceeded 10s lock wait threshold.",
          actor: "paprika-evaluator",
        },
      ],
      labels: { team: "data-infra", db: "analytics" },
      silencedUntil: new Date(nowMs + 45 * 60_000).toISOString(),
      lastValue: 14.2,
      lastSeries: "pid=48219",
      lastEvaluatedAt: iso(4),
    },
  ]
}
