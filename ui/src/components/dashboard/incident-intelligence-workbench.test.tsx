import { render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

const mockClient = {
  listIncidentCases: vi.fn(),
  getIncidentCase: vi.fn(),
  evaluateIncidentIntelligenceFixture: vi.fn(),
  dispatchHypothesisTest: vi.fn(),
}

vi.mock("@connectrpc/connect", () => ({
  createPromiseClient: () => mockClient,
}))

vi.mock("@/lib/transport", () => ({
  createTransport: () => ({}),
}))

import { IncidentIntelligenceWorkbench } from "./incident-intelligence-workbench"

const INC284_FIXTURE = {
  caseId: "INC-284",
  title: "Checkout is waiting for connections",
  workingTheoryLabel: "Working theory",
  summary: "Canary v2.8.1 reduced DB_POOL_MAX from 50 to 5.",
  scope: {
    namespace: "production",
    project: "commerce",
    application: "checkout-api",
    environment: "production",
    cluster: "omega",
  },
  windowStartUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 12)),
  windowEndExclusiveUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 30)),
  snapshotAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 30)),
  linkedCasebookId: "cb-inc-284-1030",
  currentRevision: 2,
  leadingHypothesisId: "hyp-pool-contention",
  comparisonsComplete: 4,
  openQuestionsCount: 1,
  timeline: [
    {
      eventId: "tl-1012",
      timeLabel: "10:12",
      occurredAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 12)),
      title: "Release",
      detail: "v2.8.1 · Canary (20%)",
      kind: "release",
      evidenceId: "E-16",
    },
  ],
  evidence: [
    {
      evidenceId: "E-14",
      kind: "cohort_comparison",
      state: "observed",
      title: "Revision comparison (Canary vs Stable)",
      summary: "Canary 1.24 s vs Stable 210 ms",
      displayValue: "Canary 1.24 s / Stable 210 ms",
      unit: "s",
      population: "canary vs stable",
      revision: "v2.8.1 vs v2.8.0",
      observedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 15)),
      capturedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 30)),
      casebookId: "cb-inc-284-1030",
      sourceQueryIdentity: "promql:checkout_http_duration_p95_by_revision",
      cohortComparison: {
        metricName: "checkout_api_http_request_duration_p95",
        windowStartUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 15)),
        windowEndUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 30)),
        comparisonNote: "Preserves s and ms units separately.",
        cohorts: [
          { population: "canary", revision: "v2.8.1", trafficPct: 20, latencyP95: 1.24, latencyUnit: "s", errorRate5xx: 4.8, errorRateUnit: "%", sampleCount: BigInt(14820) },
          { population: "stable", revision: "v2.8.0", trafficPct: 80, latencyP95: 210, latencyUnit: "ms", errorRate5xx: 0.2, errorRateUnit: "%", sampleCount: BigInt(59140) },
        ],
      },
    },
    {
      evidenceId: "E-16",
      kind: "config_diff",
      state: "observed",
      title: "DB config diff (DB_POOL_MAX)",
      summary: "DB_POOL_MAX dropped from 50 to 5",
      displayValue: "DB_POOL_MAX: 50 → 5",
      unit: "",
      population: "canary",
      revision: "v2.8.1",
      observedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 12)),
      capturedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 30)),
      casebookId: "cb-inc-284-1030",
      sourceQueryIdentity: "paprika.diff/checkout-api/v2.8.0..v2.8.1",
      configDiff: {
        revision: "v2.8.1",
        baseRevision: "v2.8.0",
        targetResource: "Deployment/production/checkout-api-canary",
        cohort: "canary",
        entries: [{ key: "DB_POOL_MAX", beforeValue: "50", afterValue: "5", source: "env.yaml" }],
      },
    },
    {
      evidenceId: "E-17",
      kind: "trace",
      state: "observed",
      title: "Connection wait trace segment (E-17)",
      summary: "730 ms waiting for DB connection",
      displayValue: "730 ms (≈ 1.3 s total)",
      unit: "ms",
      population: "canary",
      revision: "v2.8.1",
      observedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 18)),
      capturedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 30)),
      casebookId: "cb-inc-284-1030",
      sourceQueryIdentity: "tempo:trace/tr-inc284-e17",
      trace: {
        traceId: "tr-inc284-e17",
        operation: "POST /api/v1/checkout",
        revision: "v2.8.1",
        population: "canary",
        totalDuration: 1.3,
        totalUnit: "s",
        highlightLabel: "Connection wait",
        highlightValue: 730,
        highlightUnit: "ms",
        capturedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 18)),
        segments: [
          { segmentId: "s1", label: "Connection wait (checkout pool)", category: "wait", durationMs: 730, unit: "ms", sharePct: 56.2 },
        ],
        sourceProvider: "tempo-prod-omega",
        truncated: false,
        unavailableNote: "",
      },
    },
    {
      evidenceId: "E-19",
      kind: "query_receipt",
      state: "observed",
      title: "Database health query receipt",
      summary: "CPU 38%, query p95 24 ms",
      displayValue: "CPU 38% · query p95 24 ms",
      unit: "ms",
      population: "shared-database",
      revision: "pg-16.4",
      observedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 18)),
      capturedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 30)),
      casebookId: "cb-inc-284-1030",
      sourceQueryIdentity: "promql:pg_primary_cpu_and_query_p95",
      queryReceipt: {
        receiptId: "qr-inc284-db-1018",
        provider: "prometheus-omega",
        query: "pg_cpu_utilization_pct",
        executedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 18)),
        windowStartUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 12)),
        windowEndUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 30)),
        coverageSummary: "18/18 minute samples",
        durationMs: BigInt(42),
        resultSummary: "CPU 38%, query p95 24 ms",
        unit: "ms",
        population: "shared-database",
      },
    },
  ],
  canvasNodes: [
    { nodeId: "n1", title: "Connection wait", subtitle: "Trace E-17", primaryReading: "730 ms", secondaryReading: "≈ 1.3 s", state: "observed", evidenceId: "E-17", cohort: "canary", x: 220, y: 180 },
  ],
  canvasEdges: [],
  hypotheses: [
    {
      hypothesisId: "hyp-pool-contention",
      rank: 1,
      title: "Pool contention",
      mechanismSummary: "DB_POOL_MAX reduced from 50 to 5 in canary.",
      state: "inferred",
      supportLevel: "leading",
      workingTheoryLabel: "Working theory",
      supportingEvidenceIds: ["E-16", "E-14", "E-17"],
      contradictingEvidenceIds: [],
      missingEvidence: [
        { itemId: "m1", description: "Stable wait trace comparison", signalClass: "trace", reason: "Not sampled yet" },
      ],
      nextDiscriminatingTest: {
        testId: "test-wait",
        question: "Compare wait by revision",
        actionId: "compare-connection-wait-by-revision",
        actionVersion: "1.0.0",
        expectedSignal: "Stable wait < 15 ms",
        targetScope: { namespace: "production", project: "commerce", application: "checkout-api", environment: "production", cluster: "omega" },
        inputs: {},
      },
      testExecutions: [],
    },
    {
      hypothesisId: "hyp-database-overload",
      rank: 2,
      title: "Database overload",
      mechanismSummary: "Shared Postgres saturation.",
      state: "disproved",
      supportLevel: "weak_support",
      workingTheoryLabel: "Weak support",
      supportingEvidenceIds: ["E-14"],
      contradictingEvidenceIds: ["E-19"],
      missingEvidence: [],
      testExecutions: [],
    },
  ],
  revisions: [
    {
      revision: 1,
      recordedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 15)),
      actor: "alert-triage",
      leadingHypothesisId: "hyp-database-overload",
      previousLeadingHypothesisId: "",
      leadingChanged: false,
      materialChangeReason: "Initial alert before DB metrics arrived.",
      knownEvidenceIds: ["E-14"],
      hypothesisStates: [
        { hypothesisId: "hyp-database-overload", title: "Database overload", state: "inferred", supportLevel: "leading", supportingEvidenceIds: ["E-14"], contradictingEvidenceIds: [] },
      ],
      digest: "sha256:rev1",
    },
    {
      revision: 2,
      recordedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 18)),
      actor: "incident-intelligence",
      leadingHypothesisId: "hyp-pool-contention",
      previousLeadingHypothesisId: "hyp-database-overload",
      leadingChanged: true,
      materialChangeReason: "DB CPU stayed 38% while canary DB_POOL_MAX dropped from 50 to 5.",
      knownEvidenceIds: ["E-14", "E-16", "E-17", "E-19"],
      hypothesisStates: [
        { hypothesisId: "hyp-pool-contention", title: "Pool contention", state: "inferred", supportLevel: "leading", supportingEvidenceIds: ["E-16", "E-14", "E-17"], contradictingEvidenceIds: [] },
      ],
      digest: "sha256:rev2",
    },
  ],
  createdAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 15)),
  updatedAtUnixMs: BigInt(Date.UTC(2026, 11, 13, 10, 30)),
  hypothesisBoundaryNote: "Working theories remain distinct from observed telemetry.",
  operationalBoundaryNote: "Operational effects remain owned by #267 dispatch.",
}

describe("IncidentIntelligenceWorkbench", () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it("shows honest empty state when no live cases are persisted and evaluates INC-284 fixture on demand", async () => {
    mockClient.listIncidentCases.mockResolvedValue({
      cases: [],
      hypothesisBoundaryNote: "Pending tests never count as completed support.",
      operationalBoundaryNote: "Effects owned by #267.",
    })
    mockClient.evaluateIncidentIntelligenceFixture.mockResolvedValue({
      fixtureCase: INC284_FIXTURE,
      metrics: {
        evaluatedCases: 1,
        totalClaims: 2,
        unsupportedClaimsCount: 0,
        missedContradictionsCount: 0,
        pendingPromotedAsSupportCount: 0,
        unitPreservationViolations: 0,
        populationMixViolations: 0,
        revisionIntegrityValid: true,
      },
      findings: [],
      passed: true,
      notice: "Synthetic INC-284 evaluation only.",
    })

    const user = userEvent.setup()
    render(<IncidentIntelligenceWorkbench namespace="production" project="commerce" />)

    expect(await screen.findByRole("heading", { name: "No open incidents" })).toBeInTheDocument()
    expect(mockClient.evaluateIncidentIntelligenceFixture).not.toHaveBeenCalled()

    await user.click(screen.getByRole("button", { name: "Open the practice case" }))

    expect(
      await screen.findByRole("heading", { level: 1, name: "Checkout is waiting for connections" }),
    ).toBeInTheDocument()
    expect(screen.getByText("This is the practice case.")).toBeInTheDocument()
    expect(screen.getByText("Passed")).toBeInTheDocument()
    expect(screen.getByText(/This changed our mind/)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /^Pool contention, Our best reading/ })).toBeInTheDocument()

    // The two groups keep the units they were read in: 1.24 s and 210 ms.
    const evidence = screen.getByRole("list", { name: "Evidence" })
    const comparison = within(evidence).getByRole("button", { name: /Revision comparison/ })
    await user.click(comparison)
    expect(await screen.findByRole("region", { name: "Evidence E-14" })).toBeInTheDocument()
    expect(screen.getByText("1.24 s")).toBeInTheDocument()
    expect(screen.getByText("210 ms")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Close" }))
    await waitFor(() => {
      expect(screen.queryByRole("region", { name: "Evidence E-14" })).not.toBeInTheDocument()
    })
    await waitFor(() => expect(comparison).toHaveFocus())

    // Going back to the first version hides what was not known then.
    await user.click(screen.getByRole("button", { name: "10:15" }))
    expect(screen.getByText("1 of 4 known then")).toBeInTheDocument()
    expect(within(evidence).getAllByText("Not known yet at that time")).toHaveLength(3)
    expect(screen.getByRole("button", { name: /^Database overload, Our best reading/ })).toBeInTheDocument()

    // Nobody can start a test on a made-up case.
    await user.click(screen.getByRole("button", { name: /^Pool contention/ }))
    await user.click(screen.getByRole("button", { name: "Run this test" }))
    expect(screen.getByText(/no test was started/)).toBeInTheDocument()
    expect(mockClient.dispatchHypothesisTest).not.toHaveBeenCalled()

    await user.click(screen.getByRole("button", { name: "Close the practice case" }))
    expect(screen.getByRole("heading", { name: "No open incidents" })).toBeInTheDocument()
  })

  it("dispatches a scoped hypothesis test on a persisted case and keeps pending execution excluded from support", async () => {
    mockClient.listIncidentCases.mockResolvedValue({
      cases: [
        {
          caseId: "INC-284",
          title: "Checkout is waiting for connections",
          workingTheoryLabel: "Working theory",
          scope: INC284_FIXTURE.scope,
          currentRevision: 2,
          leadingHypothesisId: "hyp-pool-contention",
          leadingHypothesisTitle: "Pool contention",
          comparisonsComplete: 4,
          openQuestionsCount: 1,
          updatedAtUnixMs: INC284_FIXTURE.updatedAtUnixMs,
        },
      ],
    })
    mockClient.getIncidentCase.mockResolvedValue({ incidentCase: INC284_FIXTURE })
    mockClient.dispatchHypothesisTest.mockResolvedValue({
      execution: {
        executionId: "htest-INC-284-1",
        hypothesisId: "hyp-pool-contention",
        testId: "test-wait",
        actionId: "compare-connection-wait-by-revision",
        actionVersion: "v1",
        status: "pending",
        countsAsSupport: false,
        resultSummary: "Pending diagnostic test.",
      },
      incidentCase: {
        ...INC284_FIXTURE,
        currentRevision: 3,
        hypotheses: [
          {
            ...INC284_FIXTURE.hypotheses[0],
            testExecutions: [
              {
                executionId: "htest-INC-284-1",
                hypothesisId: "hyp-pool-contention",
                testId: "test-wait",
                actionId: "compare-connection-wait-by-revision",
                actionVersion: "v1",
                status: "pending",
                countsAsSupport: false,
                resultSummary: "Pending diagnostic test.",
              },
            ],
          },
          INC284_FIXTURE.hypotheses[1],
        ],
      },
    })

    const user = userEvent.setup()
    render(<IncidentIntelligenceWorkbench namespace="production" project="commerce" />)

    expect(await screen.findByText("Checkout is waiting for connections")).toBeInTheDocument()
    expect(screen.queryByText("This is the practice case.")).toBeNull()
    await user.click(screen.getByRole("button", { name: "Run this test" }))

    expect(mockClient.dispatchHypothesisTest).toHaveBeenCalledTimes(1)
    expect(await screen.findByText(/It does not count for the idea yet/)).toBeInTheDocument()
  })
})
