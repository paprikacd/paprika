import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import {
  ApplicationSummary,
  FleetCapability,
  FleetConnectionState,
  FleetHealth,
  FleetRolloutState,
  FleetSyncState,
} from "@/gen/paprika/v1/api_pb"
import { DEFAULT_FLEET_QUERY } from "@/lib/fleet-query"

import {
  AttentionBoard,
  attentionAction,
  attentionReason,
} from "./attention-board"

function application(
  overrides: Partial<ConstructorParameters<typeof ApplicationSummary>[0]> = {}
) {
  return new ApplicationSummary({
    identity: { namespace: "payments", name: "checkout-api" },
    project: { namespace: "payments", name: "core" },
    health: FleetHealth.HEALTHY,
    sync: FleetSyncState.SYNCED,
    repositoryConnection: FleetConnectionState.HEALTHY,
    rolloutState: FleetRolloutState.HEALTHY,
    resourceCount: 12,
    lastTransitionUnixMs: BigInt(0),
    attentionLabel: "",
    attentionDetail: "",
    attentionResource: "",
    ...overrides,
  })
}

describe("attentionReason", () => {
  it("names a failing workload", () => {
    expect(attentionReason(application({ health: FleetHealth.FAILED }))).toBe(
      "Its workload is failing"
    )
  })

  it("counts the resources a missing application has lost", () => {
    expect(
      attentionReason(
        application({ health: FleetHealth.MISSING, missingResourceCount: 3 })
      )
    ).toBe("3 resources missing from the cluster")
  })

  it("leads with an unreachable source, because nothing downstream is trustworthy", () => {
    expect(
      attentionReason(
        application({
          repositoryConnection: FleetConnectionState.UNHEALTHY,
          health: FleetHealth.DEGRADED,
        })
      )
    ).toBe("Its source cannot be reached, so the last good sync stays. Its health checks are failing")
  })

  it("counts drifted resources rather than describing them", () => {
    expect(
      attentionReason(
        application({ sync: FleetSyncState.OUT_OF_SYNC, driftCount: 3 })
      )
    ).toBe("3 resources differ from Git")
  })

  it("says why a healthy application is ranked instead of inventing a fault", () => {
    expect(attentionReason(application())).toBe(
      "Listed for its reach: 12 resources"
    )
  })
})

describe("attentionAction", () => {
  it("offers Approve only when the caller actually holds the capability", () => {
    const blocked = application({ blockedGateCount: 1 })
    expect(attentionAction(blocked, DEFAULT_FLEET_QUERY).label).toBe("View")

    const permitted = application({
      blockedGateCount: 1,
      capabilities: [FleetCapability.GATE_APPROVE],
    })
    expect(attentionAction(permitted, DEFAULT_FLEET_QUERY).label).toBe("Approve")
  })

  it("sends an unreachable source to its repository", () => {
    const action = attentionAction(
      application({
        repositoryConnection: FleetConnectionState.UNHEALTHY,
        repository: { namespace: "payments", name: "checkout" },
      }),
      DEFAULT_FLEET_QUERY
    )
    expect(action.label).toBe("Fix source")
    expect(action.href).toContain("/dashboard/repositories/")
  })
})

describe("AttentionBoard", () => {
  it("shows the server's ranking and how much of it is behind the column", () => {
    render(
      <AttentionBoard
        applications={[
          application({ health: FleetHealth.FAILED }),
          application({
            identity: { namespace: "platform", name: "notifications" },
            health: FleetHealth.DEGRADED,
          }),
        ]}
        attentionTotal={BigInt(17)}
        hasMore
        now={Date.now()}
        state={DEFAULT_FLEET_QUERY}
      />
    )

    expect(
      screen.getByText(/^2 of 17, sorted by how much each one affects/)
    ).toBeDefined()
    expect(
      screen.getByRole("link", { name: "Open the queue" })
    ).toBeDefined()
    expect(
      screen.getByRole("link", { name: "View checkout-api" })
    ).toBeDefined()
  })

  it("says the queue is empty rather than drawing an empty table", () => {
    render(
      <AttentionBoard
        applications={[]}
        attentionTotal={BigInt(0)}
        hasMore={false}
        now={Date.now()}
        state={DEFAULT_FLEET_QUERY}
      />
    )
    expect(screen.getByText("Nothing needs you.")).toBeDefined()
  })

  it("gives the page's one red action to the first approval that waits", () => {
    const waiting = { blockedGateCount: 1, capabilities: [FleetCapability.GATE_APPROVE] }
    render(
      <AttentionBoard
        applications={["first", "second"].map((name) =>
          application({ ...waiting, identity: { namespace: "payments", name } })
        )}
        attentionTotal={BigInt(2)}
        hasMore={false}
        now={Date.now()}
        state={DEFAULT_FLEET_QUERY}
      />
    )
    expect(screen.getByRole("link", { name: "Approve first" })).toHaveClass("bg-action")
    expect(screen.getByRole("link", { name: "Approve second" })).not.toHaveClass("bg-action")
  })
})
