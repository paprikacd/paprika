import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, afterEach, describe, expect, it, vi } from "vitest"
import InsightsApp from "../insights-app"
import type { InsightsClient, ManagedRecord } from "../client"
import { InsightsManagedError } from "../client"
import type { Dashboard } from "../schema"

const first: Dashboard = { widgets: [], refreshInterval: 0, timeRange: "1h", title: "Dashboard A", id: "a", schemaVersion: 1 }
const second: Dashboard = { ...first, id: "b", title: "Dashboard B" }
const terraform: ManagedRecord = { manager: "terraform", source: "github.com/acme/dashboards", appliedAt: "2026-12-01T00:00:00Z" }

function client(managed: Record<string, ManagedRecord> = { a: terraform }) {
  const api: InsightsClient & { managed: ReturnType<typeof vi.fn>; release: ReturnType<typeof vi.fn> } = {
    providers: vi.fn().mockResolvedValue([]),
    list: vi.fn().mockResolvedValue([first, second]),
    get: vi.fn(async (id: string) => ({ dashboard: id === "a" ? first : second, etag: '"v1"' })),
    save: vi.fn().mockResolvedValue('"v2"'),
    remove: vi.fn().mockResolvedValue(undefined),
    query: vi.fn().mockResolvedValue({ series: [] }),
    listSavedQueries: vi.fn().mockResolvedValue([]), getSavedQuery: vi.fn(), saveSavedQuery: vi.fn(), removeSavedQuery: vi.fn(),
    providerConfigs: vi.fn().mockResolvedValue([]),
    saveProvider: vi.fn().mockResolvedValue(undefined),
    removeProvider: vi.fn().mockResolvedValue(undefined),
    testProvider: vi.fn().mockResolvedValue({ ok: true, durationMs: 1, message: "Connected" }),
    metadata: vi.fn().mockResolvedValue({ values: [] }),
    managed: vi.fn().mockResolvedValue(managed),
    release: vi.fn().mockResolvedValue(undefined),
  }
  return api
}

beforeEach(() => {
  window.history.replaceState(null, "", "/dashboard/insights/")
  vi.spyOn(window, "matchMedia").mockImplementation(query => ({
    matches: false, media: query, onchange: null,
    addEventListener: vi.fn(), removeEventListener: vi.fn(), addListener: vi.fn(), removeListener: vi.fn(), dispatchEvent: vi.fn(),
  }))
  vi.stubGlobal("confirm", vi.fn().mockReturnValue(true))
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe("managed dashboards in the console", () => {
  it("shows the notice and offers a copy and a release instead of edit", async () => {
    render(<InsightsApp client={client()} />)
    await screen.findByRole("heading", { name: "Dashboard A" })
    expect(screen.getByText("Managed by Terraform from github.com/acme/dashboards")).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Edit dashboard" })).not.toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Edit a copy" })).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Release" })).toBeInTheDocument()
  })

  it("keeps edit and no notice for an ordinary dashboard", async () => {
    render(<InsightsApp client={client()} />)
    await screen.findByRole("heading", { name: "Dashboard B" }).catch(() => undefined)
    fireEvent.click(await screen.findByRole("button", { name: "Dashboard B" }))
    await screen.findByRole("heading", { name: "Dashboard B" })
    expect(screen.getByRole("button", { name: "Edit dashboard" })).toBeInTheDocument()
    expect(screen.queryByText(/^Managed by/)).not.toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Edit a copy" })).not.toBeInTheDocument()
  })

  it("releases after confirmation, reloads the record, and makes the dashboard editable", async () => {
    const api = client()
    render(<InsightsApp client={api} />)
    await screen.findByRole("heading", { name: "Dashboard A" })
    vi.mocked(api.managed).mockResolvedValue({})
    fireEvent.click(screen.getByRole("button", { name: "Release" }))
    const dialog = await screen.findByRole("alertdialog")
    expect(within(dialog).getByText("Release this dashboard from Terraform? The next apply from github.com/acme/dashboards will need adopt.")).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole("button", { name: "Release" }))
    await waitFor(() => expect(screen.getByRole("button", { name: "Edit dashboard" })).toBeInTheDocument())
    expect(api.release).toHaveBeenCalledTimes(1)
    expect(api.release).toHaveBeenCalledWith("a")
  })

  it("saves an edit-a-copy as an ordinary dashboard with a new id and opens it for editing", async () => {
    const api = client()
    render(<InsightsApp client={api} />)
    await screen.findByRole("heading", { name: "Dashboard A" })
    fireEvent.click(screen.getByRole("button", { name: "Edit a copy" }))
    await waitFor(() => expect(api.save).toHaveBeenCalledTimes(1))
    const saved = vi.mocked(api.save).mock.calls[0][0]
    expect(saved.id).not.toBe("a")
    expect(saved.title).toBe("Dashboard A (copy)")
    expect(await screen.findByRole("button", { name: "Save dashboard" })).toBeInTheDocument()
    expect(screen.queryByText(/^Managed by/)).not.toBeInTheDocument()
  })

  it("shows the server's message when a save is refused by an ownership record", async () => {
    const api = client({})
    const message = "this dashboard is managed by cli from github.com/acme/dashboards; change it there, or release it first"
    vi.mocked(api.save).mockRejectedValueOnce(new InsightsManagedError(message, { manager: "cli", source: "github.com/acme/dashboards", appliedAt: "2026-12-01T00:00:00Z" }))
    render(<InsightsApp client={api} />)
    await screen.findByRole("heading", { name: "Dashboard A" })
    fireEvent.click(screen.getByRole("button", { name: "Edit dashboard" }))
    fireEvent.click(await screen.findByRole("button", { name: "Save dashboard" }))
    expect(await screen.findByText(message)).toBeInTheDocument()
    await waitFor(() => expect(api.managed).toHaveBeenCalledTimes(2))
  })

  it("lists a lock with its label only for the managed dashboard", async () => {
    render(<InsightsApp client={client()} />)
    await screen.findByRole("heading", { name: "Dashboard A" })
    expect(screen.getByLabelText("Managed by Terraform")).toHaveAttribute("title", "Managed by Terraform")
    expect(screen.getAllByLabelText(/^Managed by/)).toHaveLength(1)
  })

  it("opens the dashboard source read only for a managed dashboard", async () => {
    render(<InsightsApp client={client()} />)
    await screen.findByRole("heading", { name: "Dashboard A" })
    fireEvent.click(screen.getAllByRole("button", { name: "Dashboard as code" })[0])
    const source = await screen.findByRole("textbox", { name: "Dashboard source" }, { timeout: 5000 })
    expect(source).toHaveAttribute("readonly")
    expect(screen.queryByRole("button", { name: "Replace dashboard draft" })).not.toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Import" })).not.toBeInTheDocument()
  })
})
