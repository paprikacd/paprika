import { Code, ConnectError } from "@connectrpc/connect"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { fireEvent, render, screen, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { GetAccessReportResponse, WouldBeRefusal } from "@/gen/paprika/v1/api_pb"

const client = vi.hoisted(() => ({ getAccessReport: vi.fn() }))
vi.mock("@/lib/use-application-data", () => ({ applicationClient: client }))

import { ReportView } from "./report-view"

const now = Date.now()
const at = (hoursAgo: number) => BigInt(now - hoursAgo * 3_600_000)

function open() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ReportView />
    </QueryClientProvider>,
  )
}

function show(answer: ConstructorParameters<typeof GetAccessReportResponse>[0]) {
  client.getAccessReport.mockResolvedValue(new GetAccessReportResponse({ mode: "report", agentRole: "deployer", sinceUnixMs: at(48), kept: true, ...answer }))
  open()
}

function approval(application: string, hoursAgo: number, more: ConstructorParameters<typeof WouldBeRefusal>[0] = {}) {
  return new WouldBeRefusal({
    subject: "1", email: "sam@example.com", agent: "Claude", agentLimit: true, permission: "gates.approve", label: "Approving or rejecting a gate",
    role: "approver", namespace: "prod", project: "shop", application, count: BigInt(2), firstUnixMs: at(hoursAgo + 1), lastUnixMs: at(hoursAgo), ...more,
  })
}

describe("ReportView", () => {
  beforeEach(() => {
    client.getAccessReport.mockReset()
  })

  it("shows who did what, what it needs and how often", async () => {
    show({
      refusals: [
        approval("web", 2),
        approval("web", 3, { agent: "", agentLimit: false, count: BigInt(1) }),
        approval("api", 4),
        approval("", 5, { subject: "pat", email: "", agent: "", agentLimit: false, permission: "dashboards.edit", label: "Changing dashboards", role: "admin", namespace: "", project: "" }),
      ],
    })
    const rows = within(await screen.findByRole("table", { name: "What roles would refuse" })).getAllByRole("row").slice(1)
    expect(rows).toHaveLength(3)
    expect(rows[0]).toHaveTextContent(/Claude, an agent.*for sam@example.com.*Approving or rejecting a gate.*on prod\/web, prod\/api.*Agents stop at Deployer.*4.*2 hours ago/)
    expect(rows[1]).toHaveTextContent(/^sam@example.com.*Approver.*1.*3 hours ago/)
    expect(rows[1]).not.toHaveTextContent("an agent")
    expect(rows[2]).toHaveTextContent(/^patChanging dashboardsAdmin/)
    expect(screen.queryByText(/starts again/)).toBeNull()
    expect(screen.queryByText(/newest entries/)).toBeNull()
  })

  it("folds a long list of places away", async () => {
    show({ refusals: ["a", "b", "c", "d", "e"].map((name, index) => approval(name, index)) })
    const more = await screen.findByRole("button", { name: "and 2 more" })
    expect(screen.queryByText(/prod\/e/)).toBeNull()
    fireEvent.click(more)
    expect(screen.getByText(/prod\/a, prod\/b, prod\/c, prod\/d, prod\/e/)).toBeVisible()
    expect(screen.getByRole("button", { name: "Show fewer" })).toHaveAttribute("aria-expanded", "true")
  })

  it("says since when there was nothing, and what the list can't promise", async () => {
    show({ refusals: [], kept: false, full: true })
    expect(await screen.findByRole("heading", { name: "Nothing so far" })).toBeVisible()
    expect(screen.getByText(/^Watching since \S/)).toBeVisible()
    expect(screen.queryByRole("table")).toBeNull()
    expect(screen.getByText(/starts again when the Paprika server restarts/)).toBeVisible()
    expect(screen.getByText(/Only the newest entries are kept/)).toBeVisible()
  })

  it.each([
    ["enforce", "Roles decide now"],
    ["legacy", "Roles are not being reported on"],
    ["off", "Roles are not being reported on"],
  ])("has no list under %s", async (mode, heading) => {
    show({ mode })
    expect(await screen.findByRole("heading", { name: heading })).toBeVisible()
    expect(screen.queryByText("Nothing so far")).toBeNull()
  })

  it("tells someone it isn't for so, and doesn't call a failure an empty list", async () => {
    client.getAccessReport.mockRejectedValueOnce(new ConnectError("no", Code.PermissionDenied))
    open()
    expect(await screen.findByRole("heading", { name: "This list is for owners of the whole install" })).toBeVisible()
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull()
  })

  it("lets someone try again", async () => {
    client.getAccessReport.mockRejectedValueOnce(new ConnectError("down", Code.Unavailable))
    open()
    client.getAccessReport.mockResolvedValue(new GetAccessReportResponse({ mode: "report", kept: true, sinceUnixMs: at(1) }))
    fireEvent.click(await screen.findByRole("button", { name: "Try again" }))
    expect(await screen.findByRole("heading", { name: "Nothing so far" })).toBeVisible()
  })
})
