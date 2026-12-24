import { describe, expect, it, vi } from "vitest"

vi.mock("@/lib/use-application-data", () => ({ applicationClient: {}, applicationQueryKey: () => [] }))

import type { FlatTreeNode } from "@/components/dashboard/resource-list-table"
import { Application, PipelineRunOutcome, PipelineRunSummary } from "@/gen/paprika/v1/api_pb"

import { settingsOf, settingsSay, toYaml } from "./manifest-tab"
import { runsSay, stretchesOf } from "./pipelines-tab"
import { resourcesSay } from "./resources-tab"

describe("the manifest section", () => {
  it("marks what was asked for and not applied yet", () => {
    const settings = settingsOf(
      new Application({ parameters: { replicas: "4", region: "eu" }, appliedParameters: { replicas: "2", region: "eu", old: "1" } }),
    )
    expect(settings.map(({ key, waits }) => [key, waits])).toEqual([
      ["replicas", true],
      ["region", false],
      ["old", true],
    ])
    expect(settingsSay(settings)).toBe("3 settings of its own. 2 are not applied yet.")
    // A setting that was dropped is not part of what the application asks for.
    expect(toYaml(settings)).toBe('replicas: "4"\nregion: "eu"')
  })

  it("does not read an unreported record as nothing applied", () => {
    const [setting] = settingsOf(new Application({ parameters: { replicas: "4" } }))
    expect(setting).toMatchObject({ applied: undefined, waits: false })
  })
})

const run = (runNumber: number, seconds: number, outcome: PipelineRunOutcome, steps: [string, number, number, string][] = []) =>
  new PipelineRunSummary({
    runNumber: BigInt(runNumber),
    startedAtUnixMs: 1_800_000_000_000n,
    finishedAtUnixMs: outcome ? 1_800_000_000_000n + BigInt(seconds * 1000) : 0n,
    durationMs: BigInt(seconds * 1000),
    outcome,
    steps: steps.map(([name, start, length, phase]) => ({
      name,
      phase,
      startedAtUnixMs: 1_800_000_000_000n + BigInt(start * 1000),
      durationMs: BigInt(length * 1000),
    })),
  })

describe("the pipelines section", () => {
  it("draws steps in the order they started, with the wait between them", () => {
    const stretches = stretchesOf(
      run(7, 100, PipelineRunOutcome.FAILED, [
        ["test", 60, 40, "Failed"],
        ["build", 0, 30, "Succeeded"],
      ]),
    )
    expect(stretches.map(({ name, ms, kind }) => [name, ms / 1000, kind])).toEqual([
      ["build", 30, "ran"],
      ["Waiting", 30, "waited"],
      ["test", 40, "failed"],
    ])
  })

  it("holds the newest run against the good ones", () => {
    const good = PipelineRunOutcome.SUCCEEDED
    expect(runsSay([])).toBe("No pipeline run has carried this application yet.")
    expect(runsSay([run(9, 120, good), run(8, 60, good), run(7, 90, good)])).toBe("Run 9: done after 2m 00s. Good runs usually take 1m 30s.")
    expect(runsSay([run(9, 45, PipelineRunOutcome.FAILED, [["test", 0, 45, "Failed"]])])).toBe("Run 9: failed at test after 45s.")
  })
})

describe("the resources section", () => {
  const node = (health: string): FlatTreeNode => ({ kind: "Pod", name: health, namespace: "ns", health, managed: true })

  it("counts health and drift, and says when nobody reports them", () => {
    expect(resourcesSay([], undefined)).toBe("No objects are reported for this application.")
    expect(resourcesSay([node("Healthy"), node("Degraded")], 1)).toBe("2 objects on the cluster, 1 of them healthy. 1 differs from Git.")
    expect(resourcesSay([node("Healthy")], 0)).toBe("1 object on the cluster, all healthy. All match Git.")
    expect(resourcesSay([node("Unknown")], undefined)).toBe("1 object on the cluster, and none reports its health.")
  })
})
