import { Code, ConnectError } from "@connectrpc/connect"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import type { ReactNode } from "react"
import { describe, expect, it, vi } from "vitest"

const navigation = vi.hoisted(() => ({
  search: "namespace=payments&name=checkout-api",
}))

vi.mock("next/navigation", () => ({
  usePathname: () => "/dashboard/rollouts/detail",
  useRouter: () => ({ replace: vi.fn(), push: vi.fn() }),
  useSearchParams: () => new URLSearchParams(navigation.search),
}))

import {
  AnalysisRun,
  AnalysisRunResult,
  Condition,
  GetDataSourcesResponse,
  GetRolloutResponse,
  IstioRouterConfig,
  ListAnalysisRunsResponse,
  Rollout,
  RolloutAnalysisCheck,
  RolloutStep,
  TrafficRouter,
} from "@/gen/paprika/v1/api_pb"

import type { RolloutConsoleClient } from "../rollout-queries"
import { RolloutDetailView } from "./rollout-detail-view"

function wrapper({ children }: { children: ReactNode }) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  return (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
}

function heldRollout(patch: Partial<Rollout> = {}): Rollout {
  return new Rollout({
    name: "checkout-api",
    namespace: "payments",
    strategyType: "Canary",
    phase: "Paused",
    paused: true,
    currentStep: 2,
    currentWeight: 25,
    targetKind: "Deployment",
    targetName: "checkout-api",
    stableRs: "checkout-api-6b9c",
    canaryRs: "checkout-api-7d4f",
    stableReadyReplicas: 6,
    canaryReadyReplicas: 2,
    replicas: 8,
    trafficRouter: new TrafficRouter({
      provider: "istio",
      istio: new IstioRouterConfig({ virtualService: "checkout-api" }),
    }),
    canarySteps: [
      new RolloutStep({ setWeight: 5, duration: "2m0s" }),
      new RolloutStep({ setWeight: 10, duration: "2m0s" }),
      new RolloutStep({ setWeight: 25 }),
      new RolloutStep({ setWeight: 50 }),
    ],
    analysisChecks: [
      new RolloutAnalysisCheck({
        type: "pod-metric",
        metric: "error-rate",
        threshold: "0.02",
      }),
    ],
    conditions: [
      new Condition({
        type: "Progressing",
        status: "True",
        reason: "WeightAdvanced",
        lastTransitionTime: "2026-09-10T09:30:00Z",
        message: "Weight advanced 10% to 25%",
      }),
      new Condition({
        type: "Progressing",
        status: "False",
        reason: "AnalysisFailed",
        lastTransitionTime: "2026-09-10T09:41:00Z",
        message: "error rate: 0.04 (threshold 0.02)",
      }),
    ],
    ...patch,
  })
}

function makeClient(
  overrides: Partial<Record<keyof RolloutConsoleClient, unknown>> = {},
): RolloutConsoleClient {
  return {
    getDataSources: vi.fn(async () => new GetDataSourcesResponse({})),
    getRollout: vi.fn(
      async () => new GetRolloutResponse({ rollout: heldRollout() }),
    ),
    listAnalysisRuns: vi.fn(async () => new ListAnalysisRunsResponse({})),
    listRollouts: vi.fn(),
    listRolloutHistory: vi.fn(),
    promoteRollout: vi.fn(),
    abortRollout: vi.fn(),
    holdRollout: vi.fn(),
    resumeRollout: vi.fn(),
    ...overrides,
  } as unknown as RolloutConsoleClient
}

describe("RolloutDetailView", () => {
  it("draws one ladder rung per declared canary step and says which is held", async () => {
    render(<RolloutDetailView client={makeClient()} />, { wrapper })

    const steps = within(await screen.findByRole("list", { name: "Canary steps" }))
      .getAllByRole("listitem")
      .map((step) => step.textContent)
    expect(steps).toEqual([
      "5%Step 1, passedfor 2 min",
      "10%Step 2, passedfor 2 min",
      "25%Step 3, held hereno wait",
      "50%Step 4, nextno wait",
    ])
  })

  it("names the rollout state in text, not only in colour", async () => {
    render(<RolloutDetailView client={makeClient()} />, { wrapper })

    expect(
      await screen.findByText(
        "Canary on Deployment/checkout-api. It is held at 25%, step 3 of 4, and nothing moves until someone lets it go on.",
      ),
    ).toBeInTheDocument()
  })

  it("shows the declared threshold and the observed value, and no baseline column", async () => {
    render(<RolloutDetailView client={makeClient()} />, { wrapper })

    const table = await screen.findByRole("table", {
      name: /analysis checks/i,
    })
    expect(
      within(table).getByRole("columnheader", { name: "Limit" }),
    ).toBeInTheDocument()
    expect(
      within(table).getByRole("columnheader", { name: "Canary" }),
    ).toBeInTheDocument()
    expect(
      within(table).queryByRole("columnheader", { name: "Baseline" }),
    ).not.toBeInTheDocument()
    expect(within(table).getByText("0.04")).toBeInTheDocument()
    expect(within(table).getByText("0.02")).toBeInTheDocument()
  })

  it("shows a baseline column only once a check actually reports one", async () => {
    const client = makeClient({
      listAnalysisRuns: vi.fn(
        async () =>
          new ListAnalysisRunsResponse({
            analysisRuns: [
              new AnalysisRun({
                applicationRef: "checkout-api",
                startedAt: BigInt(5),
                results: [
                  new AnalysisRunResult({
                    name: "error-rate",
                    passed: false,
                    message: "canary=0.04 baseline=0.01",
                  }),
                ],
              }),
            ],
          }),
      ),
    })
    render(<RolloutDetailView client={client} />, { wrapper })

    expect(
      await screen.findByRole("columnheader", { name: "Baseline" }),
    ).toBeInTheDocument()
    const table = screen.getByRole("table", { name: /analysis checks/i })
    expect(within(table).getByText("0.01")).toBeInTheDocument()
    expect(within(table).getByText("0.04")).toBeInTheDocument()
  })

  it("orders the rollout log newest first", async () => {
    render(<RolloutDetailView client={makeClient()} />, { wrapper })

    // The breadcrumb is a list too, so wait for the log's own copy before
    // collecting list items; findAllByRole would otherwise resolve on the
    // breadcrumb while the rollout query is still pending.
    await screen.findByText("Weight advanced 10% to 25%")
    const entries = screen.getAllByRole("listitem")
    const log = entries.filter((entry) =>
      entry.textContent?.includes("Progressing"),
    )
    expect(log[0]).toHaveTextContent("error rate: 0.04")
    expect(log[1]).toHaveTextContent("Weight advanced 10% to 25%")
  })

  it("reports a control plane without holds rather than appearing to succeed", async () => {
    const client = makeClient({
      resumeRollout: vi.fn(async () => {
        throw new ConnectError(
          "ResumeRollout is not implemented on this control plane; no change was made",
          Code.Unimplemented,
        )
      }),
    })
    render(<RolloutDetailView client={client} />, { wrapper })

    await userEvent.click(
      await screen.findByRole("button", { name: "Resume" }),
    )

    const status = await screen.findByRole("status")
    expect(status).toHaveTextContent(/not available on this control plane yet/i)
    expect(status).toHaveTextContent(/no change was made/i)
    expect(status).not.toHaveTextContent(/accepted/i)
    expect(screen.getByRole("button", { name: "Resume" })).toBeDisabled()
  })

  it("labels the promote control with the weight it would move to", async () => {
    const client = makeClient({
      getRollout: vi.fn(
        async () =>
          new GetRolloutResponse({ rollout: heldRollout({ paused: false }) }),
      ),
    })
    render(<RolloutDetailView client={client} />, { wrapper })

    expect(
      await screen.findByRole("button", { name: "Promote to 50%" }),
    ).toBeInTheDocument()
  })

  it("offers Resume, not Promote, while the rollout is held", async () => {
    render(<RolloutDetailView client={makeClient()} />, { wrapper })

    await screen.findByRole("button", { name: "Resume" })
    expect(
      screen.queryByRole("button", { name: /promote/i }),
    ).not.toBeInTheDocument()
  })

  it("omits the analysis board entirely when the rollout declares no checks", async () => {
    const client = makeClient({
      getRollout: vi.fn(
        async () =>
          new GetRolloutResponse({
            rollout: heldRollout({ analysisChecks: [], conditions: [] }),
          }),
      ),
    })
    render(<RolloutDetailView client={client} />, { wrapper })

    await screen.findByRole("list", { name: "Canary steps" })
    expect(
      screen.queryByRole("table", { name: /analysis checks/i }),
    ).not.toBeInTheDocument()
    expect(screen.queryByText(/its own checks/i)).not.toBeInTheDocument()
  })

  it("asks once more before it sends all traffic back", async () => {
    const client = makeClient()
    render(<RolloutDetailView client={client} />, { wrapper })

    await userEvent.click(await screen.findByRole("button", { name: "Roll back" }))
    expect(client.abortRollout).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole("button", { name: "Keep going" }))
    expect(client.abortRollout).not.toHaveBeenCalled()

    await userEvent.click(screen.getByRole("button", { name: "Roll back" }))
    await userEvent.click(
      within(screen.getByRole("group", { name: "Roll back" })).getByRole("button", {
        name: "Roll back",
      }),
    )
    expect(client.abortRollout).toHaveBeenCalledWith({
      namespace: "payments",
      name: "checkout-api",
    })
  })

  it("offers nothing to press once the rollout is over, and splits nothing", async () => {
    const client = makeClient({
      getRollout: vi.fn(
        async () =>
          new GetRolloutResponse({
            rollout: heldRollout({ phase: "Healthy", paused: false, currentStep: 4 }),
          }),
      ),
    })
    render(<RolloutDetailView client={client} />, { wrapper })

    expect(await screen.findByText(/It finished, and everyone is on this version/)).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /promote|roll back|hold/i })).not.toBeInTheDocument()
    expect(screen.getByText(/, all traffic on 6 ready pods/)).toBeInTheDocument()
    expect(screen.queryByText(/25% on/)).not.toBeInTheDocument()
  })

  it("draws a release without steps as a change-over, not as a traffic split", async () => {
    const client = makeClient({
      getRollout: vi.fn(
        async () =>
          new GetRolloutResponse({
            rollout: heldRollout({
              strategyType: "Rolling",
              phase: "Progressing",
              paused: false,
              canarySteps: [],
            }),
          }),
      ),
    })
    render(<RolloutDetailView client={client} />, { wrapper })

    expect(await screen.findByText(/It declares no steps/)).toBeInTheDocument()
    // It moves on as its pods become ready, so there is nothing to promote.
    expect(screen.queryByRole("button", { name: /^Promote/ })).not.toBeInTheDocument()
    expect(screen.queryByRole("list", { name: "Canary steps" })).not.toBeInTheDocument()
    expect(screen.queryByText(/% of traffic/)).not.toBeInTheDocument()
  })

  it("keeps what the rollout points at behind the setup tab", async () => {
    render(<RolloutDetailView client={makeClient()} />, { wrapper })

    await userEvent.click(await screen.findByRole("tab", { name: "Setup" }))
    expect(screen.getByText("6 of 8 stable replicas ready")).toBeInTheDocument()
    expect(screen.getByText("VirtualService")).toBeInTheDocument()
  })
})
