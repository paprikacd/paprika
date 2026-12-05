import { act, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { createRoot } from "react-dom/client"
import { describe, expect, it, vi } from "vitest"
import { GammaConfirmation, useConfirmation } from "./confirmation"

function Example({ completed }: { completed: (accepted: boolean) => void }) {
  const { ask, request, resolve } = useConfirmation()
  return <>
    <button onClick={async () => completed(await ask({ title: "Delete dashboard?", description: "This cannot be undone.", action: "Delete dashboard" }))}>Delete</button>
    <GammaConfirmation request={request} onResolve={resolve} />
  </>
}

describe("Gamma confirmation", () => {
  it("focuses the safe action, cancels without side effects, and restores focus", async () => {
    const completed = vi.fn()
    render(<Example completed={completed} />)
    const opener = screen.getByRole("button", { name: "Delete" })
    opener.focus()
    fireEvent.click(opener)
    expect(screen.getByRole("alertdialog")).toHaveAccessibleName("Delete dashboard?")
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus()
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(completed).toHaveBeenCalledWith(false))
    expect(opener).toHaveFocus()
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
  })
  it("resolves acceptance once and cancels a pending decision when unmounted", async () => {
    const completed = vi.fn()
    const view = render(<Example completed={completed} />)
    fireEvent.click(screen.getByRole("button", { name: "Delete" }))
    fireEvent.click(screen.getByRole("button", { name: "Delete dashboard" }))
    await waitFor(() => expect(completed).toHaveBeenCalledOnce())
    expect(completed).toHaveBeenCalledWith(true)
    fireEvent.click(screen.getByRole("button", { name: "Delete" }))
    view.unmount()
    await waitFor(() => expect(completed).toHaveBeenLastCalledWith(false))
  })

  it("restores focus to its opener inside a shadow root, as in the embed (finding 7)", async () => {
    const host = document.createElement("div")
    document.body.appendChild(host)
    const shadow = host.attachShadow({ mode: "open" })
    const container = document.createElement("div")
    shadow.appendChild(container)
    const completed = vi.fn()
    const root = createRoot(container)
    await act(async () => root.render(<Example completed={completed} />))
    const opener = shadow.querySelector("button")!
    opener.focus()
    expect(shadow.activeElement).toBe(opener)
    await act(async () => { opener.click() })
    const cancel = [...shadow.querySelectorAll("button")].find((button) => button.textContent === "Cancel")!
    expect(shadow.activeElement).toBe(cancel)
    await act(async () => { cancel.click() })
    await waitFor(() => expect(completed).toHaveBeenCalledWith(false))
    expect(shadow.activeElement).toBe(opener)
    await act(async () => root.unmount())
    host.remove()
  })
})
