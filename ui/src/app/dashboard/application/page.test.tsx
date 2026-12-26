import { Code, ConnectError } from "@connectrpc/connect"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render as rtlRender, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { AccessRefusal } from "@/gen/paprika/v1/api_pb"

const mockClient = vi.hoisted(() => ({
  getApplication: vi.fn(),
  getMyAccess: vi.fn(),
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

vi.mock("@connectrpc/connect", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@connectrpc/connect")>()),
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

/** The page names itself while it loads, so wait for what loading brings. */
async function findApplication() {
  await screen.findByRole("tab", { name: "Overview" })
  return screen.getByRole("heading", { level: 1, name: "checkout-api" })
}

/** Sections stand in groups: open the group, then press the section. */
async function openTab(user: ReturnType<typeof userEvent.setup>, group: string, tab: string) {
  await user.click(screen.getByRole("button", { name: new RegExp(`^${group}, `) }))
  await user.click(screen.getByRole("tab", { name: tab }))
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
      await findApplication()
    ).toBeInTheDocument()
    expect(screen.getByText("Degraded. 3 objects differ from Git. On prod-eu-1.")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "3 differ from Git" }).getAttribute("href")).toMatch(
      /^\/dashboard\/diff\/?\?namespace=payments&name=checkout-api$/
    )
  })

  it("links the top covering Insights dashboard as Metrics, with its variables", async () => {
    mockCoverage.dashboards = [{
      id: "service-overview", title: "Service overview", variables: { namespace: "payments", service: "checkout-api" },
      summaryWidgetId: "request-rate", specificity: 3,
    }]
    render(<ApplicationDetailPage />)
    const link = await screen.findByRole("link", { name: "Metrics" })
    expect(link.getAttribute("href")).toContain("dashboard=service-overview")
    expect(link.getAttribute("href")).toContain("vars=")
  })

  it("puts a pending gate's decision in front and keeps the settled ones readable", async () => {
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
    await findApplication()

    expect(screen.getByRole("button", { name: "Needs you 2" })).toHaveAttribute("aria-pressed", "true")
    expect(screen.getByText("manual-approval waits for you")).toBeInTheDocument()
    expect(screen.getByText(/Waiting for the release manager/)).toBeInTheDocument()

    const settled = screen.getByRole("heading", { name: "Already answered" }).parentElement!
    expect(within(settled).getByText("policy-scan")).toBeInTheDocument()
    expect(within(settled).getByText("Approved")).toBeInTheDocument()
    expect(within(settled).getByText(/All checks passed/)).toBeInTheDocument()
    expect(screen.getAllByRole("button", { name: "Reject" })).toHaveLength(1)

    await userEvent.click(screen.getByRole("button", { name: "Approve" }))
    await waitFor(() =>
      expect(mockClient.approveGate).toHaveBeenCalledWith({
        namespace: "payments",
        name: "checkout-api",
        gate: "manual-approval",
      })
    )
  })

  it("leaves a gate to its approvers when roles don't let the reader decide", async () => {
    const reason = "You're a Deployer on application payments/checkout-api. Approving or rejecting a gate needs Approver."
    mockClient.getMyAccess.mockResolvedValue({ mode: "enforce", permissions: [{ permission: "gates.approve", allowed: false, reason }] })
    mockClient.getApplication.mockResolvedValue({
      application: { ...APPLICATION, gates: [{ name: "go-live", status: "Pending", stage: "prod-eu-1", type: "Manual", message: "" }] },
    })
    render(<ApplicationDetailPage />)
    expect(await screen.findByText("go-live waits for an approver")).toBeVisible()
    await userEvent.click(screen.getByRole("button", { name: "Approve" }))
    expect(screen.getByRole("tooltip")).toHaveTextContent(reason)
    expect(mockClient.approveGate).not.toHaveBeenCalled()
    expect(screen.getByRole("button", { name: "Sync now" })).not.toHaveAttribute("aria-disabled")
  })

  it("says which role someone lacks when the application is refused", async () => {
    const reason = "You have no role yet. Seeing an application needs Viewer. Ask whoever runs this Paprika."
    mockClient.getApplication.mockRejectedValue(new ConnectError(reason, Code.PermissionDenied, undefined, [new AccessRefusal({ role: "viewer" })]))
    render(<ApplicationDetailPage />)
    expect(await screen.findByText(reason)).toBeVisible()
  })

  it("opens satellite-only applications as read-only observations with cluster placement health", async () => {
    mockClient.getApplication.mockRejectedValue({code: 5})
    mockClient.queryApplications.mockResolvedValue(observedResponse())
    render(<ApplicationDetailPage />)
    expect(await screen.findByText(/Read-only observation/)).toBeInTheDocument()
    expect(screen.getByRole("heading", {level: 1, name: "checkout-api"})).toBeInTheDocument()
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
    expect(screen.queryByText(/Read-only observation/)).not.toBeInTheDocument()
  })

  it("shows merged cluster placements alongside a central application's controls", async () => {
    mockClient.queryApplications.mockResolvedValue(observedResponse())
    render(<ApplicationDetailPage />)
    await screen.findByRole("heading", {name: "Where it runs"})
    expect(screen.getByText("edge-eu")).toBeInTheDocument()
    expect(screen.queryByText(/Read-only observation/)).not.toBeInTheDocument()
    expect(mockClient.getResourceTreeDetailed).toHaveBeenCalled()
  })

  describe("OWNERSHIP is NOT_CONFIGURED", () => {
    it("omits the links and the owner entirely", async () => {
      render(<ApplicationDetailPage />)
      await findApplication()

      expect(screen.queryByRole("heading", { name: "Links" })).not.toBeInTheDocument()
      await userEvent.click(screen.getByRole("button", { name: "About it" }))
      expect(screen.queryByText("Team")).not.toBeInTheDocument()
      expect(screen.queryByText("On call")).not.toBeInTheDocument()
      expect(screen.queryByText("Tier")).not.toBeInTheDocument()
    })

    it("does not even ask the server for ownership", async () => {
      render(<ApplicationDetailPage />)
      await findApplication()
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

    it("shows the links the server resolved", async () => {
      render(<ApplicationDetailPage />)
      expect(
        await screen.findByRole("heading", { name: "Links" })
      ).toBeInTheDocument()
      expect(
        await screen.findByRole("link", { name: /Grafana — service overview/ })
      ).toHaveAttribute("href", "https://grafana.example/d/1")
      expect(screen.getByRole("link", { name: /Logs — Loki/ })).toBeInTheDocument()
    })

    it("names owner, on-call and tier", async () => {
      render(<ApplicationDetailPage />)
      await findApplication()
      expect(await screen.findByText(/payments-core, tier 1, on prod-eu-1\./)).toBeInTheDocument()
      await userEvent.click(screen.getByRole("button", { name: "About it" }))
      const fact = (label: string) => screen.getByText(label).nextSibling
      expect(fact("Team")).toHaveTextContent("payments-core")
      expect(fact("On call")).toHaveTextContent("@rmoreau")
      expect(fact("Tier")).toHaveTextContent("1")
    })
  })

  describe("LIFECYCLE gating", () => {
    it("omits the journey when the class is NOT_CONFIGURED", async () => {
      render(<ApplicationDetailPage />)
      await findApplication()
      expect(
        screen.queryByRole("heading", { name: "The way to r241" })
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
      const heading = await screen.findByRole("heading", { name: "The way to r241" })
      const board = within(heading.closest("section")!)
      for (const label of ["Source", "Build", "Test", "Render", "Deploy", "Verify"]) {
        expect(await board.findByText(label)).toBeInTheDocument()
      }
      expect(board.getAllByRole("listitem")).toHaveLength(6)
    })

    it("makes the step that is running the live one and says so", async () => {
      mockClient.getDataSources.mockResolvedValue({
        sources: sources({ [DataClass.LIFECYCLE]: DataState.OK }),
        indexGeneration: BigInt(4412),
      })
      mockClient.getApplicationLifecycle.mockResolvedValue({
        lifecycle: {
          phases: lifecyclePhases().map((phase) =>
            phase.phase === 5 ? { ...phase, state: 3 } : phase.phase === 6 ? { ...phase, state: 2 } : phase
          ),
          observedAtUnixMs: BigInt(0),
        },
      })

      render(<ApplicationDetailPage />)
      expect(await screen.findByText(/^Degraded, and deploying now\./)).toBeInTheDocument()
      const board = screen.getByRole("heading", { name: "The way to r241" }).closest("section")!
      expect(board.querySelectorAll('[data-station="live"]')).toHaveLength(1)
      expect(board.querySelectorAll('[data-station="done"]')).toHaveLength(4)
      expect(board.querySelectorAll('[data-station="next"]')).toHaveLength(1)
    })

    it("cuts the line with the reason and no figures when NOT_AVAILABLE", async () => {
      mockClient.getDataSources.mockResolvedValue({
        sources: sources({ [DataClass.LIFECYCLE]: DataState.NOT_AVAILABLE }).map((s) =>
          s.dataClass === DataClass.LIFECYCLE
            ? { ...s, unavailableReason: "pipeline history is not retained" }
            : s
        ),
        indexGeneration: BigInt(4412),
      })

      render(<ApplicationDetailPage />)
      const heading = await screen.findByRole("heading", { name: "The way to r241" })
      const board = within(heading.closest("section")!)
      expect(board.getByText(/cannot be read: pipeline history is not retained/)).toBeInTheDocument()
      // Greyed with a reason — and not one phase cell, let alone a zeroed one.
      expect(board.queryAllByRole("listitem")).toHaveLength(0)
      expect(board.queryByText("Source")).not.toBeInTheDocument()
      expect(mockClient.getApplicationLifecycle).not.toHaveBeenCalled()
    })
  })

  it("draws no state-carrying board at all when the capability probe fails", async () => {
    mockClient.getDataSources.mockRejectedValue(new Error("unimplemented"))

    render(<ApplicationDetailPage />)
    await findApplication()

    expect(
      screen.queryByRole("heading", { name: "The way to r241" })
    ).not.toBeInTheDocument()
    expect(screen.queryByRole("heading", { name: "Links" })).not.toBeInTheDocument()
  })

  it("says how old the figures are rather than presenting old figures as current", async () => {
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
    expect(await screen.findByText(/were last read 20m ago/)).toBeInTheDocument()
  })

  it("moves between sections and shows the releases behind Releases", async () => {
    const user = userEvent.setup()
    render(<ApplicationDetailPage />)
    await findApplication()

    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute(
      "aria-selected",
      "true"
    )
    await openTab(user, "Delivery", "Releases")

    expect(screen.getByRole("tab", { name: "Releases" })).toHaveAttribute(
      "aria-selected",
      "true"
    )
    expect(
      await screen.findByText("No releases have been recorded for this application.")
    ).toBeInTheDocument()
  })

  it("lets the width of what needs a person be moved", async () => {
    // The divider only exists where the columns sit side by side.
    const { happyDOM } = window as unknown as { happyDOM: { setViewport: (size: { width: number; height: number }) => void } }
    const before = { width: window.innerWidth, height: window.innerHeight }
    happyDOM.setViewport({ width: 1600, height: 900 })
    render(<ApplicationDetailPage />)
    await findApplication()
    const divider = screen.getByRole("separator", { name: "Resize the application detail rail" })
    expect(divider).toHaveAttribute("aria-valuenow", "70")
    divider.focus()
    await userEvent.keyboard("{ArrowRight}")
    expect(divider).toHaveAttribute("aria-valuenow", "72")
    window.localStorage.removeItem("paprika-application-rail-ratio")
    happyDOM.setViewport(before)
  })

  it("walks every section with the arrow keys, open group or not", async () => {
    const user = userEvent.setup()
    render(<ApplicationDetailPage />)
    await findApplication()

    screen.getByRole("tab", { name: "Overview" }).focus()
    await user.keyboard("{ArrowRight}{ArrowRight}")
    const health = screen.getByRole("tab", { name: "Health" })
    expect(health).toHaveAttribute("aria-selected", "true")
    expect(health).toHaveFocus()
    expect(screen.getByRole("heading", { name: "Right now" })).toBeInTheDocument()

    await user.keyboard("{End}")
    expect(screen.getByRole("tab", { name: "Policy" })).toHaveAttribute("aria-selected", "true")
    await user.keyboard("{ArrowRight}")
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true")
  })

  it("opens a group as a list and gives the focus back on Escape", async () => {
    const user = userEvent.setup()
    render(<ApplicationDetailPage />)
    await findApplication()

    const runtime = screen.getByRole("button", { name: "Runtime, 3 sections" })
    await user.click(runtime)
    expect(runtime).toHaveAttribute("aria-expanded", "true")
    const list = screen.getByRole("tablist", { name: "Runtime" })
    expect(within(list).getAllByRole("tab").map((tab) => tab.textContent)).toEqual(["Resources", "Health", "Manifest"])
    expect(within(list).getByRole("tab", { name: "Resources" })).toHaveFocus()

    await user.keyboard("{Escape}")
    expect(screen.queryByRole("tablist", { name: "Runtime" })).not.toBeInTheDocument()
    expect(runtime).toHaveFocus()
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
    await findApplication()

    await openTab(user, "Runtime", "Resources")
    await user.click(screen.getByRole("button", { name: "Graph" }))
    expect(screen.getByTestId("react-flow")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Tree" }))
    expect(await screen.findByRole("treegrid", { name: "Resource tree" })).toBeInTheDocument()
    expect(screen.getByTestId("row-Deployment-checkout-api")).toHaveTextContent("1 of 3 ready")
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
    await findApplication()

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
  })

  it("asks the server to sync and reports the outcome", async () => {
    const user = userEvent.setup()
    render(<ApplicationDetailPage />)
    await findApplication()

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
      await findApplication()
      expect(mockClient.getApplication).toHaveBeenCalledTimes(1)

      window.dispatchEvent(new Event("focus"))

      await waitFor(() => expect(mockClient.getApplication).toHaveBeenCalledTimes(2))
      expect(globalThis.EventSource).not.toHaveBeenCalled()
    } finally {
      globalThis.EventSource = original
    }
  })

  it("opens the deploy hours from what needs a person", async () => {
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
    await findApplication()

    expect(screen.getByText("Deploys are closed right now")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "See deploy hours" }))

    expect(screen.getByRole("tab", { name: "Policy" })).toHaveAttribute("aria-selected", "true")
    const now = await screen.findByRole("region", { name: "Selected stretch of deploy hours" })
    expect(within(now).getByRole("heading", { name: "Closed" })).toBeInTheDocument()
    expect(within(now).getByText(/Blocked by block rule #1/)).toBeInTheDocument()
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
    await findApplication()

    await openTab(user, "Delivery", "Releases")
    await user.click(await screen.findByRole("button", { name: /Review rollback for rel-281/i }))

    expect(mockClient.getReleaseRollbackPlan).toHaveBeenCalledWith({
      namespace: "payments",
      name: "rel-281",
      restoreReleaseName: "",
    })
    expect(mockClient.rollbackRelease).not.toHaveBeenCalled()
    expect(await screen.findByRole("heading", { name: "Going back to rel-280" })).toBeInTheDocument()
    expect(screen.getByText(/Nothing has changed yet/)).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Go back to rel-280" }))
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
    expect(await screen.findByText(/Paprika is going back \(plan rbp-042a1b2c3d4e\)/)).toBeInTheDocument()
  })

  it("opens the promotion from what needs a person", async () => {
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
    await findApplication()

    expect(screen.getByText("A release waits for approval")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Open promotion" }))
    expect(mockClient.getApplicationPromotion).toHaveBeenCalledWith({
      namespace: "payments",
      name: "checkout-api",
    })
    expect(await screen.findByText("rel-281 is at the gate to prod-eu-1. It waits for your yes.")).toBeInTheDocument()
    expect(screen.getByText(/prod-eu-1 remains on 9f3a1c2 \(r241\)/i)).toBeInTheDocument()
  })
})

function render(ui: React.ReactElement) {
 const client = new QueryClient({defaultOptions:{queries:{retry:false}}})
 return rtlRender(ui, {wrapper: ({children}) => <QueryClientProvider client={client}>{children}</QueryClientProvider>})
}
