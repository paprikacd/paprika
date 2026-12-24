import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import InsightsApp, { type InsightsAppProps } from "./insights-app"
import type { InsightsClient } from "./client"
import { HostBridgeProvider, type InsightsHostBridge } from "./platform/host-bridge"
import type { Dashboard } from "./schema"

const dashboard = (id: string, title: string): Dashboard => ({ schemaVersion: 1, id, title, folder: "Services/Edge", timeRange: "1h", refreshInterval: 0, widgets: [] })
const documents = [dashboard("a", "Dashboard A"), dashboard("b", "Dashboard B")]
const client = () => ({
  providers: vi.fn().mockResolvedValue([]), list: vi.fn().mockResolvedValue(documents),
  get: vi.fn(async (id: string) => ({ dashboard: documents.find((item) => item.id === id)!, etag: '"v1"' })),
  save: vi.fn(), remove: vi.fn(), query: vi.fn().mockResolvedValue({ series: [] }),
  listSavedQueries: vi.fn().mockResolvedValue([]), getSavedQuery: vi.fn(), saveSavedQuery: vi.fn(), removeSavedQuery: vi.fn(),
  providerConfigs: vi.fn().mockResolvedValue([]), saveProvider: vi.fn(), removeProvider: vi.fn(), testProvider: vi.fn(),
  metadata: vi.fn().mockResolvedValue({ values: [] }),
}) as unknown as InsightsClient

/** A host that writes the address it is told and hands the place in it back, as the console does. */
function host(first: InsightsAppProps["initialPanel"] = null, bridge: Partial<InsightsHostBridge> = {}, api = client()) {
  const written: string[] = []
  const places: { panel: unknown; trail: readonly string[] }[] = []
  let panel = first
  const props = (): InsightsAppProps => ({
    client: api,
    initialPanel: panel,
    onRouteSync: (route) => {
      if (route.panel === panel) return
      written.push(route.address)
      panel = route.panel as typeof panel
      queueMicrotask(show)
    },
    onPlaceChange: (place) => { places.push(place) },
  })
  const value: InsightsHostBridge = { basePath: "/dashboard/insights/", hostMenu: true, ...bridge }
  const tree = () => <HostBridgeProvider bridge={value}><InsightsApp {...props()} /></HostBridgeProvider>
  const view = render(tree())
  const show = () => act(() => view.rerender(tree()))
  return { api, written, places, show: (next: typeof panel) => { panel = next; show() } }
}

beforeEach(() => {
  window.history.replaceState(null, "", "/dashboard/insights/")
  vi.stubGlobal("matchMedia", vi.fn().mockImplementation((query: string) => ({ matches: false, media: query, addEventListener: vi.fn(), removeEventListener: vi.fn(), addListener: vi.fn(), removeListener: vi.fn() })))
  HTMLDialogElement.prototype.showModal ??= function showModal(this: HTMLDialogElement) { this.open = true }
  HTMLDialogElement.prototype.close ??= function close(this: HTMLDialogElement) { this.open = false }
})
afterEach(() => vi.unstubAllGlobals())

describe("a workspace inside a host's menu", () => {
  it("draws no menu of its own and names its place for the host's bar", async () => {
    const { places, written } = host()
    await screen.findByRole("heading", { name: "Dashboard A" })
    expect(document.querySelector("#insights-navigation")).toBeNull()
    await waitFor(() => expect(places.at(-1)).toEqual({ panel: null, trail: ["Services", "Edge", "Dashboard A"] }))
    expect(written).toEqual([])
  })

  it("follows the address from place to place without starting again, and answers it with nothing", async () => {
    const { api, show, written, places } = host()
    await screen.findByRole("heading", { name: "Dashboard A" })
    show("dashboards")
    expect(await screen.findByRole("table", { name: "Dashboards" })).toBeInTheDocument()
    show("workbenches")
    await waitFor(() => expect(places.at(-1)?.panel).toBe("workbenches"))
    show(null)
    expect(await screen.findByRole("heading", { name: "Dashboard A" })).toBeInTheDocument()
    expect(written).toEqual([])
    expect(api.list).toHaveBeenCalledOnce()
  })

  it("tells the host once when it opens a place itself", async () => {
    const { written } = host("dashboards")
    fireEvent.click(within(await screen.findByRole("table", { name: "Dashboards" })).getByRole("button", { name: "Dashboard B" }))
    expect(await screen.findByRole("heading", { name: "Dashboard B" })).toBeInTheDocument()
    await waitFor(() => expect(written).toHaveLength(1))
    expect(written[0]).toContain("dashboard=b")
  })

  it("keeps unsaved work when a menu stop opens over it", async () => {
    const { show } = host()
    await screen.findByRole("heading", { name: "Dashboard A" })
    fireEvent.click(screen.getByRole("button", { name: "Edit" }))
    fireEvent.change(screen.getByLabelText("Dashboard title"), { target: { value: "Unsaved title" } })
    show("dashboards")
    expect(await screen.findByText(/Unsaved title has unsaved changes\./)).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Go back to it" }))
    expect(await screen.findByLabelText("Dashboard title")).toHaveValue("Unsaved title")
  })

  it("asks before the host leaves with unsaved work, and only then", async () => {
    let ask: (() => Promise<boolean>) | undefined
    host(null, { registerLeaveGuard: (mayLeave) => { ask = mayLeave; return () => { ask = undefined } } })
    await screen.findByRole("heading", { name: "Dashboard A" })
    expect(ask).toBeUndefined()
    fireEvent.click(screen.getByRole("button", { name: "Edit" }))
    fireEvent.change(screen.getByLabelText("Dashboard title"), { target: { value: "Unsaved title" } })
    await waitFor(() => expect(ask).toBeDefined())

    let answer: Promise<boolean> | undefined
    act(() => { answer = ask!() })
    expect(await screen.findByText("Discard unsaved changes?")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Discard changes", hidden: true }))
    await expect(answer).resolves.toBe(true)
  })

  it("opens an objective on its own page from its card, names it, and goes back to the dashboard", async () => {
    const api = client()
    const goal = { ...dashboard("a", "Dashboard A"), widgets: [{ id: "goal", title: "Shop availability", type: "plugin", pluginId: "slo-summary", dataKind: "metrics", providerId: "metrics", query: "", unit: "", config: { objective: 99.9, period: "7d", total: "requests_total", bad: 'requests_total{code=~"5.."}' }, layout: { x: 0, y: 0, w: 6, h: 5 } }] } as Dashboard
    vi.mocked(api.list).mockResolvedValue([goal])
    vi.mocked(api.get).mockResolvedValue({ dashboard: goal, etag: '"v1"' } as Awaited<ReturnType<InsightsClient["get"]>>)
    const { places } = host(null, {}, api)
    fireEvent.click(await screen.findByRole("button", { name: "Open Shop availability" }))
    expect(await screen.findByRole("heading", { level: 1, name: "Shop availability" })).toBeInTheDocument()
    await waitFor(() => expect(places.at(-1)).toEqual({ panel: null, trail: ["Services", "Edge", "Dashboard A", "Shop availability"] }))
    fireEvent.click(screen.getByRole("button", { name: "Open the dashboard" }))
    expect(await screen.findByRole("heading", { level: 1, name: "Dashboard A" })).toBeInTheDocument()
    // The card offers its page only while the dashboard is read.
    fireEvent.click(screen.getByRole("button", { name: "Edit" }))
    await waitFor(() => expect(screen.queryByRole("button", { name: "Open Shop availability" })).toBeNull())
  })
})
