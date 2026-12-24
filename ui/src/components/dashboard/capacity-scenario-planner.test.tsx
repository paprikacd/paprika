import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { fireEvent, render, screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import {
  CapacityScenarioPlanner,
  type CapacityScenarioClient,
} from "@/components/dashboard/capacity-scenario-planner"
import {
  CapacityDemandStatistic,
  CapacityHistoryState,
  CapacityResourceKind,
  DataState,
  GetClusterCapacityScenariosResponse,
} from "@/gen/paprika/v1/api_pb"

function canonicalResponse() {
  return new GetClusterCapacityScenariosResponse({
    state: DataState.OK,
    scopeLabel: "production/mel-prod",
    namespace: "production",
    clusterName: "mel-prod",
    resource: CapacityResourceKind.CPU,
    unitLabel: "vCPU",
    reservePercent: 20,
    assumedGrowthPerWeek: 5,
    horizonWeeks: 8,
    aggregateDemand: 60,
    aggregateDemandValid: true,
    live: {
      allocatable: 100,
      allocatableAvailable: true,
      requested: 72,
      requestedAvailable: true,
      currentUsed: 58,
      currentUsedAvailable: true,
      usageProvider: "metrics-server",
    },
    history: {
      statistic: CapacityDemandStatistic.AGGREGATE_P95,
      population: "cluster production/mel-prod (10 nodes)",
      historyIntervalLabel: "7d",
      cadenceSeconds: 300,
      validSampleCount: 2016,
      totalSampleCount: 2016,
      expectedSampleCount: 2016,
      coveragePercent: 100,
      state: CapacityHistoryState.SUFFICIENT,
    },
    scenarios: [
      {
        id: "baseline",
        label: "Baseline",
        isBaseline: true,
        addedCapacity: 0,
        allocatable: 100,
        reservePercent: 20,
        reserveCapacity: 20,
        usableCapacity: 80,
        aggregateDemand: 60,
        aggregateDemandValid: true,
        projectionEnabled: true,
        crossingWeeks: 4.0,
        crossingAvailable: true,
        intersectionLabel: "80 vCPU at 4.0 weeks",
      },
      {
        id: "add-20",
        label: "Add 20 vCPU",
        isBaseline: false,
        addedCapacity: 20,
        allocatable: 120,
        reservePercent: 20,
        reserveCapacity: 24,
        usableCapacity: 96,
        aggregateDemand: 60,
        aggregateDemandValid: true,
        projectionEnabled: true,
        crossingWeeks: 7.2,
        crossingAvailable: true,
        intersectionLabel: "96 vCPU at 7.2 weeks",
      },
    ],
    assumptionNotice:
      "Scenario intersections use declared linear growth assumptions against aggregate historical demand, not forecasts.",
    schedulabilityNotice:
      "Aggregate headroom does not prove pod schedulability; node fragmentation, taints, affinity, and pod disruption constraints remain separate.",
    hpaNotice:
      "Horizontal Pod Autoscaler (HPA) behavior depends on pod readiness, missing-metric handling, and stabilization windows; no provisioning or scaling writes occur.",
  })
}

function renderPlanner(client: CapacityScenarioClient) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <CapacityScenarioPlanner
        namespace="production"
        clusterName="mel-prod"
        client={client}
      />
    </QueryClientProvider>
  )
}

describe("CapacityScenarioPlanner", () => {
  it("renders canonical F18 numbers, explicit history metadata, and interactive scenario comparison", async () => {
    const mockGet = vi.fn<CapacityScenarioClient["getClusterCapacityScenarios"]>(
      async () => canonicalResponse()
    )
    renderPlanner({ getClusterCapacityScenarios: mockGet })

    expect(
      (await screen.findAllByText("80 vCPU at 4.0 weeks")).length
    ).toBeGreaterThanOrEqual(1)
    expect(
      screen.getAllByText("96 vCPU at 7.2 weeks").length
    ).toBeGreaterThanOrEqual(1)

    // It opens on what the cluster has, and says it as arithmetic on an assumption.
    expect(screen.getByText("4.0 weeks")).toBeInTheDocument()
    expect(screen.getByText("Demand is 60 vCPU. If it grows by 5 a week, it reaches the 80 vCPU that can be used in 4.0 weeks.")).toBeInTheDocument()
    fireEvent.click(within(screen.getByRole("group", { name: "Capacity" })).getByRole("button", { name: "Add 20 vCPU" }))
    expect(screen.getByText("7.2 weeks")).toBeInTheDocument()

    // Every input is one step away: live quantities kept separate, the history
    // contract, and the notices.
    fireEvent.click(screen.getByRole("button", { name: "How we work it out" }))
    const fact = (name: string) => screen.getByText(name, { selector: "dt" }).nextElementSibling
    expect(fact("Can hand out")).toHaveTextContent("100 vCPU")
    expect(fact("Reserved by pods")).toHaveTextContent("72 vCPU")
    expect(fact("In use")).toHaveTextContent("58 vCPU, from metrics-server")
    expect(fact("Statistic")).toHaveTextContent("p95 of the whole cluster over time")
    expect(fact("Of")).toHaveTextContent("cluster production/mel-prod (10 nodes)")
    expect(fact("Over")).toHaveTextContent("7d")
    expect(fact("One reading every")).toHaveTextContent("300 s")
    expect(fact("Readings kept")).toHaveTextContent("2016 of 2016, 100.0%")
    expect(screen.getByText(/not forecasts/i)).toBeInTheDocument()
    expect(screen.getByText(/node fragmentation/i)).toBeInTheDocument()
    expect(screen.getByText(/no provisioning or scaling writes occur/i)).toBeInTheDocument()

    // Pure in-tree SVG plot rendered with accessible label
    expect(
      screen.getByRole("img", {
        name: /Capacity scenario comparison plot in vCPU/,
      })
    ).toBeInTheDocument()

    // Interactive read-only Compare scenario form updates query parameters
    fireEvent.click(screen.getByRole("button", { name: "Try other numbers" }))
    const form = screen.getByRole("form", {
      name: /Compare capacity scenario assumptions/i,
    })
    fireEvent.change(within(form).getByLabelText(/Reserve/i), {
      target: { value: "25" },
    })
    fireEvent.change(within(form).getByLabelText(/Add capacity/i), {
      target: { value: "40" },
    })
    fireEvent.click(within(form).getByRole("button", { name: "Apply" }))

    await vi.waitFor(() => {
      expect(mockGet).toHaveBeenCalledTimes(2)
    })
    const secondReq = mockGet.mock.calls[1][0]
    expect(secondReq.reservePercent).toBe(25)
    expect(secondReq.scenarios?.[0]?.addedCapacity).toBe(40)
  })

  it("retains live capacity and recalculated reserve while disabling projections on missing history", async () => {
    const missingHistory = new GetClusterCapacityScenariosResponse({
      ...canonicalResponse(),
      aggregateDemand: 0,
      aggregateDemandValid: false,
      history: {
        statistic: CapacityDemandStatistic.AGGREGATE_P95,
        population: "cluster production/mel-prod (10 nodes)",
        historyIntervalLabel: "7d",
        cadenceSeconds: 300,
        validSampleCount: 0,
        totalSampleCount: 1,
        expectedSampleCount: 2016,
        coveragePercent: 0,
        state: CapacityHistoryState.MISSING,
        unavailableReason:
          "No historical aggregate usage observations are retained for this window; projections are disabled without filling missing values with zero.",
      },
      scenarios: [
        {
          id: "baseline",
          label: "Baseline",
          isBaseline: true,
          allocatable: 100,
          reservePercent: 20,
          reserveCapacity: 20,
          usableCapacity: 80,
          aggregateDemand: 0,
          aggregateDemandValid: false,
          projectionEnabled: false,
          crossingAvailable: false,
          intersectionLabel: "Disabled (insufficient history)",
        },
        {
          id: "add-20",
          label: "Add 20 vCPU",
          isBaseline: false,
          addedCapacity: 20,
          allocatable: 120,
          reservePercent: 20,
          reserveCapacity: 24,
          usableCapacity: 96,
          aggregateDemand: 0,
          aggregateDemandValid: false,
          projectionEnabled: false,
          crossingAvailable: false,
          intersectionLabel: "Disabled (insufficient history)",
        },
      ],
    })

    renderPlanner({
      getClusterCapacityScenarios: vi.fn().mockResolvedValue(missingHistory),
    })

    expect(await screen.findByText(/without filling missing values with zero/i)).toBeInTheDocument()
    expect(screen.getByText("Not known", { selector: "p" })).toBeInTheDocument()
    expect(screen.queryByText(/weeks$/, { selector: "p.font-cond" })).toBeNull()
    // What it has now, and what of it may be used, stay visible.
    const table = within(screen.getByRole("table", { name: "Capacity scenarios comparison" }))
    expect(table.getByRole("row", { name: /What it has/ })).toHaveTextContent("80 vCPU")
    expect(table.getByRole("row", { name: /Add 20 vCPU/ })).toHaveTextContent("96 vCPU")
  })
})
