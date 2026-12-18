import { describe, expect, it } from "vitest"
import {
  createDefaultWorkspaceEvents,
  filterStoredEvents,
  mergeRecordedEvents,
  normalizeStoredEvent,
  sortStoredEvents,
  toRecordedEvents,
  validateStoredEventDraft,
} from "./workspace-events"
import {
  alertRulesToChartEvents,
  createDefaultAlertRules,
  evaluateAlertRuleAgainstResult,
  extractLatestMetricSample,
  isAlertSilenced,
  validateAlertRuleDraft,
} from "./alerting"
import {
  buildLogHistogram,
  computeLogFacets,
  filterLogEntries,
  parseLogQuery,
  synthesizeLogStream,
} from "./log-explorer"
import { evaluateMultiQueryExpression, extractNumericTimeline } from "./multi-query"

describe("workspace-events", () => {
  it("validates point and range drafts accurately", () => {
    expect(
      validateStoredEventDraft({
        title: "   ",
        timestamp: "2026-12-13T12:00:00.000Z",
        category: "deployment",
        severity: "info",
      }),
    ).toBeTruthy()
    expect(
      validateStoredEventDraft({
        title: "Deploy",
        timestamp: "not-a-date",
        category: "deployment",
        severity: "info",
      }),
    ).toBeTruthy()
    expect(
      validateStoredEventDraft({
        title: "Window",
        timestamp: "2026-12-13T12:10:00.000Z",
        endTimestamp: "2026-12-13T12:05:00.000Z",
        category: "maintenance",
        severity: "warning",
      }),
    ).toMatch(/after/i)
    expect(
      validateStoredEventDraft({
        title: "Deploy v2",
        timestamp: "2026-12-13T12:00:00.000Z",
        endTimestamp: "2026-12-13T12:15:00.000Z",
        category: "deployment",
        severity: "info",
      }),
    ).toBeUndefined()
  })

  it("normalizes, filters by dashboard scope/category, and converts to RecordedEvent overlays", () => {
    const now = 1_700_000_000_000
    const globalDeploy = normalizeStoredEvent(
      {
        title: "  Deploy payments v2.19 ",
        category: "deployment",
        severity: "info",
        timestamp: new Date(now - 300_000).toISOString(),
        tags: ["prod", "prod", " payments "],
      },
      now,
    )
    const scopedIncident = normalizeStoredEvent(
      {
        title: "Pool saturation",
        category: "incident",
        severity: "critical",
        timestamp: new Date(now - 120_000).toISOString(),
        endTimestamp: new Date(now - 60_000).toISOString(),
        dashboardId: "dash-a",
      },
      now,
    )
    const otherDashboard = normalizeStoredEvent(
      {
        title: "Other board note",
        category: "annotation",
        severity: "info",
        timestamp: new Date(now - 60_000).toISOString(),
        dashboardId: "dash-b",
      },
      now,
    )

    expect(globalDeploy.tags).toEqual(["prod", "payments"])
    const visibleOnA = filterStoredEvents([globalDeploy, scopedIncident, otherDashboard], { dashboardId: "dash-a" })
    expect(visibleOnA.map((e) => e.title)).toEqual(["Pool saturation", "Deploy payments v2.19"])

    const onlyDeploy = filterStoredEvents(visibleOnA, { categories: ["deployment"] })
    expect(onlyDeploy.map((e) => e.title)).toEqual(["Deploy payments v2.19"])

    const sorted = sortStoredEvents([globalDeploy, scopedIncident])
    expect(sorted[0].title).toBe("Pool saturation")

    const overlays = toRecordedEvents(visibleOnA)
    const incidentOverlay = overlays.find((e) => e.label === "Pool saturation")
    expect(incidentOverlay?.endTimestamp).toBe(new Date(now - 60_000).toISOString())

    const merged = mergeRecordedEvents(overlays, [
      { label: "Deploy payments v2.19", timestamp: new Date(now - 300_000).toISOString(), severity: "info" },
      { label: "Unique query annotation", timestamp: new Date(now - 10_000).toISOString(), severity: "warning" },
    ])
    expect(merged).toHaveLength(3)
  })

  it("seeds default events anchored to current time", () => {
    const now = 1_700_000_000_000
    const seeded = createDefaultWorkspaceEvents(now)
    expect(seeded.length).toBeGreaterThanOrEqual(4)
    expect(seeded.every((event) => Date.parse(event.timestamp) <= now)).toBe(true)
  })
})

describe("alerting", () => {
  it("validates rule drafts", () => {
    expect(
      validateAlertRuleDraft({
        name: "",
        providerId: "prom",
        query: "up",
        kind: "metrics",
        operator: ">",
        threshold: 1,
        severity: "critical",
        forMinutes: 5,
        channels: ["slack"],
        emitChartEvents: true,
      }),
    ).toBeTruthy()
    expect(
      validateAlertRuleDraft({
        name: "High error rate",
        providerId: "prom",
        query: "rate(errors[5m])",
        kind: "metrics",
        operator: ">",
        threshold: 0.05,
        severity: "critical",
        forMinutes: 5,
        channels: ["pagerduty"],
        emitChartEvents: true,
      }),
    ).toBeUndefined()
  })

  it("extracts latest metric sample and evaluates alert state", () => {
    const sample = extractLatestMetricSample(
      {
        series: [
          {
            name: "api-gateway",
            labels: {},
            points: [
              { timestamp: 1000, value: 0.2 },
              { timestamp: 2000, value: 0.85 },
            ],
          },
        ],
      },
      ">",
    )
    expect(sample).toEqual({ value: 0.85, seriesName: "api-gateway" })

    const baseRule = createDefaultAlertRules(10_000)[0]
    const firingOutcome = evaluateAlertRuleAgainstResult(
      { ...baseRule, operator: ">", threshold: 0.5, forMinutes: 0, silencedUntil: undefined },
      { series: [{ name: "s", labels: {}, points: [{ timestamp: 9000, value: 0.85 }] }] },
      10_000,
    )
    expect(firingOutcome.state).toBe("firing")
    expect(firingOutcome.value).toBe(0.85)

    const normalOutcome = evaluateAlertRuleAgainstResult(
      { ...baseRule, operator: ">", threshold: 1.5, silencedUntil: undefined },
      { series: [{ name: "s", labels: {}, points: [{ timestamp: 9000, value: 0.85 }] }] },
      10_000,
    )
    expect(normalOutcome.state).toBe("normal")

    expect(isAlertSilenced({ ...baseRule, silencedUntil: new Date(20_000).toISOString() }, 15_000)).toBe(true)
    expect(isAlertSilenced({ ...baseRule, silencedUntil: new Date(12_000).toISOString() }, 15_000)).toBe(false)

    const chartEvents = alertRulesToChartEvents([
      { ...baseRule, state: "firing", emitChartEvents: true, firingSince: new Date(9000).toISOString(), silencedUntil: undefined },
      { ...baseRule, id: "r2", state: "normal", emitChartEvents: true },
    ])
    expect(chartEvents).toHaveLength(1)
    expect(chartEvents[0].severity).toBe(baseRule.severity)
  })
})

describe("log-explorer", () => {
  it("parses LogQL selectors and pipeline filters, filters entries, and builds histogram & facets", () => {
    const parsed = parseLogQuery('{service="payments", env="prod"} |= "pool" != "healthz"')
    expect(parsed.labelMatchers).toEqual([
      { key: "service", op: "=", value: "payments" },
      { key: "env", op: "=", value: "prod" },
    ])
    expect(parsed.contains).toEqual(["pool"])
    expect(parsed.excludes).toEqual(["healthz"])

    const now = 1_700_000_000_000
    const logs = synthesizeLogStream(now - 3_600_000, now, 80)
    expect(logs.length).toBe(80)

    const filtered = filterLogEntries(logs, '{service="payments"} |= "pool"')
    expect(filtered.every((entry) => entry.service === "payments")).toBe(true)
    expect(
      filtered.every((entry) =>
        `${entry.message} ${JSON.stringify(entry.attributes)}`.toLowerCase().includes("pool"),
      ),
    ).toBe(true)

    const buckets = buildLogHistogram(logs, now - 3_600_000, now, 12)
    expect(buckets).toHaveLength(12)
    expect(buckets.reduce((sum, b) => sum + b.total, 0)).toBe(logs.length)

    const facets = computeLogFacets(logs)
    expect(facets.services.length).toBeGreaterThan(0)
    const totalLevels = Object.values(facets.levels).reduce((sum, count) => sum + count, 0)
    expect(totalLevels).toBe(logs.length)
  })
})

describe("multi-query", () => {
  it("extracts numeric timelines and evaluates arithmetic, rolling_avg, and anomaly_zscore", () => {
    const resA = {
      series: [
        {
          name: "A",
          labels: {},
          points: [
            { timestamp: 1000, value: 10 },
            { timestamp: 2000, value: 20 },
            { timestamp: 3000, value: 30 },
            { timestamp: 4000, value: 40 },
          ],
        },
      ],
    }
    const resB = {
      series: [
        {
          name: "B",
          labels: {},
          points: [
            { timestamp: 1000, value: 5 },
            { timestamp: 2000, value: 10 },
            { timestamp: 3000, value: 15 },
            { timestamp: 4000, value: 20 },
          ],
        },
      ],
    }

    const timelineA = extractNumericTimeline(resA)
    expect(timelineA.get(3000)).toBe(30)

    const ratio = evaluateMultiQueryExpression("(A - B) / B * 100", { A: resA, B: resB })
    expect(ratio.error).toBeUndefined()
    expect(ratio.series[0].points.map((p) => p.value)).toEqual([100, 100, 100, 100])
    expect(ratio.summary.mean).toBe(100)

    const rolled = evaluateMultiQueryExpression("rolling_avg(A, 2)", { A: resA })
    expect(rolled.error).toBeUndefined()
    expect(rolled.series[0].points.map((p) => p.value)).toEqual([10, 15, 25, 35])

    const zscore = evaluateMultiQueryExpression("anomaly_zscore(A)", { A: resA })
    expect(zscore.error).toBeUndefined()
    expect(zscore.series[0].points).toHaveLength(4)

    const invalid = evaluateMultiQueryExpression("A + * B", { A: resA, B: resB })
    expect(invalid.error).toBeTruthy()
  })
})
