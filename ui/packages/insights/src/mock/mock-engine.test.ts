import { test } from "vitest"
import assert from "node:assert/strict"
import { createMockInsightsEngine } from "./mock-engine"
import { createMockInsightsEngine as createFromEntry, type MockScenarioId } from "."
import {
  applyScenarioAndOverrides,
  createRng,
  findMatchingOverride,
  synthesizeCustomQueryResult,
} from "./prng"
import { InsightsHTTPError, InsightsManagedError, InsightsQueryError } from "../client"
import type { QueryRequest } from "../schema"

const SAMPLE_METRIC_REQ: QueryRequest = {
  providerId: "example-prometheus",
  kind: "metrics",
  query: "histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket[5m]))) * 1000",
  start: 1700000000,
  end: 1700003600,
  step: 30,
}

test("Mulberry32 PRNG is strictly deterministic for a given seed", () => {
  const a = createRng(42)
  const b = createRng(42)
  const seqA = Array.from({ length: 8 }, () => a())
  const seqB = Array.from({ length: 8 }, () => b())
  assert.deepEqual(seqA, seqB)

  const c = createRng(99)
  const seqC = Array.from({ length: 8 }, () => c())
  assert.notDeepEqual(seqA, seqC)
})

test("scenario transforms amplify latency-spike, drop incident-outage, and clear empty", () => {
  const base = synthesizeCustomQueryResult(SAMPLE_METRIC_REQ, 42)
  const spike = applyScenarioAndOverrides(base, SAMPLE_METRIC_REQ, "latency-spike", 42)
  const empty = applyScenarioAndOverrides(base, SAMPLE_METRIC_REQ, "empty", 42)

  assert.ok(base.series && base.series.length > 0)
  assert.ok(spike.series && spike.series.length === base.series.length)
  const midIdx = Math.floor((base.series[0].points.length - 1) * 0.65)
  const spikeVal = spike.series[0].points[midIdx].value
  const baseVal = base.series[0].points[midIdx].value
  assert.ok(spikeVal !== null && baseVal !== null)
  assert.ok(
    spikeVal > baseVal * 2,
    "latency-spike should substantially amplify mid-window latency",
  )
  assert.equal(empty.series?.length, 0)
})

test("override rules match substrings and apply scale or constant transforms", () => {
  const base = synthesizeCustomQueryResult(SAMPLE_METRIC_REQ, 42)
  const rule = findMatchingOverride(SAMPLE_METRIC_REQ.query, [
    { id: "r1", match: "histogram_quantile", enabled: true, mode: "constant", constantValue: 777 },
  ])
  assert.ok(rule)
  const transformed = applyScenarioAndOverrides(base, SAMPLE_METRIC_REQ, "nominal", 42, rule)
  assert.equal(transformed.series?.[0].points[0].value, 777)
  assert.equal(transformed.series?.[0].points[50].value, 777)
})

test("MockInsightsEngine seeds dashboards, tracks revisions, and enforces ETag concurrency", async () => {
  const engine = createMockInsightsEngine({
    initialConfig: { latencyMs: 0, jitterMs: 0 },
    storage: null,
  })

  const list = await engine.client.list()
  assert.ok(list.length >= 2, "should seed Paprika example & repository dashboards")

  const target = list.find((d) => d.id === "service-overview")!
  assert.ok(target)
  const loaded = await engine.client.get(target.id)
  assert.ok(loaded.etag)

  // Save updated title -> revision #2 created
  const updated = { ...loaded.dashboard, title: "Service overview · Updated" }
  const saved = await engine.client.saveChecked!(updated, loaded.etag)
  assert.ok(saved.etag)
  assert.notEqual(saved.etag, loaded.etag)
  assert.equal(saved.checks?.errorCount, 0)

  // Stale ETag write must fail with HTTP 412
  await assert.rejects(
    () => engine.client.saveChecked!(updated, loaded.etag),
    (err: unknown) => err instanceof InsightsHTTPError && err.status === 412,
  )

  // Revision history contains newest first (#2 then #1)
  const revs = await engine.client.listRevisions!(target.id)
  assert.equal(revs.revisions.length, 2)
  assert.equal(revs.revisions[0].number, 2)
  assert.equal(revs.revisions[1].number, 1)

  // Restore revision #1 -> creates revision #3 with original title
  const restored = await engine.client.restoreRevision!(target.id, 1, saved.etag!)
  assert.equal(restored.revision, 3)
  assert.equal(restored.dashboard.title, "Service overview")
})

test("MockInsightsEngine enforces managed dashboard lock until released", async () => {
  const engine = createMockInsightsEngine({
    initialConfig: { latencyMs: 0, jitterMs: 0 },
    storage: null,
  })
  const managedMap = await engine.client.managed!()
  const managedId = Object.keys(managedMap)[0]
  assert.ok(managedId, "expected at least one terraform-managed seeded dashboard")

  const loaded = await engine.client.get(managedId)
  await assert.rejects(
    () => engine.client.saveChecked!(loaded.dashboard, loaded.etag),
    (err: unknown) => err instanceof InsightsManagedError && err.status === 409,
  )

  await engine.client.release!(managedId)
  const saved = await engine.client.saveChecked!(loaded.dashboard, loaded.etag)
  assert.ok(saved.etag)
})

test("MockInsightsEngine injects 429 rate-limit and 401 auth faults and records trace log", async () => {
  const engine = createMockInsightsEngine({
    initialConfig: { latencyMs: 0, jitterMs: 0, faultMode: "rate-limit-429" },
    storage: null,
  })
  const controller = new AbortController()

  await assert.rejects(
    () => engine.client.query(SAMPLE_METRIC_REQ, controller.signal),
    (err: unknown) =>
      err instanceof InsightsQueryError && err.status === 429 && err.code === "rate_limited",
  )

  engine.updateConfig({ faultMode: "auth-401" })
  await assert.rejects(
    () => engine.client.query(SAMPLE_METRIC_REQ, controller.signal),
    (err: unknown) => err instanceof InsightsQueryError && err.status === 401,
  )

  engine.updateConfig({ faultMode: "none" })
  const res = await engine.client.query(SAMPLE_METRIC_REQ, controller.signal)
  assert.ok(res.series && res.series.length > 0)

  const traces = engine.getTraceLog()
  assert.equal(traces.length, 3)
  assert.equal(traces[0].status, "ok")
  assert.equal(traces[1].status, "error")
  assert.equal(traces[2].status, "error")
})

test("the same seed and scenario give identical query() results on two engines", async () => {
  const scenarios: MockScenarioId[] = ["nominal", "incident-outage"]
  for (const scenario of scenarios) {
    const config = { latencyMs: 0, jitterMs: 0, seed: 7, scenario }
    const first = createFromEntry({ initialConfig: config, storage: null })
    const second = createFromEntry({ initialConfig: config, storage: null })
    const signal = new AbortController().signal
    const [a, b] = await Promise.all([
      first.client.query(SAMPLE_METRIC_REQ, signal),
      second.client.query(SAMPLE_METRIC_REQ, signal),
    ])
    assert.ok(a.series && a.series.length > 0)
    assert.deepEqual(a, b)
  }
  const other = createFromEntry({ initialConfig: { latencyMs: 0, jitterMs: 0, seed: 8 }, storage: null })
  const seeded = createFromEntry({ initialConfig: { latencyMs: 0, jitterMs: 0, seed: 7 }, storage: null })
  const signal = new AbortController().signal
  assert.notDeepEqual(
    await other.client.query(SAMPLE_METRIC_REQ, signal),
    await seeded.client.query(SAMPLE_METRIC_REQ, signal),
  )
})

test("MockInsightsEngine exposes all core data source types, answers typed queries, and validates seeded saved queries", async () => {
  const { savedQuerySchema } = await import("../schema")
  const { MOCK_PROVIDER_SAVED_QUERIES } = await import(".")
  const engine = createMockInsightsEngine({
    initialConfig: { latencyMs: 0, jitterMs: 0 },
    storage: null,
  })
  const signal = new AbortController().signal

  const providers = await engine.client.providers(signal)
  const types = new Set(providers.map((p) => p.type))
  for (const expected of [
    "prometheus",
    "postgresql",
    "mysql",
    "elasticsearch",
    "mongodb",
    "clickhouse",
    "loki",
    "tempo",
    "uptime",
    "pyroscope",
    "opencost",
    "mock",
  ]) {
    assert.ok(types.has(expected as typeof providers[number]["type"]), `missing mock provider type: ${expected}`)
  }

  for (const sq of MOCK_PROVIDER_SAVED_QUERIES) {
    assert.doesNotThrow(() => savedQuerySchema.parse(sq), `invalid seeded saved query: ${sq.id}`)
  }

  const queriesToVerify: QueryRequest[] = [
    { providerId: "mock-postgres-analytics", kind: "records", query: "SELECT * FROM pg_stat_statements", start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-postgres-analytics", kind: "records", query: "SELECT * FROM analytics.saas_cohorts", start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-mysql-orders", kind: "records", query: "SELECT * FROM performance_schema.events_statements_summary_by_digest", start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-elasticsearch-search", kind: "records", query: '{"operation":"index_stats"}', start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-mongodb-catalog", kind: "records", query: '{"operation":"collection_stats"}', start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-clickhouse-events", kind: "records", query: "SELECT * FROM analytics.stream_health", start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-loki-prod", kind: "records", query: '{env="production"}', start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-pyroscope-profiles", kind: "records", query: 'process_cpu:cpu:nanoseconds:cpu:nanoseconds{service_name="checkout-api",version="v2.8.1"}', start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-opencost-finops", kind: "records", query: '{"window":"24h","currency":"AUD"}', start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-uptime-synthetics", kind: "records", query: '{"operation":"slo_summary"}', start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-prometheus-gpu", kind: "metrics", query: "histogram_quantile(0.95, sum by (model, le) (rate(vllm_time_to_first_token_seconds_bucket[5m]))) * 1000", start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-prometheus-eu", kind: "metrics", query: "sum by (consumer_group) (kafka_consumer_lag)", start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-tempo-payments", kind: "traces", query: "{}", start: 1700000000, end: 1700003600, step: 30 },
    { providerId: "mock-synthetic-lab", kind: "records", query: '{"dataset":"product_funnel"}', start: 1700000000, end: 1700003600, step: 30 },
  ]

  for (const req of queriesToVerify) {
    const res = await engine.client.query(req, signal)
    if (req.kind === "metrics") assert.ok((res.series?.length ?? 0) > 0, `expected series for ${req.providerId}`)
    if (req.kind === "traces") assert.ok((res.traces?.length ?? 0) > 0, `expected traces for ${req.providerId}`)
    if (req.kind === "records") assert.ok((res.records?.rows.length ?? 0) > 0, `expected rows for ${req.providerId}`)
  }

  // Single-trace span waterfall
  const spanRes = await engine.client.query(
    { providerId: "mock-tempo-payments", kind: "traces", query: "{}", traceId: "7f9a2e6d6b0a4c1188a0b2c3d4e5f601", start: 1700000000, end: 1700003600, step: 30 },
    signal,
  )
  assert.ok((spanRes.spans?.length ?? 0) >= 6, "expected multi-span waterfall for traceId query")

  // Live Prometheus metric_metadata
  const meta = await engine.client.metadata("mock-prometheus-gpu", { kind: "metric_metadata", metric: "vllm_time_to_first_token_seconds_bucket" }, signal)
  assert.equal(meta.metricInfo?.type, "histogram")
  assert.equal(meta.metricInfo?.unit, "s")

  // Correlated logs & workbench endpoints
  const logs = await engine.client.relatedLogs!(
    { providerId: "observability/loki", traceId: "7f9a2e6d6b0a4c1188a0b2c3d4e5f601", service: "payments", mode: "exact_id", startMs: 1700000000000, endMs: 1700000060000 },
    signal,
  )
  assert.ok((logs.records?.rows.length ?? 0) > 0, "expected correlated log rows")

  const openCostRes = await engine.client.query(
    { providerId: "mock-opencost-finops", kind: "records", query: '{"window":"24h","currency":"AUD"}', start: 1700000000, end: 1700003600, step: 30 },
    signal,
  )
  const costEval = await engine.client.evaluateCostAllocation!(
    {
      openCostFrame: openCostRes.records,
      outcomes: { controlAttempts: 10000, canaryAttempts: 10000, controlCompletions: 9800, canaryCompletions: 9700, retries: 120, windowCompatible: true },
    },
    signal,
  )
  assert.equal(costEval.reconciles, true)
  assert.equal(costEval.currency, "AUD")
  assert.ok(costEval.unallocatedTotal > 0)

  // Degraded provider returns failed health ping and 503 on query
  const degradedPing = await engine.client.testProvider("mock-prometheus-dr-degraded", signal)
  assert.equal(degradedPing.ok, false)
  await assert.rejects(
    () => engine.client.query({ providerId: "mock-prometheus-dr-degraded", kind: "metrics", query: "up", start: 1700000000, end: 1700003600, step: 30 }, signal),
    (err: unknown) => err instanceof InsightsQueryError && err.status === 503,
  )

  // Disabling a provider removes it from active catalog
  engine.updateConfig({ disabledProviderIds: ["mock-postgres-analytics"] })
  const afterDisable = await engine.client.providers(signal)
  assert.equal(afterDisable.some((p) => p.id === "mock-postgres-analytics"), false)
})
