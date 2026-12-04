import type { Dashboard } from "./schema"

export type Recording = Extract<NonNullable<Dashboard["traceCapture"]>, { spans: unknown }>
export const emptyTraceFilters = { status: "", http: "", minMs: "", maxMs: "" }
export type TraceFilters = typeof emptyTraceFilters

export function traceFilterError({ http, minMs, maxMs }: TraceFilters) {
  if (http && !/^[1-5](?:\d{2}|xx)$/i.test(http)) return "Enter an HTTP code such as 503 or a class such as 5xx."
  if ([minMs, maxMs].some(value => value && (!/^\d+(?:\.\d+)?$/.test(value) || !Number.isFinite(Number(value))))) return "Enter a non-negative duration in milliseconds."
  if (minMs && maxMs && Number(minMs) > Number(maxMs)) return "Minimum duration must be at most the maximum."
}

function httpBounds(http: string): [number, number] {
  return /xx$/i.test(http) ? [Number(http[0]) * 100, Number(http[0]) * 100 + 99] : [Number(http), Number(http)]
}

export function traceSearchQuery(filters: TraceFilters, service: string, operation: string) {
  const error = traceFilterError(filters)
  if (error) throw new Error(error)
  const terms = []
  if (service.trim()) terms.push(`resource.service.name = ${JSON.stringify(service.trim())}`)
  if (operation.trim()) terms.push(`name = ${JSON.stringify(operation.trim())}`)
  if (filters.status === "error" || filters.status === "ok") terms.push(`status = ${filters.status}`)
  if (filters.http) {
    const [lo, hi] = httpBounds(filters.http)
    terms.push(lo === hi ? `span.http.response.status_code = ${lo}` : `span.http.response.status_code >= ${lo} && span.http.response.status_code <= ${hi}`)
  }
  if (filters.minMs) terms.push(`trace:duration >= ${filters.minMs}ms`)
  if (filters.maxMs) terms.push(`trace:duration <= ${filters.maxMs}ms`)
  return terms.length ? `{ ${terms.join(" && ")} }` : "{}"
}

export function recordingSummary(item: Recording) {
  const startTime = Math.min(...item.spans.map(span => span.startTime))
  const end = Math.max(...item.spans.map(span => span.startTime + span.durationMs))
  const httpCodes = [...new Set(item.spans.flatMap(span => span.httpStatus === undefined ? [] : [span.httpStatus]))].sort((a, b) => a - b)
  const status = item.spans.some(span => span.status === "error") ? "error" : item.spans.every(span => span.status === "ok") ? "ok" : "unknown"
  return { traceId: item.traceId, service: item.source, operation: item.title, durationMs: end - startTime, startTime, status, httpCodes }
}

export function matchesRecording(item: Recording, summary: ReturnType<typeof recordingSummary>, filters: TraceFilters, search: string, from: number, before: number) {
  if (summary.startTime < from || summary.startTime >= before ||
      (filters.minMs && summary.durationMs < Number(filters.minMs)) ||
      (filters.maxMs && summary.durationMs > Number(filters.maxMs))) return false
  const needle = search.trim().toLowerCase()
  const inTitle = [item.traceId, item.source, item.title, item.description].some(value => value.toLowerCase().includes(needle))
  const code = filters.http ? httpBounds(filters.http) : undefined
  return item.spans.some(span =>
    (!filters.status || span.status === filters.status) &&
    (!code || (span.httpStatus !== undefined && span.httpStatus >= code[0] && span.httpStatus <= code[1])) &&
    (inTitle || [span.service, span.operation, span.spanId].some(value => value.toLowerCase().includes(needle))))
}
