import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { ApplicationSet, RollingSyncProgress } from "@/gen/paprika/v1/api_pb"

import { ApplicationSetRollingSync, SetDrawing } from "./rolling-sync"
import {
  isRollingSyncActive,
  parseAppRef,
  setSentence,
  setsSentence,
} from "./set-standing"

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

    expect(screen.getByText("Step 2, held")).toBeInTheDocument()
    expect(screen.getByText("2 wait for the update")).toBeInTheDocument()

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
    expect(screen.getByText("Holds the others")).toBeInTheDocument()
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

    expect(screen.getByText("Nothing is moving")).toBeInTheDocument()
    expect(
      screen.getByText(/No rolling sync is running/),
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

describe("SetDrawing", () => {
  const rolling = (pending: string[], waitingFor = "") =>
    new ApplicationSet({
      name: "fleet",
      namespace: "platform",
      applications: 12,
      phase: "Ready",
      rollingSync: new RollingSyncProgress({ step: 2, pending, waitingFor }),
    })

  it("counts what is updated and names what waits, up to a few", () => {
    render(
      <SetDrawing applicationSet={rolling(["a", "b", "c", "d", "e", "f"])} />
    )
    expect(screen.getByText("6 applications")).toBeInTheDocument()
    expect(screen.getByText(/, open/)).toBeInTheDocument()
    expect(screen.getAllByText("Waits for its update")).toHaveLength(3)
    expect(screen.getByText("3 more")).toBeInTheDocument()
  })

  it("shuts the gate while an application holds the step", () => {
    render(<SetDrawing applicationSet={rolling(["a"], "a")} />)
    expect(screen.getByText(/, held/)).toBeInTheDocument()
    expect(screen.getByText("Not healthy yet")).toBeInTheDocument()
  })
})

describe("the sentences at the top", () => {
  const set = (overrides: ConstructorParameters<typeof ApplicationSet>[0]) =>
    new ApplicationSet({ name: "s", namespace: "n", applications: 5, phase: "Ready", ...overrides })
  const moving = new RollingSyncProgress({ step: 2, pending: ["a"] })
  const held = new RollingSyncProgress({ step: 2, pending: ["a"], waitingFor: "api" })

  it("counts the sets by what they are doing", () => {
    expect(
      setsSentence([
        set({}),
        set({ rollingSync: moving }),
        set({ applications: 0 }),
      ])
    ).toBe("3 sets make 10 applications. 1 is moving and 1 has made nothing yet.")
    expect(setsSentence([set({})])).toBe(
      "1 set makes 5 applications. None of them is moving."
    )
  })

  it("says what one set waits for", () => {
    expect(setSentence(set({ rollingSync: held }))).toBe(
      "A set of 5 applications. Step 2 is held until api is healthy."
    )
    expect(setSentence(set({ rollingSync: moving }))).toBe(
      "A set of 5 applications. Step 2 is moving, and 1 still waits for the update."
    )
    expect(setSentence(set({ phase: "NotReady" }))).toBe(
      "A set of 5 applications. It is not ready."
    )
  })
})
