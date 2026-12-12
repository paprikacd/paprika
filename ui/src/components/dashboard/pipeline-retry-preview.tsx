"use client"

import {
  AlertTriangle,
  CheckCircle2,
  Loader2,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  X,
} from "lucide-react"

import {
  PipelineRetryDisposition,
  type GetPipelineRetryPreviewResponse,
  type PipelineRetryStepImpact,
} from "@/gen/paprika/v1/api_pb"
import { phaseLabel, phaseTone } from "@/app/dashboard/pipelines/pipeline-model"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { StatusGlyph, StatusPill } from "@/components/ui/status-chip"
import type { StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

interface PipelineRetryPreviewPanelProps {
  pipelineName: string
  selectedStep: string
  preview: GetPipelineRetryPreviewResponse | null
  loading: boolean
  loadError: string | null
  submitting: boolean
  actionError: string | null
  confirmedExecutionId: string | null
  onRefresh: () => void
  onConfirmRetry: () => void
  onClose: () => void
  onSelectStep?: (stepName: string) => void
  className?: string
}

function dispositionLabel(disposition: PipelineRetryDisposition): string {
  switch (disposition) {
    case PipelineRetryDisposition.RERUN:
      return "Rerun"
    case PipelineRetryDisposition.RESET:
      return "Reset"
    case PipelineRetryDisposition.PRESERVED:
      return "Preserved"
    default:
      return "Unknown"
  }
}

function dispositionBadgeClass(disposition: PipelineRetryDisposition): string {
  switch (disposition) {
    case PipelineRetryDisposition.RERUN:
      return "border-status-progressing-line bg-status-progressing-fill text-status-progressing-text"
    case PipelineRetryDisposition.RESET:
      return "border-status-degraded-line bg-status-degraded-fill text-status-degraded-text"
    default:
      return "border-rule bg-inset text-neutral-700"
  }
}

function stopCheckTone(preview: GetPipelineRetryPreviewResponse): {
  tone: StatusTone
  label: string
} {
  const sc = preview.stopCheck
  if (!sc || sc.evidenceUncertain) {
    return { tone: "degraded", label: "Uncertain" }
  }
  if (!sc.passed) {
    return { tone: "failed", label: "Blocked" }
  }
  return { tone: "healthy", label: "Confirmed" }
}

function stepResultText(phase: string): string {
  if (phase === "Succeeded") return "Passed"
  return phaseLabel(phase)
}

function StepBudgetText({ step }: { step: PipelineRetryStepImpact }) {
  if (!step.resetsRetryBudget) {
    return <span className="text-neutral-600">Preserved</span>
  }
  if (step.configuredRetries <= 0) {
    return <span className="text-neutral-700">Resets (0 auto retries)</span>
  }
  return (
    <span className="text-neutral-800">
      Resets ({step.configuredRetries}{" "}
      {step.configuredRetries === 1 ? "auto retry" : "auto retries"})
    </span>
  )
}

export function PipelineRetryPreviewPanel({
  pipelineName,
  selectedStep,
  preview,
  loading,
  loadError,
  submitting,
  actionError,
  confirmedExecutionId,
  onRefresh,
  onConfirmRetry,
  onClose,
  onSelectStep,
  className,
}: PipelineRetryPreviewPanelProps) {
  const stopBadge = preview ? stopCheckTone(preview) : null
  const affectedCount = preview?.affectedCount ?? 0
  const preservedCount = preview?.preservedCount ?? 0
  const canExecute =
    Boolean(preview?.eligible) &&
    !loading &&
    !submitting &&
    !loadError &&
    !confirmedExecutionId
  const affectedWord = affectedCount === 1 ? "step" : "steps"

  return (
    <Blueprint className={cn("overflow-hidden", className)}>
      <BoardHeader
        title={`Review retry · ${selectedStep}`}
        meta={
          preview
            ? `${preservedCount} preserved · ${affectedCount} affected`
            : loading
              ? "Inspecting retry impact…"
              : "Preview unavailable"
        }
        actions={
          <Button
            type="button"
            variant="ghost"
            size="sm"
            aria-label="Close retry review"
            className="h-7 px-1.5 text-neutral-600"
            onClick={onClose}
          >
            <X aria-hidden className="size-3.5" />
          </Button>
        }
      />

      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule bg-inset/40 px-3.5 py-2 sm:px-4">
        <p className="font-mono text-meta text-neutral-600">
          {preview
            ? `${preview.pipelineName || pipelineName}${preview.currentExecutionId ? ` · ${preview.currentExecutionId}` : ""}`
            : pipelineName}
        </p>
        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="h-7 gap-1 px-2 text-note"
            disabled={loading || submitting}
            onClick={onRefresh}
          >
            <RefreshCw
              aria-hidden
              className={cn("size-3", loading && "animate-spin")}
            />
            Refresh
          </Button>
          <Button
            type="button"
            variant="default"
            size="sm"
            className="gap-1.5 text-primary-foreground"
            disabled={!canExecute}
            onClick={onConfirmRetry}
          >
            {submitting ? (
              <Loader2 aria-hidden className="size-3 animate-spin" />
            ) : (
              <RotateCcw aria-hidden className="size-3" />
            )}
            {submitting
              ? "Submitting retry…"
              : confirmedExecutionId
                ? "Retry accepted"
                : preview && preview.eligible
                  ? `Retry ${affectedCount} ${affectedWord}`
                  : "Retry blocked"}
          </Button>
        </div>
      </div>

      <div className="space-y-4 p-3.5 sm:p-4">
        {confirmedExecutionId ? (
          <div
            role="status"
            aria-live="polite"
            className="flex flex-wrap items-start gap-2.5 border border-status-healthy-line bg-status-healthy-fill px-3 py-2.5 text-note text-status-healthy-text"
          >
            <CheckCircle2 aria-hidden className="mt-0.5 size-4 flex-none" />
            <div className="min-w-0">
              <p className="font-semibold">Retry accepted</p>
              <p className="mt-0.5 font-mono text-meta break-all">
                New execution ID: {confirmedExecutionId}
              </p>
            </div>
          </div>
        ) : null}

        {actionError ? (
          <div
            role="alert"
            className="flex flex-wrap items-start justify-between gap-2 border border-status-failed-line bg-status-failed-fill px-3 py-2.5 text-note text-status-failed-text"
          >
            <div className="flex min-w-0 items-start gap-2">
              <AlertTriangle aria-hidden className="mt-0.5 size-4 flex-none" />
              <div className="min-w-0">
                <p className="font-semibold">Retry not started</p>
                <p className="mt-0.5 break-words">{actionError}</p>
              </div>
            </div>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-7 flex-none border-status-failed-line bg-card text-note text-status-failed-text hover:bg-card/80"
              disabled={loading || submitting}
              onClick={onRefresh}
            >
              Refresh preview
            </Button>
          </div>
        ) : null}

        {loadError ? (
          <div
            role="alert"
            className="flex flex-wrap items-center justify-between gap-2 border border-status-failed-line bg-status-failed-fill px-3 py-2.5 text-note text-status-failed-text"
          >
            <span className="min-w-0 break-words">
              Failed to load retry preview: {loadError}
            </span>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-7 flex-none text-note"
              onClick={onRefresh}
            >
              Try again
            </Button>
          </div>
        ) : null}

        {loading && !preview ? (
          <div className="space-y-2.5" role="status">
            <p className="sr-only">Loading retry impact preview for {selectedStep}</p>
            <div className="h-16 animate-pulse bg-inset" />
            <div className="h-36 animate-pulse bg-inset" />
          </div>
        ) : preview ? (
          <>
            {!preview.eligible && preview.blockers.length > 0 ? (
              <div
                role="alert"
                className="border border-status-degraded-line bg-status-degraded-fill px-3 py-2.5 text-note text-status-degraded-text"
              >
                <div className="flex items-start gap-2">
                  <ShieldAlert aria-hidden className="mt-0.5 size-4 flex-none" />
                  <div className="min-w-0 flex-1 space-y-1">
                    <p className="font-semibold">
                      {preview.isCancelledPipeline
                        ? "Cancelled pipelines cannot be retried in place"
                        : "Retry is currently blocked"}
                    </p>
                    <ul className="space-y-1">
                      {preview.blockers.map((blocker, idx) => (
                        <li
                          key={`${blocker.code}-${blocker.stepName}-${idx}`}
                          className="flex flex-wrap items-center gap-x-2 gap-y-1"
                        >
                          <span className="break-words">{blocker.message}</span>
                          {blocker.stepName &&
                          blocker.stepName !== selectedStep &&
                          onSelectStep ? (
                            <button
                              type="button"
                              onClick={() => onSelectStep(blocker.stepName)}
                              className="font-mono text-meta underline underline-offset-2 hover:opacity-80"
                            >
                              Inspect {blocker.stepName}
                            </button>
                          ) : null}
                        </li>
                      ))}
                    </ul>
                  </div>
                </div>
              </div>
            ) : null}

            <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_290px]">
              <div className="min-w-0 space-y-4">
                <section
                  aria-labelledby="retry-scope-heading"
                  className="border border-rule bg-card"
                >
                  <div className="border-b border-rule bg-inset/60 px-3 py-1.5">
                    <h3
                      id="retry-scope-heading"
                      className="font-cond text-meta font-semibold tracking-[0.06em] text-neutral-700 uppercase"
                    >
                      Retry scope
                    </h3>
                  </div>
                  <dl className="grid grid-cols-2 gap-x-4 gap-y-2.5 px-3 py-2.5 sm:grid-cols-4">
                    <div className="min-w-0">
                      <dt className="text-meta text-neutral-500">Pipeline</dt>
                      <dd className="mt-0.5 truncate font-mono text-note font-medium text-neutral-900">
                        {preview.pipelineName || pipelineName}
                      </dd>
                    </div>
                    <div className="min-w-0">
                      <dt className="text-meta text-neutral-500">Attempt</dt>
                      <dd className="mt-0.5 truncate font-mono text-note font-medium text-neutral-900">
                        {preview.currentExecutionId || "—"}
                      </dd>
                    </div>
                    <div className="min-w-0">
                      <dt className="text-meta text-neutral-500">Mode</dt>
                      <dd className="mt-0.5 text-note font-medium text-neutral-900">
                        Scoped retry
                      </dd>
                    </div>
                    <div className="min-w-0">
                      <dt className="text-meta text-neutral-500">
                        New execution ID
                      </dt>
                      <dd className="mt-0.5 text-note font-medium text-neutral-900">
                        {preview.nextExecutionIdNote ||
                          "Assigned after acceptance"}
                      </dd>
                    </div>
                  </dl>
                  <div className="border-t border-rule/70 bg-inset/30 px-3 py-1.5 font-mono text-meta text-neutral-600 break-all">
                    Bound snapshot · gen {preview.observedGeneration.toString()}/
                    {preview.generation.toString()}
                    {preview.pipelineUid ? ` · uid ${preview.pipelineUid}` : ""}
                    {preview.resourceVersion
                      ? ` · rv ${preview.resourceVersion}`
                      : ""}
                  </div>
                </section>

                <section
                  aria-labelledby="retry-ledger-heading"
                  className="border border-rule bg-card"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule bg-inset/60 px-3 py-1.5">
                    <h3
                      id="retry-ledger-heading"
                      className="font-cond text-meta font-semibold tracking-[0.06em] text-neutral-700 uppercase"
                    >
                      Execution ledger ({preview.steps.length})
                    </h3>
                    <span className="font-mono text-meta text-neutral-600">
                      {preservedCount} preserved · {affectedCount} affected
                    </span>
                  </div>

                  {/* Desktop table */}
                  <div className="hidden overflow-x-auto sm:block">
                    <table className="w-full border-collapse text-left text-note">
                      <thead>
                        <tr className="border-b border-rule bg-inset/30 text-meta font-medium text-neutral-600">
                          <th scope="col" className="w-9 px-3 py-1.5">
                            #
                          </th>
                          <th scope="col" className="px-3 py-1.5">
                            Step
                          </th>
                          <th scope="col" className="px-3 py-1.5">
                            Result
                          </th>
                          <th scope="col" className="px-3 py-1.5">
                            Disposition
                          </th>
                          <th scope="col" className="px-3 py-1.5">
                            Retry budget
                          </th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-rule/70">
                        {preview.steps.map((step, index) => (
                          <tr
                            key={step.name}
                            className={cn(
                              step.selected &&
                                "bg-status-progressing-fill/60 shadow-[inset_3px_0_0_0_var(--color-primary)]"
                            )}
                          >
                            <td className="px-3 py-2 font-mono text-meta text-neutral-500">
                              {index + 1}
                            </td>
                            <td className="px-3 py-2">
                              <div className="flex items-center gap-1.5">
                                {onSelectStep && !step.selected ? (
                                  <button
                                    type="button"
                                    onClick={() => onSelectStep(step.name)}
                                    className="font-medium text-neutral-900 underline-offset-2 hover:underline"
                                  >
                                    {step.name}
                                  </button>
                                ) : (
                                  <span className="font-semibold text-neutral-900">
                                    {step.name}
                                  </span>
                                )}
                                {step.selected ? (
                                  <span className="rounded-[2px] border border-status-progressing-line bg-card px-1 py-px font-mono text-[10px] font-semibold text-status-progressing-text uppercase">
                                    Selected
                                  </span>
                                ) : null}
                              </div>
                              <p className="mt-0.5 text-meta text-neutral-600">
                                {step.reason}
                              </p>
                            </td>
                            <td className="px-3 py-2 whitespace-nowrap">
                              <StatusPill
                                tone={phaseTone(step.currentPhase)}
                                label={stepResultText(step.currentPhase)}
                              />
                            </td>
                            <td className="px-3 py-2 whitespace-nowrap">
                              <span
                                className={cn(
                                  "inline-flex items-center rounded-[2px] border px-1.5 py-px font-mono text-meta font-semibold",
                                  dispositionBadgeClass(step.disposition)
                                )}
                              >
                                {dispositionLabel(step.disposition)}
                              </span>
                            </td>
                            <td className="px-3 py-2 text-meta">
                              <StepBudgetText step={step} />
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>

                  {/* Mobile stacked ledger (zero horizontal overflow at 390px) */}
                  <ul className="divide-y divide-rule/70 sm:hidden">
                    {preview.steps.map((step, index) => (
                      <li
                        key={step.name}
                        className={cn(
                          "space-y-1.5 px-3 py-2.5",
                          step.selected &&
                            "bg-status-progressing-fill/60 shadow-[inset_3px_0_0_0_var(--color-primary)]"
                        )}
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex min-w-0 items-center gap-1.5">
                            <span className="font-mono text-meta text-neutral-500">
                              {index + 1}.
                            </span>
                            <span className="truncate text-note font-semibold text-neutral-900">
                              {step.name}
                            </span>
                          </div>
                          <div className="flex items-center gap-1.5">
                            <StatusPill
                              tone={phaseTone(step.currentPhase)}
                              label={stepResultText(step.currentPhase)}
                            />
                            <span
                              className={cn(
                                "inline-flex items-center rounded-[2px] border px-1.5 py-px font-mono text-meta font-semibold",
                                dispositionBadgeClass(step.disposition)
                              )}
                            >
                              {dispositionLabel(step.disposition)}
                            </span>
                          </div>
                        </div>
                        <p className="text-meta text-neutral-600">{step.reason}</p>
                        <p className="text-meta">
                          <span className="text-neutral-500">Budget: </span>
                          <StepBudgetText step={step} />
                        </p>
                      </li>
                    ))}
                  </ul>
                </section>
              </div>

              <div className="min-w-0 space-y-4">
                <section
                  aria-labelledby="stop-check-heading"
                  className="border border-rule bg-card"
                >
                  <div className="flex items-center justify-between gap-2 border-b border-rule bg-inset/60 px-3 py-1.5">
                    <h3
                      id="stop-check-heading"
                      className="font-cond text-meta font-semibold tracking-[0.06em] text-neutral-700 uppercase"
                    >
                      Stop-check
                    </h3>
                    {stopBadge ? (
                      <StatusPill
                        tone={stopBadge.tone}
                        label={stopBadge.label}
                      />
                    ) : null}
                  </div>
                  <dl className="divide-y divide-rule/70 text-note">
                    <div className="flex items-center justify-between gap-2 px-3 py-2">
                      <dt className="text-neutral-600">Old Job</dt>
                      <dd className="text-right font-mono text-meta font-medium text-neutral-900">
                        {preview.stopCheck?.oldJobSummary || "Unknown"}
                      </dd>
                    </div>
                    <div className="flex items-center justify-between gap-2 px-3 py-2">
                      <dt className="text-neutral-600">Active Pods</dt>
                      <dd className="text-right font-mono text-meta font-medium text-neutral-900">
                        {preview.stopCheck?.evidenceUncertain
                          ? "Unknown"
                          : String(preview.stopCheck?.activePodCount ?? 0)}
                      </dd>
                    </div>
                    <div className="flex items-center justify-between gap-2 px-3 py-2">
                      <dt className="text-neutral-600">Deletion</dt>
                      <dd className="text-right font-mono text-meta font-medium text-neutral-900">
                        {preview.stopCheck?.deletionSummary || "Uncertain"}
                      </dd>
                    </div>
                  </dl>

                  {preview.stopCheck?.blockingReason ? (
                    <p className="border-t border-status-failed-line/60 bg-status-failed-fill/70 px-3 py-2 text-meta text-status-failed-text break-words">
                      {preview.stopCheck.blockingReason}
                    </p>
                  ) : null}

                  {preview.stopCheck && preview.stopCheck.jobs.length > 0 ? (
                    <div className="border-t border-rule px-3 py-2">
                      <p className="text-meta font-medium text-neutral-600">
                        Observed prior Jobs ({preview.stopCheck.jobs.length})
                      </p>
                      <ul className="mt-1.5 space-y-1">
                        {preview.stopCheck.jobs.map((job) => (
                          <li
                            key={`${job.namespace}/${job.name}`}
                            className="flex items-center justify-between gap-2 font-mono text-meta text-neutral-700"
                          >
                            <span className="min-w-0 truncate" title={`${job.namespace}/${job.name}`}>
                              {job.stepName ? `${job.stepName} · ` : ""}
                              {job.name}
                            </span>
                            <span className="flex-none text-neutral-600">
                              {job.condition}
                              {job.activePods > 0 ? ` (${job.activePods})` : ""}
                            </span>
                          </li>
                        ))}
                      </ul>
                    </div>
                  ) : null}
                </section>

                <section
                  aria-labelledby="execution-impact-heading"
                  className="border border-rule bg-card"
                >
                  <div className="border-b border-rule bg-inset/60 px-3 py-1.5">
                    <h3
                      id="execution-impact-heading"
                      className="font-cond text-meta font-semibold tracking-[0.06em] text-neutral-700 uppercase"
                    >
                      Execution impact
                    </h3>
                  </div>
                  <div className="flex flex-wrap gap-2 p-3">
                    {preview.steps.map((step) => (
                      <div
                        key={step.name}
                        className={cn(
                          "flex min-w-[74px] flex-col items-center gap-1 border px-2 py-1.5 text-center",
                          step.disposition === PipelineRetryDisposition.RERUN
                            ? "border-primary bg-status-progressing-fill/50"
                            : step.disposition === PipelineRetryDisposition.RESET
                              ? "border-status-degraded-line bg-status-degraded-fill/40"
                              : "border-rule bg-inset/40"
                        )}
                      >
                        <StatusGlyph
                          tone={phaseTone(step.currentPhase)}
                          label={`${step.name}: ${stepResultText(step.currentPhase)}`}
                        />
                        <span className="max-w-[84px] truncate text-meta font-medium text-neutral-900">
                          {step.name}
                        </span>
                        <span className="font-mono text-[10px] text-neutral-600 uppercase">
                          {dispositionLabel(step.disposition)}
                        </span>
                      </div>
                    ))}
                  </div>
                </section>
              </div>
            </div>

            {preview.scopeNotice ? (
              <p className="border-t border-rule pt-2.5 text-meta text-neutral-600">
                {preview.scopeNotice}
              </p>
            ) : null}
          </>
        ) : null}
      </div>
    </Blueprint>
  )
}
