import { ROOT_CONTEXT, SpanKind, SpanStatusCode, type Histogram, type Tracer } from "@opentelemetry/api"
import { resourceFromAttributes } from "@opentelemetry/resources"
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-http"
import { BatchSpanProcessor, TraceIdRatioBasedSampler, TracerProvider } from "@opentelemetry/sdk-trace"
import { MeterProvider, PeriodicExportingMetricReader } from "@opentelemetry/sdk-metrics"
import { AggregationTemporalityPreference, OTLPMetricExporter } from "@opentelemetry/exporter-metrics-otlp-http"

interface BrowserInstruments {
  tracer: Tracer
  duration: Histogram
}

export function browserInstruments(endpoint: string, sampleRatio: number) {
  const exporter = new OTLPTraceExporter({ url: endpoint })
  const resource = resourceFromAttributes({ "service.name": "paprika-web" })
  const provider = new TracerProvider({
    resource,
    sampler: new TraceIdRatioBasedSampler(sampleRatio),
    spanProcessors: [new BatchSpanProcessor({ exporter, maxQueueSize: 128, maxExportBatchSize: 16 })],
  })
  const metricExporter = new OTLPMetricExporter({
    url: new URL("metrics", endpoint).href, temporalityPreference: AggregationTemporalityPreference.DELTA,
  })
  const meter = new MeterProvider({ resource, readers: [new PeriodicExportingMetricReader({
    exporter: metricExporter, exportIntervalMillis: 30_000, exportTimeoutMillis: 5_000,
  })] })
  const duration = meter.getMeter("paprika/console").createHistogram("paprika.console.request.duration", {
    unit: "s", advice: { explicitBucketBoundaries: [0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 15, 30] },
  })
  return { tracer: provider.getTracer("paprika/console"), duration }
}

// Measure a real request attempt through response headers, including failures.
export async function traceFetch({ tracer, duration }: BrowserInstruments, input: RequestInfo | URL, init: RequestInit, name: string) {
  const start = performance.now()
  let outcome = "network_error"
  const span = tracer.startSpan(name, { kind: SpanKind.CLIENT }, ROOT_CONTEXT)
  try {
    const headers = new Headers(init.headers ?? (input instanceof Request ? input.headers : undefined))
    const { traceId, spanId, traceFlags } = span.spanContext()
    headers.set("traceparent", `00-${traceId}-${spanId}-${traceFlags.toString(16).padStart(2, "0")}`)
    const response = await fetch(input, { ...init, headers, redirect: "error" })
    outcome = response.status >= 400 ? "http_error" : "ok"
    span.setAttribute("http.response.status_code", response.status)
    if (response.status >= 400) span.setStatus({ code: SpanStatusCode.ERROR })
    return response
  } catch (error) {
    span.setStatus({ code: SpanStatusCode.ERROR })
    throw error
  } finally {
    span.end()
    duration.record((performance.now() - start) / 1000, { operation: name, outcome })
  }
}
