import { describe, expect, it, vi, beforeEach } from "vitest"
import { render, screen, fireEvent } from "@testing-library/react"
import {
  ListEffectInvocationsResponse,
  EvaluateEffectSafetyScenarioResponse,
  EffectInvocationDetail,
  EffectInvocationSummary,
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
    expect(await screen.findByRole("heading", { name: "No effect yet" })).toBeTruthy()
    expect(mockClient.evaluateEffectSafetyScenario).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole("button", { name: /It is right, but by whom/ }))
    expect(await screen.findByText(/This is an example/)).toBeTruthy()
    expect(screen.getByText(/nothing proves that this run did it\./)).toBeTruthy()
    expect(screen.getByText(/opk-deadbeef1234/)).toBeTruthy()
    expect(screen.getByText(/paprika-jobs/)).toBeTruthy()
    // Nobody can settle a made-up effect.
    expect(screen.queryByRole("button", { name: "Settle it" })).toBeNull()

    fireEvent.click(screen.getByRole("button", { name: /^Safety tests/ }))
    expect(screen.getByTestId("effect-safety-scenario")).toBeTruthy()
    expect(screen.getByText("Held")).toBeTruthy()
    expect(screen.getByText(/a namespace of its own/)).toBeTruthy()

    fireEvent.click(screen.getByRole("button", { name: "Close the example" }))
    expect(screen.getByRole("heading", { name: "No effect yet" })).toBeTruthy()
  })

  it("settles an effect that never answered with what a person found", async () => {
    const lost = {
      invocationId: "inv-1",
      phase: "outcome_unknown",
      attribution: "uncertain_preserved",
      actionCompletion: "outcome_unknown",
    }
    mockClient.listEffectInvocations.mockResolvedValue(
      new ListEffectInvocationsResponse({
        invocations: [new EffectInvocationSummary({ ...lost, actionId: "paprika.restart-workload", actionVersion: 1 })],
      })
    )
    const detail = { ...lost, operationKey: "op-1", actionRef: new PinnedActionAllowlistEntry({ actionId: "paprika.restart-workload", version: 1 }) }
    mockClient.getEffectInvocation.mockResolvedValue({ invocation: new EffectInvocationDetail(detail) })
    mockClient.reconcileEffectInvocation.mockResolvedValue({
      invocation: new EffectInvocationDetail({
        ...detail,
        phase: "action_completed",
        attribution: "attributed_to_this_invocation",
        actionCompletion: "completed",
      }),
      decision: new EffectReconcileDecisionProto({ summary: "The receipt matches." }),
    })

    render(<EffectReconciliationPanel namespace="commerce" project="checkout" />)
    expect(await screen.findByText("1 effect: 1 never answered.")).toBeTruthy()
    fireEvent.click(await screen.findByLabelText("A receipt with the same key"))
    fireEvent.change(screen.getByLabelText(/Receipt id/), { target: { value: " rs-7 " } })
    fireEvent.click(screen.getByRole("button", { name: "Settle it" }))

    expect(await screen.findByText("The receipt matches.")).toBeTruthy()
    expect(mockClient.reconcileEffectInvocation).toHaveBeenCalledWith(
      expect.objectContaining({
        invocationId: "inv-1",
        providerReceiptFound: true,
        providerReceiptId: "rs-7",
        providerReceiptOperationKey: "op-1",
        providerConfirmedNotApplied: false,
      })
    )
    expect(screen.getByText("1 effect: 1 proved.")).toBeTruthy()
    expect(screen.queryByRole("button", { name: "Settle it" })).toBeNull()
  })
})
