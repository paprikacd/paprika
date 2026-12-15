import { render, screen } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

const mockClient = {
  compileMissionDashboard: vi.fn(),
  getResilienceRiskWorkspace: vi.fn(),
  getAIWorkloadTraceFixture: vi.fn(),
}

vi.mock("@connectrpc/connect", () => ({
  createPromiseClient: () => mockClient,
}))

vi.mock("@/lib/transport", () => ({
  createTransport: () => ({}),
}))

import {
  AIWorkloadTraceWorkbench,
  MissionDashboardWorkbench,
  ResilienceRiskWorkbench,
} from "./discovery-workbenches"

describe("Discovery prototypes (#274-#276)", () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it("renders #274 MissionDashboardWorkbench as draft-only with repairs", async () => {
    mockClient.compileMissionDashboard.mockResolvedValue({
      plan: {
        planId: "mission-checkout-slowdown-v1",
        objective: "Explain why checkout slowed after the release",
        windowSummary: "10:12–10:30 UTC",
        draftOnly: true,
        autoSaved: false,
        supportedCapabilities: ["timeseries"],
        discoveredFields: [{ provider: "prometheus-omega", fieldName: "checkout_http_duration_p95", unit: "s / ms", population: "canary vs stable", available: true, note: "" }],
        widgets: [{ widgetId: "w1", title: "Checkout p95", rendererCapability: "timeseries", responsivePriority: "primary", queryBinding: "promql", unit: "ms", population: "canary", provenance: "prometheus-omega", assumptions: [] }],
        repairs: [{ issueCode: "unit_conversion", severity: "warning", summary: "Dual s/ms scales", repair: "Keep verbatim tooltips" }],
        evaluation: { completenessScore: 0.94, bindingCorrectnessScore: 0.97, correctionEffortEdits: 1 },
        applySaveNotice: "Compiled draft only.",
      },
    })

    render(<MissionDashboardWorkbench namespace="production" project="commerce" />)
    expect(await screen.findByText(/draft_only=true, auto_saved=false/i)).toBeInTheDocument()
    expect(screen.getByText("Checkout p95")).toBeInTheDocument()
  })

  it("renders #275 ResilienceRiskWorkbench with autonomous dispatch blocked", async () => {
    mockClient.getResilienceRiskWorkspace.mockResolvedValue({
      workspace: {
        workspaceId: "resilience-commerce-omega",
        concerns: [{ concernId: "r1", rank: 1, riskClass: "config_drift", epistemicKind: "observed_degradation", title: "DB_POOL_MAX divergence", targetResource: "Deployment/checkout", sourceOwner: "#236 drift", coverageSummary: "100%", freshnessSeconds: 45, rankingRationale: "Direct drift", supportingEvidence: ["DB_POOL_MAX 50 -> 5"], contradictingEvidence: ["DB CPU 38%"], proposedExperiment: "Check headroom", targetBoundPlanRef: "#271/plan-a", autonomousActionPolicy: "Blocked" }],
        evaluation: { evaluatedScenarios: 12, falseAlarmRate: 0.08, usefulLeadTimeMinutes: 42, operatorBurdenScore: 0.19, verifiedExperimentsCount: 11 },
        noAutoRemediationNotice: "No autonomous remediation.",
        autonomousDispatchBlocked: true,
      },
    })

    render(<ResilienceRiskWorkbench namespace="production" project="commerce" />)
    expect(await screen.findByText(/Autonomous dispatch blocked: true/i)).toBeInTheDocument()
    expect(screen.getByText(/DB_POOL_MAX divergence/i)).toBeInTheDocument()
  })

  it("renders #276 AIWorkloadTraceWorkbench keeping missing cost and eval unavailable", async () => {
    mockClient.getAIWorkloadTraceFixture.mockResolvedValue({
      workspace: {
        traceId: "ai-tr-support-904",
        application: "support-copilot",
        totalLatencyMs: 2480,
        billedCostUsd: 0.0142,
        costAvailable: true,
        evalScore: 0.86,
        evalAvailable: true,
        spans: [
          { spanId: "s1", parentSpanId: "", stageKind: "retrieval", name: "vector-kb.search", modelRevision: "", promptRevision: "", servingRevision: "v3.2", latencyMs: 410, latencyUnit: "ms", usageAvailable: false, inputTokens: 0, outputTokens: 0, billedCostUsd: 0, costAvailable: false, evalAvailable: false, evalScore: 0, evalLabel: "unavailable", status: "ok" },
        ],
        cohortComparisons: [
          { cohortLabel: "Canary prompt-v15", promptRevision: "prompt-v15", modelRevision: "gemini-2.5-pro", requestCount: 1420, latencyP95Ms: 2480, avgCostUsd: 0.0142, costCoveragePct: 98.4, evalScoreAvg: 0.86, evalCoveragePct: 62.0, compatibleCohort: true },
        ],
        privacyPolicy: { rawPromptsCaptured: false, metadataOnlySufficient: true, retentionDays: 14, piiRedactionPolicy: "Edge PII strip", maxSpansPerTrace: 64 },
        adapterGaps: ["Normalize cached-token attributes"],
        privacyNotice: "Raw prompts omitted.",
        missingMetricNote: "Missing eval stays unavailable.",
      },
    })

    render(<AIWorkloadTraceWorkbench namespace="production" project="ai-apps" />)
    expect(await screen.findByText(/Unavailable \(not 0\)/i)).toBeInTheDocument()
    expect(screen.getByText(/Raw prompts: false/i)).toBeInTheDocument()
  })

  it("renders honest empty states when resilience has zero concerns and AI tracing is uninstrumented", async () => {
    mockClient.getResilienceRiskWorkspace.mockResolvedValue({
      workspace: {
        workspaceId: "resilience-live-fleet",
        concerns: [],
        evaluation: { evaluatedScenarios: 0, falseAlarmRate: 0, usefulLeadTimeMinutes: 0, operatorBurdenScore: 0, verifiedExperimentsCount: 0 },
        noAutoRemediationNotice: "No autonomous remediation.",
        autonomousDispatchBlocked: true,
      },
    })
    mockClient.getAIWorkloadTraceFixture.mockResolvedValue({
      workspace: {
        traceId: "",
        application: "",
        totalLatencyMs: 0,
        billedCostUsd: 0,
        costAvailable: false,
        evalScore: 0,
        evalAvailable: false,
        spans: [],
        cohortComparisons: [],
        privacyPolicy: { rawPromptsCaptured: false, metadataOnlySufficient: true, retentionDays: 14, piiRedactionPolicy: "Edge PII strip", maxSpansPerTrace: 64 },
        adapterGaps: ["No persisted OpenTelemetry GenAI workload trace captures were found in this scope."],
        privacyNotice: "Raw prompts omitted.",
        missingMetricNote: "Missing eval stays unavailable.",
      },
    })

    render(<ResilienceRiskWorkbench namespace="" project="" />)
    expect(await screen.findByText(/No active resilience concerns observed/i)).toBeInTheDocument()

    render(<AIWorkloadTraceWorkbench namespace="" project="" />)
    expect(await screen.findByText(/No GenAI trace spans captured in this scope yet/i)).toBeInTheDocument()
  })
})
