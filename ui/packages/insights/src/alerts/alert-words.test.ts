import { describe, expect, it } from "vitest"
import type { AlertHistoryEntry, AlertRule, AlertState } from "../alerting"
import { alertSpans, alertsSentence, conditionWords, firingBegan, standingOf, standingWords, viewOf } from "./alert-words"

const NOW = Date.parse("2026-12-23T12:00:00Z")
const ago = (minutes: number) => new Date(NOW - minutes * 60_000).toISOString()

function rule(part: Partial<AlertRule> = {}): AlertRule {
  return {
    id: "r",
    name: "The API answers slowly",
    providerId: "prom",
    query: "p95",
    kind: "metrics",
    operator: ">",
    threshold: 300,
    unit: "ms",
    forMinutes: 5,
    severity: "critical",
    channels: ["slack"],
    emitChartEvents: true,
    enabled: true,
    state: "normal",
    labels: {},
    lastEvaluatedAt: ago(1),
    ...part,
  }
}

const change = (minutes: number, fromState: AlertState, toState: AlertState): AlertHistoryEntry => ({
  id: `h-${minutes}-${toState}`,
  timestamp: ago(minutes),
  fromState,
  toState,
  summary: "",
})

describe("how a rule stands", () => {
  it("separates off, quiet, firing, close, unreadable, unchecked and fine", () => {
    expect(standingOf(rule({ enabled: false, state: "firing" }), NOW)).toBe("off")
    expect(standingOf(rule({ state: "firing", silencedUntil: ago(-30) }), NOW)).toBe("quiet")
    expect(standingOf(rule({ state: "firing" }), NOW)).toBe("firing")
    expect(standingOf(rule({ state: "pending" }), NOW)).toBe("close")
    expect(standingOf(rule({ lastError: "timeout" }), NOW)).toBe("failed")
    expect(standingOf(rule({ lastEvaluatedAt: undefined }), NOW)).toBe("unchecked")
    expect(standingOf(rule(), NOW)).toBe("fine")
    expect(["firing", "close", "failed"].map((s) => viewOf(s as "firing"))).toEqual(["needs", "needs", "needs"])
    expect(viewOf("off")).toBe("quiet")
    expect(viewOf("unchecked")).toBe("unchecked")
  })

  it("counts firing from the change into it, not from the first reading past the limit", () => {
    const firing = rule({
      state: "firing",
      firingSince: ago(17),
      // A check by hand adds an entry that changes nothing.
      history: [change(3, "firing", "firing"), change(12, "pending", "firing"), change(17, "normal", "pending")],
    })
    expect(firingBegan(firing)).toBe(ago(12))
    expect(standingWords(firing, NOW)).toBe("Firing for 12 min")
    expect(standingWords({ ...firing, history: [] }, NOW)).toBe("Firing for 17 min")
    expect(standingWords({ ...firing, lastError: "timeout" }, NOW)).toBe("Firing for 12 min, last check failed")
    expect(standingWords(rule({ state: "pending", firingSince: ago(2) }), NOW)).toBe("Could fire in 3 min")
  })

  it("says the limit in words", () => {
    expect(conditionWords(rule())).toBe("Over 300 ms for 5 min")
    expect(conditionWords(rule({ operator: "<=", threshold: 99.5, unit: "%", forMinutes: 0 }))).toBe("At most 99.5%")
  })
})

describe("the sentence under the name", () => {
  it("counts what the rules report and never calls an unread rule fine", () => {
    expect(alertsSentence([], NOW)).toBe("No rules yet, so nothing here would tell you.")
    expect(alertsSentence([rule({ state: "firing" }), rule({ state: "pending" }), rule()], NOW)).toMatch(
      /^1 rule is firing and 1 is close\. 3 rules, last checked at \d\d:\d\d\.$/,
    )
    expect(alertsSentence([rule({ lastError: "timeout" }), rule()], NOW)).toMatch(/^Nothing is firing\. 1 rule can't be checked\. 2 rules/)
    expect(alertsSentence([rule({ lastEvaluatedAt: undefined })], NOW)).toBe("Nothing is firing. 1 rule, none checked yet.")
  })
})

describe("when a rule was not fine", () => {
  const from = NOW - 240 * 60_000

  it("draws the recorded stretches, with the state before the first change", () => {
    const { spans, knownFromMs } = alertSpans(
      rule({ history: [change(60, "firing", "normal"), change(90, "pending", "firing"), change(95, "normal", "pending")] }),
      from,
      NOW,
    )
    expect(knownFromMs).toBe(from)
    expect(spans).toEqual([
      { state: "pending", startMs: NOW - 95 * 60_000, endMs: NOW - 90 * 60_000 },
      { state: "firing", startMs: NOW - 90 * 60_000, endMs: NOW - 60 * 60_000 },
    ])
    expect(alertSpans(rule({ history: [change(60, "firing", "normal")] }), from, NOW).spans).toEqual([
      { state: "firing", startMs: from, endMs: NOW - 60 * 60_000 },
    ])
  })

  it("does not guess before a full record, or for a rule that was never checked", () => {
    const full = Array.from({ length: 30 }, (_, i) => change(i + 1, i % 2 ? "normal" : "firing", i % 2 ? "firing" : "normal"))
    expect(alertSpans(rule({ history: full }), from, NOW).knownFromMs).toBe(NOW - 30 * 60_000)
    expect(alertSpans(rule(), from, NOW)).toEqual({ spans: [], knownFromMs: from })
    expect(alertSpans(rule({ lastEvaluatedAt: undefined }), from, NOW)).toEqual({ spans: [], knownFromMs: null })
  })
})
