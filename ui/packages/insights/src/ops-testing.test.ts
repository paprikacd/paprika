import { describe, expect, it } from "vitest"
import {
  buildProviderProbeQuery,
  describeSources,
  filterProvidersList,
  summarizeProbeResult,
  summarizeProviderTests,
} from "./provider-diagnostics"
import {
  buildWebhookTestPresets,
  constantTimeEqual,
  signWebhookPayload,
  verifySimulatedWebhookRequest,
  WEBHOOK_MAX_BODY_BYTES,
} from "./webhook-simulator"
import {
  buildAlertMessage,
  evaluateAlertRuleDetailed,
  pastObservations,
  ruleDryRunSpec,
} from "./alert-testing"
import { createDefaultAlertRules } from "./alerting"
import type { Provider, QueryResult } from "./schema"

describe("provider diagnostics pure helpers", () => {
  const providers: Provider[] = [
    { id: "p-prom", name: "Prometheus EU", type: "prometheus", capabilities: ["metrics"], state: "OK" },
    { id: "p-mysql", name: "MySQL Orders", type: "mysql", capabilities: ["records"], state: "OK" },
    { id: "p-es", name: "Elasticsearch Prod", type: "elasticsearch", capabilities: ["records"], state: "OK" },
    { id: "p-tempo", name: "Tempo Mesh", type: "tempo", capabilities: ["traces"], state: "OK" },
    { id: "p-dr", name: "Prometheus DR", type: "prometheus", capabilities: ["metrics"], state: "Error" },
  ]

  it("says how many sources can be asked, and what the tests found", () => {
    const none = summarizeProviderTests(providers, {})
    expect(describeSources(providers, 2, 5, none)).toBe("7 sources of 5 kinds. Insights can ask 5, and 2 stop short. One had trouble at the last check.")
    const tested = summarizeProviderTests(providers, {
      "p-prom": { ok: true, durationMs: 10, message: "", checkedAt: "" },
      "p-dr": { ok: false, durationMs: 30, message: "", checkedAt: "" },
    })
    expect(describeSources(providers, 0, 4, tested)).toBe("5 sources of 4 kinds. Insights can ask them all. 1 of 2 tested answers, in 20 ms on average.")
    expect(describeSources([], 0, 0, none)).toBe("Nothing feeds Insights yet.")
  })

  it("builds tailored read-only probe queries for every provider type", () => {
    expect(buildProviderProbeQuery(providers[0]).kind).toBe("metrics")
    expect(buildProviderProbeQuery(providers[1]).query).toContain("performance_schema")
    expect(buildProviderProbeQuery(providers[2]).query).toContain("logs-app-")
    expect(buildProviderProbeQuery(providers[3]).kind).toBe("traces")
  })

  it("summarizes metrics, records, and trace probe outputs cleanly", () => {
    const spec = buildProviderProbeQuery(providers[0])
    const metricResult: QueryResult = {
      series: [
        { name: "checkout", labels: { service: "checkout" }, points: [{ timestamp: 1, value: 41.2 }, { timestamp: 2, value: 43.8 }] },
        { name: "payments", labels: { service: "payments" }, points: [{ timestamp: 1, value: 82.1 }] },
      ],
    }
    const receipt = summarizeProbeResult(metricResult, spec, 47.4, "2026-12-14T10:00:00Z")
    expect(receipt.ok).toBe(true)
    expect(receipt.durationMs).toBe(47)
    expect(receipt.summary).toBe("2 series · 3 pts")
    expect(receipt.previewLines).toEqual(["checkout: 43.8 (2 pts)", "payments: 82.1 (1 pts)"])

    const recResult: QueryResult = {
      records: {
        columns: [
          { key: "schema", label: "schema", type: "string" },
          { key: "avg_ms", label: "avg_ms", type: "number" },
        ],
        rows: [
          ["orders", 12.4],
          ["billing", 28.9],
        ],
      },
    }
    const recReceipt = summarizeProbeResult(recResult, buildProviderProbeQuery(providers[1]), 32)
    expect(recReceipt.summary).toBe("2 rows · 2 cols")
    expect(recReceipt.previewLines[0]).toBe("schema=orders · avg_ms=12.4")
  })

  it("filters providers by capability, degraded state, and search text and summarizes batch health", () => {
    const receipts = {
      "p-prom": { ok: true, durationMs: 40, message: "OK", checkedAt: "2026-12-14T10:00:00Z" },
      "p-mysql": { ok: true, durationMs: 60, message: "OK", checkedAt: "2026-12-14T10:00:00Z" },
      "p-dr": { ok: false, durationMs: 110, message: "503", checkedAt: "2026-12-14T10:00:00Z" },
    }
    expect(filterProvidersList(providers, "mysql", "all", receipts).map((p) => p.id)).toEqual(["p-mysql"])
    expect(filterProvidersList(providers, "", "degraded", receipts).map((p) => p.id)).toEqual(["p-dr"])
    expect(filterProvidersList(providers, "", "traces", receipts).map((p) => p.id)).toEqual(["p-tempo"])

    const summary = summarizeProviderTests(providers, receipts)
    expect(summary).toEqual({ total: 5, checked: 3, healthy: 2, failed: 1, avgLatencyMs: 70 })
  })
})

describe("signed webhook simulator", () => {
  it("computes deterministic HMAC-SHA256 signatures and verifies valid single and batch requests", async () => {
    const sigA = await signWebhookPayload("test-secret", 1_700_000_000, '{"title":"Deploy"}')
    const sigB = await signWebhookPayload("test-secret", 1_700_000_000, '{"title":"Deploy"}')
    expect(sigA).toMatch(/^sha256=[0-9a-f]{64}$/)
    expect(constantTimeEqual(sigA, sigB)).toBe(true)
    expect(constantTimeEqual(sigA, `sha256=${"0".repeat(64)}`)).toBe(false)

    const presets = buildWebhookTestPresets()
    const deployBody = presets[0].buildBody("service-overview", 1_792_500_000_000)
    const okRes = await verifySimulatedWebhookRequest({
      rawBody: deployBody,
      serverSecret: "local-test-secret",
      mode: "valid",
      deliveryId: "del-1",
      seenDeliveryIds: new Set(),
      nowMs: 1_792_500_000_000,
    })
    expect(okRes.status).toBe(201)
    expect(okRes.acceptedEvents).toHaveLength(1)
    expect(okRes.acceptedEvents[0].source).toBe("webhook")

    const batchBody = presets.find((p) => p.id === "batch")!.buildBody("service-overview", 1_792_500_000_000)
    const batchRes = await verifySimulatedWebhookRequest({
      rawBody: batchBody,
      serverSecret: "local-test-secret",
      mode: "valid",
      deliveryId: "del-batch",
      seenDeliveryIds: new Set(),
      nowMs: 1_792_500_000_000,
    })
    expect(batchRes.status).toBe(201)
    expect(batchRes.acceptedEvents).toHaveLength(3)
  })

  it("enforces signature check, replay window, idempotency, strict schema, and body size limit", async () => {
    const body = buildWebhookTestPresets()[0].buildBody("service-overview", 1_792_500_000_000)

    const badSig = await verifySimulatedWebhookRequest({
      rawBody: body,
      serverSecret: "local-test-secret",
      mode: "invalid_signature",
      deliveryId: "del-bad-sig",
      seenDeliveryIds: new Set(),
      nowMs: 1_792_500_000_000,
    })
    expect(badSig.status).toBe(401)
    expect(badSig.acceptedEvents).toHaveLength(0)

    const expired = await verifySimulatedWebhookRequest({
      rawBody: body,
      serverSecret: "local-test-secret",
      mode: "expired_timestamp",
      deliveryId: "del-expired",
      seenDeliveryIds: new Set(),
      nowMs: 1_792_500_000_000,
    })
    expect(expired.status).toBe(401)
    expect(String(expired.responseBody.error)).toContain("replay window")

    const dup = await verifySimulatedWebhookRequest({
      rawBody: body,
      serverSecret: "local-test-secret",
      mode: "duplicate_delivery",
      deliveryId: "del-dup",
      seenDeliveryIds: new Set(["del-dup"]),
      nowMs: 1_792_500_000_000,
    })
    expect(dup.status).toBe(200)
    expect(dup.deduplicatedCount).toBe(1)
    expect(dup.acceptedEvents).toHaveLength(0)

    const unknownField = await verifySimulatedWebhookRequest({
      rawBody: JSON.stringify({ title: "Test", category: "deployment", severity: "info", bogus: true }),
      serverSecret: "local-test-secret",
      mode: "valid",
      deliveryId: "del-unknown",
      seenDeliveryIds: new Set(),
      nowMs: 1_792_500_000_000,
    })
    expect(unknownField.status).toBe(400)
    expect(String(unknownField.responseBody.error)).toContain("Unknown field")

    const oversized = await verifySimulatedWebhookRequest({
      rawBody: JSON.stringify({ title: "Big", description: "x".repeat(WEBHOOK_MAX_BODY_BYTES + 10) }),
      serverSecret: "local-test-secret",
      mode: "valid",
      deliveryId: "del-big",
      seenDeliveryIds: new Set(),
      nowMs: 1_792_500_000_000,
    })
    expect(oversized.status).toBe(413)
  })
})

describe("alert rule detailed evaluation and notification testing", () => {
  it("produces per-series breakdown, sparkline, notification payloads, and dry-run handoff", () => {
    const rule = createDefaultAlertRules(1_792_500_000_000)[0]
    const result: QueryResult = {
      series: [
        {
          name: "checkout",
          labels: { service: "checkout" },
          points: [
            { timestamp: 1_792_499_400, value: 42 },
            { timestamp: 1_792_499_700, value: 48 },
            { timestamp: 1_792_500_000, value: 45 },
          ],
        },
        {
          name: "payments",
          labels: { service: "payments" },
          points: [
            { timestamp: 1_792_499_400, value: 72 },
            { timestamp: 1_792_499_700, value: 81 },
            { timestamp: 1_792_500_000, value: 88.5 },
          ],
        },
      ],
    }
    const report = evaluateAlertRuleDetailed(rule, result, 34, 1_792_500_000_000)
    expect(report.outcome.breached).toBe(true)
    expect(report.seriesBreakdown[0].name).toBe("payments")
    expect(report.seriesBreakdown[0].breached).toBe(true)
    expect(report.seriesBreakdown[0].deltaFromThreshold).toBe(13.5)
    expect(report.seriesBreakdown[1].name).toBe("checkout")
    expect(report.seriesBreakdown[1].breached).toBe(false)
    expect(report.sparklineValues).toEqual([72, 81, 88.5])

    // The message is the evaluator's own; a channel it does not deliver to has none.
    expect(buildAlertMessage(rule, "slack")).toEqual({
      text: "[CRITICAL] *Payments P95 Latency SLO Burn* is *FIRING* (threshold `> 75`) — observed `83.4 ms`",
    })
    expect(buildAlertMessage(rule, "webhook")).toMatchObject({ event: "insights.alert.firing", ruleId: rule.id, value: 83.4 })
    expect(buildAlertMessage(rule, "pagerduty")).toBeNull()
    expect(buildAlertMessage(rule, "email")).toBeNull()

    expect(ruleDryRunSpec(rule, 60)).toMatchObject({ threshold: rule.threshold, holdSeconds: rule.forMinutes * 60, cadenceSeconds: 60 })
    expect(
      pastObservations(rule, {
        series: [
          { name: "calm", labels: {}, points: [{ timestamp: 1, value: 10 }] },
          { name: "worst", labels: {}, points: [{ timestamp: 1, value: 90 }, { timestamp: 2, value: null }] },
        ],
      }),
    ).toEqual([
      { timestampMs: 1000, value: 90, status: "observed" },
      { timestampMs: 2000, value: null, status: "missing" },
    ])
    expect(pastObservations(rule, {})).toEqual([])
  })
})
