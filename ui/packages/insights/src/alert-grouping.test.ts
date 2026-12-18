import { describe, expect, it } from "vitest"
import { createDefaultAlertRules } from "./alerting"
import {
  collectAlertTagCounts,
  computeFleetRollupSummary,
  computeRuleRollupStats,
  groupAlertRules,
} from "./alert-grouping"

const FIXED_NOW = Date.UTC(2026, 11, 14, 18, 0, 0)

describe("alert-grouping", () => {
  it("computes repeated occurrence totals and suppressed duplicates for a rule", () => {
    const [paymentsRule] = createDefaultAlertRules(FIXED_NOW)
    const stats = computeRuleRollupStats(paymentsRule, FIXED_NOW)
    expect(stats.totalOccurrences).toBe(15)
    expect(stats.activeInstances).toBe(3)
    expect(stats.suppressedDuplicates).toBe(12)
    expect(stats.peakValue).toBe(83.4)
    expect(stats.deduplicated).toBe(true)
  })

  it("rolls up alerts by Paprika application and sorts firing groups first", () => {
    const rules = createDefaultAlertRules(FIXED_NOW)
    const groups = groupAlertRules(rules, "application", FIXED_NOW)

    const paymentsGroup = groups.find((g) => g.label === "paprika-prod/payments")
    expect(paymentsGroup).toBeDefined()
    expect(paymentsGroup?.rules).toHaveLength(2)
    expect(paymentsGroup?.firingCount).toBe(2)
    expect(paymentsGroup?.totalOccurrences).toBe(28)
    expect(paymentsGroup?.suppressedDuplicates).toBe(23)
    expect(paymentsGroup?.worstState).toBe("firing")

    // Firing groups should come before non-firing groups
    const firstNormalIdx = groups.findIndex((g) => g.worstState === "normal")
    const lastFiringIdx = groups.reduce(
      (acc, g, idx) => (g.worstState === "firing" ? idx : acc),
      -1,
    )
    expect(lastFiringIdx).toBeGreaterThanOrEqual(0)
    expect(firstNormalIdx).toBeGreaterThan(lastFiringIdx)
  })

  it("groups by severity in Critical -> Warning -> Info order", () => {
    const rules = createDefaultAlertRules(FIXED_NOW)
    const groups = groupAlertRules(rules, "severity", FIXED_NOW)
    expect(groups.map((g) => g.label)).toEqual(["Critical", "Warning", "Info"])
    expect(groups[0].firingCount).toBe(2)
  })

  it("groups by tag and computes tag counts with firing priority", () => {
    const rules = createDefaultAlertRules(FIXED_NOW)
    const tagGroups = groupAlertRules(rules, "tag", FIXED_NOW)
    const tier1 = tagGroups.find((g) => g.label === "#tier-1")
    expect(tier1).toBeDefined()
    expect(tier1?.rules.length).toBeGreaterThanOrEqual(3)

    const counts = collectAlertTagCounts(rules, FIXED_NOW)
    expect(counts.length).toBeGreaterThan(5)
    expect(counts[0].firingCount).toBeGreaterThan(0)
  })

  it("computes fleet-wide rollup summary across all seeded rules", () => {
    const rules = createDefaultAlertRules(FIXED_NOW)
    const fleet = computeFleetRollupSummary(rules, FIXED_NOW)
    expect(fleet.totalRules).toBe(rules.length)
    expect(fleet.firingRules).toBe(5)
    expect(fleet.pendingRules).toBe(2)
    expect(fleet.silencedRules).toBe(1)
    expect(fleet.totalOccurrences).toBeGreaterThan(50)
    expect(fleet.suppressedDuplicates).toBeGreaterThan(40)
  })
})
