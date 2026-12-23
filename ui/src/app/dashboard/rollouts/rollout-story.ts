import type { MarkTone } from "@/components/ui/status-chip"
import type { Rollout, RolloutHistoryStats } from "@/gen/paprika/v1/api_pb"
import { numbersAreReal } from "@/lib/data-state"

import {
  activeStepNumber,
  formatDurationMs,
  nextStepWeight,
  type AnalysisRow,
} from "./rollout-model"
import { deriveBlueGreenOverview } from "./bluegreen-model"

/**
 * How a rollout stands, in words. Every sentence is built from fields the API
 * sent; a field it left empty drops its clause instead of being guessed.
 */

/** A week, and a day for clocks and rounding. */
const RECENT_SLACK_MS = 8 * 24 * 60 * 60 * 1000

const GO_UNIT_MS: Record<string, number> = {
  h: 3_600_000,
  m: 60_000,
  s: 1_000,
  ms: 1,
}

/** Reads the durations Go prints, such as `1h0m0s` or `90s`. 0 when it cannot. */
export function parseGoDuration(text: string): number {
  let total = 0
  for (const [, value, unit] of text.matchAll(/(\d+(?:\.\d+)?)(ms|h|m|s)/g)) {
    total += Number(value) * GO_UNIT_MS[unit]
  }
  return total
}

/** `10 min`, `1 h 5 min`, `45 s`: short enough for a table cell. */
export function shortDuration(ms: number): string {
  const seconds = Math.ceil(ms / 1000)
  if (seconds <= 0) return ""
  if (seconds < 60) return `${seconds} s`
  const minutes = Math.round(seconds / 60)
  if (minutes < 60) return `${minutes} min`
  const hours = Math.floor(minutes / 60)
  const rest = minutes % 60
  return rest ? `${hours} h ${rest} min` : `${hours} h`
}

/**
 * How long the step in flight still waits. Undefined when the step declares no
 * wait, has not started, or the clock is not known yet.
 */
export function stepRemainingMs(rollout: Rollout, now: number): number | undefined {
  const step = rollout.canarySteps[rollout.currentStep]
  const wait = step ? parseGoDuration(step.duration) : 0
  // The API sends this one in seconds.
  const startedAt = Number(rollout.currentStepStartedAt) * 1000
  if (!wait || !startedAt || !now) return undefined
  return Math.max(0, startedAt + wait - now)
}

/**
 * Whether pod counts were reported. The API sends a bare number, so a rollout
 * that never reported any looks like one with none.
 */
export function podsKnown(rollout: Rollout): boolean {
  return (
    rollout.replicas > 0 ||
    rollout.stableReadyReplicas > 0 ||
    rollout.canaryReadyReplicas > 0
  )
}

export function isHeld(rollout: Rollout): boolean {
  return rollout.paused || rollout.phase === "Paused"
}

/** Traffic went back, or stays, on the version from before. */
export function isSentBack(rollout: Rollout): boolean {
  return (
    rollout.abort || rollout.phase === "Aborted" || rollout.phase === "RolledBack"
  )
}

export function isFinished(rollout: Rollout): boolean {
  return rollout.phase === "Healthy" && !rollout.abort
}

const KIND_WORDS: Record<string, string> = {
  BlueGreen: "Blue-green",
  ABTest: "A/B test",
}

/** `BlueGreen` is a field value; people say "Blue-green". */
export function strategyWord(strategyType: string): string {
  return KIND_WORDS[strategyType] ?? strategyType
}

export type RolloutGroup = "moving" | "stopped" | "finished" | "other"

export function rolloutGroup(rollout: Rollout): RolloutGroup {
  if (isSentBack(rollout)) return "stopped"
  switch (rollout.phase) {
    case "Progressing":
    case "Paused":
    case "Pending":
      return "moving"
    case "Degraded":
    case "Failed":
      return "stopped"
    case "Healthy":
      return "finished"
    default:
      return rollout.paused ? "moving" : "other"
  }
}

/** One row's state: a mark and a few words. */
export function rolloutStanding(
  rollout: Rollout,
  now: number,
): { tone: MarkTone; label: string } {
  const at = activeStepNumber(rollout) ? ` at ${rollout.currentWeight}%` : ""
  if (rollout.phase === "RolledBack") return { tone: "degraded", label: "Rolled back" }
  if (isSentBack(rollout)) return { tone: "failed", label: `Stopped${at}` }
  switch (rollout.phase) {
    case "Healthy":
      return { tone: "healthy", label: "Finished" }
    case "Failed":
      return { tone: "failed", label: `Failed${at}` }
    case "Degraded":
      return { tone: "degraded", label: `Degraded${at}` }
    case "Pending":
      return { tone: "pending", label: "Waiting to start" }
    case "Progressing": {
      if (rollout.paused) return { tone: "pending", label: `Held${at}` }
      if (!at) return { tone: "live", label: "Moving" }
      const left = stepRemainingMs(rollout, now)
      return {
        tone: "live",
        label: left
          ? `${rollout.currentWeight}%, ${shortDuration(left)} left`
          : `Moving, ${rollout.currentWeight}%`,
      }
    }
    default:
      return isHeld(rollout)
        ? { tone: "pending", label: `Held${at}` }
        : { tone: "unknown", label: rollout.phase || "Not reported" }
  }
}

/** The sentence under the list's title. */
export function rolloutsSay({
  rollouts,
  namespace,
  stats,
  now,
}: {
  rollouts: readonly Rollout[]
  namespace: string
  stats?: RolloutHistoryStats
  now: number
}): string {
  const held = rollouts.filter(
    (rollout) => isHeld(rollout) && rolloutGroup(rollout) === "moving",
  ).length
  const moving =
    rollouts.filter((rollout) => rolloutGroup(rollout) === "moving").length - held
  const stopped = rollouts.filter(
    (rollout) => rolloutGroup(rollout) === "stopped",
  ).length

  const standing = [`${count(moving, "Nothing is", "One is", "are")} moving`]
  if (held) standing.push(`${count(held, "", "one is", "are")} held`)
  if (stopped) standing.push(`${stopped === 1 ? "one needs" : `${stopped} need`} a look`)
  const place = namespace ? ` in ${namespace}` : ""
  return [`${list(standing)}${place}.`, historySay(stats, now)].filter(Boolean).join(" ")
}

/**
 * What finished lately. The server says since when it counted; only a window
 * that really is the last week is called that.
 */
function historySay(stats: RolloutHistoryStats | undefined, now: number): string {
  if (!stats || !numbersAreReal(stats.state) || stats.total === BigInt(0)) return ""
  const well =
    stats.succeeded === stats.total ? "all went well" : `${stats.succeeded} went well`
  const median = shortDuration(Number(stats.medianDurationMs))
  const parts = [well, median ? `half took under ${median}` : ""].filter(Boolean)
  const since = Number(stats.windowStartUnixMs)
  const lastWeek = now > 0 && since >= now - RECENT_SLACK_MS
  return `Of ${
    lastWeek
      ? `${stats.total} that finished in the last 7 days`
      : `the last ${stats.total} that finished`
  }, ${parts.join(", and ")}.`
}

function count(value: number, none: string, one: string, many: string): string {
  if (value === 0) return none
  return value === 1 ? one : `${value} ${many}`
}

function list(parts: readonly string[]): string {
  if (parts.length < 2) return parts.join("")
  return `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`
}

/** The sentence under one rollout's name. */
export function rolloutSay(
  rollout: Rollout,
  analysisRows: readonly AnalysisRow[],
  now: number,
): string {
  const sentence =
    rollout.strategyType === "BlueGreen"
      ? blueGreenSay(rollout, analysisRows, now)
      : plainSay(rollout, now)
  // The controller's own words explain a stop. Otherwise they repeat the
  // drawing, so they stay in the setup column.
  const why = rolloutGroup(rollout) === "stopped" ? rollout.message.trim() : ""
  return why ? `${sentence} ${/[.!?]$/.test(why) ? why : `${why}.`}` : sentence
}

function plainSay(rollout: Rollout, now: number): string {
  const kind =
    rollout.strategyType === "Rolling"
      ? "Rolling release"
      : strategyWord(rollout.strategyType) || "Rollout"
  const target = rollout.targetName
    ? ` on ${rollout.targetKind ? `${rollout.targetKind}/` : ""}${rollout.targetName}`
    : ""
  const step = activeStepNumber(rollout)
  const steps = rollout.canarySteps.length
  const at = step ? ` at ${rollout.currentWeight}%, step ${step} of ${steps}` : ""

  if (isFinished(rollout)) {
    return `${kind}${target}. It finished, and everyone is on this version.`
  }
  if (isSentBack(rollout)) {
    return `${kind}${target}. It stopped${at}, and all traffic is on the version from before.`
  }
  if (rollout.phase === "Failed") return `${kind}${target}. It failed${at}.`
  if (rollout.phase === "Degraded") return `${kind}${target}. It is degraded${at}.`
  if (rollout.phase === "Pending") return `${kind}${target}. It is waiting to start.`
  if (rollout.paused) {
    return `${kind}${target}. It is held${at}, and nothing moves until someone lets it go on.`
  }
  if (rollout.strategyType === "ABTest") {
    return `A/B test${target}. Requests that match go to the new version until someone promotes it.`
  }
  if (rollout.strategyType === "Mirror") {
    const share = rollout.mirrorPercent > 0 ? `${rollout.mirrorPercent}% of ` : ""
    return `Mirror${target}. The new version gets a copy of ${share}requests, and nobody sees its answers.`
  }
  if (rollout.phase === "Paused") return `${kind}${target}. It is paused${at}.`
  if (rollout.phase !== "Progressing") {
    return `${kind}${target}. Its state is not reported.`
  }
  if (!step) {
    return steps > 0
      ? `${kind}${target}. Every step is done, and the last pods are changing over.`
      : `${kind}${target}. Pods are being replaced.`
  }
  return `${kind}${target}, step ${step} of ${steps}. ${nextMove(rollout, now)}`
}

function nextMove(rollout: Rollout, now: number): string {
  const next = nextStepWeight(rollout)
  const move = next === undefined ? "It finishes" : `It moves to ${next}%`
  const left = stepRemainingMs(rollout, now)
  if (left) return `${move} in ${shortDuration(left)}, unless a check fails.`
  return `${move} next, unless a check fails.`
}

function blueGreenSay(
  rollout: Rollout,
  analysisRows: readonly AnalysisRow[],
  now: number,
): string {
  const view = deriveBlueGreenOverview(rollout, analysisRows, now)
  if (view.stage === "aborted") {
    return "Blue-green. It was stopped, and everyone is on the version from before."
  }
  if (view.stage === "healthy") {
    return isFinished(rollout)
      ? "Blue-green. Everyone is on the live version, and nothing is staged."
      : `Blue-green. Nothing is staged${rollout.phase ? `, and it reports ${rollout.phase.toLowerCase()}` : ""}.`
  }
  if (view.stage === "draining") {
    const left = view.drainRemainingMs
    return `Blue-green. Everyone is on the new version${
      left
        ? `, and the old one stays warm for ${formatDurationMs(left)}.`
        : ". The old one is being scaled down."
    }`
  }
  const staged = "Blue-green. The new version runs beside the live one, and nobody sees it yet."
  if (rollout.paused) return `${staged} It is held.`
  if (view.analysisGate.state === "failed") return `${staged} Its checks failed.`
  if (view.autoPromoteRemainingMs) {
    return `${staged} It goes live in ${formatDurationMs(view.autoPromoteRemainingMs)}.`
  }
  return `${staged} It waits to go live.`
}
