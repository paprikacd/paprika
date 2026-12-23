import { describe, expect, it } from "vitest"

import {
  AgentBudgetAccountingProto,
  AgentTaskSummary,
  AgentToolCallRecordProto,
} from "@/gen/paprika/workflows/v1/workflows_pb"

import { agentsSentence, callsToName, placeCalls, reachedAt, shareUsed } from "./agent-model"

const call = (callId: string, iteration: number, status = "ok") =>
  new AgentToolCallRecordProto({ callId, iteration, status })
const spent = new AgentBudgetAccountingProto({ spentIterations: 2, totalIterations: 4 })

describe("agent model", () => {
  it("counts the tasks, the ones that need someone first", () => {
    const tasks = ["completed", "running", "budget_exhausted", "completed"].map(
      (status) => new AgentTaskSummary({ status }),
    )
    expect(agentsSentence(tasks)).toBe("4 tasks. One is at its limit, one is working, two are done.")
  })

  it("spreads the calls of a round over it", () => {
    const placed = placeCalls([call("a", 1), call("b", 2), call("c", 2)], spent)
    expect(placed.map((item) => item.at)).toEqual([0.125, 1.25 / 4 + 1 / 48, 1.5 / 4 + 1 / 24].map((at) => expect.closeTo(at, 5)))
  })

  it("never draws a call past where the task has got to", () => {
    const placed = placeCalls([call("a", 4)], spent)
    expect(reachedAt(spent, placed)).toBe(placed[0].at)
    expect(reachedAt(spent, [])).toBe(0.5)
  })

  it("treats a missing limit as nothing known, not as used up", () => {
    expect(shareUsed(3, 0)).toBe(0)
    expect(shareUsed(5, 4)).toBe(1)
  })

  it("names a refused call before a call that went fine", () => {
    const placed = placeCalls([call("a", 1), call("b", 1, "blocked_policy")], spent)
    expect(callsToName(placed).map((item) => item.call.callId)).toEqual(["b"])
  })
})
