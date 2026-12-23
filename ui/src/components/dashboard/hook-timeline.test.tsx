import { render, screen, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import {
  HookTimeline,
  formatHookDuration,
  groupHooksByPhaseAndWave,
} from "@/components/dashboard/hook-timeline"
import { HookStatus } from "@/gen/paprika/v1/api_pb"

describe("HookTimeline", () => {
  it("groups hooks into PreSync -> Sync (ordered waves) -> PostSync -> SyncFail", () => {
    const hooks = [
      new HookStatus({
        kind: "Job",
        name: "notify-failure",
        namespace: "prod",
        phase: "SyncFail",
        status: "Failed",
        syncWave: 0,
        startedAt: BigInt(1_700_000_200),
        completedAt: BigInt(1_700_000_215),
        message: "Alert dispatched",
      }),
      new HookStatus({
        kind: "Job",
        name: "smoke-test",
        namespace: "prod",
        phase: "PostSync",
        status: "Succeeded",
        syncWave: 0,
        startedAt: BigInt(1_700_000_120),
        completedAt: BigInt(1_700_000_165),
        message: "Smoke passed",
      }),
      new HookStatus({
        kind: "Job",
        name: "sync-wave-2",
        namespace: "prod",
        phase: "Sync",
        status: "Running",
        syncWave: 2,
        startedAt: BigInt(1_700_000_100),
        message: "Applying wave 2",
      }),
      new HookStatus({
        kind: "Job",
        name: "sync-wave-neg1",
        namespace: "prod",
        phase: "Sync",
        status: "Succeeded",
        syncWave: -1,
        startedAt: BigInt(1_700_000_050),
        completedAt: BigInt(1_700_000_062),
        message: "CRD prep complete",
      }),
      new HookStatus({
        kind: "Job",
        name: "db-migrate",
        namespace: "prod",
        phase: "PreSync",
        status: "Succeeded",
        syncWave: 0,
        startedAt: BigInt(1_700_000_000),
        completedAt: BigInt(1_700_000_030),
        message: "Schema migrated",
      }),
    ]

    const grouped = groupHooksByPhaseAndWave(hooks)
    expect(grouped.map((g) => g.phase)).toEqual(["PreSync", "Sync", "PostSync", "SyncFail"])
    expect(grouped[1].waves.map((w) => w.wave)).toEqual([-1, 2])

    render(<HookTimeline hooks={hooks} />)

    const phaseBlocks = screen
      .getAllByTestId(/^hook-phase-/)
      .map((el) => el.getAttribute("data-testid"))
    expect(phaseBlocks).toEqual([
      "hook-phase-PreSync",
      "hook-phase-Sync",
      "hook-phase-PostSync",
      "hook-phase-SyncFail",
    ])

    const syncBlock = screen.getByTestId("hook-phase-Sync")
    expect(within(syncBlock).getByText("Wave -1")).toBeInTheDocument()
    expect(within(syncBlock).getByText("Wave 2")).toBeInTheDocument()
    expect(within(syncBlock).getByText("sync-wave-neg1")).toBeInTheDocument()
    expect(within(syncBlock).getByText("sync-wave-2")).toBeInTheDocument()
    expect(within(syncBlock).getByText("Succeeded, 12s")).toBeInTheDocument()
    expect(within(syncBlock).getByText("Running")).toBeInTheDocument()
  })

  it("formats durations accurately across seconds, minutes, and hours", () => {
    expect(formatHookDuration(BigInt(100), BigInt(142), "Succeeded")).toBe("42s")
    expect(formatHookDuration(BigInt(100), BigInt(225), "Succeeded")).toBe("2m 5s")
    expect(formatHookDuration(BigInt(100), BigInt(3760), "Succeeded")).toBe("1h 1m")
    expect(formatHookDuration(BigInt(100), BigInt(0), "Running")).toBe("running")
    expect(formatHookDuration(BigInt(0), BigInt(0), "Succeeded")).toBe("")
  })

  it("renders nothing when there are no hooks", () => {
    const { container } = render(<HookTimeline hooks={[]} />)
    expect(container.firstChild).toBeNull()
  })
})
