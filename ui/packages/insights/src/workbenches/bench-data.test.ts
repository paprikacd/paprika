import { describe, expect, it } from "vitest"
import type { RecordFrame } from "../schema"
import { compareOwners, costOwners, uptimeChecks } from "./bench-data"

const frame = (columns: string[], rows: RecordFrame["rows"]): RecordFrame => ({ columns: columns.map((key) => ({ key, label: key, type: "string" })), rows })
const COSTS = ["cohort", "category", "amount", "currency", "interval_hours", "basis", "allocation_rule"]
const spent = (owner: string, kind: string, amount: number) => [owner, kind, amount, "AUD", 24, "list_price_allocation", `${kind} rule`]

describe("costOwners", () => {
  it("names who the money goes to, and keeps what nobody claims apart", () => {
    const costs = costOwners(
      frame(COSTS, [spent("web", "Compute", 3), spent("web", "Network", 1), spent("shop", "Compute", 9), spent("unallocated", "Compute", 2), spent("__idle__", "Compute", 5)]),
      "namespace",
    )
    expect(costs.owners.map((owner) => [owner.name, owner.total])).toEqual([
      ["shop", 9],
      ["web", 4],
    ])
    expect(costs.unclaimed.total).toBe(7)
    expect(costs.total).toBe(20)
    expect(costs.symbol).toBe("A$")
  })

  it("compares two owners without inventing how many requests they had", () => {
    const costs = costOwners(frame(COSTS, [spent("a", "Compute", 3), spent("b", "Compute", 4), spent("unallocated", "Compute", 1)]), "label:version")
    const input = compareOwners(costs, "a", "b")
    expect(input.rows).toEqual([{ category: "Compute", control: 3, canary: 4, unallocated: 1, allocationRule: "Compute rule" }])
    expect(input.outcomes).toMatchObject({ controlAttempts: null, canaryCompletions: null, windowCompatible: false })
  })
})

describe("uptimeChecks", () => {
  it("reads the uptime source's own columns, and the older names", () => {
    const [ours] = uptimeChecks(frame(["checkId", "checkName", "enabled", "status", "observedAt", "responseTimeMs"], [["c1", "Home", true, "CHECK_STATUS_SUCCESS", "2026-12-23T10:00:00Z", 12]]))
    expect(ours).toMatchObject({ id: "c1", name: "Home", state: "up", tookMs: 12, atMs: Date.parse("2026-12-23T10:00:00Z") })
    const [older] = uptimeChecks(frame(["id", "name", "status", "latency_ms"], [["c2", "Shop", "down", 40]]))
    expect(older).toMatchObject({ id: "c2", name: "Shop", state: "down", tookMs: 40, atMs: undefined })
  })

  it("never takes a missing or unfamiliar status for a pass", () => {
    const states = uptimeChecks(frame(["checkId", "enabled", "status"], [["a", true, null], ["b", true, "CHECK_STATUS_UNSPECIFIED"], ["c", false, "CHECK_STATUS_SUCCESS"], ["d", true, "unhealthy"]]))
    expect(states.map((check) => check.state)).toEqual(["unknown", "unknown", "off", "down"])
  })
})
