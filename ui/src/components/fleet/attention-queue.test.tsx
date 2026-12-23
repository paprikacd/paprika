import { fireEvent, render, screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { AttentionQueue } from "@/components/fleet/attention-queue"
import type { FleetApplicationSummary } from "@/lib/fleet-client"
import { createFleetFocusCoordinator } from "@/lib/fleet-focus"

function application(
  name: string,
  overrides: Partial<FleetApplicationSummary> = {},
): FleetApplicationSummary {
  return {
    identity: { namespace: "data", name },
    project: { namespace: "tenant", name: "analytics" },
    targets: [],
    currentStage: "staging",
    currentClusterLabel: "prod-us-1",
    sourceType: "git",
    sourceRevision: "f8a31b2",
    health: "healthy",
    sync: "synced",
    driftCount: 0,
    missingResourceCount: 0,
    releaseState: "complete",
    rolloutState: "healthy",
    resourceCount: 6,
    repositoryConnection: "healthy",
    observabilityConnection: "healthy",
    blockedGateCount: 0,
    lastTransitionUnixMs: BigInt(1_725_000_000_000),
    attentionLabel: "",
    attentionDetail: "",
    attentionResource: "",
    capabilities: [],
    ...overrides,
  }
}

function renderQueue(
  applications: FleetApplicationSummary[],
  total = BigInt(applications.length),
  onSelectApplication = vi.fn(),
) {
  render(
    <AttentionQueue
      applications={applications}
      total={total}
      sources={undefined}
      onSelectApplication={onSelectApplication}
      onFocusedApplication={vi.fn()}
      focusCoordinator={createFleetFocusCoordinator({ announce: vi.fn() })}
      getResultsHeadingTarget={() => null}
    />,
  )
  return { onSelectApplication }
}

describe("AttentionQueue", () => {
  it("keeps the server's impact order and ranks against it", () => {
    renderQueue([
      application("reporting-etl", { health: "missing", sync: "out_of_sync" }),
      application("checkout-api", { health: "degraded", sync: "out_of_sync" }),
      application("ledger-worker", { health: "progressing" }),
    ])

    const rows = screen
      .getAllByRole("row")
      .filter((row) => row.getAttribute("aria-rowindex") !== "1")
    expect(rows.map((row) => row.getAttribute("aria-label"))).toEqual([
      "data/reporting-etl",
      "data/checkout-api",
      "data/ledger-worker",
    ])
    expect(within(rows[0]).getByText("1")).toBeInTheDocument()
    expect(within(rows[2]).getByText("3")).toBeInTheDocument()
  })

  it("explains each entry from fields the index actually returns", () => {
    renderQueue([
      application("reporting-etl", { health: "missing", sync: "out_of_sync" }),
      application("checkout-api", { health: "degraded", sync: "out_of_sync" }),
      application("ledger-worker", { health: "progressing" }),
      application("gate-held", { blockedGateCount: 2, health: "unknown" }),
    ])

    expect(screen.getAllByText("Something it needs is missing from the cluster")).not.toHaveLength(0)
    expect(screen.getAllByText("Degraded, and it differs from Git")).not.toHaveLength(0)
    expect(screen.getAllByText("Moving")).not.toHaveLength(0)
    expect(screen.getAllByText("Waits for an approval")).not.toHaveLength(0)
  })

  it("says the specific reason when the fleet index supplies one", () => {
    renderQueue([
      application("checkout-api", {
        health: "degraded",
        attentionLabel: "deployment/web degraded",
        attentionDetail: "0/3 replicas ready",
      }),
      application("ledger-worker", {
        health: "failed",
        attentionLabel: "release retries exhausted",
      }),
    ])

    expect(screen.getAllByText(/^deployment\/web degraded/)).not.toHaveLength(0)
    expect(screen.getAllByText(/0\/3 replicas ready/)).not.toHaveLength(0)
    expect(screen.getAllByText("release retries exhausted")).not.toHaveLength(0)
    expect(screen.queryByText("Its workload is failing")).not.toBeInTheDocument()
  })

  it("counts applications in the pagination contract, not loaded rows", () => {
    renderQueue([application("reporting-etl", { health: "failed" })], BigInt(200))

    expect(screen.getByRole("table", { name: "Attention queue" })).toHaveAttribute(
      "aria-rowcount",
      "201",
    )
  })

  it("opens an application from the keyboard as well as the pointer", () => {
    const { onSelectApplication } = renderQueue([
      application("reporting-etl", { health: "failed" }),
    ])

    const row = screen.getByRole("row", { name: "data/reporting-etl" })
    expect(row).toHaveAttribute("tabindex", "0")
    fireEvent.keyDown(row, { key: "Enter" })

    expect(onSelectApplication).toHaveBeenCalledWith({
      namespace: "data",
      name: "reporting-etl",
    })
  })

  it("states health in words, not only in the accent colour", () => {
    renderQueue([application("reporting-etl", { health: "missing" })])

    expect(screen.getByRole("img", { name: "Missing" })).toBeInTheDocument()
  })
})
