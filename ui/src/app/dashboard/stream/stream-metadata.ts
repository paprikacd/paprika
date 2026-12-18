import type { StreamRecord } from "@/gen/paprika/stream/v1/stream_pb"

export type MetadataTone = "neutral" | "info" | "healthy" | "warning" | "error" | "accent"

export interface InlineMetaBadge {
  key: string
  label: string
  tone: MetadataTone
  title?: string
}

export interface StructuredMetaField {
  key: string
  label: string
  value: string
  tone: MetadataTone
  filterToken?: string
}

export interface StructuredMetaGroup {
  id: string
  title: string
  fields: StructuredMetaField[]
}

export interface ParsedJSONEntry {
  key: string
  value: string
  tone: MetadataTone
}

export interface ExtractedRecordMetadata {
  cleanSummary: string
  inlineBadges: InlineMetaBadge[]
  groups: StructuredMetaGroup[]
  parsedJSONEntries: ParsedJSONEntry[] | null
  prettyJSON: string | null
  dashboardId: string
  httpStatus: number | null
  latencyMs: number | null
}

const metadataCache = new WeakMap<StreamRecord, ExtractedRecordMetadata>()

const ENVELOPE_JSON_KEYS = new Set([
  "ts",
  "time",
  "timestamp",
  "@timestamp",
  "level",
  "lvl",
  "severity",
  "msg",
  "message",
])

const KEY_ALIAS_MAP: Record<string, string> = {
  method: "http.method",
  http_method: "http.method",
  path: "http.path",
  route: "http.path",
  http_path: "http.path",
  status: "http.status",
  status_code: "http.status",
  http_status: "http.status",
  latency_ms: "latency_ms",
  duration_ms: "latency_ms",
  elapsed_ms: "latency_ms",
  span_id: "span_id",
  spanId: "span_id",
  request_id: "request_id",
  requestId: "request_id",
  req_id: "request_id",
  trace_id: "trace_id",
  traceId: "trace_id",
  version: "revision",
  release: "revision",
  track: "role",
  exitCode: "exit_code",
  err: "error",
}

const HTTP_KEYS = new Set(["http.method", "http.path", "http.status", "latency_ms", "upstream", "host"])
const K8S_KEYS = new Set([
  "phase",
  "health",
  "reason",
  "condition",
  "weight",
  "replicas",
  "ready_replicas",
  "restarts",
  "exit_code",
  "role",
  "revision",
  "image",
  "image_tag",
  "owner",
  "tier",
  "pod",
  "container",
])
const RUNTIME_KEYS = new Set([
  "db_pool",
  "pool_active",
  "max_conns",
  "active_conns",
  "waiting_conns",
  "component",
  "error",
])
const TRACE_KEYS = new Set(["trace_id", "span_id", "request_id", "dashboard_id", "alert_rule_id", "alert_id"])

function formatLatency(ms: number): string {
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)}s`
  if (Number.isInteger(ms)) return `${ms}ms`
  return `${ms.toFixed(1)}ms`
}

function parseLatencyValue(raw: string | undefined): number | null {
  if (!raw) return null
  const s = raw.trim().toLowerCase()
  if (s.endsWith("ms")) {
    const n = Number(s.slice(0, -2))
    return Number.isFinite(n) && n > 0 ? n : null
  }
  if (s.endsWith("s")) {
    const n = Number(s.slice(0, -1))
    return Number.isFinite(n) && n > 0 ? n * 1000 : null
  }
  const n = Number(s)
  return Number.isFinite(n) && n > 0 ? n : null
}

function formatScalar(val: unknown): string {
  if (typeof val === "string") return val.trim()
  if (typeof val === "number") return Number.isFinite(val) ? String(val) : ""
  if (typeof val === "boolean") return String(val)
  if (val && typeof val === "object") {
    try {
      return JSON.stringify(val)
    } catch {
      return ""
    }
  }
  return ""
}

function parseJSONObject(raw: string): Record<string, unknown> | null {
  const trimmed = raw.trim()
  if (!trimmed.startsWith("{") || !trimmed.endsWith("}")) return null
  try {
    const parsed: unknown = JSON.parse(trimmed)
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>
    }
  } catch {
    return null
  }
  return null
}

function httpStatusTone(code: number): MetadataTone {
  if (code >= 500) return "error"
  if (code >= 400) return "warning"
  if (code >= 200 && code < 300) return "healthy"
  return "info"
}

function latencyTone(ms: number): MetadataTone {
  if (ms >= 500) return "error"
  if (ms >= 200) return "warning"
  return "neutral"
}

function reasonTone(value: string): MetadataTone {
  const lower = value.toLowerCase()
  if (
    lower.includes("oom") ||
    lower.includes("crash") ||
    lower.includes("fail") ||
    lower.includes("error") ||
    lower.includes("degraded") ||
    lower.includes("exhausted") ||
    lower.includes("unhealthy") ||
    lower.includes("rollback")
  ) {
    return "error"
  }
  if (lower.includes("pause") || lower.includes("warn") || lower.includes("backoff") || lower.includes("pending") || lower.includes("retry")) {
    return "warning"
  }
  if (lower.includes("healthy") || lower.includes("ok") || lower.includes("ready") || lower.includes("synced")) {
    return "healthy"
  }
  return "info"
}

function prettyFieldLabel(key: string): string {
  switch (key) {
    case "http.method":
      return "Method"
    case "http.path":
      return "Path"
    case "http.status":
      return "HTTP Status"
    case "latency_ms":
      return "Latency"
    case "trace_id":
      return "Trace ID"
    case "span_id":
      return "Span ID"
    case "request_id":
      return "Request ID"
    case "image_tag":
      return "Image Tag"
    case "db_pool":
      return "DB Pool"
    case "pool_active":
      return "Pool Active"
    case "max_conns":
      return "Max Conns"
    case "active_conns":
      return "Active Conns"
    case "waiting_conns":
      return "Waiting"
    case "exit_code":
      return "Exit Code"
    case "dashboard_id":
      return "Dashboard"
    case "alert_rule_id":
      return "Alert Rule"
    default:
      return key.replace(/[._]/g, " ")
  }
}

function toneForField(key: string, value: string): MetadataTone {
  if (key === "http.status") {
    const code = Number(value)
    return Number.isFinite(code) ? httpStatusTone(code) : "neutral"
  }
  if (key === "latency_ms") {
    const ms = parseLatencyValue(value)
    return ms !== null ? latencyTone(ms) : "neutral"
  }
  if (key === "reason" || key === "phase" || key === "health" || key === "db_pool" || key === "condition" || key === "error") {
    return reasonTone(value)
  }
  if (key === "role") {
    return value.toLowerCase() === "canary" ? "accent" : "info"
  }
  if (key === "revision" || key === "image_tag") {
    return "info"
  }
  if (key === "exit_code" && value !== "0") {
    return "error"
  }
  return "neutral"
}

function buildFilterToken(key: string, value: string): string | undefined {
  if (!value || value.length > 64 || /\s/.test(value)) return undefined
  return `${key}:${value}`
}

export function extractRecordMetadata(record: StreamRecord): ExtractedRecordMetadata {
  const cached = metadataCache.get(record)
  if (cached) return cached

  const merged = new Map<string, string>()
  for (const [k, v] of Object.entries(record.labels ?? {})) {
    const canon = KEY_ALIAS_MAP[k] ?? k
    const clean = v.trim()
    if (clean && !merged.has(canon)) {
      merged.set(canon, clean)
    }
  }

  const bodyObj = parseJSONObject(record.body || "") ?? parseJSONObject(record.summary || "")
  let parsedJSONEntries: ParsedJSONEntry[] | null = null
  let prettyJSON: string | null = null
  if (bodyObj) {
    prettyJSON = JSON.stringify(bodyObj, null, 2)
    parsedJSONEntries = []
    for (const [rawKey, rawVal] of Object.entries(bodyObj)) {
      const val = formatScalar(rawVal)
      if (!val) continue
      const canon = KEY_ALIAS_MAP[rawKey] ?? rawKey
      parsedJSONEntries.push({
        key: rawKey,
        value: val,
        tone: toneForField(canon, val),
      })
      if (!ENVELOPE_JSON_KEYS.has(rawKey) && !merged.has(canon) && val.length <= 96) {
        merged.set(canon, val)
      }
    }
  }

  if (record.traceId && !merged.has("trace_id")) {
    merged.set("trace_id", record.traceId)
  }
  let latencyMs: number | null = record.spanDurationMs > 0 ? record.spanDurationMs : parseLatencyValue(merged.get("latency_ms"))
  if (latencyMs !== null && !merged.has("latency_ms")) {
    merged.set("latency_ms", formatLatency(latencyMs))
  } else if (latencyMs === null && merged.has("latency_ms")) {
    latencyMs = parseLatencyValue(merged.get("latency_ms"))
  }

  const rawStatus = merged.get("http.status")
  const parsedStatus = rawStatus ? Number(rawStatus) : NaN
  const httpStatus = Number.isInteger(parsedStatus) && parsedStatus >= 100 && parsedStatus <= 599 ? parsedStatus : null

  let cleanSummary = (record.summary || record.body || "").trim()
  if (bodyObj && (cleanSummary === "" || cleanSummary.startsWith("{"))) {
    const msgVal = formatScalar(bodyObj.msg ?? bodyObj.message ?? bodyObj.error ?? bodyObj.err)
    if (msgVal) {
      cleanSummary = msgVal
    }
  }

  // Build up to 4 high-signal inline micro-badges for the collapsed row.
  const inlineBadges: InlineMetaBadge[] = []
  const method = merged.get("http.method")
  const path = merged.get("http.path")
  if (httpStatus !== null || (method && path)) {
    const parts: string[] = []
    if (httpStatus !== null) parts.push(String(httpStatus))
    if (method) parts.push(method)
    if (path) parts.push(path.length > 26 ? `${path.slice(0, 25)}…` : path)
    inlineBadges.push({
      key: "http",
      label: parts.join(" "),
      tone: httpStatus !== null ? httpStatusTone(httpStatus) : "info",
      title: `HTTP ${parts.join(" ")}`,
    })
  }
  if (latencyMs !== null) {
    inlineBadges.push({
      key: "latency",
      label: formatLatency(latencyMs),
      tone: latencyTone(latencyMs),
      title: `Duration: ${latencyMs.toFixed(1)}ms`,
    })
  }
  const reason = merged.get("reason")
  const phase = merged.get("phase")
  const weight = merged.get("weight")
  if (reason) {
    inlineBadges.push({
      key: "reason",
      label: reason,
      tone: reasonTone(reason),
      title: `Reason: ${reason}`,
    })
  } else if (phase) {
    inlineBadges.push({
      key: "phase",
      label: weight ? `${phase} ${weight}` : phase,
      tone: reasonTone(phase),
      title: `Phase: ${phase}`,
    })
  }
  if (record.metric?.metricName && inlineBadges.length < 4) {
    const z = record.metric.zScore
    const zSuffix = Math.abs(z) >= 2 ? ` (${z > 0 ? "+" : ""}${z.toFixed(1)}σ)` : ""
    inlineBadges.push({
      key: "metric",
      label: `${record.metric.metricName} ${record.metric.value.toFixed(2)}${record.metric.unit}${zSuffix}`,
      tone: Math.abs(z) >= 3 ? "error" : Math.abs(z) >= 2 ? "warning" : "info",
    })
  }
  const role = merged.get("role")
  const rev = merged.get("revision") ?? merged.get("image_tag")
  if ((role || rev) && inlineBadges.length < 4) {
    inlineBadges.push({
      key: "release",
      label: [role, rev].filter(Boolean).join(" · "),
      tone: role?.toLowerCase() === "canary" ? "accent" : "info",
    })
  }
  const pool = merged.get("pool_active") ?? merged.get("db_pool")
  if (pool && inlineBadges.length < 4) {
    inlineBadges.push({
      key: "pool",
      label: `pool ${pool}`,
      tone: reasonTone(pool),
    })
  }
  const traceId = merged.get("trace_id")
  if (traceId && inlineBadges.length < 4) {
    inlineBadges.push({
      key: "trace",
      label: `trace ${traceId.slice(0, 8)}`,
      tone: "neutral",
      title: `Trace ID: ${traceId}`,
    })
  }

  // Categorize all extracted fields into clean groups for the expanded inspector.
  const httpFields: StructuredMetaField[] = []
  const k8sFields: StructuredMetaField[] = []
  const runtimeFields: StructuredMetaField[] = []
  const traceFields: StructuredMetaField[] = []
  const extraFields: StructuredMetaField[] = []

  const sortedEntries = [...merged.entries()].sort(([a], [b]) => a.localeCompare(b))
  for (const [key, value] of sortedEntries) {
    const field: StructuredMetaField = {
      key,
      label: prettyFieldLabel(key),
      value,
      tone: toneForField(key, value),
      filterToken: buildFilterToken(key, value),
    }
    if (HTTP_KEYS.has(key)) httpFields.push(field)
    else if (K8S_KEYS.has(key)) k8sFields.push(field)
    else if (RUNTIME_KEYS.has(key)) runtimeFields.push(field)
    else if (TRACE_KEYS.has(key)) traceFields.push(field)
    else extraFields.push(field)
  }

  const groups: StructuredMetaGroup[] = []
  if (httpFields.length > 0) groups.push({ id: "http", title: "HTTP & Network", fields: httpFields })
  if (k8sFields.length > 0) groups.push({ id: "k8s", title: "Kubernetes & Rollout", fields: k8sFields })
  if (runtimeFields.length > 0) groups.push({ id: "runtime", title: "Runtime & Pools", fields: runtimeFields })
  if (traceFields.length > 0) groups.push({ id: "trace", title: "Tracing & Correlation", fields: traceFields })
  if (extraFields.length > 0) groups.push({ id: "extra", title: "Attributes", fields: extraFields })

  const result: ExtractedRecordMetadata = {
    cleanSummary,
    inlineBadges: inlineBadges.slice(0, 4),
    groups,
    parsedJSONEntries,
    prettyJSON,
    dashboardId: merged.get("dashboard_id") ?? "",
    httpStatus,
    latencyMs,
  }
  metadataCache.set(record, result)
  return result
}
