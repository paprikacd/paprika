import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { fireEvent, render, screen, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { GetComputePodResponse, ListComputeResponse, ListWorkloadsResponse } from "@/gen/paprika/v1/workloads_pb"
import { ComputeView } from "./compute-view"
import { ProvidersView } from "./providers/providers-view"
import { SandboxesView } from "./sandboxes/sandboxes-view"

const state = vi.hoisted(() => ({ query: "", client: {} as Record<string, unknown> }))
vi.mock("next/navigation", () => ({ useSearchParams: () => new URLSearchParams(state.query) }))
vi.mock("@/lib/fleet-client", () => ({ getFleetClient: () => state.client }))

const ago = (ms: number) => new Date(Date.now() - ms).toISOString()
function inventory() {
  return new ListComputeResponse({
    workers: [
      { name: "node-1", provider: "vultr", runtime: "kubernetes", workerAgent: "kubelet", health: "Ready", allocatablePods: 110, allocatableCpuMillicores: 4000n, usage: { observedAt: ago(1000), cpuMillicores: 1000n } },
      { name: "box-1", provider: "boat", runtime: "sandbox", workerAgent: "micropod", health: "Not ready", reason: "HeartbeatExpired", heartbeatAt: ago(240_000), allocatablePods: 4, assignedPods: 2,
        hourlyRate: { currency: "USD", amountMicros: 85_000n }, vm: { instanceId: "boat-i-1", cpuCapacityMillicores: 4000n } },
    ],
    pods: [{ uid: "pod-1", name: "render", namespace: "team", worker: "box-1", provider: "boat", runtime: "sandbox", phase: "Running", ready: true, createdAt: ago(60_000),
      controllerKind: "Job", scheduledMillis: 400n, startupMillis: 4000n, containers: [{ name: "app", image: "registry/app:1", ready: true, restartCount: 2 }] }],
  })
}

function show(view: React.ReactNode, query = "") {
  state.query = query
  window.history.replaceState(null, "", "/dashboard/compute/?" + query)
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
  return render(<QueryClientProvider client={queryClient}>{view}</QueryClientProvider>)
}

beforeEach(() => {
  const pod = inventory().pods[0]
  state.client = {
    listCompute: vi.fn(async () => inventory()),
    listWorkloads: vi.fn(async () => new ListWorkloadsResponse({ workloads: [{ adapter: "boat", usage: { accruedCharge: { currency: "AUD", amountMicros: 55_000n } } }] })),
    getComputePod: vi.fn(async ({ logContainer }: { logContainer?: string }) => new GetComputePodResponse(logContainer ? { pod, logTail: "serving", logsState: "available" } : { pod })),
  }
})

describe("Compute", () => {
  it("lists the machines with the one that needs a look first, and says so", async () => {
    show(<ComputeView/>)
    const table = await screen.findByRole("table", { name: "Machines" })
    expect(screen.getByText(/1 of 2 machines is ready\. box-1 needs a look\./)).toBeVisible()
    const rows = within(table).getAllByRole("row").slice(1)
    expect(within(rows[0]).getByRole("link", { name: "box-1" })).toHaveAttribute("href", expect.stringContaining("machine=box-1"))
    expect(within(rows[0]).getByText("Heartbeat is late")).toBeVisible()
    expect(within(rows[0]).getByText("2 of 4")).toBeInTheDocument()
    expect(within(rows[1]).getByText("25%")).toBeInTheDocument()
    expect(within(rows[1]).getByText("No price")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: /Kubernetes/ }))
    expect(new URL(window.location.href).searchParams.get("runtime")).toBe("kubernetes")
  })

  it("opens a machine with what it reported and the pods on it", async () => {
    show(<ComputeView/>, "machine=box-1")
    expect(await screen.findByRole("heading", { level: 1, name: "box-1" })).toHaveFocus()
    expect(screen.getByRole("region", { name: "When it was last heard from" })).toHaveTextContent("4min")
    expect(screen.getByText(/2 of 4 places taken/)).toHaveTextContent("1 pod on it is in namespaces not shown here.")
    expect(screen.getByRole("link", { name: "render" })).toBeVisible()
    fireEvent.click(screen.getByRole("button", { name: "About it" }))
    expect(screen.getByText("boat-i-1")).toBeVisible()
    expect(screen.getByText("USD 0.085 an hour")).toBeVisible()
  })

  it("opens a pod with its start, its containers and its log", async () => {
    show(<ComputeView/>, "pod=pod-1")
    expect(await screen.findByRole("heading", { level: 1, name: "render" })).toBeVisible()
    expect(screen.getAllByText("After placement").length).toBeGreaterThan(0)
    expect(within(screen.getByRole("region", { name: "Containers" })).getByText("registry/app:1")).toBeVisible()
    state.query = "pod=pod-1&tab=logs"
    show(<ComputeView/>, state.query)
    expect(await screen.findByLabelText("Container logs")).toHaveTextContent("serving")
  })

  it("says when a machine in the address is gone", async () => {
    show(<ComputeView/>, "machine=old")
    expect(await screen.findByText("This machine is not here any more")).toBeVisible()
  })

  it("compares providers with every figure, and keeps price and charge apart", async () => {
    show(<ProvidersView/>)
    const board = within(await screen.findByRole("region", { name: "Provider comparison" }))
    expect(board.getByRole("button", { name: "render, 4 s" })).toBeInTheDocument()
    const figures = within(board.getByRole("table", { name: "Providers and their figures" }))
    expect(figures.getByText("4 s / 4 s")).toBeInTheDocument()
    expect(figures.getByText("USD 0.085")).toBeInTheDocument()
    expect(await board.findByText("AUD 0.055")).toBeInTheDocument()
  })

  it("draws a berth for every place on a sandbox machine", async () => {
    show(<SandboxesView/>)
    const berths = within(await screen.findByRole("list", { name: "Places on box-1" })).getAllByRole("listitem")
    expect(berths.map(item => item.textContent)).toEqual(["render", "Another namespace", "Free", "Free"])
    expect(screen.queryByText("node-1")).toBeNull()
  })
})
