import { afterEach, expect, it, vi } from "vitest"
import { InMemorySpanExporter, SimpleSpanProcessor, TracerProvider } from "@opentelemetry/sdk-trace"
import { SpanKind, SpanStatusCode } from "@opentelemetry/api"
import { consoleOperation } from "./console-tracing"
import { traceFetch } from "./console-tracing-sdk"

afterEach(() => vi.unstubAllGlobals())

it("only names Paprika operations, excluding identifiers and the collector", () => {
  const origin = "https://paprika.example"
  expect(consoleOperation("/api/insights/dashboards/private?token=sensitive", origin)).toBe("console.insights.dashboards")
  expect(consoleOperation("/paprika.v1.PaprikaService/ListWorkloads", origin)).toBe("console.rpc.ListWorkloads")
  for (const path of ["https://foreign.example/api/insights/query", "/auth/token", "/telemetry/v1/traces", "/api/insights/unknown"]) {
    expect(consoleOperation(path, origin)).toBeUndefined()
  }
})

it("propagates the exported SDK span, preserves authorization and records a failed attempt", async () => {
  const exporter = new InMemorySpanExporter()
  const provider = new TracerProvider({ spanProcessors: [new SimpleSpanProcessor({ exporter })] })
  const fetcher = vi.fn().mockResolvedValue(new Response(null, { status: 503 }))
  vi.stubGlobal("fetch", fetcher)
  const tracer = provider.getTracer("test")
  const record = vi.fn()
  const instruments = { tracer, duration: { record } }
  const init = { method: "POST", headers: { Authorization: "Bearer fixture" }, body: "private query" }
  await traceFetch(instruments, "/api/insights/query", init, "console.insights.query")
  fetcher.mockRejectedValueOnce(new Error("private failure detail"))
  await expect(traceFetch(instruments, "/api/insights/query", init, "console.insights.query")).rejects.toThrow()
  await provider.forceFlush()
  const spans = exporter.getFinishedSpans()
  expect(spans).toHaveLength(2)
  const span = spans[0]
  const {traceId, spanId} = span.spanContext()
  expect(fetcher.mock.calls[0][1].headers.get("traceparent")).toBe(`00-${traceId}-${spanId}-01`)
  expect(fetcher.mock.calls[0][1].headers.get("Authorization")).toBe("Bearer fixture")
  expect(span.kind).toBe(SpanKind.CLIENT)
  expect(span.attributes).toEqual({ "http.response.status_code": 503 })
  expect(spans.map(s => s.status.code)).toEqual([SpanStatusCode.ERROR, SpanStatusCode.ERROR])
  expect(spans[1].events).toHaveLength(0)
  expect(record.mock.calls.map(([,labels]) => labels)).toEqual([
    { operation: "console.insights.query", outcome: "http_error" },
    { operation: "console.insights.query", outcome: "network_error" },
  ])
  await provider.shutdown()
})
