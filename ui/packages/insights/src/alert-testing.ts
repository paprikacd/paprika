import type { QueryResult } from "./schema"
import type { RuleDryRunObservation, RuleDryRunSpec } from "./rule-dryrun"
import {
  compareAlertThreshold,
  evaluateAlertRuleAgainstResult,
  type AlertChannel,
  type AlertEvaluationOutcome,
  type AlertRule,
  type AlertRuleDraft,
} from "./alerting"

export interface EvaluatedSeriesEntry {
  name: string
  value: number
  breached: boolean
  /** Signed delta relative to threshold (positive means above threshold). */
  deltaFromThreshold: number
  /** Percentage distance from threshold when threshold != 0. */
  headroomPct: number | null
  pointCount: number
}

export interface AlertRuleTestReport {
  outcome: AlertEvaluationOutcome
  durationMs: number
  seriesBreakdown: EvaluatedSeriesEntry[]
  /** Representative sparkline points from the primary (worst) series for threshold preview. */
  sparklineValues: number[]
  /** Timestamps (epoch ms) matching sparklineValues, when available for dry-run handoff. */
  sparklineTimestampsMs: number[]
  error?: string
}

export interface AlertNotificationPreview {
  channel: AlertChannel
  destination: string
  status: number
  statusText: string
  durationMs: number
  sentAt: string
  payload: Record<string, unknown>
}

export function evaluateAlertRuleDetailed(
  ruleOrDraft: AlertRule | AlertRuleDraft,
  result: QueryResult,
  durationMs: number,
  nowMs = Date.now(),
): AlertRuleTestReport {
  const rule: AlertRule = {
    id: ruleOrDraft.id ?? "draft-rule",
    name: ruleOrDraft.name || "Untitled rule",
    providerId: ruleOrDraft.providerId,
    query: ruleOrDraft.query,
    kind: ruleOrDraft.kind,
    operator: ruleOrDraft.operator,
    threshold: ruleOrDraft.threshold,
    unit: ruleOrDraft.unit,
    forMinutes: ruleOrDraft.forMinutes,
    severity: ruleOrDraft.severity,
    channels: ruleOrDraft.channels,
    emitChartEvents: ruleOrDraft.emitChartEvents,
    enabled: ruleOrDraft.enabled ?? true,
    state: "state" in ruleOrDraft ? ruleOrDraft.state : "normal",
    service: ruleOrDraft.service,
    labels: ruleOrDraft.labels ?? {},
    silencedUntil: "silencedUntil" in ruleOrDraft ? ruleOrDraft.silencedUntil : undefined,
    firingSince: "firingSince" in ruleOrDraft ? ruleOrDraft.firingSince : undefined,
  }

  const outcome = evaluateAlertRuleAgainstResult(rule, result, nowMs)
  const maximize = rule.operator === ">" || rule.operator === ">="
  const breakdown: EvaluatedSeriesEntry[] = []
  const primarySparkline: number[] = []
  const primaryTimestamps: number[] = []

  if (result.series && result.series.length > 0) {
    let bestIdx = 0
    let bestVal = maximize ? -Infinity : Infinity

    result.series.forEach((series, idx) => {
      let latest: number | null = null
      for (let i = series.points.length - 1; i >= 0; i--) {
        const val = series.points[i]?.value
        if (typeof val === "number" && Number.isFinite(val)) {
          latest = val
          break
        }
      }
      if (latest === null) return
      const rounded = Number(latest.toFixed(2))
      const breached = compareAlertThreshold(latest, rule.operator, rule.threshold)
      const delta = Number((latest - rule.threshold).toFixed(2))
      const headroomPct =
        rule.threshold !== 0 ? Number((((latest - rule.threshold) / Math.abs(rule.threshold)) * 100).toFixed(1)) : null

      breakdown.push({
        name: series.name,
        value: rounded,
        breached,
        deltaFromThreshold: delta,
        headroomPct,
        pointCount: series.points.length,
      })

      if (maximize ? latest > bestVal : latest < bestVal) {
        bestVal = latest
        bestIdx = idx
      }
    })

    const primary = result.series[bestIdx]
    if (primary) {
      for (const pt of primary.points) {
        if (typeof pt.value === "number" && Number.isFinite(pt.value)) {
          primarySparkline.push(pt.value)
          primaryTimestamps.push(pt.timestamp > 1e12 ? pt.timestamp : pt.timestamp * 1000)
        }
      }
    }
  } else if (result.records && result.records.rows.length > 0) {
    const numIdx = result.records.columns.findIndex((col) => col.type === "number")
    const labelIdx = result.records.columns.findIndex((col) => col.type === "string")
    if (numIdx >= 0) {
      for (const row of result.records.rows) {
        const rawVal = row[numIdx]
        if (typeof rawVal !== "number" || !Number.isFinite(rawVal)) continue
        const labelCell = labelIdx >= 0 ? row[labelIdx] : undefined
        const name =
          typeof labelCell === "string"
            ? labelCell
            : result.records.columns[numIdx].label ?? result.records.columns[numIdx].key
        const rounded = Number(rawVal.toFixed(2))
        const breached = compareAlertThreshold(rawVal, rule.operator, rule.threshold)
        const delta = Number((rawVal - rule.threshold).toFixed(2))
        const headroomPct =
          rule.threshold !== 0 ? Number((((rawVal - rule.threshold) / Math.abs(rule.threshold)) * 100).toFixed(1)) : null
        breakdown.push({
          name,
          value: rounded,
          breached,
          deltaFromThreshold: delta,
          headroomPct,
          pointCount: 1,
        })
        primarySparkline.push(rawVal)
      }
    }
  }

  breakdown.sort((a, b) => {
    if (a.breached !== b.breached) return a.breached ? -1 : 1
    return maximize ? b.value - a.value : a.value - b.value
  })

  return {
    outcome,
    durationMs: Math.max(1, Math.round(durationMs)),
    seriesBreakdown: breakdown.slice(0, 8),
    sparklineValues: primarySparkline.slice(-48),
    sparklineTimestampsMs: primaryTimestamps.slice(-48),
  }
}

export function buildAlertNotificationPayload(
  rule: AlertRule,
  channel: AlertChannel,
  nowMs = Date.now(),
): AlertNotificationPreview {
  const sentAt = new Date(nowMs).toISOString()
  const unitSuffix = rule.unit ? ` ${rule.unit}` : ""
  const valueText = rule.lastValue !== undefined ? `${rule.lastValue}${unitSuffix}` : `${rule.threshold}${unitSuffix}`
  const summary = `[TEST] ${rule.name} (${rule.severity.toUpperCase()}) — ${rule.lastSeries ?? rule.service ?? rule.providerId} at ${valueText} (threshold ${rule.operator} ${rule.threshold}${unitSuffix})`

  switch (channel) {
    case "slack":
      return {
        channel,
        destination: "#ops-alerts",
        status: 200,
        statusText: "OK",
        durationMs: 38,
        sentAt,
        payload: {
          channel: "#ops-alerts",
          username: "Paprika Alerts",
          text: summary,
          blocks: [
            {
              type: "header",
              text: { type: "plain_text", text: `Test Alert: ${rule.name}` },
            },
            {
              type: "section",
              fields: [
                { type: "mrkdwn", text: `*Severity:* ${rule.severity}` },
                { type: "mrkdwn", text: `*Condition:* ${rule.operator} ${rule.threshold}${unitSuffix}` },
                { type: "mrkdwn", text: `*Observed:* ${valueText}` },
                { type: "mrkdwn", text: `*Service:* ${rule.service ?? "global"}` },
              ],
            },
          ],
        },
      }
    case "pagerduty":
      return {
        channel,
        destination: "PagerDuty Events v2",
        status: 202,
        statusText: "Accepted",
        durationMs: 54,
        sentAt,
        payload: {
          routing_key: "<PAPRIKA_PAGERDUTY_ROUTING_KEY>",
          event_action: "trigger",
          dedup_key: `paprika-test-${rule.id}`,
          payload: {
            summary,
            source: rule.service ?? rule.providerId,
            severity: rule.severity === "critical" ? "critical" : rule.severity === "warning" ? "warning" : "info",
            timestamp: sentAt,
            custom_details: {
              rule_id: rule.id,
              query: rule.query,
              observed_value: rule.lastValue ?? null,
              threshold: `${rule.operator} ${rule.threshold}${unitSuffix}`,
              test_delivery: true,
            },
          },
        },
      }
    case "webhook":
      return {
        channel,
        destination: "https://hooks.internal/paprika-alerts",
        status: 202,
        statusText: "Accepted",
        durationMs: 41,
        sentAt,
        payload: {
          event: "alert.test",
          ruleId: rule.id,
          ruleName: rule.name,
          state: rule.state,
          severity: rule.severity,
          service: rule.service ?? null,
          observedValue: rule.lastValue ?? null,
          threshold: { operator: rule.operator, value: rule.threshold, unit: rule.unit ?? null },
          triggeredAt: sentAt,
        },
      }
    case "email":
      return {
        channel,
        destination: "oncall@paprika.example",
        status: 202,
        statusText: "Queued",
        durationMs: 29,
        sentAt,
        payload: {
          to: ["oncall@paprika.example"],
          subject: `[Paprika Test · ${rule.severity.toUpperCase()}] ${rule.name}`,
          text: `${summary}\n\nQuery:\n${rule.query}\n\nSent at ${sentAt}.`,
        },
      }
  }
}

export function buildDryRunFromRule(
  rule: AlertRule,
  report?: AlertRuleTestReport,
  nowMs = Date.now(),
): {
  initialSpec: RuleDryRunSpec
  baselineSpec: RuleDryRunSpec
  observations: RuleDryRunObservation[]
} {
  const holdSeconds = Math.max(60, rule.forMinutes * 60)
  const baselineThreshold = Number((rule.threshold * (rule.operator.startsWith(">") ? 1.1 : 0.9)).toFixed(2))

  const baselineSpec: RuleDryRunSpec = {
    ruleRevision: `${rule.id}-current`,
    queryRevision: "q-live",
    inputIdentity: `${rule.providerId}:${rule.id}`,
    metricLabel: rule.name,
    operator: rule.operator,
    threshold: baselineThreshold,
    unit: rule.unit ?? "",
    cadenceSeconds: 60,
    holdSeconds: holdSeconds + 60,
    noDataPolicy: "mark_unknown",
  }

  const initialSpec: RuleDryRunSpec = {
    ruleRevision: `${rule.id}-candidate`,
    queryRevision: "q-live",
    inputIdentity: `${rule.providerId}:${rule.id}`,
    metricLabel: rule.name,
    operator: rule.operator,
    threshold: rule.threshold,
    unit: rule.unit ?? "",
    cadenceSeconds: 60,
    holdSeconds,
    noDataPolicy: "mark_unknown",
  }

  if (report && report.sparklineValues.length >= 6 && report.sparklineTimestampsMs.length === report.sparklineValues.length) {
    return {
      initialSpec,
      baselineSpec,
      observations: report.sparklineValues.map((val, idx) => ({
        timestampMs: report.sparklineTimestampsMs[idx],
        value: Number(val.toFixed(2)),
        status: "observed",
      })),
    }
  }

  // Synthesize a realistic 30-minute observation curve around the rule's threshold & lastValue
  const baseMs = Math.floor(nowMs / 60_000) * 60_000 - 30 * 60_000
  const anchor = rule.lastValue ?? rule.threshold
  const spread = Math.max(Math.abs(rule.threshold) * 0.22, 4)
  const wave = [
    -0.55, -0.45, -0.35, -0.2, 0.05, 0.25, 0.45, 0.65, 0.72, 0.55,
    0.35, 0.15, -0.05, -0.3, -0.45, -0.5, -0.35, 0.1, 0.35, 0.6,
    0.78, 0.52, 0.2, -0.1, -0.35, -0.45, -0.5, -0.52, -0.55, -0.58,
  ]
  const sign = rule.operator.startsWith("<") ? -1 : 1
  const observations: RuleDryRunObservation[] = wave.map((w, i) => ({
    timestampMs: baseMs + i * 60_000,
    value: Number((anchor + sign * w * spread).toFixed(2)),
    status: "observed",
  }))

  return { initialSpec, baselineSpec, observations }
}
