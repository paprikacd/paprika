import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render as rtlRender, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

const mockClient = vi.hoisted(() => ({
  getApplication: vi.fn(),
  queryApplications: vi.fn(),
  listReleases: vi.fn(),
  getResourceTreeDetailed: vi.fn(),
  getDataSources: vi.fn(),
  getApplicationOwnership: vi.fn(),
  getApplicationLifecycle: vi.fn(),
  getApplicationSyncWindows: vi.fn(),
  getApplicationPromotion: vi.fn(),
  getDeploymentPreflight: vi.fn(),
  getArtifactComposer: vi.fn(),
  getDeploymentExecutionJournal: vi.fn(),
  listRunbookChecklists: vi.fn(),
  getRunbookChecklist: vi.fn(),
  saveRunbookChecklist: vi.fn(),
  runChecklistDiagnosticRead: vi.fn(),
  reviewArtifactPublication: vi.fn(),
  publishVersionedArtifact: vi.fn(),
  approveApplicationPromotion: vi.fn(),
  retryApplicationPromotionVerification: vi.fn(),
  getReleaseRollbackPlan: vi.fn(),
  getRevisionInfo: vi.fn(),
  getResource: vi.fn(),
  syncApplication: vi.fn(),
  rollbackRelease: vi.fn(),
  approveGate: vi.fn(),
  rejectGate: vi.fn(),
  investigate: vi.fn(),
}))

const reportRequestOutcome = vi.hoisted(() => vi.fn())

const mockSearch = vi.hoisted(() => ({
  value: "namespace=payments&name=checkout-api",
}))

const mockCoverage = vi.hoisted(() => ({ dashboards: [] as unknown[], alerts: [] as unknown[] }))

vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(mockSearch.value),
}))

vi.mock("@/lib/insights-coverage", () => ({
  useApplicationDashboards: () => ({ data: mockCoverage.dashboards }),
  useApplicationAlerts: () => ({ data: mockCoverage.alerts }),
}))

vi.mock("@connectrpc/connect", () => ({
  Code: {NotFound: 5},
  createPromiseClient: vi.fn(() => mockClient),
}))

vi.mock("@/lib/transport", () => ({ createTransport: vi.fn(() => ({})) }))
vi.mock("@/gen/paprika/v1/api_connect", () => ({ PaprikaService: {} }))
vi.mock("@/lib/connection-context", () => ({
  useConnection: () => ({ reportRequestOutcome }),
}))
vi.mock("@/components/layout/console-header", () => ({
  usePublishConsoleScope: vi.fn(),
}))

vi.mock("@xyflow/react", () => ({
  ReactFlow: ({ children }: { children?: React.ReactNode }) => (
    <div data-testid="react-flow">{children}</div>
  ),
  Background: () => null,
  BackgroundVariant: { Lines: "lines" },
  Controls: () => null,
  Handle: () => null,
  Position: { Left: "left", Right: "right" },
}))

import { ApplicationSummary, DataClass, DataState, FleetConnectionState, FleetHealth, FleetSyncState, QueryApplicationsResponse } from "@/gen/paprika/v1/api_pb"

import ApplicationDetailPage from "./page"

const APPLICATION = {
  name: "checkout-api",
  namespace: "payments",
  project: "payments/core",
  phase: "Degraded",
  health: "Degraded",
  currentStage: "prod-eu-1",
  revision: "9f3a1c2",
  synced: false,
  outOfSync: 3,
  releaseRef: "r241",
  pipelineRef: "",
  templateRef: "",
  strategy: "canary",
  syncPolicy: "auto",
  source: { type: "helm", repoUrl: "github.com/acme/checkout-api", path: "deploy/chart" },
  stages: [],
  gates: [],
  conditions: [],
  analysisResults: [],
  healthChecks: [],
  resources: [],
  resourceHealth: [],
  parameters: {},
}

/** One `DataSourceStatus` per class, exactly as the contract promises. */
function sources(overrides: Partial<Record<number, number>> = {}) {
  const classes = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11]
  return classes.map((dataClass) => ({
    dataClass,
    state: overrides[dataClass] ?? DataState.NOT_CONFIGURED,
    provider: "",
    observedAtUnixMs: BigInt(0),
    stalenessBudgetMs: BigInt(0),
    unavailableReason: "",
    retentionLimit: 0,
    retentionWindowMs: BigInt(0),
  }))
}

function lifecyclePhases() {
  return [1, 2, 3, 4, 5, 6].map((phase) => ({
    phase,
    state: 5,
    startedAtUnixMs: BigInt(0),
    finishedAtUnixMs: BigInt(0),
    durationMs: BigInt(4000),
    detail: `phase ${phase} detail`,
    referenceKind: "",
  }))
}

function observedResponse() {
  return new QueryApplicationsResponse({applications: [new ApplicationSummary({
    identity: {namespace: "payments", name: "checkout-api"},
    health: FleetHealth.DEGRADED, sync: FleetSyncState.UNKNOWN,
    resourceCount: 4, sourceRevision: "abcdef1234",
    targets: [{stableId: "satellite:edge-eu:checkout-api", cluster: {namespace: "paprika-system", name: "edge-eu"}, clusterLabel: "edge-eu", health: FleetHealth.UNKNOWN, clusterConnection: FleetConnectionState.UNHEALTHY}],
  })]})
}

describe("ApplicationDetailPage", () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockSearch.value = "namespace=payments&name=checkout-api"
    mockCoverage.dashboards = []
    mockCoverage.alerts = []
    mockClient.getApplication.mockResolvedValue({ application: { ...APPLICATION } })
    mockClient.queryApplications.mockResolvedValue(new QueryApplicationsResponse())
    mockClient.listReleases.mockResolvedValue({ releases: [] })
    mockClient.getResourceTreeDetailed.mockResolvedValue({ nodes: [] })
    mockClient.getDataSources.mockResolvedValue({
      sources: sources(),
      indexGeneration: BigInt(4412),
    })
    mockClient.getApplicationOwnership.mockResolvedValue({ ownership: undefined })
    mockClient.getApplicationLifecycle.mockResolvedValue({ lifecycle: undefined })
    mockClient.getRevisionInfo.mockResolvedValue({ commit: undefined })
    mockClient.getResource.mockResolvedValue({})
    mockClient.syncApplication.mockResolvedValue({})
  })

  it("names the application, its health and its drift in words", async () => {
    render(<ApplicationDetailPage />)
    expect(
      await screen.findByRole("heading", { level: 1, name: "checkout-api" })
    ).toBeInTheDocument()
    expect(screen.getByText("Degraded")).toBeInTheDocument()
    expect(screen.getByText("3 out of sync")).toBeInTheDocument()
  })

  it("links the top covering Insights dashboard as Open metrics, with its variables", async () => {
    mockCoverage.dashboards = [{
      id: "service-overview", title: "Service overview", variables: { namespace: "payments", service: "checkout-api" },
      summaryWidgetId: "request-rate", specificity: 3,
    }]
    render(<ApplicationDetailPage />)
    const link = await screen.findByRole("link", { name: "Open metrics" })
    expect(link.getAttribute("href")).toContain("dashboard=service-overview")
    expect(link.getAttribute("href")).toContain("vars=")
  })

  it("keeps a pending gate's decision behind a disclosure that starts open", async () => {
    mockClient.getApplication.mockResolvedValue({
      application: {
        ...APPLICATION,
        gates: [
          {
            name: "manual-approval",
            status: "Pending",
            stage: "prod-eu-1",
            type: "Manual",
            message: "Waiting for the release manager",
          },
          {
            name: "policy-scan",
            status: "Approved",
            stage: "prod-eu-1",
            type: "Policy",
            message: "All checks passed",
          },
        ],
      },
    })
    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", { level: 1, name: "checkout-api" })

    const pending = screen.getByRole("button", { name: /manual-approval/ })
    const settled = screen.getByRole("button", { name: /policy-scan/ })
    expect(pending).toHaveAttribute("aria-expanded", "true")
    expect(settled).toHaveAttribute("aria-expanded", "false")

    await userEvent.click(settled)
    expect(settled).toHaveAttribute("aria-expanded", "true")

    const panel = document.getElementById(
      pending.getAttribute("aria-controls")!
    ) as HTMLElement
    await userEvent.click(within(panel).getByRole("button", { name: "Approve" }))
    await waitFor(() =>
      expect(mockClient.approveGate).toHaveBeenCalledWith({
        namespace: "payments",
        name: "checkout-api",
        gate: "manual-approval",
      })
    )
  })

  it("opens satellite-only applications as read-only observations with cluster placement health", async () => {
    mockClient.getApplication.mockRejectedValue({code: 5})
    mockClient.queryApplications.mockResolvedValue(observedResponse())
    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", {level: 1, name: "checkout-api"})
    expect(screen.getByText("Read-only observation")).toBeInTheDocument()
    expect(screen.getByText("edge-eu")).toBeInTheDocument()
    expect(screen.getByText("Disconnected")).toBeInTheDocument()
    expect(screen.getByText("abcdef1234")).toBeInTheDocument()
    expect(screen.queryByRole("button", {name: /^Sync/i})).not.toBeInTheDocument()
    expect(screen.queryByRole("tab")).not.toBeInTheDocument()
    expect(mockClient.getResourceTreeDetailed).not.toHaveBeenCalled()
    expect(mockClient.listReleases).not.toHaveBeenCalled()
    expect(reportRequestOutcome).toHaveBeenLastCalledWith(true)
  })

  it("keeps permission failures unavailable even when an indexed observation exists", async () => {
    mockClient.getApplication.mockRejectedValue({code: 7})
    mockClient.queryApplications.mockResolvedValue(observedResponse())
    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", {name: "Application unavailable"})
    expect(screen.queryByText("Read-only observation")).not.toBeInTheDocument()
  })

  it("shows merged cluster placements alongside a central application's controls", async () => {
    mockClient.queryApplications.mockResolvedValue(observedResponse())
    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", {name: "Cluster placements"})
    expect(screen.getByText("edge-eu")).toBeInTheDocument()
    expect(screen.queryByText("Read-only observation")).not.toBeInTheDocument()
    expect(mockClient.getResourceTreeDetailed).toHaveBeenCalled()
  })

  describe("OWNERSHIP is NOT_CONFIGURED", () => {
    it("omits the drilldown rail and the owner tags entirely", async () => {
      render(<ApplicationDetailPage />)
      await screen.findByRole("heading", { level: 1, name: "checkout-api" })

      expect(screen.queryByRole("heading", { name: /Drilldowns/i })).not.toBeInTheDocument()
      expect(screen.queryByText(/owner:/i)).not.toBeInTheDocument()
      expect(screen.queryByText(/on-call:/i)).not.toBeInTheDocument()
      expect(screen.queryByText(/tier:/i)).not.toBeInTheDocument()
    })

    it("does not even ask the server for ownership", async () => {
      render(<ApplicationDetailPage />)
      await screen.findByRole("heading", { level: 1, name: "checkout-api" })
      expect(mockClient.getApplicationOwnership).not.toHaveBeenCalled()
    })
  })

  describe("OWNERSHIP is OK", () => {
    beforeEach(() => {
      mockClient.getDataSources.mockResolvedValue({
        sources: sources({ [DataClass.OWNERSHIP]: DataState.OK }),
        indexGeneration: BigInt(4412),
      })
      mockClient.getApplicationOwnership.mockResolvedValue({
        ownership: {
          state: DataState.OK,
          owner: "payments-core",
          ownerLabel: "payments-core",
          onCall: "@rmoreau",
          tier: 1,
          escalationUrl: "",
          source: "appproject",
          links: [
            { kind: 1, label: "Grafana — service overview", url: "https://grafana.example/d/1" },
            { kind: 2, label: "Logs — Loki", url: "https://loki.example/app" },
          ],
        },
      })
    })

    it("draws the rail with the links the server resolved", async () => {
      render(<ApplicationDetailPage />)
      expect(
        await screen.findByRole("heading", { name: /Drilldowns/i })
      ).toBeInTheDocument()
      expect(
        await screen.findByRole("link", { name: /Grafana — service overview/ })
      ).toHaveAttribute("href", "https://grafana.example/d/1")
      expect(screen.getByRole("link", { name: /Logs — Loki/ })).toBeInTheDocument()
    })

    it("tags the header with owner, on-call and tier", async () => {
      render(<ApplicationDetailPage />)
      await screen.findByRole("heading", { level: 1, name: "checkout-api" })
      expect(await screen.findByText("owner: payments-core")).toBeInTheDocument()
      expect(screen.getByText("on-call: @rmoreau")).toBeInTheDocument()
      expect(screen.getByText("tier: 1")).toBeInTheDocument()
    })
  })

  describe("LIFECYCLE gating", () => {
    it("omits the delivery timeline when the class is NOT_CONFIGURED", async () => {
      render(<ApplicationDetailPage />)
      await screen.findByRole("heading", { level: 1, name: "checkout-api" })
      expect(
        screen.queryByRole("heading", { name: /Delivery timeline/i })
      ).not.toBeInTheDocument()
      expect(mockClient.getApplicationLifecycle).not.toHaveBeenCalled()
    })

    it("draws all six phases when the class is OK", async () => {
      mockClient.getDataSources.mockResolvedValue({
        sources: sources({ [DataClass.LIFECYCLE]: DataState.OK }),
        indexGeneration: BigInt(4412),
      })
      mockClient.getApplicationLifecycle.mockResolvedValue({
        lifecycle: { phases: lifecyclePhases(), observedAtUnixMs: BigInt(0) },
      })

      render(<ApplicationDetailPage />)
      const heading = await screen.findByRole("heading", { name: /Delivery timeline/i })
      const board = within(heading.closest("section")!)
      for (const label of ["Source", "Build", "Test", "Render", "Deploy", "Verify"]) {
        expect(await board.findByText(label)).toBeInTheDocument()
      }
      expect(board.getAllByRole("listitem")).toHaveLength(6)
    })

    it("greys the board with the reason and no figures when NOT_AVAILABLE", async () => {
      mockClient.getDataSources.mockResolvedValue({
        sources: sources({ [DataClass.LIFECYCLE]: DataState.NOT_AVAILABLE }).map((s) =>
          s.dataClass === DataClass.LIFECYCLE
            ? { ...s, unavailableReason: "pipeline history is not retained" }
            : s
        ),
        indexGeneration: BigInt(4412),
      })

      render(<ApplicationDetailPage />)
      const heading = await screen.findByRole("heading", { name: /Delivery timeline/i })
      const board = within(heading.closest("section")!)
      expect(board.getByText("pipeline history is not retained")).toBeInTheDocument()
      // Greyed with a reason — and not one phase cell, let alone a zeroed one.
      expect(board.queryAllByRole("listitem")).toHaveLength(0)
      expect(board.queryByText("Source")).not.toBeInTheDocument()
      expect(mockClient.getApplicationLifecycle).not.toHaveBeenCalled()
    })
  })

  it("draws no state-carrying board at all when the capability probe fails", async () => {
    mockClient.getDataSources.mockRejectedValue(new Error("unimplemented"))

    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", { level: 1, name: "checkout-api" })

    expect(
      screen.queryByRole("heading", { name: /Delivery timeline/i })
    ).not.toBeInTheDocument()
    expect(screen.queryByRole("heading", { name: /Drilldowns/i })).not.toBeInTheDocument()
  })

  it("shows a stale age badge rather than presenting old figures as current", async () => {
    mockClient.getDataSources.mockResolvedValue({
      sources: sources({ [DataClass.LIFECYCLE]: DataState.STALE }).map((s) =>
        s.dataClass === DataClass.LIFECYCLE
          ? { ...s, observedAtUnixMs: BigInt(Date.now() - 20 * 60_000) }
          : s
      ),
      indexGeneration: BigInt(4412),
    })
    mockClient.getApplicationLifecycle.mockResolvedValue({
      lifecycle: { phases: lifecyclePhases(), observedAtUnixMs: BigInt(0) },
    })

    render(<ApplicationDetailPage />)
    expect(await screen.findByText(/stale · 20m ago/)).toBeInTheDocument()
  })

  it("moves between sub-tabs and shows the release history behind Releases", async () => {
    const user = userEvent.setup()
    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", { level: 1, name: "checkout-api" })

    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute(
      "aria-selected",
      "true"
    )
    await user.click(screen.getByRole("tab", { name: "Releases" }))

    expect(screen.getByRole("tab", { name: "Releases" })).toHaveAttribute(
      "aria-selected",
      "true"
    )
    expect(
      await screen.findByRole("heading", { name: /Release history/i })
    ).toBeInTheDocument()
  })

  it("switches the resource board between graph and tree", async () => {
    const user = userEvent.setup()
    mockClient.getResourceTreeDetailed.mockResolvedValue({
      nodes: [
        {
          kind: "Deployment",
          name: "checkout-api",
          namespace: "payments",
          syncStatus: "OutOfSync",
          health: "Degraded",
          healthMessage: "",
          parentKind: "",
          parentName: "",
          managed: true,
          ready: 1,
          total: 3,
        },
      ],
    })

    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", { level: 1, name: "checkout-api" })

    await user.click(screen.getByRole("button", { name: "Tree" }))
    expect(await screen.findByRole("treegrid", { name: "Resource tree" })).toBeInTheDocument()
    expect(screen.getByTestId("row-Deployment-checkout-api")).toHaveTextContent("1/3 ready")
  })

  it("opens the inspector on the resource a ?resource= link names", async () => {
    mockSearch.value =
      "namespace=payments&name=checkout-api&resource=Deployment%2Fcheckout-api"
    mockClient.getResourceTreeDetailed.mockResolvedValue({
      nodes: [
        {
          kind: "Deployment",
          name: "checkout-api",
          namespace: "payments",
          syncStatus: "OutOfSync",
          health: "Degraded",
          healthMessage: "0/3 replicas ready",
          parentKind: "",
          parentName: "",
          managed: true,
        },
      ],
    })

    render(<ApplicationDetailPage />)

    expect(
      await screen.findByRole("dialog", { name: /checkout-api/i })
    ).toBeInTheDocument()
  })

  it("leaves the inspector closed when ?resource= names nothing the tree holds", async () => {
    mockSearch.value = "namespace=payments&name=checkout-api&resource=Pod%2Fgone"
    mockClient.getResourceTreeDetailed.mockResolvedValue({ nodes: [] })

    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", { level: 1, name: "checkout-api" })

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
  })

  it("asks the server to sync and reports the outcome", async () => {
    const user = userEvent.setup()
    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", { level: 1, name: "checkout-api" })

    await user.click(screen.getByRole("button", { name: "Sync now" }))

    await waitFor(() =>
      expect(mockClient.syncApplication).toHaveBeenCalledWith({
        namespace: "payments",
        name: "checkout-api",
      })
    )
    expect(await screen.findByText("Sync accepted.")).toBeInTheDocument()
  })

  it("refreshes when focus returns, without opening an EventSource", async () => {
    const original = globalThis.EventSource
    globalThis.EventSource = vi.fn() as unknown as typeof globalThis.EventSource
    try {
      render(<ApplicationDetailPage />)
      await screen.findByRole("heading", { level: 1, name: "checkout-api" })
      expect(mockClient.getApplication).toHaveBeenCalledTimes(1)

      window.dispatchEvent(new Event("focus"))

      await waitFor(() => expect(mockClient.getApplication).toHaveBeenCalledTimes(2))
      expect(globalThis.EventSource).not.toHaveBeenCalled()
    } finally {
      globalThis.EventSource = original
    }
  })

  it("opens the Policy sync-window inspector from ?tab=policy and the Window blocked header badge", async () => {
    const user = userEvent.setup()
    mockClient.getApplication.mockResolvedValue({
      application: {
        ...APPLICATION,
        conditions: [
          {
            type: "SyncWindow",
            status: "False",
            reason: "Blocked",
            message: "blocked by window 15 14 * * * until 2026-11-11T03:45:00Z",
            lastTransitionTime: "2026-11-11T03:15:00Z",
          },
        ],
      },
    })
    mockClient.getApplicationSyncWindows.mockResolvedValue({
      namespace: "payments",
      name: "checkout-api",
      stage: "prod-eu-1",
      availableStages: ["prod-eu-1"],
      effectiveTimezone: "UTC",
      evaluatedAtUnixMs: BigInt(Date.parse("2026-11-11T03:25:00Z")),
      horizonStartUnixMs: BigInt(Date.parse("2026-11-11T03:25:00Z")),
      horizonEndUnixMs: BigInt(Date.parse("2026-11-11T05:00:00Z")),
      valid: true,
      validationErrors: [],
      current: {
        allowed: false,
        code: "BLOCKED_ACTIVE_BLOCK",
        reason: "Blocked by block rule #1 (15 14 * * *) until 03:45 UTC.",
        nextTransitionUnixMs: BigInt(Date.parse("2026-11-11T03:45:00Z")),
        activeRuleIndexes: [0],
        blockingRuleIndexes: [0],
        allowingRuleIndexes: [],
      },
      rules: [],
      transitions: [],
      intervals: [
        {
          startUnixMs: BigInt(Date.parse("2026-11-11T03:25:00Z")),
          endUnixMs: BigInt(Date.parse("2026-11-11T05:00:00Z")),
          allowed: false,
          code: "BLOCKED_ACTIVE_BLOCK",
          reason: "Blocked by block rule #1 (15 14 * * *) until 03:45 UTC.",
          activeRuleIndexes: [0],
          blockingRuleIndexes: [0],
          allowingRuleIndexes: [],
          containsEvaluatedAt: true,
        },
      ],
      combinedBlocks: [],
      eligibilityNotice: "Window eligibility does not indicate release readiness.",
      manualOverrideNotice: "Manual sync requires authorized action.",
      truncated: false,
      syncPolicy: "Auto",
    })

    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", { level: 1, name: "checkout-api" })

    const badge = screen.getByRole("button", { name: "Window blocked" })
    await user.click(badge)

    expect(await screen.findByRole("heading", { name: "Sync windows" })).toBeInTheDocument()
    expect(await screen.findByText("Blocked by window rules")).toBeInTheDocument()
  })

  it("opens non-mutating rollback review from Releases and binds execution to the reviewed snapshot", async () => {
    const user = userEvent.setup()
    mockClient.listReleases.mockResolvedValue({
      releases: [
        {
          name: "rel-281",
          namespace: "payments",
          application: "checkout-api",
          phase: "Complete",
          pipeline: "checkout-cd",
          target: "production",
          createdAt: BigInt(1700000100),
          policyResults: [],
        },
      ],
    })
    mockClient.getReleaseRollbackPlan.mockResolvedValue({
      applicationName: "checkout-api",
      planVersion: "rbp-042a1b2c3d4e",
      observedAtUnixMs: BigInt(1700000200000),
      eligible: true,
      selectionMode: "controller-selected",
      currentRelease: {
        namespace: "payments",
        name: "rel-281",
        uid: "uid-rel-281",
        phase: "Complete",
        revision: "v2.8.1",
        snapshotName: "snap-281",
        snapshotRetained: true,
      },
      restoreSnapshot: {
        namespace: "payments",
        name: "rel-280",
        uid: "uid-rel-280",
        phase: "Complete",
        revision: "v2.8.0",
        snapshotName: "snap-280",
        snapshotUid: "uid-snap-280",
        snapshotHash: "sha256:45b2d1209999",
        snapshotRetained: true,
      },
      target: {
        stageName: "production",
        stageUid: "uid-stage-prod",
        ring: 2,
        clusterName: "mel-prod",
        clusterMode: "direct",
        targetConfigHash: "sha256:targethash1234",
        stageAvailable: true,
      },
      changes: [
        {
          apiVersion: "apps/v1",
          kind: "Deployment",
          namespace: "payments",
          name: "checkout-api",
          changeKind: "modify",
          fieldSummary: "Image",
          beforeSummary: "8ac4..91bf",
          afterSummary: "45b2..d120",
          summary: "Image changes",
          changedPaths: ["spec.template.spec.containers"],
        },
      ],
      blockers: [],
      candidates: [],
      scopeNotice: "Resource rollback only.",
      syncBehaviorNotice: "Auto sync may re-apply Git state.",
    })
    mockClient.rollbackRelease.mockResolvedValue({
      currentReleaseName: "rel-281",
      currentReleaseUid: "uid-rel-281",
      restoreReleaseName: "rel-280",
      restoreReleaseUid: "uid-rel-280",
      snapshotName: "snap-280",
      snapshotHash: "sha256:45b2d1209999",
      planVersion: "rbp-042a1b2c3d4e",
    })

    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", { level: 1, name: "checkout-api" })

    await user.click(screen.getByRole("tab", { name: "Releases" }))
    await user.click(await screen.findByRole("button", { name: /Review rollback for rel-281/i }))

    expect(mockClient.getReleaseRollbackPlan).toHaveBeenCalledWith({
      namespace: "payments",
      name: "rel-281",
      restoreReleaseName: "",
    })
    expect(mockClient.rollbackRelease).not.toHaveBeenCalled()
    expect(await screen.findByText(/v2\.8\.0 · rel-280 · snap-280/)).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Execute rollback" }))
    await waitFor(() =>
      expect(mockClient.rollbackRelease).toHaveBeenCalledWith({
        namespace: "payments",
        name: "rel-281",
        expectedCurrentReleaseUid: "uid-rel-281",
        restoreReleaseName: "rel-280",
        expectedRestoreReleaseUid: "uid-rel-280",
        expectedSnapshotName: "snap-280",
        expectedSnapshotUid: "uid-snap-280",
        expectedSnapshotHash: "sha256:45b2d1209999",
        expectedTargetConfigHash: "sha256:targethash1234",
        expectedPlanVersion: "rbp-042a1b2c3d4e",
      })
    )
    expect(await screen.findByText(/Bound rollback requested/i)).toBeInTheDocument()
  })

  it("opens the candidate promotion workbench from the PromotionReady header badge", async () => {
    const user = userEvent.setup()
    mockClient.getApplication.mockResolvedValue({
      application: {
        ...APPLICATION,
        conditions: [
          {
            type: "PromotionReady",
            status: "False",
            reason: "PromotionAwaitingApproval",
            message: "Candidate rel-281 requires explicit approval.",
          },
        ],
      },
    })
    mockClient.getApplicationPromotion.mockResolvedValue({
      namespace: "payments",
      name: "checkout-api",
      applicationUid: "uid-app-checkout",
      generation: BigInt(5),
      observedGeneration: BigInt(5),
      resourceVersion: "4201",
      syncPolicy: "Manual",
      configured: true,
      state: 5, // APPROVAL_REQUIRED
      stateLabel: "Approval required",
      blockedReason: "PromotionAwaitingApproval",
      blockedMessage: "Candidate rel-281 requires explicit approval.",
      evidenceObservedAtUnixMs: BigInt(1794367500000),
      routeLabel: "checkout-staging → prod-eu-1",
      targetStage: "prod-eu-1",
      targetCluster: "mel-prod",
      desiredTargetConfigHash: "a".repeat(64),
      acceptedMatchesDesiredConfig: true,
      acceptedDeployment: {
        releaseName: "r241",
        releaseUid: "uid-r241",
        revision: "9f3a1c2",
        configHash: "a".repeat(64),
        targetStage: "prod-eu-1",
        targetCluster: "mel-prod",
        deployed: true,
      },
      candidate: {
        sourceApplicationNamespace: "payments",
        sourceApplicationName: "checkout-staging",
        sourceApplicationUid: "uid-staging",
        sourceReleaseName: "rel-281",
        sourceReleaseUid: "uid-rel-281",
        revision: "v2.8.1",
        phase: "AwaitingApproval",
        verificationConfigHash: "a".repeat(64),
        desiredConfigHash: "a".repeat(64),
        configMatchesDesired: true,
        attemptsUsed: 0,
        attemptsLimit: 32,
      },
      checks: [
        {
          code: "PROMOTION_VERIFICATION",
          label: "Promotion verification",
          scope: "checkout-staging → prod-eu-1",
          status: "passed",
          detail: "Verification passed.",
        },
      ],
      canApprove: true,
      approveDisabledReason: "",
      canRetryVerification: false,
      retryDisabledReason: "",
      productionStatusNotice: "prod-eu-1 remains on 9f3a1c2 (r241).",
      governanceNotice: "Generic stage ApproveGate is separate.",
    })

    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", { level: 1, name: "checkout-api" })

    await user.click(screen.getByRole("button", { name: "Approval required" }))
    expect(mockClient.getApplicationPromotion).toHaveBeenCalledWith({
      namespace: "payments",
      name: "checkout-api",
    })
    expect(await screen.findByText("Review promotion · checkout-api")).toBeInTheDocument()
    expect(screen.getByText(/prod-eu-1 remains on 9f3a1c2 \(r241\)/i)).toBeInTheDocument()
  })
})

function render(ui: React.ReactElement) {
 const client = new QueryClient({defaultOptions:{queries:{retry:false}}})
 return rtlRender(ui, {wrapper: ({children}) => <QueryClientProvider client={client}>{children}</QueryClientProvider>})
}
