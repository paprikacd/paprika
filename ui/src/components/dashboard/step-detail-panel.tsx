"use client"

import { useState } from "react"

import type { ArtifactRef, Step, StepStatus } from "@/gen/paprika/v1/api_pb"
import {
  formatDuration,
  phaseLabel,
  phaseMark,
  stepElapsedMs,
} from "@/app/dashboard/pipelines/pipeline-model"
import { ArtifactCard } from "@/components/dashboard/artifact-card"
import { LogPane } from "@/components/dashboard/log-pane"
import { ViewTabs } from "@/components/dashboard/view-tabs"
import { Facts } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

type StepView = "log" | "made" | "setup"

interface StepDetailPanelProps {
  step: Step | null
  status: StepStatus | null
  logs: string | null
  logsLoading: boolean
  onRetry: () => void
  onSkip: () => void
  /** Overrides default step-phase retry button disabled state. */
  retryDisabled?: boolean
  /** Overrides default button text. */
  retryLabel?: string
  /** Optional contextual explanation shown below actions (e.g. cancelled pipeline semantics). */
  retryHint?: string | null
  /** Action-level error surfaced for Skip / Retry / Cancel mutations. */
  actionError?: string | null
  /**
   * `4 CPU / 8 GiB`, from the PIPELINE_RUNS record. Null when that class
   * cannot supply it — the segment is then absent rather than zeroed.
   */
  resourceLabel?: string | null
  /** Renders the "Whole log" action when the caller can widen the tail. */
  onLoadFullLogs?: () => void
  showingFullLogs?: boolean
  /** Clock for a running step's elapsed time. */
  nowMs?: number
  /** Artifacts produced by this specific step. */
  artifacts?: readonly ArtifactRef[]
  /** Resolved download URLs keyed by artifact name (e.g. ConfigMap artifacts). */
  artifactDownloadUrls?: ReadonlyMap<string, string>
  className?: string
}

function formatStepTimestamp(sec: bigint | undefined): string | null {
  if (!sec || sec === BigInt(0)) return null
  const date = new Date(Number(sec) * 1000)
  return Number.isNaN(date.getTime()) ? null : date.toLocaleTimeString()
}

export function StepDetailPanel({
  step,
  status,
  logs,
  logsLoading,
  onRetry,
  onSkip,
  retryDisabled,
  retryLabel = "Try this step again",
  retryHint,
  actionError,
  resourceLabel,
  onLoadFullLogs,
  showingFullLogs = false,
  nowMs,
  artifacts,
  artifactDownloadUrls,
  className,
}: StepDetailPanelProps) {
  const [view, setView] = useState<StepView>("log")

  if (!step) {
    return (
      <p className={cn("border-t-2 border-line pt-3 text-(--text-secondary)", className)}>
        Choose a step to see its log.
      </p>
    )
  }

  const phase = status?.phase ?? ""
  const elapsed = nowMs ? stepElapsedMs(status, nowMs) : null
  const started = formatStepTimestamp(status?.startedAt)
  const finished = formatStepTimestamp(status?.completedAt)
  const took = elapsed === null ? null : formatDuration(elapsed)
  const made = artifacts ?? []

  const isRetryDisabled =
    retryDisabled !== undefined
      ? retryDisabled
      : phase !== "Failed" && phase !== "Skipped"

  const facts = [
    { label: "Image", value: step.image, mono: true },
    { label: "Runs after", value: step.depends.join(", ") || "Nothing, it starts the run" },
    { label: "May use", value: resourceLabel },
    { label: "Started", value: started },
    { label: "Finished", value: finished },
    { label: "Took", value: finished ? took : null },
  ]
    .filter((fact) => fact.value)
    .map(({ label, value, mono }) => ({
      label,
      value: mono ? <span className="font-mono text-note break-all">{value}</span> : value,
    }))

  return (
    <section
      aria-label={`Step ${step.name}`}
      className={cn("flex min-w-0 flex-col border-t-2 border-line pt-3", className)}
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <h2 className="min-w-0 font-cond text-board leading-7 font-semibold break-words">
          {step.name}
        </h2>
        <StatusPill
          tone={phaseMark(phase)}
          label={phase === "Running" && took ? `Running for ${took}` : phaseLabel(phase)}
          className="mr-auto"
        />
        <ViewTabs
          label={`About ${step.name}`}
          tabs={[
            { value: "log", label: "Log" },
            { value: "made", label: "Made", count: made.length },
            { value: "setup", label: "Setup" },
          ]}
          value={view}
          onValueChange={setView}
          className="gap-5"
        />
      </div>

      {view === "log" ? (
        <section aria-label={`Log of ${step.name}`} className="mt-3 flex flex-col">
          {logsLoading ? (
            <p className="min-h-[220px] bg-inset px-[18px] py-3.5 text-muted-foreground">
              Reading the log
            </p>
          ) : logs ? (
            <LogPane text={logs} className="max-h-[420px] min-h-[220px]" />
          ) : (
            <p className="min-h-[220px] bg-inset px-[18px] py-3.5 text-muted-foreground">
              No log for this step.
            </p>
          )}
        </section>
      ) : null}

      {view === "made" ? (
        <section
          aria-label={`What ${step.name} made`}
          data-testid="step-artifacts-section"
          className="mt-2 min-h-[220px]"
        >
          {made.length === 0 ? (
            <p className="pt-2 text-(--text-secondary)">This step made nothing to keep.</p>
          ) : (
            <ul>
              {made.map((artifact) => (
                <ArtifactCard
                  key={`${artifact.producingStep}/${artifact.name}`}
                  artifact={artifact}
                  downloadUrl={artifactDownloadUrls?.get(artifact.name)}
                />
              ))}
            </ul>
          )}
        </section>
      ) : null}

      {view === "setup" ? (
        <div data-testid="step-setup" className="mt-3 min-h-[220px]">
          <Facts items={facts} />
          {step.script ? (
            <pre className="mt-3.5 overflow-auto bg-inset px-3.5 py-3 font-mono text-note leading-5 break-words whitespace-pre-wrap">
              {step.script}
            </pre>
          ) : null}
        </div>
      ) : null}

      <div className="flex flex-wrap items-center gap-2.5 pt-3.5">
        <ConsoleButton disabled={isRetryDisabled} onClick={onRetry}>
          {retryLabel}
        </ConsoleButton>
        <ConsoleButton disabled={phase !== "" && phase !== "Pending"} onClick={onSkip}>
          Skip it
        </ConsoleButton>
        {onLoadFullLogs ? (
          <ConsoleButton disabled={showingFullLogs} onClick={onLoadFullLogs}>
            {showingFullLogs ? "This is the whole log" : "Whole log"}
          </ConsoleButton>
        ) : null}
        {retryHint ? (
          <span className="min-w-0 flex-1 basis-60 text-note text-muted-foreground">
            {retryHint}
          </span>
        ) : null}
      </div>
      {actionError ? (
        <p role="alert" className="pt-2.5 text-console text-status-failed-text">
          {actionError}
        </p>
      ) : null}
    </section>
  )
}
