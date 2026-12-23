import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"
import type { ManagedRecord } from "./client"
import { DashboardsHome, librarySentence, type DashboardsHomeProps } from "./dashboards-home"
import type { Dashboard } from "./schema"

const make = (id: string, title: string, folder?: string, charts = 1, more: Partial<Dashboard> = {}): Dashboard => ({
  schemaVersion: 1, id, title, folder, timeRange: "1h", refreshInterval: 0,
  widgets: Array.from({ length: charts }, (_, index) => ({ id: `w${index}`, title: "Chart", type: "stat", providerId: "p", query: "up", unit: "", layout: { x: 0, y: index, w: 3, h: 2 } })),
  ...more,
}) as Dashboard
const service = make("service", "Service overview", "Services", 8, { description: "Requests and errors" })
const cluster = make("cluster", "Cluster", "Kubernetes/Explorer", 12)
const scratch = make("scratch", "Scratch")
const git = { manager: "gitops", source: "deploy/dashboards" } as unknown as ManagedRecord

function props(over: Partial<DashboardsHomeProps> = {}): DashboardsHomeProps {
  return {
    dashboards: [service, cluster, scratch], managed: { cluster: git }, environment: "Connected workspace", environmentDetail: "2 sources", busy: false,
    historyAvailable: true, startersAvailable: true,
    onReturn: vi.fn(), onOpen: vi.fn(), onNew: vi.fn(), onMove: vi.fn(), onDuplicate: vi.fn(), onDelete: vi.fn(), onOpenPanel: vi.fn(),
    onExamples: vi.fn(), onStarters: vi.fn(), onSource: vi.fn(), onManage: vi.fn(), onAlerts: vi.fn(), onExplore: vi.fn(), onLogs: vi.fn(),
    ...over,
  }
}
const names = () => within(screen.getByRole("table", { name: "Dashboards" })).getAllByRole("rowheader").map((cell) => within(cell).getByRole("button").textContent)

beforeEach(() => {
  HTMLDialogElement.prototype.showModal ??= function showModal(this: HTMLDialogElement) { this.open = true }
  HTMLDialogElement.prototype.close ??= function close(this: HTMLDialogElement) { this.open = false }
})

describe("the library in one sentence", () => {
  it("counts dashboards, folders and what is in none", () => {
    expect(librarySentence([service, cluster])).toBe("2 dashboards in 2 folders.")
    expect(librarySentence([service, scratch])).toBe("2 dashboards in 1 folder, 1 of them outside any folder.")
    expect(librarySentence([scratch])).toBe("1 dashboard, not in folders.")
  })
})

describe("the dashboards page", () => {
  it("lists every dashboard with what it shows, its folder and its charts, and opens one", async () => {
    const given = props()
    render(<DashboardsHome {...given} />)
    expect(names()).toEqual(["Cluster", "Scratch", "Service overview"])
    const row = screen.getByRole("row", { name: /Service overview/ })
    expect(row).toHaveTextContent("Requests and errors")
    expect(row).toHaveTextContent("Services")
    expect(row).toHaveTextContent("8 charts")
    await userEvent.click(within(row).getByRole("button", { name: "Service overview" }))
    expect(given.onOpen).toHaveBeenCalledWith(service)
  })

  it("searches, splits by where a dashboard is kept, and sorts", async () => {
    render(<DashboardsHome {...props()} />)
    fireEvent.change(screen.getByRole("searchbox", { name: "Search dashboards" }), { target: { value: "errors" } })
    expect(names()).toEqual(["Service overview"])
    fireEvent.change(screen.getByRole("searchbox", { name: "Search dashboards" }), { target: { value: "" } })
    await userEvent.click(screen.getByRole("button", { name: /^Kept as code/ }))
    expect(names()).toEqual(["Cluster"])
    await userEvent.click(screen.getByRole("button", { name: /^All/ }))
    await userEvent.click(screen.getByRole("button", { name: "Charts" }))
    expect(names()).toEqual(["Scratch", "Service overview", "Cluster"])
    expect(screen.getByRole("columnheader", { name: "Charts" })).toHaveAttribute("aria-sort", "ascending")
  })

  it("moves a dashboard to a folder that is typed or picked, but not one kept as code", async () => {
    const given = props()
    render(<DashboardsHome {...given} />)
    await userEvent.click(screen.getByRole("button", { name: "Actions for Cluster" }))
    expect(await screen.findByRole("menuitem", { name: "Duplicate" })).toBeInTheDocument()
    expect(screen.queryByRole("menuitem", { name: "Move to a folder" })).not.toBeInTheDocument()
    await userEvent.keyboard("{Escape}")

    await userEvent.click(screen.getByRole("button", { name: "Actions for Service overview" }))
    await userEvent.click(await screen.findByRole("menuitem", { name: "Move to a folder" }))
    const dialog = await screen.findByRole("dialog", { name: "Move Service overview", hidden: true })
    fireEvent.change(within(dialog).getByLabelText("Folder"), { target: { value: " Platform / Edge " } })
    fireEvent.click(within(dialog).getByRole("button", { name: "Move", hidden: true }))
    expect(given.onMove).toHaveBeenCalledWith("service", "Platform/Edge")
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Move Service overview", hidden: true })).not.toBeInTheDocument())
  })

  it("says which dashboard holds unsaved work and goes back to it", async () => {
    const given = props({ unsaved: "Service overview" })
    render(<DashboardsHome {...given} />)
    expect(screen.getByText(/Service overview has unsaved changes\./)).toBeInTheDocument()
    await userEvent.click(screen.getByRole("button", { name: "Go back to it" }))
    expect(given.onReturn).toHaveBeenCalledOnce()
  })

  it("says what to do when there is none", () => {
    render(<DashboardsHome {...props({ dashboards: [], managed: {} })} />)
    expect(screen.getByRole("heading", { name: "No dashboards yet" })).toBeInTheDocument()
    expect(screen.queryByRole("table")).not.toBeInTheDocument()
  })
})
