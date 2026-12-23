import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import {
  PinnedActionRefProto,
  PinnedAgentConfigProto,
  PinnedWorkflowVersionProto,
  WorkflowCancellationRecordProto,
  WorkflowConditionDecisionProto,
  WorkflowFanInStateProto,
  WorkflowReplayPlanProto,
  WorkflowRunDetail,
  WorkflowRunJournalEntryProto,
  WorkflowRunSummary,
  WorkflowStepAttemptProto,
  WorkflowStepInvocationProto,
  WorkflowTriggerDeliveryProto,
  WorkflowTriggerPolicyProto,
  WorkflowWaitRecordProto,
  WorkflowWorkerLeaseProto,
} from "@/gen/paprika/v1/api_pb"
import { WorkflowRunsPanel, type WorkflowRunClient } from "./workflow-runs-panel"

function sampleRunDetail(): WorkflowRunDetail {
  return new WorkflowRunDetail({
    runId: "run-1843",
    namespace: "commerce",
    project: "payments",
    application: "checkout-api",
    scopeLabel: "checkout-api · Production / omega",
    phase: "waiting",
    paused: false,
    pinnedWorkflow: new PinnedWorkflowVersionProto({
      workflowId: "canary-recovery",
      version: 7,
      title: "Canary recovery",
    }),
    pinnedActions: [new PinnedActionRefProto({ actionId: "kubernetes.patch-env", version: 2 })],
    pinnedAgent: new PinnedAgentConfigProto({ agentId: "incident-investigator", modelId: "gemini-2.5-pro", toolPolicyVersion: "policy-v4", maxCalls: 12 }),
    triggerPolicy: new WorkflowTriggerPolicyProto({
      incidentCoalescing: "coalesce_open",
      resourceConcurrency: "forbid_overlap",
      resourceLockKey: "Deployment/commerce/checkout-api-canary",
    }),
    trigger: new WorkflowTriggerDeliveryProto({
      sourceEventId: "evt-1",
      triggerId: "canary-alert",
      incidentId: "INC-284",
    }),
    lease: new WorkflowWorkerLeaseProto({ fenceEpoch: BigInt(2), workerId: "controller-omega-0" }),
    invocations: [
      new WorkflowStepInvocationProto({
        stepName: "collect_metrics",
        kind: "action",
        invocationId: "inv-collect_metrics-1",
        logicalEffectId: "eff-run-1843-collect_metrics-inv-collect_metrics-1",
        status: "completed",
        completedResult: `{"canaryP95Ms":1240}`,
        attempts: [new WorkflowStepAttemptProto({ attemptId: "att-1", attemptNumber: 1, workerId: "controller-omega-0", fenceEpoch: BigInt(1), status: "succeeded" })],
      }),
      new WorkflowStepInvocationProto({
        stepName: "review_change",
        kind: "wait",
        invocationId: "inv-review_change-1",
        logicalEffectId: "eff-run-1843-review_change-inv-review_change-1",
        status: "waiting",
      }),
    ],
    conditions: [
      new WorkflowConditionDecisionProto({
        stepName: "plan_ready",
        expression: "plan.confidence >= 0.8",
        outcome: "unknown",
        evaluatedPath: "capture_investigation",
        missingInputs: ["trace_waits"],
      }),
    ],
    fanIns: [
      new WorkflowFanInStateProto({
        stepName: "investigate_cause",
        requiredInputs: ["collect_metrics"],
        optionalInputs: ["collect_traces"],
        completedRequired: { collect_metrics: "inv-collect_metrics-1" },
        failedOptional: ["collect_traces"],
        satisfied: true,
      }),
    ],
    waits: [
      new WorkflowWaitRecordProto({
        waitId: "wait-review_change-1",
        stepName: "review_change",
        kind: "human_review",
        status: "waiting",
        resumeToken: "rtok-single-use",
        correlationKey: "plan-42",
        payloadJson: `{"planId":"plan-42"}`,
      }),
    ],
    journalEntries: [
      new WorkflowRunJournalEntryProto({
        eventId: "wf-1",
        occurredAtUnixMs: BigInt(1_765_600_000_000),
        operation: "wait_opened",
        title: "Step review_change waiting (human_review)",
        status: "pending",
        projected: true,
      }),
    ],
    replayPlan: new WorkflowReplayPlanProto({
      alreadyCompletedSteps: ["collect_metrics"],
      waitingSteps: ["review_change"],
      nextSchedulableSteps: [],
      reissuedCallCount: 0,
    }),
  })
}

describe("WorkflowRunsPanel", () => {
  it("shows pinned versions, an unknown choice, joins and waits, and pauses, goes on and cancels", async () => {
    const detail = sampleRunDetail()
    const client: WorkflowRunClient = {
      listWorkflowRuns: vi.fn().mockResolvedValue({
        runs: [
          new WorkflowRunSummary({
            runId: "run-1843",
            workflowId: "canary-recovery",
            workflowVersion: 7,
            workflowTitle: "Canary recovery",
            phase: "waiting",
            incidentId: "INC-284",
            fenceEpoch: BigInt(2),
            activeWaits: 1,
            completedSteps: 1,
            totalSteps: 2,
          }),
        ],
        versionPinNotice: "Draft edits do not alter historical runs.",
        replayBoundaryNotice: "Replay never reissues calls.",
        cancellationBoundaryNotice: "Cancel separates uncertain effects from rollback.",
      }),
      getWorkflowRun: vi.fn().mockResolvedValue({
        run: detail,
        versionPinNotice: "Draft edits do not alter historical runs.",
        replayBoundaryNotice: "Replay never reissues calls.",
        cancellationBoundaryNotice: "Cancel separates uncertain effects from rollback.",
      }),
      holdWorkflowRun: vi.fn().mockResolvedValue({
        run: new WorkflowRunDetail({ ...detail, paused: true, phase: "paused" }),
      }),
      resumeWorkflowRun: vi.fn().mockResolvedValue({ run: detail }),
      resumeWorkflowWait: vi.fn().mockResolvedValue({
        run: new WorkflowRunDetail({
          ...detail,
          phase: "running",
          waits: [new WorkflowWaitRecordProto({ ...detail.waits[0], status: "resumed", consumedBy: "alice" })],
        }),
      }),
      cancelWorkflowRun: vi.fn().mockResolvedValue({
        run: new WorkflowRunDetail({
          ...detail,
          phase: "cancelled",
          cancellation: new WorkflowCancellationRecordProto({
            cancelledBy: "alice",
            reason: "Cancelled by operator in console",
            rollbackCompensation: "not_started",
            rollbackBoundaryNotice: "Rollback tracked separately.",
          }),
        }),
      }),
    }

    const user = userEvent.setup()
    render(<WorkflowRunsPanel namespace="commerce" project="payments" client={client} />)

    expect(await screen.findByText("One run. One is waiting.")).toBeInTheDocument()
    expect(await screen.findByText(/Calls made again so far: 0/)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Review change, wait, waiting" })).toHaveAttribute(
      "aria-pressed",
      "true",
    )

    await user.click(screen.getByRole("button", { name: "Setup" }))
    expect(screen.getByText("Version 7")).toBeInTheDocument()
    expect(screen.getByText("kubernetes.patch-env v2")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: /^Choices and joins\s*2$/ }))
    expect(screen.getByText("Can't tell")).toBeInTheDocument()
    expect(screen.getByText("Went on without: collect_traces")).toBeInTheDocument()
    expect(screen.getByText("Missing: trace_waits")).toBeInTheDocument()

    // Pause
    await user.click(screen.getByRole("button", { name: "Pause" }))
    await waitFor(() => expect(client.holdWorkflowRun).toHaveBeenCalledTimes(1))

    // Consume single-use resume token
    await user.click(screen.getByRole("button", { name: "Approve and go on" }))
    await waitFor(() => expect(client.resumeWorkflowWait).toHaveBeenCalledWith(expect.objectContaining({
      waitId: "wait-review_change-1",
      resumeToken: "rtok-single-use",
      expectedFenceEpoch: BigInt(2),
    })))

    // Cancel run separates rollback/compensation
    await user.click(screen.getByRole("button", { name: "Cancel run" }))
    await waitFor(() => expect(client.cancelWorkflowRun).toHaveBeenCalledTimes(1))
    expect(await screen.findByText(/Undoing it: not started/)).toBeInTheDocument()
  })
})
