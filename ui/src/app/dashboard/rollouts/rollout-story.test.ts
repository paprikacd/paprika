import { describe, expect, it } from "vitest"

import {
  DataState,
  Rollout,
  RolloutHistoryStats,
  RolloutStep,
} from "@/gen/paprika/v1/api_pb"

import {
  parseGoDuration,
  rolloutSay,
  rolloutsSay,
  rolloutStanding,
  shortDuration,
  stepRemainingMs,
} from "./rollout-story"

const NOW = 1_765_713_660_000
const seconds = (ms: number) => BigInt(Math.floor(ms / 1000))

function canary(patch: Partial<Rollout> = {}): Rollout {
  return new Rollout({
    name: "checkout-api",
    strategyType: "Canary",
    phase: "Progressing",
    targetKind: "Deployment",
    targetName: "checkout-api",
    currentStep: 1,
    currentWeight: 25,
    currentStepStartedAt: seconds(NOW - 240_000),
    canarySteps: [
      new RolloutStep({ setWeight: 10, duration: "5m0s" }),
      new RolloutStep({ setWeight: 25, duration: "10m0s" }),
      new RolloutStep({ setWeight: 100 }),
    ],
    ...patch,
  })
}

describe("durations", () => {
  it("reads what Go prints and says it short", () => {
    expect(parseGoDuration("1h2m3s")).toBe(3_723_000)
    expect(parseGoDuration("1.5s")).toBe(1_500)
    expect(parseGoDuration("300ms")).toBe(300)
    expect(parseGoDuration("")).toBe(0)
    expect(shortDuration(45_000)).toBe("45 s")
    expect(shortDuration(600_000)).toBe("10 min")
    expect(shortDuration(3_900_000)).toBe("1 h 5 min")
    expect(shortDuration(0)).toBe("")
  })
})

describe("stepRemainingMs", () => {
  it("counts from the step's start, which the API sends in seconds", () => {
    expect(stepRemainingMs(canary(), NOW)).toBe(360_000)
    expect(stepRemainingMs(canary(), NOW + 3_600_000)).toBe(0)
  })

  it("says nothing when the step has no wait, no start, or the clock is unknown", () => {
    expect(stepRemainingMs(canary({ currentStep: 2 }), NOW)).toBeUndefined()
    expect(
      stepRemainingMs(canary({ currentStepStartedAt: BigInt(0) }), NOW),
    ).toBeUndefined()
    expect(stepRemainingMs(canary(), 0)).toBeUndefined()
  })
})

describe("rolloutSay", () => {
  const say = (patch: Partial<Rollout>) => rolloutSay(canary(patch), [], NOW)

  it("says the step, and what comes next and when", () => {
    expect(say({})).toBe(
      "Canary on Deployment/checkout-api, step 2 of 3. It moves to 100% in 6 min, unless a check fails.",
    )
    expect(say({ currentStep: 2, currentWeight: 100 })).toBe(
      "Canary on Deployment/checkout-api, step 3 of 3. It finishes next, unless a check fails.",
    )
  })

  it("says who has to act when it is held", () => {
    expect(say({ phase: "Paused", paused: true })).toMatch(
      /held at 25%, step 2 of 3, and nothing moves until someone lets it go on/,
    )
  })

  it("adds the controller's own reason only when it stopped", () => {
    expect(say({ message: "Canary step 1 at weight 25" })).not.toMatch(/weight 25/)
    expect(
      say({ phase: "Aborted", abort: true, message: "Error rate too high" }),
    ).toMatch(/stopped at 25%, step 2 of 3.*Error rate too high\.$/)
  })

  it("does not claim steps or a target the rollout does not have", () => {
    const sentence = rolloutSay(
      new Rollout({ strategyType: "Rolling", phase: "Progressing" }),
      [],
      NOW,
    )
    expect(sentence).toBe("Rolling release. Pods are being replaced.")
    expect(rolloutSay(new Rollout({}), [], NOW)).toBe(
      "Rollout. Its state is not reported.",
    )
  })

  it("tells a blue-green change-over from its preview", () => {
    expect(
      say({ strategyType: "BlueGreen", canarySteps: [], phase: "Paused", canaryRs: "b" }),
    ).toMatch(/nobody sees it yet\. It waits to go live\./)
    expect(
      say({
        strategyType: "BlueGreen",
        canarySteps: [],
        previousActiveRs: "a",
        promotedAt: seconds(NOW - 15_000),
        scaleDownDelaySeconds: 60,
      }),
    ).toMatch(/Everyone is on the new version, and the old one stays warm for 45s\./)
    // An abort leaves the preview's name behind; it is not a staged preview.
    expect(
      say({
        strategyType: "BlueGreen",
        canarySteps: [],
        phase: "Aborted",
        canaryRs: "b",
      }),
    ).toMatch(/It was stopped/)
  })
})

describe("rolloutStanding", () => {
  it("gives the share and the time left only where both are known", () => {
    expect(rolloutStanding(canary(), NOW)).toEqual({
      tone: "live",
      label: "25%, 6 min left",
    })
    expect(
      rolloutStanding(new Rollout({ phase: "Progressing" }), NOW),
    ).toEqual({ tone: "live", label: "Moving" })
    expect(rolloutStanding(new Rollout({}), NOW)).toEqual({
      tone: "unknown",
      label: "Not reported",
    })
  })
})

describe("rolloutsSay", () => {
  const rollouts = [
    canary(),
    canary({ phase: "Paused" }),
    new Rollout({ phase: "Degraded" }),
    new Rollout({ phase: "Healthy" }),
  ]

  it("counts what moves, what is held and what needs a look", () => {
    expect(rolloutsSay({ rollouts, namespace: "", now: NOW })).toBe(
      "One is moving, one is held and one needs a look.",
    )
    expect(rolloutsSay({ rollouts: [], namespace: "payments", now: NOW })).toBe(
      "Nothing is moving in payments.",
    )
  })

  it("adds the week only from real counts, and only when it is the week", () => {
    const stats = (patch: Partial<RolloutHistoryStats>) =>
      new RolloutHistoryStats({
        state: DataState.OK,
        total: BigInt(38),
        succeeded: BigInt(36),
        medianDurationMs: BigInt(840_000),
        windowStartUnixMs: BigInt(NOW - 7 * 86_400_000),
        ...patch,
      })
    const say = (patch: Partial<RolloutHistoryStats>) =>
      rolloutsSay({ rollouts: [], namespace: "", stats: stats(patch), now: NOW })
    expect(say({})).toBe(
      "Nothing is moving. Of 38 that finished in the last 7 days, 36 went well, and half took under 14 min.",
    )
    expect(say({ windowStartUnixMs: BigInt(NOW - 90 * 86_400_000) })).toMatch(
      /Of the last 38 that finished, 36 went well/,
    )
    expect(say({ state: DataState.NOT_AVAILABLE })).toBe("Nothing is moving.")
  })
})
