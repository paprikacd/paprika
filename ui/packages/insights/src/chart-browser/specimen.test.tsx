import { cleanup, render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { MountWhenNear } from "./specimen"

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe("MountWhenNear", () => {
  it("mounts active specimens immediately even when IntersectionObserver never reports an intersection", () => {
    const observe = vi.fn()
    const disconnect = vi.fn()
    class InertIntersectionObserver {
      observe = observe
      disconnect = disconnect
      unobserve = vi.fn()
      takeRecords = vi.fn(() => [])
    }
    vi.stubGlobal("IntersectionObserver", InertIntersectionObserver)

    render(
      <MountWhenNear active={true}>
        <div data-testid="chart-preview">Rendered chart</div>
      </MountWhenNear>,
    )

    expect(screen.getByTestId("chart-preview")).toBeInTheDocument()
    expect(observe).not.toHaveBeenCalled()
  })

  it("defers inactive tab specimens until activated and keeps them mounted afterwards", () => {
    class InertIntersectionObserver {
      observe = vi.fn()
      disconnect = vi.fn()
      unobserve = vi.fn()
      takeRecords = vi.fn(() => [])
    }
    vi.stubGlobal("IntersectionObserver", InertIntersectionObserver)

    const { rerender } = render(
      <MountWhenNear active={false}>
        <div data-testid="chart-preview">Deferred chart</div>
      </MountWhenNear>,
    )
    expect(screen.queryByTestId("chart-preview")).toBeNull()

    rerender(
      <MountWhenNear active={true}>
        <div data-testid="chart-preview">Deferred chart</div>
      </MountWhenNear>,
    )
    expect(screen.getByTestId("chart-preview")).toBeInTheDocument()

    // Once activated, revisiting stays mounted rather than tearing down the chart.
    rerender(
      <MountWhenNear active={false}>
        <div data-testid="chart-preview">Deferred chart</div>
      </MountWhenNear>,
    )
    expect(screen.getByTestId("chart-preview")).toBeInTheDocument()
  })
})
