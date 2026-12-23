import { describe, expect, it, vi } from "vitest"
import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"

import { StepDetailPanel } from "@/components/dashboard/step-detail-panel"
import { ArtifactRef, Step, StepStatus } from "@/gen/paprika/v1/api_pb"

const buildStep = new Step({
  name: "unit-test",
  image: "ghcr.io/acme/test-runner:3.2",
  script: "",
  depends: [],
})

function renderPanel(props: Partial<Parameters<typeof StepDetailPanel>[0]> = {}) {
  return render(
    <StepDetailPanel
      step={buildStep}
      status={new StepStatus({ name: "unit-test", phase: "Running" })}
      logs={null}
      logsLoading={false}
      onRetry={vi.fn()}
      onSkip={vi.fn()}
      {...props}
    />
  )
}

describe("StepDetailPanel", () => {
  it("asks for a selection when no step is chosen", () => {
    renderPanel({ step: null, status: null })
    expect(screen.getByText("Choose a step to see its log.")).toBeInTheDocument()
  })

  it("names the step and states its phase in words", () => {
    renderPanel({ status: new StepStatus({ name: "unit-test", phase: "Skipped" }) })
    expect(
      screen.getByRole("heading", { name: "unit-test" })
    ).toBeInTheDocument()
    expect(screen.getByText("Skipped")).toBeInTheDocument()
  })

  it("labels the log region and renders the log text", () => {
    renderPanel({ logs: "ok checkout/cart 0.42s" })
    const region = screen.getByRole("region", { name: /log of unit-test/i })
    expect(region).toHaveTextContent("ok checkout/cart 0.42s")
  })

  it("says so rather than showing an empty pane when there are no logs", () => {
    renderPanel()
    expect(screen.getByText("No log for this step.")).toBeInTheDocument()
  })

  it("omits the resources when PIPELINE_RUNS cannot supply them", async () => {
    renderPanel({ resourceLabel: null })
    await userEvent.click(screen.getByRole("button", { name: "Setup" }))
    expect(screen.queryByText(/CPU/)).not.toBeInTheDocument()
    expect(screen.getByText(/ghcr\.io\/acme\/test-runner:3\.2/)).toBeInTheDocument()
  })

  it("shows the resources when the run record supplies them", async () => {
    renderPanel({ resourceLabel: "4 CPU / 8 GiB" })
    await userEvent.click(screen.getByRole("button", { name: "Setup" }))
    expect(screen.getByText(/4 CPU \/ 8 GiB/)).toBeInTheDocument()
  })

  it("only offers another try on a failed step, and calls back when used", async () => {
    const onRetry = vi.fn()
    const { rerender } = renderPanel({ onRetry })
    expect(screen.getByRole("button", { name: "Try this step again" })).toBeDisabled()

    rerender(
      <StepDetailPanel
        step={buildStep}
        status={new StepStatus({ name: "unit-test", phase: "Failed" })}
        logs={null}
        logsLoading={false}
        onRetry={onRetry}
        onSkip={vi.fn()}
      />
    )
    const retry = screen.getByRole("button", { name: "Try this step again" })
    expect(retry).toBeEnabled()
    await userEvent.click(retry)
    expect(onRetry).toHaveBeenCalledTimes(1)
  })

  it("enables Retry for skipped steps by default and honors explicit retryDisabled/retryHint", () => {
    const { rerender } = renderPanel({
      status: new StepStatus({ name: "unit-test", phase: "Skipped" }),
    })
    expect(screen.getByRole("button", { name: "Try this step again" })).toBeEnabled()

    rerender(
      <StepDetailPanel
        step={buildStep}
        status={new StepStatus({ name: "unit-test", phase: "Cancelled" })}
        logs={null}
        logsLoading={false}
        onRetry={vi.fn()}
        onSkip={vi.fn()}
        retryDisabled
        retryLabel="Review retry"
        retryHint="Cancelled executions cannot be retried in place; start a new Pipeline instead."
        actionError="skip rejected by server"
      />
    )
    expect(screen.getByRole("button", { name: "Review retry" })).toBeDisabled()
    expect(
      screen.getByText(/Cancelled executions cannot be retried in place/i)
    ).toBeInTheDocument()
    expect(screen.getByRole("alert")).toHaveTextContent("skip rejected by server")
  })

  it("only offers Skip on a pending step, and calls back when used", async () => {
    const onSkip = vi.fn()
    renderPanel({
      status: new StepStatus({ name: "unit-test", phase: "Pending" }),
      onSkip,
    })
    const skip = screen.getByRole("button", { name: "Skip it" })
    expect(skip).toBeEnabled()
    await userEvent.click(skip)
    expect(onSkip).toHaveBeenCalledTimes(1)
  })

  it("offers full logs only when the caller can widen the tail", async () => {
    const onLoadFullLogs = vi.fn()
    const { rerender } = renderPanel()
    expect(screen.queryByRole("button", { name: /whole log/i })).not.toBeInTheDocument()

    rerender(
      <StepDetailPanel
        step={buildStep}
        status={new StepStatus({ name: "unit-test", phase: "Running" })}
        logs={null}
        logsLoading={false}
        onRetry={vi.fn()}
        onSkip={vi.fn()}
        onLoadFullLogs={onLoadFullLogs}
      />
    )
    await userEvent.click(screen.getByRole("button", { name: "Whole log" }))
    expect(onLoadFullLogs).toHaveBeenCalledTimes(1)
  })

  it("keeps the times under Setup and what the step made under Made", async () => {
    const artifact = new ArtifactRef({
      name: "test-report",
      kind: "configmap",
      reference: "configmap://reports/junit.json",
      phase: "Ready",
      producingStep: "unit-test",
    })
    renderPanel({
      status: new StepStatus({
        name: "unit-test",
        phase: "Succeeded",
        startedAt: BigInt(1_700_000_000),
        completedAt: BigInt(1_700_000_024),
      }),
      nowMs: 1_700_000_030_000,
      artifacts: [artifact],
      artifactDownloadUrls: new Map([["test-report", "data:application/json;base64,e30="]]),
    })
    await userEvent.click(screen.getByRole("button", { name: "Setup" }))
    expect(screen.getByTestId("step-setup")).toHaveTextContent(/Started.*Finished.*Took24s/)
    await userEvent.click(screen.getByRole("button", { name: /^Made\s*1$/ }))
    expect(screen.getByTestId("step-artifacts-section")).toBeInTheDocument()
    const downloadLink = screen.getByRole("link", { name: "Download test-report" })
    expect(downloadLink).toHaveAttribute("href", "data:application/json;base64,e30=")
  })
})
