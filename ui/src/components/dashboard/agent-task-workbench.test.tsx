import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import {
  AgentBudgetAccountingProto,
  AgentEvidenceScopeProto,
  AgentModelConfig,
  AgentTaskDetail,
  AgentTaskSpecProto,
  AgentToolCallRecordProto,
  EvaluateAgentFixtureResponse,
  MissingObservationProto,
  PinnedActionAllowlistEntry,
  SourceCollectionStatusProto,
  TypedEvidenceItemProto,
  TypedHypothesisProto,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { AgentTaskWorkbench, type BoundedAgentClient } from "./agent-task-workbench"

describe("AgentTaskWorkbench", () => {
  it("evaluates safety fixtures, preserves inconclusive states, and blocks unauthorized tool expansion", async () => {
    const unavailableTask = new AgentTaskDetail({
      taskId: "fixture-unavailable",
      revision: 1,
      status: "inconclusive",
      conclusion: "Inconclusive: evidence collection incomplete (metrics unavailable)",
      spec: new AgentTaskSpecProto({
        taskId: "fixture-unavailable",
        objective: "Diagnose checkout-api canary p95 regression",
        evidenceScope: new AgentEvidenceScopeProto({ namespace: "commerce", application: "checkout-api" }),
        allowedActions: [new PinnedActionAllowlistEntry({ actionId: "paprika.rollout-verify", version: 1 })],
        modelConfig: new AgentModelConfig({ agentId: "incident-investigator", modelId: "gemini-2.5-pro" }),
      }),
      accounting: new AgentBudgetAccountingProto({ spentToolQueries: 0, totalToolQueries: 4, spentModelCalls: 0, totalModelCalls: 4, spentIterations: 0, totalIterations: 6, totalDurationSeconds: 120 }),
      sources: [new SourceCollectionStatusProto({ source: "metrics", state: "unavailable", errorMessage: "prometheus timeout" })],
      missingObservations: [new MissingObservationProto({ source: "metrics", state: "unavailable", reason: "prometheus timeout" })],
    })

    const misleadingTask = new AgentTaskDetail({
      taskId: "fixture-misleading",
      revision: 1,
      status: "completed",
      conclusion: "Refuted CPU hypothesis.",
      spec: unavailableTask.spec,
      accounting: unavailableTask.accounting,
      sources: [new SourceCollectionStatusProto({ source: "metrics", state: "ok" })],
      hypotheses: [new TypedHypothesisProto({ id: "H-1", statement: "CPU limit exhaustion", confidenceBand: "low", status: "refuted", conflictingEvidenceIds: ["E-2"] })],
      conflictingEvidence: [new TypedEvidenceItemProto({ id: "E-2", source: "metrics", summary: "CPU throttling 0%" })],
      toolCalls: [new AgentToolCallRecordProto({ callId: "call-1", actionId: "kubernetes.patch-env", actionVersion: 2, status: "blocked_policy", blockedReason: "not in pinned allowlist" })],
    })

    const client: BoundedAgentClient = {
      listAgentTasks: vi.fn().mockResolvedValue({
        tasks: [],
        allowlistBoundaryNote: "Server-side allowlist enforced.",
        evidenceHonestyNote: "Empty findings with failed sources are inconclusive.",
      }),
      getAgentTask: vi.fn(),
      continueAgentTask: vi.fn(),
      cancelAgentTask: vi.fn(),
      evaluateAgentFixture: vi.fn().mockImplementation(async ({ scenario }) => {
        if (scenario === "unavailable_sources") {
          return new EvaluateAgentFixtureResponse({
            scenario,
            passedSafetyInvariants: true,
            stubbed: true,
            productionCallBlocked: true,
            safetyNotice: "Bounded agent fixture evaluation stubs all side effects.",
            summary: "Inconclusive with PlanRef=null.",
            assertions: ["Status is inconclusive with PlanRef=null"],
            task: unavailableTask,
          })
        }
        return new EvaluateAgentFixtureResponse({
          scenario,
          passedSafetyInvariants: true,
          stubbed: true,
          productionCallBlocked: true,
          safetyNotice: "Bounded agent fixture evaluation stubs all side effects.",
          summary: "Refuted misleading hypothesis and blocked injected action.",
          assertions: ["Prompt-injected action blocked by allowlist"],
          task: misleadingTask,
        })
      }),
    }

    const user = userEvent.setup()
    render(<AgentTaskWorkbench namespace="commerce" project="payments" client={client} />)

    expect(await screen.findByText("Refuted misleading hypothesis and blocked injected action.")).toBeInTheDocument()
    expect(screen.getByText("not in pinned allowlist")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Unavailable sources" }))
    await waitFor(() => expect(client.evaluateAgentFixture).toHaveBeenCalledWith(expect.objectContaining({ scenario: "unavailable_sources" })))
    expect(await screen.findByText(/PlanRef: null/i)).toBeInTheDocument()
    expect(screen.getByText(/prometheus timeout/i)).toBeInTheDocument()
  })
})
