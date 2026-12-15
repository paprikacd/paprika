import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import type { InsightsClient } from "./client"
import type { AlertRule } from "./alerting"
import { WorkspaceOperationsProvider, useWorkspaceOperations } from "./workspace-events-context"

afterEach(cleanup)

function createLiveClient(overrides: Partial<InsightsClient> = {}): InsightsClient {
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

const sampleRule: AlertRule = {
  id: "rule-1",
  name: "High Latency",
  providerId: "prom",
  query: "http_p95",
  kind: "metrics",
  operator: ">",
  threshold: 250,
  forMinutes: 5,
  severity: "critical",
  channels: ["webhook"],
  emitChartEvents: true,
  enabled: true,
  state: "normal",
  labels: {},
}

function Probe() {
  const { alertRules, evaluateAlertRule, silenceAlertRule } = useWorkspaceOperations()
  return (
    <div>
      <span data-testid="count">{alertRules.length}</span>
      <span data-testid="state">{alertRules[0]?.state ?? "empty"}</span>
      <button type="button" onClick={() => void evaluateAlertRule(sampleRule)}>
        eval
      </button>
      <button type="button" onClick={() => void silenceAlertRule("rule-1", 30)}>
        silence
      </button>
    </div>
  )
}

describe("WorkspaceOperationsProvider live backend alerting", () => {
  it("keeps empty rules when live backend returns [] or errors without demo fallback", async () => {
    const client = createLiveClient({
      listAlertRules: vi.fn().mockRejectedValue(new Error("503 unavailable")),
      listEvents: vi.fn().mockResolvedValue([]),
    })
    render(
      <WorkspaceOperationsProvider client={client}>
        <Probe />
      </WorkspaceOperationsProvider>,
    )
    await waitFor(() => {
      expect(client.listAlertRules).toHaveBeenCalledTimes(1)
    })
    expect(screen.getByTestId("count").textContent).toBe("0")
  })

  it("delegates evaluate and silence actions to live server endpoints", async () => {
    const evaluateAlertRule = vi.fn().mockResolvedValue({ ...sampleRule, state: "firing" })
    const silenceAlertRule = vi.fn().mockResolvedValue({ ...sampleRule, state: "silenced" })
    const client = createLiveClient({
      listAlertRules: vi.fn().mockResolvedValue([sampleRule]),
      evaluateAlertRule,
      silenceAlertRule,
    })

    render(
      <WorkspaceOperationsProvider client={client}>
        <Probe />
      </WorkspaceOperationsProvider>,
    )

    await waitFor(() => {
      expect(screen.getByTestId("count").textContent).toBe("1")
    })

    fireEvent.click(screen.getByText("eval"))
    await waitFor(() => {
      expect(evaluateAlertRule).toHaveBeenCalledWith("rule-1")
      expect(screen.getByTestId("state").textContent).toBe("firing")
    })

    fireEvent.click(screen.getByText("silence"))
    await waitFor(() => {
      expect(silenceAlertRule).toHaveBeenCalledWith("rule-1", 30)
      expect(screen.getByTestId("state").textContent).toBe("silenced")
    })
  })
})
