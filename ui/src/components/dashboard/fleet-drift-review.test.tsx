import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render as rtlRender, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import {
  DataState,
  DriftReason,
  FleetDriftClusterStatus,
  FleetSyncState,
  GetFleetDriftReviewResponse,
} from "@/gen/paprika/v1/api_pb"

import { fleetSay } from "./drift/fleet-model"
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

describe("fleetSay", () => {
  const say = (patch: Partial<GetFleetDriftReviewResponse>) =>
    fleetSay(new GetFleetDriftReviewResponse(patch))

  it("says when every cluster matches, and when none was seen", () => {
    expect(
      say({ totalApplicationsScanned: 9, totalClusters: 2, alignedClusters: 2 }),
    ).toBe("9 applications looked at. All 2 clusters match Git.")
    expect(say({ totalApplicationsScanned: 0 })).toBe(
      "0 applications looked at. No cluster was seen.",
    )
  })

  it("does not call a cluster that can't be read a match", () => {
    expect(
      say({ totalApplicationsScanned: 1, totalClusters: 1, unreachableClusters: 1 }),
    ).toBe("1 application looked at. Of 1 cluster, 1 can't be read.")
  })

  it("says when the look was cut short", () => {
    expect(
      say({
        totalApplicationsScanned: 200,
        truncated: true,
        totalClusters: 1,
        alignedClusters: 1,
      }),
    ).toContain("200 applications looked at, which is as many as one look takes.")
  })
})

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

    expect(
      await screen.findByText(
        "4 applications looked at. Of 3 clusters, 1 differs from Git, 1 can't be read and 1 matches.",
      ),
    ).toBeInTheDocument()
    const line = within(screen.getByRole("list", { name: "Clusters" }))
    expect(line.getAllByRole("button")).toHaveLength(3)
    expect(line.getByText("API unreachable")).toBeInTheDocument()

    // The first object is open: what it is, what differs, who looks after it, what is kept.
    expect(screen.getByRole("heading", { name: "checkout-service" })).toBeInTheDocument()
    expect(screen.getByText("50421")).toBeInTheDocument()
    expect(screen.getByText("v2.8.0")).toBeInTheDocument()
    expect(screen.getAllByText("1 to look at, 1 kept").length).toBeGreaterThan(0)
    expect(screen.getByText("HPA owns replicas")).toBeInTheDocument()
    expect(screen.getByText("#checkout")).toBeInTheDocument()
    const fields = within(screen.getByRole("table", { name: "Fields that differ from Git" }))
    expect(fields.getByRole("row", { name: /replicas.*Kept.*4 3/ })).toBeInTheDocument()
    expect(fields.getByRole("row", { name: /To look at.*200m 250m/ })).toBeInTheDocument()

    // The same change elsewhere is what is true now, not a history.
    expect(
      screen.getByRole("heading", { name: /The same change in several places/ }),
    ).toBeInTheDocument()
    expect(screen.getByText(/Temporal drift history is shown only when retained observations exist/i)).toBeInTheDocument()

    // Pressing a cluster keeps only its objects.
    await user.click(screen.getByRole("button", { name: /clu-d2.*API unreachable/i }))
    expect(screen.getByRole("heading", { name: "edge-gateway" })).toBeInTheDocument()
    expect(screen.getByText("Target cluster API unreachable.")).toBeInTheDocument()
    expect(screen.queryByText("50421")).not.toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Open its diff" }))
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
    expect(await screen.findByText("Nothing compares the clusters yet")).toBeInTheDocument()
    expect(screen.getByText("per-resource drift detail is not configured")).toBeInTheDocument()
    expect(screen.queryByRole("list", { name: "Clusters" })).not.toBeInTheDocument()
  })
})
