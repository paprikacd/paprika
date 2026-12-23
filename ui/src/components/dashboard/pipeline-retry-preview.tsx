"use client"

import {
  PipelineRetryDisposition,
  type GetPipelineRetryPreviewResponse,
  type PipelineRetryStepImpact,
} from "@/gen/paprika/v1/api_pb"
import { phaseLabel, phaseMark } from "@/app/dashboard/pipelines/pipeline-model"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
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
      return "Runs again"
    case PipelineRetryDisposition.RESET:
      return "Starts over after it"
    case PipelineRetryDisposition.PRESERVED:
      return "Kept"
    default:
      return "Not known"
  }
}

function stopCheckMark(preview: GetPipelineRetryPreviewResponse): {
  tone: StatusTone
  label: string
} {
  const check = preview.stopCheck
  if (!check || check.evidenceUncertain) return { tone: "degraded", label: "Not certain" }
  if (!check.passed) return { tone: "failed", label: "Still in the way" }
  return { tone: "healthy", label: "Out of the way" }
}

function triesText(step: PipelineRetryStepImpact): string {
  if (!step.resetsRetryBudget) return "As before"
  if (step.configuredRetries <= 0) return "None on its own"
  return `${step.configuredRetries} on its own, counted afresh`
}

const HEAD = "h-9 pr-4 text-left text-note font-medium whitespace-nowrap text-muted-foreground"
const CELL = "py-2 pr-4 align-top text-(--text-secondary)"

/** What trying a step again would do, before it is done. Nothing changes until the button. */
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
  const affected = preview?.affectedCount ?? 0
  const kept = preview?.preservedCount ?? 0
  const canExecute =
    Boolean(preview?.eligible) &&
    !loading &&
    !submitting &&
    !loadError &&
    !confirmedExecutionId
  const stopMark = preview ? stopCheckMark(preview) : null
  const check = preview?.stopCheck

  return (
    <Section
      title={`Try ${selectedStep} again`}
      actions={
        <ConsoleButton tone="quiet" aria-label="Close retry review" onClick={onClose}>
          Close
        </ConsoleButton>
      }
      className={className}
    >
      <p className="text-(--text-secondary)">
        {preview
          ? `${kept} ${kept === 1 ? "step is" : "steps are"} kept, ${affected} ${affected === 1 ? "runs" : "run"} again. Nothing happens until you press the button.`
          : loading
            ? "Working out what would run again."
            : "What would run again is not known."}
      </p>

      {confirmedExecutionId ? (
        <p role="status" aria-live="polite" className="pt-3 font-medium">
          It is running again. New execution ID:{" "}
          <span className="font-mono text-note break-all">{confirmedExecutionId}</span>
        </p>
      ) : null}

      {actionError ? (
        <div role="alert" className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-3">
          <p className="min-w-0 text-status-failed-text">
            <b className="font-semibold">It did not start.</b> {actionError}
          </p>
          <ConsoleButton disabled={loading || submitting} onClick={onRefresh}>
            Look again
          </ConsoleButton>
        </div>
      ) : null}

      {loadError ? (
        <div role="alert" className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-3">
          <p className="min-w-0 text-status-failed-text">
            The preview did not load: {loadError}
          </p>
          <ConsoleButton onClick={onRefresh}>Try again</ConsoleButton>
        </div>
      ) : null}

      {preview && !preview.eligible && preview.blockers.length > 0 ? (
        <div role="alert" className="pt-3 text-status-degraded-text">
          <p className="font-semibold">
            {preview.isCancelledPipeline
              ? "A cancelled run cannot be tried again in place."
              : "It cannot be tried again right now."}
          </p>
          <ul>
            {preview.blockers.map((blocker, index) => (
              <li
                key={`${blocker.code}-${blocker.stepName}-${index}`}
                className="flex flex-wrap items-center gap-x-2"
              >
                <span className="break-words">{blocker.message}</span>
                {blocker.stepName && blocker.stepName !== selectedStep && onSelectStep ? (
                  <button
                    type="button"
                    onClick={() => onSelectStep(blocker.stepName)}
                    className="cursor-pointer font-medium underline underline-offset-2"
                  >
                    See {blocker.stepName}
                  </button>
                ) : null}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {preview ? (
        <div className="grid items-start gap-x-10 gap-y-6 pt-3 lg:grid-cols-[minmax(0,9fr)_minmax(0,4fr)]">
          <table className="w-full border-collapse">
            <caption className="sr-only">What happens to each step</caption>
            <thead>
              <tr className="border-b border-rule-strong">
                <th scope="col" className={HEAD}>
                  Step
                </th>
                <th scope="col" className={HEAD}>
                  Now
                </th>
                <th scope="col" className={HEAD}>
                  Then
                </th>
                <th scope="col" className={cn(HEAD, "hidden pr-0 sm:table-cell")}>
                  Tries
                </th>
              </tr>
            </thead>
            <tbody>
              {preview.steps.map((step) => (
                <tr key={step.name} className="border-b border-rule last:border-b-0">
                  <th scope="row" className="py-2 pr-4 text-left align-top font-normal">
                    {onSelectStep && !step.selected ? (
                      <button
                        type="button"
                        onClick={() => onSelectStep(step.name)}
                        className="cursor-pointer font-cond text-count leading-6 font-semibold hover:underline"
                      >
                        {step.name}
                      </button>
                    ) : (
                      <span
                        className={cn(
                          "font-cond text-count leading-6 font-semibold",
                          step.selected && "underline decoration-[3px] underline-offset-4",
                        )}
                      >
                        {step.name}
                      </span>
                    )}
                    <span className="block text-note text-muted-foreground">{step.reason}</span>
                  </th>
                  <td className={CELL}>
                    <StatusPill
                      tone={phaseMark(step.currentPhase)}
                      label={phaseLabel(step.currentPhase)}
                    />
                  </td>
                  <td
                    className={cn(
                      CELL,
                      step.disposition !== PipelineRetryDisposition.PRESERVED &&
                        "font-medium text-foreground",
                    )}
                  >
                    {dispositionLabel(step.disposition)}
                  </td>
                  <td className={cn(CELL, "hidden pr-0 text-note sm:table-cell")}>
                    {triesText(step)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>

          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-x-3">
              <h3 className="mr-auto font-cond text-count leading-6 font-semibold">The old job</h3>
              {stopMark ? <StatusPill tone={stopMark.tone} label={stopMark.label} /> : null}
            </div>
            <Facts
              className="pt-2 text-note"
              items={[
                { label: "State", value: check?.oldJobSummary || "Unknown" },
                {
                  label: "Pods still up",
                  value: check && !check.evidenceUncertain ? String(check.activePodCount) : "Unknown",
                },
                { label: "Removal", value: check?.deletionSummary || "Not certain" },
              ]}
            />
            {check?.blockingReason ? (
              <p className="pt-2 text-note break-words text-status-failed-text">
                {check.blockingReason}
              </p>
            ) : null}
            {check && check.jobs.length > 0 ? (
              <>
                <h4 className="pt-3 font-sans text-note font-medium">
                  Jobs seen before ({check.jobs.length})
                </h4>
                <ul className="text-note">
                  {check.jobs.map((job) => (
                    <li key={`${job.namespace}/${job.name}`} className="flex flex-wrap gap-x-2 pt-1">
                      <span
                        className="min-w-0 font-mono text-meta leading-[18px] break-all"
                        title={`${job.namespace}/${job.name}`}
                      >
                        {job.name}
                      </span>
                      <span className="text-muted-foreground">
                        {[
                          job.stepName,
                          job.condition,
                          job.activePods > 0 ? `${job.activePods} pods up` : "",
                        ]
                          .filter(Boolean)
                          .join(", ")}
                      </span>
                    </li>
                  ))}
                </ul>
              </>
            ) : null}
            <details className="pt-3 text-note">
              <summary className="cursor-pointer font-medium">What this preview is tied to</summary>
              <Facts
                className="pt-2"
                items={[
                  { label: "Pipeline", value: preview.pipelineName || pipelineName },
                  ...(preview.currentExecutionId
                    ? [{ label: "Attempt", value: <Id>{preview.currentExecutionId}</Id> }]
                    : []),
                  {
                    label: "New ID",
                    value: preview.nextExecutionIdNote || "Given when it is accepted",
                  },
                  {
                    label: "Generation",
                    value: `${preview.observedGeneration} seen of ${preview.generation}`,
                  },
                  ...(preview.pipelineUid
                    ? [{ label: "UID", value: <Id>{preview.pipelineUid}</Id> }]
                    : []),
                  ...(preview.resourceVersion
                    ? [{ label: "Version", value: <Id>{preview.resourceVersion}</Id> }]
                    : []),
                ]}
              />
            </details>
          </div>
        </div>
      ) : null}

      {preview?.scopeNotice ? (
        <p className="pt-3 text-note text-muted-foreground">{preview.scopeNotice}</p>
      ) : null}

      <div className="flex flex-wrap gap-2.5 pt-4">
        <ConsoleButton tone="primary" disabled={!canExecute} onClick={onConfirmRetry}>
          {submitting
            ? "Starting it again"
            : confirmedExecutionId
              ? "Started again"
              : preview?.eligible
                ? `Run ${affected} ${affected === 1 ? "step" : "steps"} again`
                : "Cannot run again"}
        </ConsoleButton>
        <ConsoleButton disabled={loading || submitting} onClick={onRefresh}>
          Refresh
        </ConsoleButton>
      </div>
    </Section>
  )
}

function Id({ children }: { children: string }) {
  return <span className="font-mono text-meta break-all">{children}</span>
}
