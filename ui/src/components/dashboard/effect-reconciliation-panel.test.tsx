import { describe, expect, it, vi, beforeEach } from "vitest"
import { render, screen, fireEvent, waitFor } from "@testing-library/react"
import {
  ListEffectInvocationsResponse,
  EvaluateEffectSafetyScenarioResponse,
  EffectInvocationDetail,
  PinnedActionAllowlistEntry,
  TargetEffectBindingProto,
  EffectReconcileDecisionProto,
  EffectRetryClassificationProto,
} from "@/gen/paprika/workflows/v1/workflows_pb"

const mockClient = {
  listEffectInvocations: vi.fn(),
  getEffectInvocation: vi.fn(),
  reconcileEffectInvocation: vi.fn(),
  evaluateEffectSafetyScenario: vi.fn(),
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

import { EffectReconciliationPanel } from "./effect-reconciliation-panel"

describe("EffectReconciliationPanel (#267)", () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockClient.listEffectInvocations.mockResolvedValue(
      new ListEffectInvocationsResponse({ invocations: [] })
    )
  })

  it("never fabricates live invocations and evaluates desired-state-without-attribution safety scenario", async () => {
    mockClient.evaluateEffectSafetyScenario.mockResolvedValue(
      new EvaluateEffectSafetyScenarioResponse({
        scenario: "desired_state_without_attribution",
        passedInvariants: true,
        namespaceIsolated: true,
        summary: "Preserved outcome_unknown and desired_state_unattributed without matching receipt.",
        assertions: [
          "Lost response transitioned into outcome_unknown",
          "Distinguished target already at desired state from proof this invocation caused it",
        ],
        invocation: new EffectInvocationDetail({
          invocationId: "inv-unattr-2",
          operationKey: "opk-deadbeef1234",
          phase: "outcome_unknown",
          intentPersisted: true,
          attribution: "desired_state_unattributed",
          actionCompletion: "outcome_unknown",
          postChangeVerification: "passed",
          verificationSummary: "Target value matches desired config",
          recoveryOutcome: "inconclusive",
          recoverySummary: "Causal attribution unconfirmed",
          actionRef: new PinnedActionAllowlistEntry({ actionId: "apply-config-change", version: 3 }),
          binding: new TargetEffectBindingProto({
            targetCluster: "production/omega",
            targetNamespace: "commerce",
            targetKind: "Deployment",
            targetName: "checkout-api-canary",
            resourceRevision: "rv-4102",
            planHash: "sha256:plan-42",
            executionPolicy: "require_approval",
            jobExecutionNamespace: "paprika-jobs",
          }),
          reconciliations: [
            new EffectReconcileDecisionProto({
              attribution: "desired_state_unattributed",
              targetAlreadyDesiredState: true,
              safeToTransportRetry: false,
              resultingPhase: "outcome_unknown",
              summary: "Target is already at desired value without matching provider receipt.",
            }),
          ],
          retryClassification: new EffectRetryClassificationProto({
            allowed: false,
            nextTriggerKind: "blocked",
            reusesOperationKey: false,
            remainingAttempts: 2,
            reason: "Outcome is unknown; inspect receipts before retrying.",
          }),
        }),
      })
    )

    render(<EffectReconciliationPanel namespace="commerce" project="checkout" />)
    await waitFor(() => expect(screen.getByText(/No live target-bound effect invocations persisted/)).toBeTruthy())

    fireEvent.click(screen.getByRole("button", { name: "Unattributed desired state" }))
    await waitFor(() => expect(screen.getByTestId("effect-safety-scenario")).toBeTruthy())
    expect(screen.getByText(/Invariants passed/)).toBeTruthy()
    expect(screen.getByText(/Job NS isolated/)).toBeTruthy()
    expect(screen.getByText(/opk-deadbeef1234/)).toBeTruthy()
    expect(screen.getByText(/paprika-jobs/)).toBeTruthy()
  })
})
