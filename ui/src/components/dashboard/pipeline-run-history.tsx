"use client"

import Link from "next/link"
import { useEffect, useMemo, useRef, useState } from "react"

import {
  PipelineRunOutcome,
  type PipelineRunStep,
  type PipelineRunSummary,
} from "@/gen/paprika/v1/api_pb"
import { Section } from "@/components/line/section"
import { Station } from "@/components/line/station"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import {
  formatDuration,
  phaseLabel,
  phaseMark,
  runOutcomeLabel,
  runOutcomeTone,
  usualDurationMs,
} from "@/app/dashboard/pipelines/pipeline-model"
import { cn } from "@/lib/utils"

import { ViewTabs } from "./view-tabs"

export interface StepRunComparison {
  readonly stepName: string
  readonly baseline: PipelineRunStep | null
  readonly target: PipelineRunStep | null
  readonly outcomeChange: "improved" | "regressed" | "changed" | "unchanged" | "added" | "removed"
  readonly durationDeltaMs: number | null
}

export interface PipelineRunComparison {
  readonly baseline: PipelineRunSummary
  readonly target: PipelineRunSummary
  readonly durationDeltaMs: number | null
  readonly steps: readonly StepRunComparison[]
}

export function formatDurationDelta(deltaMs: number | null): string {
  if (deltaMs === null || !Number.isFinite(deltaMs)) return "Not timed"
  if (Math.abs(deltaMs) < 1000) return "0s"
  const sign = deltaMs > 0 ? "+" : "-"
  return `${sign}${formatDuration(Math.abs(deltaMs))}`
}

function classifyStepOutcomeChange(
  baseline: PipelineRunStep | null,
  target: PipelineRunStep | null
): StepRunComparison["outcomeChange"] {
  if (!baseline && target) return "added"
  if (baseline && !target) return "removed"
  if (!baseline || !target) return "unchanged"
  if (baseline.phase === target.phase) return "unchanged"
  if (baseline.phase !== "Succeeded" && target.phase === "Succeeded") return "improved"
  if (baseline.phase === "Succeeded" && target.phase !== "Succeeded") return "regressed"
  return "changed"
}

export function comparePipelineRuns(
  baseline: PipelineRunSummary,
  target: PipelineRunSummary
): PipelineRunComparison {
  const baseByName = new Map(baseline.steps.map((s) => [s.name, s]))
  const targetByName = new Map(target.steps.map((s) => [s.name, s]))
  const orderedNames: string[] = []
  const seen = new Set<string>()
  for (const s of target.steps) {
    if (!seen.has(s.name)) {
      seen.add(s.name)
      orderedNames.push(s.name)
    }
  }
  for (const s of baseline.steps) {
    if (!seen.has(s.name)) {
      seen.add(s.name)
      orderedNames.push(s.name)
    }
  }

  const steps: StepRunComparison[] = orderedNames.map((stepName) => {
    const baseStep = baseByName.get(stepName) ?? null
    const targetStep = targetByName.get(stepName) ?? null
    const durationDeltaMs =
      baseStep && targetStep && (baseStep.durationMs > BigInt(0) || targetStep.durationMs > BigInt(0))
        ? Number(targetStep.durationMs) - Number(baseStep.durationMs)
        : null
    return {
      stepName,
      baseline: baseStep,
      target: targetStep,
      outcomeChange: classifyStepOutcomeChange(baseStep, targetStep),
      durationDeltaMs,
    }
  })

  const durationDeltaMs =
    baseline.durationMs > BigInt(0) || target.durationMs > BigInt(0)
      ? Number(target.durationMs) - Number(baseline.durationMs)
      : null

  return { baseline, target, durationDeltaMs, steps }
}

function runKey(run: PipelineRunSummary, index: number): string {
  return run.identity?.name || `run-${run.runNumber.toString()}-${index}`
}

function runName(run: PipelineRunSummary, index: number): string {
  return run.runNumber > BigInt(0) ? run.runNumber.toString() : `${index + 1}`
}

function runTook(durationMs: bigint): string {
  return durationMs > BigInt(0) ? formatDuration(Number(durationMs)) : "Not timed"
}

function runFinished(unixMs: bigint): string {
  const value = Number(unixMs)
  return Number.isFinite(value) && value > 0 ? new Date(value).toLocaleString() : ""
}

interface KeyedRun {
  key: string
  name: string
  run: PipelineRunSummary
}

export interface PipelineRunHistoryBoardProps {
  pipelineNamespace: string
  pipelineName: string
  /** Newest first. */
  runs: readonly PipelineRunSummary[]
  canRetryInPlace?: boolean
  onSelectStep?: (stepName: string) => void
  onOpenRetryStep?: (stepName: string) => void
  className?: string
}

/** The runs on record: how long each took, any two side by side, or all of them. */
export function PipelineRunHistoryBoard({
  pipelineNamespace,
  pipelineName,
  runs,
  canRetryInPlace = false,
  onSelectStep,
  onOpenRetryStep,
  className,
}: PipelineRunHistoryBoardProps) {
  const [baselineKey, setBaselineKey] = useState("")
  const [targetKey, setTargetKey] = useState("")
  const [view, setView] = useState<"compare" | "all">("compare")

  const keyed = useMemo(
    () =>
      runs.map(
        (run, index): KeyedRun => ({
          key: runKey(run, index),
          name: runName(run, index),
          run,
        }),
      ),
    [runs],
  )
  const target = keyed.find((item) => item.key === targetKey) ?? keyed[0]
  // Left alone, a run is held against the one before it.
  const before = target ? keyed[keyed.indexOf(target) + 1] : undefined
  const baseline =
    keyed.find((item) => item.key === baselineKey && item !== target) ??
    before ??
    keyed.find((item) => item !== target)

  const cloneHref = `/dashboard/pipelines/editor/?namespace=${encodeURIComponent(pipelineNamespace)}&name=${encodeURIComponent(pipelineName)}&clone=1`

  if (!target) {
    return (
      <Section title="Runs so far" className={className}>
        <p className="pt-1 text-(--text-secondary)">No run of this pipeline has ended yet.</p>
        <div className="pt-3.5">
          <Link href={cloneHref} className={consoleButtonClass()}>
            Copy and run
          </Link>
        </div>
      </Section>
    )
  }

  const showing = baseline ? view : "all"

  return (
    <Section
      title="Runs so far"
      meta={
        runs.length === 1
          ? "One on record"
          : `The last ${runs.length}, oldest first. A longer line took longer.`
      }
      className={className}
    >
      <RunLines
        items={keyed}
        selectedKey={target.key}
        onSelect={(key) => {
          setTargetKey(key)
          setView("compare")
        }}
      />

      {baseline ? (
        <ViewTabs
          label="Runs"
          tabs={[
            { value: "compare", label: "Compare two" },
            { value: "all", label: "All of them", count: runs.length },
          ]}
          value={view}
          onValueChange={setView}
          className="mt-3"
        />
      ) : null}

      {showing === "compare" && baseline ? (
        <CompareRuns
          keyed={keyed}
          baseline={baseline}
          target={target}
          onBaseline={setBaselineKey}
          onTarget={setTargetKey}
          onSelectStep={onSelectStep}
        />
      ) : (
        <AllRuns
          keyed={keyed}
          canRetryInPlace={canRetryInPlace}
          onOpenRetryStep={onOpenRetryStep}
          cloneHref={cloneHref}
        />
      )}
    </Section>
  )
}

const LONGEST = 116

/** Every run hangs from the rule by the time it took. Press one to compare it. */
function RunLines({
  items,
  selectedKey,
  onSelect,
}: {
  items: readonly KeyedRun[]
  selectedKey: string
  onSelect: (key: string) => void
}) {
  const oldestFirst = [...items].reverse()
  const longest = Math.max(1, ...items.map(({ run }) => Number(run.durationMs)))
  const usual = usualDurationMs(items.map((item) => item.run))
  // On a narrow page the newest runs are the ones to see first.
  const scrollRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const element = scrollRef.current
    if (element) element.scrollLeft = element.scrollWidth
  }, [])
  return (
    <div ref={scrollRef} className="relative overflow-x-auto pt-3">
      <div role="group" aria-label="Runs by time taken" className="relative min-w-fit">
        {usual !== null && items.length > 2 ? (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-x-0 border-t-[1.5px] border-dashed border-ahead text-note text-muted-foreground"
            style={{ top: 28 + (usual / longest) * LONGEST }}
          >
            <span className="absolute top-1 left-0 bg-background pr-2">
              usual, {formatDuration(usual)}
            </span>
          </div>
        ) : null}
        <div className="relative flex min-h-[176px] pl-[104px]">
          <i aria-hidden="true" className="absolute inset-x-0 top-7 h-0.5 bg-line" />
          {oldestFirst.map(({ key, name, run }) => {
            const on = key === selectedKey
            const failed = run.outcome === PipelineRunOutcome.FAILED
            const cancelled = run.outcome === PipelineRunOutcome.CANCELLED
            return (
              <button
                key={key}
                type="button"
                aria-pressed={on}
                aria-label={`Run ${name}, ${runOutcomeLabel(run.outcome).toLowerCase()}, ${runTook(run.durationMs)}`}
                onClick={() => onSelect(key)}
                className="group flex min-w-9 flex-1 cursor-pointer flex-col items-center focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
              >
                <span
                  className={cn(
                    "h-7 leading-6 tabular-nums group-hover:underline",
                    on
                      ? "font-cond text-count font-semibold text-foreground"
                      : "text-note text-muted-foreground",
                  )}
                >
                  {name}
                </span>
                <i
                  aria-hidden="true"
                  className={cn("flex-none bg-line", on ? "w-[9px]" : "w-[5px]")}
                  style={{ height: Math.max(6, (Number(run.durationMs) / longest) * LONGEST) }}
                />
                {failed || cancelled ? (
                  <Station state={failed ? "fail" : "next"} className="-mt-0.5" />
                ) : (
                  <i
                    aria-hidden="true"
                    className={cn("h-[5px] flex-none bg-line", on ? "w-[21px]" : "w-[15px]")}
                  />
                )}
              </button>
            )
          })}
        </div>
      </div>
    </div>
  )
}

const HEAD = "h-9 pr-4 text-left text-note font-medium whitespace-nowrap text-muted-foreground"
const CELL = "h-10 pr-4 text-(--text-secondary)"
const SELECT =
  "h-9 max-w-full min-w-40 rounded-[4px] border border-input bg-card px-2.5 text-console font-normal pointer-coarse:h-11"

function CompareRuns({
  keyed,
  baseline,
  target,
  onBaseline,
  onTarget,
  onSelectStep,
}: {
  keyed: readonly KeyedRun[]
  baseline: KeyedRun
  target: KeyedRun
  onBaseline: (key: string) => void
  onTarget: (key: string) => void
  onSelectStep?: (stepName: string) => void
}) {
  const comparison = comparePipelineRuns(baseline.run, target.run)
  const picker = (label: string, value: string, onChange: (key: string) => void) => (
    <label className="grid min-w-0 gap-1.5 text-note font-medium">
      {label}
      <select value={value} onChange={(event) => onChange(event.target.value)} className={SELECT}>
        {keyed.map((item) => (
          <option key={item.key} value={item.key}>
            Run {item.name}, {runOutcomeLabel(item.run.outcome).toLowerCase()}
          </option>
        ))}
      </select>
    </label>
  )
  return (
    <div data-testid="pipeline-run-comparison">
      <div className="flex flex-wrap items-end gap-x-5 gap-y-3 pt-2">
        {picker("Run", target.key, onTarget)}
        {picker("Against", baseline.key, onBaseline)}
        <p className="pb-2 text-(--text-secondary)">
          {comparisonSentence(comparison)}
        </p>
      </div>
      {comparison.steps.length > 0 ? (
        <div className="relative overflow-x-auto pt-2">
          <table className="w-full border-collapse">
            <caption className="sr-only">
              Run {target.name} against run {baseline.name}, step by step
            </caption>
            <thead>
              <tr className="border-b border-rule-strong">
                <th scope="col" className={HEAD}>
                  Step
                </th>
                <th scope="col" className={HEAD}>
                  Run {baseline.name}
                </th>
                <th scope="col" className={HEAD}>
                  Run {target.name}
                </th>
                <th scope="col" className={HEAD}>
                  Change
                </th>
                <th scope="col" className={cn(HEAD, "pr-0 text-right")}>
                  Time
                </th>
              </tr>
            </thead>
            <tbody>
              {comparison.steps.map((row) => (
                <tr key={row.stepName} className="border-b border-rule last:border-b-0">
                  <th scope="row" className="h-10 pr-4 text-left font-normal">
                    {onSelectStep ? (
                      <button
                        type="button"
                        onClick={() => onSelectStep(row.stepName)}
                        className="cursor-pointer font-cond text-count leading-6 font-semibold hover:underline"
                      >
                        {row.stepName}
                      </button>
                    ) : (
                      <span className="font-cond text-count leading-6 font-semibold">
                        {row.stepName}
                      </span>
                    )}
                  </th>
                  <td className={CELL}>
                    <StepResult step={row.baseline} />
                  </td>
                  <td className={CELL}>
                    <StepResult step={row.target} />
                  </td>
                  <td
                    className={cn(
                      CELL,
                      "text-note",
                      row.outcomeChange === "regressed" && "text-status-failed-text",
                      row.outcomeChange === "changed" && "text-status-degraded-text",
                    )}
                  >
                    {CHANGE_WORDS[row.outcomeChange]}
                  </td>
                  <td className={cn(CELL, "pr-0 text-right text-note tabular-nums")}>
                    {row.durationDeltaMs === null ? null : <Delta ms={row.durationDeltaMs} />}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
    </div>
  )
}

function comparisonSentence({ baseline, target, durationDeltaMs }: PipelineRunComparison): string {
  const was = runOutcomeLabel(baseline.outcome).toLowerCase()
  const is = runOutcomeLabel(target.outcome).toLowerCase()
  const outcome = was === is ? `Both ${was}.` : `It ${was} before and ${is} here.`
  if (durationDeltaMs === null) return outcome
  if (Math.abs(durationDeltaMs) < 1000) return `${outcome} They took as long as each other.`
  return `${outcome} This one took ${formatDuration(Math.abs(durationDeltaMs))} ${durationDeltaMs > 0 ? "longer" : "less"}.`
}

const CHANGE_WORDS: Record<StepRunComparison["outcomeChange"], string> = {
  improved: "Recovered",
  regressed: "Broke",
  added: "New step",
  removed: "Step is gone",
  changed: "Changed",
  unchanged: "Same",
}

function StepResult({ step }: { step: PipelineRunStep | null }) {
  if (!step) return <span className="text-note text-muted-foreground">Not in this run</span>
  return (
    <span className="flex flex-wrap items-center gap-x-2">
      <StatusPill tone={phaseMark(step.phase)} label={phaseLabel(step.phase)} />
      {step.durationMs > BigInt(0) ? (
        <span className="text-note tabular-nums">{formatDuration(Number(step.durationMs))}</span>
      ) : null}
    </span>
  )
}

function Delta({ ms }: { ms: number }) {
  return (
    <span
      className={cn(
        "font-medium tabular-nums",
        ms > 1000 ? "text-status-degraded-text" : "text-foreground",
      )}
    >
      {formatDurationDelta(ms)}
    </span>
  )
}

function AllRuns({
  keyed,
  canRetryInPlace,
  onOpenRetryStep,
  cloneHref,
}: {
  keyed: readonly KeyedRun[]
  canRetryInPlace: boolean
  onOpenRetryStep?: (stepName: string) => void
  cloneHref: string
}) {
  return (
    <div className="relative overflow-x-auto pt-2">
      <table className="w-full border-collapse">
        <caption className="sr-only">Runs on record, newest first</caption>
        <thead>
          <tr className="border-b border-rule-strong">
            <th scope="col" className={HEAD}>
              Run
            </th>
            <th scope="col" className={HEAD}>
              State
            </th>
            <th scope="col" className={cn(HEAD, "hidden sm:table-cell")}>
              Steps
            </th>
            <th scope="col" className={HEAD}>
              Took
            </th>
            <th scope="col" className={cn(HEAD, "hidden md:table-cell")}>
              Started by
            </th>
            <th scope="col" className={cn(HEAD, "hidden md:table-cell")}>
              Ended
            </th>
            <th scope="col" className={cn(HEAD, "pr-0")}>
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {keyed.map(({ key, name, run }) => {
            const failedStep = run.steps.find((step) => step.phase === "Failed")
            return (
              <tr key={key} className="border-b border-rule last:border-b-0">
                <th scope="row" className="h-11 py-1.5 pr-4 text-left font-normal">
                  <span className="font-cond text-count leading-6 font-semibold">{name}</span>
                  {run.identity?.name ? (
                    <span className="block font-mono text-meta break-all text-muted-foreground">
                      {run.identity.name}
                    </span>
                  ) : null}
                </th>
                <td className={CELL}>
                  <StatusPill
                    tone={runOutcomeTone(run.outcome)}
                    label={runOutcomeLabel(run.outcome)}
                  />
                </td>
                <td className={cn(CELL, "hidden tabular-nums sm:table-cell")}>
                  {run.stepsSucceeded} of {run.stepsTotal}
                </td>
                <td className={cn(CELL, "tabular-nums")}>{runTook(run.durationMs)}</td>
                <td className={cn(CELL, "hidden md:table-cell")}>
                  {run.triggeredBy || "the controller"}
                </td>
                <td className={cn(CELL, "hidden whitespace-nowrap tabular-nums md:table-cell")}>
                  {runFinished(run.finishedAtUnixMs)}
                </td>
                <td className="py-1 text-right whitespace-nowrap">
                  {canRetryInPlace && failedStep && onOpenRetryStep ? (
                    <ConsoleButton tone="quiet" onClick={() => onOpenRetryStep(failedStep.name)}>
                      Try {failedStep.name} again
                    </ConsoleButton>
                  ) : null}
                  <Link href={cloneHref} className={consoleButtonClass("quiet")}>
                    Copy and run
                  </Link>
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
