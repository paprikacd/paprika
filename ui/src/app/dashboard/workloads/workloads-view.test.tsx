import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"
import { GetWorkloadResponse } from "@/gen/paprika/v1/api_pb"
import { CreateWorkloadResponse, CreateWorkloadRunResponse, ListWorkloadsResponse, TerminateWorkloadResponse, Workload, WorkloadUsage } from "@/gen/paprika/v1/workloads_pb"
import { WorkloadsView } from "./workloads-view"

const address = vi.hoisted(() => ({ query: "" }))
vi.mock("next/navigation", () => ({ useSearchParams: () => new URLSearchParams(address.query) }))

const ready = new Workload({ namespace: "research", name: "build-one", project: "team", uid: "uid-1", phase: "Ready", adapter: "arbitrary-adapter", requestedCpu: "500m", requestedMemory: "256Mi" })
const pending = new Workload({ namespace: "research", name: "build-two", project: "team", uid: "uid-2", phase: "Pending" })

function setup({ canManage = true, opened = "" } = {}) {
  address.query = "namespace=research" + (opened && "&workload=" + opened)
  const client = {
    listWorkloads: vi.fn(async () => new ListWorkloadsResponse({ workloads: [ready, pending] })),
    getWorkload: vi.fn(async ({ uid }: { uid?: string }) => new GetWorkloadResponse({
      workload: uid === ready.uid ? ready : pending, canManage, totalRuns: uid === ready.uid ? 1 : 0,
      runs: uid === ready.uid ? [{ name: "compile", phase: "Succeeded", exitCode: 0 }] : [],
    })),
    createWorkload: vi.fn(async () => new CreateWorkloadResponse()),
    createWorkloadRun: vi.fn(async () => new CreateWorkloadRunResponse()),
    terminateWorkload: vi.fn(async () => new TerminateWorkloadResponse()),
  }
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
  const view = () => <QueryClientProvider client={queryClient}><WorkloadsView client={client}/></QueryClientProvider>
  const { rerender } = render(view())
  return { client, goTo(uid: string) { address.query = "namespace=research" + (uid && "&workload=" + uid); rerender(view()) } }
}

beforeEach(() => {
  ready.usage = undefined
  HTMLDialogElement.prototype.showModal = function() { this.setAttribute("open", "") }
  HTMLDialogElement.prototype.close = function() { this.removeAttribute("open") }
})

describe("Workloads console", () => {
  it("opens one workload as a page and gives focus back to its row on return", async () => {
    const { client, goTo } = setup()
    const row = await screen.findByRole("link", { name: pending.name })
    expect(row).toHaveAttribute("href", expect.stringMatching(/\?namespace=research&workload=uid-2$/))
    expect(client.getWorkload).not.toHaveBeenCalled()
    goTo(pending.uid)
    expect(await screen.findByRole("heading", { level: 1, name: "build-two" })).toHaveFocus()
    expect(screen.queryByRole("table", { name: "Workloads" })).toBeNull()
    expect(client.getWorkload).toHaveBeenCalledWith({ namespace: "research", name: "build-two", uid: pending.uid }, expect.anything())
    expect(screen.getByRole("link", { name: "All workloads" })).toHaveAttribute("href", expect.stringMatching(/\?namespace=research$/))
    goTo("")
    expect(screen.getByRole("link", { name: pending.name })).toHaveFocus()
  })

  it("says when the workload in the address is gone", async () => {
    setup({ opened: "uid-9" })
    expect(await screen.findByText("This workload is not here any more")).toBeVisible()
  })

  it("distinguishes an unreported measurement from zero and preserves provider currency", async () => {
    ready.usage = new WorkloadUsage({ observedAt: "2026-12-01T01:02:03Z", cpuMillicores: 0n, accruedCharge: { amountMicros: 1n, currency: "AUD" } })
    setup({ opened: ready.uid })
    expect(await screen.findByText("0 mCPU")).toBeVisible()
    expect(screen.getByText("AUD 0.000001")).toBeVisible()
    expect(within(screen.getByRole("group", { name: "Memory" })).getByText("Not reported")).toBeVisible()
    const run = within(screen.getByRole("table", { name: "Runs" })).getByRole("row", { name: /compile/ })
    expect(run).toHaveTextContent("Worked")
    expect(run).toHaveTextContent(/0$/)
    fireEvent.click(screen.getByRole("button", { name: "Setup" }))
    expect(screen.getByText("uid-1")).toBeVisible()
  })

  it("filters inventory and removes management actions for a reader", async () => {
    const { goTo } = setup({ canManage: false, opened: ready.uid })
    expect(await screen.findByText("You can look, not change")).toBeVisible()
    expect(screen.queryByRole("button", { name: "Terminate" })).toBeNull()
    goTo("")
    expect(screen.getByText("2 sandboxes on arbitrary-adapter. 1 is ready.")).toBeVisible()
    fireEvent.change(screen.getByLabelText("Filter by phase"), { target: { value: "Pending" } })
    expect(await screen.findByRole("link", { name: pending.name })).toBeVisible()
    expect(screen.queryByRole("link", { name: ready.name })).toBeNull()
  })

  it("pins runs, keeps argv boundaries and shows failed submissions without replay", async () => {
    const { client } = setup({ opened: ready.uid })
    client.createWorkloadRun.mockRejectedValueOnce(new Error("Session expired"))
    fireEvent.click(await screen.findByRole("button", { name: "Submit a run" }))
    const dialog = within(screen.getByRole("dialog"))
    fireEvent.change(dialog.getByLabelText("Executable"), { target: { value: "/bin/echo" } })
    fireEvent.change(dialog.getByLabelText("Arguments (one per line)"), { target: { value: "single argument\nsecond" } })
    fireEvent.click(dialog.getByRole("button", { name: "Submit a run" }))
    expect(await dialog.findByRole("alert")).toHaveTextContent("Session expired")
    expect(client.createWorkloadRun).toHaveBeenCalledTimes(1)
    expect(client.createWorkloadRun).toHaveBeenCalledWith(expect.objectContaining({ uid: ready.uid, command: ["/bin/echo", "single argument", "second"] }))
  })

  it("requires the current name before terminating the selected UID", async () => {
    const { client } = setup({ opened: ready.uid })
    fireEvent.click(await screen.findByRole("button", { name: "Terminate" }))
    const dialog = within(screen.getByRole("dialog"))
    expect(dialog.getByRole("button", { name: "Terminate workload" })).toBeDisabled()
    fireEvent.change(dialog.getByLabelText("Enter build-one to confirm"), { target: { value: ready.name } })
    fireEvent.click(dialog.getByRole("button", { name: "Terminate workload" }))
    await waitFor(() => expect(client.terminateWorkload).toHaveBeenCalledWith({ namespace: ready.namespace, name: ready.name, uid: ready.uid }))
    expect(await screen.findByText(/Cleanup requested for build-one/)).toBeVisible()
  })

  it("creates a workload with arbitrary placement labels", async () => {
    const { client } = setup()
    fireEvent.click(screen.getByRole("button", { name: "Create workload" }))
    const dialog = within(screen.getByRole("dialog"))
    for (const [label, value] of [["Project", "team"], ["Workload name", "new-box"], ["Container image", "registry/custom:1"], ["Provider labels (optional)", "compute.example/class=burst"]]) {
      fireEvent.change(dialog.getByLabelText(label), { target: { value } })
    }
    fireEvent.click(dialog.getByRole("button", { name: "Create workload" }))
    await waitFor(() => expect(client.createWorkload).toHaveBeenCalledWith(expect.objectContaining({
      namespace: "research", name: "new-box", project: "team", image: "registry/custom:1", providerLabels: { "compute.example/class": "burst" }, egressPolicy: "deny",
    })))
  })
})
