import { render } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"
import { GeographicPlot } from "./geographic-plot"

// paprika-charts bundles the land outline with the plot, so there is no separate land chunk to fail. The degraded case
// left is outline data that draws nothing: the plot must still show the grid and observations and report ready.
vi.mock("./plugins/world-land", () => ({ worldLandPath: "" }))

describe("GeographicPlot when the land outline is empty", () => {
  it("keeps the grid and observations, and is not busy", () => {
    const { container, getByText } = render(<GeographicPlot showGrid><span>observation</span></GeographicPlot>)
    const plane = container.querySelector("[data-map-plane]")!
    expect(plane).toHaveAttribute("data-land-status", "ready")
    expect(plane).not.toHaveAttribute("aria-busy")
    expect(container.querySelector("[data-geographic-land]")).toHaveAttribute("d", "")
    expect(container.querySelectorAll("line").length).toBeGreaterThan(0)
    expect(getByText("observation")).toBeInTheDocument()
  })
})
