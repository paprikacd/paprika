import type { Provider, QueryRequest, QueryResult } from "./schema"

export type ProbeKind = QueryRequest["kind"]

export interface ProviderProbeSpec {
  kind: ProbeKind
  query: string
  label: string
}

export interface ProviderConnectionTestReceipt {
  ok: boolean
  durationMs: number
  message: string
  checkedAt: string
}

export interface ProviderQueryProbeReceipt {
  ok: boolean
  durationMs: number
  kind: ProbeKind
  query: string
  summary: string
  previewLines: string[]
  checkedAt: string
  error?: string
}

export interface ProviderHealthSummary {
  total: number
  checked: number
  healthy: number
  failed: number
  avgLatencyMs: number | null
}

/**
 * Selects a lightweight, read-only smoke probe query tailored to each provider
 * type and capability so operators can verify both connectivity and query execution.
 */
export function buildProviderProbeQuery(provider: Provider): ProviderProbeSpec {
  const caps = provider.capabilities
  if (caps.includes("metrics")) {
    if (provider.id === "mock-prometheus-gpu") {
      return {
        kind: "metrics",
        query: "vllm_time_to_first_token_seconds_bucket",
        label: "PromQL GPU TTFT probe",
      }
    }
    if (provider.type === "prometheus" || provider.type === "influxdb" || provider.type === "datadog" || provider.type === "cloudwatch") {
      return {
        kind: "metrics",
        query: "http_requests_total",
        label: "Metrics smoke query",
      }
    }
    return {
      kind: "metrics",
      query: "up",
      label: "Metrics health probe",
    }
  }

  if (caps.includes("traces")) {
    return {
      kind: "traces",
      query: '{ status = error }',
      label: "TraceQL recent spans probe",
    }
  }

  // Records / SQL / Logs / Search / Profiling / Cost / Uptime
  switch (provider.type) {
    case "postgresql":
      return {
        kind: "records",
        query: "SELECT query_id, database, calls, p95_exec_time_ms FROM pg_stat_statements ORDER BY p95_exec_time_ms DESC LIMIT 5",
        label: "PostgreSQL pg_stat_statements probe",
      }
    case "mysql":
      return {
        kind: "records",
        query: "SELECT schema_name, digest_text, count_star, avg_timer_ms FROM performance_schema.events_statements_summary_by_digest ORDER BY avg_timer_ms DESC LIMIT 5",
        label: "MySQL performance_schema probe",
      }
    case "clickhouse":
      return {
        kind: "records",
        query: "SELECT event_type, count() AS events, round(quantile(0.95)(duration_ms), 1) AS p95_ms FROM analytics.events GROUP BY event_type LIMIT 5",
        label: "ClickHouse analytics probe",
      }
    case "bigquery":
    case "snowflake":
      return {
        kind: "records",
        query: "SELECT 1 AS ok, CURRENT_TIMESTAMP() AS server_time",
        label: "Warehouse SQL probe",
      }
    case "elasticsearch":
      return {
        kind: "records",
        query: '{"index":"logs-app-*","size":5,"sort":[{"@timestamp":"desc"}]}',
        label: "Elasticsearch index search probe",
      }
    case "mongodb":
      return {
        kind: "records",
        query: '{"collection":"orders","pipeline":[{"$limit":5}]}',
        label: "MongoDB aggregation probe",
      }
    case "loki":
      return {
        kind: "records",
        query: '{namespace="production"} |= "error"',
        label: "Loki LogQL stream probe",
      }
    case "pyroscope":
      return {
        kind: "records",
        query: 'process_cpu:cpu:nanoseconds:cpu:nanoseconds{service_name="checkout-api"}',
        label: "Pyroscope profile probe",
      }
    case "opencost":
      return {
        kind: "records",
        query: '{"window":"24h","aggregate":"label:version"}',
        label: "OpenCost allocation probe",
      }
    case "uptime":
      return {
        kind: "records",
        query: '{"operation":"monitors","args":{"limit":5}}',
        label: "Uptime probes check",
      }
    default:
      return {
        kind: "records",
        query: "SELECT 1 AS ok",
        label: "Records smoke query",
      }
  }
}

/**
 * Summarizes a live QueryResult into a concise diagnostic line and up to 3 human-readable
 * preview rows/series for inline display in the Data Sources drawer.
 */
export function summarizeProbeResult(
  result: QueryResult,
  spec: ProviderProbeSpec,
  durationMs: number,
  checkedAt = new Date().toISOString(),
): ProviderQueryProbeReceipt {
  const safeDuration = Math.max(1, Math.round(durationMs))

  if (result.series && result.series.length > 0) {
    const totalPoints = result.series.reduce((acc, s) => acc + s.points.length, 0)
    const previewLines = result.series.slice(0, 3).map((s) => {
      let latest: number | null = null
      for (let i = s.points.length - 1; i >= 0; i--) {
        const v = s.points[i]?.value
        if (typeof v === "number" && Number.isFinite(v)) {
          latest = v
          break
        }
      }
      const valText = latest !== null ? Number(latest.toFixed(2)).toString() : "n/a"
      return `${s.name}: ${valText} (${s.points.length} pts)`
    })
    return {
      ok: true,
      durationMs: safeDuration,
      kind: spec.kind,
      query: spec.query,
      summary: `${result.series.length} ${result.series.length === 1 ? "series" : "series"} · ${totalPoints} pts`,
      previewLines,
      checkedAt,
    }
  }

  if (result.records && result.records.rows.length > 0) {
    const { columns, rows } = result.records
    const previewLines = rows.slice(0, 3).map((row) =>
      columns
        .slice(0, 3)
        .map((col, idx) => {
          const val = row[idx]
          const formatted = val === null || val === undefined ? "null" : String(val)
          const clipped = formatted.length > 26 ? `${formatted.slice(0, 25)}…` : formatted
          return `${col.label ?? col.key}=${clipped}`
        })
        .join(" · "),
    )
    return {
      ok: true,
      durationMs: safeDuration,
      kind: spec.kind,
      query: spec.query,
      summary: `${rows.length} ${rows.length === 1 ? "row" : "rows"} · ${columns.length} cols`,
      previewLines,
      checkedAt,
    }
  }

  if (result.traces && result.traces.length > 0) {
    const previewLines = result.traces.slice(0, 3).map((trace) => {
      const dur = Number.isFinite(trace.durationMs) ? `${trace.durationMs.toFixed(1)} ms` : "—"
      return `${trace.service} · ${trace.operation} (${dur})`
    })
    return {
      ok: true,
      durationMs: safeDuration,
      kind: spec.kind,
      query: spec.query,
      summary: `${result.traces.length} ${result.traces.length === 1 ? "trace" : "traces"}`,
      previewLines,
      checkedAt,
    }
  }

  return {
    ok: true,
    durationMs: safeDuration,
    kind: spec.kind,
    query: spec.query,
    summary: "Query succeeded (0 items returned)",
    previewLines: [],
    checkedAt,
  }
}

export function summarizeProviderTests(
  providers: readonly Provider[],
  receipts: Readonly<Record<string, ProviderConnectionTestReceipt>>,
): ProviderHealthSummary {
  let checked = 0
  let healthy = 0
  let failed = 0
  let latencySum = 0
  for (const p of providers) {
    const r = receipts[p.id]
    if (!r) continue
    checked++
    if (r.ok) healthy++
    else failed++
    latencySum += r.durationMs
  }
  return {
    total: providers.length,
    checked,
    healthy,
    failed,
    avgLatencyMs: checked > 0 ? Math.round(latencySum / checked) : null,
  }
}

export type ProviderFilterCategory = "all" | "metrics" | "records" | "traces" | "degraded"

export function filterProvidersList(
  providers: readonly Provider[],
  search: string,
  category: ProviderFilterCategory,
  receipts: Readonly<Record<string, ProviderConnectionTestReceipt>> = {},
): Provider[] {
  const needle = search.trim().toLowerCase()
  return providers.filter((p) => {
    if (category === "metrics" && !p.capabilities.includes("metrics")) return false
    if (category === "records" && !p.capabilities.includes("records")) return false
    if (category === "traces" && !p.capabilities.includes("traces")) return false
    if (category === "degraded") {
      const failedReceipt = receipts[p.id] && !receipts[p.id].ok
      const degradedState = p.state && p.state !== "OK"
      if (!failedReceipt && !degradedState) return false
    }
    if (!needle) return true
    const haystack = [p.name, p.id, p.type, p.providerRef ?? "", ...p.capabilities].join(" ").toLowerCase()
    return haystack.includes(needle)
  })
}

/** One sentence on what feeds Insights, and on what the tests made since the page opened found. */
export function describeSources(
  providers: readonly Provider[],
  unsupportedCount: number,
  typeCount: number,
  health: ProviderHealthSummary,
): string {
  const total = providers.length + unsupportedCount
  if (!total) return "Nothing feeds Insights yet."
  const subject = `${total === 1 ? "One source" : `${total} sources`}${typeCount > 1 ? ` of ${typeCount} kinds` : ""}`
  const asked = !unsupportedCount
    ? `${total === 1 ? "Insights can ask it" : total === 2 ? "Insights can ask both" : "Insights can ask them all"}`
    : !providers.length
      ? "Insights cannot ask any of them"
      : `Insights can ask ${providers.length}, and ${unsupportedCount} ${unsupportedCount === 1 ? "stops" : "stop"} short`
  const failing = providers.filter((provider) => provider.state && provider.state !== "OK").length
  const checked = health.checked
    ? ` ${health.healthy} of ${health.checked} tested ${health.healthy === 1 ? "answers" : "answer"}${health.avgLatencyMs === null ? "" : `, in ${health.avgLatencyMs} ms on average`}.`
    : failing
      ? ` ${failing === 1 ? "One" : failing} had trouble at the last check.`
      : ""
  return `${subject}. ${asked}.${checked}`
}
