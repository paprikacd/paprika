import { describe, it, expect, vi } from "vitest"
import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"

import {
  FleetObjectKey,
  PipelineRunOutcome,
  PipelineRunStep,
  PipelineRunSummary,
} from "@/gen/paprika/v1/api_pb"
import {
  PipelineRunHistoryBoard,
  comparePipelineRuns,
  formatDurationDelta,
} from "../pipeline-run-history"

function makeRun(
  runNumber: number,
  runName: string,
  outcome: PipelineRunOutcome,
  durationMs: number,
  steps: { name: string; phase: string; durationMs: number }[]
): PipelineRunSummary {
  return new PipelineRunSummary({
    identity: new FleetObjectKey({ namespace: "prod", name: runName }),
    pipeline: new FleetObjectKey({ namespace: "prod", name: "deploy-web" }),
    runNumber: BigInt(runNumber),
    outcome,
    durationMs: BigInt(durationMs),
    stepsTotal: steps.length,
    stepsSucceeded: steps.filter((s) => s.phase === "Succeeded").length,
    triggeredBy: "git-webhook",
    finishedAtUnixMs: BigInt(1765713600000 + runNumber * 60000),
    steps: steps.map(
      (s) =>
        new PipelineRunStep({
          name: s.name,
          phase: s.phase,
          durationMs: BigInt(s.durationMs),
        })
    ),
  })
}

describe("PipelineRunHistoryBoard", () => {
  it("computes side-by-side step outcome and duration deltas", () => {
    const run1 = makeRun(1, "run-1", PipelineRunOutcome.FAILED, 42000, [
      { name: "build", phase: "Succeeded", durationMs: 20000 },
      { name: "test", phase: "Failed", durationMs: 22000 },
    ])
    const run2 = makeRun(2, "retry-2", PipelineRunOutcome.SUCCEEDED, 28000, [
      { name: "build", phase: "Succeeded", durationMs: 18000 },
      { name: "test", phase: "Succeeded", durationMs: 10000 },
    ])

    const cmp = comparePipelineRuns(run1, run2)
    expect(cmp.durationDeltaMs).toBe(-14000)
    expect(formatDurationDelta(cmp.durationDeltaMs)).toBe("-14s")
    expect(cmp.steps).toHaveLength(2)
    expect(cmp.steps[0].outcomeChange).toBe("unchanged")
    expect(cmp.steps[1].outcomeChange).toBe("improved")
    expect(cmp.steps[1].durationDeltaMs).toBe(-12000)
  })

  it("renders historical runs, comparison matrix, clone links and retry actions", async () => {
    const user = userEvent.setup()
    const onSelectStep = vi.fn()
    const onOpenRetryStep = vi.fn()

    const runs = [
      makeRun(2, "retry-2", PipelineRunOutcome.SUCCEEDED, 28000, [
        { name: "build", phase: "Succeeded", durationMs: 18000 },
        { name: "test", phase: "Succeeded", durationMs: 10000 },
      ]),
      makeRun(1, "run-1", PipelineRunOutcome.FAILED, 42000, [
        { name: "build", phase: "Succeeded", durationMs: 20000 },
        { name: "test", phase: "Failed", durationMs: 22000 },
      ]),
    ]

    render(
      <PipelineRunHistoryBoard
        pipelineNamespace="prod"
        pipelineName="deploy-web"
        runs={runs}
        canRetryInPlace
        onSelectStep={onSelectStep}
        onOpenRetryStep={onOpenRetryStep}
      />
    )

    expect(screen.getByRole("heading", { name: "Runs so far" })).toBeInTheDocument()
    expect(screen.getByText(/^The last 2, oldest first/)).toBeInTheDocument()
    expect(screen.getByTestId("pipeline-run-comparison")).toBeInTheDocument()
    expect(screen.getByText("Recovered")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "test" }))
    expect(onSelectStep).toHaveBeenCalledWith("test")

    expect(screen.getByText("It failed before and succeeded here. This one took 14s less.")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: /^All of them\s*2$/ }))
    await user.click(screen.getByRole("button", { name: "Try test again" }))
    expect(onOpenRetryStep).toHaveBeenCalledWith("test")

    const cloneLinks = screen.getAllByRole("link", { name: "Copy and run" })
    expect(cloneLinks[0]).toHaveAttribute(
      "href",
      "/dashboard/pipelines/editor?namespace=prod&name=deploy-web&clone=1"
    )
  })
})
