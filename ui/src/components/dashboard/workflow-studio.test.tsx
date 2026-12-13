import { describe, expect, it, vi, beforeEach } from "vitest"
import { render, screen, fireEvent, waitFor } from "@testing-library/react"
import {
  WorkflowDefinitionDetail,
  WorkflowDefinitionSummary,
  WorkflowGraphSpecProto,
  WorkflowNodeSpecProto,
  NodePositionProto,
  ConditionNodeConfigProto,
  PinnedActionAllowlistEntry,
  WorkflowValidationResultProto,
  PublishedWorkflowVersionProto,
  ListWorkflowDefinitionsResponse,
  GetWorkflowDefinitionResponse,
  SaveWorkflowDraftResponse,
  ProposeWorkflowDiffResponse,
  WorkflowGraphDiffChangeProto,
  TestWorkflowDraftResponse,
  WorkflowTestStepPreviewProto,
} from "@/gen/paprika/workflows/v1/workflows_pb"

const mockClient = {
  listWorkflowDefinitions: vi.fn(),
  getWorkflowDefinition: vi.fn(),
  saveWorkflowDraft: vi.fn(),
  publishWorkflowVersion: vi.fn(),
  proposeWorkflowDiff: vi.fn(),
  testWorkflowDraft: vi.fn(),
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

import { WorkflowStudio } from "./workflow-studio"

function makeSampleDetail(): WorkflowDefinitionDetail {
  const draft = new WorkflowGraphSpecProto({
    schemaVersion: 1,
    title: "Canary recovery",
    description: "Investigate regression and apply guarded recovery.",
    nodes: [
      new WorkflowNodeSpecProto({
        id: "incident-trigger",
        title: "Incident trigger",
        kind: "trigger",
        order: 1,
        position: new NodePositionProto({ x: 240, y: 32, manual: true }),
      }),
      new WorkflowNodeSpecProto({
        id: "plan-ready",
        title: "Plan ready?",
        kind: "condition",
        order: 2,
        dependsOn: ["incident-trigger"],
        position: new NodePositionProto({ x: 240, y: 152, manual: true }),
        condition: new ConditionNodeConfigProto({
          expression: "investigate.planReady == true",
          trueTarget: "apply-config",
          falseTarget: "record-noop",
          unknownTarget: "capture-evidence",
          unknownLabel: "Needs evidence",
        }),
      }),
      new WorkflowNodeSpecProto({
        id: "apply-config",
        title: "Apply configuration",
        kind: "action",
        order: 3,
        dependsOn: ["plan-ready"],
        position: new NodePositionProto({ x: 60, y: 288, manual: true }),
        actionRef: new PinnedActionAllowlistEntry({
          actionId: "apply-config-change",
          version: 2,
          effectType: "mutate_config",
        }),
      }),
      new WorkflowNodeSpecProto({
        id: "record-noop",
        title: "Record no change",
        kind: "action",
        order: 4,
        dependsOn: ["plan-ready"],
        position: new NodePositionProto({ x: 280, y: 288, manual: true }),
        actionRef: new PinnedActionAllowlistEntry({
          actionId: "record-note",
          version: 1,
          effectType: "read",
        }),
      }),
      new WorkflowNodeSpecProto({
        id: "capture-evidence",
        title: "Capture investigation",
        kind: "action",
        order: 5,
        dependsOn: ["plan-ready"],
        position: new NodePositionProto({ x: 500, y: 288, manual: true }),
        actionRef: new PinnedActionAllowlistEntry({
          actionId: "capture-casebook",
          version: 1,
          effectType: "read",
        }),
      }),
    ],
  })

  return new WorkflowDefinitionDetail({
    workflowId: "canary-recovery",
    namespace: "commerce",
    project: "checkout",
    draftRevision: 8,
    basedOnVersion: 7,
    draft,
    draftValidation: new WorkflowValidationResultProto({ valid: true, diagnostics: [] }),
    lastValidRevision: 8,
    lastValidSnapshot: draft,
    publishedVersions: [
      new PublishedWorkflowVersionProto({
        version: 7,
        digest: "sha256:abcdef1234567890",
        releaseNote: "Verified canary recovery v7",
        spec: draft,
      }),
    ],
  })
}

describe("WorkflowStudio (#266)", () => {
  beforeEach(() => {
    vi.clearAllMocks()
    const detail = makeSampleDetail()
    mockClient.listWorkflowDefinitions.mockResolvedValue(
      new ListWorkflowDefinitionsResponse({
        workflows: [
          new WorkflowDefinitionSummary({
            workflowId: "canary-recovery",
            namespace: "commerce",
            project: "checkout",
            title: "Canary recovery",
            draftRevision: 8,
            basedOnVersion: 7,
            latestPublishedVersion: 7,
            draftValid: true,
            nodeCount: 5,
          }),
        ],
      })
    )
    mockClient.getWorkflowDefinition.mockResolvedValue(
      new GetWorkflowDefinitionResponse({ workflow: detail })
    )
  })

  it("edits one canonical draft across Canvas, Outline, and Source while retaining invalid source work", async () => {
    render(<WorkflowStudio namespace="commerce" project="checkout" />)

    await waitFor(() => {
      expect(screen.getByTestId("workflow-studio-canvas")).toBeTruthy()
    })

    // Switch to Outline and add a step via non-drag keyboard-accessible controls.
    fireEvent.click(screen.getByRole("tab", { name: "outline" }))
    expect(screen.getByTestId("workflow-studio-outline")).toBeTruthy()

    fireEvent.click(screen.getByRole("button", { name: "+wait" }))
    expect(screen.getAllByText(/wait-6/).length).toBeGreaterThanOrEqual(2)

    // Switch to Source and verify canonical draft already includes wait-6.
    fireEvent.click(screen.getByRole("tab", { name: "source" }))
    const editor = screen.getByTestId("workflow-studio-source") as HTMLTextAreaElement
    expect(editor.value).toContain("wait-6")

    // Enter invalid JSON — retained in editor without crashing while showing last valid preview recovery!
    fireEvent.change(editor, { target: { value: "{ broken json" } })
    expect(screen.getByText(/Parse error \(retained in editor\)/)).toBeTruthy()
    expect(screen.getByText(/Last valid preview preserved/)).toBeTruthy()
  })

  it("keeps AI proposal Apply strictly draft-only and runs stubbed Test preview", async () => {
    const detail = makeSampleDetail()
    mockClient.proposeWorkflowDiff.mockResolvedValue(
      new ProposeWorkflowDiffResponse({
        proposalId: "prop-a1b2c3",
        workflowId: "canary-recovery",
        baseDraftRevision: 8,
        summary: "Proposed 1 inspectable change to draft revision 8.",
        boundaryNotice: "Applying an AI proposal edits only the working draft. Test, Publish, and Run remain separate explicit actions.",
        changes: [
          new WorkflowGraphDiffChangeProto({
            category: "node",
            operation: "add",
            targetId: "review-change",
            summary: "Insert human review wait step before mutating dispatch",
            riskLevel: "low",
          }),
        ],
        proposedDraft: detail.draft,
      })
    )
    mockClient.testWorkflowDraft.mockResolvedValue(
      new TestWorkflowDraftResponse({
        workflowId: "canary-recovery",
        draftRevision: 8,
        valid: true,
        productionBlocked: true,
        safetyNotice: "Test workflow preview · no production call",
        branchScenario: "true",
        steps: [
          new WorkflowTestStepPreviewProto({
            nodeId: "apply-config",
            kind: "action",
            status: "stubbed_ok",
            effectType: "mutate_config",
            effectStubbed: true,
            summary: "Stubbed mutate_config effect — no live cluster mutation performed.",
          }),
        ],
      })
    )

    render(<WorkflowStudio namespace="commerce" project="checkout" />)
    await waitFor(() => expect(screen.getByTestId("workflow-studio-canvas")).toBeTruthy())

    // Propose AI diff and inspect before Apply.
    fireEvent.change(screen.getByLabelText(/Describe a workflow or propose a change/i), {
      target: { value: "Add human approval gate" },
    })
    fireEvent.click(screen.getByRole("button", { name: "Draft with AI" }))
    await waitFor(() => expect(screen.getByTestId("workflow-ai-proposal")).toBeTruthy())
    expect(screen.getByText(/Insert human review wait step/)).toBeTruthy()
    expect(mockClient.saveWorkflowDraft).not.toHaveBeenCalled()
    expect(mockClient.publishWorkflowVersion).not.toHaveBeenCalled()

    // Apply edits draft only; does NOT auto-save or auto-publish.
    fireEvent.click(screen.getByRole("button", { name: "Apply to draft" }))
    expect(screen.getByText(/Applied AI diff to working draft only/)).toBeTruthy()
    expect(mockClient.saveWorkflowDraft).not.toHaveBeenCalled()

    // Test preview runs with production calls blocked.
    fireEvent.click(screen.getByRole("button", { name: "Test workflow" }))
    await waitFor(() => expect(screen.getByTestId("workflow-test-preview")).toBeTruthy())
    expect(screen.getByText(/no production call/i)).toBeTruthy()
  })

  it("surfaces revision conflict recovery when SaveWorkflowDraft reports a conflict", async () => {
    const serverDetail = makeSampleDetail()
    serverDetail.draftRevision = 9
    mockClient.saveWorkflowDraft.mockResolvedValueOnce(
      new SaveWorkflowDraftResponse({
        conflict: true,
        serverRevision: 9,
        conflictMessage: "expected revision 8, current revision is 9",
        workflow: serverDetail,
      })
    )

    render(<WorkflowStudio namespace="commerce" project="checkout" />)
    await waitFor(() => expect(screen.getByTestId("workflow-studio-canvas")).toBeTruthy())

    fireEvent.click(screen.getByRole("button", { name: "Save draft" }))
    await waitFor(() => expect(screen.getByText(/Draft revision conflict \(server is at r9\)/)).toBeTruthy())
    expect(screen.getByRole("button", { name: "Reload server draft" })).toBeTruthy()
    expect(screen.getByRole("button", { name: /Rebase & retry save on r9/ })).toBeTruthy()
  })
})
