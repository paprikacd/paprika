import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

const mockClient = {
  getTemporalSystemAtlas: vi.fn(),
  getRecoveryRehearsal: vi.fn(),
  prepareRecoveryHandoff: vi.fn(),
  getAgentOpsBoard: vi.fn(),
  createSamplingWindowComparison: vi.fn(),
  steerAgentOps: vi.fn(),
  getIncidentMemory: vi.fn(),
  promotePrecedentTemplateDraft: vi.fn(),
}

vi.mock("@connectrpc/connect", () => ({
  createPromiseClient: () => mockClient,
}))

vi.mock("@/lib/transport", () => ({
  createTransport: () => ({}),
}))

import { LivingSystemAtlasWorkbench } from "./living-system-atlas-workbench"
import { RecoveryRehearsalWorkbench } from "./recovery-rehearsal-workbench"
import { AgentOpsSupervisionWorkbench } from "./agent-ops-supervision-workbench"
import { IncidentMemoryWorkbench } from "./incident-memory-workbench"

describe("AI Operations intelligence workbenches (#270-#273)", () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it("renders #270 Living System Atlas with observed/declared/inferred edges and missing telemetry unknown state", async () => {
    mockClient.getTemporalSystemAtlas.mockResolvedValue({
      atlas: {
        atlasId: "atlas-inc-284",
        incidentCaseId: "INC-284",
        scope: { namespace: "production", project: "commerce", application: "checkout-api", environment: "production", cluster: "omega" },
        mode: "observed",
        selectedTimeLabel: "10:30",
        selectedIdentityId: "svc-checkout-api",
        hypotheticalOverlay: false,
        headline: "The change is isolated to the canary pool.",
        coverageNote: "Trace coverage partial.",
        nodes: [
          { serviceId: "svc-checkout-api", name: "checkout-api", domainGroup: "Commerce", ownerTeam: "team-checkout", telemetryState: "partial", telemetryNote: "Trace coverage partial", activeRevision: "v2.8.1", cohorts: [], primaryReading: "Canary 1.24 s / Stable 210 ms", x: 325, y: 120 },
          { serviceId: "svc-telemetry-missing", name: "Telemetry missing", domainGroup: "Platform", ownerTeam: "team-platform", telemetryState: "unknown", telemetryNote: "Async spans unavailable", activeRevision: "", cohorts: [], primaryReading: "Unknown", x: 510, y: 286 },
        ],
        edges: [
          { edgeId: "e1", fromServiceId: "svc-checkout-api", toServiceId: "svc-postgres", kind: "observed_call", lineStyle: "solid", label: "Observed call", telemetryState: "observed", changeStatus: "changed", sourceIdentity: "tempo", windowSummary: "10:15–10:30", cohortScope: "canary", coverageSummary: "Partial", hypothetical: false },
          { edgeId: "e2", fromServiceId: "svc-checkout-api", toServiceId: "svc-postgres", kind: "inferred_impact", lineStyle: "dotted", label: "Inferred impact", telemetryState: "partial", changeStatus: "newly_observed", sourceIdentity: "INC-284", windowSummary: "10:15–10:30", cohortScope: "canary", coverageSummary: "Hypothesis", hypothetical: false },
        ],
        timeMarkers: [
          { markerId: "tm-1008", timeLabel: "10:08", timestampUnixMs: BigInt(0), title: "Before change", detail: "v2.8.0", isSnapshot: false },
          { markerId: "tm-1030", timeLabel: "10:30", timestampUnixMs: BigInt(0), title: "Snapshot", detail: "omega", isSnapshot: true },
        ],
        workflowBoundaryNote: "Authored workflow edges stay separate.",
        scenarioBoundaryNote: "Scenario views cannot overwrite observed topology.",
        missingTelemetryNotice: "Missing telemetry stays unknown.",
      },
    })

    render(<LivingSystemAtlasWorkbench namespace="production" project="commerce" />)
    expect(await screen.findByText(/The change is isolated to the canary pool\./)).toBeInTheDocument()
    expect(screen.getByText(/Missing telemetry stays unknown/i)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /^Telemetry missing, Not heard from/ })).toBeInTheDocument()
    // The ties of the chosen part keep what was seen apart from a guess.
    expect(screen.getByRole("button", { name: /Observed call.*Seen/ })).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /Inferred impact.*A guess/ })).toBeInTheDocument()

    const user = userEvent.setup()
    await user.click(screen.getByRole("button", { name: "Table" }))
    expect(screen.getAllByRole("row")).toHaveLength(3)
    await user.click(screen.getByRole("button", { name: /^10:08 UTC/ }))
    expect(mockClient.getTemporalSystemAtlas).toHaveBeenLastCalledWith(
      expect.objectContaining({ mode: "historical", selectedTimeLabel: "10:08" }),
    )
  })

  it("renders #271 Recovery Rehearsal plans A/B/C and prepares #267 handoff without dispatching", async () => {
    mockClient.getRecoveryRehearsal.mockResolvedValue({
      workspace: {
        incidentCaseId: "INC-284",
        scope: { namespace: "production", project: "commerce", application: "checkout-api", environment: "production", cluster: "omega" },
        observedSummary: { p95_latency: "1.24 s (stable 210 ms)", db_cpu: "38%" },
        selectedPlanId: "plan-a-restore-pool",
        effectDispatched: false,
        noMutationNotice: "Rehearsal — no changes applied.",
        directionNotice: "Expected directions are qualitative.",
        handoffNotice: "Revalidation required at #267 dispatch.",
        capacityNotice: "Does not prove pod schedulability.",
        preflightNotice: "Point-in-time preflight.",
        candidates: [
          {
            planId: "plan-a-restore-pool",
            branchCode: "A",
            title: "Restore pool configuration",
            kind: "restore_pool_config",
            incidentCaseId: "INC-284",
            planVersion: "plan-v1",
            planHash: "sha256:abc",
            changeSummary: "DB_POOL_MAX 5 → 50",
            changeScope: "Canary only",
            target: { cluster: "omega", namespace: "production", kind: "Deployment", name: "checkout-api-canary", uid: "u1", resourceRevision: "98421", releaseRevision: "v2.8.1" },
            admissionEvidence: "Admission check available",
            preflightNotice: "Revalidate at dispatch",
            capacityNotice: "",
            manifestDiff: [{ key: "DB_POOL_MAX", before: "5", after: "50" }],
            prerequisites: ["Check headroom"],
            assumptions: [{ assumptionId: "a1", summary: "Connection headroom: to verify", state: "to_verify", resolvingCheck: "Query pg_stat_activity", evidenceSource: "db" }],
            verificationSequence: ["1. Check connection headroom", "2. Prepare config patch"],
            expectedDirection: "Pool wait may fall",
            expectedCondition: "If pool contention is confirmed",
            openQuestion: "Connection headroom: to verify",
            compatible: true,
            incompatibilityReason: "",
          },
        ],
        fixtureScenarioChecks: [{ scenarioId: "s1", title: "Incompatible plan rejection", passed: true, summary: "Blocks handoff" }],
      },
    })
    mockClient.prepareRecoveryHandoff.mockResolvedValue({
      handoff: {
        handoffId: "handoff-INC-284-A",
        incidentCaseId: "INC-284",
        planId: "plan-a-restore-pool",
        planVersion: "plan-v1",
        planHash: "sha256:abc",
        target: { cluster: "omega", namespace: "production", kind: "Deployment", name: "checkout-api-canary", uid: "u1", resourceRevision: "98421", releaseRevision: "v2.8.1" },
        effectDispatched: false,
        revalidationRequiredAtDispatch: true,
        handoffNotice: "Handoff pinned.",
      },
    })

    const user = userEvent.setup()
    render(<RecoveryRehearsalWorkbench namespace="production" project="commerce" />)
    expect(await screen.findByRole("heading", { level: 1, name: "One way out" })).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /^Restore pool configuration/ })).toHaveAttribute("aria-pressed", "true")
    expect(screen.getByText(/Nothing live was touched/)).toBeInTheDocument()
    expect(screen.getByText("to check")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Prepare the handoff" }))
    expect(await screen.findByText(/The handoff is ready: handoff-INC-284-A/)).toBeInTheDocument()
    expect(screen.getByText(/A person starts it under Effects/)).toBeInTheDocument()
  })

  it("renders #272 Agent Operations disagreement (Metrics 10:15 vs Traces 10:16:30) and creates comparison task", async () => {
    const baseBoard = {
      boardId: "agentops-inc-284",
      incidentCaseId: "INC-284",
      objective: "Investigate checkout latency",
      scope: { namespace: "production", project: "commerce", application: "checkout-api", environment: "production", cluster: "omega" },
      snapshotLabel: "10:30 UTC",
      runState: "active",
      leadingHypothesisSummary: "Pool contention remains the leading hypothesis",
      queryBudgetUsed: 8,
      queryBudgetLimit: 12,
      continuationCount: 0,
      selectedWorkItemId: "conflict-onset-window",
      streams: [
        { streamId: "stream-topology", role: "Topology Mapper", taskTitle: "Resolve dependency coverage", linkedAgentTaskId: "t4", linkedRunId: "r1", state: "running", outputEvidenceId: "", outputSummary: "Upstream trace gap", sourceIdentity: "otel", queriesUsed: 2, queryBudgetLimit: 3, inFlightPreserved: true, uncertainEffectIds: [], availableActions: ["cancel_branch"], x: 24, y: 258 },
      ],
      conflicts: [
        { conflictId: "conflict-onset-window", title: "First-symptom timestamps differ", description: "Metrics 10:15 vs Traces 10:16:30", leftStreamId: "s1", leftLabel: "Metrics 10:15", rightStreamId: "s2", rightLabel: "Traces 10:16:30", status: "open", comparisonTaskId: "", sourceReceiptStatus: "Returned", resolutionSummary: "", affectedMetricRows: ["Latency p95: Canary 1.24 s | Stable 210 ms"] },
      ],
      evaluation: { operatorCorrectionBurdenScore: 0.14, evidenceRetrievalClicks: 1, unresolvedConflictCount: 1, graphPositionStabilityValid: true },
      budgetNotice: "Cumulative budget.",
      conflictNotice: "Explicit conflicts.",
    }
    mockClient.getAgentOpsBoard.mockResolvedValue({ board: baseBoard })
    mockClient.createSamplingWindowComparison.mockResolvedValue({
      createdStream: { streamId: "stream-sampling-compare", linkedAgentTaskId: "agent-compare-window-2" },
      board: {
        ...baseBoard,
        queryBudgetUsed: 9,
        conflicts: [{ ...baseBoard.conflicts[0], status: "comparing", comparisonTaskId: "agent-compare-window-2" }],
      },
    })

    const user = userEvent.setup()
    render(<AgentOpsSupervisionWorkbench namespace="production" project="commerce" />)
    expect(await screen.findByText("First-symptom timestamps differ")).toBeInTheDocument()
    expect(screen.getByText("Metrics 10:15")).toBeInTheDocument()
    expect(screen.getByText("Traces 10:16:30")).toBeInTheDocument()
    expect(screen.getByText("1 working. 8 of 12 questions spent.")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Put an agent on it" }))
    expect((await screen.findAllByText(/agent-compare-window-2/i)).length).toBeGreaterThanOrEqual(1)
  })

  it("renders #273 Incident Memory contrasting INC-219 vs INC-187 and creates unpublished template draft", async () => {
    mockClient.getIncidentMemory.mockResolvedValue({
      workspace: {
        currentCaseId: "INC-284",
        scope: { namespace: "production", project: "commerce", application: "checkout-api", environment: "production", cluster: "omega" },
        headline: "This pattern has appeared before.",
        clusterCounts: { "Connection contention": 3 },
        currentFingerprint: { caseId: "INC-284", changeSummary: "Pool 50 → 5", applicationWait: "730 ms", databaseSummary: "CPU 38% · query 24 ms", affectedCohort: "Canary only", recordedOutcome: "Open", sourceCaptureId: "cb-284", evidenceCompleteness: "partial", analogyStrength: "", similarityScore: 1, matchReasons: [], materialDifferences: [], recheckToday: [], interventionReceipt: "", configDiffSummary: "" },
        retrievedPrecedents: [
          { caseId: "INC-219", clusterName: "Connection contention", application: "checkout-api", status: "resolved", changeSummary: "Pool 60 → 6", applicationWait: "690 ms", databaseSummary: "CPU 35% · query 22 ms", affectedCohort: "Canary only", recordedOutcome: "Pool restored · 9 min", sourceCaptureId: "cb-219", evidenceCompleteness: "complete", analogyStrength: "strong", similarityScore: 0.93, matchReasons: ["Pool reduced"], materialDifferences: ["Verify headroom"], recheckToday: ["Connection headroom"], interventionReceipt: "rcpt-219", configDiffSummary: "DB_POOL_MAX: 60 → 6" },
          { caseId: "INC-187", clusterName: "Connection contention", application: "checkout-api", status: "resolved", changeSummary: "Pool unchanged", applicationWait: "680 ms", databaseSummary: "CPU 92% · query 1.8 s", affectedCohort: "Both revisions", recordedOutcome: "Query fixed · 16 min", sourceCaptureId: "cb-187", evidenceCompleteness: "complete", analogyStrength: "invalidated", similarityScore: 0.41, matchReasons: ["Wait 680 ms"], materialDifferences: ["DB CPU 92% / 1.8 s"], recheckToday: ["Do not reuse"], interventionReceipt: "rcpt-187", configDiffSummary: "No pool change" },
        ],
        selectedPrecedentId: "INC-219",
        excludedCount: 2,
        quality: { evaluatedCandidates: 2, excludedUnauthorizedCount: 2, missedDifferencesCount: 0, hindsightLeakageCount: 0, contrastInc219VsInc187Ok: true },
        nonPredictionNotice: "Past recovery does not predict current recovery.",
        authorizationFilterNote: "Restricted/expired excluded.",
      },
    })
    mockClient.promotePrecedentTemplateDraft.mockResolvedValue({
      draft: {
        templateId: "tmpl-inc-219-draft",
        sourcePrecedentId: "INC-219",
        title: "Connection contention template",
        published: false,
        autoEnabled: false,
        requiredObservations: ["1. Compare cohorts"],
        decisionPoints: ["Branch if DB saturated"],
        evidenceReferences: ["cb-219"],
        checklistOwnerRef: "runbook-checklist:#234/tmpl-inc-219-draft",
        workflowDraftOwner: "workflow-studio:#266/tmpl-inc-219-draft",
      },
    })

    const user = userEvent.setup()
    render(<IncidentMemoryWorkbench namespace="production" project="commerce" />)
    expect(await screen.findByRole("button", { name: /^INC-219 93% alike/ })).toHaveAttribute("aria-pressed", "true")
    expect(screen.getByRole("button", { name: /^INC-187 41% alike\. Looks alike, is not/ })).toBeInTheDocument()
    expect(screen.getByText(/That is a record, not a promise/)).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Investigate from this one" }))
    expect(await screen.findByText(/The draft tmpl-inc-219-draft is made\. It is not published/)).toBeInTheDocument()

    // Another past case brings its own comparison, and drops the draft of the first.
    await user.click(screen.getByRole("button", { name: /^INC-187/ }))
    expect(screen.queryByText(/tmpl-inc-219-draft/)).toBeNull()
    expect(screen.getByRole("heading", { name: "INC-284 beside INC-187" })).toBeInTheDocument()
  })

  it("keeps every page honest and calm when there is nothing to show", async () => {
    mockClient.getAgentOpsBoard.mockResolvedValue({ board: { incidentCaseId: "", streams: [], conflicts: [], runState: "idle" } })
    mockClient.getRecoveryRehearsal.mockResolvedValue({ workspace: { incidentCaseId: "", observedSummary: { applications_in_scope: "4", snapshot_utc: "x" }, candidates: [], fixtureScenarioChecks: [] } })
    mockClient.getIncidentMemory.mockResolvedValue({ workspace: { currentCaseId: "", clusterCounts: {}, retrievedPrecedents: [], excludedCount: 0 } })
    mockClient.getTemporalSystemAtlas.mockResolvedValue({ atlas: { nodes: [], edges: [], timeMarkers: [], headline: "" } })

    render(
      <>
        <AgentOpsSupervisionWorkbench namespace="" project="" />
        <RecoveryRehearsalWorkbench namespace="" project="" />
        <IncidentMemoryWorkbench namespace="" project="" />
        <LivingSystemAtlasWorkbench namespace="" project="" />
      </>,
    )
    for (const name of ["Nobody is looking into anything", "No way out is needed", "Nothing to look back on", "The map is empty"]) {
      expect(await screen.findByRole("heading", { name })).toBeInTheDocument()
    }
    expect(screen.getByText("Looked at 4 applications.")).toBeInTheDocument()
    expect(screen.queryByRole("alert")).toBeNull()
  })
})
