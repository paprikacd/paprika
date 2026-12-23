import { describe, expect, it } from "vitest"
import { summarizeAttention } from "./attention-strip"
import type { WidgetAttentionEntry } from "./attention-store"
import { dashboardSentence } from "./dashboard-state"

const titles: Record<string, string> = { a: "Requests", b: "Errors", c: "Memory" }
const entry = (widgetId: string, facts: Partial<WidgetAttentionEntry["facts"]>): WidgetAttentionEntry =>
  ({ widgetId, title: titles[widgetId], completedAt: 1, facts: { failure: "none", signal: "available", threshold: null, breaches: null, freshness: null, ...facts } }) as WidgetAttentionEntry
const at = (status: string): Partial<WidgetAttentionEntry["facts"]> => ({ threshold: { state: "matched", status } })
const sentence = (ids: string[], entries: WidgetAttentionEntry[]) => dashboardSentence(summarizeAttention(ids, entries), (id) => titles[id])

describe("how a dashboard stands", () => {
  it("names the worst chart and counts the others that need a look", () => {
    expect(sentence(["a", "b", "c"], [entry("a", at("warning")), entry("b", at("critical")), entry("c", {})]))
      .toBe("Errors is at a critical level, and 1 more chart needs a look.")
    expect(sentence(["a", "b"], [entry("a", {}), entry("b", at("critical"))])).toBe("Errors is at a critical level.")
  })

  it("never calls a chart fine that has not been read", () => {
    expect(sentence(["a", "b"], [])).toBe("Reading 2 charts.")
    expect(sentence(["a", "b"], [entry("a", {})])).toBe("Nothing flagged so far. 1 chart of 2 still to read.")
    expect(sentence(["a", "b"], [entry("a", {}), entry("b", {})])).toBe("Nothing is flagged on its 2 charts.")
    expect(sentence([], [])).toBe("Nothing on it yet.")
  })
})
