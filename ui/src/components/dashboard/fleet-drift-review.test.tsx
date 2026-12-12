import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render as rtlRender, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import {
  DataState,
  DriftReason,
  FleetDriftClusterStatus,
  FleetSyncState,
  GetFleetDriftReviewResponse,
} from "@/gen/paprika/v1/api_pb"

import {
  FleetDriftReview,
  type FleetDriftReviewClient,
} from "./fleet-drift-review"

function renderWithQuery(ui: React.ReactElement) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return rtlRender(
    <QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>
  )
}

function f21FixtureResponse(): GetFleetDriftReviewResponse {
  return new GetFleetDriftReviewResponse({
    state: DataState.OK,
    evaluatedAtUnixMs: BigInt(1762784100000),
    indexGeneration: BigInt(42),
    totalClusters: 3,
    alignedClusters: 1,
    driftedClusters: 1,
    unreachableClusters: 1,
    totalApplicationsScanned: 4,
    recurrenceNotice:
      "Cross-fleet recurrence groups identical differences observed in the current snapshot. Temporal drift history is shown only when retained observations exist.",
    clusters: [
      {
        clusterNamespace: "payments",
        clusterName: "clu-a1",
        clusterLabel: "clu-a1",
        status: FleetDriftClusterStatus.ALIGNED,
        totalApplications: 2,
      },
      {
        clusterNamespace: "payments",
        clusterName: "clu-d2",
        clusterLabel: "clu-d2",
        status: FleetDriftClusterStatus.UNREACHABLE,
        statusReason: "API unreachable",
        unreachableApplications: 1,
      },
      {
        clusterNamespace: "payments",
        clusterName: "clu-d3",
        clusterLabel: "clu-d3",
        status: FleetDriftClusterStatus.DRIFTED,
        totalApplications: 2,
        driftedApplications: 2,
      },
    ],
    resources: [
      {
        clusterNamespace: "payments",
        clusterName: "clu-d3",
        clusterLabel: "clu-d3",
        applicationNamespace: "payments",
        applicationName: "checkout",
        project: "payments",
        group: "apps",
        version: "v1",
        kind: "Deployment",
        resourceName: "checkout-service",
        resourceNamespace: "payments",
        resourceVersion: "50421",
        desiredRevision: "v2.8.0",
        syncState: FleetSyncState.OUT_OF_SYNC,
        detailState: DataState.OK,
        reason: DriftReason.FIELD_CHANGED,
        changedFieldCount: 2,
        actionableFieldCount: 1,
        ignoredFieldCount: 1,
        lastAppliedBy: "kube-controller-manager",
        fields: [
          {
            path: "/spec/replicas",
            desired: "4",
            live: "3",
            ignored: true,
            fieldManager: "kube-controller-manager",
          },
          {
            path: "/spec/template/spec/containers/0/resources/requests/cpu",
            desired: "200m",
            live: "250m",
            ignored: false,
            fieldManager: "paprika-controller",
          },
        ],
        existingIgnoreRules: [
          {
            group: "apps",
            kind: "Deployment",
            name: "checkout-service",
            namespace: "payments",
            jsonPointers: ["/spec/replicas"],
            reason: "HPA owns replicas",
          },
        ],
        owner: "platform",
        ownerLabel: "checkout",
        onCall: "#checkout",
      },
      {
        clusterNamespace: "payments",
        clusterName: "clu-d2",
        clusterLabel: "clu-d2",
        applicationNamespace: "payments",
        applicationName: "edge-gateway",
        project: "payments",
        kind: "Deployment",
        resourceName: "edge-gateway",
        resourceNamespace: "payments",
        syncState: FleetSyncState.UNKNOWN,
        detailState: DataState.NOT_AVAILABLE,
        unavailableReason: "Target cluster API unreachable.",
      },
    ],
    recurringDifferences: [
      {
        kind: "Deployment",
        fieldPath: "/spec/template/spec/containers/0/resources/requests/cpu",
        desired: "200m",
        live: "250m",
        ignored: false,
        occurrenceCount: 2,
        clusters: ["clu-d3"],
        applications: ["payments/checkout", "payments/orders"],
      },
    ],
  })
}

describe("FleetDriftReview", () => {
  it("renders cluster matrix, semantic field diffs, ownership, ignore context, and navigates to resource diff", async () => {
    const user = userEvent.setup()
    const onOpenApplication = vi.fn()
    const client: FleetDriftReviewClient = {
      getFleetDriftReview: vi.fn().mockResolvedValue(f21FixtureResponse()),
    }

    renderWithQuery(
      <FleetDriftReview client={client} onOpenApplication={onOpenApplication} />
    )

    expect(await screen.findByText("Cluster matrix (3)")).toBeInTheDocument()
    expect(screen.getByText(/Aligned 1 · Drifted 1 · Unknown 1/)).toBeInTheDocument()
    expect(screen.getByText("API unreachable")).toBeInTheDocument()

    // Selected resource inspector shows stable identity, semantic diff, ownership & ignore rules
    expect(screen.getByText("Deployment: checkout-service")).toBeInTheDocument()
    expect(screen.getByText("50421")).toBeInTheDocument()
    expect(screen.getByText("v2.8.0")).toBeInTheDocument()
    expect(screen.getByText("1 actionable · 1 ignored")).toBeInTheDocument()
    expect(screen.getByText("HPA owns replicas")).toBeInTheDocument()
    expect(screen.getByText("#checkout")).toBeInTheDocument()

    // Cross-fleet recurrence group & honesty notice
    expect(screen.getByText(/Cross-fleet recurring differences \(1\)/)).toBeInTheDocument()
    expect(screen.getByText(/Temporal drift history is shown only when retained observations exist/i)).toBeInTheDocument()

    // Clicking a cluster filters the resource list; clicking Open resource diff calls owner callback
    await user.click(screen.getByRole("button", { name: /clu-d2.*API unreachable/i }))
    expect(screen.getByText("Deployment: edge-gateway")).toBeInTheDocument()
    expect(screen.getByText("Target cluster API unreachable.")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: /Open resource diff/i }))
    expect(onOpenApplication).toHaveBeenCalledWith("payments", "edge-gateway")
  })

  it("renders not-configured state honestly without fabricating cluster or field counts", async () => {
    const client: FleetDriftReviewClient = {
      getFleetDriftReview: vi.fn().mockResolvedValue(
        new GetFleetDriftReviewResponse({
          state: DataState.NOT_CONFIGURED,
          unavailableReason: "per-resource drift detail is not configured",
        })
      ),
    }

    renderWithQuery(<FleetDriftReview client={client} />)
    expect(await screen.findByText("Drift detail collector is not configured")).toBeInTheDocument()
    expect(screen.getByText("per-resource drift detail is not configured")).toBeInTheDocument()
  })
})
