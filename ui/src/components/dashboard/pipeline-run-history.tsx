"use client"

import Link from "next/link"
import { useMemo, useState } from "react"
import { CopyPlus, GitCompareArrows, RotateCcw } from "lucide-react"

import {
  PipelineRunOutcome,
  type PipelineRunStep,
  type PipelineRunSummary,
} from "@/gen/paprika/v1/api_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { StatusPill } from "@/components/ui/status-chip"
import type { StatusTone } from "@/lib/status-tone"
import { formatDuration, phaseLabel, phaseTone } from "@/app/dashboard/pipelines/pipeline-model"
import { cn } from "@/lib/utils"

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

export function runOutcomeLabel(outcome: PipelineRunOutcome): string {
  switch (outcome) {
    case PipelineRunOutcome.SUCCEEDED:
      return "Succeeded"
    case PipelineRunOutcome.FAILED:
      return "Failed"
    case PipelineRunOutcome.CANCELLED:
      return "Cancelled"
    default:
      return "Unknown"
  }
}

export function runOutcomeTone(outcome: PipelineRunOutcome): StatusTone {
  switch (outcome) {
    case PipelineRunOutcome.SUCCEEDED:
      return "healthy"
    case PipelineRunOutcome.FAILED:
      return "failed"
    case PipelineRunOutcome.CANCELLED:
      return "unknown"
    default:
      return "pending"
  }
}

export function formatDurationDelta(deltaMs: number | null): string {
  if (deltaMs === null || !Number.isFinite(deltaMs)) return "—"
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

function runOptionLabel(run: PipelineRunSummary, index: number): string {
  const num = run.runNumber > BigInt(0) ? `#${run.runNumber.toString()}` : `#${index + 1}`
  const name = run.identity?.name ? ` · ${run.identity.name}` : ""
  return `${num}${name} (${runOutcomeLabel(run.outcome)})`
}

function formatRunFinished(unixMs: bigint): string {
  const value = Number(unixMs)
  if (!Number.isFinite(value) || value <= 0) return "—"
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? "—" : d.toLocaleString()
}

export interface PipelineRunHistoryBoardProps {
  pipelineNamespace: string
  pipelineName: string
  runs: readonly PipelineRunSummary[]
  canRetryInPlace?: boolean
  onSelectStep?: (stepName: string) => void
  onOpenRetryStep?: (stepName: string) => void
}

export function PipelineRunHistoryBoard({
  pipelineNamespace,
  pipelineName,
  runs,
  canRetryInPlace = false,
  onSelectStep,
  onOpenRetryStep,
}: PipelineRunHistoryBoardProps) {
  const [baselineKey, setBaselineKey] = useState<string>("")
  const [targetKey, setTargetKey] = useState<string>("")
  const [compareOpen, setCompareOpen] = useState<boolean>(true)

  const keyedRuns = useMemo(
    () => runs.map((run, idx) => ({ key: runKey(run, idx), run, idx })),
    [runs]
  )

  const effectiveTarget = useMemo(() => {
    if (keyedRuns.length === 0) return null
    return keyedRuns.find((r) => r.key === targetKey) ?? keyedRuns[0]
  }, [keyedRuns, targetKey])

  const effectiveBaseline = useMemo(() => {
    if (keyedRuns.length < 2) return null
    return keyedRuns.find((r) => r.key === baselineKey) ?? keyedRuns[1]
  }, [keyedRuns, baselineKey])

  const comparison = useMemo(() => {
    if (!effectiveBaseline || !effectiveTarget) return null
    return comparePipelineRuns(effectiveBaseline.run, effectiveTarget.run)
  }, [effectiveBaseline, effectiveTarget])

  const cloneHref = `/dashboard/pipelines/editor/?namespace=${encodeURIComponent(pipelineNamespace)}&name=${encodeURIComponent(pipelineName)}&clone=1`

  return (
    <Blueprint>
      <BoardHeader
        title="Run history"
        meta={
          runs.length === 0
            ? "No completed runs recorded"
            : `${runs.length} recorded ${runs.length === 1 ? "run" : "runs"}`
        }
        actions={
          runs.length >= 2 ? (
            <Button
              variant="outline"
              size="sm"
              type="button"
              onClick={() => setCompareOpen((open) => !open)}
              aria-expanded={compareOpen}
            >
              <GitCompareArrows aria-hidden className="size-3.5" />
              {compareOpen ? "Hide comparison" : "Compare runs"}
            </Button>
          ) : undefined
        }
      />

      {runs.length === 0 ? (
        <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-4 text-note text-muted-foreground">
          <span>
            No completed executions recorded yet for{" "}
            <span className="font-mono text-foreground">{pipelineName}</span>.
          </span>
          <Link
            href={cloneHref}
            className="inline-flex items-center gap-1.5 border border-rule bg-card px-2.5 py-1 font-mono text-meta text-foreground hover:bg-inset"
          >
            <CopyPlus aria-hidden className="size-3.5" />
            Clone &amp; re-run YAML
          </Link>
        </div>
      ) : (
        <div className="divide-y divide-rule">
          <div className="overflow-x-auto">
            <table className="w-full min-w-[560px] border-collapse text-left text-note">
              <thead>
                <tr className="border-b border-rule bg-inset/50 font-mono text-kicker tracking-[0.08em] text-steel-600 uppercase">
                  <th className="px-3.5 py-2 font-medium">Run</th>
                  <th className="px-3 py-2 font-medium">Outcome</th>
                  <th className="px-3 py-2 font-medium">Steps</th>
                  <th className="px-3 py-2 font-medium">Duration</th>
                  <th className="px-3 py-2 font-medium">Triggered by</th>
                  <th className="px-3 py-2 font-medium">Finished</th>
                  <th className="px-3.5 py-2 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-rule/70">
                {keyedRuns.map(({ key, run, idx }) => {
                  const failedStep = run.steps.find((s) => s.phase === "Failed")
                  return (
                    <tr key={key} className="hover:bg-inset/35">
                      <td className="px-3.5 py-2.5 font-mono text-foreground">
                        <div className="font-medium">
                          {run.runNumber > BigInt(0) ? `#${run.runNumber.toString()}` : `#${idx + 1}`}
                        </div>
                        {run.identity?.name ? (
                          <div className="text-meta text-muted-foreground">{run.identity.name}</div>
                        ) : null}
                      </td>
                      <td className="px-3 py-2.5">
                        <StatusPill
                          tone={runOutcomeTone(run.outcome)}
                          label={runOutcomeLabel(run.outcome)}
                        />
                      </td>
                      <td className="px-3 py-2.5 font-mono tabular-nums text-foreground">
                        {run.stepsSucceeded}/{run.stepsTotal}
                      </td>
                      <td className="px-3 py-2.5 font-mono tabular-nums text-foreground">
                        {run.durationMs > BigInt(0) ? formatDuration(Number(run.durationMs)) : "—"}
                      </td>
                      <td className="px-3 py-2.5 font-mono text-muted-foreground">
                        {run.triggeredBy || "controller"}
                      </td>
                      <td className="px-3 py-2.5 font-mono text-meta text-muted-foreground">
                        {formatRunFinished(run.finishedAtUnixMs)}
                      </td>
                      <td className="px-3.5 py-2.5 text-right">
                        <div className="inline-flex flex-wrap items-center justify-end gap-1.5">
                          {canRetryInPlace && failedStep && onOpenRetryStep ? (
                            <Button
                              variant="outline"
                              size="sm"
                              type="button"
                              onClick={() => onOpenRetryStep(failedStep.name)}
                            >
                              <RotateCcw aria-hidden className="size-3" />
                              Retry {failedStep.name}
                            </Button>
                          ) : null}
                          <Link
                            href={cloneHref}
                            className="inline-flex items-center gap-1 border border-rule bg-card px-2 py-1 font-mono text-meta text-foreground hover:bg-inset"
                          >
                            <CopyPlus aria-hidden className="size-3" />
                            Clone
                          </Link>
                        </div>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>

          {compareOpen && comparison && effectiveBaseline && effectiveTarget ? (
            <div className="bg-inset/25 px-4 py-3.5" data-testid="pipeline-run-comparison">
              <div className="flex flex-wrap items-end justify-between gap-3">
                <div className="flex flex-wrap items-center gap-3">
                  <label className="flex flex-col gap-1">
                    <span className="font-mono text-kicker tracking-[0.08em] text-steel-600 uppercase">
                      Baseline run (A)
                    </span>
                    <select
                      aria-label="Baseline run"
                      value={effectiveBaseline.key}
                      onChange={(e) => setBaselineKey(e.target.value)}
                      className="h-8 border border-rule bg-card px-2 font-mono text-note text-foreground"
                    >
                      {keyedRuns.map((item) => (
                        <option key={item.key} value={item.key}>
                          {runOptionLabel(item.run, item.idx)}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label className="flex flex-col gap-1">
                    <span className="font-mono text-kicker tracking-[0.08em] text-steel-600 uppercase">
                      Target run (B)
                    </span>
                    <select
                      aria-label="Target run"
                      value={effectiveTarget.key}
                      onChange={(e) => setTargetKey(e.target.value)}
                      className="h-8 border border-rule bg-card px-2 font-mono text-note text-foreground"
                    >
                      {keyedRuns.map((item) => (
                        <option key={item.key} value={item.key}>
                          {runOptionLabel(item.run, item.idx)}
                        </option>
                      ))}
                    </select>
                  </label>
                </div>

                <div className="flex flex-wrap items-center gap-2 font-mono text-meta">
                  <span className="text-muted-foreground">Outcome:</span>
                  <span className="text-foreground">
                    {runOutcomeLabel(comparison.baseline.outcome)} →{" "}
                    {runOutcomeLabel(comparison.target.outcome)}
                  </span>
                  <span className="text-muted-foreground">· Total delta:</span>
                  <span
                    className={cn(
                      "tabular-nums font-semibold",
                      comparison.durationDeltaMs !== null && comparison.durationDeltaMs < -1000
                        ? "text-status-healthy-text"
                        : comparison.durationDeltaMs !== null && comparison.durationDeltaMs > 1000
                          ? "text-status-degraded-text"
                          : "text-foreground"
                    )}
                  >
                    {formatDurationDelta(comparison.durationDeltaMs)}
                  </span>
                </div>
              </div>

              {comparison.steps.length > 0 ? (
                <div className="mt-3 overflow-x-auto border border-rule bg-card">
                  <table className="w-full min-w-[520px] border-collapse text-left text-note">
                    <thead>
                      <tr className="border-b border-rule bg-inset/50 font-mono text-kicker tracking-[0.08em] text-steel-600 uppercase">
                        <th className="px-3 py-1.5 font-medium">Step</th>
                        <th className="px-3 py-1.5 font-medium">Baseline (A)</th>
                        <th className="px-3 py-1.5 font-medium">Target (B)</th>
                        <th className="px-3 py-1.5 font-medium">Outcome delta</th>
                        <th className="px-3 py-1.5 text-right font-medium">Duration delta</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-rule/70">
                      {comparison.steps.map((row) => (
                        <tr key={row.stepName} className="hover:bg-inset/30">
                          <td className="px-3 py-2 font-mono">
                            {onSelectStep ? (
                              <button
                                type="button"
                                onClick={() => onSelectStep(row.stepName)}
                                className="text-left text-primary hover:underline"
                              >
                                {row.stepName}
                              </button>
                            ) : (
                              <span className="text-foreground">{row.stepName}</span>
                            )}
                          </td>
                          <td className="px-3 py-2">
                            {row.baseline ? (
                              <div className="flex items-center gap-2">
                                <StatusPill
                                  tone={phaseTone(row.baseline.phase)}
                                  label={phaseLabel(row.baseline.phase)}
                                />
                                <span className="font-mono text-meta tabular-nums text-muted-foreground">
                                  {row.baseline.durationMs > BigInt(0)
                                    ? formatDuration(Number(row.baseline.durationMs))
                                    : "—"}
                                </span>
                              </div>
                            ) : (
                              <span className="font-mono text-meta text-muted-foreground">—</span>
                            )}
                          </td>
                          <td className="px-3 py-2">
                            {row.target ? (
                              <div className="flex items-center gap-2">
                                <StatusPill
                                  tone={phaseTone(row.target.phase)}
                                  label={phaseLabel(row.target.phase)}
                                />
                                <span className="font-mono text-meta tabular-nums text-muted-foreground">
                                  {row.target.durationMs > BigInt(0)
                                    ? formatDuration(Number(row.target.durationMs))
                                    : "—"}
                                </span>
                              </div>
                            ) : (
                              <span className="font-mono text-meta text-muted-foreground">—</span>
                            )}
                          </td>
                          <td className="px-3 py-2 font-mono text-meta">
                            {row.outcomeChange === "improved" ? (
                              <span className="text-status-healthy-text">Recovered</span>
                            ) : row.outcomeChange === "regressed" ? (
                              <span className="text-status-failed-text">Regressed</span>
                            ) : row.outcomeChange === "added" ? (
                              <span className="text-primary">Added step</span>
                            ) : row.outcomeChange === "removed" ? (
                              <span className="text-muted-foreground">Removed step</span>
                            ) : row.outcomeChange === "changed" ? (
                              <span className="text-status-degraded-text">Changed</span>
                            ) : (
                              <span className="text-muted-foreground">Unchanged</span>
                            )}
                          </td>
                          <td className="px-3 py-2 text-right font-mono text-meta tabular-nums">
                            <span
                              className={cn(
                                row.durationDeltaMs !== null && row.durationDeltaMs < -1000
                                  ? "text-status-healthy-text"
                                  : row.durationDeltaMs !== null && row.durationDeltaMs > 1000
                                    ? "text-status-degraded-text"
                                    : "text-muted-foreground"
                              )}
                            >
                              {formatDurationDelta(row.durationDeltaMs)}
                            </span>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : null}
            </div>
          ) : null}
        </div>
      )}
    </Blueprint>
  )
}
