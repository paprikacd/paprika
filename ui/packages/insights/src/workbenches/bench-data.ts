import type { AlertRule } from "../alerting"
import { firingBegan } from "../alerts/alert-words"
import type { InsightsClient } from "../client"
import type { CostAllocationLedgerInput } from "../cost-allocation"
import { DEFAULT_TARGET_POINTS, queryStep } from "../query-step"
import type { Provider, RecordFrame } from "../schema"
import type { StoredEvent } from "../workspace-events-core"
import type { PlainReading } from "./plain-line"

export type Query = InsightsClient["query"]
type Cell = string | number | boolean | null

const HOUR = 3600
export const now = () => Math.floor(Date.now() / 1000)
export const messageOf = (error: unknown, otherwise: string) => (error instanceof Error && error.message ? error.message : otherwise)

/** Reads a frame's cells by column name. A cell that is absent, empty or of another type is `undefined`, never a stand-in. */
function reader(frame: RecordFrame) {
  const at = new Map(frame.columns.map((column, index) => [column.key, index]))
  const find = (row: readonly Cell[], keys: readonly string[], fits: (cell: Cell | undefined) => boolean) => {
    for (const key of keys) {
      const cell = at.has(key) ? row[at.get(key)!] : undefined
      if (fits(cell)) return cell
    }
    return undefined
  }
  return {
    text: (row: readonly Cell[], ...keys: string[]) => find(row, keys, (cell) => typeof cell === "string" && cell !== "") as string | undefined,
    number: (row: readonly Cell[], ...keys: string[]) => find(row, keys, (cell) => typeof cell === "number" && Number.isFinite(cell)) as number | undefined,
    flag: (row: readonly Cell[], ...keys: string[]) => find(row, keys, (cell) => typeof cell === "boolean") as boolean | undefined,
  }
}

// ---------------------------------------------------------------- what happened to a service

export interface Clue {
  id: string
  /** When, as far as the source says. */
  atMs?: number
  text: string
  detail?: string
  /** Where it was read. */
  source: string
  severity: StoredEvent["severity"]
  service: string
  /** An event is on the charts already; anything else can be pinned to them. */
  pinned?: boolean
}

export interface ServiceReading {
  service: string
  fromMs: number
  toMs: number
  latency: PlainReading[]
  clues: Clue[]
  /** Sources that were asked and gave an error. */
  unread: string[]
}

/** A label value inside a query, with what would end the string early escaped. */
const quoted = (value: string) => `"${value.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`
const LOG_LIMIT = 40
const SLOW_MS = 120

/** Everything the connected sources know about one service in the last hour, each with where it came from. */
export async function readService({
  service,
  providers,
  query,
  queryLogs,
  events,
  alertRules,
  signal,
}: {
  service: string
  providers: readonly Provider[]
  query: Query
  queryLogs?: InsightsClient["queryLogs"]
  events: readonly StoredEvent[]
  alertRules: readonly AlertRule[]
  signal: AbortSignal
}): Promise<ServiceReading> {
  const end = now()
  const start = end - HOUR
  const [fromMs, toMs] = [start * 1000, end * 1000]
  const name = service.trim()
  const about = name || "every service"
  const clues: Clue[] = []
  const unread: string[] = []
  let latency: PlainReading[] = []

  const mine = (...texts: (string | undefined)[]) => !name || texts.some((text) => text?.toLowerCase().includes(name.toLowerCase()))
  for (const event of events) {
    const atMs = Date.parse(event.timestamp)
    if (!(atMs >= fromMs && atMs <= toMs) || !mine(event.service, event.title)) continue
    clues.push({ id: `event-${event.id}`, atMs, text: event.title, detail: event.description, source: "Events", severity: event.severity, service: event.service ?? name, pinned: true })
  }
  for (const rule of alertRules) {
    if (rule.state !== "firing" || !mine(rule.name, rule.query, rule.service)) continue
    const since = Date.parse(firingBegan(rule) ?? "")
    clues.push({
      id: `alert-${rule.id}`,
      atMs: Number.isNaN(since) ? undefined : since,
      text: `${rule.name} is firing`,
      source: "Alerts",
      severity: rule.severity,
      service: name,
      pinned: true,
    })
  }

  const ask = async (label: string, run: () => Promise<void>) => {
    try {
      await run()
    } catch {
      if (!signal.aborted) unread.push(label)
    }
  }
  const metrics = providers.find((provider) => provider.type === "prometheus")
  const traces = providers.find((provider) => provider.type === "tempo")
  await Promise.all([
    metrics &&
      ask(metrics.name, async () => {
        const bucket = name ? `http_request_duration_seconds_bucket{service=${quoted(name)}}` : "http_request_duration_seconds_bucket"
        const result = await query(
          { providerId: metrics.id, kind: "metrics", query: `histogram_quantile(0.95, sum by (le) (rate(${bucket}[5m]))) * 1000`, start, end, step: queryStep(HOUR, DEFAULT_TARGET_POINTS) },
          signal,
        )
        latency = (result.series?.[0]?.points ?? []).map((point) => ({ timestampMs: point.timestamp, value: point.value }))
        const known = latency.filter((reading): reading is { timestampMs: number; value: number } => reading.value !== null)
        if (known.length === 0) return
        const peak = known.reduce((most, reading) => (reading.value > most.value ? reading : most))
        clues.push({
          id: "latency",
          atMs: peak.timestampMs,
          text: `Slowest 5% at their longest, ${Math.round(peak.value).toLocaleString("en-US")} ms`,
          detail: `${Math.round(known.at(-1)!.value).toLocaleString("en-US")} ms at the end of the hour.`,
          source: metrics.name,
          severity: "info",
          service: name,
        })
      }),
    traces &&
      ask(traces.name, async () => {
        const wanted = name ? `resource.service.name = ${quoted(name)} && duration > ${SLOW_MS}ms` : `duration > ${SLOW_MS}ms`
        const result = await query({ providerId: traces.id, kind: "traces", query: `{ ${wanted} }`, start, end, step: 60 }, signal)
        const slowest = [...(result.traces ?? [])].sort((a, b) => b.durationMs - a.durationMs)[0]
        if (!slowest) return
        clues.push({
          id: "trace",
          atMs: slowest.startTime,
          text: `${slowest.operation} took ${Math.round(slowest.durationMs).toLocaleString("en-US")} ms${slowest.status === "error" ? " and failed" : ""}`,
          detail: `The slowest request that came back over ${SLOW_MS} ms, ${slowest.traceId.slice(0, 16)}.`,
          source: traces.name,
          severity: slowest.status === "error" ? "critical" : "info",
          service: slowest.service,
        })
      }),
    queryLogs &&
      ask("Logs", async () => {
        const lines = await queryLogs({ query: name ? `{service=${quoted(name)}, level="error"}` : '{level="error"}', startMs: fromMs, endMs: toMs, limit: LOG_LIMIT }, signal)
        const newest = [...lines].sort((a, b) => b.timestampMs - a.timestampMs)[0]
        if (!newest) return
        clues.push({
          id: "logs",
          atMs: newest.timestampMs,
          text: `${lines.length >= LOG_LIMIT ? `${LOG_LIMIT} or more` : lines.length} error ${lines.length === 1 ? "line" : "lines"} in the logs`,
          detail: newest.message,
          source: "Logs",
          severity: "critical",
          service: newest.service,
        })
      }),
  ])
  return { service: about, fromMs, toMs, latency, clues: clues.sort((a, b) => (a.atMs ?? toMs) - (b.atMs ?? toMs)), unread }
}

// ---------------------------------------------------------------- what it costs

export type CostBy = "namespace" | "controller" | "label:version"

export interface CostOwner {
  name: string
  total: number
  byKind: Record<string, number>
}

export interface CostOwners {
  by: CostBy
  hours: number
  currency: string
  symbol: string
  kinds: { name: string; rule?: string }[]
  /** Those who can be named, the largest first. */
  owners: CostOwner[]
  /** Idle, or claimed by nobody. */
  unclaimed: CostOwner
  total: number
  truncated: boolean
}

const UNCLAIMED = new Set(["", "unallocated", "__idle__", "__unallocated__"])
const SYMBOLS: Record<string, string> = { USD: "$", AUD: "A$", EUR: "€", GBP: "£" }
const cents = (amount: number) => Math.round(amount * 100) / 100

export function costOwners(frame: RecordFrame, by: CostBy): CostOwners {
  const read = reader(frame)
  const owners = new Map<string, CostOwner>()
  const unclaimed: CostOwner = { name: "Unclaimed", total: 0, byKind: {} }
  const kinds = new Map<string, string | undefined>()
  const first = frame.rows[0]
  for (const row of frame.rows) {
    const kind = read.text(row, "category")
    const amount = read.number(row, "amount")
    if (kind === undefined || amount === undefined) continue
    if (!kinds.has(kind)) kinds.set(kind, read.text(row, "allocation_rule"))
    const name = read.text(row, "cohort") ?? ""
    let owner = UNCLAIMED.has(name) ? unclaimed : owners.get(name)
    if (!owner) {
      owner = { name, total: 0, byKind: {} }
      owners.set(name, owner)
    }
    owner.byKind[kind] = (owner.byKind[kind] ?? 0) + amount
    owner.total += amount
  }
  const currency = (first && read.text(first, "currency")) ?? "USD"
  const named = [...owners.values()].sort((a, b) => b.total - a.total)
  return {
    by,
    hours: (first && read.number(first, "interval_hours")) ?? 24,
    currency,
    symbol: SYMBOLS[currency] ?? `${currency} `,
    kinds: [...kinds].map(([name, rule]) => ({ name, rule })),
    owners: named,
    unclaimed,
    total: named.reduce((sum, owner) => sum + owner.total, unclaimed.total),
    truncated: Boolean(frame.truncated),
  }
}

export async function readCostOwners(query: Query, provider: Provider, by: CostBy, hours: number, signal: AbortSignal): Promise<CostOwners> {
  const end = now()
  const spec = JSON.stringify({ window: `${hours}h`, aggregate: by })
  const result = await query({ providerId: provider.id, kind: "records", query: spec, start: end - hours * HOUR, end, step: 1 }, signal)
  return costOwners(result.records ?? { columns: [], rows: [] }, by)
}

/** Two owners beside each other. How many requests each had is not something the cost source knows, so it stays unknown. */
export function compareOwners(costs: CostOwners, control: string, canary: string): CostAllocationLedgerInput {
  const of = (name: string, kind: string) => cents(costs.owners.find((owner) => owner.name === name)?.byKind[kind] ?? 0)
  return {
    currency: costs.currency,
    currencySymbol: costs.symbol,
    intervalHours: costs.hours,
    basis: "list_price_allocation",
    windowLabel: `the last ${costs.hours} hours`,
    rows: costs.kinds.map((kind) => ({
      category: kind.name,
      control: of(control, kind.name),
      canary: of(canary, kind.name),
      unallocated: cents(costs.unclaimed.byKind[kind.name] ?? 0),
      allocationRule: kind.rule,
    })),
    outcomes: { controlAttempts: null, canaryAttempts: null, controlCompletions: null, canaryCompletions: null, retries: 0, windowCompatible: false },
  }
}

// ---------------------------------------------------------------- can a person get through

export type CheckState = "up" | "down" | "unknown" | "off"

export interface UptimeCheck {
  id: string
  name: string
  service?: string
  kind?: string
  state: CheckState
  /** The state in the source's own words, when it is none of ours. */
  said?: string
  /** When it last ran, as the source gives it. Absent when the source does not say. */
  atMs?: number
  tookMs?: number
}

function checkState(status: string | undefined, enabled: boolean | undefined): CheckState {
  if (enabled === false) return "off"
  const word = status?.toLowerCase() ?? ""
  if (/fail|down|error|timeout|critical/.test(word)) return "down"
  if (/success|pass|healthy|^up$|_up$|^ok$|_ok$/.test(word) && !word.includes("unhealthy")) return "up"
  return word.includes("unhealthy") ? "down" : "unknown"
}

/** The latest result of every uptime check. What the source leaves out stays out: no made-up name, time or duration. */
export function uptimeChecks(frame: RecordFrame): UptimeCheck[] {
  const read = reader(frame)
  return frame.rows.flatMap((row) => {
    const id = read.text(row, "checkId", "id", "run_id")
    const name = read.text(row, "checkName", "name", "serviceName", "service_name", "service") ?? id
    if (!name) return []
    const status = read.text(row, "status", "outcome", "state")
    const state = checkState(status, read.flag(row, "enabled"))
    const observed = read.text(row, "observedAt", "checked_at", "timestamp", "time")
    const atMs = observed ? Date.parse(observed) : Number.NaN
    return [
      {
        id: id ?? name,
        name,
        service: read.text(row, "serviceName", "service_name", "service"),
        kind: read.text(row, "checkType"),
        state,
        said: state === "unknown" ? status : undefined,
        atMs: Number.isNaN(atMs) ? undefined : atMs,
        tookMs: read.number(row, "responseTimeMs", "latency_ms", "duration_ms", "response_time_ms"),
      },
    ]
  })
}

export async function readUptimeChecks(query: Query, provider: Provider, signal: AbortSignal): Promise<UptimeCheck[]> {
  const end = now()
  const result = await query(
    { providerId: provider.id, kind: "records", query: JSON.stringify({ operation: "checks", args: { limit: 50 } }), start: end - HOUR, end, step: 1 },
    signal,
  )
  return uptimeChecks(result.records ?? { columns: [], rows: [] })
}
