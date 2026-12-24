import {
  ComputeBasis,
  DataClass,
  DataState,
  Pipeline,
  type PipelineEvent,
  type PipelineRunSummary,
  type PipelineRunStep,
  PipelineRunOutcome,
  StepStatus,
} from "@/gen/paprika/v1/api_pb"
import { indexDataSources, type DataSourceIndex } from "@/lib/data-state"
import type { MarkTone } from "@/components/ui/status-chip"
import type { StatusTone } from "@/lib/status-tone"

/**
 * §4 of the backend design is normative: every derived number travels with a
 * `DataState`, and a state that is not `OK` or `STALE` means the console has
 * no number to draw. This module turns those enums into the three things a
 * surface can actually do — render, grey out with a reason, or not exist —
 * so no view has to re-derive the rule and get it subtly wrong.
 */
export type Availability =
  | { readonly kind: "ok" }
  | { readonly kind: "stale"; readonly observedAtMs: number }
  /** NOT_CONFIGURED. The surface must not appear at all. */
  | { readonly kind: "absent" }
  /** NOT_AVAILABLE / ERROR / FORBIDDEN. Greyed, with the server's reason. */
  | { readonly kind: "unavailable"; readonly reason: string }

/**
 * The server sanitises `unavailable_reason`, but it is allowed to be empty.
 * A surface still has to say something, and "0" is not an option.
 */
export const GENERIC_UNAVAILABLE_REASON = "Not reported by the control plane"

export function availabilityOf(
  state: DataState | undefined,
  options: { reason?: string; observedAtMs?: number } = {},
): Availability {
  switch (state) {
    case DataState.OK:
      return { kind: "ok" }
    case DataState.STALE:
      return { kind: "stale", observedAtMs: options.observedAtMs ?? 0 }
    case DataState.NOT_AVAILABLE:
    case DataState.ERROR:
    case DataState.FORBIDDEN:
      return {
        kind: "unavailable",
        reason: options.reason?.trim() || GENERIC_UNAVAILABLE_REASON,
      }
    default:
      // NOT_CONFIGURED, UNSPECIFIED, and anything a newer server invents.
      // Hiding is the only safe default: an unknown state is not a number.
      return { kind: "absent" }
  }
}

/** True when the surface should be drawn at all (greyed counts as drawn). */
export function isRenderable(availability: Availability): boolean {
  return availability.kind !== "absent"
}

/** True when numerics are populated. Only OK and STALE qualify. */
export function hasNumerics(availability: Availability): boolean {
  return availability.kind === "ok" || availability.kind === "stale"
}

/** The narrower of a data class and one field's own state. */
export function narrowAvailability(
  outer: Availability,
  inner: Availability,
): Availability {
  if (outer.kind === "absent" || inner.kind === "absent") return { kind: "absent" }
  if (outer.kind === "unavailable") return outer
  if (inner.kind === "unavailable") return inner
  if (outer.kind === "stale") return outer
  return inner
}

// The index shape and the probe are console-wide; this route only projects
// them onto its own `Availability` vocabulary.
export { indexDataSources, type DataSourceIndex }

/**
 * Resolves one data class. An index the console never managed to fetch means
 * every class is absent — failing closed, so a broken probe hides boards
 * rather than inventing them.
 */
export function classAvailability(
  index: DataSourceIndex | null,
  dataClass: DataClass,
): Availability {
  const source = index?.get(dataClass)
  if (!source) return { kind: "absent" }
  return availabilityOf(source.state, {
    reason: source.unavailableReason,
    observedAtMs: Number(source.observedAtUnixMs),
  })
}

/* ── Phases ─────────────────────────────────────────────────────────── */

const STEP_TONES: Readonly<Record<string, StatusTone>> = {
  Succeeded: "healthy",
  Running: "progressing",
  Failed: "failed",
  Skipped: "missing",
  Cancelled: "unknown",
  Pending: "pending",
}

const TERMINAL_PHASES: ReadonlySet<string> = new Set([
  "Succeeded",
  "Failed",
  "Skipped",
  "Cancelled",
])

export function phaseTone(phase: string | undefined): StatusTone {
  if (!phase) return "pending"
  return STEP_TONES[phase] ?? "unknown"
}

/** The mark for a phase: what is running is the one thing that is live. */
export function phaseMark(phase: string | undefined): MarkTone {
  return phase === "Running" ? "live" : phaseTone(phase)
}

/** The control plane's own word for the phase, never a tone name. */
export function phaseLabel(phase: string | undefined): string {
  return phase && phase.length > 0 ? phase : "Pending"
}

export function isTerminalPhase(phase: string | undefined): boolean {
  return Boolean(phase && TERMINAL_PHASES.has(phase))
}

/* ── Time ───────────────────────────────────────────────────────────── */

function pad2(value: number): string {
  return value < 10 ? `0${value}` : String(value)
}

/** `4s`, `1m 06s`, `2h 04m`. Never negative, never scientific. */
export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return "0s"
  const totalSeconds = Math.floor(ms / 1000)
  if (totalSeconds < 60) return `${totalSeconds}s`
  const minutes = Math.floor(totalSeconds / 60)
  if (minutes < 60) return `${minutes}m ${pad2(totalSeconds % 60)}s`
  const hours = Math.floor(minutes / 60)
  return `${hours}h ${pad2(minutes % 60)}m`
}

/** Seconds-since-epoch, as the pipeline messages carry them. */
function secondsToMs(value: bigint | undefined): number | null {
  if (value === undefined) return null
  const ms = Number(value) * 1000
  return Number.isFinite(ms) && ms > 0 ? ms : null
}

export function stepElapsedMs(
  status: StepStatus | null | undefined,
  nowMs: number,
): number | null {
  const started = secondsToMs(status?.startedAt)
  if (started === null) return null
  const completed = secondsToMs(status?.completedAt)
  return Math.max(0, (completed ?? nowMs) - started)
}

export function pipelineStartedAtMs(pipeline: Pipeline): number | null {
  const starts = pipeline.stepStatuses
    .map((status) => secondsToMs(status.startedAt))
    .filter((value): value is number => value !== null)
  if (starts.length > 0) return Math.min(...starts)
  return secondsToMs(pipeline.createdAt)
}

export function pipelineElapsedMs(
  pipeline: Pipeline,
  nowMs: number,
): number | null {
  const started = pipelineStartedAtMs(pipeline)
  if (started === null) return null
  if (isTerminalPhase(pipeline.phase)) {
    const ends = pipeline.stepStatuses
      .map((status) => secondsToMs(status.completedAt))
      .filter((value): value is number => value !== null)
    if (ends.length > 0) return Math.max(0, Math.max(...ends) - started)
  }
  return Math.max(0, nowMs - started)
}

export interface StepProgress {
  done: number
  total: number
}

export interface StepMetricsSummary {
  succeeded: number
  failed: number
  skipped: number
  running: number
  pending: number
  completedCount: number
  avgDurationMs: number | null
  slowestStep: { name: string; durationMs: number } | null
}

/**
 * Summarizes real per-step execution outcomes and durations from stepStatuses.
 * Never invents durations: only steps with both startedAt and completedAt
 * contribute to avgDurationMs and slowestStep.
 */
export function stepMetricsSummary(pipeline: Pipeline): StepMetricsSummary {
  let succeeded = 0
  let failed = 0
  let skipped = 0
  let running = 0
  let totalCompletedMs = 0
  let completedCount = 0
  let slowestStep: { name: string; durationMs: number } | null = null

  for (const status of pipeline.stepStatuses) {
    switch (status.phase) {
      case "Succeeded":
        succeeded++
        break
      case "Failed":
        failed++
        break
      case "Skipped":
        skipped++
        break
      case "Running":
        running++
        break
    }
    const startMs = secondsToMs(status.startedAt)
    const endMs = secondsToMs(status.completedAt)
    if (startMs !== null && endMs !== null) {
      const durationMs = Math.max(0, endMs - startMs)
      totalCompletedMs += durationMs
      completedCount++
      if (!slowestStep || durationMs > slowestStep.durationMs) {
        slowestStep = { name: status.name, durationMs }
      }
    }
  }

  const accounted = succeeded + failed + skipped + running
  const pending = Math.max(0, pipeline.steps.length - accounted)

  return {
    succeeded,
    failed,
    skipped,
    running,
    pending,
    completedCount,
    avgDurationMs: completedCount > 0 ? Math.round(totalCompletedMs / completedCount) : null,
    slowestStep,
  }
}

/**
 * Applies a live PipelineEvent from StreamPipelineEvents onto the current
 * Pipeline snapshot immutably so DAG nodes and step timers update immediately.
 */
export function applyPipelineEvent(pipeline: Pipeline, event: PipelineEvent): Pipeline {
  const nextPhase = event.pipelinePhase || pipeline.phase
  if (!event.stepName) {
    if (nextPhase === pipeline.phase) return pipeline
    return new Pipeline({ ...pipeline, phase: nextPhase })
  }

  const nextStatuses = pipeline.stepStatuses.map((st) => new StepStatus({ ...st }))
  const idx = nextStatuses.findIndex((st) => st.name === event.stepName)
  const existing = idx >= 0 ? nextStatuses[idx] : undefined
  const updated = new StepStatus({
    name: event.stepName,
    phase: event.stepPhase || existing?.phase || "Pending",
    startedAt: event.startedAt ?? existing?.startedAt,
    completedAt: event.completedAt ?? existing?.completedAt,
  })
  if (idx >= 0) nextStatuses[idx] = updated
  else nextStatuses.push(updated)

  return new Pipeline({
    ...pipeline,
    phase: nextPhase,
    stepStatuses: nextStatuses,
  })
}

export function stepProgress(pipeline: Pipeline): StepProgress {
  const total = pipeline.steps.length
  const done = pipeline.stepStatuses.filter((status) =>
    isTerminalPhase(status.phase),
  ).length
  return { done: Math.min(done, total), total }
}

/** Steps that came through. A step that failed or was skipped is over, not done. */
function stepsDone(pipeline: Pipeline): number {
  return Math.min(stepMetricsSummary(pipeline).succeeded, pipeline.steps.length)
}

/** Where the pipeline has got to: "deploy, step 2 of 3", "Finished". */
export function pipelineStateWords(pipeline: Pipeline): string {
  const done = stepsDone(pipeline)
  const total = pipeline.steps.length
  const phase = phaseLabel(pipeline.phase)
  const at = (wanted: string) => {
    const names = new Set(
      pipeline.stepStatuses.filter((s) => s.phase === wanted).map((s) => s.name),
    )
    const index = pipeline.steps.findIndex((step) => names.has(step.name))
    return index < 0 ? null : { name: pipeline.steps[index].name, number: index + 1 }
  }
  switch (phase) {
    case "Succeeded":
      return "Finished"
    case "Running": {
      const step = at("Running")
      if (step) return `${step.name}, step ${step.number} of ${total}`
      return total > 0 ? `Running, ${done} of ${total} done` : "Running"
    }
    case "Failed": {
      const step = at("Failed")
      return step ? `Failed at ${step.name}` : "Failed"
    }
    case "Cancelled":
      return total > 0 ? `Cancelled, ${done} of ${total} done` : "Cancelled"
    case "Pending":
      return "Waiting to start"
    default:
      return phase
  }
}

/**
 * The top of one pipeline's page. A run number belongs to a run that ended, so
 * a pipeline that is still going is not given the number of the one before it.
 */
export function pipelineSentence(pipeline: Pipeline, provenance: RunProvenance): string {
  const done = stepsDone(pipeline)
  const total = pipeline.steps.length
  const words = pipelineStateWords(pipeline)
  const run = provenance.runNumber ? `Run ${provenance.runNumber}` : "The last run"
  const when = provenance.startedAgo ? ` It started ${provenance.startedAgo}.` : ""
  switch (phaseLabel(pipeline.phase)) {
    case "Succeeded":
      return `${run} finished, ${done === total && total > 1 ? "all" : `${done} of`} ${total} steps done.${when}`
    case "Failed":
      return `${run} ${words.charAt(0).toLowerCase()}${words.slice(1)}, ${done} of ${total} steps done.${when}`
    case "Cancelled":
      return `${run} was cancelled, ${done} of ${total} steps done.${when}`
    case "Running":
      return `${words.startsWith("Running") ? words : `On ${words}`}.${when}`
    default:
      return `${words}.`
  }
}

/** The top of the pipelines page: how many there are, and how they stand. */
export function pipelinesSentence(
  pipelines: readonly Pipeline[],
  runs: readonly PipelineRunSummary[],
): string {
  const running = pipelines.filter((p) => !isTerminalPhase(p.phase)).length
  const failed = pipelines.filter((p) => p.phase === "Failed").length
  const parts = [
    pipelines.length === 1 ? "One pipeline" : `${pipelines.length} pipelines`,
    running === 0 ? "none running" : `${running} running`,
  ]
  if (failed > 0) parts.push(`${failed} failed`)
  const first = `${parts.join(", ")}.`
  if (runs.length < 2) return first
  const finished = runs.filter((r) => r.outcome === PipelineRunOutcome.SUCCEEDED).length
  const share = Math.round((finished / runs.length) * 100)
  return `${first} Of the last ${runs.length} runs, ${share}% finished.`
}

/** The middle one of the recorded durations, or null when none was recorded. */
export function usualDurationMs(runs: readonly PipelineRunSummary[]): number | null {
  const known = runs
    .map((run) => Number(run.durationMs))
    .filter((ms) => ms > 0)
    .sort((a, b) => a - b)
  return known.length === 0 ? null : known[Math.floor((known.length - 1) / 2)]
}

/** The recorded runs of each pipeline, oldest first. */
export function indexRuns(
  runs: readonly PipelineRunSummary[],
): ReadonlyMap<string, PipelineRunSummary[]> {
  const byPipeline = new Map<string, PipelineRunSummary[]>()
  for (const run of runs) {
    if (!run.pipeline) continue
    const key = pipelineKey(run.pipeline.namespace, run.pipeline.name)
    const list = byPipeline.get(key)
    if (list) list.push(run)
    else byPipeline.set(key, [run])
  }
  for (const list of byPipeline.values()) {
    list.sort((a, b) => Number(a.runNumber - b.runNumber))
  }
  return byPipeline
}

/* ── A run's figures ────────────────────────────────────────────────── */

export interface StatCell {
  key: string
  label: string
  /** Absent when the cell is greyed: an unavailable class has no number. */
  value?: string
  /** Qualifies the number — the basis of an estimate, the cache scope. */
  note?: string
  tone?: StatusTone
  unavailableReason?: string
  /** Present when the number is stale; the cell wears an age badge. */
  staleObservedAtMs?: number
}

export interface RunContext {
  /** Availability of the PIPELINE_RUNS data class itself. */
  availability: Availability
  run: PipelineRunSummary | null
}

function staleMarker(availability: Availability): number | undefined {
  return availability.kind === "stale" ? availability.observedAtMs : undefined
}

function computeBasisNote(basis: ComputeBasis): string | undefined {
  switch (basis) {
    case ComputeBasis.MEASURED:
      return "measured"
    case ComputeBasis.REQUESTED:
      return "estimated from what it asked for"
    default:
      return undefined
  }
}

/**
 * ELAPSED and STEPS come from `GetPipeline` and are always real. Everything
 * else is a `PIPELINE_RUNS` derivative and only exists when that class says
 * so — a cache-hit rate nothing measures is not rendered as `0%`.
 */
export function pipelineStatCells(input: {
  pipeline: Pipeline
  nowMs: number
  runs: RunContext
}): StatCell[] {
  const { pipeline, nowMs, runs } = input
  const cells: StatCell[] = []

  const elapsed = pipelineElapsedMs(pipeline, nowMs)
  if (elapsed !== null) {
    cells.push({ key: "elapsed", label: "Elapsed", value: formatDuration(elapsed) })
  }

  const progress = stepProgress(pipeline)
  if (progress.total > 0) {
    const stepMetrics = stepMetricsSummary(pipeline)
    const outcomeParts: string[] = []
        if (stepMetrics.failed > 0) outcomeParts.push(`${stepMetrics.failed} failed`)
    if (stepMetrics.skipped > 0) outcomeParts.push(`${stepMetrics.skipped} skipped`)
    cells.push({
      key: "steps",
      label: "Steps",
      value: `${stepsDone(pipeline)} of ${progress.total} done`,
      note: outcomeParts.length > 0 ? outcomeParts.join(", ") : undefined,
      tone: stepMetrics.failed > 0 ? "failed" : undefined,
    })

    if (stepMetrics.avgDurationMs !== null && stepMetrics.slowestStep) {
      cells.push({
        key: "step-duration",
        label: "Average step",
        value: formatDuration(stepMetrics.avgDurationMs),
        note: `slowest was ${stepMetrics.slowestStep.name}, ${formatDuration(stepMetrics.slowestStep.durationMs)}`,
      })
    }
  }

  if (runs.availability.kind === "absent") return cells

  if (runs.availability.kind === "unavailable") {
    cells.push({
      key: "runs",
      label: "Run figures",
      unavailableReason: runs.availability.reason,
    })
    return cells
  }

  const run = runs.run
  if (!run) return cells

  const cache = run.cache
  if (cache) {
    const cacheAvailability = narrowAvailability(
      runs.availability,
      availabilityOf(cache.state, { observedAtMs: staleMarker(runs.availability) }),
    )
    if (cacheAvailability.kind === "unavailable") {
      cells.push({
        key: "cache",
        label: "From cache",
        unavailableReason: cacheAvailability.reason,
      })
    } else if (hasNumerics(cacheAvailability)) {
      cells.push({
        key: "cache",
        label: "From cache",
        value: `${Math.round(cache.hitRatio * 100)}%`,
        note: cache.scope || undefined,
        staleObservedAtMs: staleMarker(cacheAvailability),
      })
    }
  }

  const tests = run.tests
  if (tests) {
    const testAvailability = narrowAvailability(
      runs.availability,
      availabilityOf(tests.state, { observedAtMs: staleMarker(runs.availability) }),
    )
    if (testAvailability.kind === "unavailable") {
      cells.push({
        key: "tests",
        label: "Tests",
        unavailableReason: testAvailability.reason,
      })
    } else if (hasNumerics(testAvailability)) {
      const notes: string[] = []
      if (tests.failed > 0) notes.push(`${tests.failed} failed`)
      if (tests.flaked > 0) notes.push(`${tests.flaked} flaked`)
      if (tests.skipped > 0) notes.push(`${tests.skipped} skipped`)
      cells.push({
        key: "tests",
        label: "Tests",
        value: `${tests.passed} of ${tests.total} passed`,
        note: notes.join(", ") || undefined,
        tone:
          tests.failed > 0 ? "failed" : tests.flaked > 0 ? "degraded" : undefined,
        staleObservedAtMs: staleMarker(testAvailability),
      })
    }
  }

  const computeAvailability = narrowAvailability(
    runs.availability,
    availabilityOf(run.computeState, {
      observedAtMs: staleMarker(runs.availability),
    }),
  )
  if (computeAvailability.kind === "unavailable") {
    cells.push({
      key: "cpu",
      label: "CPU minutes",
      unavailableReason: computeAvailability.reason,
    })
  } else if (hasNumerics(computeAvailability)) {
    cells.push({
      key: "cpu",
      label: "CPU minutes",
      value: run.cpuMinutes.toFixed(1),
      note: computeBasisNote(run.cpuMinutesBasis),
      staleObservedAtMs: staleMarker(computeAvailability),
    })
  }

  return cells
}

/* ── Where a run came from ───────────────────────────────────────────────── */

export interface RunProvenance {
  runNumber?: string
  triggeredBy?: string
  commitShort?: string
  commitMessage?: string
  commitUrl?: string
  startedAgo?: string
}

/**
 * Where a run came from. `started … ago` is real; the run number needs
 * PIPELINE_RUNS and the commit needs COMMIT_METADATA, so each is dropped
 * independently rather than filled with a placeholder.
 */
export function runProvenance(input: {
  pipeline: Pipeline
  nowMs: number
  runs: RunContext
  commit: Availability
}): RunProvenance {
  const provenance: RunProvenance = {}

  const started = pipelineStartedAtMs(input.pipeline)
  if (started !== null) {
    provenance.startedAgo = `${formatDuration(Math.max(0, input.nowMs - started))} ago`
  }

  const run = input.runs.run
  if (!run || !hasNumerics(input.runs.availability)) return provenance

  if (run.runNumber > BigInt(0)) provenance.runNumber = `${run.runNumber}`
  if (run.triggeredBy) provenance.triggeredBy = run.triggeredBy

  const commit = run.commit
  if (!commit) return provenance
  const commitAvailability = narrowAvailability(
    input.commit,
    availabilityOf(commit.state),
  )
  if (!hasNumerics(commitAvailability)) return provenance

  const short = commit.shortRevision || commit.revision.slice(0, 7)
  if (short) provenance.commitShort = short
  if (commit.message) provenance.commitMessage = commit.message.split("\n")[0]
  if (commit.url) provenance.commitUrl = commit.url
  if (!provenance.triggeredBy && commit.authorName) {
    provenance.triggeredBy = commit.authorName
  }
  return provenance
}

/* ── Step resources ─────────────────────────────────────────────────── */

function formatMillicores(millicores: number): string | null {
  if (!Number.isFinite(millicores) || millicores <= 0) return null
  return millicores >= 1000
    ? `${(millicores / 1000).toFixed(millicores % 1000 === 0 ? 0 : 1)} CPU`
    : `${Math.round(millicores)}m CPU`
}

function formatBytes(bytes: number): string | null {
  if (!Number.isFinite(bytes) || bytes <= 0) return null
  const gib = bytes / 1024 ** 3
  if (gib >= 1) return `${gib.toFixed(gib % 1 === 0 ? 0 : 1)} GiB`
  return `${Math.round(bytes / 1024 ** 2)} MiB`
}

/**
 * `4 CPU / 8 GiB`, from the run record. Returns null when PIPELINE_RUNS
 * cannot supply it, so the caller omits the segment instead of writing
 * `0 CPU`.
 */
export function stepResourceLabel(
  step: PipelineRunStep | undefined,
  availability: Availability,
): string | null {
  if (!hasNumerics(availability)) return null
  const resources = step?.resources
  if (!resources) return null
  const cpu =
    formatMillicores(resources.cpuLimitMillicores) ??
    formatMillicores(resources.cpuRequestMillicores)
  const memory =
    formatBytes(resources.memoryLimitBytes) ??
    formatBytes(resources.memoryRequestBytes)
  const parts = [cpu, memory].filter((part): part is string => part !== null)
  return parts.length > 0 ? parts.join(" / ") : null
}

export function runStepByName(
  run: PipelineRunSummary | null,
  name: string,
): PipelineRunStep | undefined {
  return run?.steps.find((step) => step.name === name)
}

/**
 * The step a reader most likely came to look at: whatever is running, else
 * the first failure, else the first step.
 */
export function defaultSelectedStep(pipeline: Pipeline): string | null {
  const phaseOf = (name: string) =>
    pipeline.stepStatuses.find((status) => status.name === name)?.phase ?? ""
  const running = pipeline.steps.find((step) => phaseOf(step.name) === "Running")
  if (running) return running.name
  const failed = pipeline.steps.find((step) => phaseOf(step.name) === "Failed")
  if (failed) return failed.name
  return pipeline.steps[0]?.name ?? null
}

/* ── Run outcomes ───────────────────────────────────────────────────── */

export function runOutcomeTone(outcome: PipelineRunOutcome): StatusTone {
  switch (outcome) {
    case PipelineRunOutcome.SUCCEEDED:
      return "healthy"
    case PipelineRunOutcome.FAILED:
      return "failed"
    case PipelineRunOutcome.CANCELLED:
      return "unknown"
    default:
      return "unknown"
  }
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

export function pipelineKey(namespace: string, name: string): string {
  return `${namespace}/${name}`
}

/** "Run 418 finished in 2m 14s", or null when there is nothing real to say. */
export function lastRunLabel(run: PipelineRunSummary | undefined): string | null {
  if (!run) return null
  const name = run.runNumber > BigInt(0) ? `Run ${run.runNumber}` : "The last run"
  const took = run.durationMs > BigInt(0) ? formatDuration(Number(run.durationMs)) : null
  switch (run.outcome) {
    case PipelineRunOutcome.SUCCEEDED:
      return `${name} finished${took ? ` in ${took}` : ""}`
    case PipelineRunOutcome.FAILED:
      return `${name} failed${took ? ` after ${took}` : ""}`
    case PipelineRunOutcome.CANCELLED:
      return `${name} was cancelled${took ? ` after ${took}` : ""}`
    default:
      return `${name} ended${took ? ` after ${took}` : ""}`
  }
}
