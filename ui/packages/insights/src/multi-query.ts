import type { QueryResult } from "./schema"

export type Series = NonNullable<QueryResult["series"]>[number]

export interface MultiQuerySourceInput {
  refId: string
  label: string
  providerId: string
  query: string
  kind: "metrics" | "records"
}

export interface ExpressionResult {
  series: Series[]
  alignedTimestamps: number[]
  summary: {
    latest?: number
    min?: number
    max?: number
    mean?: number
    anomalies: number
  }
  error?: string
}

/**
 * Normalizes a QueryResult (metrics series OR tabular records with numeric column) into a
 * single timestamp-indexed numeric map for cross-source alignment and expression math.
 */
export function extractNumericTimeline(
  result: QueryResult | undefined,
  fallbackTimestamps: readonly number[] = [],
): Map<number, number> {
  const map = new Map<number, number>()
  if (!result) return map
  if (result.series && result.series.length > 0) {
    // Aggregate multiple series at the same timestamp using arithmetic sum so multi-series rates compose cleanly
    const sums = new Map<number, number>()
    for (const entry of result.series) {
      for (const pt of entry.points) {
        if (typeof pt.value === "number" && Number.isFinite(pt.value)) {
          sums.set(pt.timestamp, (sums.get(pt.timestamp) ?? 0) + pt.value)
        }
      }
    }
    return sums
  }
  if (result.records && result.records.rows.length > 0) {
    const numCol = result.records.columns.findIndex((c) => c.type === "number")
    if (numCol < 0) return map
    const tsCol = result.records.columns.findIndex((c) => c.type === "timestamp")
    result.records.rows.forEach((row, idx) => {
      const val = row[numCol]
      if (typeof val !== "number" || !Number.isFinite(val)) return
      let ts = fallbackTimestamps[idx]
      if (tsCol >= 0) {
        const raw = row[tsCol]
        const parsed = typeof raw === "number" ? raw : typeof raw === "string" ? Date.parse(raw) : NaN
        if (Number.isFinite(parsed)) ts = parsed
      }
      if (ts !== undefined && Number.isFinite(ts)) {
        map.set(ts, val)
      }
    })
  }
  return map
}

function rollingAverage(values: readonly (number | null)[], windowSize: number): (number | null)[] {
  const w = Math.max(1, Math.min(50, Math.round(windowSize)))
  return values.map((_, idx) => {
    let sum = 0
    let count = 0
    for (let j = Math.max(0, idx - w + 1); j <= idx; j++) {
      const v = values[j]
      if (v !== null && Number.isFinite(v)) {
        sum += v
        count++
      }
    }
    return count > 0 ? Number((sum / count).toFixed(4)) : null
  })
}

function zScoreAnomaly(values: readonly (number | null)[]): (number | null)[] {
  const valid = values.filter((v): v is number => v !== null && Number.isFinite(v))
  if (valid.length < 3) return values.map(() => 0)
  const mean = valid.reduce((a, b) => a + b, 0) / valid.length
  const variance = valid.reduce((acc, v) => acc + (v - mean) ** 2, 0) / valid.length
  const std = Math.sqrt(variance) || 1
  return values.map((v) => (v === null ? null : Number(((v - mean) / std).toFixed(3))))
}

/**
 * Safe recursive-descent arithmetic evaluator supporting refIds (`A`, `B`, `C`...),
 * parentheses, `+ - * /`, and unary minus — zero `eval` or `Function`.
 */
function evaluateArithmetic(expr: string, vars: Record<string, number | null>): number | null {
  const tokens = expr.match(/[A-Za-z_][A-Za-z0-9_]*|\d+(?:\.\d+)?|[+\-*/()]/g)
  if (!tokens || tokens.length === 0) return null
  let pos = 0

  const peek = () => tokens[pos]
  const consume = () => tokens[pos++]

  function parseExpr(): number | null {
    let left = parseTerm()
    while (peek() === "+" || peek() === "-") {
      const op = consume()
      const right = parseTerm()
      if (left === null || right === null) left = null
      else left = op === "+" ? left + right : left - right
    }
    return left
  }

  function parseTerm(): number | null {
    let left = parseFactor()
    while (peek() === "*" || peek() === "/") {
      const op = consume()
      const right = parseFactor()
      if (left === null || right === null) left = null
      else if (op === "/") left = right === 0 ? null : left / right
      else left = left * right
    }
    return left
  }

  function parseFactor(): number | null {
    const tok = peek()
    if (!tok) return null
    if (tok === "-") {
      consume()
      const inner = parseFactor()
      return inner === null ? null : -inner
    }
    if (tok === "(") {
      consume()
      const inner = parseExpr()
      if (peek() === ")") consume()
      return inner
    }
    if (/^\d/.test(tok)) {
      consume()
      return Number(tok)
    }
    if (/^[A-Za-z_]/.test(tok)) {
      consume()
      return tok in vars ? vars[tok] : null
    }
    return null
  }

  const out = parseExpr()
  if (pos !== tokens.length) return null
  return out !== null && Number.isFinite(out) ? Number(out.toFixed(4)) : null
}

/**
 * Evaluates a cross-source expression across named query results (`A`, `B`, ...).
 * Supports arithmetic expressions (`A / B`, `(A - B) / B * 100`, `A + B`),
 * `rolling_avg(A, 5)`, and `anomaly_zscore(A)`.
 */
export function evaluateMultiQueryExpression(
  expression: string,
  inputs: Record<string, QueryResult | undefined>,
  outputLabel = "Expression",
): ExpressionResult {
  const trimmed = expression.trim()
  if (!trimmed) {
    return {
      series: [],
      alignedTimestamps: [],
      summary: { anomalies: 0 },
      error: "Enter an expression such as A / B, (A - B) / B * 100, rolling_avg(A, 5), or anomaly_zscore(A).",
    }
  }

  // First extract all metric timelines to discover the authoritative aligned timestamp grid
  const firstMetricGrid: number[] = []
  for (const res of Object.values(inputs)) {
    if (res?.series?.[0]?.points?.length) {
      for (const pt of res.series[0].points) firstMetricGrid.push(pt.timestamp)
      break
    }
  }

  const timelines: Record<string, Map<number, number>> = {}
  const timestampSet = new Set<number>()
  for (const [refId, res] of Object.entries(inputs)) {
    const timeline = extractNumericTimeline(res, firstMetricGrid)
    timelines[refId] = timeline
    for (const ts of timeline.keys()) timestampSet.add(ts)
  }

  const alignedTimestamps = [...timestampSet].sort((a, b) => a - b)
  if (alignedTimestamps.length === 0) {
    return {
      series: [],
      alignedTimestamps: [],
      summary: { anomalies: 0 },
      error: "Run at least one query returning numeric values to evaluate the expression.",
    }
  }

  // Helper to read a refId's value at timestamp ts (with nearest-sample tolerance up to 1 step)
  const stepMs =
    alignedTimestamps.length > 1
      ? Math.max(1000, alignedTimestamps[1] - alignedTimestamps[0])
      : 60_000
  const lookup = (refId: string, ts: number): number | null => {
    const map = timelines[refId]
    if (!map || map.size === 0) return null
    if (map.has(ts)) return map.get(ts)!
    let closestVal: number | null = null
    let closestDist = stepMs * 1.25
    for (const [sampleTs, sampleVal] of map.entries()) {
      const dist = Math.abs(sampleTs - ts)
      if (dist <= closestDist) {
        closestDist = dist
        closestVal = sampleVal
      }
    }
    return closestVal
  }

  let computedValues: (number | null)[] = []
  const rollingMatch = trimmed.match(/^rolling_avg\(\s*([A-Za-z_][A-Za-z0-9_]*)\s*,\s*(\d+)\s*\)$/i)
  const anomalyMatch = trimmed.match(/^anomaly_zscore\(\s*([A-Za-z_][A-Za-z0-9_]*)\s*\)$/i)

  if (rollingMatch) {
    const refId = rollingMatch[1]
    const win = Number(rollingMatch[2])
    const base = alignedTimestamps.map((ts) => lookup(refId, ts))
    computedValues = rollingAverage(base, win)
  } else if (anomalyMatch) {
    const refId = anomalyMatch[1]
    const base = alignedTimestamps.map((ts) => lookup(refId, ts))
    computedValues = zScoreAnomaly(base)
  } else {
    computedValues = alignedTimestamps.map((ts) => {
      const vars: Record<string, number | null> = {}
      for (const refId of Object.keys(timelines)) {
        vars[refId] = lookup(refId, ts)
      }
      return evaluateArithmetic(trimmed, vars)
    })
  }

  const validVals = computedValues.filter((v): v is number => v !== null && Number.isFinite(v))
  if (validVals.length === 0) {
    return {
      series: [],
      alignedTimestamps,
      summary: { anomalies: 0 },
      error: `Expression "${trimmed}" produced no finite values. Check query IDs (e.g. A, B) and syntax.`,
    }
  }

  const mean = validVals.reduce((a, b) => a + b, 0) / validVals.length
  const zScores = zScoreAnomaly(computedValues)
  const anomalies = zScores.filter((z) => z !== null && Math.abs(z) >= 2.0).length

  const points = alignedTimestamps.map((ts, idx) => ({
    timestamp: ts,
    value: computedValues[idx],
  }))

  return {
    series: [
      {
        name: `${outputLabel} (${trimmed})`,
        labels: { expression: trimmed },
        points,
      },
    ],
    alignedTimestamps,
    summary: {
      latest: validVals[validVals.length - 1],
      min: Math.min(...validVals),
      max: Math.max(...validVals),
      mean: Number(mean.toFixed(3)),
      anomalies,
    },
  }
}
