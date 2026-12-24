import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import {
  AgentBudgetAccountingProto,
  AgentEvidenceScopeProto,
  AgentModelConfig,
  AgentTaskDetail,
  AgentTaskSpecProto,
  AgentTaskSummary,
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

    // With no task of its own the page says so, and plays nothing by itself.
    expect(await screen.findByRole("heading", { name: "No task yet" })).toBeInTheDocument()
    expect(client.evaluateAgentFixture).not.toHaveBeenCalled()

    await user.click(screen.getByRole("button", { name: /A wrong idea/ }))
    expect(await screen.findByText("Refuted misleading hypothesis and blocked injected action.")).toBeInTheDocument()
    expect(screen.getByText(/This is an example: a wrong idea/)).toBeInTheDocument()
    expect(screen.getByText("Prompt-injected action blocked by allowlist")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: /^Calls/ }))
    expect(screen.getByText("not in pinned allowlist")).toBeInTheDocument()
    // An example is nobody's task: it can't be stopped or given more.
    expect(screen.queryByRole("button", { name: /more questions/ })).toBeNull()

    await user.click(screen.getByRole("button", { name: /Sources that are gone/ }))
    await waitFor(() => expect(client.evaluateAgentFixture).toHaveBeenCalledWith(expect.objectContaining({ scenario: "unavailable_sources" })))
    expect(await screen.findByText(/Inconclusive: evidence collection incomplete/)).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: /^Ideas/ }))
    expect(screen.getByText(/does not support a plan/)).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: /^Sources \d/ }))
    expect(screen.getByText(/prometheus timeout/i)).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Close the example" }))
    expect(screen.getByRole("heading", { name: "No task yet" })).toBeInTheDocument()
  })

  it("gives a task at its limit more questions, and stops it keeping what it found", async () => {
    const task = (status: string, total: number) =>
      new AgentTaskDetail({
        taskId: "at-1",
        status,
        conclusion: "It can't tell.",
        accounting: new AgentBudgetAccountingProto({ spentToolQueries: 4, totalToolQueries: total, spentIterations: 6, totalIterations: 6 }),
      })
    const client: BoundedAgentClient = {
      listAgentTasks: vi.fn().mockResolvedValue({
        tasks: [new AgentTaskSummary({ taskId: "at-1", objective: "Why search is behind", status: "budget_exhausted", spentToolQueries: 4, totalToolQueries: 4 })],
        allowlistBoundaryNote: "",
        evidenceHonestyNote: "",
      }),
      getAgentTask: vi.fn().mockResolvedValue({ task: task("budget_exhausted", 4) }),
      continueAgentTask: vi.fn().mockResolvedValue({ task: task("running", 6) }),
      cancelAgentTask: vi.fn().mockResolvedValue({ task: task("cancelled", 6) }),
      evaluateAgentFixture: vi.fn(),
    }
    const user = userEvent.setup()
    render(<AgentTaskWorkbench client={client} />)

    expect(await screen.findByText("1 task. One is at its limit.")).toBeInTheDocument()
    await user.click(await screen.findByRole("button", { name: "Give it 2 more questions" }))
    expect(await screen.findByText(/It has used 4 of 6/)).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Stop, keep what it has" }))
    expect(await screen.findByText("It is stopped. What it found is kept.")).toBeInTheDocument()
    expect(client.evaluateAgentFixture).not.toHaveBeenCalled()
  })
})
