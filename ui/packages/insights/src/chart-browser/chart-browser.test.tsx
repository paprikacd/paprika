import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { parse } from "yaml"
import { registerDefaultWidgetPlugins } from "../plugins/threshold-gauge"
import { rowsToPixels } from "../grid-geometry"
import type { RepositoryWorkspace } from "../shell/lazy-panels"
import { ChartBrowser } from "./chart-browser"
import { chartSourceKey, type ChartSources, type ChartSourcesState } from "./chart-sources"
import generated from "./chart-sources.generated.json"
import { CHART_GROUPS, CHART_TYPE_NOTES } from "./chart-types"

// A test can replace what the TypeScript form loads: an empty set, or a failed load. Otherwise the real file loads.
const sourcesOverride = vi.hoisted(() => ({ value: undefined as ChartSourcesState | undefined }))
vi.mock("./chart-sources", async importOriginal => {
  const actual = await importOriginal<typeof import("./chart-sources")>()
  return {
    ...actual,
    useChartSources: (wanted: boolean) => {
      const real = actual.useChartSources(wanted)
      return sourcesOverride.value ?? real
    },
  }
})

// The preview is the dashboard canvas, which needs a real browser to lay out. Its place is taken by the widget it names.
vi.mock("./specimen", async importOriginal => ({
  ...(await importOriginal<typeof import("./specimen")>()),
  SpecimenTile: ({ found }: { found: { widget: { id: string; title: string } } }) => <p data-testid="specimen">{found.widget.title}</p>,
  // The test environment's observer never reports an intersection, so a preview here is always near.
  MountWhenNear: ({ children, className }: { children: React.ReactNode; className?: string }) => <div className={className}>{children}</div>,
}))

registerDefaultWidgetPlugins()

const loadWorkspace = () => import("../repository-workspace") as Promise<RepositoryWorkspace>
const exampleHref = (id: string) => `/dashboard/insights/?example=1&dashboard=${id}`
function open(search = "?view=charts&example=1") {
  window.history.replaceState(null, "", `/dashboard/insights/${search}`)
  return render(<ChartBrowser dashboardsHref="/dashboard/insights/?example=1" exampleHref={exampleHref} loadWorkspace={loadWorkspace} />)
}
const total = Object.keys(CHART_TYPE_NOTES).length
const tabs = () => within(screen.getByRole("tablist", { name: "Chart types" })).getAllByRole("tab")
/** The tabs of the chosen chart type: its examples, when to use it and its settings. */
const views = (chart: string) => within(screen.getByRole("tablist", { name: `${chart}: examples and settings` })).getAllByRole("tab")
const listed = () => screen.queryByRole("tablist", { name: "Chart types" }) ? tabs().map(tab => tab.getAttribute("data-chart-type")) : []
const chosen = () => tabs().filter(tab => tab.getAttribute("aria-selected") === "true").map(tab => tab.getAttribute("data-chart-type"))
function pick(name: string, option: string) {
  fireEvent.click(screen.getByRole("combobox", { name }))
  fireEvent.click(screen.getByRole("option", { name: option }))
}

beforeEach(() => { window.scrollTo = vi.fn() as unknown as typeof window.scrollTo })
afterEach(() => { cleanup(); window.history.replaceState(null, "", "/") })

describe("chart browser", () => {
  it("offers every chart type in one selector, each with an icon, and shows the first", async () => {
    open()
    expect(screen.getByRole("heading", { level: 1, name: "Chart types" })).toBeInTheDocument()
    expect(tabs()).toHaveLength(total)
    // Each tab names its chart type and its group, and carries a picture that is not read out.
    for (const tab of tabs()) expect(tab.querySelector('svg[aria-hidden="true"]'), tab.textContent ?? "").not.toBeNull()
    expect(new Set(tabs().map(tab => tab.querySelector("svg")!.getAttribute("class"))).size).toBe(total)
    expect(tabs()[0]).toHaveAccessibleName(`Time series ${CHART_GROUPS[0].label}`)
    // Without a chart type in the address the first is chosen, and the address is left as it was.
    expect(chosen()).toEqual(["timeseries"])
    expect(new URLSearchParams(window.location.search).get("chart")).toBeNull()
    const panel = screen.getByRole("tabpanel", { name: "Time series" })
    expect(within(panel).getByRole("heading", { level: 2, name: "Time series" })).toBeInTheDocument()
    expect(await within(panel).findAllByTestId("specimen")).toHaveLength(CHART_TYPE_NOTES.timeseries.specimens.length)
    // The chosen chart type is shown in tabs: one for each example, named after its widget, then the rest.
    expect(views("Time series").map(tab => tab.textContent)).toEqual([
      "Latency percentiles",
      "Availability burn rate",
      "Core Web Vitals Trend (LCP, FCP, TTFB)",
      "API Golden Signals Latency (p50 / p95 / p99)",
    ])
    // When to use it is at the foot of the pane, in view under every tab.
    expect(within(panel).getByText(CHART_TYPE_NOTES.timeseries.goodFor)).toBeVisible()
    expect(within(panel).getByText(CHART_TYPE_NOTES.timeseries.needs)).toBeVisible()
    expect(views("Time series")[0]).toHaveAttribute("aria-selected", "true")
    expect(screen.getByRole("tabpanel", { name: "Latency percentiles" })).toBeVisible()
    expect(screen.getByRole("link", { name: "Dashboards" })).toHaveAttribute("href", "/dashboard/insights/?example=1")
  })

  it("draws each example at the footprint its widget has on its dashboard", async () => {
    const { container } = open("?view=charts&chart=stat")
    await screen.findAllByTestId("specimen")
    const figures = [...container.querySelectorAll<HTMLElement>("figure")]
    expect(figures).toHaveLength(CHART_TYPE_NOTES.stat.specimens.length)
    // A stat is three of twelve columns and two rows on its dashboard.
    expect(figures[0].style.getPropertyValue("--tile-share")).toBe("0.25")
    expect(figures[0].style.getPropertyValue("--tile-height")).toBe(`${rowsToPixels(2)}px`)
    // On a wide dashboard that is 311 px (paprika-charts' 10px grid gaps), which the example keeps when its share of the
    // chart area would be less.
    expect(figures[0].style.getPropertyValue("--tile-width")).toBe("311px")
  })

  it("narrows the selector by group, data kind and search, and says when nothing matches", () => {
    open()
    pick("Chart group", "Maps and flows")
    const placeCharts = Object.entries(CHART_TYPE_NOTES).filter(([, note]) => note.group === "place").map(([id]) => id)
    expect(listed().sort()).toEqual(placeCharts.sort())
    expect(screen.getByText(`${placeCharts.length} of ${total} chart types`)).toBeInTheDocument()
    // The chosen chart type stays on the page while the selector shows others.
    expect(screen.getByRole("tabpanel", { name: "Time series" })).toBeInTheDocument()
    pick("Chart group", "All groups")
    pick("Data kind", "Traces")
    expect(listed()).toEqual(["traces"])
    pick("Data kind", "All data")
    fireEvent.change(screen.getByRole("searchbox", { name: "Search chart types" }), { target: { value: "histogram" } })
    expect(listed()).toEqual(["distribution-heatmap", "histogram"])
    fireEvent.change(screen.getByRole("searchbox", { name: "Search chart types" }), { target: { value: "no such chart" } })
    expect(listed()).toEqual([])
    expect(screen.getByText(/^No chart matches/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Clear filters" }))
    expect(tabs()).toHaveLength(total)
    expect(screen.queryByRole("button", { name: "Clear filters" })).toBeNull()
  })

  it("moves along the selector with the arrow keys, and chooses on a click", () => {
    open()
    const [first, second] = tabs()
    // One tab stop: the chosen chart type.
    expect(tabs().filter(tab => tab.tabIndex === 0)).toEqual([first])
    first.focus()
    fireEvent.keyDown(first, { key: "ArrowRight" })
    expect(second).toHaveFocus()
    expect(chosen()).toEqual(["timeseries"])
    fireEvent.keyDown(second, { key: "End" })
    expect(tabs().at(-1)).toHaveFocus()
    fireEvent.keyDown(tabs().at(-1)!, { key: "ArrowRight" })
    expect(first).toHaveFocus()
    fireEvent.keyDown(first, { key: "ArrowLeft" })
    expect(tabs().at(-1)).toHaveFocus()
    fireEvent.keyDown(tabs().at(-1)!, { key: "Home" })
    // Beside the chart the list runs downwards, so Down and Up move along it too.
    first.focus()
    fireEvent.keyDown(first, { key: "ArrowDown" })
    expect(second).toHaveFocus()
    fireEvent.keyDown(second, { key: "ArrowUp" })
    expect(first).toHaveFocus()
    fireEvent.click(second)
    expect(chosen()).toEqual([second.getAttribute("data-chart-type")])
    expect(tabs().filter(tab => tab.tabIndex === 0)).toEqual([second])
  })

  it("opens a chart type at its own address, with its guidance, examples and settings", async () => {
    const { container } = open()
    fireEvent.click(screen.getByRole("tab", { name: /^Distribution heatmap/ }))
    expect(new URLSearchParams(window.location.search).get("chart")).toBe("distribution-heatmap")
    expect(chosen()).toEqual(["distribution-heatmap"])
    const panel = screen.getByRole("tabpanel", { name: "Distribution heatmap" })
    // The first example shows first, with its source.
    expect(await screen.findByRole("link", { name: "Service health · Sample" })).toHaveAttribute("href", exampleHref("example-paprika-storefront-service"))
    expect(views("Distribution heatmap").map(tab => tab.textContent)).toEqual([
      "Latency distribution",
      "Time to first token",
      "Query Execution Latency Distribution",
      "Page Load LCP Distribution",
      "Settings",
    ])
    expect(within(panel).getByText(CHART_TYPE_NOTES["distribution-heatmap"].goodFor)).toBeVisible()
    expect(within(panel).getByText(CHART_TYPE_NOTES["distribution-heatmap"].needs)).toBeVisible()
    // The plugin's own settings are a tab of their own, with the help the editor shows. The example is hidden behind it.
    expect(screen.queryByRole("table")).toBeNull()
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }))
    expect(screen.queryByRole("link", { name: "Service health · Sample" })).toBeNull()
    const settings = screen.getByRole("table", { name: "Distribution heatmap settings" })
    expect(within(settings).getByRole("rowheader", { name: /Bucket boundary label/ })).toBeInTheDocument()
    expect(within(settings).getByText("Linear, Logarithmic")).toBeInTheDocument()
    // The widget's JSON is on the page to copy.
    expect(container.querySelector("pre")?.textContent).toContain('"pluginId": "distribution-heatmap"')
    // Back in the browser's history returns to the chart type shown before.
    window.history.replaceState(null, "", "/dashboard/insights/?view=charts&example=1")
    fireEvent.popState(window)
    expect(await screen.findByRole("tabpanel", { name: "Time series" })).toBeInTheDocument()
    expect(chosen()).toEqual(["timeseries"])
  })

  it("opens straight on a chart type from its link, and shows one example at a time", async () => {
    open("?view=charts&chart=stacked-timeseries")
    expect(chosen()).toEqual(["stacked-timeseries"])
    expect(screen.getByRole("tabpanel", { name: "Stacked time series" })).toBeInTheDocument()
    await screen.findAllByTestId("specimen")
    const [first, second] = views("Stacked time series")
    expect(screen.getByRole("tabpanel", { name: first.textContent! })).toBeVisible()
    fireEvent.click(second)
    expect(second).toHaveAttribute("aria-selected", "true")
    expect(screen.getByRole("tabpanel", { name: second.textContent! })).toBeVisible()
    expect(screen.queryByRole("tabpanel", { name: first.textContent! })).toBeNull()
    // A built-in chart type with no settings of its own has no Settings tab.
    fireEvent.click(screen.getByRole("tab", { name: /^Time series/ }))
    expect(views("Time series").map(tab => tab.textContent)).not.toContain("Settings")
    // Choosing another chart type starts on its first example again.
    expect(views("Time series")[0]).toHaveAttribute("aria-selected", "true")
  })

  it("stands beside the chart as a list on a wide screen, and lies above it as a row on a narrow one", () => {
    const listeners = new Set<() => void>()
    let wide = true
    window.matchMedia = vi.fn((query: string) => ({
      matches: query.includes("min-width") ? wide : false, media: query,
      addEventListener: (_: string, listener: () => void) => listeners.add(listener), removeEventListener: (_: string, listener: () => void) => listeners.delete(listener),
    })) as unknown as typeof window.matchMedia
    try {
      open()
      const list = screen.getByRole("tablist", { name: "Chart types" })
      expect(list).toHaveAttribute("aria-orientation", "vertical")
      // A hidden button has no accessible name, so these are found by their label.
      const steps = () => document.querySelectorAll('button[aria-label^="Scroll the chart types"]')
      // A list that scrolls up and down has no buttons to page it sideways.
      expect(steps()).toHaveLength(0)
      wide = false
      act(() => listeners.forEach(listener => listener()))
      expect(list).toHaveAttribute("aria-orientation", "horizontal")
      // The row has a button at each end to page it. They stay hidden until there is more to see that way.
      expect(steps()).toHaveLength(2)
    } finally {
      // @ts-expect-error jsdom has no matchMedia; restore that.
      delete window.matchMedia
    }
  })

  it("shows the widget as YAML on request, copies that, and keeps the choice across examples", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true })
    const { container } = open("?view=charts&chart=timeseries")
    await screen.findAllByTestId("specimen")
    const source = () => container.querySelector("figcaption")!
    // JSON is the first form.
    const json = within(source()).getByRole("radio", { name: "JSON" })
    expect(json).toHaveAttribute("aria-checked", "true")
    const jsonValue = JSON.parse(container.querySelector("pre")!.textContent!)
    fireEvent.click(within(source()).getByRole("radio", { name: "YAML" }))
    expect(within(source()).getByRole("radio", { name: "YAML" })).toHaveAttribute("aria-checked", "true")
    expect(within(source()).getByText("Widget YAML")).toBeInTheDocument()
    expect(container.querySelector("pre")).toHaveAttribute("aria-label", expect.stringMatching(/widget YAML$/))
    const yamlText = container.querySelector("pre")!.textContent!
    expect(parse(yamlText)).toEqual(jsonValue)
    fireEvent.click(within(source()).getByRole("button", { name: "Copy" }))
    await vi.waitFor(() => expect(writeText).toHaveBeenCalledWith(yamlText))
    // Another example of the same chart type keeps YAML.
    // Only the visible example is found by role, so the switch and source are read from the chosen tab's panel.
    const second = views("Time series")[1]
    fireEvent.click(second)
    const panel = screen.getByRole("tabpanel", { name: second.textContent! })
    await within(panel).findByTestId("specimen")
    expect(within(panel).getByRole("radio", { name: "YAML" })).toHaveAttribute("aria-checked", "true")
    expect(within(panel).getByText("Widget YAML")).toBeInTheDocument()
    expect(parse(panel.querySelector("pre")!.textContent!)).not.toEqual(jsonValue)
  })

  it("shows the widget as a TypeScript program once it has loaded, copies it, and keeps the choice across examples", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true })
    const { container } = open("?view=charts&chart=timeseries")
    await screen.findAllByTestId("specimen")
    const source = () => container.querySelector("figcaption")!
    fireEvent.click(within(source()).getByRole("radio", { name: "TypeScript" }))
    expect(within(source()).getByRole("radio", { name: "TypeScript" })).toHaveAttribute("aria-checked", "true")
    expect(within(source()).getByText("Widget TypeScript")).toBeInTheDocument()
    // The file loads once, so the program waits behind a line of its own.
    expect(container.querySelector("pre")!.textContent).toBe("Loading…")
    await vi.waitFor(() => expect(container.querySelector("pre")!.textContent).toContain('from "@paprika/insights"'))
    const program = container.querySelector("pre")!.textContent!
    expect(program).toContain('"service-latency-quantiles"')
    expect(container.querySelector("pre")).toHaveAttribute("aria-label", expect.stringMatching(/widget TypeScript$/))
    expect(within(source()).queryByText(/not available/)).toBeNull()
    fireEvent.click(within(source()).getByRole("button", { name: "Copy" }))
    await vi.waitFor(() => expect(writeText).toHaveBeenCalledWith(program))
    // Another example of the same chart type keeps TypeScript, and shows its own program.
    const second = views("Time series")[1]
    fireEvent.click(second)
    const panel = screen.getByRole("tabpanel", { name: second.textContent! })
    await within(panel).findByTestId("specimen")
    expect(within(panel).getByRole("radio", { name: "TypeScript" })).toHaveAttribute("aria-checked", "true")
    await vi.waitFor(() => expect(panel.querySelector("pre")!.textContent).toContain('"reliability-burn"'))
  })

  it("shows the widget as a Terraform block once it has loaded, and offers it as the fourth form", async () => {
    const { container } = open("?view=charts&chart=timeseries")
    await screen.findAllByTestId("specimen")
    const source = () => container.querySelector("figcaption")!
    const forms = within(source()).getAllByRole("radio").map(radio => radio.textContent)
    expect(forms).toEqual(["JSON", "YAML", "TS", "TF"])
    fireEvent.click(within(source()).getByRole("radio", { name: "Terraform" }))
    expect(within(source()).getByRole("radio", { name: "Terraform" })).toHaveAttribute("aria-checked", "true")
    expect(within(source()).getByText("Widget Terraform")).toBeInTheDocument()
    await vi.waitFor(() => expect(container.querySelector("pre")!.textContent).toMatch(/^widget \{/))
    expect(container.querySelector("pre")).toHaveAttribute("aria-label", expect.stringMatching(/widget Terraform$/))
    expect(within(source()).getByRole("button", { name: "Copy" })).toBeEnabled()
    expect(within(source()).queryByText(/not available/)).toBeNull()
  })

  it("says why the Terraform form is unavailable when a widget has no Terraform block", async () => {
    sourcesOverride.value = { status: "ready", sources: {} as ChartSources }
    try {
      const { container } = open("?view=charts&chart=timeseries")
      await screen.findAllByTestId("specimen")
      fireEvent.click(within(container.querySelector("figcaption")!).getByRole("radio", { name: "Terraform" }))
      expect(within(container.querySelector("figcaption")!).getByText(/^Terraform is not available: /)).toBeInTheDocument()
      expect(JSON.parse(container.querySelector("pre")!.textContent!).id).toBe("service-latency-quantiles")
    } finally {
      sourcesOverride.value = undefined
    }
  })

  it("shows the JSON, and says so, when a widget has no TypeScript program", async () => {
    sourcesOverride.value = { status: "ready", sources: {} as ChartSources }
    try {
      const { container } = open("?view=charts&chart=timeseries")
      await screen.findAllByTestId("specimen")
      const source = () => container.querySelector("figcaption")!
      fireEvent.click(within(source()).getByRole("radio", { name: "TypeScript" }))
      expect(within(source()).getByText("TypeScript is not available for this example.")).toBeInTheDocument()
      expect(within(source()).getByText("Widget JSON")).toBeInTheDocument()
      expect(within(source()).getByRole("radio", { name: "TypeScript" })).toHaveAttribute("aria-checked", "true")
      expect(JSON.parse(container.querySelector("pre")!.textContent!).id).toBe("service-latency-quantiles")
    } finally {
      sourcesOverride.value = undefined
    }
  })

  it("shows the JSON, and says so, when the TypeScript programs cannot be loaded", async () => {
    sourcesOverride.value = { status: "failed" }
    try {
      const { container } = open("?view=charts&chart=timeseries")
      await screen.findAllByTestId("specimen")
      fireEvent.click(within(container.querySelector("figcaption")!).getByRole("radio", { name: "TypeScript" }))
      expect(within(container.querySelector("figcaption")!).getByText("TypeScript is not available for this example.")).toBeInTheDocument()
      expect(JSON.parse(container.querySelector("pre")!.textContent!).id).toBe("service-latency-quantiles")
    } finally {
      sourcesOverride.value = undefined
    }
  })

  it("has a TypeScript program in the generated file for every example the browser lists", () => {
    const sources = generated as ChartSources
    for (const note of Object.values(CHART_TYPE_NOTES)) {
      for (const specimen of note.specimens) {
        const key = chartSourceKey(specimen.dashboard, specimen.widget)
        expect(sources[key]?.typescript, key).toContain('from "@paprika/insights"')
        expect(sources[key]?.terraform, key).toMatch(/^widget \{/)
      }
    }
  })

  it("says so when the example library cannot be loaded", async () => {
    window.history.replaceState(null, "", "/dashboard/insights/?view=charts")
    render(<ChartBrowser dashboardsHref="/dashboard/insights/" exampleHref={exampleHref} loadWorkspace={() => Promise.reject(new Error("offline"))} />)
    expect(await screen.findByRole("alert")).toHaveTextContent("could not be loaded")
  })
})
