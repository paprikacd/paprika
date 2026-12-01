import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { registerDefaultWidgetPlugins } from "../plugins/threshold-gauge"
import type { RepositoryWorkspace } from "../shell/lazy-panels"
import { ChartBrowser } from "./chart-browser"
import { CHART_GROUPS, CHART_TYPE_NOTES } from "./chart-types"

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

beforeEach(() => { window.scrollTo = vi.fn() as unknown as typeof window.scrollTo })
afterEach(() => { cleanup(); window.history.replaceState(null, "", "/") })

describe("chart browser", () => {
  it("lists every chart type in its group, each with a preview from the example library", async () => {
    const { container } = open()
    expect(screen.getByRole("heading", { level: 1, name: "Chart types" })).toBeInTheDocument()
    expect(container.querySelectorAll("[data-chart-type]")).toHaveLength(total)
    for (const group of CHART_GROUPS) expect(screen.getByRole("heading", { level: 2, name: group.label })).toBeInTheDocument()
    expect(await screen.findAllByTestId("specimen")).toHaveLength(total)
    const stacked = container.querySelector('[data-chart-type="stacked-timeseries"]') as HTMLElement
    expect(within(stacked).getByText("Requests by status class")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Dashboards" })).toHaveAttribute("href", "/dashboard/insights/?example=1")
  })

  it("narrows the list by group and by search, and says when nothing matches", () => {
    const { container } = open()
    const count = () => container.querySelectorAll("[data-chart-type]").length
    fireEvent.click(screen.getByRole("button", { name: /^Maps and flows/ }))
    expect(count()).toBe(Object.values(CHART_TYPE_NOTES).filter(note => note.group === "place").length)
    expect(screen.queryByRole("heading", { level: 2, name: "Over time" })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: /^All/ }))
    fireEvent.change(screen.getByRole("searchbox", { name: "Search chart types" }), { target: { value: "histogram" } })
    expect([...container.querySelectorAll("[data-chart-type]")].map(card => card.getAttribute("data-chart-type"))).toEqual(["distribution-heatmap"])
    fireEvent.change(screen.getByRole("searchbox", { name: "Search chart types" }), { target: { value: "no such chart" } })
    expect(count()).toBe(0)
    expect(screen.getByRole("status")).toHaveTextContent("No chart matches")
  })

  it("opens a chart type at its own address, with its guidance, examples and settings", async () => {
    const { container } = open()
    fireEvent.click(within(container.querySelector('[data-chart-type="distribution-heatmap"]') as HTMLElement).getByRole("button"))
    expect(new URLSearchParams(window.location.search).get("chart")).toBe("distribution-heatmap")
    // Focus follows the view: the chart type's heading now, and the card that opened it on the way back.
    expect(screen.getByRole("heading", { level: 1, name: "Distribution heatmap" })).toHaveFocus()
    expect(screen.getByText(CHART_TYPE_NOTES["distribution-heatmap"].goodFor)).toBeInTheDocument()
    expect(screen.getByText(CHART_TYPE_NOTES["distribution-heatmap"].needs)).toBeInTheDocument()
    expect(await screen.findByRole("link", { name: "Service health · Sample" })).toHaveAttribute("href", exampleHref("example-paprika-storefront-service"))
    // The plugin's own settings, with the help the editor shows.
    const settings = screen.getByRole("table")
    expect(within(settings).getByRole("rowheader", { name: /Bucket boundary label/ })).toBeInTheDocument()
    expect(within(settings).getByText("Linear, Logarithmic")).toBeInTheDocument()
    // The widget's JSON is on the page to copy.
    expect(container.querySelector("pre")?.textContent).toContain('"pluginId": "distribution-heatmap"')
    // Back in the browser's history returns to the list.
    window.history.replaceState(null, "", "/dashboard/insights/?view=charts&example=1")
    fireEvent.popState(window)
    expect(await screen.findByRole("heading", { level: 1, name: "Chart types" })).toBeInTheDocument()
    expect(within(container.querySelector('[data-chart-type="distribution-heatmap"]') as HTMLElement).getByRole("button")).toHaveFocus()
  })

  it("opens straight on a chart type from its link, and moves to the next one in page order", async () => {
    open("?view=charts&chart=timeseries")
    expect(screen.getByRole("heading", { level: 1, name: "Time series" })).toBeInTheDocument()
    expect(await screen.findAllByTestId("specimen")).toHaveLength(CHART_TYPE_NOTES.timeseries.specimens.length)
    const pager = screen.getByRole("navigation", { name: "Other chart types" })
    fireEvent.click(within(pager).getByRole("button"))
    expect(new URLSearchParams(window.location.search).get("chart")).not.toBe("timeseries")
    expect(CHART_TYPE_NOTES[new URLSearchParams(window.location.search).get("chart")!].group).toBe("time")
  })

  it("says so when the example library cannot be loaded", async () => {
    window.history.replaceState(null, "", "/dashboard/insights/?view=charts")
    render(<ChartBrowser dashboardsHref="/dashboard/insights/" exampleHref={exampleHref} loadWorkspace={() => Promise.reject(new Error("offline"))} />)
    expect(await screen.findByRole("alert")).toHaveTextContent("could not be loaded")
  })
})
