import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import type { InsightsClient } from "./client"
import type { Provider } from "./schema"
import { WorkspaceOperationsProvider } from "./workspace-events-context"
import { WorkbenchesHub } from "./workbenches-hub"

afterEach(cleanup)

function createBaseClient(overrides: Partial<InsightsClient> = {}): InsightsClient {
  return {
    providers: vi.fn().mockResolvedValue([]),
    list: vi.fn().mockResolvedValue([]),
    get: vi.fn().mockRejectedValue(new Error("not used")),
    save: vi.fn().mockResolvedValue(undefined),
    remove: vi.fn().mockResolvedValue(undefined),
    listSavedQueries: vi.fn().mockResolvedValue([]),
    getSavedQuery: vi.fn().mockRejectedValue(new Error("not used")),
    saveSavedQuery: vi.fn().mockResolvedValue(undefined),
    removeSavedQuery: vi.fn().mockResolvedValue(undefined),
    query: vi.fn().mockResolvedValue({ series: [] }),
    providerConfigs: vi.fn().mockResolvedValue([]),
    saveProvider: vi.fn().mockResolvedValue(undefined),
    removeProvider: vi.fn().mockResolvedValue(undefined),
    testProvider: vi.fn().mockResolvedValue({ ok: true, durationMs: 1, message: "ok" }),
    metadata: vi.fn().mockResolvedValue({ values: [] }),
    listEvents: vi.fn().mockResolvedValue([]),
    listAlertRules: vi.fn().mockResolvedValue([]),
    ...overrides,
  }
}

describe("WorkbenchesHub live wiring and demo gating", () => {
  it("never leaks demo profiling, FinOps, or synthetic fixtures for live cluster providers", async () => {
    const client = createBaseClient({
      queryLogs: vi.fn().mockResolvedValue([]),
    })
    const liveProviders: Provider[] = [
      { id: "observability:prod/prom", name: "prod/prom", type: "prometheus", capabilities: ["metrics"] },
    ]

    render(
      <WorkspaceOperationsProvider client={client}>
        <WorkbenchesHub client={client} providers={liveProviders} />
      </WorkspaceOperationsProvider>,
    )

    await waitFor(() => {
      expect(screen.getByText(/Nothing stood out for every service/i)).toBeTruthy()
    })
    expect(screen.queryByText(/This is an example/i)).toBeNull()

    fireEvent.click(screen.getByRole("button", { name: "Who pays for what" }))
    expect(await screen.findByText("No cost source is connected")).toBeTruthy()
    expect(screen.queryByText(/This is an example/i)).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Workbenches" }))

    fireEvent.click(screen.getByRole("button", { name: "Walk a journey" }))
    expect(await screen.findByText("No uptime source is connected")).toBeTruthy()
  })

  it("shows a view that nothing feeds as an example only when asked, says so, and puts it away again", async () => {
    const client = createBaseClient()
    render(
      <WorkspaceOperationsProvider client={client}>
        <WorkbenchesHub client={client} providers={[]} />
      </WorkspaceOperationsProvider>,
    )
    fireEvent.click(screen.getByRole("button", { name: "Compare two releases" }))
    expect(await screen.findByText("Nothing to show yet")).toBeTruthy()
    expect(screen.queryByText(/v2\.8\.1/)).toBeNull()

    fireEvent.click(screen.getByRole("button", { name: "Show an example" }))
    expect(screen.getByRole("heading", { level: 1, name: "v2.8.1 against v2.8.0" })).toBeTruthy()
    expect(screen.getByRole("note").textContent).toMatch(/This is an example/)

    fireEvent.click(screen.getByRole("button", { name: "Close the example" }))
    expect(screen.queryByText(/v2\.8\.1/)).toBeNull()
  })

  it("shows what each uptime check last gave, and leaves out what the source does not say", async () => {
    const query = vi.fn().mockResolvedValue({
      records: {
        columns: ["checkId", "checkName", "checkType", "enabled", "serviceId", "serviceName", "status", "observedAt", "responseTimeMs"].map((key) => ({ key, label: key, type: "string" })),
        rows: [
          ["c1", "Sign in", "HTTP", true, "s1", "web", "CHECK_STATUS_SUCCESS", "2026-12-23T10:00:00Z", 184],
          ["c2", "Pay", "HTTP", true, "s1", "web", "CHECK_STATUS_FAILURE", "2026-12-23T10:01:00Z", 900],
          ["c3", "New one", "HTTP", true, "s1", "web", null, null, null],
        ],
      },
    })
    const client = createBaseClient({ query })
    render(
      <WorkspaceOperationsProvider client={client}>
        <WorkbenchesHub client={client} providers={[{ id: "observability:prod/up", name: "prod/up", type: "uptime", capabilities: ["records"] }]} />
      </WorkspaceOperationsProvider>,
    )
    fireEvent.click(screen.getByRole("button", { name: "Walk a journey" }))
    expect(await screen.findByText(/Pay did not get through the last time it ran\. 1 has no result yet\./)).toBeTruthy()
    const row = screen.getByRole("rowheader", { name: "New one" }).closest("tr")!
    expect(row.textContent).toBe("New onewebNo resultNot givenNot given")
  })

  it("wires live Pyroscope provider to client.compareProfiles", async () => {
    const compareProfiles = vi.fn().mockResolvedValue({
      control: {
        id: "ctrl",
        role: "control",
        label: "Control · api",
        sourceKind: "live",
        sourceLabel: "Pyroscope (observability:prod/pyro)",
        profileType: "cpu",
        unit: "samples",
        sampleWeightMs: 10,
        captureDurationSeconds: 900,
        symbolStatus: "symbolized",
        stacks: [{ stack: ["main", "serve"], exclusiveSamples: 100 }],
      },
      canary: {
        id: "can",
        role: "canary",
        label: "Canary · api",
        sourceKind: "live",
        sourceLabel: "Pyroscope (observability:prod/pyro)",
        profileType: "cpu",
        unit: "samples",
        sampleWeightMs: 10,
        captureDurationSeconds: 900,
        symbolStatus: "symbolized",
        stacks: [{ stack: ["main", "serve"], exclusiveSamples: 160 }],
      },
      summary: {
        compatible: true,
        controlExclusiveSamples: 100,
        canaryExclusiveSamples: 160,
        deltaExclusiveSamples: 60,
        relativeChangePercent: 60,
      },
    })
    const client = createBaseClient({ compareProfiles })
    const liveProviders: Provider[] = [
      { id: "observability:prod/pyro", name: "prod/pyro", type: "pyroscope", capabilities: ["records"] },
    ]

    render(
      <WorkspaceOperationsProvider client={client}>
        <WorkbenchesHub client={client} providers={liveProviders} />
      </WorkspaceOperationsProvider>,
    )

    fireEvent.click(screen.getByRole("button", { name: "Compare profiles" }))
    fireEvent.click(await screen.findByRole("button", { name: "Fetch the live profiles" }))

    await waitFor(() => {
      expect(compareProfiles).toHaveBeenCalledTimes(1)
    })
  })
})
