import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { lazy, Suspense, useState } from "react"
import { describe, expect, it, vi } from "vitest"
import { LazyPanelBoundary, retryableImport } from "./lazy-panel"
import { HostBridgeProvider } from "./platform/host-bridge"

// A lazy import whose chunk failed: React.lazy caches the rejection, as it does for a blocked chunk.
const BlockedEditor = lazy(() => Promise.reject(new Error("Failed to load chunk widget-editor")))

function Workspace({ onClose }: { onClose: () => void }) {
  const [title, setTitle] = useState("Dashboard A")
  return (
    <div>
      <h1>Dashboard A</h1>
      <label>Dashboard title <input value={title} onChange={event => setTitle(event.target.value)} /></label>
      <section>
        <LazyPanelBoundary label="Widget editor" unsaved onClose={onClose}>
          <Suspense fallback={<p>Loading editor…</p>}>
            <BlockedEditor />
          </Suspense>
        </LazyPanelBoundary>
      </section>
    </div>
  )
}

describe("LazyPanelBoundary", () => {
  it("replaces only the failed panel and keeps the dashboard and its unsaved edit mounted", async () => {
    render(<Workspace onClose={vi.fn()} />)
    fireEvent.change(screen.getByLabelText("Dashboard title"), { target: { value: "UNSAVED TITLE EDIT" } })
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent("Widget editor did not load")
    expect(alert).toHaveTextContent("Your unsaved changes are kept on this page until you reload, and reloading discards them.")
    expect(within(alert).getByRole("button", { name: "Reload the page" })).toBeEnabled()
    expect(screen.getByRole("heading", { name: "Dashboard A" })).toBeInTheDocument()
    expect(screen.getByLabelText("Dashboard title")).toHaveValue("UNSAVED TITLE EDIT")
  })

  it("focuses the failure heading so keyboard users land on the message", async () => {
    render(<Workspace onClose={vi.fn()} />)
    await screen.findByRole("alert")
    await waitFor(() => expect(document.activeElement).toHaveTextContent("Widget editor did not load"))
  })

  it("offers a way back to the dashboard that calls onClose", async () => {
    const onClose = vi.fn()
    render(<Workspace onClose={onClose} />)
    fireEvent.click(within(await screen.findByRole("alert")).getByRole("button", { name: "Back to dashboard" }))
    expect(onClose).toHaveBeenCalledOnce()
  })

  it("omits the unsaved-changes warning when there is nothing unsaved", async () => {
    render(
      <LazyPanelBoundary label="Dashboard examples">
        <Suspense fallback={null}>
          <BlockedEditor />
        </Suspense>
      </LazyPanelBoundary>,
    )
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent("Dashboard examples did not load")
    expect(alert).not.toHaveTextContent("unsaved")
  })

  it("renders the custom failure for places where a text block cannot go", async () => {
    render(
      <svg>
        <LazyPanelBoundary label="World land" renderFailure={() => null}>
          <Suspense fallback={null}>
            <BlockedEditor />
          </Suspense>
        </LazyPanelBoundary>
      </svg>,
    )
    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument())
    expect(document.querySelector("svg")).toBeInTheDocument()
  })
})

describe("LazyPanelBoundary error classification", () => {
  it("treats a ChunkLoadError as a load failure that needs a reload", async () => {
    const chunk = Object.assign(new Error("Chunk gone"), { name: "ChunkLoadError" })
    const Blocked = lazy(() => Promise.reject(chunk))
    render(
      <LazyPanelBoundary label="Widget editor">
        <Suspense fallback={null}>
          <Blocked />
        </Suspense>
      </LazyPanelBoundary>,
    )
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent("Widget editor did not load")
    expect(within(alert).getByRole("button", { name: "Reload the page" })).toBeEnabled()
  })

  it("contains an ordinary render error without suggesting a reload, logs it, and recovers on Render again", async () => {
    const logged = vi.spyOn(console, "error").mockImplementation(() => undefined)
    let broken = true
    function Flaky() {
      if (broken) throw new Error("boom")
      return <p>Recovered chart</p>
    }
    render(
      <LazyPanelBoundary label="Chart">
        <Flaky />
      </LazyPanelBoundary>,
    )
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent("Chart failed to render")
    expect(alert).toHaveTextContent("The error is logged")
    expect(within(alert).queryByRole("button", { name: "Reload the page" })).not.toBeInTheDocument()
    expect(logged).toHaveBeenCalledWith(expect.objectContaining({ message: "boom" }))
    broken = false
    fireEvent.click(within(alert).getByRole("button", { name: "Render again" }))
    expect(await screen.findByText("Recovered chart")).toBeInTheDocument()
    expect(screen.queryByRole("alert")).not.toBeInTheDocument()
    logged.mockRestore()
  })
})

describe("LazyPanelBoundary in the embed (memory routing, finding 12)", () => {
  it("offers Try again, which remounts the panel, instead of reloading the host page", async () => {
    const logged = vi.spyOn(console, "error").mockImplementation(() => undefined)
    let blocked = true
    function Chunked() {
      if (blocked) throw Object.assign(new Error("Failed to fetch dynamically imported module"), { name: "TypeError" })
      return <p>Trace detail loaded</p>
    }
    render(
      <HostBridgeProvider bridge={{ routing: "memory" }}>
        <LazyPanelBoundary label="Trace detail">
          <Chunked />
        </LazyPanelBoundary>
      </HostBridgeProvider>,
    )
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent("Trace detail did not load")
    expect(within(alert).queryByRole("button", { name: "Reload the page" })).not.toBeInTheDocument()
    expect(alert).not.toHaveTextContent("Reload the page")
    blocked = false
    fireEvent.click(within(alert).getByRole("button", { name: "Try again" }))
    expect(await screen.findByText("Trace detail loaded")).toBeInTheDocument()
    logged.mockRestore()
  })
})

describe("retryableImport", () => {
  it("shares a load in flight and its result, and drops a failed load so the next call tries again", async () => {
    let attempt = 0
    const load = vi.fn(() => ++attempt === 1 ? Promise.reject(new Error("Failed to load chunk trace-dialog")) : Promise.resolve(`module ${attempt}`))
    const shared = retryableImport(load)
    await expect(shared()).rejects.toThrow("Failed to load chunk")
    const [first, second] = [shared(), shared()]
    expect(first).toBe(second)
    await expect(first).resolves.toBe("module 2")
    await expect(shared()).resolves.toBe("module 2")
    expect(load).toHaveBeenCalledTimes(2)
  })
})
