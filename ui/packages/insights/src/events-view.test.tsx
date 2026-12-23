import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"
import type { AlertRule } from "./alerting"
import type { InsightsClient } from "./client"
import { EventsManagerPanel } from "./events-manager-panel"
import { EventsView } from "./events-view"
import type { Dashboard } from "./schema"
import type { StoredEvent, StoredEventDraft } from "./workspace-events"
import { WorkspaceOperationsProvider } from "./workspace-events-context"

const APP = { namespace: "shop", name: "checkout" }
const BOARDS = [
  { id: "ops", title: "Operations", widgets: [], variables: [] },
  { id: "edge", title: "Edge", widgets: [], variables: [] },
] as unknown as Dashboard[]

function event(id: string, minutesAgo: number, extra: Partial<StoredEvent> = {}): StoredEvent {
  return {
    id,
    title: `Event ${id}`,
    category: "deployment",
    severity: "info",
    timestamp: new Date(Date.now() - minutesAgo * 60_000).toISOString(),
    tags: ["deploy"],
    source: "manual",
    createdAt: "",
    dashboardId: "ops",
    ...extra,
  }
}

const EVENTS = [
  event("newest", 5),
  event("outage", 30, { category: "incident", severity: "critical", application: APP, tags: ["kafka"], description: "Orders stopped.", dashboardId: undefined }),
  event("oldest", 90),
]
const RULE = {
  id: "rule-lag",
  name: "Consumer lag",
  severity: "critical",
  state: "firing",
  operator: ">",
  threshold: 500,
  labels: {},
  application: APP,
  tags: [],
} as unknown as AlertRule

function setup(ui: React.ReactNode) {
  const client = {
    listEvents: vi.fn().mockResolvedValue(EVENTS),
    saveEvent: vi.fn(async (saved: StoredEvent | StoredEventDraft) => saved),
    deleteEvent: vi.fn().mockResolvedValue(undefined),
    listAlertRules: vi.fn().mockResolvedValue([RULE]),
  }
  render(
    <WorkspaceOperationsProvider client={client as unknown as InsightsClient} dashboards={BOARDS} applications={[APP]}>
      {ui}
    </WorkspaceOperationsProvider>,
  )
  return client
}

describe("EventsView", () => {
  it("opens on the critical event with its alert, and follows a chosen stop", async () => {
    const onOpenAlert = vi.fn()
    setup(<EventsView dashboards={BOARDS} applications={[APP]} onOpenDashboard={vi.fn()} onOpenAlert={onOpenAlert} />)
    expect(await screen.findByRole("heading", { name: "Event outage" })).toBeInTheDocument()
    expect(screen.getByText(/^3 events since .*One is critical, and one has an alert that goes with it, some still firing\.$/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Consumer lag" }))
    expect(onOpenAlert).toHaveBeenCalledWith("rule-lag", APP)
    fireEvent.click(within(screen.getByRole("group", { name: "Events over time" })).getByRole("button", { name: "Event oldest" }))
    expect(screen.getByRole("heading", { name: "Event oldest" })).toBeInTheDocument()
    expect(screen.getByText(/No alert shares its application/)).toBeInTheDocument()
  })

  it("filters by kind and severity, and says how many are left", async () => {
    setup(<EventsView dashboards={BOARDS} applications={[APP]} onOpenDashboard={vi.fn()} />)
    await screen.findByRole("heading", { name: "Event outage" })
    fireEvent.click(screen.getByRole("button", { name: /^Incidents/ }))
    expect(screen.getByText("1 of 3 events fits what you asked for.")).toBeInTheDocument()
    fireEvent.click(within(screen.getByRole("group", { name: "Filter by severity" })).getByRole("button", { name: "Info" }))
    expect(screen.getByRole("heading", { name: "No event fits" })).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Clear all filters" }))
    expect(screen.getByRole("heading", { name: "Event outage" })).toBeInTheDocument()
  })

  it("records an event and draws a stored one on another dashboard", async () => {
    const client = setup(<EventsView dashboards={BOARDS} applications={[APP]} onOpenDashboard={vi.fn()} />)
    await screen.findByRole("heading", { name: "Event outage" })
    fireEvent.click(screen.getByRole("button", { name: "Choose dashboards" }))
    fireEvent.click(screen.getByRole("checkbox", { name: "Edge" }))
    await waitFor(() => expect(client.saveEvent).toHaveBeenCalledWith(expect.objectContaining({ id: "outage", dashboardIds: ["edge"] })))
    fireEvent.click(screen.getByRole("button", { name: "Record an event" }))
    fireEvent.change(screen.getByRole("textbox", { name: "Event title" }), { target: { value: "Cut over DNS" } })
    fireEvent.change(screen.getByRole("textbox", { name: "Event tags" }), { target: { value: "dns, edge" } })
    await act(async () => fireEvent.click(screen.getByRole("button", { name: "Record it" })))
    expect(client.saveEvent).toHaveBeenLastCalledWith(
      expect.objectContaining({ title: "Cut over DNS", category: "incident", severity: "critical", tags: ["dns", "edge"], application: APP, dashboardIds: ["ops"], source: "manual" }),
    )
    expect(await screen.findByRole("heading", { name: "Cut over DNS" })).toBeInTheDocument()
  })
})

describe("EventsManagerPanel", () => {
  it("lists what the dashboard can show and opens one in place", async () => {
    const onFocusTimeWindow = vi.fn()
    const client = setup(
      <EventsManagerPanel dashboardId="ops" dashboardTitle="Operations" coveredApplications={[APP]} onFocusTimeWindow={onFocusTimeWindow} onClose={vi.fn()} />,
    )
    const row = await screen.findByRole("button", { name: /Event outage/ })
    fireEvent.click(row)
    expect(row).toHaveAttribute("aria-expanded", "true")
    expect(screen.getByText("Orders stopped.")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Focus chart window on Event outage" }))
    expect(onFocusTimeWindow).toHaveBeenCalledOnce()
    fireEvent.click(screen.getByRole("button", { name: "Delete event Event outage" }))
    await waitFor(() => expect(client.deleteEvent).toHaveBeenCalledWith("outage"))
  })

  it("accepts a test event and refuses one with a wrong signature", async () => {
    const client = setup(<EventsManagerPanel dashboardId="ops" dashboardTitle="Operations" onClose={vi.fn()} />)
    fireEvent.click(await screen.findByRole("button", { name: "Send events in" }))
    fireEvent.click(screen.getByRole("button", { name: "A wrong one" }))
    fireEvent.click(screen.getByRole("button", { name: "Send a test" }))
    expect(await screen.findByText(/^HTTP 401/)).toBeInTheDocument()
    expect(client.saveEvent).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole("button", { name: "A good signature" }))
    fireEvent.click(screen.getByRole("button", { name: "Send a test" }))
    expect(await screen.findByText(/^HTTP 201/)).toBeInTheDocument()
    expect(client.saveEvent).toHaveBeenCalledWith(expect.objectContaining({ source: "webhook" }))
  })
})
