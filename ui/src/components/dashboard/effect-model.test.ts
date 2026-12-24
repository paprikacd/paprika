import { describe, expect, it } from "vitest"

import { EffectInvocationDetail } from "@/gen/paprika/workflows/v1/workflows_pb"

import { questionsOf, readTarget, wayBack } from "./effect-model"

const outcome = (phase: string, attribution = "pending", actionCompletion = "pending") => ({
  phase,
  attribution,
  actionCompletion,
})

describe("effect model", () => {
  it("only calls an effect proved when an answer ties it to this run", () => {
    expect(wayBack(outcome("action_completed", "attributed_to_this_invocation"))).toBe("back")
    expect(wayBack(outcome("outcome_unknown", "desired_state_unattributed"))).toBe("unproven")
    expect(wayBack(outcome("outcome_unknown", "uncertain_preserved"))).toBe("lost")
    expect(wayBack(outcome("cancelled_effect_active", "pending", "cancelled_active"))).toBe("lost")
  })

  it("tells what never left from what came back unchanged", () => {
    expect(wayBack(outcome("conflict_stale_target"))).toBe("stopped")
    expect(wayBack(outcome("dispatched", "confirmed_not_applied"))).toBe("refused")
    expect(wayBack(outcome("dispatched"))).toBe("going")
  })

  it("reads the target the server writes, and leaves the rest alone", () => {
    expect(readTarget("production/omega/commerce Deployment/checkout")).toEqual({
      target: "checkout",
      where: "Deployment on production/omega",
    })
    expect(readTarget("somewhere")).toEqual({ target: "somewhere", where: "" })
  })

  it("does not take a finished action as proof that it helped", () => {
    const questions = questionsOf(
      new EffectInvocationDetail({
        phase: "action_completed",
        attribution: "attributed_to_this_invocation",
        postChangeVerification: "not_run",
        recoveryOutcome: "not_evaluated",
      }),
    )
    expect(questions.map((question) => question.mark)).toEqual(["healthy", "pending", "pending"])
    expect(questions[2].answer).toBe("Not checked yet.")
  })
})
