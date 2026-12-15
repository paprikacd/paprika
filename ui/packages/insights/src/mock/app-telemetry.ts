import type { QueryRequest, QueryResult } from "../schema"
import { createRng, hashString, seededWaveNoise } from "./prng"

/**
 * Calibrated per-service telemetry baseline aligned with the 13 seeded Paprika applications
 * in `createSeededPaprikaApplications()`. Guarantees every application—including
 * `orders-worker`, `inventory-sync`, `auth-service`, `clickhouse-analytics`, `vllm-inference`,
 * and others—renders realistic, distinct, non-empty telemetry across all bound dashboards.
 */
export interface ServiceTelemetryProfile {
  readonly service: string
  readonly namespace: string
  /** Baseline requests or jobs per second. */
  readonly requestRate: number
  /** Baseline P95 latency in milliseconds. */
  readonly p95LatencyMs: number
  /** Baseline 5xx / failure error ratio in percent (0-100). */
  readonly errorRatePct: number
  /** Baseline CPU / worker saturation in percent (0-100). */
  readonly saturationPct: number
  /** Optional active degradation window as fractional indices [start, end] in [0, 1]. */
  readonly degradedWindow?: readonly [number, number]
  /** Optional synthetic outage window in `up` series [start, end] in [0, 1]. */
  readonly outageWindow?: readonly [number, number]
  /** Representative operations for synthetic traces. */
  readonly operations: readonly string[]
}

export const PAPRIKA_SERVICE_TELEMETRY_PROFILES: Readonly<Record<string, ServiceTelemetryProfile>> = {
  "api-gateway": {
    service: "api-gateway",
    namespace: "paprika-prod",
    requestRate: 1240,
    p95LatencyMs: 34.2,
    errorRatePct: 0.12,
    saturationPct: 44,
    operations: ["GET /api/v2/catalog", "POST /api/v2/orders", "GET /api/v2/cart", "GET /healthz"],
  },
  checkout: {
    service: "checkout",
    namespace: "paprika-prod",
    requestRate: 940,
    p95LatencyMs: 48.6,
    errorRatePct: 0.14,
    saturationPct: 52,
    operations: ["POST /v1/checkout/commit", "GET /v1/checkout/quote", "POST /v1/checkout/validate"],
  },
  payments: {
    service: "payments",
    namespace: "paprika-prod",
    requestRate: 640,
    p95LatencyMs: 83.4,
    errorRatePct: 0.28,
    saturationPct: 61,
    degradedWindow: [0.58, 0.82],
    operations: ["POST /v1/payments/charge", "POST /v1/payments/authorize", "POST /v1/payments/refund"],
  },
  "orders-worker": {
    service: "orders-worker",
    namespace: "paprika-prod",
    requestRate: 418,
    p95LatencyMs: 118.5,
    errorRatePct: 1.38,
    saturationPct: 79,
    degradedWindow: [0.62, 0.96],
    outageWindow: [0.76, 0.84],
    operations: [
      "QUEUE orders.fulfillment.consume",
      "POST /workers/orders/process",
      "GRPC /orders.Fulfillment/Commit",
      "QUEUE orders.dlq.replay",
    ],
  },
  "inventory-sync": {
    service: "inventory-sync",
    namespace: "paprika-prod",
    requestRate: 326,
    p95LatencyMs: 41.2,
    errorRatePct: 0.08,
    saturationPct: 39,
    operations: [
      "POST /v1/inventory/reconcile",
      "GRPC /inventory.Ledger/Reserve",
      "GET /v1/inventory/sku-availability",
    ],
  },
  "auth-service": {
    service: "auth-service",
    namespace: "security-core",
    requestRate: 785,
    p95LatencyMs: 94.0,
    errorRatePct: 4.82,
    saturationPct: 74,
    degradedWindow: [0.52, 0.98],
    outageWindow: [0.68, 0.79],
    operations: [
      "POST /oauth2/token",
      "GET /.well-known/jwks.json",
      "POST /v1/sessions/introspect",
      "POST /v1/mfa/verify",
    ],
  },
  "clickhouse-analytics": {
    service: "clickhouse-analytics",
    namespace: "data-infra",
    requestRate: 540,
    p95LatencyMs: 67.3,
    errorRatePct: 0.18,
    saturationPct: 71,
    degradedWindow: [0.66, 0.86],
    operations: [
      "SELECT events_rollup_1m",
      "INSERT INTO telemetry_spans",
      "OPTIMIZE TABLE metrics_parts",
    ],
  },
  "kafka-ingest": {
    service: "kafka-ingest",
    namespace: "data-infra",
    requestRate: 1860,
    p95LatencyMs: 29.4,
    errorRatePct: 0.09,
    saturationPct: 66,
    operations: [
      "PRODUCE topic:orders.events",
      "PRODUCE topic:payments.ledger",
      "COMMIT consumer-group:analytics",
    ],
  },
  "postgres-primary": {
    service: "postgres-primary",
    namespace: "data-infra",
    requestRate: 1420,
    p95LatencyMs: 19.8,
    errorRatePct: 0.04,
    saturationPct: 58,
    operations: [
      "SQL SELECT orders_by_customer",
      "SQL INSERT payment_intents",
      "SQL UPDATE inventory_locks",
    ],
  },
  "vllm-inference": {
    service: "vllm-inference",
    namespace: "ml-platform",
    requestRate: 214,
    p95LatencyMs: 142.0,
    errorRatePct: 0.34,
    saturationPct: 84,
    degradedWindow: [0.60, 0.88],
    operations: [
      "POST /v1/chat/completions",
      "POST /v1/completions",
      "KV_CACHE prefill.batch",
    ],
  },
  "embedding-router": {
    service: "embedding-router",
    namespace: "ml-platform",
    requestRate: 690,
    p95LatencyMs: 38.5,
    errorRatePct: 0.11,
    saturationPct: 49,
    operations: [
      "POST /v1/embeddings",
      "GRPC /embeddings.Router/BatchEncode",
      "GET /v1/models/status",
    ],
  },
  "feature-store": {
    service: "feature-store",
    namespace: "ml-platform",
    requestRate: 1120,
    p95LatencyMs: 16.4,
    errorRatePct: 0.06,
    saturationPct: 43,
    operations: [
      "GRPC /features.OnlineStore/GetVector",
      "POST /v1/features/materialize",
      "GET /v1/entities/profile",
    ],
  },
  "cdn-origin-shield": {
    service: "cdn-origin-shield",
    namespace: "edge-routing",
    requestRate: 2450,
    p95LatencyMs: 24.1,
    errorRatePct: 0.07,
    saturationPct: 51,
    operations: [
      "GET /edge/origin-pull",
      "GET /assets/manifest.json",
      "PURGE /edge/cache-tag",
    ],
  },
}

export const ALL_PAPRIKA_SERVICE_NAMES: readonly string[] = Object.keys(
  PAPRIKA_SERVICE_TELEMETRY_PROFILES,
)

export const ALL_PAPRIKA_NAMESPACES: readonly string[] = [
  ...new Set(Object.values(PAPRIKA_SERVICE_TELEMETRY_PROFILES).map((p) => p.namespace)),
]

/** Returns a calibrated profile for any known Paprika service, or deterministically synthesizes one. */
export function resolveServiceTelemetryProfile(service: string): ServiceTelemetryProfile {
  const existing = PAPRIKA_SERVICE_TELEMETRY_PROFILES[service]
  if (existing) return existing
  const h = hashString(service)
  const requestRate = 180 + (h % 950)
  const p95LatencyMs = Number((22 + ((h >>> 8) % 95)).toFixed(1))
  const errorRatePct = Number((0.05 + ((h >>> 16) % 45) / 100).toFixed(2))
  const saturationPct = 32 + ((h >>> 20) % 48)
  return {
    service,
    namespace: "paprika-prod",
    requestRate,
    p95LatencyMs,
    errorRatePct,
    saturationPct,
    operations: [`GET /v1/${service}/health`, `POST /v1/${service}/execute`, `GRPC /${service}.Service/Handle`],
  }
}

/**
 * Extracts a single target service name from PromQL, TraceQL, or JSON record fixture queries.
 * Returns `undefined` when the query is unscoped or selects multiple services.
 */
export function extractScopedService(request: Pick<QueryRequest, "kind" | "query">): string | undefined {
  const query = request.query.trim()
  if (!query) return undefined

  // JSON record fixture query: {"fixture":"...","filters":{"service":"orders-worker"}}
  if (request.kind === "records" && query.startsWith("{")) {
    try {
      const parsed = JSON.parse(query) as { filters?: Record<string, unknown> }
      const raw = parsed.filters?.service ?? parsed.filters?.app ?? parsed.filters?.workload
      if (typeof raw === "string" && raw.trim() && raw !== "All" && raw !== ".+") {
        return raw.trim()
      }
    } catch {
      // Ignore malformed JSON
    }
    return undefined
  }

  // TraceQL: resource.service.name="orders-worker" or service.name="orders-worker"
  if (request.kind === "traces") {
    const traceMatch = /(?:resource\.)?service\.name\s*=\s*"([^"]+)"/.exec(query)
    if (traceMatch?.[1] && traceMatch[1] !== "All") return traceMatch[1]
  }

  // PromQL label selectors: service="orders-worker" or service=~"orders-worker"
  const exactMatch = /\b(?:service|app|workload)\s*=\s*"([^"\\]+)"/.exec(query)
  if (exactMatch?.[1] && exactMatch[1] !== "All") return exactMatch[1]

  const regexMatch = /\b(?:service|app|workload)\s*=~\s*"([^"\\]+)"/.exec(query)
  if (regexMatch?.[1]) {
    const raw = regexMatch[1]
    if (raw !== ".+" && !raw.includes("|") && /^[a-zA-Z0-9._-]+$/.test(raw)) {
      return raw
    }
  }

  return undefined
}

/**
 * Rewrites a static fixture query (`paprika_example_*` or record JSON) that matched 0 series
 * for a custom/extended service name (like `orders-worker`) so it fetches the authentic
 * fixture template from a known baseline service (`replacementService`, default `"checkout"`),
 * allowing `adaptResultForService` to relabel and calibrate it cleanly.
 */
export function rewriteQueryServiceFilter(
  request: Pick<QueryRequest, "kind" | "query">,
  targetService: string,
  replacementService = "checkout",
): string | null {
  if (!targetService || targetService === replacementService) return null

  if (request.kind === "records" && request.query.trim().startsWith("{")) {
    try {
      const parsed = JSON.parse(request.query) as {
        fixture?: string
        filters?: Record<string, unknown>
        parameters?: Record<string, number>
      }
      if (!parsed.filters || typeof parsed.filters.service !== "string") return null
      const nextFilters = { ...parsed.filters }
      delete nextFilters.service
      return JSON.stringify({
        ...parsed,
        filters: nextFilters,
      })
    } catch {
      return null
    }
  }

  const escapedTarget = targetService.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")
  const pattern = new RegExp(
    `((?:resource\\.)?service(?:\\.name)?\\s*=~?\\s*")${escapedTarget}(")`,
    "g",
  )
  const rewritten = request.query.replace(pattern, `$1${replacementService}$2`)
  return rewritten !== request.query ? rewritten : null
}

function classifyQuerySignal(
  query: string,
): "up" | "availability" | "error" | "latency" | "saturation" | "rate" {
  const q = query.trim().toLowerCase()
  if (/^up\b/.test(q)) return "up"
  if (q.startsWith("100 -") || q.includes("availability") || q.includes("success")) {
    return "availability"
  }
  if (q.includes("5..") || q.includes("error") || q.includes("fail") || q.includes("5xx") || q.includes("dlq")) {
    return "error"
  }
  if (
    q.includes("histogram_quantile") ||
    q.includes("duration") ||
    q.includes("latency") ||
    q.includes("ttft") ||
    q.includes("seconds")
  ) {
    return "latency"
  }
  if (
    q.includes("cpu") ||
    q.includes("memory") ||
    q.includes("mem") ||
    q.includes("disk") ||
    q.includes("saturation") ||
    q.includes("pool") ||
    q.includes("util")
  ) {
    return "saturation"
  }
  return "rate"
}

/**
 * Adapts a baseline fixture `QueryResult` (fetched via `rewriteQueryServiceFilter`) so its
 * series names, labels, trace services, and record rows accurately reflect `targetService`
 * with deterministic scaling derived from `PAPRIKA_SERVICE_TELEMETRY_PROFILES`.
 */
export function adaptResultForService(
  result: QueryResult,
  targetService: string,
  request: Pick<QueryRequest, "query" | "kind">,
  seed: number,
  baselineService = "checkout",
): QueryResult {
  const target = resolveServiceTelemetryProfile(targetService)
  const baseline = resolveServiceTelemetryProfile(baselineService)
  const signal = classifyQuerySignal(request.query)

  const scaleFactor =
    signal === "latency"
      ? target.p95LatencyMs / Math.max(1, baseline.p95LatencyMs)
      : signal === "error"
        ? target.errorRatePct / Math.max(0.05, baseline.errorRatePct)
        : signal === "saturation"
          ? target.saturationPct / Math.max(1, baseline.saturationPct)
          : signal === "rate"
            ? target.requestRate / Math.max(1, baseline.requestRate)
            : 1

  const adapted: QueryResult = { ...result }

  if (result.series) {
    adapted.series = result.series.map((series, sIdx) => {
      const nextLabels: Record<string, string> = { ...series.labels }
      if ("service" in nextLabels || nextLabels.service === baselineService) {
        nextLabels.service = targetService
      }
      if ("namespace" in nextLabels) {
        nextLabels.namespace = target.namespace
      }
      const nextName = series.name
        ? series.name.replace(new RegExp(baselineService, "gi"), targetService)
        : targetService
      const total = series.points.length
      const points = series.points.map((pt, idx) => {
        if (pt.value === null || !Number.isFinite(pt.value)) return pt
        const frac = total <= 1 ? 0 : idx / (total - 1)
        const inDegraded =
          target.degradedWindow !== undefined &&
          frac >= target.degradedWindow[0] &&
          frac <= target.degradedWindow[1]
        const jitter = 1 + seededWaveNoise(seed, `${targetService}:${sIdx}`, idx, 0.035)

        // Preserve SLO objective total/bad counters proportionally without distorting non-rate scales
        if (nextLabels.slo_part === "total") {
          return {
            timestamp: pt.timestamp,
            value: Number(Math.max(1, pt.value * (target.requestRate / baseline.requestRate) * jitter).toFixed(3)),
          }
        }
        if (nextLabels.slo_part === "bad") {
          const badScale =
            (target.requestRate / baseline.requestRate) *
            (target.errorRatePct / Math.max(0.05, baseline.errorRatePct))
          return {
            timestamp: pt.timestamp,
            value: Number(Math.max(0, pt.value * badScale * jitter).toFixed(3)),
          }
        }

        if (signal === "availability" || signal === "up") {
          return pt
        }
        let nextVal = pt.value * scaleFactor * jitter
        if (inDegraded && (signal === "latency" || signal === "error" || signal === "saturation")) {
          nextVal *= 1.22
        }
        if (signal === "saturation") {
          nextVal = Math.min(98.5, Math.max(4, nextVal))
        } else {
          nextVal = Math.max(0, nextVal)
        }
        return { timestamp: pt.timestamp, value: Number(nextVal.toFixed(4)) }
      })
      return {
        ...series,
        name: nextName,
        labels: nextLabels,
        points,
      }
    })
  }

  if (result.traces) {
    const rng = createRng(hashString(`${seed}:traces:${targetService}`))
    adapted.traces = result.traces.map((trace, idx) => {
      const scaledDuration = Math.max(
        12,
        Math.round(trace.durationMs * (target.p95LatencyMs / Math.max(1, baseline.p95LatencyMs)) * (0.85 + rng() * 0.35)),
      )
      return {
        ...trace,
        traceId: `${hashString(`${seed}:${targetService}:${idx}`).toString(16).padStart(8, "0")}${trace.traceId.slice(-8)}`,
        service: targetService,
        operation: target.operations[idx % target.operations.length] ?? trace.operation,
        durationMs: scaledDuration,
        status: target.errorRatePct >= 1.0 && idx % 3 === 0 ? "error" : trace.status,
      }
    })
  }

  if (result.records) {
    const serviceColIdx = result.records.columns.findIndex((c) => c.key === "service")
    const rows =
      serviceColIdx >= 0
        ? result.records.rows.slice(0, 14).map((row) => {
            const copy = [...row]
            copy[serviceColIdx] = targetService
            return copy
          })
        : result.records.rows
    adapted.records = {
      ...result.records,
      rows,
    }
  }

  return adapted
}

/**
 * Synthesizes rich, deterministic, service-calibrated telemetry for any `exampleQuery` or
 * `repositoryWorkspaceQuery` that returned empty for a scoped Paprika application.
 */
export function synthesizeServiceQueryFallback(
  request: QueryRequest,
  service: string,
  seed: number,
): QueryResult {
  const profile = resolveServiceTelemetryProfile(service)
  const rng = createRng(hashString(`${seed}:${request.providerId}:${service}:${request.query}`))

  if (request.kind === "traces") {
    const count = 6
    return {
      traces: Array.from({ length: count }, (_, idx) => {
        const isErr = profile.errorRatePct >= 1.0 ? idx % 2 === 0 : idx === 2
        const durationMs = Math.round(
          profile.p95LatencyMs * (isErr ? 2.4 + rng() * 1.4 : 0.65 + rng() * 0.9),
        )
        return {
          traceId: `${hashString(`${seed}:svc-trace:${service}:${idx}`).toString(16).padStart(8, "0")}${hashString(`${request.query}:${idx}`).toString(16).padStart(8, "0")}`,
          service,
          operation: profile.operations[idx % profile.operations.length],
          durationMs,
          startTime: Math.round((request.end - (idx + 1) * 18) * 1000),
          status: isErr ? "error" : "ok",
        }
      }),
    }
  }

  if (request.kind === "records") {
    const nowSec = request.end
    const rows = [
      [
        new Date((nowSec - 1800) * 1000).toISOString(),
        new Date((nowSec - 1200) * 1000).toISOString(),
        service,
        profile.degradedWindow ? "Latency & retry elevation" : "Canary verification check",
        profile.degradedWindow ? "warning" : "info",
        10,
        "Resolved",
        profile.degradedWindow ? "incident" : "release",
        profile.degradedWindow
          ? `Observed elevated P95 latency (${profile.p95LatencyMs}ms) on ${service}; autoscaler expanded replicas.`
          : `Progressive rollout for ${service} verified cleanly across all canary cohorts.`,
        "30m ago",
      ],
    ]
    return {
      records: {
        columns: [
          { key: "started", label: "Started", type: "timestamp" },
          { key: "ended", label: "Ended", type: "timestamp" },
          { key: "service", label: "Service", type: "string" },
          { key: "title", label: "Event", type: "string" },
          { key: "severity", label: "Severity", type: "string" },
          { key: "duration", label: "Duration", type: "number", unit: "min" },
          { key: "state", label: "State", type: "string" },
          { key: "kind", label: "Kind", type: "string" },
          { key: "detail", label: "What happened", type: "string" },
          { key: "when", label: "Started", type: "string" },
        ],
        rows,
      },
    }
  }

  const signal = classifyQuerySignal(request.query)
  const pointCount = 121
  const span = Math.max(60, request.end - request.start)
  const phase = (hashString(service) % 628) / 100

  const points = Array.from({ length: pointCount }, (_, i) => {
    const frac = i / (pointCount - 1)
    const timestamp = Math.round((request.start + span * frac) * 1000)

    if (signal === "up") {
      const inOutage =
        profile.outageWindow !== undefined &&
        frac >= profile.outageWindow[0] &&
        frac <= profile.outageWindow[1]
      return { timestamp, value: inOutage ? 0 : 1 }
    }

    const wave =
      1 +
      0.085 * Math.sin(i * 0.14 + phase) +
      0.04 * Math.cos(i * 0.55 + phase * 0.7)
    const noise = 1 + seededWaveNoise(seed, `${service}:${signal}`, i, 0.03)
    const inDegraded =
      profile.degradedWindow !== undefined &&
      frac >= profile.degradedWindow[0] &&
      frac <= profile.degradedWindow[1]
    const surge = inDegraded ? 1.28 : 1

    if (signal === "availability") {
      const errNow = profile.errorRatePct * wave * surge * noise
      const avail = Math.min(99.99, Math.max(85, 100 - errNow))
      return { timestamp, value: Number(avail.toFixed(3)) }
    }

    if (signal === "error") {
      const errNow = Math.max(0.01, profile.errorRatePct * wave * surge * noise)
      return { timestamp, value: Number(errNow.toFixed(3)) }
    }

    if (signal === "latency") {
      const latNow = Math.max(1, profile.p95LatencyMs * wave * surge * noise)
      return { timestamp, value: Number(latNow.toFixed(2)) }
    }

    if (signal === "saturation") {
      const satNow = Math.min(98.5, Math.max(5, profile.saturationPct * wave * (inDegraded ? 1.15 : 1) * noise))
      return { timestamp, value: Number(satNow.toFixed(2)) }
    }

    const rpsNow = Math.max(1, profile.requestRate * wave * (inDegraded ? 0.92 : 1) * noise)
    return { timestamp, value: Number(rpsNow.toFixed(2)) }
  })

  return {
    series: [
      {
        name: service,
        labels: {
          service,
          namespace: profile.namespace,
          job: "paprika-prod",
        },
        points,
      },
    ],
  }
}
