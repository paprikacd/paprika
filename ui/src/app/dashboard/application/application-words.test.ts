import { describe, expect, it } from "vitest"

import { Application, LifecyclePhase, LifecyclePhaseState, LifecyclePhaseStatus, Ownership } from "@/gen/paprika/v1/api_pb"

import { applicationSay, syncState } from "./application-words"

const application = new Application({ name: "checkout", synced: true, outOfSync: 0, currentStage: "production" })
const step = (phase: LifecyclePhase, state: LifecyclePhaseState) => new LifecyclePhaseStatus({ phase, state })

describe("the sentence under an application's name", () => {
  it("says health, Git and place", () => {
    expect(applicationSay({ application, health: "healthy" })).toBe("Healthy. Matches Git. On production.")
    expect(
      applicationSay({ application, health: "healthy", ownership: new Ownership({ owner: "payments", tier: 1 }) }),
    ).toBe("Healthy. Matches Git. payments, tier 1, on production.")
  })

  it("puts a broken step before a moving one", () => {
    const phases = [
      step(LifecyclePhase.TEST, LifecyclePhaseState.FAILED),
      step(LifecyclePhase.DEPLOY, LifecyclePhaseState.RUNNING),
    ]
    expect(applicationSay({ application, health: "healthy", phases })).toMatch(/^Healthy, but test failed\./)
    expect(applicationSay({ application, health: "degraded", phases: phases.slice(1) })).toMatch(/^Degraded, and deploying now\./)
  })

  it("does not call silence a match", () => {
    const observation = { sync: "unknown", driftCount: 0 } as unknown as Parameters<typeof syncState>[1]
    expect(syncState(application, observation).differing).toBeUndefined()
    expect(applicationSay({ application, observation, health: "unknown" })).toBe(
      "Its health is not reported. Nobody has reported how it compares with Git. On production.",
    )
  })
})
