import { act, render } from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"

import { LineProvider, LineRule } from "@/components/line/line-link"

afterEach(() => vi.restoreAllMocks())

it("follows the page's line when what is above it grows without a resize", async () => {
  let ruleTop = 100
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    return new DOMRect(0, this.hasAttribute("data-line-entry") ? ruleTop : 20, 10, 0)
  })
  const page = (say: string | null) => (
    <LineProvider>
      <span data-line-stop />
      <main id="dashboard-main">
        {say ? <p>{say}</p> : null}
        <LineRule />
      </main>
    </LineProvider>
  )
  const { container, rerender } = render(page(null))
  const path = () => container.querySelector("[data-line-link] path")?.getAttribute("d")
  await vi.waitFor(() => expect(path()).toContain("V86"))

  ruleTop = 130
  await act(async () => rerender(page("7 applications.")))
  await vi.waitFor(() => expect(path()).toContain("V116"))
})
