import type { QueryRequest, QueryResult } from "../schema"
import type { MockQueryOverride, MockScenarioId } from "./types"

/** Fast deterministic FNV-1a 32-bit string hash. */
export function hashString(input: string): number {
  let hash = 2166136261
  for (let i = 0; i < input.length; i++) {
    hash ^= input.charCodeAt(i)
    hash = Math.imul(hash, 16777619)
  }
  return hash >>> 0
}

/** Deterministic Mulberry32 PRNG returning values in [0, 1). */
export function createRng(seed: number): () => number {
  let state = seed >>> 0
  return () => {
    state = (state + 0x6d2b79f5) >>> 0
    let t = Math.imul(state ^ (state >>> 15), 1 | state)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

/** Deterministic centered noise in [-amplitude, +amplitude] for a given seed, key, and point index. */
export function seededWaveNoise(seed: number, key: string, index: number, amplitude: number): number {
  const h = hashString(`${seed}:${key}:${index}`)
  return ((h % 2001) / 1000 - 1) * amplitude
}

/** Smooth Gaussian bell curve centered at centerRatio (0..1) with width sigma. */
function bellCurve(index: number, total: number, centerRatio: number, sigma: number): number {
  if (total <= 1) return 1
  const t = index / (total - 1)
  const d = (t - centerRatio) / sigma
  return Math.exp(-0.5 * d * d)
}

function classifyMetricKind(query: string): "availability" | "error" | "latency" | "saturation" | "rate" {
  const q = query.toLowerCase()
  if (/^\s*up\b/.test(q) || q.includes("availability") || q.includes("healthy") || q.includes("ready")) {
    return "availability"
  }
  if (q.includes("5..") || q.includes("error") || q.includes("fail") || q.includes("drop") || q.includes("5xx")) {
    return "error"
  }
  if (q.includes("duration") || q.includes("latency") || q.includes("histogram_quantile") || q.includes("rtt") || q.includes("seconds")) {
    return "latency"
  }
  if (q.includes("cpu") || q.includes("memory") || q.includes("mem") || q.includes("disk") || q.includes("saturation") || q.includes("util")) {
    return "saturation"
  }
  return "rate"
}

/**
 * Generates realistic synthetic time-series data for arbitrary user-authored PromQL queries
 * not present in the static repository fixture catalog, ensuring the Query Builder and Explorer
 * always respond with meaningful multi-series data.
 */
export function synthesizeCustomQueryResult(
  request: QueryRequest,
  seed: number,
): QueryResult {
  const key = `${request.providerId}:${request.query}`
  const rng = createRng(hashString(`${seed}:${key}`))

  if (request.kind === "traces") {
    const services = ["api-gateway", "checkout", "payments", "inventory", "auth-service"]
    const ops = ["GET /v1/orders", "POST /v1/checkout", "POST /v1/charge", "GET /v1/stock", "POST /v1/token"]
    const count = 6
    return {
      traces: Array.from({ length: count }, (_, idx) => {
        const durationMs = Math.round(45 + rng() * 480)
        return {
          traceId: `${hashString(`${seed}:trace:${idx}`).toString(16).padStart(8, "0")}${hashString(`${key}:${idx}`).toString(16).padStart(8, "0")}`,
          service: services[idx % services.length],
          operation: ops[idx % ops.length],
          durationMs,
          startTime: Math.round((request.end - (idx + 1) * 14) * 1000),
          status: durationMs > 380 ? "error" : "ok",
        }
      }),
    }
  }

  const metricKind = classifyMetricKind(request.query)
  const labelNames = ["api-gateway", "checkout", "payments"]
  const pointCount = 91
  const span = Math.max(60, request.end - request.start)
  const baseValue =
    metricKind === "availability"
      ? 1
      : metricKind === "error"
        ? 0.25
        : metricKind === "latency"
          ? 64
          : metricKind === "saturation"
            ? 58
            : 420

  return {
    series: labelNames.map((service, sIdx) => {
      const seriesMultiplier = metricKind === "availability" ? 1 : 0.72 + sIdx * 0.28 + rng() * 0.15
      const phase = rng() * Math.PI * 2
      return {
        name: service,
        labels: { service, cluster: sIdx % 2 === 0 ? "prod-us-east" : "prod-eu-west" },
        points: Array.from({ length: pointCount }, (_, i) => {
          const timestamp = Math.round((request.start + (span * i) / (pointCount - 1)) * 1000)
          if (metricKind === "availability") {
            return { timestamp, value: 1 }
          }
          const wave = 1 + 0.12 * Math.sin(i * 0.16 + phase) + 0.05 * Math.cos(i * 0.43 + sIdx)
          const jitter = 1 + seededWaveNoise(seed, `${key}:${service}`, i, 0.04)
          const raw = baseValue * seriesMultiplier * wave * jitter
          const clamped = metricKind === "saturation" ? Math.min(99.5, Math.max(5, raw)) : Math.max(0, raw)
          return { timestamp, value: Number(clamped.toFixed(3)) }
        }),
      }
    }),
  }
}

/** Finds the first enabled query override matching the request query string. */
export function findMatchingOverride(
  query: string,
  overrides: readonly MockQueryOverride[],
): MockQueryOverride | undefined {
  for (const rule of overrides) {
    if (!rule.enabled || !rule.match.trim()) continue
    const pattern = rule.match.trim()
    if (query.toLowerCase().includes(pattern.toLowerCase())) {
      return rule
    }
    try {
      if (new RegExp(pattern, "i").test(query)) return rule
    } catch {
      // Invalid regex falls back to substring check already done above.
    }
  }
  return undefined
}

/**
 * Applies deterministic scenario transformations and optional custom override rules
 * to any QueryResult (metrics, traces, or records).
 */
export function applyScenarioAndOverrides(
  baseResult: QueryResult,
  request: QueryRequest,
  scenario: MockScenarioId,
  seed: number,
  override?: MockQueryOverride,
): QueryResult {
  if (scenario === "empty") {
    return {
      ...(baseResult.series ? { series: [] } : {}),
      ...(baseResult.traces ? { traces: [] } : {}),
      ...(baseResult.records
        ? { records: { ...baseResult.records, rows: [] } }
        : {}),
      diagnostics: baseResult.diagnostics,
    }
  }

  const metricKind = classifyMetricKind(request.query)
  const seedShift = seed === 42 ? 0 : seededWaveNoise(seed, request.query, 0, 0.06)

  let result: QueryResult = baseResult

  if (baseResult.series) {
    result = {
      ...result,
      series: baseResult.series.map((series, sIdx) => {
        const total = series.points.length
        return {
          ...series,
          points: series.points.map((pt, i) => {
            if (pt.value === null || !Number.isFinite(pt.value)) return pt
            let v: number = pt.value

            if (scenario === "nominal") {
              if (seed !== 42 && metricKind !== "availability") {
                v = Math.max(0, v * (1 + seedShift + seededWaveNoise(seed, series.name, i, 0.025)))
              }
            } else if (scenario === "latency-spike") {
              const surge = bellCurve(i, total, 0.65, 0.14)
              if (metricKind === "latency") {
                v = v * (1.25 + 3.1 * surge) + 45 * surge
              } else if (metricKind === "error") {
                v = v * (1.4 + 4.0 * surge) + 0.8 * surge
              } else if (metricKind === "rate") {
                v = v * (1 - 0.18 * surge)
              }
            } else if (scenario === "degraded-node") {
              const ramp = bellCurve(i, total, 0.78, 0.22)
              if (metricKind === "availability") {
                if (sIdx % 2 === 1 && i > Math.floor(total * 0.55) && i < Math.floor(total * 0.88)) {
                  v = 0
                }
              } else if (metricKind === "saturation") {
                v = Math.min(99.2, Math.max(v, 72) + 24 * ramp)
              } else if (metricKind === "latency") {
                v = v * (1.5 + 1.4 * ramp)
              } else if (metricKind === "error") {
                v = v * (2.2 + 3.5 * ramp) + 1.4 * ramp
              } else {
                v = v * (1 - 0.25 * ramp)
              }
            } else if (scenario === "incident-outage") {
              const outageWave = i >= Math.floor(total * 0.45) ? 1 : bellCurve(i, total, 0.45, 0.08)
              if (metricKind === "availability") {
                if (sIdx < Math.max(1, Math.ceil((baseResult.series?.length ?? 1) * 0.5)) && i >= Math.floor(total * 0.48)) {
                  v = 0
                }
              } else if (metricKind === "error") {
                v = Math.min(95, Math.max(v * 8, 18.5) * outageWave + v * (1 - outageWave))
              } else if (metricKind === "latency") {
                v = v * (1 + 4.8 * outageWave) + 180 * outageWave
              } else if (metricKind === "rate") {
                v = Math.max(0, v * (1 - 0.58 * outageWave))
              } else {
                v = Math.min(99.8, v * (1 + 0.45 * outageWave))
              }
            }

            if (override) {
              if (override.mode === "scale") {
                v = v * (override.factor ?? 1)
              } else if (override.mode === "constant") {
                v = override.constantValue ?? 0
              }
            }

            return { timestamp: pt.timestamp, value: Number(v.toFixed(4)) }
          }),
        }
      }),
    }
  }

  if (baseResult.traces) {
    result = {
      ...result,
      traces: baseResult.traces.map((trace, idx) => {
        let durationMs = trace.durationMs
        let status = trace.status
        if (scenario === "latency-spike") {
          durationMs = Math.round(durationMs * (2.2 + (idx % 3) * 0.65) + 190)
          if (durationMs > 650) status = "error"
        } else if (scenario === "degraded-node") {
          durationMs = Math.round(durationMs * 1.7 + 90)
          if (idx % 2 === 1) status = "error"
        } else if (scenario === "incident-outage") {
          durationMs = Math.round(durationMs * 3.4 + 420)
          status = idx % 3 === 0 ? "ok" : "error"
        }
        if (override?.mode === "scale") {
          durationMs = Math.round(durationMs * (override.factor ?? 1))
        } else if (override?.mode === "constant") {
          durationMs = Math.round(override.constantValue ?? durationMs)
        }
        return { ...trace, durationMs, status }
      }),
    }
  }

  return result
}
