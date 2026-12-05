import { readFileSync, existsSync } from "node:fs"
import { dirname, join, resolve } from "node:path"
import { render, screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { INSIGHTS_THEME_KEY } from "../insights-theme"
import { createMockInsightsEngine } from "../mock"
import { InsightsViewer } from "./viewer"

const SRC = resolve(process.cwd(), "src")

function engine() {
  return createMockInsightsEngine({ initialConfig: { latencyMs: 0, jitterMs: 0 }, storage: null })
}

afterEach(() => {
  window.history.replaceState(null, "", "/")
  localStorage.clear()
  vi.unstubAllGlobals()
})

describe("InsightsViewer", () => {
  it("shows a mock-engine dashboard's widgets read-only, with no Edit button", async () => {
    const { client } = engine()
    const href = location.href
    const length = history.length
    render(<div style={{ width: 1200, height: 900 }}><InsightsViewer client={client} view="dashboard" dashboardId="service-overview" /></div>)
    expect(await screen.findByRole("heading", { name: "Service overview" }, { timeout: 15_000 })).toBeInTheDocument()
    const canvas = await screen.findByTestId("dashboard-canvas", {}, { timeout: 15_000 })
    for (const title of ["Request rate", "Traffic over time", "Service health"])
      expect(await within(canvas).findByText(title, {}, { timeout: 15_000 })).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /^Edit/ })).toBeNull()
    expect(screen.getByRole("button", { name: "Refresh data" })).toBeInTheDocument()
    expect(location.href).toBe(href)
    expect(history.length).toBe(length)
  }, 30_000)

  it("follows its theme prop, not the stored preference or the system setting", async () => {
    localStorage.setItem(INSIGHTS_THEME_KEY, "dark")
    vi.stubGlobal("matchMedia", () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
    const { client } = engine()
    const { container } = render(<InsightsViewer client={client} view="dashboard" dashboardId="service-overview" theme="light" />)
    await screen.findByRole("heading", { name: "Service overview" }, { timeout: 15_000 })
    expect(container.querySelector("[data-insights-viewer]")).toHaveAttribute("data-insights-theme", "light")
  }, 30_000)

  it("shows one widget in the widget view", async () => {
    const { client } = engine()
    render(<div style={{ width: 800, height: 400 }}><InsightsViewer client={client} view="widget" dashboardId="service-overview" widgetId="traffic" /></div>)
    const canvas = await screen.findByTestId("dashboard-canvas", {}, { timeout: 15_000 })
    expect(await within(canvas).findByText("Traffic over time", {}, { timeout: 15_000 })).toBeInTheDocument()
    expect(within(canvas).queryByText("Request rate")).toBeNull()
    expect(within(canvas).queryByText("Service health")).toBeNull()
  }, 30_000)
})

/** Every module viewer.tsx loads, statically or lazily, inside this package. Type-only imports are not loaded. */
function moduleGraph(entry: string): Set<string> {
  const seen = new Set<string>()
  const pending = [entry]
  const specifier = /(?:^|\n)\s*(?:import|export)\s+(?!type\b)(?:[^;'"]*?\sfrom\s*)?["']([^"']+)["']|\bimport\(\s*["']([^"']+)["']\s*\)/g
  while (pending.length) {
    const file = pending.pop()!
    if (seen.has(file)) continue
    seen.add(file)
    const text = readFileSync(file, "utf8")
    for (const match of text.matchAll(specifier)) {
      const target = match[1] ?? match[2]
      if (!target.startsWith(".")) continue
      const base = resolve(dirname(file), target)
      const found = [base, `${base}.ts`, `${base}.tsx`, join(base, "index.ts"), join(base, "index.tsx")]
        .find((candidate) => existsSync(candidate) && /\.(ts|tsx)$/.test(candidate))
      if (found) pending.push(found)
    }
  }
  return seen
}

describe("the viewer's module graph", () => {
  it("does not include the editors, Build with AI or dashboard history", () => {
    const graph = [...moduleGraph(join(SRC, "embed/viewer.tsx"))].map((file) => file.slice(SRC.length + 1))
    expect(graph).toContain("canvas.tsx")
    const excluded = graph.filter((file) => /(^|\/)(document-editor|widget-editor|ai|dashboard-history)(\.|-|\/)/.test(file))
    expect(excluded).toEqual([])
  })
})
