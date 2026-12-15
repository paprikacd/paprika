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
      expect(screen.getByText(/No correlated anomalies observed/i)).toBeTruthy()
    })
    expect(screen.queryByText(/checkout-v2\.18\.4-canary/i)).toBeNull()
    expect(screen.queryByText(/\$4,505/)).toBeNull()

    fireEvent.click(screen.getByRole("tab", { name: /Cloud FinOps/i }))
    expect(screen.getByText(/No OpenCost provider is configured/i)).toBeTruthy()

    fireEvent.click(screen.getByRole("tab", { name: /Synthetic Journeys/i }))
    expect(screen.getByText(/No Uptime or synthetic journey provider is configured/i)).toBeTruthy()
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

    fireEvent.click(screen.getByRole("tab", { name: /Continuous Profiling/i }))
    fireEvent.click(screen.getByRole("button", { name: /Fetch live comparison/i }))

    await waitFor(() => {
      expect(compareProfiles).toHaveBeenCalledTimes(1)
    })
  })
})
