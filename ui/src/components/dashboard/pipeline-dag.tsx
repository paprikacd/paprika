"use client"

import { useMemo } from "react"

import type { Step, StepStatus } from "@/gen/paprika/v1/api_pb"
import type { StationState } from "@/components/line/station"
import {
  formatDuration,
  phaseLabel,
  stepElapsedMs,
} from "@/app/dashboard/pipelines/pipeline-model"

import { FlowTrack, type FlowStop } from "./flow-track"

/**
 * A pipeline has tens of steps, not thousands, but nothing in the API says
 * so, and one DOM node per step is only safe while that holds. The cap keeps
 * a pathological pipeline from taking the page down with it, and the reader is
 * told how many were left out.
 */
export const MAX_DAG_NODES = 200

const STATIONS: Readonly<Record<string, StationState>> = {
  Succeeded: "done",
  Running: "live",
  Failed: "fail",
}

/** The steps of a pipeline as the page's line, branches included. */
export function PipelineDAG({
  steps,
  stepStatuses,
  selectedStep,
  onStepSelect,
  nowMs = 0,
  className,
}: {
  steps: Step[]
  stepStatuses: StepStatus[]
  selectedStep: string | null
  onStepSelect: (stepName: string) => void
  /** Clock for the elapsed time on a running step. */
  nowMs?: number
  className?: string
}) {
  const statuses = useMemo(
    () => new Map(stepStatuses.map((status) => [status.name, status])),
    [stepStatuses],
  )
  const left = steps.length - Math.min(steps.length, MAX_DAG_NODES)

  const stops = steps.slice(0, MAX_DAG_NODES).map((step): FlowStop => {
    const status = statuses.get(step.name)
    const phase = phaseLabel(status?.phase)
    const elapsed = nowMs > 0 ? stepElapsedMs(status, nowMs) : null
    const unusual = phase !== "Succeeded" && phase !== "Running" && phase !== "Pending"
    return {
      id: step.name,
      label: step.name,
      after: step.depends,
      state: STATIONS[phase] ?? "next",
      stateLabel: phase,
      note:
        [unusual ? phase : "", elapsed === null ? "" : formatDuration(elapsed)]
          .filter(Boolean)
          .join(", ") || undefined,
    }
  })

  return (
    <div className={className}>
      <FlowTrack
        data-testid="pipeline-dag"
        label="Steps"
        stops={stops}
        selected={selectedStep}
        onSelect={onStepSelect}
      />
      {left > 0 ? (
        <p role="status" className="pt-3 text-note text-muted-foreground">
          {left} more {left === 1 ? "step is" : "steps are"} not drawn.
        </p>
      ) : null}
    </div>
  )
}
