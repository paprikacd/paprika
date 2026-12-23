import type { WorkflowRunSummary } from "@/gen/paprika/v1/api_pb"
import { StatusPill } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

import {
  Id,
  TABLE_CELL,
  TABLE_HEAD,
  plainWords,
  whenAt,
  workflowMark,
} from "./page-bits"

const MAX_STOPS = 14

export function runTitle(run: WorkflowRunSummary): string {
  return run.workflowTitle || run.workflowId
}

function stateWords(run: WorkflowRunSummary): string {
  if (run.paused) return "Paused"
  if (run.phase === "waiting" && run.activeWaits > 1) return `Waiting for ${run.activeWaits} things`
  if (run.phase === "succeeded") return "Finished"
  return plainWords(run.phase)
}

/** The runs, one row each. Pressing one shows its steps underneath. */
export function WorkflowRunList({
  runs,
  selectedId,
  onSelect,
}: {
  runs: readonly WorkflowRunSummary[]
  selectedId: string
  onSelect: (runId: string) => void
}) {
  return (
    <table className="w-full border-collapse">
      <caption className="sr-only">Workflow runs</caption>
      <thead>
        <tr className="border-b border-rule-strong">
          <th scope="col" className={TABLE_HEAD}>
            Run
          </th>
          <th scope="col" className={cn(TABLE_HEAD, "hidden md:table-cell")}>
            Where
          </th>
          <th scope="col" className={cn(TABLE_HEAD, "hidden w-[190px] sm:table-cell")}>
            Steps
          </th>
          <th scope="col" className={TABLE_HEAD}>
            State
          </th>
          <th scope="col" className={cn(TABLE_HEAD, "hidden pr-0 lg:table-cell")}>
            Last moved
          </th>
        </tr>
      </thead>
      <tbody>
        {runs.map((run) => {
          const on = run.runId === selectedId
          return (
            <tr
              key={run.runId}
              className={cn(
                "border-b border-rule last:border-b-0",
                on ? "bg-selected" : "hover:bg-inset",
              )}
            >
              <th scope="row" className="py-1.5 pr-4 text-left font-normal">
                <button
                  type="button"
                  aria-pressed={on}
                  onClick={() => onSelect(run.runId)}
                  className="cursor-pointer text-left font-cond text-[20px] leading-6 font-semibold hover:underline pointer-coarse:min-h-11"
                >
                  {runTitle(run)}
                </button>
                <span className="block text-note text-muted-foreground">
                  <Id>{run.runId}</Id>, version {run.workflowVersion}
                  {run.incidentId ? `, for ${run.incidentId}` : ""}
                </span>
              </th>
              <td className={cn(TABLE_CELL, "hidden md:table-cell")}>
                {run.scopeLabel || run.application}
              </td>
              <td className={cn(TABLE_CELL, "hidden sm:table-cell")}>
                <RunStops run={run} />
              </td>
              <td className={TABLE_CELL}>
                <StatusPill
                  tone={run.paused ? "pending" : workflowMark(run.phase)}
                  label={stateWords(run)}
                />
              </td>
              <td className={cn(TABLE_CELL, "hidden pr-0 whitespace-nowrap tabular-nums lg:table-cell")}>
                {whenAt(run.updatedAtUnixMs) || whenAt(run.createdAtUnixMs)}
              </td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}

/** How many steps are behind it. Which step is next is known once the run is open. */
function RunStops({ run }: { run: WorkflowRunSummary }) {
  const words = `${run.completedSteps} of ${run.totalSteps} done`
  if (run.totalSteps <= 0) return null
  if (run.totalSteps > MAX_STOPS) return <span className="text-note">{words}</span>
  return (
    <span className="flex items-center gap-3">
      <span aria-hidden="true" className="flex w-[84px] flex-none items-center">
        {Array.from({ length: run.totalSteps }, (_, index) => {
          const done = index < run.completedSteps
          return (
            <span key={index} className="contents">
              {index > 0 ? (
                <s className={cn("flex-1", done ? "h-[3px] bg-line" : "h-0.5 bg-ahead")} />
              ) : null}
              <i
                className={cn(
                  "size-[9px] flex-none rounded-full",
                  done ? "bg-line" : "border-2 border-ahead bg-background",
                )}
              />
            </span>
          )
        })}
      </span>
      <span className="text-note whitespace-nowrap">{words}</span>
    </span>
  )
}
