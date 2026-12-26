import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { parse } from "yaml"
import { registerDefaultWidgetPlugins } from "../plugins/threshold-gauge"
import type { RepositoryWorkspace } from "../shell/lazy-panels"
import { HostBridgeProvider } from "../platform/host-bridge"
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
const overview = () => screen.getByRole("navigation", { name: "Chart types" })
const listed = () => [...document.querySelectorAll("nav [data-chart-type]")].map(item => item.getAttribute("data-chart-type"))
const stops = () => within(screen.getByRole("tablist", { name: "Chart types" })).getAllByRole("tab")
const chosen = () => stops().filter(stop => stop.getAttribute("aria-selected") === "true").map(stop => stop.getAttribute("data-chart-type"))
const examples = (chart: string) => within(screen.getByRole("list", { name: `${chart} examples` })).getAllByRole("button")
const idsIn = (group: string) => Object.entries(CHART_TYPE_NOTES).filter(([, note]) => note.group === group).map(([id]) => id)
const address = () => new URLSearchParams(window.location.search)
function pick(name: string, option: string | RegExp) {
  fireEvent.click(screen.getByRole("combobox", { name }))
  fireEvent.click(screen.getByRole("option", { name: option }))
}

beforeEach(() => { window.scrollTo = vi.fn() as unknown as typeof window.scrollTo })
afterEach(() => { cleanup(); window.history.replaceState(null, "", "/") })

describe("chart browser", () => {
  it("brings its own page edges where no console page is around it", () => {
    open()
    expect(document.querySelector("[data-chart-browser]")).toHaveAttribute("data-standalone")
    cleanup()
    render(<HostBridgeProvider bridge={{ hostMenu: true }}><ChartBrowser dashboardsHref="/dashboard/insights/" exampleHref={exampleHref} loadWorkspace={loadWorkspace} /></HostBridgeProvider>)
    expect(document.querySelector("[data-chart-browser]")).not.toHaveAttribute("data-standalone")
  })
  it("opens on every chart type, under the question its family answers, each with a drawing and an address", () => {
    open()
    expect(screen.getByRole("heading", { level: 1, name: "Chart types" })).toBeInTheDocument()
    expect(screen.getByText(`${total} ways to show a signal. Start from what you want to know.`)).toBeInTheDocument()
    expect(within(overview()).getAllByRole("heading", { level: 2 }).map(heading => heading.textContent)).toEqual(CHART_GROUPS.map(group => group.question))
    expect(listed()).toHaveLength(total)
    for (const group of CHART_GROUPS) {
      const family = screen.getByRole("region", { name: group.question })
      expect([...family.querySelectorAll("[data-chart-type]")].map(item => item.getAttribute("data-chart-type")).sort()).toEqual(idsIn(group.id).sort())
    }
    for (const link of within(overview()).getAllByRole("link")) expect(link.querySelector('svg[aria-hidden="true"]'), link.textContent ?? "").not.toBeNull()
    const first = within(overview()).getAllByRole("link")[0]
    expect(first).toHaveAccessibleName("Time series Metrics")
    expect(first).toHaveAttribute("href", "/dashboard/insights/?view=charts&example=1&chart=timeseries")
    expect(address().get("chart")).toBeNull()
    expect(screen.getByRole("link", { name: "Dashboards" })).toHaveAttribute("href", "/dashboard/insights/?example=1")
  })

  it("narrows the chart types by group, data kind and search, and says when nothing matches", () => {
    open()
    pick("Chart group", "Maps and flows")
    expect(listed().sort()).toEqual(idsIn("place").sort())
    expect(screen.getByText(`${idsIn("place").length} of ${total} chart types`)).toBeInTheDocument()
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
    expect(listed()).toHaveLength(total)
    expect(screen.queryByRole("button", { name: "Clear filters" })).toBeNull()
  })

  it("opens a chart type at its own address, with its guidance, examples and settings", async () => {
    const { container } = open()
    fireEvent.click(within(overview()).getByRole("link", { name: /^Distribution heatmap/ }))
    expect(address().get("chart")).toBe("distribution-heatmap")
    // The page is named after the family, and says which of its charts this is.
    const heading = screen.getByRole("heading", { level: 1, name: "Distribution" })
    expect(heading).toHaveFocus()
    expect(screen.getByText("Distribution heatmap.")).toBeInTheDocument()
    expect(document.title).toBe("Distribution heatmap · Chart types")
    expect(stops().map(stop => stop.getAttribute("data-chart-type")).sort()).toEqual(idsIn("distribution").sort())
    expect(chosen()).toEqual(["distribution-heatmap"])
    const panel = screen.getByRole("tabpanel", { name: "Distribution heatmap" })
    expect(await within(panel).findByTestId("specimen")).toHaveTextContent("Latency distribution")
    expect(screen.getByRole("link", { name: "Service health · Sample" })).toHaveAttribute("href", exampleHref("example-paprika-storefront-service"))
    expect(within(panel).getByText(/Metrics, plugin\. Sample data\./)).toBeInTheDocument()
    expect(within(panel).getByText(CHART_TYPE_NOTES["distribution-heatmap"].goodFor)).toBeVisible()
    expect(within(panel).getByText(CHART_TYPE_NOTES["distribution-heatmap"].needs)).toBeVisible()
    expect(examples("Distribution heatmap").map(button => button.querySelector("strong")!.textContent)).toEqual([
      "Latency distribution",
      "Time to first token",
      "Query Execution Latency Distribution",
      "Page Load LCP Distribution",
    ])
    // The plugin's own settings, with the help the editor shows.
    const settings = screen.getByRole("table", { name: "Distribution heatmap settings" })
    expect(within(settings).getByRole("rowheader", { name: /Bucket boundary label/ })).toBeInTheDocument()
    expect(within(settings).getByText("Linear, Logarithmic")).toBeInTheDocument()
    // The widget's JSON is on the page to copy.
    expect(container.querySelector("pre")?.textContent).toContain('"pluginId": "distribution-heatmap"')
    // Back in the browser's history returns to every chart type.
    window.history.replaceState(null, "", "/dashboard/insights/?view=charts&example=1")
    fireEvent.popState(window)
    expect(await screen.findByRole("heading", { level: 1, name: "Chart types" })).toBeInTheDocument()
    expect(listed()).toHaveLength(total)
  })

  it("draws one example at a time, and keeps the look given to each", async () => {
    const { container } = open("?view=charts&chart=stacked-timeseries")
    expect(await screen.findByTestId("specimen")).toHaveTextContent("Requests by status class")
    const [first, second] = examples("Stacked time series")
    expect(first).toHaveAttribute("aria-pressed", "true")
    const style = screen.getByRole("region", { name: "Style" })
    expect(within(style).queryByRole("button", { name: "Reset" })).toBeNull()
    fireEvent.click(within(style).getByRole("button", { name: "Dotted" }))
    expect(JSON.parse(container.querySelector("pre")!.textContent!).options.gridStyle).toBe("dotted")
    fireEvent.click(second)
    expect(second).toHaveAttribute("aria-pressed", "true")
    expect(screen.getAllByTestId("specimen")).toHaveLength(1)
    expect(within(style).queryByRole("button", { name: "Reset" })).toBeNull()
    fireEvent.click(first)
    fireEvent.click(within(style).getByRole("button", { name: "Reset" }))
    expect(JSON.parse(container.querySelector("pre")!.textContent!).options.gridStyle).toBeUndefined()
    // A built-in chart type with no settings of its own has no settings table.
    fireEvent.click(screen.getByRole("tab", { name: "Time series" }))
    expect(address().get("chart")).toBe("timeseries")
    expect(screen.queryByRole("table")).toBeNull()
  })

  it("names the default colours as such, and goes back to them", async () => {
    const { container } = open("?view=charts&chart=timeseries")
    await screen.findByTestId("specimen")
    const palette = () => JSON.parse(container.querySelector("pre")!.textContent!).options.palette
    expect(screen.getByRole("combobox", { name: "Chart palette" })).toHaveTextContent("Default")
    pick("Chart palette", "Ocean")
    expect(palette()).toBe("ocean")
    pick("Chart palette", "Default")
    expect(palette()).toBeUndefined()
  })

  it("moves along the family's stops with the arrow keys, and chooses on a click", () => {
    open("?view=charts&chart=timeseries")
    const [first, second] = stops()
    // One tab stop: the chosen chart type.
    expect(stops().filter(stop => stop.tabIndex === 0)).toEqual([first])
    first.focus()
    fireEvent.keyDown(first, { key: "ArrowRight" })
    expect(second).toHaveFocus()
    expect(chosen()).toEqual(["timeseries"])
    fireEvent.keyDown(second, { key: "End" })
    expect(stops().at(-1)).toHaveFocus()
    fireEvent.keyDown(stops().at(-1)!, { key: "ArrowRight" })
    expect(first).toHaveFocus()
    fireEvent.keyDown(first, { key: "ArrowLeft" })
    expect(stops().at(-1)).toHaveFocus()
    fireEvent.keyDown(stops().at(-1)!, { key: "Home" })
    expect(first).toHaveFocus()
    fireEvent.click(second)
    expect(chosen()).toEqual([second.getAttribute("data-chart-type")])
    expect(stops().filter(stop => stop.tabIndex === 0)).toEqual([second])
  })

  it("goes from one chart type to any other, in another family too", () => {
    open("?view=charts&chart=timeseries")
    pick("Another chart", /^Distribution histogram/)
    expect(address().get("chart")).toBe("histogram")
    expect(screen.getByRole("heading", { level: 1, name: "Distribution" })).toBeInTheDocument()
    fireEvent.click(screen.getByRole("link", { name: "All chart types" }))
    expect(address().get("chart")).toBeNull()
    expect(listed()).toHaveLength(total)
  })

  it("shows every chart type for an address that names one it does not have", () => {
    open("?view=charts&chart=no-such-chart")
    expect(listed()).toHaveLength(total)
  })

  it("says how charts are drawn, from the registry's own types and plugins", async () => {
    open()
    fireEvent.click(screen.getByRole("link", { name: "How charts are drawn" }))
    expect(address().get("guide")).toBe("1")
    expect(screen.getByRole("heading", { level: 1, name: "How charts are drawn" })).toBeInTheDocument()
    expect(await screen.findByTestId("specimen")).toHaveTextContent("Latency percentiles")
    fireEvent.click(screen.getByRole("button", { name: "Threshold" }))
    expect(screen.getByRole("heading", { level: 2, name: "Threshold" })).toBeInTheDocument()
    expect(screen.getByText("options.thresholds")).toBeInTheDocument()
    // The part it names is on the chart: the burn rate has thresholds.
    expect(screen.getByTestId("specimen")).toHaveTextContent("Availability burn rate")
    const links = screen.getAllByRole("link").map(link => new URL((link as HTMLAnchorElement).href).searchParams.get("chart")).filter(Boolean)
    expect(links.sort()).toEqual(Object.keys(CHART_TYPE_NOTES).sort())
    expect(screen.getByRole("link", { name: "Box & whisker plot box-plot" })).toBeInTheDocument()
  })

  it("shows the widget as YAML on request, copies that, and keeps the choice across examples", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true })
    const { container } = open("?view=charts&chart=timeseries")
    await screen.findByTestId("specimen")
    const source = () => container.querySelector<HTMLElement>("[data-widget-source]")!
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
    fireEvent.click(examples("Time series")[1])
    expect(within(source()).getByRole("radio", { name: "YAML" })).toHaveAttribute("aria-checked", "true")
    expect(within(source()).getByText("Widget YAML")).toBeInTheDocument()
    expect(parse(source().querySelector("pre")!.textContent!)).not.toEqual(jsonValue)
  })

  it("shows the widget as a TypeScript program once it has loaded, copies it, and keeps the choice across examples", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true })
    const { container } = open("?view=charts&chart=timeseries")
    await screen.findByTestId("specimen")
    const source = () => container.querySelector<HTMLElement>("[data-widget-source]")!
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
    fireEvent.click(examples("Time series")[1])
    expect(within(source()).getByRole("radio", { name: "TypeScript" })).toHaveAttribute("aria-checked", "true")
    await vi.waitFor(() => expect(source().querySelector("pre")!.textContent).toContain('"reliability-burn"'))
  })

  it("shows the widget as a Terraform block once it has loaded, and offers it as the fourth form", async () => {
    const { container } = open("?view=charts&chart=timeseries")
    await screen.findByTestId("specimen")
    const source = () => container.querySelector<HTMLElement>("[data-widget-source]")!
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
      await screen.findByTestId("specimen")
      fireEvent.click(within(container.querySelector<HTMLElement>("[data-widget-source]")!).getByRole("radio", { name: "Terraform" }))
      expect(within(container.querySelector<HTMLElement>("[data-widget-source]")!).getByText(/^Terraform is not available: /)).toBeInTheDocument()
      expect(JSON.parse(container.querySelector("pre")!.textContent!).id).toBe("service-latency-quantiles")
    } finally {
      sourcesOverride.value = undefined
    }
  })

  it("shows the JSON, and says so, when a widget has no TypeScript program", async () => {
    sourcesOverride.value = { status: "ready", sources: {} as ChartSources }
    try {
      const { container } = open("?view=charts&chart=timeseries")
      await screen.findByTestId("specimen")
      const source = () => container.querySelector<HTMLElement>("[data-widget-source]")!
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
      await screen.findByTestId("specimen")
      fireEvent.click(within(container.querySelector<HTMLElement>("[data-widget-source]")!).getByRole("radio", { name: "TypeScript" }))
      expect(within(container.querySelector<HTMLElement>("[data-widget-source]")!).getByText("TypeScript is not available for this example.")).toBeInTheDocument()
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
    window.history.replaceState(null, "", "/dashboard/insights/?view=charts&chart=timeseries")
    render(<ChartBrowser dashboardsHref="/dashboard/insights/" exampleHref={exampleHref} loadWorkspace={() => Promise.reject(new Error("offline"))} />)
    expect(await screen.findByRole("alert")).toHaveTextContent("could not be loaded")
  })
})
