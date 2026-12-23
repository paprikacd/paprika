import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import type { AlertRule } from "./alerting"
import { AlertingView, type AlertingViewProps } from "./alerting-view"
import type { InsightsClient } from "./client"
import type { Provider } from "./schema"
import { WorkspaceOperationsProvider } from "./workspace-events-context"

afterEach(cleanup)

const minutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString()
const providers: Provider[] = [{ id: "prom", name: "omega-prometheus", type: "prometheus", capabilities: ["metrics"] }]

function rule(part: Partial<AlertRule>): AlertRule {
  return {
    id: "slow",
    name: "The API answers slowly",
    providerId: "prom",
    query: "p95",
    kind: "metrics",
    operator: ">",
    threshold: 300,
    unit: "ms",
    forMinutes: 5,
    severity: "critical",
    channels: ["slack", "pagerduty"],
    emitChartEvents: true,
    enabled: true,
    state: "normal",
    labels: {},
    lastEvaluatedAt: minutesAgo(1),
    ...part,
  }
}

const firing = rule({ state: "firing", firingSince: minutesAgo(17), lastValue: 341, tags: ["latency"], application: { namespace: "shop", name: "api" } })
const fine = rule({ id: "errors", name: "The API fails too often", severity: "warning" })
const answer = (value: number | null) => ({
  series: [{ name: "api", labels: {}, points: Array.from({ length: 30 }, (_, i) => ({ timestamp: Date.now() / 1000 - (29 - i) * 60, value })) }],
})

function show(overrides: Partial<InsightsClient>, props: Partial<AlertingViewProps> = {}) {
  const client = {
    listEvents: vi.fn().mockResolvedValue([]),
    listAlertRules: vi.fn().mockResolvedValue([firing, fine]),
    query: vi.fn().mockResolvedValue(answer(341)),
    testAlertRule: vi.fn().mockResolvedValue({
      outcome: { state: "firing", value: 341, breached: true, evaluatedAt: minutesAgo(0), summary: "" },
      durationMs: 12,
      seriesBreakdown: [{ name: "api", value: 341, breached: true, deltaFromThreshold: 41, headroomPct: 13.7, pointCount: 2 }],
      sparklineValues: [280, 341],
      sparklineTimestampsMs: [Date.now() - 60_000, Date.now()],
    }),
    saveAlertRule: vi.fn((saved: AlertRule) => Promise.resolve(saved)),
    evaluateAlertRule: vi.fn((id: string) => Promise.resolve(id === "slow" ? firing : fine)),
    ...overrides,
  } as unknown as InsightsClient
  render(
    <WorkspaceOperationsProvider client={client}>
      <AlertingView providers={providers} {...props} />
    </WorkspaceOperationsProvider>,
  )
  return client
}

describe("AlertingView", () => {
  it("says what is firing, counts each view and lists the rules in one table", async () => {
    show({})
    expect(await screen.findByText(/^1 rule is firing\. 2 rules, last checked at/)).toBeInTheDocument()
    const views = screen.getByRole("group", { name: "Alert views" })
    expect(within(views).getByRole("button", { name: /Needs you/ })).toHaveTextContent("Needs you1")
    const table = screen.getByRole("table", { name: "Alert rules" })
    expect(within(table).getAllByRole("rowheader")).toHaveLength(2)
    expect(table).toHaveTextContent("Firing for 17 min")
    expect(table).toHaveTextContent("shop/api")

    fireEvent.click(within(views).getByRole("button", { name: /Fine/ }))
    expect(within(table).queryByText("The API answers slowly")).toBeNull()
    fireEvent.change(screen.getByRole("searchbox", { name: "Find alert rules" }), { target: { value: "nothing like it" } })
    fireEvent.click(screen.getByRole("button", { name: "Show all" }))
    expect(screen.getByRole("button", { name: "The API answers slowly" })).toBeInTheDocument()
  })

  it("groups the rules, and filters to one application when it is opened for one", async () => {
    show({}, { initialApplicationFilter: { namespace: "shop", name: "api" } })
    expect(await screen.findByRole("button", { name: "The API answers slowly" })).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "The API fails too often" })).toBeNull()
    fireEvent.change(screen.getByRole("combobox", { name: "Filter by application" }), { target: { value: "all" } })
    fireEvent.change(screen.getByRole("combobox", { name: "Group alert rules" }), { target: { value: "severity" } })
    fireEvent.click(screen.getByRole("button", { name: "Critical" }))
    expect(screen.queryByRole("button", { name: "The API answers slowly" })).toBeNull()
    expect(screen.getByRole("button", { name: "The API fails too often" })).toBeInTheDocument()
  })

  it("does not read a failed list as nothing firing, and asks again", async () => {
    const listAlertRules = vi.fn().mockRejectedValueOnce(new Error("503")).mockResolvedValue([firing])
    show({ listAlertRules })
    expect(await screen.findByRole("alert")).toHaveTextContent("The line stops here")
    expect(screen.queryByText(/Nothing is firing/)).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Try again" }))
    expect(await screen.findByText(/^1 rule is firing\./)).toBeInTheDocument()
  })

  it("keeps a new rule in the form, with the reason, when the server refuses it", async () => {
    const saveAlertRule = vi.fn().mockRejectedValue(new Error("alert rule limit reached"))
    show({ saveAlertRule })
    fireEvent.click(await screen.findByRole("button", { name: "New rule" }))
    fireEvent.change(screen.getByLabelText("Alert rule name"), { target: { value: "Too many restarts" } })
    fireEvent.change(screen.getByLabelText("Alert query"), { target: { value: "restarts" } })
    fireEvent.change(screen.getByLabelText("Alert threshold"), { target: { value: "5" } })
    fireEvent.click(screen.getByRole("button", { name: "Save the rule" }))
    expect(await screen.findByRole("alert")).toHaveTextContent("The rule was not saved. alert rule limit reached")
    expect(screen.getByLabelText("Alert rule name")).toHaveValue("Too many restarts")
  })

  it("shows the exact message, and says which channels Paprika does not send to", async () => {
    show({}, { initialSelectedAlertId: "slow" })
    expect(await screen.findByRole("heading", { level: 1, name: "The API answers slowly" })).toBeInTheDocument()
    expect(await screen.findByRole("img", { name: /over the last hour, against its limit/ })).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "The message" }))
    expect(screen.getByText(/is \*FIRING\*/)).toBeInTheDocument()
    fireEvent.click(within(screen.getByRole("group", { name: "Message for" })).getByRole("button", { name: "PagerDuty" }))
    expect(screen.getByText(/Paprika does not send to PagerDuty/)).toBeInTheDocument()
  })

  it("tries a rule only on readings from its source, and shows made-up ones when asked, saying so", async () => {
    const query = vi.fn().mockResolvedValueOnce({ series: [] }).mockResolvedValue(answer(341))
    show({ query })
    fireEvent.click(await screen.findByRole("button", { name: "Try a rule on the past" }))
    expect(await screen.findByText("No readings over time")).toBeInTheDocument()
    expect(screen.queryByTestId("firing-episode-details")).toBeNull()

    fireEvent.click(screen.getByRole("button", { name: "Show an example" }))
    expect(screen.getByRole("note")).toHaveTextContent("This is an example. The readings are made up")
    expect(screen.queryByRole("button", { name: "Save this rule" })).toBeNull()

    fireEvent.click(screen.getByRole("button", { name: "Close the example" }))
    fireEvent.click(screen.getByRole("button", { name: "Try again" }))
    await waitFor(() => expect(screen.getByTestId("transition-summary")).toHaveTextContent("It would have fired once over the last 24 hours from omega-prometheus"))
    expect(screen.queryByRole("note")).toBeNull()
  })

  it("uses sample rules in the sample workspace, and never asks the server for them", async () => {
    window.localStorage.clear()
    const client = show({}, { providers: [{ id: "example-prometheus", name: "Prometheus, example", type: "prometheus", capabilities: ["metrics"] }] })
    expect(await screen.findByText(/rules are firing/)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Payments DB Pool Saturation" })).toBeInTheDocument()
    expect(client.query).not.toHaveBeenCalled()
  })
})
