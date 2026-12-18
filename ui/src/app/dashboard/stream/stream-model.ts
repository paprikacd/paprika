import {
  AnomalyStatus,
  DrilldownKind,
  FocusTier,
  StreamSeverity,
  StreamSignalKind,
  StreamWireEncoding,
  type AnomalyEvent,
  type FocusTarget,
  type HorizonStats,
  type StreamEntity,
  type StreamRecord,
} from "@/gen/paprika/stream/v1/stream_pb"
import type { StreamStatus } from "@/lib/resilient-stream"
import type { StatusTone } from "@/lib/status-tone"

export type SignalFilterKey =
  | "all"
  | "anomaly"
  | "k8s"
  | "log"
  | "metric"
  | "trace"
  | "alert"
  | "rollout"

export interface StreamViewFilters {
  cluster: string
  namespace: string
  kind?: string
  signal: SignalFilterKey
  minSeverity: StreamSeverity
  entityKey: string
  search: string
}

export interface CompiledStreamViewFilters {
  cluster: string
  namespace: string
  kind: string
  apiVersion: string
  signal: SignalFilterKey
  minSeverity: StreamSeverity
  entityKey: string
  needle: string
  useNeedle: boolean
}

export function parseKindFilterValue(raw?: string): { kind: string; apiVersion: string } {
  const clean = (raw ?? "").trim()
  if (!clean) return { kind: "", apiVersion: "" }
  const at = clean.indexOf("@")
  if (at >= 0) {
    return {
      kind: clean.slice(0, at).trim(),
      apiVersion: clean.slice(at + 1).trim(),
    }
  }
  return { kind: clean, apiVersion: "" }
}

export function buildServerSearchWithAPIVersion(search: string, apiVersion: string): string {
  const trimmed = search.trim()
  const av = apiVersion.trim()
  if (!av) return trimmed
  if (/\b(?:api_version|apiversion):/i.test(trimmed)) return trimmed
  return trimmed ? `${trimmed} api_version:${av}` : `api_version:${av}`
}

const recordSearchCache = new WeakMap<StreamRecord, string>()
const anomalySearchCache = new WeakMap<AnomalyEvent, string>()

export function compileStreamViewFilters(filters: StreamViewFilters): CompiledStreamViewFilters {
  const needle = filters.search.trim().toLowerCase()
  const parsedKind = parseKindFilterValue(filters.kind)
  return {
    cluster: filters.cluster,
    namespace: filters.namespace,
    kind: parsedKind.kind.toLowerCase(),
    apiVersion: parsedKind.apiVersion.toLowerCase(),
    signal: filters.signal,
    minSeverity: filters.minSeverity,
    entityKey: filters.entityKey,
    needle,
    useNeedle: needle.length > 0 && !hasQueryDSLOperators(needle),
  }
}

function getRecordSearchHaystack(record: StreamRecord): string {
  const cached = recordSearchCache.get(record)
  if (cached !== undefined) return cached
  let out = ""
  const append = (s?: string) => {
    if (s) out = out ? `${out} ${s}` : s
  }
  append(record.summary)
  append(record.body)
  append(record.source)
  append(record.traceId)
  if (record.entity) {
    append(record.entity.cluster)
    append(record.entity.namespace)
    append(record.entity.application)
    append(record.entity.pod)
    append(record.entity.kind)
    append(record.entity.apiVersion)
    append(record.entity.name)
  }
  if (record.metric) {
    append(record.metric.metricName)
  }
  if (record.labels) {
    for (const k in record.labels) {
      append(k)
      append(record.labels[k])
    }
  }
  const lower = out.toLowerCase()
  recordSearchCache.set(record, lower)
  return lower
}

function getAnomalySearchHaystack(anomaly: AnomalyEvent): string {
  const cached = anomalySearchCache.get(anomaly)
  if (cached !== undefined) return cached
  let out = ""
  const append = (s?: string) => {
    if (s) out = out ? `${out} ${s}` : s
  }
  append(anomaly.title)
  append(anomaly.summary)
  append(anomaly.detector)
  append(anomaly.causalityHint)
  if (anomaly.entity) {
    append(anomaly.entity.cluster)
    append(anomaly.entity.namespace)
    append(anomaly.entity.application)
    append(anomaly.entity.pod)
  }
  if (anomaly.metadata) {
    for (const k in anomaly.metadata) {
      append(k)
      append(anomaly.metadata[k])
    }
  }
  const lower = out.toLowerCase()
  anomalySearchCache.set(anomaly, lower)
  return lower
}

export interface StreamServerFilter {
  cluster: string
  namespace: string
  kind?: string
  signal: SignalFilterKey
  minSeverity: StreamSeverity
  search: string
}

export const QUICK_QUERY_CHIPS: readonly {
  token: string
  label: string
  title: string
}[] = [
  { token: "-ns:kube-system", label: "-kube-system", title: "Exclude kube-system namespace in Query Horizon" },
  { token: "wire:proto", label: "wire:proto", title: "Only built-in Kubernetes Protobuf resources & events" },
  { token: "wire:crd-meta", label: "wire:crd-meta", title: "Only Tier-1 CRD PartialObjectMetadata protobuf watches" },
  { token: "wire:crd-full", label: "wire:crd-full", title: "Only Tier-2 hot CRD full JSON promotions" },
  { token: "kind:Pod", label: "kind:Pod", title: "Only Pod events and resource transitions" },
  { token: "reason:OOMKilled", label: "OOMKilled", title: "Only OOMKilled events and anomalies" },
]

export function signalFilterToProtoSignals(signal: SignalFilterKey): StreamSignalKind[] {
  switch (signal) {
    case "all":
      return []
    case "anomaly":
      return [StreamSignalKind.ANOMALY]
    case "k8s":
      return [StreamSignalKind.K8S_EVENT, StreamSignalKind.K8S_RESOURCE]
    case "log":
      return [StreamSignalKind.LOG]
    case "metric":
      return [StreamSignalKind.METRIC]
    case "trace":
      return [StreamSignalKind.TRACE]
    case "alert":
      return [StreamSignalKind.ALERT]
    case "rollout":
      return [StreamSignalKind.ROLLOUT]
  }
}

export function hasQueryDSLOperators(search: string): boolean {
  const trimmed = search.trim()
  if (!trimmed) return false
  return /(?:^|\s)-?[a-z_]+(?::|>=|<=|>)/.test(trimmed) || /(?:^|\s)-\S/.test(trimmed)
}

export function toggleQueryToken(current: string, token: string): string {
  const tokens = current.trim() ? current.trim().split(/\s+/) : []
  const idx = tokens.findIndex((t) => t.toLowerCase() === token.toLowerCase())
  if (idx >= 0) {
    tokens.splice(idx, 1)
    return tokens.join(" ")
  }
  return [...tokens, token].join(" ")
}

export function queryContainsToken(current: string, token: string): boolean {
  if (!current.trim()) return false
  return current
    .trim()
    .split(/\s+/)
    .some((t) => t.toLowerCase() === token.toLowerCase())
}

export const SIGNAL_FILTER_OPTIONS: readonly {
  key: SignalFilterKey
  label: string
}[] = [
  { key: "all", label: "All" },
  { key: "anomaly", label: "Anomalies" },
  { key: "k8s", label: "K8s" },
  { key: "log", label: "Logs" },
  { key: "metric", label: "Metrics" },
  { key: "trace", label: "Traces" },
  { key: "alert", label: "Alerts" },
  { key: "rollout", label: "Rollouts" },
]

export const HORIZON_WINDOW_PRESETS: readonly {
  seconds: number
  label: string
}[] = [
  { seconds: 300, label: "5m" },
  { seconds: 900, label: "15m" },
  { seconds: 1800, label: "30m" },
]

export function connectionTone(status: StreamStatus): StatusTone {
  switch (status) {
    case "live":
      return "healthy"
    case "connecting":
    case "reconnecting":
      return "progressing"
    case "paused":
      return "degraded"
    case "failed":
    case "unsupported":
      return "failed"
    default:
      return "pending"
  }
}

export function connectionLabel(status: StreamStatus, userPaused: boolean): string {
  if (userPaused) return "PAUSED"
  switch (status) {
    case "live":
      return "LIVE"
    case "connecting":
      return "CONNECTING"
    case "reconnecting":
      return "RECONNECTING"
    case "paused":
      return "PAUSED"
    case "failed":
      return "DISCONNECTED"
    case "unsupported":
      return "UNAVAILABLE"
    default:
      return "IDLE"
  }
}

export function severityTone(severity: StreamSeverity): StatusTone {
  switch (severity) {
    case StreamSeverity.CRITICAL:
    case StreamSeverity.ERROR:
      return "failed"
    case StreamSeverity.WARNING:
      return "degraded"
    case StreamSeverity.INFO:
      return "healthy"
    default:
      return "unknown"
  }
}

export function severityLabel(severity: StreamSeverity): string {
  switch (severity) {
    case StreamSeverity.CRITICAL:
      return "Critical"
    case StreamSeverity.ERROR:
      return "Error"
    case StreamSeverity.WARNING:
      return "Warning"
    case StreamSeverity.INFO:
      return "Info"
    default:
      return "Unknown"
  }
}

export function anomalyStatusTone(status: AnomalyStatus, severity: StreamSeverity): StatusTone {
  switch (status) {
    case AnomalyStatus.RESOLVED:
      return "healthy"
    case AnomalyStatus.ACKNOWLEDGED:
      return "pending"
    case AnomalyStatus.MITIGATING:
      return "progressing"
    case AnomalyStatus.ESCALATING:
      return "failed"
    default:
      return severityTone(severity)
  }
}

export function anomalyStatusLabel(status: AnomalyStatus): string {
  switch (status) {
    case AnomalyStatus.ACTIVE:
      return "Active"
    case AnomalyStatus.ESCALATING:
      return "Escalating"
    case AnomalyStatus.MITIGATING:
      return "Mitigating"
    case AnomalyStatus.ACKNOWLEDGED:
      return "Ack"
    case AnomalyStatus.RESOLVED:
      return "Resolved"
    default:
      return "Active"
  }
}

export function focusTierTone(tier: FocusTier): StatusTone {
  switch (tier) {
    case FocusTier.PINNED:
    case FocusTier.HOT:
      return "failed"
    case FocusTier.WARM:
      return "degraded"
    default:
      return "pending"
  }
}

export function focusTierLabel(tier: FocusTier): string {
  switch (tier) {
    case FocusTier.PINNED:
      return "Pinned"
    case FocusTier.HOT:
      return "Hot"
    case FocusTier.WARM:
      return "Warm"
    default:
      return "Cool"
  }
}

export function signalShortLabel(signal: StreamSignalKind): string {
  switch (signal) {
    case StreamSignalKind.K8S_EVENT:
      return "K8S EVT"
    case StreamSignalKind.K8S_RESOURCE:
      return "K8S RES"
    case StreamSignalKind.LOG:
      return "LOG"
    case StreamSignalKind.METRIC:
      return "METRIC"
    case StreamSignalKind.TRACE:
      return "TRACE"
    case StreamSignalKind.ALERT:
      return "ALERT"
    case StreamSignalKind.ROLLOUT:
      return "ROLLOUT"
    case StreamSignalKind.ANOMALY:
      return "ANOMALY"
    default:
      return "SIGNAL"
  }
}

const WIRE_TAG_PROTO = Object.freeze({
  short: "proto",
  title: "Built-in Kubernetes resource watched over application/vnd.kubernetes.protobuf",
})
const WIRE_TAG_CRD_META = Object.freeze({
  short: "crd-meta",
  title: "CRD watched cheaply via meta.k8s.io/v1 PartialObjectMetadata over protobuf",
})
const WIRE_TAG_CRD_FULL = Object.freeze({
  short: "crd-full",
  title: "Hot CRD promoted on demand to full dynamic JSON inspection",
})
const WIRE_TAG_TELEMETRY = Object.freeze({
  short: "telemetry",
  title: "Adaptive telemetry poller (Prometheus / Tempo / Insights Alerts)",
})
const WIRE_TAG_DERIVED = Object.freeze({
  short: "derived",
  title: "Online stream anomaly detector / multi-signal correlator",
})
const WIRE_TAG_RAW = Object.freeze({ short: "raw", title: "Stream event" })

export function wireEncodingTag(wire: StreamWireEncoding): {
  readonly short: string
  readonly title: string
} {
  switch (wire) {
    case StreamWireEncoding.K8S_PROTOBUF:
      return WIRE_TAG_PROTO
    case StreamWireEncoding.CRD_METADATA_PROTOBUF:
      return WIRE_TAG_CRD_META
    case StreamWireEncoding.CRD_FULL_JSON:
      return WIRE_TAG_CRD_FULL
    case StreamWireEncoding.TELEMETRY:
      return WIRE_TAG_TELEMETRY
    case StreamWireEncoding.DERIVED:
      return WIRE_TAG_DERIVED
    default:
      return WIRE_TAG_RAW
  }
}

export function drilldownKindLabel(kind: DrilldownKind): string {
  switch (kind) {
    case DrilldownKind.DASHBOARD:
      return "Dashboard"
    case DrilldownKind.APPLICATION:
      return "App health"
    case DrilldownKind.LOGS:
      return "Logs"
    case DrilldownKind.ALERTS:
      return "Alerts"
    case DrilldownKind.EVENTS:
      return "Events"
    case DrilldownKind.ROLLOUT:
      return "Rollouts"
    case DrilldownKind.CLUSTER:
      return "Cluster"
    case DrilldownKind.TRACE:
      return "Trace"
    default:
      return "Inspect"
  }
}

/** Only allow same-origin console routes so drilldowns never leave Paprika unexpectedly. */
export function safeDrilldownHref(href: string): string | null {
  const trimmed = href.trim()
  if (!trimmed.startsWith("/dashboard/")) return null
  if (trimmed.startsWith("//") || trimmed.includes("\\")) return null
  return trimmed
}

export function entityFocusKey(entity?: StreamEntity): string {
  if (!entity) return ""
  const cluster = entity.cluster || "in-cluster"
  const app = entity.application || entity.name || entity.pod || ""
  if (!entity.namespace && !app) return cluster
  return `${cluster}/${entity.namespace}/${app}`
}

export function entityDisplayLabel(entity?: StreamEntity): string {
  if (!entity) return "cluster"
  const subject = entity.application || entity.name || entity.pod || entity.cluster
  if (entity.namespace && subject && subject !== entity.namespace) {
    return `${entity.namespace}/${subject}`
  }
  return subject || "cluster"
}

export function focusTargetLabel(target: FocusTarget): string {
  const subject = target.application || target.cluster || target.key
  if (target.namespace && subject && subject !== target.namespace) {
    return `${target.namespace}/${subject}`
  }
  return subject
}

export function matchesSignalFilter(signal: StreamSignalKind, filter: SignalFilterKey): boolean {
  switch (filter) {
    case "all":
      return true
    case "anomaly":
      return signal === StreamSignalKind.ANOMALY
    case "k8s":
      return signal === StreamSignalKind.K8S_EVENT || signal === StreamSignalKind.K8S_RESOURCE
    case "log":
      return signal === StreamSignalKind.LOG
    case "metric":
      return signal === StreamSignalKind.METRIC
    case "trace":
      return signal === StreamSignalKind.TRACE
    case "alert":
      return signal === StreamSignalKind.ALERT
    case "rollout":
      return signal === StreamSignalKind.ROLLOUT
  }
}

export function matchesCompiledRecordFilters(
  record: StreamRecord,
  filters: CompiledStreamViewFilters,
): boolean {
  if (!matchesSignalFilter(record.signal, filters.signal)) return false
  if (filters.minSeverity !== StreamSeverity.UNSPECIFIED && record.severity < filters.minSeverity) {
    return false
  }
  if (filters.cluster && (record.entity?.cluster || "in-cluster") !== filters.cluster) {
    return false
  }
  if (filters.namespace && (record.entity?.namespace ?? "") !== filters.namespace) {
    return false
  }
  if (filters.kind && (record.entity?.kind ?? "").toLowerCase() !== filters.kind) {
    return false
  }
  if (filters.apiVersion && (record.entity?.apiVersion ?? "").toLowerCase() !== filters.apiVersion) {
    return false
  }
  if (filters.entityKey) {
    const key = entityFocusKey(record.entity)
    const app = record.entity?.application ?? ""
    const nsApp = record.entity?.namespace && app ? `${record.entity.namespace}/${app}` : app
    if (key !== filters.entityKey && nsApp !== filters.entityKey && app !== filters.entityKey) {
      return false
    }
  }
  if (!filters.useNeedle) return true
  return getRecordSearchHaystack(record).includes(filters.needle)
}

export function matchesRecordFilters(record: StreamRecord, filters: StreamViewFilters): boolean {
  return matchesCompiledRecordFilters(record, compileStreamViewFilters(filters))
}

export function matchesCompiledAnomalyFilters(
  anomaly: AnomalyEvent,
  filters: CompiledStreamViewFilters,
  showResolved: boolean,
): boolean {
  if (!showResolved && anomaly.status === AnomalyStatus.RESOLVED) return false
  if (filters.minSeverity !== StreamSeverity.UNSPECIFIED && anomaly.severity < filters.minSeverity) {
    return false
  }
  if (filters.cluster && (anomaly.entity?.cluster || "in-cluster") !== filters.cluster) {
    return false
  }
  if (filters.namespace && (anomaly.entity?.namespace ?? "") !== filters.namespace) {
    return false
  }
  if (filters.kind && (anomaly.entity?.kind ?? "").toLowerCase() !== filters.kind) {
    return false
  }
  if (filters.apiVersion && (anomaly.entity?.apiVersion ?? "").toLowerCase() !== filters.apiVersion) {
    return false
  }
  if (filters.entityKey) {
    const key = entityFocusKey(anomaly.entity)
    const app = anomaly.entity?.application ?? ""
    const nsApp = anomaly.entity?.namespace && app ? `${anomaly.entity.namespace}/${app}` : app
    if (key !== filters.entityKey && nsApp !== filters.entityKey && app !== filters.entityKey) {
      return false
    }
  }
  if (!filters.useNeedle) return true
  return getAnomalySearchHaystack(anomaly).includes(filters.needle)
}

export function matchesAnomalyFilters(
  anomaly: AnomalyEvent,
  filters: StreamViewFilters,
  showResolved: boolean,
): boolean {
  return matchesCompiledAnomalyFilters(anomaly, compileStreamViewFilters(filters), showResolved)
}

export function sortAnomalies(items: readonly AnomalyEvent[]): AnomalyEvent[] {
  return [...items].sort((a, b) => {
    const aResolved = a.status === AnomalyStatus.RESOLVED ? 1 : 0
    const bResolved = b.status === AnomalyStatus.RESOLVED ? 1 : 0
    if (aResolved !== bResolved) return aResolved - bResolved
    if (a.severity !== b.severity) return b.severity - a.severity
    if (a.lastSeenMs !== b.lastSeenMs) return a.lastSeenMs > b.lastSeenMs ? -1 : 1
    return a.id.localeCompare(b.id)
  })
}

const PAD2: readonly string[] = Array.from({ length: 60 }, (_, i) =>
  i < 10 ? `0${i}` : `${i}`,
)

export function formatClockMs(ms: bigint | number): string {
  const n = typeof ms === "bigint" ? Number(ms) : ms
  if (!Number.isFinite(n) || n <= 0) return "--:--:--"
  const d = new Date(n)
  const msec = d.getMilliseconds()
  const frac = msec < 10 ? `00${msec}` : msec < 100 ? `0${msec}` : `${msec}`
  return `${PAD2[d.getHours()]}:${PAD2[d.getMinutes()]}:${PAD2[d.getSeconds()]}.${frac}`
}

export interface RecordDisplayMeta {
  readonly clock: string
  readonly entityLabel: string
  readonly entityKey: string
}

const recordDisplayCache = new WeakMap<StreamRecord, RecordDisplayMeta>()

export function getRecordDisplayMeta(record: StreamRecord): RecordDisplayMeta {
  let cached = recordDisplayCache.get(record)
  if (!cached) {
    cached = {
      clock: formatClockMs(record.timestampMs),
      entityLabel: entityDisplayLabel(record.entity),
      entityKey: entityFocusKey(record.entity),
    }
    recordDisplayCache.set(record, cached)
  }
  return cached
}

export function formatRelativeAge(ms: bigint | number, nowMs: number): string {
  const n = typeof ms === "bigint" ? Number(ms) : ms
  if (!Number.isFinite(n) || n <= 0 || nowMs <= 0) return ""
  const deltaSec = Math.max(0, Math.round((nowMs - n) / 1000))
  if (deltaSec < 5) return "just now"
  if (deltaSec < 60) return `${deltaSec}s ago`
  const min = Math.floor(deltaSec / 60)
  if (min < 60) return `${min}m ago`
  const hr = Math.floor(min / 60)
  return `${hr}h ${min % 60}m ago`
}

export function formatBytes(bytes: bigint | number): string {
  const n = typeof bytes === "bigint" ? Number(bytes) : bytes
  if (!Number.isFinite(n) || n <= 0) return "0 B"
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KiB`
  return `${(n / (1024 * 1024)).toFixed(2)} MiB`
}

export function formatWindowSeconds(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return "—"
  if (seconds < 60) return `${seconds}s`
  const m = Math.floor(seconds / 60)
  const s = seconds % 60
  return s === 0 ? `${m}m` : `${m}m ${s}s`
}

export function horizonPressurePct(horizon?: HorizonStats): number {
  if (!horizon) return 0
  if (horizon.memoryPressureRatio > 0) {
    return Math.min(100, Math.max(0, Math.round(horizon.memoryPressureRatio * 100)))
  }
  const max = Number(horizon.maxBytes)
  const used = Number(horizon.usedBytes)
  if (max <= 0 || used <= 0) return 0
  return Math.min(100, Math.max(0, Math.round((used / max) * 100)))
}

export function pressureTone(pct: number): StatusTone {
  if (pct >= 85) return "failed"
  if (pct >= 65) return "degraded"
  return "healthy"
}

export interface RecordingTriggerDraft {
  id?: string
  name: string
  description: string
  expression: string
  enabled: boolean
  cluster: string
  namespace: string
  application: string
  severity: StreamSeverity
  preWindowSeconds: number
  postWindowSeconds: number
  cooldownSeconds: number
  sealImmediately: boolean
}

export const EMPTY_RECORDING_TRIGGER_DRAFT: RecordingTriggerDraft = {
  name: "",
  description: "",
  expression: "",
  enabled: true,
  cluster: "",
  namespace: "",
  application: "",
  severity: StreamSeverity.UNSPECIFIED,
  preWindowSeconds: 120,
  postWindowSeconds: 60,
  cooldownSeconds: 60,
  sealImmediately: false,
}

function signalNameForCEL(sig: number): string {
  switch (sig) {
    case 1:
      return "k8s_event"
    case 2:
      return "k8s_resource"
    case 3:
      return "log"
    case 4:
      return "metric"
    case 5:
      return "trace"
    case 6:
      return "alert"
    case 7:
      return "rollout"
    case 8:
      return "anomaly"
    default:
      return ""
  }
}

function escapeCELString(value: string): string {
  return value.replaceAll("\\", "\\\\").replaceAll('"', '\\"')
}

export interface TriggerWatchedKind {
  kind: string
  apiVersion?: string
}

const CEL_KIND_EQ_RE = /\bkind\s*==\s*["']([^"']+)["']/g
const CEL_API_VER_EQ_RE = /\bapi_version\s*==\s*["']([^"']+)["']/

/**
 * Extracts Kubernetes Kind / CRD targets referenced in a CEL recording trigger
 * expression so the console can display live CRD watch badges on trigger cards.
 */
export function extractTriggerWatchedKinds(expression: string): TriggerWatchedKind[] {
  if (!expression) return []
  const apiVerMatch = CEL_API_VER_EQ_RE.exec(expression)
  const apiVersion = apiVerMatch?.[1] || undefined
  const seen = new Set<string>()
  const out: TriggerWatchedKind[] = []
  for (const m of expression.matchAll(CEL_KIND_EQ_RE)) {
    const kind = m[1]?.trim()
    if (!kind) continue
    const key = `${kind.toLowerCase()}|${(apiVersion ?? "").toLowerCase()}`
    if (seen.has(key)) continue
    seen.add(key)
    out.push({ kind, apiVersion })
  }
  return out
}

export function buildCRDTriggerDraft(
  kind: string,
  apiVersion?: string,
  scope?: { cluster?: string; namespace?: string },
): RecordingTriggerDraft {
  const parts = [`kind == "${escapeCELString(kind)}"`]
  if (apiVersion) {
    parts.push(`api_version == "${escapeCELString(apiVersion)}"`)
  }
  parts.push("severity_level >= 2")
  return {
    ...EMPTY_RECORDING_TRIGGER_DRAFT,
    name: apiVersion ? `Watch ${kind} (${apiVersion})` : `Watch ${kind} changes`,
    description: `Dynamically watch ${kind}${apiVersion ? ` (${apiVersion})` : ""} objects across clusters and record warnings/failures.`,
    expression: parts.join(" && "),
    cluster: scope?.cluster ?? "",
    namespace: scope?.namespace ?? "",
    severity: StreamSeverity.WARNING,
  }
}

export function buildTriggerDraftFromRecord(record: StreamRecord): RecordingTriggerDraft {
  const sig = signalNameForCEL(record.signal)
  const parts: string[] = []
  if (sig) parts.push(`signal == "${sig}"`)
  if (record.severity >= StreamSeverity.WARNING) {
    parts.push(`severity_level >= ${Number(record.severity)}`)
  }
  if (record.metric?.metricName) {
    const threshold = Math.max(1, Math.floor(record.metric.value * 0.8))
    parts.push(
      `metric.name == "${escapeCELString(record.metric.metricName)}" && metric.value >= ${threshold}.0`,
    )
  } else if (record.spanDurationMs >= 100) {
    const threshold = Math.max(100, Math.floor(record.spanDurationMs * 0.8))
    parts.push(`span_duration_ms >= ${threshold}.0`)
  } else if (record.labels?.reason) {
    parts.push(`reason == "${escapeCELString(record.labels.reason)}"`)
  }

  const app = record.entity?.application || record.entity?.name || ""
  const ns = record.entity?.namespace || ""
  return {
    ...EMPTY_RECORDING_TRIGGER_DRAFT,
    name: app ? `Capture ${app} ${sig || "signal"}` : `Capture ${sig || "stream"} criteria`,
    description: record.summary ? `Derived from: ${record.summary.slice(0, 120)}` : "",
    expression: parts.join(" && ") || "severity_level >= 3",
    cluster: record.entity?.cluster || "",
    namespace: ns,
    application: app,
    severity: record.severity || StreamSeverity.ERROR,
  }
}
