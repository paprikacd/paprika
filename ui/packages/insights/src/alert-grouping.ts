import {
  isAlertSilenced,
  type AlertRule,
  type AlertSeverity,
  type AlertState,
} from "./alerting"
import { formatApplicationRef } from "./application-unification"

export type AlertGroupByMode = "none" | "application" | "severity" | "team" | "tag" | "service"

export interface AlertRuleRollupStats {
  totalOccurrences: number
  activeInstances: number
  totalInstances: number
  suppressedDuplicates: number
  peakValue?: number
  lastSeenAt?: string
  deduplicated: boolean
}

export interface AlertRuleGroup {
  id: string
  label: string
  mode: AlertGroupByMode
  worstState: AlertState
  worstSeverity: AlertSeverity
  firingCount: number
  pendingCount: number
  healthyCount: number
  silencedCount: number
  totalOccurrences: number
  activeInstances: number
  suppressedDuplicates: number
  uniqueTags: string[]
  rules: AlertRule[]
}

export interface AlertTagCount {
  tag: string
  count: number
  firingCount: number
}

export interface FleetAlertRollupSummary {
  totalRules: number
  firingRules: number
  pendingRules: number
  healthyRules: number
  silencedRules: number
  totalOccurrences: number
  activeInstances: number
  suppressedDuplicates: number
}

const STATE_RANK: Record<AlertState, number> = {
  firing: 3,
  pending: 2,
  silenced: 1,
  normal: 0,
}

const SEVERITY_RANK: Record<AlertSeverity, number> = {
  critical: 3,
  warning: 2,
  info: 1,
}

export function getEffectiveAlertState(rule: AlertRule, nowMs = Date.now()): AlertState {
  if (isAlertSilenced(rule, nowMs) || rule.state === "silenced") return "silenced"
  return rule.state
}

/**
 * Computes rolled-up occurrence and deduplication counts for a single AlertRule.
 */
export function computeRuleRollupStats(rule: AlertRule, nowMs = Date.now()): AlertRuleRollupStats {
  const effectiveState = getEffectiveAlertState(rule, nowMs)
  const deduplicated = rule.grouping?.deduplicate !== false
  const occurrences = rule.occurrences ?? []

  if (occurrences.length === 0) {
    const isActive = effectiveState === "firing" || effectiveState === "pending"
    return {
      totalOccurrences: isActive ? 1 : 0,
      activeInstances: isActive ? 1 : 0,
      totalInstances: isActive ? 1 : 0,
      suppressedDuplicates: 0,
      peakValue: rule.lastValue,
      lastSeenAt: rule.lastEvaluatedAt ?? rule.firingSince,
      deduplicated,
    }
  }

  const maximize = rule.operator === ">" || rule.operator === ">="
  let totalOccurrences = 0
  let activeInstances = 0
  let suppressedDuplicates = 0
  let peakValue: number | undefined
  let lastSeenAt: string | undefined
  let lastSeenMs = -Infinity

  for (const occ of occurrences) {
    const count = Math.max(1, occ.count)
    totalOccurrences += count
    if (occ.state === "firing" || occ.state === "pending") {
      activeInstances += 1
    }
    if (deduplicated) {
      suppressedDuplicates +=
        occ.suppressedCount !== undefined ? Math.max(0, occ.suppressedCount) : Math.max(0, count - 1)
    }
    if (Number.isFinite(occ.value)) {
      if (peakValue === undefined || (maximize ? occ.value > peakValue : occ.value < peakValue)) {
        peakValue = occ.value
      }
    }
    const ts = Date.parse(occ.lastSeenAt)
    if (Number.isFinite(ts) && ts > lastSeenMs) {
      lastSeenMs = ts
      lastSeenAt = occ.lastSeenAt
    }
  }

  return {
    totalOccurrences,
    activeInstances,
    totalInstances: occurrences.length,
    suppressedDuplicates,
    peakValue: peakValue ?? rule.lastValue,
    lastSeenAt: lastSeenAt ?? rule.lastEvaluatedAt,
    deduplicated,
  }
}

function compareRulesByUrgency(a: AlertRule, b: AlertRule, nowMs: number): number {
  const stateDiff =
    STATE_RANK[getEffectiveAlertState(b, nowMs)] - STATE_RANK[getEffectiveAlertState(a, nowMs)]
  if (stateDiff !== 0) return stateDiff
  const sevDiff = SEVERITY_RANK[b.severity] - SEVERITY_RANK[a.severity]
  if (sevDiff !== 0) return sevDiff
  const occDiff =
    computeRuleRollupStats(b, nowMs).totalOccurrences -
    computeRuleRollupStats(a, nowMs).totalOccurrences
  if (occDiff !== 0) return occDiff
  return a.name.localeCompare(b.name)
}

function groupKeysForRule(rule: AlertRule, mode: AlertGroupByMode): Array<{ id: string; label: string }> {
  switch (mode) {
    case "none":
      return [{ id: "all", label: "All alert rules" }]
    case "application":
      if (rule.application) {
        const ref = formatApplicationRef(rule.application)
        return [{ id: `app:${ref}`, label: ref }]
      }
      return [{ id: "app:unassigned", label: "Workspace-level (no app)" }]
    case "severity": {
      const label =
        rule.severity === "critical"
          ? "Critical"
          : rule.severity === "warning"
            ? "Warning"
            : "Info"
      return [{ id: `sev:${rule.severity}`, label }]
    }
    case "team": {
      const team = rule.owner || rule.labels.team || "unassigned"
      return [{ id: `team:${team}`, label: team }]
    }
    case "service": {
      const svc = rule.service || rule.application?.name || "unassigned"
      return [{ id: `svc:${svc}`, label: svc }]
    }
    case "tag": {
      const tags = rule.tags && rule.tags.length > 0 ? rule.tags : ["untagged"]
      return tags.map((tag) => ({ id: `tag:${tag}`, label: `#${tag}` }))
    }
  }
}

/**
 * Groups and rolls up AlertRules by the selected grouping dimension, aggregating repeated
 * occurrences, suppressed duplicate notifications, and worst active state per group.
 */
export function groupAlertRules(
  rules: readonly AlertRule[],
  mode: AlertGroupByMode,
  nowMs = Date.now(),
): AlertRuleGroup[] {
  const buckets = new Map<string, { id: string; label: string; rules: AlertRule[] }>()

  for (const rule of rules) {
    const keys = groupKeysForRule(rule, mode)
    for (const key of keys) {
      let bucket = buckets.get(key.id)
      if (!bucket) {
        bucket = { id: key.id, label: key.label, rules: [] }
        buckets.set(key.id, bucket)
      }
      if (!bucket.rules.some((r) => r.id === rule.id)) {
        bucket.rules.push(rule)
      }
    }
  }

  const groups: AlertRuleGroup[] = []
  for (const bucket of buckets.values()) {
    const sortedRules = [...bucket.rules].sort((a, b) => compareRulesByUrgency(a, b, nowMs))
    let worstState: AlertState = "normal"
    let worstSeverity: AlertSeverity = "info"
    let firingCount = 0
    let pendingCount = 0
    let healthyCount = 0
    let silencedCount = 0
    let totalOccurrences = 0
    let activeInstances = 0
    let suppressedDuplicates = 0
    const tagSet = new Set<string>()

    for (const rule of sortedRules) {
      const state = getEffectiveAlertState(rule, nowMs)
      if (STATE_RANK[state] > STATE_RANK[worstState]) worstState = state
      if (SEVERITY_RANK[rule.severity] > SEVERITY_RANK[worstSeverity]) worstSeverity = rule.severity
      if (state === "firing") firingCount += 1
      else if (state === "pending") pendingCount += 1
      else if (state === "silenced") silencedCount += 1
      else healthyCount += 1

      const rollup = computeRuleRollupStats(rule, nowMs)
      totalOccurrences += rollup.totalOccurrences
      activeInstances += rollup.activeInstances
      suppressedDuplicates += rollup.suppressedDuplicates
      for (const tag of rule.tags ?? []) {
        tagSet.add(tag)
      }
    }

    groups.push({
      id: bucket.id,
      label: bucket.label,
      mode,
      worstState,
      worstSeverity,
      firingCount,
      pendingCount,
      healthyCount,
      silencedCount,
      totalOccurrences,
      activeInstances,
      suppressedDuplicates,
      uniqueTags: Array.from(tagSet).sort(),
      rules: sortedRules,
    })
  }

  return groups.sort((a, b) => {
    if (mode === "severity") {
      return SEVERITY_RANK[b.worstSeverity] - SEVERITY_RANK[a.worstSeverity]
    }
    const stateDiff = STATE_RANK[b.worstState] - STATE_RANK[a.worstState]
    if (stateDiff !== 0) return stateDiff
    if (b.firingCount !== a.firingCount) return b.firingCount - a.firingCount
    if (b.totalOccurrences !== a.totalOccurrences) return b.totalOccurrences - a.totalOccurrences
    return a.label.localeCompare(b.label)
  })
}

export function collectAlertTagCounts(
  rules: readonly AlertRule[],
  nowMs = Date.now(),
): AlertTagCount[] {
  const map = new Map<string, { count: number; firingCount: number }>()
  for (const rule of rules) {
    const isFiring = getEffectiveAlertState(rule, nowMs) === "firing"
    for (const tag of rule.tags ?? []) {
      const existing = map.get(tag) ?? { count: 0, firingCount: 0 }
      existing.count += 1
      if (isFiring) existing.firingCount += 1
      map.set(tag, existing)
    }
  }
  return Array.from(map.entries())
    .map(([tag, stats]) => ({ tag, count: stats.count, firingCount: stats.firingCount }))
    .sort((a, b) => {
      if (b.firingCount !== a.firingCount) return b.firingCount - a.firingCount
      if (b.count !== a.count) return b.count - a.count
      return a.tag.localeCompare(b.tag)
    })
}

export function computeFleetRollupSummary(
  rules: readonly AlertRule[],
  nowMs = Date.now(),
): FleetAlertRollupSummary {
  let firingRules = 0
  let pendingRules = 0
  let healthyRules = 0
  let silencedRules = 0
  let totalOccurrences = 0
  let activeInstances = 0
  let suppressedDuplicates = 0

  for (const rule of rules) {
    const state = getEffectiveAlertState(rule, nowMs)
    if (state === "firing") firingRules += 1
    else if (state === "pending") pendingRules += 1
    else if (state === "silenced") silencedRules += 1
    else healthyRules += 1

    const stats = computeRuleRollupStats(rule, nowMs)
    totalOccurrences += stats.totalOccurrences
    activeInstances += stats.activeInstances
    suppressedDuplicates += stats.suppressedDuplicates
  }

  return {
    totalRules: rules.length,
    firingRules,
    pendingRules,
    healthyRules,
    silencedRules,
    totalOccurrences,
    activeInstances,
    suppressedDuplicates,
  }
}
