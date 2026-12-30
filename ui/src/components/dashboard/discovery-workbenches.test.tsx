import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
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

import { AIWorkloadTraceWorkbench, stairs } from "./ai-trace-workbench"
import { MissionDashboardWorkbench } from "./mission-dashboard-workbench"
import { ResilienceRiskWorkbench } from "./resilience-risk-workbench"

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
    expect(await screen.findByText(/Nothing is saved until a person saves it/)).toBeInTheDocument()
    expect(screen.getByText("1 of 1 source found, 1 thing to put right, 1 chart. 10:12–10:30 UTC.")).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /^Checkout p95, draft/ })).toBeInTheDocument()
    expect(screen.getByText("Dual s/ms scales")).toBeInTheDocument()

    const user = userEvent.setup()
    await user.click(screen.getByRole("button", { name: /^Checkout p95, draft/ }))
    expect(screen.getByText("promql")).toBeInTheDocument()
    const question = screen.getByRole("textbox", { name: "What do you want to find out?" })
    await user.clear(question)
    await user.type(question, "Why is it slow")
    // The field is as tall as a hidden copy of what is in it, so a long question is never cut off.
    expect(question.parentElement).toHaveAttribute("data-question", "Why is it slow")
    // Its lines are taller than the page's own 20px, which cut the letters off.
    expect(question.parentElement).toHaveClass("text-stat", "leading-9")
    await user.type(question, "{Enter}")
    expect(question).toHaveValue("Why is it slow")
    expect(mockClient.compileMissionDashboard).toHaveBeenLastCalledWith(
      expect.objectContaining({ objective: "Why is it slow" }),
    )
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
    expect(await screen.findByText(/A person starts everything/)).toBeInTheDocument()
    expect(screen.getByText(/No autonomous remediation/)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /DB_POOL_MAX divergence/i })).toBeInTheDocument()
    expect(screen.getByText("DB CPU 38%")).toBeInTheDocument()
    expect(screen.getByText(/42 minutes early, 8% were false alarms/)).toBeInTheDocument()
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
    const row = await screen.findByRole("row", { name: /Looks it up/ })
    expect(row).toHaveTextContent("Not reported")
    expect(row).toHaveTextContent("Not billed")
    expect(row).toHaveTextContent("Not scored")
    expect(row).not.toHaveTextContent("$0.0000")
    await userEvent.click(screen.getByRole("button", { name: "What we keep" }))
    expect(screen.getByText("Not kept")).toBeInTheDocument()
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
    expect(await screen.findByRole("heading", { name: "Nothing to look at yet" })).toBeInTheDocument()

    render(<AIWorkloadTraceWorkbench namespace="" project="" />)
    expect(await screen.findByRole("heading", { name: "No trace yet" })).toBeInTheDocument()
    expect(screen.queryByText(/seconds to answer/)).toBeNull()
  })

  it("does not pass off a warning record nobody measured as a perfect one", async () => {
    mockClient.getResilienceRiskWorkspace.mockResolvedValue({
      workspace: {
        concerns: [{ concernId: "r1", rank: 1, riskClass: "recovery_readiness", epistemicKind: "inferred_risk", title: "No way back", targetResource: "Application/a", sourceOwner: "Release inventory", coverageSummary: "", freshnessSeconds: 60, rankingRationale: "", supportingEvidence: [], contradictingEvidence: [], proposedExperiment: "", targetBoundPlanRef: "", autonomousActionPolicy: "" }],
        evaluation: { evaluatedScenarios: 23, falseAlarmRate: 0, usefulLeadTimeMinutes: 0, operatorBurdenScore: 0, verifiedExperimentsCount: 0 },
        noAutoRemediationNotice: "",
      },
    })
    render(<ResilienceRiskWorkbench namespace="" project="" />)
    expect(await screen.findByText(/nobody knows how often they are right/)).toBeInTheDocument()
    expect(screen.queryByText(/0% were false alarms/)).toBeNull()
  })

  it("says so when a page could not be read, and asks again", async () => {
    mockClient.getResilienceRiskWorkspace.mockRejectedValueOnce(new Error("405"))
    mockClient.getResilienceRiskWorkspace.mockResolvedValueOnce({ workspace: { concerns: [] } })
    render(<ResilienceRiskWorkbench namespace="" project="" />)
    expect(await screen.findByRole("alert")).toHaveTextContent("405")
    await userEvent.click(screen.getByRole("button", { name: "Try again" }))
    expect(await screen.findByRole("heading", { name: "Nothing to look at yet" })).toBeInTheDocument()
  })

  it("lays the steps of an answer end to end", () => {
    const span = (spanId: string, latencyMs: number) => ({ spanId, latencyMs }) as Parameters<typeof stairs>[0][number]
    expect(stairs([span("a", 100), span("b", 300)]).map(({ from, share }) => [from, share])).toEqual([[0, 0.25], [0.25, 0.75]])
    expect(stairs([span("a", 0)])[0].share).toBe(0)
  })
})
