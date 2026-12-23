import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import { Condition, Rollout, RolloutAnalysisCheck } from "@/gen/paprika/v1/api_pb"
import { deriveBlueGreenOverview } from "./bluegreen-model"
import { BlueGreenPreviewBoard } from "./bluegreen-preview-board"
import { RolloutActions } from "./rollout-actions"
import type { AnalysisRow } from "./rollout-model"
import type { RolloutConsoleClient } from "./rollout-queries"

function makeClient(): RolloutConsoleClient {
  return {
    promoteRollout: vi.fn(async () => ({})),
    abortRollout: vi.fn(async () => ({})),
    holdRollout: vi.fn(async () => ({})),
    resumeRollout: vi.fn(async () => ({})),
  } as unknown as RolloutConsoleClient
}

describe("BlueGreenPreviewBoard", () => {
  it("renders preview service, failed pre-promotion analysis block, and promote preview button", async () => {
    const user = userEvent.setup()
    const client = makeClient()
    const nowMs = 1_765_713_660_000

    const rollout = new Rollout({
      name: "shop",
      namespace: "prod",
      strategyType: "BlueGreen",
      phase: "Degraded",
      replicas: 2,
      activeService: "shop-active",
      previewService: "shop-preview",
      stableRs: "shop-active-1111",
      canaryRs: "shop-preview-2222",
      stableReadyReplicas: 2,
      canaryReadyReplicas: 2,
      autoPromotionSeconds: 60,
      previewHealthyAt: BigInt(Math.floor((nowMs - 20_000) / 1000)),
      analysisChecks: [new RolloutAnalysisCheck({ type: "http", metric: "smoke-check" })],
      conditions: [
        new Condition({
          type: "Progressing",
          status: "False",
          reason: "AnalysisFailed",
          message: "preview 5xx rate 0.08 > 0.01",
        }),
      ],
    })

    const rows: AnalysisRow[] = [
      {
        key: "smoke",
        name: "smoke-check",
        query: "http://shop-preview/healthz",
        tone: "failed",
        result: "Failed",
        message: "preview 5xx rate 0.08 > 0.01",
        checkedAt: "",
      },
    ]

    render(
      <>
        <RolloutActions rollout={rollout} client={client} />
        <BlueGreenPreviewBoard rollout={rollout} analysisRows={rows} nowMs={nowMs} />
      </>,
    )

    expect(
      screen.getByRole("heading", { name: "The next version, which nobody sees yet" }),
    ).toBeInTheDocument()
    expect(screen.getByText("svc/shop-active")).toBeInTheDocument()
    expect(screen.getByText("svc/shop-preview")).toBeInTheDocument()
    expect(screen.getByText("Checks failed")).toBeInTheDocument()
    expect(screen.getByRole("alert")).toHaveTextContent(
      /can.t go live by itself.*preview 5xx rate 0.08 > 0.01/,
    )

    await user.click(screen.getByRole("button", { name: "Promote preview" }))
    expect(client.promoteRollout).toHaveBeenCalledWith({ namespace: "prod", name: "shop" })
  })

  it("shows the version from before, still warm, and switches back to it on a second press", async () => {
    const user = userEvent.setup()
    const client = makeClient()
    const nowMs = 1_765_713_700_000

    const rollout = new Rollout({
      name: "shop",
      namespace: "prod",
      strategyType: "BlueGreen",
      phase: "Progressing",
      replicas: 2,
      activeService: "shop-active",
      previewService: "shop-preview",
      stableRs: "shop-active-2222",
      previousActiveRs: "shop-active-1111",
      stableReadyReplicas: 2,
      canaryReadyReplicas: 2,
      scaleDownDelaySeconds: 60,
      promotedAt: BigInt(Math.floor((nowMs - 15_000) / 1000)),
    })

    const view = deriveBlueGreenOverview(rollout, [], nowMs)
    expect(view.stage).toBe("draining")
    expect(view.canFastSwitchback).toBe(true)
    expect(view.drainRemainingMs).toBe(45_000)

    render(
      <>
        <RolloutActions rollout={rollout} client={client} />
        <BlueGreenPreviewBoard rollout={rollout} analysisRows={[]} nowMs={nowMs} />
      </>,
    )

    expect(screen.getByText("shop-active-1111")).toBeInTheDocument()
    expect(screen.getByText(/Switchback window: 45s left/i)).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Switch back" }))
    expect(screen.getByText("Switch shop-active back to shop-active-1111?")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Switch back" }))
    expect(client.abortRollout).toHaveBeenCalledWith({ namespace: "prod", name: "shop" })
  })
})
