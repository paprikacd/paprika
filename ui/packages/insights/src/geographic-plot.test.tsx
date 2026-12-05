import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"
import { GeographicPlot } from "./geographic-plot"

describe("GeographicPlot land outline", () => {
  // paprika-charts bundles the land outline with the plot instead of loading it as its own chunk, so the plane is
  // ready on its first render and is never aria-busy.
  it("draws the outline with the plot and reports ready without a busy state", () => {
    const { container } = render(<GeographicPlot><span>observation</span></GeographicPlot>)
    const plane = container.querySelector("[data-map-plane]")!
    expect(plane).toHaveAttribute("data-land-status", "ready")
    expect(plane).not.toHaveAttribute("aria-busy")
    expect(container.querySelectorAll("[data-geographic-land]")).toHaveLength(1)
    expect(screen.getByText("observation")).toBeInTheDocument()
  })
})
