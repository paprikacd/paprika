export type LogLevel = "debug" | "info" | "warn" | "error"

export interface LogEntry {
  id: string
  timestampMs: number
  timestamp: string
  level: LogLevel
  service: string
  region: string
  message: string
  traceId?: string
  spanId?: string
  statusCode?: number
  durationMs?: number
  attributes: Record<string, string | number | boolean>
}

export interface ParsedLogQuery {
  labelMatchers: { key: string; op: "=" | "!=" | "=~"; value: string }[]
  contains: string[]
  excludes: string[]
  freeText: string
}

export interface LogHistogramBucket {
  startMs: number
  endMs: number
  debug: number
  info: number
  warn: number
  error: number
  total: number
}

export interface LogFacetCount {
  value: string
  count: number
}

/**
 * Parses LogQL-style selector + pipeline expressions like:
 * `{service="payments", level="error"} |= "timeout" != "healthz"`
 * as well as plain text queries.
 */
export function parseLogQuery(raw: string): ParsedLogQuery {
  const trimmed = raw.trim()
  const labelMatchers: ParsedLogQuery["labelMatchers"] = []
  const contains: string[] = []
  const excludes: string[] = []

  if (!trimmed) {
    return { labelMatchers, contains, excludes, freeText: "" }
  }

  let rest = trimmed
  const selectorMatch = rest.match(/^\s*\{([^}]*)\}(.*)$/)
  if (selectorMatch) {
    const inside = selectorMatch[1]
    rest = selectorMatch[2]
    const pairRegex = /([a-zA-Z_][a-zA-Z0-9_]*)\s*(=~|!=|=)\s*"([^"]*)"/g
    let match: RegExpExecArray | null
    while ((match = pairRegex.exec(inside)) !== null) {
      labelMatchers.push({
        key: match[1],
        op: match[2] as "=" | "!=" | "=~",
        value: match[3],
      })
    }
  }

  const pipeRegex = /(\|=|!=)\s*"([^"]*)"/g
  let pipeMatch: RegExpExecArray | null
  let consumed = rest
  while ((pipeMatch = pipeRegex.exec(rest)) !== null) {
    if (pipeMatch[1] === "|=") contains.push(pipeMatch[2].toLowerCase())
    else excludes.push(pipeMatch[2].toLowerCase())
    consumed = consumed.replace(pipeMatch[0], " ")
  }

  return {
    labelMatchers,
    contains,
    excludes,
    freeText: consumed.trim().toLowerCase(),
  }
}

export function filterLogEntries(
  entries: readonly LogEntry[],
  rawQuery: string,
  levelFilter?: LogLevel | "all",
): LogEntry[] {
  const parsed = parseLogQuery(rawQuery)
  return entries.filter((entry) => {
    if (levelFilter && levelFilter !== "all" && entry.level !== levelFilter) {
      return false
    }
    for (const matcher of parsed.labelMatchers) {
      const candidate =
        // A line held here has no job label of its own; the view's "every line" question asks by job.
        matcher.key === "service" || (matcher.key === "job" && entry.attributes.job === undefined)
          ? entry.service
          : matcher.key === "level"
            ? entry.level
            : matcher.key === "region"
              ? entry.region
              : matcher.key === "trace_id" || matcher.key === "traceId"
                ? (entry.traceId ?? "")
                : String(entry.attributes[matcher.key] ?? "")
      if (matcher.op === "=" && candidate !== matcher.value) return false
      if (matcher.op === "!=" && candidate === matcher.value) return false
      if (matcher.op === "=~") {
        try {
          if (!new RegExp(matcher.value, "i").test(candidate)) return false
        } catch {
          if (!candidate.toLowerCase().includes(matcher.value.toLowerCase())) return false
        }
      }
    }
    const searchable = `${entry.service} ${entry.level} ${entry.region} ${entry.message} ${entry.traceId ?? ""} ${Object.entries(entry.attributes).map(([k, v]) => `${k}=${v}`).join(" ")}`.toLowerCase()
    for (const term of parsed.contains) {
      if (term && !searchable.includes(term)) return false
    }
    for (const term of parsed.excludes) {
      if (term && searchable.includes(term)) return false
    }
    if (parsed.freeText && !searchable.includes(parsed.freeText)) {
      return false
    }
    return true
  })
}

export function buildLogHistogram(
  entries: readonly LogEntry[],
  startMs: number,
  endMs: number,
  bucketCount = 24,
): LogHistogramBucket[] {
  const safeBuckets = Math.max(4, Math.min(60, bucketCount))
  const span = Math.max(1000, endMs - startMs)
  const step = span / safeBuckets
  const buckets: LogHistogramBucket[] = Array.from({ length: safeBuckets }, (_, idx) => ({
    startMs: Math.round(startMs + idx * step),
    endMs: Math.round(startMs + (idx + 1) * step),
    debug: 0,
    info: 0,
    warn: 0,
    error: 0,
    total: 0,
  }))
  for (const entry of entries) {
    if (entry.timestampMs < startMs || entry.timestampMs > endMs) continue
    const idx = Math.min(safeBuckets - 1, Math.max(0, Math.floor((entry.timestampMs - startMs) / step)))
    buckets[idx][entry.level] += 1
    buckets[idx].total += 1
  }
  return buckets
}

export function computeLogFacets(entries: readonly LogEntry[]): {
  services: LogFacetCount[]
  levels: Record<LogLevel, number>
  regions: LogFacetCount[]
} {
  const svcMap = new Map<string, number>()
  const regMap = new Map<string, number>()
  const levels: Record<LogLevel, number> = { debug: 0, info: 0, warn: 0, error: 0 }
  for (const entry of entries) {
    levels[entry.level] += 1
    svcMap.set(entry.service, (svcMap.get(entry.service) ?? 0) + 1)
    regMap.set(entry.region, (regMap.get(entry.region) ?? 0) + 1)
  }
  const sortMap = (map: Map<string, number>): LogFacetCount[] =>
    [...map.entries()]
      .map(([value, count]) => ({ value, count }))
      .sort((a, b) => b.count - a.count)
  return {
    services: sortMap(svcMap),
    levels,
    regions: sortMap(regMap),
  }
}

/** "the last 15 minutes", "the last hour", "the last 6 hours". */
export function logWindowPhrase(minutes: number): string {
  if (minutes < 60) return `the last ${minutes} minutes`
  return minutes === 60 ? "the last hour" : `the last ${minutes / 60} hours`
}

/** One sentence on the lines that came back. `limit` is the most one question can bring. */
export function describeLogs(
  entries: readonly LogEntry[],
  buckets: readonly LogHistogramBucket[],
  { minutes, limit, clock }: { minutes: number; limit: number; clock: (timestampMs: number) => string },
): string {
  const phrase = logWindowPhrase(minutes)
  if (!entries.length) return `No line in ${phrase} answers this question.`
  const count =
    entries.length === 1
      ? `One line from ${phrase}.`
      : entries.length >= limit
        ? `The newest ${entries.length} lines from ${phrase}; more may exist.`
        : `${entries.length} lines from ${phrase}.`
  const errors = entries.filter((entry) => entry.level === "error")
  if (!errors.length) return `${count} None is an error.`
  if (errors.length === 1) return `${count} One is an error, at ${clock(errors[0].timestampMs)}.`
  const peak = buckets.reduce((most, bucket) => (bucket.error > most.error ? bucket : most), buckets[0])
  const share = errors.length === entries.length ? "All are errors" : `${errors.length} are errors`
  // A flat spread has no peak worth a time.
  return peak && peak.error > 1
    ? `${count} ${share}, with the peak around ${clock((peak.startMs + peak.endMs) / 2)}.`
    : `${count} ${share}.`
}

function seededRand(seed: number): () => number {
  let s = seed | 0
  return () => {
    s = (s + 0x6d2b79f5) | 0
    let t = Math.imul(s ^ (s >>> 15), 1 | s)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

const LOG_TEMPLATES: {
  service: string
  level: LogLevel
  message: string
  statusCode?: number
  durationRange: [number, number]
  extra: Record<string, string | number | boolean>
}[] = [
  {
    service: "payments",
    level: "error",
    message: "pgbouncer pool exhausted while acquiring transaction slot for charge_intent",
    statusCode: 503,
    durationRange: [180, 460],
    extra: { pool: "payments-primary", wait_queue: 28, retryable: true },
  },
  {
    service: "payments",
    level: "warn",
    message: "stripe-gateway upstream latency exceeded soft budget (320ms), retrying idempotent capture",
    statusCode: 200,
    durationRange: [290, 410],
    extra: { attempt: 2, gateway: "stripe-us-east", idempotent: true },
  },
  {
    service: "checkout",
    level: "info",
    message: "completed cart checkout workflow and emitted order.confirmed event",
    statusCode: 200,
    durationRange: [24, 68],
    extra: { currency: "USD", canary: false, items: 3 },
  },
  {
    service: "checkout",
    level: "error",
    message: "downstream payments RPC deadline exceeded after 500ms; returning fallback cart state",
    statusCode: 504,
    durationRange: [501, 520],
    extra: { upstream: "payments", grpc_code: "DEADLINE_EXCEEDED" },
  },
  {
    service: "api-gateway",
    level: "info",
    message: "proxied POST /v2/orders/submit to checkout-canary-7f8b",
    statusCode: 201,
    durationRange: [14, 52],
    extra: { tls: "1.3", route: "orders-submit", weight_pct: 25 },
  },
  {
    service: "api-gateway",
    level: "warn",
    message: "rate-limit burst bucket reached 85% capacity for tenant enterprise-42",
    statusCode: 429,
    durationRange: [3, 9],
    extra: { tenant: "enterprise-42", limit_rpm: 12000 },
  },
  {
    service: "vllm-inference",
    level: "warn",
    message: "KV cache utilization reached 89.4% on node gpu-h100-04; preempting low-priority batch",
    durationRange: [410, 620],
    extra: { model: "llama-3.3-70b", kv_pct: 89.4, queue_depth: 19 },
  },
  {
    service: "postgres-primary",
    level: "debug",
    message: "checkpoint sync completed: wrote 1482 buffers (9.2%), 0.41s write, 0.08s sync",
    durationRange: [410, 490],
    extra: { wal_lsn: "4A/9E204B10", buffers: 1482 },
  },
  {
    service: "worker-east",
    level: "info",
    message: "processed kafka batch from topic checkout.events (partition=7, lag=14)",
    durationRange: [18, 45],
    extra: { partition: 7, batch_size: 64, consumer_group: "billing-projector" },
  },
]

export function synthesizeLogStream(
  startMs: number,
  endMs: number,
  count = 96,
  seed = 42,
): LogEntry[] {
  const rand = seededRand(seed)
  const regions = ["us-east", "eu-west", "ap-southeast"]
  const span = Math.max(60_000, endMs - startMs)
  const entries: LogEntry[] = []

  for (let i = 0; i < count; i++) {
    const progress = i / Math.max(1, count - 1)
    // Cluster slightly more errors around the 45%–60% incident window
    const inIncidentBand = progress > 0.44 && progress < 0.6
    let templateIdx = Math.floor(rand() * LOG_TEMPLATES.length)
    if (inIncidentBand && rand() < 0.55) {
      templateIdx = rand() < 0.55 ? 0 : 3
    }
    const tpl = LOG_TEMPLATES[templateIdx]
    const jitterMs = Math.floor((rand() - 0.5) * (span / count))
    const ts = Math.min(endMs, Math.max(startMs, Math.round(startMs + progress * span + jitterMs)))
    const duration = Math.round(
      tpl.durationRange[0] + rand() * (tpl.durationRange[1] - tpl.durationRange[0]),
    )
    const traceHex = Math.floor(rand() * 0xffffffff)
      .toString(16)
      .padStart(8, "0")
    const spanHex = Math.floor(rand() * 0xffffff)
      .toString(16)
      .padStart(6, "0")
    entries.push({
      id: `log-${ts}-${i}`,
      timestampMs: ts,
      timestamp: new Date(ts).toISOString(),
      level: tpl.level,
      service: tpl.service,
      region: regions[Math.floor(rand() * regions.length)],
      message: tpl.message,
      traceId: `trace-${traceHex}a1b2c3d4`,
      spanId: `sp-${spanHex}`,
      ...(tpl.statusCode !== undefined ? { statusCode: tpl.statusCode } : {}),
      durationMs: duration,
      attributes: {
        ...tpl.extra,
        pod: `${tpl.service}-${Math.floor(rand() * 4) + 1}`,
      },
    })
  }
  return entries.sort((a, b) => b.timestampMs - a.timestampMs)
}
