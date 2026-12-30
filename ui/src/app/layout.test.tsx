import { renderToStaticMarkup } from "react-dom/server"
import { expect, it, vi } from "vitest"

vi.mock("next/font/google", () => {
  const font = () => ({ variable: "" })
  return { Barlow: font, Barlow_Condensed: font, JetBrains_Mono: font }
})

import RootLayout from "./layout"

// The dashboard, sign-in and agent consent each bring their own frame. A brand bar here would be a second one above it.
it("adds no brand bar of its own above a page", () => {
  const html = renderToStaticMarkup(<RootLayout><p>A page</p></RootLayout>)
  expect(html).toContain("A page")
  expect(html).not.toContain("<header")
})
