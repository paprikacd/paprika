import { Facts, Section } from "@/components/line/section"
import type { Pipeline, PipelineRunSummary } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import {
  formatDuration,
  isTerminalPhase,
  type RunProvenance,
  type StatCell,
} from "../pipeline-model"

interface Stretch {
  name: string
  phase: string
  startMs: number
  endMs: number
}

/** When each step ran. A step nobody timed is not drawn. */
function stretches(pipeline: Pipeline, run: PipelineRunSummary | null, nowMs: number): Stretch[] {
  const timed = pipeline.steps.flatMap((step): Stretch[] => {
    const status = pipeline.stepStatuses.find((s) => s.name === step.name)
    const start = Number(status?.startedAt ?? 0) * 1000
    if (!status || start <= 0) return []
    const end = Number(status.completedAt ?? 0) * 1000
    return [{ name: step.name, phase: status.phase, startMs: start, endMs: end || nowMs }]
  })
  if (timed.length > 0 || !run || !isTerminalPhase(pipeline.phase)) return timed
  return run.steps.flatMap((step): Stretch[] => {
    const start = Number(step.startedAtUnixMs)
    const took = Number(step.durationMs)
    return start > 0 && took > 0
      ? [{ name: step.name, phase: step.phase, startMs: start, endMs: start + took }]
      : []
  })
}

/** How long this run has taken, step by step, and what is known about it. */
export function PipelineTime({
  pipeline,
  run,
  usualMs,
  cells,
  provenance,
  updates,
  nowMs,
}: {
  pipeline: Pipeline
  /** The newest run on record, when there is one. */
  run: PipelineRunSummary | null
  usualMs: number | null
  cells: readonly StatCell[]
  provenance: RunProvenance
  /** How a moving pipeline is followed. */
  updates?: string
  nowMs: number
}) {
  const ended = isTerminalPhase(pipeline.phase)
  const elapsed = cells.find((cell) => cell.key === "elapsed")?.value
  const recorded = ended && run && run.durationMs > BigInt(0) ? Number(run.durationMs) : null
  const figure = elapsed ?? (recorded === null ? null : formatDuration(recorded))
  const rows = stretches(pipeline, run, nowMs)
  const from = Math.min(...rows.map((row) => row.startMs))
  const whole = Math.max(1, Math.max(...rows.map((row) => row.endMs)) - from)

  const own = new Set(["steps", "step-duration"])
  const said = (list: readonly StatCell[]) =>
    list.map((cell) => ({ label: cell.label, value: <CellValue cell={cell} nowMs={nowMs} /> }))
  const now = [
    ...said(cells.filter((cell) => own.has(cell.key))),
    { label: "At once", value: `Up to ${pipeline.maxParallel || 1}` },
    ...(updates ? [{ label: "Followed", value: updates }] : []),
  ]
  const origin = [
    ...(provenance.triggeredBy ? [{ label: "Started by", value: provenance.triggeredBy }] : []),
    ...(provenance.commitShort
      ? [{ label: "Commit", value: <Commit provenance={provenance} /> }]
      : []),
    ...said(cells.filter((cell) => cell.key !== "elapsed" && !own.has(cell.key))),
  ]

  return (
    <Section title={ended ? "Time it took" : "Time so far"}>
      {figure ? (
        <p className="pt-2 font-cond text-figure leading-[42px] font-semibold tracking-[-0.6px] tabular-nums">
          {figure}
        </p>
      ) : (
        <p className="pt-1 text-(--text-secondary)">No times were recorded for this run.</p>
      )}
      {usualMs === null ? null : (
        <p className="pt-0.5 text-note text-(--text-secondary)">
          This pipeline usually takes {formatDuration(usualMs)}.
        </p>
      )}
      {rows.length > 0 ? (
        <ul className="grid gap-[5px] pt-3">
          {rows.map((row) => (
            <li
              key={row.name}
              className="grid h-[18px] grid-cols-[104px_minmax(0,1fr)_56px] items-center gap-2.5 text-note"
            >
              <span title={row.name} className="truncate">
                {row.name}
              </span>
              <span aria-hidden="true" className="relative h-2 bg-inset">
                <i
                  className={cn(
                    "absolute inset-y-0 min-w-0.5",
                    row.phase === "Running"
                      ? "bg-live"
                      : row.phase === "Failed"
                        ? "bg-status-failed-text"
                        : "bg-line",
                  )}
                  style={{
                    left: `${((row.startMs - from) / whole) * 100}%`,
                    width: `${((row.endMs - row.startMs) / whole) * 100}%`,
                  }}
                />
              </span>
              <span className="text-right text-muted-foreground tabular-nums">
                {formatDuration(row.endMs - row.startMs)}
              </span>
            </li>
          ))}
        </ul>
      ) : null}
      <Facts items={ended ? [...now, ...origin] : now} className="pt-3.5 text-note" />
      {!ended && origin.length > 0 ? (
        <>
          <h3 className="pt-5 font-cond text-count leading-6 font-semibold">
            {provenance.runNumber
              ? `Run ${provenance.runNumber}, the last to end`
              : "The last run to end"}
          </h3>
          <Facts items={origin} className="pt-2 text-note" />
        </>
      ) : null}
    </Section>
  )
}

function CellValue({ cell, nowMs }: { cell: StatCell; nowMs: number }) {
  if (cell.unavailableReason) {
    return (
      <>
        <span>Unavailable</span>
        <span className="block text-muted-foreground">{cell.unavailableReason}</span>
      </>
    )
  }
  return (
    <>
      <span
        className={cn(
          "tabular-nums",
          cell.tone === "failed" && "text-status-failed-text",
          cell.tone === "degraded" && "text-status-degraded-text",
        )}
      >
        {cell.value}
      </span>
      {cell.note ? <span className="text-muted-foreground">, {cell.note}</span> : null}
      {cell.staleObservedAtMs ? (
        <span className="block text-status-degraded-text">
          Read {formatDuration(Math.max(0, nowMs - cell.staleObservedAtMs))} ago
        </span>
      ) : null}
    </>
  )
}

function Commit({ provenance }: { provenance: RunProvenance }) {
  const { commitShort, commitMessage, commitUrl } = provenance
  return (
    <>
      <span className="font-mono text-note">
        {commitUrl ? (
          <a href={commitUrl} target="_blank" rel="noreferrer">
            {commitShort}
          </a>
        ) : (
          commitShort
        )}
      </span>
      {commitMessage ? <span>, {commitMessage}</span> : null}
    </>
  )
}
