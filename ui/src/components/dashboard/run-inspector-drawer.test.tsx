import { describe, expect, it, vi, beforeEach } from "vitest"
import { render, screen, fireEvent, waitFor } from "@testing-library/react"
import {
  GetRunInspectorResponse,
  RunInspectorNodeProto,
  NodePositionProto,
  RuntimeDerivedActionsProto,
  LinkedArtifactStateProto,
  RunJournalPageProto,
  TestRunRecordedInputsResponse,
  WorkflowTestStepPreviewProto,
  ForkWorkflowRunResponse,
  PromoteRunToTemplateDraftResponse,
} from "@/gen/paprika/workflows/v1/workflows_pb"

const mockClient = {
  getRunInspector: vi.fn(),
  testRunRecordedInputs: vi.fn(),
  forkWorkflowRun: vi.fn(),
  promoteRunToTemplateDraft: vi.fn(),
}

vi.mock("@connectrpc/connect", async () => {
  const actual = await vi.importActual<typeof import("@connectrpc/connect")>("@connectrpc/connect")
  return {
    ...actual,
    createPromiseClient: () => mockClient,
  }
})

vi.mock("@/lib/transport", () => ({
  createTransport: () => ({}),
}))

import { RunInspectorDrawer } from "./run-inspector-drawer"

describe("RunInspectorDrawer (#268)", () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockClient.getRunInspector.mockResolvedValue(
      new GetRunInspectorResponse({
        runId: "run-1843",
        namespace: "commerce",
        project: "checkout",
        phase: "waiting",
        pinnedWorkflowId: "canary-recovery",
        pinnedWorkflowVersion: 7,
        pinnedWorkflowTitle: "Canary recovery",
        newerDraftRevision: 8,
        draftIsolationNotice: "Draft r8 exists in Workflow Studio and does not rewrite this historical run pinned to v7.",
        dispatchedLiveCalls: 0,
        availableActions: new RuntimeDerivedActionsProto({
          canPause: true,
          canCancel: true,
          canResumeWait: true,
          canTestRecordedInputs: true,
          canForkRun: true,
          canCreateTemplate: true,
          derivationNotice: "Derived solely from authoritative runtime state, never from a checklist tick.",
        }),
        nodes: [
          new RunInspectorNodeProto({
            stepName: "collect-diff",
            title: "Release diff",
            kind: "action",
            order: 1,
            position: new NodePositionProto({ x: 80, y: 32, manual: true }),
            status: "completed",
            invocationId: "inv-collect-diff-1",
            inputsJson: '{"target":"checkout-api"}',
            outputsJson: '{"poolMax":5}',
            evidenceState: "present",
            evidenceNote: "Retained evidence available.",
            verificationState: "passed",
            recoveryState: "not_evaluated",
          }),
          new RunInspectorNodeProto({
            stepName: "apply-config",
            title: "Apply configuration",
            kind: "action",
            order: 2,
            position: new NodePositionProto({ x: 340, y: 32, manual: true }),
            status: "waiting",
            invocationId: "inv-apply-config-1",
            evidenceState: "missing",
            evidenceNote: "Waiting for operator approval.",
            verificationState: "not_run",
            recoveryState: "not_evaluated",
          }),
        ],
        linkedArtifacts: [
          new LinkedArtifactStateProto({
            kind: "evidence_checklist",
            id: "chk-284",
            title: "Canary checklist",
            attestationState: "attested_4_of_4",
            executionState: "waiting",
            recoveryState: "evaluated_separately",
          }),
        ],
        journalPage: new RunJournalPageProto({
          completeness: "partial",
          totalEvents: 42,
          nextPageToken: "20",
          historyStatusNotice: "Showing 1–20 of 42 retained journal events (partial).",
        }),
      })
    )
  })

  it("separates Inspect history, Test recorded inputs, Fork new run, and Create template draft", async () => {
    mockClient.testRunRecordedInputs.mockResolvedValue(
      new TestRunRecordedInputsResponse({
        sourceRunId: "run-1843",
        productionBlocked: true,
        dispatchedLive: 0,
        safetyNotice: "Preview · no production call",
        steps: [new WorkflowTestStepPreviewProto({ nodeId: "apply-config", kind: "action", effectStubbed: true, summary: "Stubbed mutation." })],
      })
    )
    mockClient.forkWorkflowRun.mockResolvedValue(
      new ForkWorkflowRunResponse({
        sourceRunId: "run-1843",
        forkedRunId: "run-1843-fork-1",
        freshInvocationCount: 2,
        forkBoundaryNotice: "Fresh run and invocation identities assigned.",
      })
    )
    mockClient.promoteRunToTemplateDraft.mockResolvedValue(
      new PromoteRunToTemplateDraftResponse({
        sourceRunId: "run-1843",
        draftWorkflowId: "canary-recovery-template-draft",
        draftRevision: 1,
        published: false,
        autoEnabled: false,
        boundaryNotice: "Template promotion creates an unpublished workflow draft (auto_enabled=false).",
      })
    )

    render(<RunInspectorDrawer namespace="commerce" project="checkout" runId="run-1843" />)
    await waitFor(() => expect(screen.getByTestId("run-inspector-panel")).toBeTruthy())

    expect(screen.getByText(/Draft r8 does not change this run/)).toBeTruthy()
    expect(screen.getByText(/attestation:attested_4_of_4/)).toBeTruthy()
    expect(screen.getByText(/journal:partial/)).toBeTruthy()

    // Test recorded inputs (stubbed, zero live calls)
    fireEvent.click(screen.getByRole("button", { name: "Test recorded inputs" }))
    await waitFor(() => expect(screen.getByTestId("run-inspector-test-result")).toBeTruthy())
    expect(screen.getByText(/production_blocked=true/)).toBeTruthy()

    // Fork new run (fresh identities)
    fireEvent.click(screen.getByRole("button", { name: "Fork new run" }))
    await waitFor(() => expect(screen.getByTestId("run-inspector-fork-result")).toBeTruthy())
    expect(screen.getByText(/run-1843-fork-1/)).toBeTruthy()

    // Create template draft (unpublished, disabled)
    fireEvent.click(screen.getByRole("button", { name: "Create template draft" }))
    await waitFor(() => expect(screen.getByTestId("run-inspector-template-result")).toBeTruthy())
    expect(screen.getByText(/published=false · auto_enabled=false/)).toBeTruthy()
  })
})
