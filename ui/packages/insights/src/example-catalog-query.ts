import type { InsightsClient, ProviderMetadata } from "./client"
import type { QueryRequest, QueryResult, RecordFrame } from "./schema"
import { parseRecordFrame } from "./record-data"
import { incidentsBetween, releasesBetween, scenarioSeed, shapeSeeds, shapeValue, siteSeed, surgesBetween, validateShape, type FixtureShape, type ShapeSeeds } from "./example-shapes"

export type { FixtureShape } from "./example-shapes"

export interface FixtureSeries {
  readonly name: string
  readonly labels: Readonly<Record<string, string>>
  readonly base: number | null
  /** Absolute amplitude, not a fraction of the base. */
  readonly variation?: number
  /** Total change from the beginning to the end of the requested range. */
  readonly trend?: number
  /** Absolute amplitude of a faster ripple on top of the swing, so a sample line reads as telemetry and not as one wave. */
  readonly ripple?: number
  /** Inclusive fractions of the requested range; { from: 1, to: 1 } omits the latest sample. */
  readonly gaps?: readonly { readonly from: number; readonly to: number }[]
  /**
   * A realistic signal around `base`, drawn from the absolute time. It replaces variation, trend and ripple, which
   * stretch one wave over whatever range is asked for.
   */
  readonly shape?: FixtureShape
}

export interface FixtureTrace {
  readonly traceId: string
  readonly service: string
  readonly operation: string
  readonly durationMs: number
  readonly status: string
  readonly offsetSeconds: number
  readonly labels?: Readonly<Record<string, string>>
}

/**
 * Event records drawn from the schedules that shaped series react to, so a table, a calendar and the markers on a
 * chart agree with the lines. Columns: started, ended, service, title, severity, duration, state, kind, detail and
 * when (the start as short local text, for a narrow table). The kind is "incident", "release" or "surge"; a query
 * filters on it to list one kind.
 */
export interface FixtureIncidents {
  /** One entry for each scenario to list, with the service its rows name. */
  readonly sources: readonly { readonly scenario: string; readonly service: string }[]
  /** Days of history to list before the end of the range. Defaults to the requested range. */
  readonly days?: number
  /** Also list each scenario's releases. */
  readonly releases?: boolean
  /** Also list the surges of this site, once for each service, so a query for one service still finds them. */
  readonly site?: string
  /** List only the major and the long incidents, as a month of history would. */
  readonly major?: boolean
}

/** Explicit synthetic fixtures or attributed static source records. Supply exactly one result kind. */
export interface FixtureDefinition {
  readonly id: string
  readonly metric: string
  readonly series?: readonly FixtureSeries[]
  readonly traces?: readonly FixtureTrace[]
  readonly records?: RecordFrame
  readonly incidents?: FixtureIncidents
  /** Fixed sample holdings: stock code -> named numeric quantity parameter. */
  readonly portfolioParameters?: Readonly<Record<string, string>>
  /** Explicit source control sentinel; all other filters remain exact equality. */
  readonly allFilterValues?: Readonly<Record<string, string>>
}

export interface ExampleCatalogQueryOptions {
  readonly metricsProviderId?: string
  readonly tracesProviderId?: string
  readonly recordsProviderId?: string
  /** Milliseconds since the Unix epoch; used only for metadata's sample window. */
  readonly now?: () => number
  /** Minutes to add to UTC for the day a shaped series follows. Defaults to the browser's own time zone. */
  readonly utcOffsetMinutes?: number
}

const MAX_POINTS = 1001
const MAX_METADATA_VALUES = 1000
const metricPattern = /^paprika_example_[a-zA-Z0-9_]+$/
const labelPattern = /^[a-zA-Z_][a-zA-Z0-9_]*$/
const invalidQuery = () => new Error("This sample supports a catalog metric with exact quoted label matches, a list of values after =~ and optional numeric multiplication, or an explicit fixture TraceQL selector.")

/** How one label is matched: an exact value, one of a list, or any value that is set. */
type LabelMatch = { readonly exact: string } | { readonly oneOf: ReadonlySet<string> } | { readonly present: true }

/**
 * Reads the text a list variable writes after `=~`: ".+" for All, or values joined with |, each escaped the way
 * regexAlternation escapes them. This is a list of literal values, not a regular expression: any other pattern is refused.
 */
function listMatch(source: string): LabelMatch {
  if (source === ".+") return { present: true }
  const items: string[] = []
  let item = ""
  for (let index = 0; index < source.length; index++) {
    const char = source[index]
    if (char === "\\") {
      const escaped = source[++index]
      if (escaped === undefined || !/[\\.+*?()|[\]{}^$]/.test(escaped)) throw invalidQuery()
      item += escaped
    } else if (char === "|") {
      items.push(item)
      item = ""
    } else if (/[.+*?()[\]{}^$]/.test(char)) throw invalidQuery()
    else item += char
  }
  items.push(item)
  if (items.length > 100 || items.some(value => value === "")) throw invalidQuery()
  return { oneOf: new Set(items) }
}

/** A label's own value. A name such as "constructor" is a label no series has, not a property every object has. */
function labelOf(labels: Readonly<Record<string, string>>, key: string): string | undefined {
  return Object.hasOwn(labels, key) ? labels[key] : undefined
}

function labelMatches(match: LabelMatch, value: string | undefined): boolean {
  if ("exact" in match) return value === match.exact
  if ("oneOf" in match) return value !== undefined && match.oneOf.has(value)
  return value !== undefined && value !== ""
}

class Reader {
  private offset = 0
  constructor(private readonly source: string) {
    if (!source.trim() || source.length > 8192) throw invalidQuery()
  }
  token(pattern: RegExp): string | undefined {
    this.space()
    const match = pattern.exec(this.source.slice(this.offset))
    if (!match) return undefined
    this.offset += match[0].length
    return match[0]
  }
  take(token: string): boolean {
    this.space()
    if (!this.source.startsWith(token, this.offset)) return false
    this.offset += token.length
    return true
  }
  require(token: string) {
    if (!this.take(token)) throw invalidQuery()
  }
  string(): string {
    this.space()
    const start = this.offset
    if (this.source[this.offset++] !== '"') throw invalidQuery()
    while (this.offset < this.source.length) {
      const char = this.source[this.offset++]
      if (char === "\\") this.offset++
      else if (char === '"') {
        try { return JSON.parse(this.source.slice(start, this.offset)) as string }
        catch { throw invalidQuery() }
      }
    }
    throw invalidQuery()
  }
  done() {
    this.space()
    if (this.offset !== this.source.length) throw invalidQuery()
  }
  private space() {
    while (/\s/.test(this.source[this.offset] ?? "") && this.offset < this.source.length) this.offset++
  }
}

function matchers(reader: Reader, trace: boolean): Map<string, LabelMatch> {
  const values = new Map<string, LabelMatch>()
  if (reader.take("}")) return values
  do {
    const label = reader.token(trace ? /^[a-zA-Z_][a-zA-Z0-9_.]*/ : /^[a-zA-Z_][a-zA-Z0-9_]*/)
    if (!label || values.has(label) || values.size >= 32) throw invalidQuery()
    // A metric selector also takes the list a multi-value variable writes after =~. Trace selectors stay exact.
    if (!trace && reader.take("=~")) values.set(label, listMatch(reader.string()))
    else {
      reader.require("=")
      values.set(label, { exact: reader.string() })
    }
    if (reader.take("}")) return values
    reader.require(trace ? "&&" : ",")
  } while (true)
}

function parseMetric(query: string) {
  const reader = new Reader(query)
  const metric = reader.token(/^paprika_example_[a-zA-Z0-9_]+/)
  if (!metric) throw invalidQuery()
  const labels = reader.take("{") ? matchers(reader, false) : new Map<string, LabelMatch>()
  let factor = 1
  if (reader.take("*")) {
    const literal = reader.token(/^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?/)
    if (!literal || !Number.isFinite(factor = Number(literal))) throw invalidQuery()
  }
  reader.done()
  return { metric, labels, factor }
}

function parseTrace(query: string) {
  const reader = new Reader(query)
  reader.require("{")
  const matches = matchers(reader, true)
  reader.done()
  // Trace matchers are always exact, so each one carries its value.
  const labels = new Map([...matches].map(([label, match]) => [label, "exact" in match ? match.exact : ""]))
  const metric = labels.get("resource.paprika.fixture")
  if (!metric || !metricPattern.test(metric)) throw invalidQuery()
  labels.delete("resource.paprika.fixture")
  for (const label of labels.keys()) {
    if (!/^resource\.[a-zA-Z_][a-zA-Z0-9_.]*$/.test(label)) throw invalidQuery()
  }
  return { metric, labels }
}

/**
 * A deterministic ripple between -1 and 1: two faster waves and a small jitter for each sample. The same request
 * always draws the same line.
 */
function rippleAt(fraction: number, sample: number, series: number): number {
  const jitter = Math.sin(sample * 12.9898 + series * 78.233) * 43758.5453
  return .5 * Math.sin(fraction * 14 * Math.PI + series * 1.9) + .3 * Math.sin(fraction * 38 * Math.PI + series * .7) + .4 * (jitter - Math.floor(jitter) - .5)
}

function abort(signal?: AbortSignal) {
  if (signal?.aborted) throw new DOMException("Aborted", "AbortError")
}

function validateLabels(labels: Readonly<Record<string, string>>, trace = false) {
  for (const [key, value] of Object.entries(labels)) {
    if (!(trace ? /^[a-zA-Z_][a-zA-Z0-9_.]*$/ : labelPattern).test(key) || key === "__name__" || typeof value !== "string")
      throw new Error("Sample fixture labels must be named strings without a reserved metric name.")
  }
}

function snapshot(fixtures: readonly FixtureDefinition[]) {
  const ids = new Set<string>()
  const result = new Map<string, FixtureDefinition>()
  const seeds = new Map<FixtureSeries, ShapeSeeds>()
  for (const fixture of fixtures) {
    if (!fixture.id || ids.has(fixture.id) || !metricPattern.test(fixture.metric) || result.has(fixture.metric))
      throw new Error("Sample fixtures require unique IDs and paprika_example_ metric names.")
    if ([fixture.series, fixture.traces, fixture.records, fixture.incidents].filter(value => value !== undefined).length !== 1)
      throw new Error("A sample fixture must define exactly one of metric series, traces, records or incidents.")
    const incidents = fixture.incidents && {
      sources: fixture.incidents.sources.map(source => ({ ...source })), ...(fixture.incidents.days === undefined ? {} : { days: fixture.incidents.days }),
      ...(fixture.incidents.releases ? { releases: true } : {}), ...(fixture.incidents.site === undefined ? {} : { site: fixture.incidents.site }),
      ...(fixture.incidents.major ? { major: true } : {}),
    }
    if (incidents && (incidents.sources.length < 1 || incidents.sources.length > 50 || incidents.sources.some(source => !source.scenario || !source.service || typeof source.scenario !== "string" || typeof source.service !== "string")
      || (incidents.days !== undefined && (!Number.isInteger(incidents.days) || incidents.days < 1 || incidents.days > 366))
      || (incidents.site !== undefined && (typeof incidents.site !== "string" || !incidents.site))))
      throw new Error("Sample incidents need 1 to 50 named scenarios and, when set, 1 to 366 days of history.")
    ids.add(fixture.id)
    const series = fixture.series?.map(item => {
      validateLabels(item.labels)
      if (!item.name || (item.base !== null && !Number.isFinite(item.base)) || !Number.isFinite(item.variation ?? 0) || !Number.isFinite(item.trend ?? 0) || !Number.isFinite(item.ripple ?? 0))
        throw new Error("Sample series require a name and finite values, or a null base.")
      const gaps = item.gaps?.map(gap => {
        if (!Number.isFinite(gap.from) || !Number.isFinite(gap.to) || gap.from < 0 || gap.to > 1 || gap.to < gap.from)
          throw new Error("Sample gaps must be ordered fractions between zero and one.")
        return { ...gap }
      })
      const copy: FixtureSeries = { ...item, labels: { ...item.labels }, gaps, ...(item.shape ? { shape: { ...item.shape } } : {}) }
      if (item.shape) {
        validateShape(item.shape)
        if (item.variation || item.trend || item.ripple) throw new Error("A shaped sample series takes its movement from the shape, not from variation, trend or ripple.")
        const identity = `${fixture.metric}|${item.name}|${Object.entries(item.labels).sort(([a], [b]) => a < b ? -1 : 1).map(pair => pair.join("=")).join(",")}`
        seeds.set(copy, shapeSeeds(item.shape, identity))
      }
      return copy
    })
    const traceIds = new Set<string>()
    const traces = fixture.traces?.map(item => {
      validateLabels(item.labels ?? {}, true)
      if (!item.traceId || traceIds.has(item.traceId) || !item.service || !item.operation || !Number.isFinite(item.durationMs) || item.durationMs < 0 || !Number.isFinite(item.offsetSeconds) || item.offsetSeconds < 0)
        throw new Error("Sample traces require unique IDs, a service, operation and nonnegative duration and offset.")
      traceIds.add(item.traceId)
      return { ...item, labels: { ...item.labels } }
    })
    const records = fixture.records === undefined ? undefined : parseRecordFrame(structuredClone(fixture.records))
    const portfolioParameters = fixture.portfolioParameters && { ...fixture.portfolioParameters }
    if (portfolioParameters) {
      if (!records || Object.keys(portfolioParameters).length > 50 || Object.values(portfolioParameters).some(value => !labelPattern.test(value))) throw new Error("Sample portfolio parameters require bounded named record quantities.")
      for (const key of ["stock_code", "quantity", "close", "change", "market_value", "day_change"]) if (!records.columns.some(column => column.key === key)) throw new Error("Sample portfolio records are missing a calculation column.")
    }
    result.set(fixture.metric, { id: fixture.id, metric: fixture.metric, ...(series ? { series } : traces ? { traces } : incidents ? { incidents } : { records }), ...(portfolioParameters ? { portfolioParameters } : {}), ...(fixture.allFilterValues ? { allFilterValues: { ...fixture.allFilterValues } } : {}) })
  }
  return { catalog: result, seeds }
}

/** A bounded fixture selector, deliberately not a PromQL or TraceQL evaluator. */
export function createExampleCatalogQuery(
  fixtures: readonly FixtureDefinition[],
  options: ExampleCatalogQueryOptions = {},
): Pick<InsightsClient, "query" | "metadata"> {
  const { catalog, seeds } = snapshot(fixtures)
  // Read once: two ranges then agree on the day whatever daylight saving does between their ends.
  const zone = (options.utcOffsetMinutes ?? -new Date().getTimezoneOffset()) * 60
  const metricsProvider = options.metricsProviderId ?? "example-prometheus"
  const tracesProvider = options.tracesProviderId ?? "example-tempo"
  const recordsProvider = options.recordsProviderId ?? "example-records"
  if (![metricsProvider, tracesProvider, recordsProvider].every(Boolean) || new Set([metricsProvider, tracesProvider, recordsProvider]).size !== 3)
    throw new Error("Sample metrics, traces and records need distinct provider IDs.")
  function providerKind(id: string) {
    if (id === metricsProvider) return "metrics"
    if (id === tracesProvider) return "traces"
    if (id === recordsProvider) return "records"
    throw new Error("Sample provider not found.")
  }
  function fixtureFor(metric: string, kind: QueryRequest["kind"]) {
    const fixture = catalog.get(metric)
    if (!fixture) throw new Error("Sample query is not in this fixture catalog.")
    if ((kind === "metrics" && !fixture.series) || (kind === "traces" && !fixture.traces) || (kind === "records" && !fixture.records && !fixture.incidents))
      throw new Error("Sample fixture does not support this signal kind.")
    return fixture
  }
  return {
    query: async (request, signal): Promise<QueryResult> => {
      abort(signal)
      if (providerKind(request.providerId) !== request.kind) throw new Error("Sample provider does not support this signal kind.")
      if (![request.start, request.end, request.step].every(Number.isFinite) || request.start < 0 || request.end < request.start || request.step <= 0 || !Number.isFinite(request.end * 1000))
        throw new Error("Sample queries need a finite ordered time range and a positive step.")
      if (request.kind === "records") {
        const { fixture: metric, filters, parameters } = parseRecords(request.query)
        const fixture = fixtureFor(metric, "records")
        if (fixture.incidents && Object.keys(parameters).length) throw new Error("Sample incident records take no parameters.")
        const frame = fixture.incidents ? incidentFrame(fixture.incidents, request.start, request.end, zone, filters) : applyPortfolioParameters(fixture, parameters)
        const columns = new Map(frame.columns.map((column, index) => [column.key, index]))
        for (const key of Object.keys(filters)) if (!columns.has(key)) throw new Error("Sample record filter column is unknown.")
        frame.rows = frame.rows.filter(row => Object.entries(filters).every(([key, value]) => (Object.hasOwn(fixture.allFilterValues ?? {}, key) && fixture.allFilterValues![key] === value) || row[columns.get(key)!] === value))
        return { records: frame, ...(frame.truncated ? { truncated: true } : {}) }
      }
      if (request.kind === "traces") {
        const parsed = parseTrace(request.query)
        const fixture = fixtureFor(parsed.metric, "traces")
        return { traces: fixture.traces!.filter(trace => {
          const timestamp = request.end - trace.offsetSeconds
          return timestamp >= request.start && timestamp <= request.end && [...parsed.labels].every(([key, value]) => {
            const labelKey = key === "resource.service.name" ? "service.name" : key.slice("resource.".length)
            if (Object.hasOwn(fixture.allFilterValues ?? {}, labelKey) && fixture.allFilterValues![labelKey] === value) return true
            return (key === "resource.service.name" ? trace.service : trace.labels?.[labelKey]) === value
          })
        }).map(({ labels: _labels, offsetSeconds, ...trace }) => {
          void _labels
          return { ...trace, startTime: (request.end - offsetSeconds) * 1000 }
        }).sort((a, b) => b.startTime - a.startTime) }
      }
      const objective = parseObjectiveQuery(request.query)
      if (objective) {
        // The card asks for one reading, at the range's end. Its page asks for one at each step.
        const span = request.end - request.start
        const count = request.step >= span ? 1 : Math.min(MAX_OBJECTIVE_STEPS, Math.floor(span / request.step + 1e-6) + 1)
        const ends = Array.from({ length: count }, (_, index) => request.end - (count - 1 - index) * request.step)
        return { series: objective.flatMap(part => {
          abort(signal)
          // An increase over a window is the mean rate of the matching series times the window, read at the window's end.
          const increase = (source: ReturnType<typeof parseMetric>) => {
            const totals = new Map<string, number[]>()
            for (const item of fixtureFor(source.metric, "metrics").series!) {
              const labels: Record<string, string> = { ...item.labels, __name__: source.metric }
              if (item.base === null || ![...source.labels].every(([key, match]) => labelMatches(match, labelOf(labels, key)))) continue
              // A series without the label joins the group that has none, as a sum by that label would put it.
              const group = part.groupBy ? labelOf(labels, part.groupBy) ?? "" : ""
              const shaped = item.shape && seeds.get(item)
              const samples = Math.min(count === 1 ? 2000 : 200, Math.max(2, Math.ceil(part.seconds / 60)))
              const step = part.seconds / (samples - 1)
              const sums = totals.get(group) ?? ends.map(() => 0)
              ends.forEach((end, at) => {
                let sum = 0
                for (let index = 0; index < samples; index++)
                  sum += shaped ? shapeValue(item.shape!, item.base!, shaped, end - part.seconds + index * step, { step, offset: zone }) : item.base!
                sums[at] += sum / samples * part.seconds
              })
              totals.set(group, sums)
            }
            return totals
          }
          const total = increase(part.total), other = part.other ? increase(part.other) : undefined
          return [...total].map(([group, values]) => {
            const points = values.map((value, at) => {
              const against = other?.get(group)?.[at] ?? 0
              const reading = part.part === "total" ? value : part.fromGood ? Math.max(0, value - against) : against
              if (!Number.isFinite(reading)) throw new Error("Sample scaling produced a non-finite value.")
              return { timestamp: ends[at] * 1000, value: reading }
            })
            return { name: `${part.part} ${part.window}`, labels: { slo_part: part.part, slo_window: part.window, ...(part.groupBy && group ? { [part.groupBy]: group } : {}) }, points }
          })
        }) }
      }
      const parsed = parseMetric(request.query)
      const fixture = fixtureFor(parsed.metric, "metrics")
      const wanted = Math.ceil((request.end - request.start) / request.step) + 1
      const count = Math.min(wanted, MAX_POINTS)
      const context = {
        step: count === 1 ? request.step : (request.end - request.start) / (count - 1),
        offset: zone,
      }
      const series = fixture.series!.flatMap((source, index) => {
        const labels: Record<string, string> = { ...source.labels, __name__: fixture.metric }
        if (![...parsed.labels].every(([key, match]) =>
          (Object.hasOwn(fixture.allFilterValues ?? {}, key) && "exact" in match && fixture.allFilterValues![key] === match.exact) ||
          labelMatches(match, labelOf(labels, key)))) return []
        const shaped = source.shape && seeds.get(source)
        const points = Array.from({ length: count }, (_, i) => {
          const fraction = count === 1 ? 1 : i / (count - 1)
          const missing = source.base === null || source.gaps?.some(gap => fraction >= gap.from && fraction <= gap.to)
          const ripple = source.ripple ? source.ripple * rippleAt(fraction, i, index) : 0
          const value = missing ? null
            : shaped ? shapeValue(source.shape!, source.base!, shaped, request.start + (request.end - request.start) * fraction, context) * parsed.factor
            : (source.base! + (source.variation ?? 0) * Math.sin(fraction * 2 * Math.PI + index) + ripple + (source.trend ?? 0) * fraction) * parsed.factor
          if (value !== null && !Number.isFinite(value)) throw new Error("Sample scaling produced a non-finite value.")
          return { timestamp: (request.start + (request.end - request.start) * fraction) * 1000, value }
        })
        return [{ name: source.name, labels, points }]
      })
      return { series, ...(wanted > MAX_POINTS ? { truncated: true } : {}) }
    },
    metadata: async (id, request, signal): Promise<ProviderMetadata> => {
      abort(signal)
      const kind = providerKind(id)
      if (kind === "records") return { values: [] }
      // A dashboard variable asks for label values with a selector; the metric inspector asks with a metric. Both are
      // the same fixture selector here.
      const selected = request.metric ?? request.selector
      const parsed = selected ? parseMetric(selected) : undefined
      if (parsed && parsed.factor !== 1) throw invalidQuery()
      const fixtures = parsed ? [fixtureFor(parsed.metric, kind)] : [...catalog.values()].filter(fixture => kind === "metrics" ? fixture.series !== undefined : fixture.traces !== undefined)
      const rows = fixtures.flatMap<Record<string, string>>(fixture => fixture.series
        ? fixture.series.map(series => ({ ...series.labels, __name__: fixture.metric }))
        : fixture.traces!.map(trace => ({ ...trace.labels, "service.name": trace.service, "paprika.fixture": fixture.metric })))
        .filter(labels => !parsed || [...parsed.labels].every(([key, match]) => labelMatches(match, labelOf(labels, key))))
      const values = (entries: Iterable<string>) => [...new Set(entries)].sort()
      const bounded = (entries: string[]): ProviderMetadata => ({ values: entries.slice(0, MAX_METADATA_VALUES), ...(entries.length > MAX_METADATA_VALUES ? { truncated: true } : {}) })
      if (request.kind === "metrics") return bounded(fixtures.map(fixture => fixture.metric).sort())
      const labelNames = values(rows.flatMap(row => Object.keys(row)))
      if (request.kind === "labels") return bounded(labelNames)
      if (request.kind === "values") return bounded(values(rows.flatMap(row => {
        const value = row[request.label ?? ""]
        return value === undefined ? [] : [value]
      })))
      const end = Math.floor((options.now ?? Date.now)() / 1000)
      return { values: [], series: {
        sample: true, count: rows.length, limit: MAX_METADATA_VALUES, start: Math.max(0, end - 86400), end,
        labels: labelNames.map(name => {
          const entries = values(rows.flatMap(row => row[name] === undefined ? [] : [row[name]]))
          return { name, cardinality: entries.length, values: entries.slice(0, MAX_METADATA_VALUES), ...(entries.length > MAX_METADATA_VALUES ? { valuesTruncated: true } : {}) }
        }),
      } }
    },
  }
}

const WINDOW_SECONDS: Record<string, number> = { s: 1, m: 60, h: 3600, d: 86400, w: 604800 }
const MAX_OBJECTIVE_PARTS = 32
const MAX_OBJECTIVE_STEPS = 200
const MAX_OBJECTIVE_WINDOW = 366 * 86400

/**
 * Reads the one query an SLO objective widget compiles: total and bad increases over each burn window, each relabelled
 * with slo_part and slo_window and joined with "or". The whole text must be exactly that: the parts are rebuilt from
 * what was read and compared with the query, so an expression that only resembles one fails and is never answered
 * with something else. Any other expression is not an objective query and returns undefined.
 */
function parseObjectiveQuery(query: string) {
  if (!query.startsWith("label_replace(label_replace(")) return undefined
  if (query.length > 8192) throw invalidQuery()
  const relabel = (inner: string, part: string, window: string) => `label_replace(label_replace(${inner}, "slo_part", "${part}", "", ""), "slo_window", "${window}", "", "")`
  const parts = [...query.matchAll(/label_replace\(label_replace\((.*?), "slo_part", "(total|bad)", "", ""\), "slo_window", "(\d{1,6})([smhdw])", "", ""\)/g)].map(([, inner, part, count, unit]) => {
    const window = count + unit, seconds = Number(count) * WINDOW_SECONDS[unit]
    const selectors = [...inner.matchAll(/increase\(([^[]+)\[(\d+[smhdw])\]\)/g)]
    if (!selectors.length || selectors.some(selector => selector[2] !== window) || seconds < 1 || seconds > MAX_OBJECTIVE_WINDOW) throw invalidQuery()
    const groupBy = /^(?:clamp_min\()?\(?sum by \(([a-zA-Z_][a-zA-Z0-9_]*)\)\(/.exec(inner)?.[1]
    const sum = (selector: string) => `${groupBy ? `sum by (${groupBy})` : "sum"}(increase(${selector}[${window}]))`
    const fromGood = part === "bad" && inner.startsWith("clamp_min(")
    // A total reads its own selector. A bad part reads the bad selector, or the total and the good one to subtract.
    const total = part === "total" || fromGood ? selectors[0][1] : selectors[1]?.[1] ?? ""
    const other = part === "total" ? undefined : fromGood ? selectors[1]?.[1] ?? "" : selectors[0][1]
    const expected = other === undefined ? sum(total)
      : fromGood ? `clamp_min(${sum(total)} - (${sum(other)} or (0 * ${sum(total)})), 0)`
      : `(${sum(other)} or (0 * ${sum(total)}))`
    if (inner !== expected) throw invalidQuery()
    const read = (selector: string) => {
      const parsed = parseMetric(selector)
      if (parsed.factor !== 1) throw invalidQuery()
      return parsed
    }
    return { text: relabel(inner, part, window), part: part as "total" | "bad", window, seconds, groupBy, total: read(total), other: other === undefined ? undefined : read(other), fromGood }
  })
  if (!parts.length || parts.length > MAX_OBJECTIVE_PARTS || parts.map(part => part.text).join(" or ") !== query) throw invalidQuery()
  return parts
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"] as const

/** What an incident was, and what it did. Chosen by the incident's start, so one incident always reads the same. */
const INCIDENT_STORIES = {
  long: [
    ["Database failover did not complete", "The primary failed and its replica lagged; writes were refused until the replica was promoted by hand."],
    ["Regional network partition", "One region lost its link to the others; its requests failed over slowly and some were dropped."],
    ["Bad configuration push", "A routing change sent traffic to instances that were still starting; it was reverted and the fleet restarted."],
    ["Upstream provider outage", "A third-party provider was down; calls to it failed until traffic moved to the fallback."],
    ["Capacity exhausted", "The fleet reached its scaling limit under sustained load; requests were shed until the limit was raised."],
    ["Certificate expired", "An internal certificate expired; calls between services failed until it was renewed and rolled out."],
  ],
  major: [
    ["Elevated error rate", "A dependency timed out; requests that needed it failed until it recovered."],
    ["Requests timing out upstream", "A third-party provider answered slowly; requests queued and timed out."],
    ["Connection pool exhausted", "Database connections ran out under load; requests waited for a free one."],
    ["Cache cluster failover", "A cache node failed; reads fell through to the database until a replica took over."],
    ["Database failover", "The primary failed over; writes were refused for a few minutes."],
  ],
  minor: [
    ["Latency above objective", "p95 latency rose above its objective."],
    ["Retry storm", "Clients retried failed calls together and doubled the load."],
    ["Slow dependency", "A downstream service answered slowly."],
    ["Queue backlog", "Jobs arrived faster than the workers drained them."],
    ["Cache node replaced", "A cache node restarted cold and missed for a few minutes."],
  ],
} as const

const EVENT_COLUMNS = [
  { key: "started", label: "Started", type: "timestamp" }, { key: "ended", label: "Ended", type: "timestamp" },
  { key: "service", label: "Service", type: "string" }, { key: "title", label: "Event", type: "string" },
  { key: "severity", label: "Severity", type: "string" }, { key: "duration", label: "Duration", type: "number", unit: "min" },
  { key: "state", label: "State", type: "string" }, { key: "kind", label: "Kind", type: "string" }, { key: "detail", label: "What happened", type: "string" },
  { key: "when", label: "Started", type: "string" },
] as const

/**
 * The incidents, and where asked the releases and surges, of each listed scenario as records, newest first. The
 * filters apply before the row limit, so a query for one service or one kind lists the whole of its range.
 */
function incidentFrame(incidents: FixtureIncidents, start: number, end: number, zone: number, filters: Record<string, string | number | boolean | null> = {}): RecordFrame {
  const position = new Map<string, number>(EVENT_COLUMNS.map((column, index) => [column.key, index]))
  for (const key of Object.keys(filters)) if (!position.has(key)) throw new Error("Sample record filter column is unknown.")
  // A year at most, however long the requested range is.
  const from = Math.max(incidents.days === undefined ? start : end - incidents.days * 86400, end - 366 * 86400)
  const iso = (seconds: number) => new Date(Math.round(seconds) * 1000).toISOString()
  // The start on the viewer's clock, such as "1 Dec 12:34".
  const local = (seconds: number) => {
    const date = new Date(Math.round(seconds + zone) * 1000)
    return `${date.getUTCDate()} ${MONTHS[date.getUTCMonth()]} ${String(date.getUTCHours()).padStart(2, "0")}:${String(date.getUTCMinutes()).padStart(2, "0")}`
  }
  const row = (service: string, begin: number, seconds: number, title: string, severity: string, kind: string, detail: string) => ({
    start: begin,
    cells: [iso(begin), iso(begin + seconds), service, title, severity, Math.max(1, Math.round(seconds / 60)), begin + seconds > end ? "Ongoing" : "Resolved", kind, detail, local(begin)],
  })
  const site = incidents.site === undefined ? undefined : siteSeed(incidents.site)
  const rows = incidents.sources.flatMap(source => {
    const seed = scenarioSeed(source.scenario)
    return [
      ...incidentsBetween(seed, from, end).filter(incident => incident.major || !incidents.major).map(incident => {
        const stories = incident.long ? INCIDENT_STORIES.long : incident.major ? INCIDENT_STORIES.major : INCIDENT_STORIES.minor
        const [title, detail] = stories[Math.abs(Math.round(incident.start) ^ seed) % stories.length]
        return row(source.service, incident.start, incident.duration, title, incident.major ? "critical" : "warning", "incident", detail)
      }),
      ...(incidents.releases ? releasesBetween(seed, from, end, zone).map(release => release.bad
        ? row(source.service, release.start, release.badFor, `Release r${release.id} rolled back`, "warning", "release", "Errors rose on the new version; the rollout stopped at 25% and went back.")
        : row(source.service, release.start, release.rollout, `Release r${release.id}`, "info", "release", "Rolled out in four steps: 5%, 25%, 50% and all traffic.")) : []),
      ...(site === undefined ? [] : surgesBetween(site, from, end, zone).map(surge =>
        row(source.service, surge.start, surge.duration, surge.name, "info", "surge", `Traffic reached ${(1 + surge.size).toFixed(1)} times its usual level.`))),
    ]
  }).filter(item => Object.entries(filters).every(([key, value]) => item.cells[position.get(key)!] === value)).sort((a, b) => b.start - a.start)
  return parseRecordFrame({
    columns: EVENT_COLUMNS.map(column => ({ ...column })),
    rows: rows.slice(0, 1000).map(item => item.cells),
    ...(rows.length > 1000 ? { truncated: true } : {}),
  })
}

/** Exact fixture IDs and scalar equality only; this is not SQL or a general JSON query engine. */
function parseRecords(source: string): { fixture: string; filters: Record<string, string | number | boolean | null>; parameters: Record<string, number> } {
  if (source.length > 8192) throw new Error("Sample record query is too large.")
  let value: unknown
  try { value = JSON.parse(source) } catch { throw new Error("Sample record query must be JSON.") }
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("Sample record query must be an object.")
  const object = value as Record<string, unknown>
  if (Object.keys(object).some(key => key !== "fixture" && key !== "filters" && key !== "parameters") || typeof object.fixture !== "string" || !metricPattern.test(object.fixture)) throw new Error("Sample record queries require a catalog fixture and optional scalar filters.")
  const filters = object.filters === undefined ? {} : object.filters
  if (!filters || typeof filters !== "object" || Array.isArray(filters) || Object.keys(filters).length > 32) throw new Error("Sample record filters must be a bounded object.")
  for (const [key, item] of Object.entries(filters)) {
    if (!labelPattern.test(key) || ["__proto__", "prototype", "constructor"].includes(key) || (item !== null && typeof item !== "string" && typeof item !== "number" && typeof item !== "boolean") || (typeof item === "number" && !Number.isFinite(item))) throw new Error("Sample record filters must contain named scalar values.")
  }
  const parameters = object.parameters === undefined ? {} : object.parameters
  if (!parameters || typeof parameters !== "object" || Array.isArray(parameters) || Object.keys(parameters).length > 50 || Object.values(parameters).some(value => typeof value !== "number" || !Number.isFinite(value) || value < 0 || value > 1_000_000)) throw new Error("Sample portfolio quantities must be bounded finite numbers.")
  return { fixture: object.fixture, filters: filters as Record<string, string | number | boolean | null>, parameters: parameters as Record<string, number> }
}

function applyPortfolioParameters(fixture: FixtureDefinition, parameters: Record<string, number>): RecordFrame {
  const frame = structuredClone(fixture.records!)
  const required = Object.values(fixture.portfolioParameters ?? {})
  if (Object.keys(parameters).length !== required.length || required.some(key => !Object.hasOwn(parameters, key))) throw new Error("Sample record parameters must exactly match the declared portfolio quantities.")
  if (!fixture.portfolioParameters) return frame
  const index = (key: string) => frame.columns.findIndex(column => column.key === key)
  const stock = index("stock_code"), quantity = index("quantity"), close = index("close"), change = index("change"), value = index("market_value"), delta = index("day_change")
  frame.rows.forEach(row => {
    const key = String(row[stock])
    if (!Object.hasOwn(fixture.portfolioParameters!, key)) throw new Error("Sample portfolio row is missing its declared quantity parameter.")
    const amount = parameters[fixture.portfolioParameters![key]]
    row[quantity] = amount
    row[value] = typeof row[close] === "number" ? row[close] * amount : null
    row[delta] = typeof row[change] === "number" ? row[change] * amount : null
  })
  return parseRecordFrame(frame)
}
