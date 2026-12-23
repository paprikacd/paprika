"use client"

import Link from "next/link"

import { LifecyclePhaseState } from "@/gen/paprika/v1/api_pb"
import { worstTone, type StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

import { plural } from "./data-state"
import { BoardFootnote, More } from "./overview-board"

/**
 * The six phases, in `LifecyclePhase` order 1..6. The vector on a fleet row is
 * always six entries in this order, so position is the phase.
 */
const PHASE_LABELS = [
  "Source",
  "Build",
  "Test",
  "Render",
  "Deploy",
  "Verify",
] as const

/**
 * A phase state maps onto a status tone so the phases read in the same
 * vocabulary as everything else. `NOT_APPLICABLE` maps to nothing on purpose:
 * an application with no test stage is inert at Test, not unknown at Test, and
 * counting it either way would misstate the fleet.
 */
function toneOfPhaseState(state: LifecyclePhaseState): StatusTone | null {
  switch (state) {
    case LifecyclePhaseState.SUCCEEDED:
      return "healthy"
    case LifecyclePhaseState.RUNNING:
      return "progressing"
    case LifecyclePhaseState.BLOCKED:
      return "degraded"
    case LifecyclePhaseState.FAILED:
      return "failed"
    case LifecyclePhaseState.PENDING:
      return "pending"
    case LifecyclePhaseState.NOT_APPLICABLE:
      return null
    default:
      return "unknown"
  }
}

const DETAIL_ORDER: readonly { state: LifecyclePhaseState; word: string }[] = [
  { state: LifecyclePhaseState.FAILED, word: "failed" },
  { state: LifecyclePhaseState.BLOCKED, word: "blocked" },
  { state: LifecyclePhaseState.RUNNING, word: "running" },
  { state: LifecyclePhaseState.PENDING, word: "pending" },
  { state: LifecyclePhaseState.UNKNOWN, word: "not reported" },
  { state: LifecyclePhaseState.SUCCEEDED, word: "succeeded" },
  { state: LifecyclePhaseState.NOT_APPLICABLE, word: "without this phase" },
]

export interface LifecyclePhaseSummary {
  label: (typeof PHASE_LABELS)[number]
  /** Applications running, blocked or failing at this phase. */
  inFlight: number
  /** Applications the vector actually described at this phase. */
  described: number
  tone: StatusTone
  detail: string
}

/**
 * Rolls a set of six-entry lifecycle vectors up into one figure per phase.
 *
 * Every number here is a count of the vectors handed in — the caller states the
 * sample it drew them from, because a windowed aggregate presented as a fleet
 * total is exactly the lie the degraded-mode contract exists to prevent.
 */
export function summarizeLifecycle(
  vectors: readonly (readonly LifecyclePhaseState[])[]
): LifecyclePhaseSummary[] {
  return PHASE_LABELS.map((label, position) => {
    const tally = new Map<LifecyclePhaseState, number>()
    for (const vector of vectors) {
      const state = vector[position] ?? LifecyclePhaseState.UNSPECIFIED
      tally.set(state, (tally.get(state) ?? 0) + 1)
    }

    const countOf = (state: LifecyclePhaseState) => tally.get(state) ?? 0
    const inFlight =
      countOf(LifecyclePhaseState.RUNNING) +
      countOf(LifecyclePhaseState.BLOCKED) +
      countOf(LifecyclePhaseState.FAILED)

    const tones = new Set<StatusTone>()
    let described = 0
    for (const [state, count] of tally) {
      const tone = toneOfPhaseState(state)
      if (tone === null) continue
      described += count
      tones.add(tone)
    }

    const detail = DETAIL_ORDER.filter(({ state }) => countOf(state) > 0)
      .map(({ state, word }) => `${countOf(state)} ${word}`)
      .join(", ")

    return {
      label,
      inFlight,
      described,
      tone: worstTone([...tones]),
      detail: detail || "nothing reported",
    }
  })
}

/** Where each phase is looked after. */
const PHASE_PAGE: Record<(typeof PHASE_LABELS)[number], string> = {
  Source: "/dashboard/repositories/",
  Build: "/dashboard/pipelines/",
  Test: "/dashboard/pipelines/",
  Render: "/dashboard/diff/",
  Deploy: "/dashboard/rollouts/",
  Verify: "/dashboard/rollouts/",
}

/**
 * Where work is happening, by delivery phase: a figure each, and what is
 * behind it on request.
 *
 * It only exists when a lifecycle projection does, and it gives no phase it
 * cannot substantiate, which is why `sampleSize` and `total` are required:
 * the reader is always told what the figures are counted over.
 */
export function LifecycleBoard({
  phases,
  sampleSize,
  total,
}: {
  phases: readonly LifecyclePhaseSummary[]
  sampleSize: number
  total: bigint
}) {
  const complete = BigInt(sampleSize) >= total

  return (
    <>
      <ol
        aria-label="Where work is happening, by phase"
        className="mt-3.5 grid list-none grid-cols-6 gap-x-2"
      >
        {phases.map((phase) => (
          <li key={phase.label} className="min-w-0">
            <Link
              href={PHASE_PAGE[phase.label]}
              title={phase.detail}
              className="block text-meta font-medium text-muted-foreground pointer-coarse:min-h-11"
            >
              <span
                aria-hidden="true"
                className={cn(
                  "block font-cond text-board leading-6 font-semibold tabular-nums",
                  phase.inFlight === 0
                    ? "text-ahead"
                    : phase.tone === "failed"
                      ? "text-status-failed-text"
                      : "text-foreground"
                )}
              >
                {phase.inFlight}
              </span>
              <span aria-hidden="true" className="block truncate">
                {phase.label}
              </span>
              <span className="sr-only">
                {phase.inFlight} of {phase.described}{" "}
                {plural(phase.described, "application")} running, blocked or
                failing at {phase.label}
              </span>
            </Link>
          </li>
        ))}
      </ol>
      <More label="What each phase says">
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 pt-2 text-note">
          {phases.map((phase) => (
            <div key={phase.label} className="contents">
              <dt className="font-medium">{phase.label}</dt>
              <dd className="text-(--text-secondary)">{phase.detail}</dd>
            </div>
          ))}
        </dl>
        <BoardFootnote>
          A figure counts the applications running, blocked or failing at that
          phase
          {complete
            ? "."
            : `, among the ${sampleSize} that matter most of ${total.toString()}.`}
        </BoardFootnote>
      </More>
    </>
  )
}
