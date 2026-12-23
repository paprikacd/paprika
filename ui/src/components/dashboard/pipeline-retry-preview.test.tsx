import { describe, expect, it, vi } from "vitest"
import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"

import { PipelineRetryPreviewPanel } from "@/components/dashboard/pipeline-retry-preview"
import {
  GetPipelineRetryPreviewResponse,
  PipelineRetryBlocker,
  PipelineRetryDisposition,
  PipelineRetryJobEvidence,
  PipelineRetryStepImpact,
  PipelineRetryStopCheck,
} from "@/gen/paprika/v1/api_pb"

function f27Preview(overrides: Partial<GetPipelineRetryPreviewResponse> = {}) {
  return new GetPipelineRetryPreviewResponse({
    pipelineNamespace: "payments",
    pipelineName: "pipe-281",
    pipelineUid: "uid-pipe-281-a",
    generation: BigInt(3),
    observedGeneration: BigInt(3),
    resourceVersion: "rv-opaque-42",
    currentExecutionId: "attempt-02",
    pipelinePhase: "Failed",
    selectedStep: "Deploy",
    selectedStepPhase: "Failed",
    eligible: true,
    isCancelledPipeline: false,
    preservedCount: 3,
    affectedCount: 3,
    rerunCount: 1,
    resetCount: 2,
    nextExecutionIdNote: "Assigned after acceptance",
    scopeNotice:
      "Ordinary pipeline step retry resets only the selected step and its transitive descendants on this Pipeline. It is distinct from application candidate verification retry (32-attempt limit).",
    steps: [
      new PipelineRetryStepImpact({
        name: "Build",
        currentPhase: "Succeeded",
        disposition: PipelineRetryDisposition.PRESERVED,
        reason: "Completed prerequisite preserved from the prior attempt.",
        isPrerequisite: true,
        hasPriorJob: true,
      }),
      new PipelineRetryStepImpact({
        name: "Test",
        currentPhase: "Succeeded",
        disposition: PipelineRetryDisposition.PRESERVED,
        reason: "Completed prerequisite preserved from the prior attempt.",
        isPrerequisite: true,
      }),
      new PipelineRetryStepImpact({
        name: "Lint",
        currentPhase: "Succeeded",
        disposition: PipelineRetryDisposition.PRESERVED,
        reason: "Completed prerequisite preserved from the prior attempt.",
        isPrerequisite: true,
      }),
      new PipelineRetryStepImpact({
        name: "Deploy",
        currentPhase: "Failed",
        disposition: PipelineRetryDisposition.RERUN,
        reason: "Selected step reruns in the new attempt.",
        selected: true,
        configuredRetries: 2,
        resetsRetryBudget: true,
        hasPriorJob: true,
      }),
      new PipelineRetryStepImpact({
        name: "Smoke",
        currentPhase: "Skipped",
        disposition: PipelineRetryDisposition.RESET,
        reason: "Transitive descendant of Deploy; resets to Pending.",
        configuredRetries: 1,
        resetsRetryBudget: true,
        hasPriorJob: false,
      }),
      new PipelineRetryStepImpact({
        name: "Verify",
        currentPhase: "Skipped",
        disposition: PipelineRetryDisposition.RESET,
        reason: "Transitive descendant of Deploy; resets to Pending.",
        resetsRetryBudget: true,
        hasPriorJob: false,
      }),
    ],
    stopCheck: new PipelineRetryStopCheck({
      executionNamespace: "jobs",
      passed: true,
      allJobsTerminal: true,
      activePodCount: 0,
      anyDeleting: false,
      evidenceUncertain: false,
      oldJobSummary: "Terminal confirmed",
      deletionSummary: "Complete",
      jobs: [
        new PipelineRetryJobEvidence({
          namespace: "jobs",
          name: "pipe-281-deploy",
          stepName: "Deploy",
          terminal: true,
          condition: "Failed",
          activePods: 0,
          deleting: false,
        }),
      ],
    }),
    ...overrides,
  })
}

describe("PipelineRetryPreviewPanel", () => {
  it("renders the F27 fixture ledger, stop-check evidence, and guarded CTA", async () => {
    const onConfirmRetry = vi.fn()
    render(
      <PipelineRetryPreviewPanel
        pipelineName="pipe-281"
        selectedStep="Deploy"
        preview={f27Preview()}
        loading={false}
        loadError={null}
        submitting={false}
        actionError={null}
        confirmedExecutionId={null}
        onRefresh={vi.fn()}
        onConfirmRetry={onConfirmRetry}
        onClose={vi.fn()}
      />
    )

    expect(screen.getByRole("heading", { name: "Try Deploy again" })).toBeInTheDocument()
    expect(screen.getByText(/^3 steps are kept, 3 run again\./)).toBeInTheDocument()
    expect(screen.getByText("Assigned after acceptance")).toBeInTheDocument()
    expect(screen.getByText("rv-opaque-42")).toBeInTheDocument()
    expect(screen.getByText("Terminal confirmed")).toBeInTheDocument()
    expect(screen.getByText("Complete")).toBeInTheDocument()
    expect(screen.getByText(/32-attempt limit/)).toBeInTheDocument()
    // Skipped Smoke/Verify have no invented Job rows.
    expect(screen.getByText("Jobs seen before (1)")).toBeInTheDocument()
    expect(screen.queryByText(/pipe-281-smoke/i)).not.toBeInTheDocument()

    const retryBtn = screen.getByRole("button", { name: "Run 3 steps again" })
    expect(retryBtn).toBeEnabled()
    await userEvent.click(retryBtn)
    expect(onConfirmRetry).toHaveBeenCalledTimes(1)
  })

  it("disables execution and surfaces blockers when stop checks fail or evidence is uncertain", () => {
    const blocked = f27Preview({
      eligible: false,
      blockers: [
        new PipelineRetryBlocker({
          code: "STOP_CHECK_UNCERTAIN",
          message: "cannot establish prior Job completion: API timeout",
        }),
      ],
      stopCheck: new PipelineRetryStopCheck({
        passed: false,
        evidenceUncertain: true,
        oldJobSummary: "Evidence unavailable",
        deletionSummary: "Uncertain",
        blockingReason: "cannot establish prior Job completion: API timeout",
      }),
    })

    render(
      <PipelineRetryPreviewPanel
        pipelineName="pipe-281"
        selectedStep="Deploy"
        preview={blocked}
        loading={false}
        loadError={null}
        submitting={false}
        actionError={null}
        confirmedExecutionId={null}
        onRefresh={vi.fn()}
        onConfirmRetry={vi.fn()}
        onClose={vi.fn()}
      />
    )

    expect(screen.getByRole("button", { name: "Cannot run again" })).toBeDisabled()
    expect(screen.getByText("Evidence unavailable")).toBeInTheDocument()
    expect(screen.getByText("Unknown")).toBeInTheDocument()
    expect(
      screen.getAllByText(/cannot establish prior Job completion/i).length
    ).toBeGreaterThan(0)
  })

  it("displays action-level error without implying retry started, and shows confirmed ID after acceptance", async () => {
    const onRefresh = vi.fn()
    const { rerender } = render(
      <PipelineRetryPreviewPanel
        pipelineName="pipe-281"
        selectedStep="Deploy"
        preview={f27Preview()}
        loading={false}
        loadError={null}
        submitting={false}
        actionError="pipeline status changed since retry preview (resource version mismatch)"
        confirmedExecutionId={null}
        onRefresh={onRefresh}
        onConfirmRetry={vi.fn()}
        onClose={vi.fn()}
      />
    )

    const alert = screen.getByRole("alert")
    expect(alert).toHaveTextContent("It did not start.")
    expect(alert).toHaveTextContent("resource version mismatch")
    expect(screen.queryByText(/running again/i)).not.toBeInTheDocument()

    await userEvent.click(screen.getByRole("button", { name: "Look again" }))
    expect(onRefresh).toHaveBeenCalledTimes(1)

    rerender(
      <PipelineRetryPreviewPanel
        pipelineName="pipe-281"
        selectedStep="Deploy"
        preview={f27Preview()}
        loading={false}
        loadError={null}
        submitting={false}
        actionError={null}
        confirmedExecutionId="retry-170000999"
        onRefresh={onRefresh}
        onConfirmRetry={vi.fn()}
        onClose={vi.fn()}
      />
    )

    expect(screen.getByRole("status")).toHaveTextContent("New execution ID: retry-170000999")
    expect(screen.getByRole("button", { name: "Started again" })).toBeDisabled()
  })
})
