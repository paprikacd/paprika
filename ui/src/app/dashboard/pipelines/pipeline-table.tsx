"use client"

import Link from "next/link"

import { PipelineRunOutcome, type Pipeline, type PipelineRunSummary } from "@/gen/paprika/v1/api_pb"
import { StatusPill } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

import {
  formatDuration,
  hasNumerics,
  isRenderable,
  isTerminalPhase,
  lastRunLabel,
  phaseMark,
  pipelineElapsedMs,
  pipelineKey,
  pipelineStartedAtMs,
  pipelineStateWords,
  type Availability,
} from "./pipeline-model"

export type SortColumn = "name" | "phase" | "steps" | "started"
export type SortDirection = "asc" | "desc"

const HEAD = "h-9 pr-4 text-left text-note font-medium whitespace-nowrap text-muted-foreground"
const CELL = "h-11 pr-4 text-(--text-secondary)"
/** Up to this many steps a row can still tell apart. */
const MAX_ROUTE_STEPS = 14
const RECENT_RUNS = 10

export function pipelineHref(namespace: string, name: string): string {
  return `/dashboard/pipelines/detail/?namespace=${encodeURIComponent(namespace)}&name=${encodeURIComponent(name)}`
}

/** The list that hangs from the line: one row per pipeline. */
export function PipelineTable({
  rows,
  runs,
  runsClass,
  nowMs,
  sort,
  onSort,
  selectedKeys,
  onToggleRow,
  allActiveSelected,
  onToggleAll,
}: {
  rows: readonly Pipeline[]
  /** Recorded runs by pipeline, oldest first. */
  runs: ReadonlyMap<string, PipelineRunSummary[]>
  runsClass: Availability
  nowMs: number
  sort: { column: SortColumn; direction: SortDirection }
  onSort: (column: SortColumn) => void
  selectedKeys: ReadonlySet<string>
  onToggleRow: (key: string) => void
  allActiveSelected: boolean
  onToggleAll: () => void
}) {
  const runsShown = isRenderable(runsClass)
  const anyActive = rows.some((pipeline) => !isTerminalPhase(pipeline.phase))
  // A column nothing reports is left out rather than filled with dashes.
  const anyStarted = rows.some((pipeline) => pipelineStartedAtMs(pipeline) !== null)

  const heading = (column: SortColumn, label: string, className?: string) => {
    const on = sort.column === column
    return (
      <th
        scope="col"
        aria-sort={on ? (sort.direction === "asc" ? "ascending" : "descending") : "none"}
        className={cn(HEAD, className)}
      >
        <button
          type="button"
          onClick={() => onSort(column)}
          className={cn(
            "inline-flex cursor-pointer items-center gap-1.5 hover:text-foreground pointer-coarse:min-h-11",
            on && "text-foreground",
          )}
        >
          {label}
          <i
            aria-hidden="true"
            className={cn(
              "size-0 border-x-4 border-x-transparent",
              on && sort.direction === "asc" ? "border-b-[5px]" : "border-t-[5px]",
              on ? "border-y-line" : "border-y-ahead",
            )}
          />
        </button>
      </th>
    )
  }

  return (
    <table className="w-full border-collapse text-console">
      <caption className="sr-only">Pipelines</caption>
      <thead>
        <tr className="border-b border-rule-strong">
          {heading("name", "Pipeline")}
          <th scope="col" className={cn(HEAD, "hidden md:table-cell")}>
            Namespace
          </th>
          {heading("steps", "Steps", "hidden w-[170px] sm:table-cell")}
          {heading("phase", "State")}
          {anyStarted ? (
            <th scope="col" className={cn(HEAD, "hidden text-right lg:table-cell lg:pr-8")}>
              Took
            </th>
          ) : null}
          {runsShown ? (
            <th scope="col" className={cn(HEAD, "hidden lg:table-cell")}>
              Last runs
            </th>
          ) : null}
          {anyStarted ? heading("started", "Began", "hidden md:table-cell") : null}
          {anyActive ? (
            <th scope="col" className="w-8 pr-0 text-right">
              <input
                type="checkbox"
                aria-label="Select all active pipelines"
                checked={allActiveSelected}
                onChange={onToggleAll}
                className="size-3.5 accent-line align-middle pointer-coarse:size-5"
              />
            </th>
          ) : null}
        </tr>
      </thead>
      <tbody>
        {rows.map((pipeline) => {
          const key = pipelineKey(pipeline.namespace, pipeline.name)
          const active = !isTerminalPhase(pipeline.phase)
          const started = pipelineStartedAtMs(pipeline)
          const elapsed = pipelineElapsedMs(pipeline, nowMs)
          const recorded = runs.get(key) ?? []
          return (
            <tr
              key={key}
              className="border-b border-rule last:border-b-0 hover:bg-inset has-checked:bg-selected"
            >
              <th scope="row" className="h-11 min-w-0 py-1.5 pr-4 text-left font-normal">
                <Link
                  href={pipelineHref(pipeline.namespace, pipeline.name)}
                  className="font-cond text-[20px] leading-6 font-semibold break-all text-foreground hover:text-(--text-link) sm:whitespace-nowrap"
                >
                  {pipeline.name}
                </Link>
                <span className="block text-note text-muted-foreground md:hidden">
                  {pipeline.namespace}
                </span>
              </th>
              <td className={cn(CELL, "hidden md:table-cell")}>{pipeline.namespace}</td>
              <td className={cn(CELL, "hidden sm:table-cell")}>
                <StepRoute pipeline={pipeline} />
              </td>
              <td className={CELL}>
                <StatusPill
                  tone={phaseMark(pipeline.phase)}
                  label={pipelineStateWords(pipeline)}
                  className="whitespace-normal sm:whitespace-nowrap"
                />
              </td>
              {anyStarted ? (
                <td className={cn(CELL, "hidden text-right whitespace-nowrap tabular-nums lg:table-cell lg:pr-8")}>
                  {elapsed === null ? null : formatDuration(elapsed)}
                </td>
              ) : null}
              {runsShown ? (
                <td className={cn(CELL, "hidden lg:table-cell")}>
                  {recorded.length > 0 && hasNumerics(runsClass) ? (
                    <RunBars runs={recorded} />
                  ) : (
                    <span className="text-note text-muted-foreground">
                      {runsClass.kind === "unavailable" ? runsClass.reason : "No run recorded"}
                    </span>
                  )}
                </td>
              ) : null}
              {anyStarted ? (
                <td className={cn(CELL, "hidden whitespace-nowrap tabular-nums md:table-cell")}>
                  {started === null ? null : (
                    <time
                      dateTime={new Date(started).toISOString()}
                      title={new Date(started).toLocaleString()}
                    >
                      {new Date(started).toLocaleString(undefined, {
                        day: "numeric",
                        month: "short",
                        hour: "2-digit",
                        minute: "2-digit",
                      })}
                    </time>
                  )}
                </td>
              ) : null}
              {anyActive ? (
                <td className="w-8 text-right">
                  {active ? (
                    <input
                      type="checkbox"
                      aria-label={`Select pipeline ${pipeline.name}`}
                      checked={selectedKeys.has(key)}
                      onChange={() => onToggleRow(key)}
                      className="size-3.5 accent-line align-middle pointer-coarse:size-5"
                    />
                  ) : null}
                </td>
              ) : null}
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}

/** The pipeline's steps as a short piece of line. The state column says it in words. */
function StepRoute({ pipeline }: { pipeline: Pipeline }) {
  const phases = new Map(pipeline.stepStatuses.map((s) => [s.name, s.phase]))
  if (pipeline.steps.length === 0) return null
  if (pipeline.steps.length > MAX_ROUTE_STEPS) {
    return <span className="text-note">{pipeline.steps.length} steps</span>
  }
  const moving = !isTerminalPhase(pipeline.phase)
  return (
    <span
      role="img"
      aria-label={`${pipeline.steps.length} ${pipeline.steps.length === 1 ? "step" : "steps"}`}
      className="flex h-4 w-[146px] items-center"
    >
      {pipeline.steps.map((step, index) => {
        const phase = phases.get(step.name)
        const been = phase === "Succeeded" || phase === "Running" || phase === "Failed"
        return (
          <span key={step.name} className="contents">
            {index > 0 ? (
              <s className={cn("flex-1", been && moving ? "h-[3px] bg-line" : "h-0.5 bg-ahead")} />
            ) : null}
            <i
              className={cn(
                "flex-none rounded-full",
                phase === "Running"
                  ? "size-3 bg-live"
                  : phase === "Failed"
                    ? "size-2.5 rotate-45 rounded-none bg-status-failed-text"
                    : phase === "Succeeded"
                      ? moving
                        ? "size-[9px] bg-line"
                        : "size-[7px] bg-ahead"
                      : "size-[9px] border-2 border-ahead bg-background",
              )}
            />
          </span>
        )
      })}
    </span>
  )
}

/** The last ten runs: taller took longer, red failed, hollow was cancelled. */
function RunBars({ runs }: { runs: readonly PipelineRunSummary[] }) {
  const recent = runs.slice(-RECENT_RUNS)
  const longest = Math.max(1, ...recent.map((run) => Number(run.durationMs)))
  const last = recent[recent.length - 1]
  return (
    <span className="flex items-end gap-2.5">
      <span aria-hidden="true" className="flex h-6 items-end gap-[3px]">
        {recent.map((run, index) => (
          <i
            key={`${run.runNumber}-${index}`}
            title={lastRunLabel(run) ?? undefined}
            style={{ height: `${Math.max(16, (Number(run.durationMs) / longest) * 100)}%` }}
            className={cn(
              "w-[7px]",
              run.outcome === PipelineRunOutcome.FAILED
                ? "bg-status-failed-text"
                : run.outcome === PipelineRunOutcome.CANCELLED
                  ? "border-[1.5px] border-ahead"
                  : "bg-ahead",
            )}
          />
        ))}
      </span>
      <span className="text-note whitespace-nowrap">{lastRunLabel(last)}</span>
    </span>
  )
}
