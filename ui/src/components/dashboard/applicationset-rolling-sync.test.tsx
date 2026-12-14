import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import {
  ApplicationSetRollingSync,
  isRollingSyncActive,
  parseAppRef,
} from "@/components/dashboard/applicationset-rolling-sync"
import { ApplicationSet, RollingSyncProgress } from "@/gen/paprika/v1/api_pb"

describe("ApplicationSetRollingSync", () => {
  it("renders active step, health-gated waiting app link, and pending applications", () => {
    const appSet = new ApplicationSet({
      name: "payments-fleet",
      namespace: "platform",
      applications: 4,
      phase: "Ready",
      rollingSync: new RollingSyncProgress({
        step: 2,
        waitingFor: "payments-eu",
        pending: ["payments-eu", "payments-ap/worker"],
      }),
    })

    render(<ApplicationSetRollingSync applicationSet={appSet} />)

    expect(screen.getByText("Step 2 · Health-gated")).toBeInTheDocument()
    expect(screen.getByText("Step 2")).toBeInTheDocument()
    expect(screen.getByText(/Pending applications \(2\)/)).toBeInTheDocument()

    const inspectLink = screen.getByRole("link", { name: "Inspect payments-eu" })
    expect(inspectLink).toHaveAttribute(
      "href",
      "/dashboard/application?namespace=platform&name=payments-eu",
    )

    const crossNsLink = screen.getByRole("link", { name: "payments-ap/worker" })
    expect(crossNsLink).toHaveAttribute(
      "href",
      "/dashboard/application?namespace=payments-ap&name=worker",
    )
    expect(screen.getByText("Gating step")).toBeInTheDocument()
    expect(screen.getByText("Queued")).toBeInTheDocument()
  })

  it("renders an honest idle state when no RollingSync wave is active", () => {
    const appSet = new ApplicationSet({
      name: "idle-set",
      namespace: "prod",
      applications: 2,
      phase: "Ready",
    })

    render(<ApplicationSetRollingSync applicationSet={appSet} />)

    expect(screen.getByText("Idle")).toBeInTheDocument()
    expect(
      screen.getByText(/No RollingSync wave is currently active/),
    ).toBeInTheDocument()
    expect(isRollingSyncActive(appSet.rollingSync)).toBe(false)
  })

  it("parses qualified and unqualified app references cleanly", () => {
    expect(parseAppRef("prod/checkout", "default")).toEqual({
      namespace: "prod",
      name: "checkout",
      display: "prod/checkout",
    })
    expect(parseAppRef("checkout", "payments")).toEqual({
      namespace: "payments",
      name: "checkout",
      display: "checkout",
    })
  })
})
