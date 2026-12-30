import { cleanup, render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import NotFound from "./not-found"

afterEach(() => {
  cleanup()
  window.history.replaceState(null, "", "/")
})

describe("the page for an address nothing answers to", () => {
  // One file answers every unknown address. A part that depended on the address would be redrawn as the page loads.
  it("looks the same at any address", () => {
    const drawnAt = (address: string) => {
      window.history.replaceState(null, "", address)
      const { container, unmount } = render(<NotFound />)
      const html = container.innerHTML
      unmount()
      return html
    }

    const inTheConsole = drawnAt("/dashboard/no-such-page/")
    expect(drawnAt("/no-such-page/")).toBe(inTheConsole)
    expect(drawnAt("/_not-found")).toBe(inTheConsole)
  })

  it("says so, under the brand bar, and leads back to the overview", () => {
    render(<NotFound />)
    expect(screen.getByRole("heading", { level: 1, name: "There is no page here" })).toBeTruthy()
    expect(screen.getByRole("link", { name: "Paprika" }).getAttribute("href")).toBe("/")
    expect(screen.getByRole("link", { name: "Go to the overview" }).getAttribute("href")).toMatch(/^\/dashboard\/?$/)
  })
})
