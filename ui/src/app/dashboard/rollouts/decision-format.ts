import {
  RolloutCheckOutcome,
  RolloutDecisionAuthority,
  RolloutDecisionOutcome,
  type RolloutCheckEvidenceView,
  type RolloutDecisionReceiptView,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"

/** The answer to "may it go on?", for the same outcome. */
export function decisionAnswer(v: RolloutDecisionOutcome): string {
  switch (v) {
    case RolloutDecisionOutcome.ALLOWED:
      return "Yes"
    case RolloutDecisionOutcome.BLOCKED:
      return "No"
    case RolloutDecisionOutcome.ABORTED:
      return "No, it was stopped"
    default:
      return "Can't tell"
  }
}

export function decisionOutcomeLabel(v: RolloutDecisionOutcome): string {
  switch (v) {
    case RolloutDecisionOutcome.ALLOWED:
      return "Allowed"
    case RolloutDecisionOutcome.BLOCKED:
      return "Blocked"
    case RolloutDecisionOutcome.ABORTED:
      return "Aborted"
    case RolloutDecisionOutcome.INCONCLUSIVE:
      return "Inconclusive"
    default:
      return "Unknown"
  }
}

export function decisionOutcomeTone(v: RolloutDecisionOutcome): StatusTone {
  switch (v) {
    case RolloutDecisionOutcome.ALLOWED:
      return "healthy"
    case RolloutDecisionOutcome.BLOCKED:
    case RolloutDecisionOutcome.ABORTED:
      return "failed"
    case RolloutDecisionOutcome.INCONCLUSIVE:
      return "degraded"
    default:
      return "unknown"
  }
}

export function checkOutcomeLabel(v: RolloutCheckOutcome): string {
  switch (v) {
    case RolloutCheckOutcome.PASS:
      return "Pass"
    case RolloutCheckOutcome.FAIL:
      return "Fail"
    case RolloutCheckOutcome.MISSING:
      return "Missing"
    case RolloutCheckOutcome.STALE:
      return "Stale"
    case RolloutCheckOutcome.PARTIAL:
      return "Partial"
    case RolloutCheckOutcome.ERROR:
      return "Error"
    case RolloutCheckOutcome.INCONCLUSIVE:
      return "Inconclusive"
    default:
      return "Unknown"
  }
}

export function checkOutcomeTone(v: RolloutCheckOutcome): StatusTone {
  switch (v) {
    case RolloutCheckOutcome.PASS:
      return "healthy"
    case RolloutCheckOutcome.FAIL:
    case RolloutCheckOutcome.ERROR:
      return "failed"
    case RolloutCheckOutcome.MISSING:
    case RolloutCheckOutcome.STALE:
    case RolloutCheckOutcome.PARTIAL:
    case RolloutCheckOutcome.INCONCLUSIVE:
      return "degraded"
    default:
      return "unknown"
  }
}

export function authorityLabel(v: RolloutDecisionAuthority): string {
  switch (v) {
    case RolloutDecisionAuthority.AUTOMATED_CHECK:
      return "Automated check"
    case RolloutDecisionAuthority.HUMAN_APPROVAL:
      return "Human approval"
    case RolloutDecisionAuthority.DRY_RUN:
      return "Dry run, it decides nothing"
    default:
      return "Unknown"
  }
}

export function formatResultSummary(rec: RolloutDecisionReceiptView): string {
  const parts = [`${rec.passedChecks} passed`, `${rec.failedChecks} failed`]
  if (rec.ineligibleChecks > 0) {
    parts.push(`${rec.ineligibleChecks} left out`)
  }
  if (rec.dryRunChecks > 0) {
    parts.push(`${rec.dryRunChecks} dry run`)
  }
  return parts.join(", ")
}

function formatOperator(op: string): string {
  switch (op) {
    case ">=":
      return "at least"
    case "<":
      return "under"
    case ">":
      return "over"
    case "<=":
    case "":
      return "at most"
    default:
      return op
  }
}

export function formatNumericUnit(val: number, unit: string): string {
  const num = Number.isInteger(val) ? String(val) : String(Number(val.toFixed(3)))
  if (!unit) return num
  if (unit === "%") return `${num}%`
  return `${num} ${unit}`
}

export function formatThreshold(check: RolloutCheckEvidenceView): string {
  if (check.thresholdValue !== undefined) {
    if (check.unit === "replicas") {
      const n = formatNumericUnit(check.thresholdValue, "")
      return `${n} of ${n}`
    }
    return `${formatOperator(check.thresholdOperator)} ${formatNumericUnit(check.thresholdValue, check.unit)}`
  }
  if (check.thresholdDisplay) {
    return check.thresholdDisplay
  }
  return "Not reported"
}

export function formatObservedCompact(check: RolloutCheckEvidenceView): string {
  if (check.observedValue === undefined) {
    return "Not observed"
  }
  if (check.unit === "replicas" && check.thresholdValue !== undefined) {
    return `${formatNumericUnit(check.observedValue, "")} of ${formatNumericUnit(check.thresholdValue, "")}`
  }
  return formatNumericUnit(check.observedValue, check.unit)
}

export function formatObservedLedger(check: RolloutCheckEvidenceView): string {
  if (check.observedValue === undefined) {
    return "Not observed"
  }
  if (check.unit === "replicas" && check.thresholdValue !== undefined) {
    return `${formatNumericUnit(check.observedValue, "")} of ${formatNumericUnit(check.thresholdValue, "")}`
  }
  if (check.samples > BigInt(0) && check.failures > BigInt(0) && check.unit === "%") {
    return `${Number(check.failures).toLocaleString()} failures / ${Number(check.samples).toLocaleString()} requests = ${formatNumericUnit(check.observedValue, check.unit)}`
  }
  return formatNumericUnit(check.observedValue, check.unit)
}

export function formatSourceWindow(check: RolloutCheckEvidenceView): string {
  const parts: string[] = []
  if (check.source) parts.push(check.source)
  if (check.windowSeconds > 0) {
    parts.push(
      check.windowSeconds >= 60 && check.windowSeconds % 60 === 0
        ? `${check.windowSeconds / 60}m rolling window`
        : `${check.windowSeconds}s window`,
    )
  } else if (check.source) {
    parts.push("point observation")
  }
  return parts.join(", ") || "Not reported"
}

export function formatSamplesCoverage(check: RolloutCheckEvidenceView): string {
  const parts: string[] = []
  if (check.samples > BigInt(0)) {
    const sampleText = `${Number(check.samples).toLocaleString()} samples`
    parts.push(
      check.minSamples > BigInt(0)
        ? `${sampleText} (min ${Number(check.minSamples).toLocaleString()})`
        : sampleText,
    )
  }
  if (check.coveragePercent !== undefined) {
    const covText = `${formatNumericUnit(check.coveragePercent, "%")} coverage`
    parts.push(
      check.minCoveragePercent !== undefined
        ? `${covText} (min ${formatNumericUnit(check.minCoveragePercent, "%")})`
        : covText,
    )
  }
  return parts.join(", ") || "Not reported"
}

export function formatFreshness(check: RolloutCheckEvidenceView): string {
  if (check.freshnessSeconds === undefined) {
    return "Not reported"
  }
  const age = `${check.freshnessSeconds.toString()}s old`
  if (check.maxStalenessSeconds > 0) {
    return `${age} (max ${check.maxStalenessSeconds}s)`
  }
  return age
}

export function formatUtcTimestamp(unixMs: bigint): string {
  const n = Number(unixMs)
  if (!Number.isFinite(n) || n <= 0) return ""
  return new Date(n).toISOString().replace(".000Z", "Z")
}

export function shortId(v: string): string {
  return v.length > 10 ? v.slice(0, 10) : v
}

export function buildFallbackSummary(check: RolloutCheckEvidenceView): string {
  if (check.outcome === RolloutCheckOutcome.PASS) {
    return `Observed ${check.name.toLowerCase()} (${formatObservedCompact(check)}) met its limit (${formatThreshold(check)}).`
  }
  if (check.outcome === RolloutCheckOutcome.FAIL) {
    return `Observed ${check.name.toLowerCase()} (${formatObservedCompact(check)}) broke its limit (${formatThreshold(check)}).`
  }
  return `${check.name} reported ${checkOutcomeLabel(check.outcome).toLowerCase()}, so it does not count as a pass.`
}
