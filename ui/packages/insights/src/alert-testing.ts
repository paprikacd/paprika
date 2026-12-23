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

/** The message Paprika's evaluator would post, or null for a channel it does not deliver to. */
export type AlertMessage = Record<string, unknown> | null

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

/**
 * The message a firing rule sends, as internal/insights/alert_evaluator.go builds it. Nothing is sent from here. The
 * evaluator posts to Slack and to a webhook; PagerDuty and email are only noted on the rule.
 */
export function buildAlertMessage(rule: AlertRule, channel: AlertChannel): AlertMessage {
  if (channel === "slack") {
    const unit = rule.unit ? ` ${rule.unit}` : ""
    const observed = rule.lastValue === undefined ? "" : ` — observed \`${rule.lastValue}${unit}\``
    return {
      text: `[${rule.severity.toUpperCase()}] *${rule.name}* is *FIRING* (threshold \`${rule.operator} ${rule.threshold}\`)${observed}`,
    }
  }
  if (channel === "webhook") {
    return {
      event: "insights.alert.firing",
      ruleId: rule.id,
      ruleName: rule.name,
      severity: rule.severity,
      state: "firing",
      service: rule.service ?? "",
      value: rule.lastValue ?? null,
      threshold: rule.threshold,
      operator: rule.operator,
      evaluatedAt: rule.lastEvaluatedAt ?? "",
      firingSince: rule.firingSince ?? "",
      runbookUrl: rule.runbookUrl ?? "",
      labels: rule.labels,
    }
  }
  return null
}

/** The readings of the series that came closest to the limit, or went furthest past it. Missing readings stay missing. */
export function pastObservations(rule: Pick<AlertRule, "operator">, result: QueryResult): RuleDryRunObservation[] {
  const over = rule.operator.startsWith(">")
  let worst: { extreme: number; points: { timestamp: number; value: number | null }[] } | null = null
  for (const series of result.series ?? []) {
    const values = series.points.map((p) => p.value).filter((v): v is number => typeof v === "number" && Number.isFinite(v))
    if (values.length === 0) continue
    const extreme = values.reduce((a, b) => (over ? Math.max(a, b) : Math.min(a, b)))
    if (!worst || (over ? extreme > worst.extreme : extreme < worst.extreme)) worst = { extreme, points: series.points }
  }
  return (worst?.points ?? []).map(({ timestamp, value }) => {
    const observed = typeof value === "number" && Number.isFinite(value)
    return {
      timestampMs: timestamp > 1e12 ? timestamp : timestamp * 1000,
      value: observed ? value : null,
      status: observed ? "observed" : "missing",
    }
  })
}

/** Sets a rule up to be tried on recorded readings. Both sides start as the rule is; only the draft is then changed. */
export function ruleDryRunSpec(rule: AlertRule, cadenceSeconds: number): RuleDryRunSpec {
  return {
    ruleRevision: rule.id,
    queryRevision: "as saved",
    inputIdentity: `${rule.providerId}:${rule.id}`,
    metricLabel: rule.name,
    operator: rule.operator,
    threshold: rule.threshold,
    unit: rule.unit ?? "",
    cadenceSeconds,
    holdSeconds: rule.forMinutes * 60,
    noDataPolicy: "mark_unknown",
  }
}

const EXAMPLE_WAVE = [
  -0.55, -0.45, -0.35, -0.2, 0.05, 0.25, 0.45, 0.65, 0.72, 0.55, 0.35, 0.15, -0.05, -0.3, -0.45, -0.5, -0.35, 0.1, 0.35,
  0.6, 0.78, 0.52, 0.2, -0.1, -0.35, -0.45, -0.5, -0.52, -0.55, -0.58,
]

/** Made-up readings around a rule's limit, one a minute. Show them only as an example. */
export function exampleObservations(rule: AlertRule, nowMs = Date.now()): RuleDryRunObservation[] {
  const startMs = (Math.floor(nowMs / 60_000) - EXAMPLE_WAVE.length) * 60_000
  const spread = Math.max(Math.abs(rule.threshold) * 0.22, 4) * (rule.operator.startsWith("<") ? -1 : 1)
  return EXAMPLE_WAVE.map((w, i) => ({
    timestampMs: startMs + i * 60_000,
    value: Number((rule.threshold + w * spread).toFixed(2)),
    status: "observed",
  }))
}
