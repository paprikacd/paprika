import { act, render } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { setThemePreference, ThemeSync, toggleTheme } from "./theme"
import { themeScript } from "./theme-script"

const KEY = "paprika-insights-theme"
const root = document.documentElement
let systemDark = false
let systemChanged: () => void = () => {}

beforeEach(() => {
  systemDark = false
  localStorage.clear()
  delete root.dataset.theme
  vi.stubGlobal("matchMedia", () => ({
    get matches() { return systemDark },
    addEventListener: (_: string, listener: () => void) => { systemChanged = listener },
    removeEventListener: () => {},
  }))
})
afterEach(() => {
  vi.unstubAllGlobals()
  delete root.dataset.theme
})

/** What the script in <head> does before anything else has loaded. */
const firstPaint = () => new Function(themeScript)()

describe("theme", () => {
  it.each([
    [null, false, "light"],
    [null, true, "dark"],
    ["system", true, "dark"],
    ["light", true, "light"],
    ["dark", false, "dark"],
    ["purple", false, "light"],
  ])("paints a stored %s with a dark system %s as %s, before and after loading", (stored, dark, expected) => {
    if (stored) localStorage.setItem(KEY, stored)
    systemDark = dark
    firstPaint()
    expect(root.dataset.theme).toBe(expected)
    delete root.dataset.theme
    render(<ThemeSync />)
    expect(root.dataset.theme).toBe(expected)
  })

  it("follows the system until someone chooses, then keeps the choice", () => {
    render(<ThemeSync />)
    expect(root.dataset.theme).toBe("light")
    act(() => { systemDark = true; systemChanged() })
    expect(root.dataset.theme).toBe("dark")
    act(() => toggleTheme())
    expect(root.dataset.theme).toBe("light")
    expect(localStorage.getItem(KEY)).toBe("light")
  })

  it("follows a choice made in Insights", () => {
    render(<ThemeSync />)
    act(() => {
      localStorage.setItem(KEY, "dark")
      window.dispatchEvent(new Event("paprika-insights-theme-change"))
    })
    expect(root.dataset.theme).toBe("dark")
  })

  it("still switches when the browser blocks storage", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("blocked") })
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("blocked") })
    render(<ThemeSync />)
    act(() => setThemePreference("dark"))
    expect(root.dataset.theme).toBe("dark")
    vi.restoreAllMocks()
  })
})
