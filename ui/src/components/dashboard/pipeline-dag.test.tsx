import { describe, expect, it, vi } from "vitest"
import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"

const layoutSpy = vi.fn()

vi.mock("@dagrejs/dagre", async () => {
  const actual = await vi.importActual<typeof import("@dagrejs/dagre")>("@dagrejs/dagre")
  return {
    ...actual,
    layout: (g: Parameters<typeof actual.layout>[0]) => {
      layoutSpy()
      return actual.layout(g)
    },
  }
})

import { MAX_DAG_NODES, PipelineDAG } from "@/components/dashboard/pipeline-dag"
import { Step, StepStatus } from "@/gen/paprika/v1/api_pb"

const NOW = 1_700_000_000_000

const steps = [
  new Step({ name: "checkout", image: "ghcr.io/acme/git:1", depends: [] }),
  new Step({ name: "build", image: "ghcr.io/acme/kaniko:1", depends: ["checkout"] }),
  new Step({ name: "unit-test", image: "ghcr.io/acme/test-runner:3.2", depends: ["build"] }),
]

const statuses = [
  new StepStatus({
    name: "checkout",
    phase: "Succeeded",
    startedAt: BigInt(NOW / 1000 - 100),
    completedAt: BigInt(NOW / 1000 - 96),
  }),
  new StepStatus({ name: "build", phase: "Succeeded" }),
  new StepStatus({
    name: "unit-test",
    phase: "Running",
    startedAt: BigInt(NOW / 1000 - 66),
  }),
]

function renderDag(props: Partial<Parameters<typeof PipelineDAG>[0]> = {}) {
  return render(
    <PipelineDAG
      steps={steps}
      stepStatuses={statuses}
      selectedStep={null}
      onStepSelect={vi.fn()}
      nowMs={NOW}
      {...props}
    />
  )
}

describe("PipelineDAG", () => {
  it("names the graph so it can be found by assistive technology", () => {
    renderDag()
    expect(screen.getByRole("group", { name: "Steps" })).toBeInTheDocument()
  })

  it("draws one operable button per step, carrying its phase in words", () => {
    renderDag()
    const nodes = screen.getAllByRole("button")
    expect(nodes).toHaveLength(3)
    expect(
      screen.getByRole("button", { name: /checkout/ })
    ).toHaveAccessibleName(expect.stringContaining("Succeeded"))
    expect(
      screen.getByRole("button", { name: /unit-test/ })
    ).toHaveAccessibleName(expect.stringContaining("Running"))
  })

  it("shows the elapsed time of a running step", () => {
    renderDag()
    expect(screen.getByText("1m 06s")).toBeInTheDocument()
  })

  it("selects a step from the keyboard", async () => {
    const onStepSelect = vi.fn()
    renderDag({ onStepSelect })
    await userEvent.tab()
    await userEvent.keyboard("{Enter}")
    expect(onStepSelect).toHaveBeenCalledWith("checkout")
  })

  it("marks the selected step as pressed rather than by colour alone", () => {
    renderDag({ selectedStep: "build" })
    expect(screen.getByRole("button", { name: /build/ })).toHaveAttribute(
      "aria-pressed",
      "true"
    )
  })

  it("stays bounded and says so when a pipeline has more steps than it draws", () => {
    const many = Array.from(
      { length: MAX_DAG_NODES + 12 },
      (_, index) => new Step({ name: `step-${index}`, image: "", depends: [] })
    )
    renderDag({ steps: many, stepStatuses: [] })
    expect(screen.getAllByRole("button")).toHaveLength(MAX_DAG_NODES)
    expect(screen.getByText("12 more steps are not drawn.")).toBeInTheDocument()
  })

  it("draws solid line as far as the run got, and hollow line after it", () => {
    const { container } = renderDag({
      steps: [...steps, new Step({ name: "deploy", depends: ["unit-test"] })],
    })
    expect(container.querySelectorAll('[data-flow-link="done"]')).toHaveLength(3)
    expect(container.querySelectorAll('[data-flow-link="ahead"]')).toHaveLength(1)
    expect(container.querySelector('[data-station="live"]')?.closest("button")).toHaveAccessibleName(
      expect.stringContaining("unit-test"),
    )
  })

  it("does not rerun dagre layout on elapsed-time refresh ticks (#266)", () => {
    layoutSpy.mockClear()
    const { rerender } = renderDag({ nowMs: NOW, selectedStep: "checkout" })
    expect(layoutSpy).toHaveBeenCalledTimes(1)

    rerender(
      <PipelineDAG
        steps={steps}
        stepStatuses={statuses}
        selectedStep="build"
        onStepSelect={vi.fn()}
        nowMs={NOW + 15_000}
      />
    )
    expect(layoutSpy).toHaveBeenCalledTimes(1)
  })
})
