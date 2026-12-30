import { render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

const mockClient = { getAgentOpsBoard: vi.fn(), steerAgentOps: vi.fn(), createSamplingWindowComparison: vi.fn() }

vi.mock("@connectrpc/connect", () => ({ createPromiseClient: () => mockClient }))
vi.mock("@/lib/transport", () => ({ createTransport: () => ({}) }))

import { AgentOpsSupervisionWorkbench } from "./agent-ops-supervision-workbench"

const stream = (streamId: string, role: string, state: string, availableActions: string[]) => ({
  streamId, role, state, availableActions, taskTitle: streamId, linkedAgentTaskId: "", linkedRunId: "", outputEvidenceId: "",
  outputSummary: "", sourceIdentity: "", queriesUsed: 1, queryBudgetLimit: 4, inFlightPreserved: false, uncertainEffectIds: [], x: 0, y: 0, namespace: "commerce", project: "commerce",
})
const board = (...streams: ReturnType<typeof stream>[]) => ({
  incidentCaseId: "", objective: "", runState: "active", queryBudgetUsed: 0, queryBudgetLimit: 0, continuationCount: 0,
  selectedWorkItemId: "", snapshotLabel: "", budgetNotice: "", conflicts: [], streams,
})
const run = (state: string, ...actions: string[]) => stream("wf-triage", "Workflow Run", state, ["inspect_receipt", ...actions])
const agent = (...actions: string[]) => stream("Why is it slow", "Bounded Agent", "running", ["inspect_receipt", ...actions])

describe("Agents, what a person can do", () => {
  beforeEach(() => vi.clearAllMocks())

  it("draws a button only where the server says that something can take it", async () => {
    mockClient.getAgentOpsBoard.mockResolvedValue({ board: board(run("completed")) })
    render(<AgentOpsSupervisionWorkbench namespace="" project="" />)
    await screen.findByRole("heading", { level: 1, name: "Agents" })
    expect(screen.queryByRole("button", { name: /Pause|Give|Stop/ })).not.toBeInTheDocument()
  })

  it("repeats what became of each, also of the one that was left as it was", async () => {
    const other = { ...run("running", "pause_run"), streamId: "wf-other", taskTitle: "wf-other", namespace: "payments", project: "ledger" }
    mockClient.getAgentOpsBoard.mockResolvedValue({ board: board(run("running", "pause_run", "cancel_branch"), other, agent("redirect_scope")) })
    mockClient.steerAgentOps.mockResolvedValue({
      board: board(run("paused", "cancel_branch"), other, agent("redirect_scope")),
      outcomes: [
        { streamId: "wf-triage", title: "wf-triage", changed: true, message: "Paused. No new step starts." },
        { streamId: "wf-other", title: "wf-other", changed: false, message: "You may not change this one." },
      ],
    })
    const user = userEvent.setup()
    render(<AgentOpsSupervisionWorkbench namespace="" project="" />)
    await user.click(await screen.findByRole("button", { name: "Pause 2 runs" }))
    const question = screen.getByRole("group", { name: "Pause 2 runs?" })
    expect(question).toHaveFocus()
    expect(within(question).getAllByRole("listitem").map((item) => item.textContent)).toEqual([
      "commerce: 1 run, wf-triage",
      "ledger (payments): 1 run, wf-other",
    ])
    expect(mockClient.steerAgentOps).not.toHaveBeenCalled()
    await user.click(within(question).getByRole("button", { name: "Pause them" }))
    expect(mockClient.steerAgentOps).toHaveBeenCalledWith(expect.objectContaining({ action: "pause_run", streamIds: ["wf-triage", "wf-other"] }))

    expect(await screen.findByText("wf-triage: Paused. No new step starts.")).toBeInTheDocument()
    expect(screen.getByText("Not changed. wf-other: You may not change this one.")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Let it go on again in Runs" })).toHaveAttribute("href", expect.stringMatching(/^\/dashboard\/pipelines\/runs\/?$/))
  })

  it("asks for four more questions without changing what the agent looks for", async () => {
    mockClient.getAgentOpsBoard.mockResolvedValue({ board: board(run("running"), agent("redirect_scope")) })
    mockClient.steerAgentOps.mockRejectedValue(new Error("Why is it slow: Its time is used up."))
    const user = userEvent.setup()
    render(<AgentOpsSupervisionWorkbench namespace="commerce" project="" />)
    await user.click(await screen.findByRole("button", { name: "Give one agent 4 more questions" }))

    expect(mockClient.steerAgentOps).toHaveBeenCalledWith({ namespace: "commerce", project: "", incidentCaseId: "", action: "redirect_scope", streamIds: ["Why is it slow"], extraBudget: 4 })
    expect(await screen.findByText("Why is it slow: Its time is used up.")).toBeInTheDocument()
  })

  it("names the run and says that stopping is for good before it stops anything", async () => {
    const triage = { ...run("running", "cancel_branch"), linkedAgentTaskId: "run-73fc" }
    mockClient.getAgentOpsBoard.mockResolvedValue({ board: board(triage, { ...run("running", "cancel_branch"), streamId: "wf-other", taskTitle: "wf-other" }) })
    mockClient.steerAgentOps.mockResolvedValue({ board: board(run("cancelled")), outcomes: [{ streamId: "wf-triage", title: "wf-triage", changed: true, message: "Stopped for good." }] })
    const user = userEvent.setup()
    render(<AgentOpsSupervisionWorkbench namespace="" project="" />)

    await user.click(await screen.findByRole("button", { name: "Stop this one" }))
    const question = screen.getByRole("group", { name: "Stop wf-triage?" })
    expect(question).toHaveFocus()
    expect(question).toHaveTextContent("run-73fc in commerce ends and can't be started again.")
    await user.click(within(question).getByRole("button", { name: "Keep it" }))
    expect(screen.queryByRole("group", { name: "Stop wf-triage?" })).not.toBeInTheDocument()

    // Picking another one takes the question away, so a yes can only mean the one it named.
    await user.click(screen.getByRole("button", { name: "Stop this one" }))
    await user.click(screen.getByRole("button", { name: /^wf-other/ }))
    expect(screen.queryByRole("button", { name: "Stop it for good" })).not.toBeInTheDocument()
    expect(mockClient.steerAgentOps).not.toHaveBeenCalled()

    await user.click(screen.getByRole("button", { name: /^wf-triage/ }))
    await user.click(screen.getByRole("button", { name: "Stop this one" }))
    await user.click(screen.getByRole("button", { name: "Stop it for good" }))
    expect(mockClient.steerAgentOps).toHaveBeenCalledWith(expect.objectContaining({ action: "cancel_branch", streamIds: ["wf-triage"] }))
    expect(await screen.findByText("wf-triage: Stopped for good.")).toBeInTheDocument()
  })
})
