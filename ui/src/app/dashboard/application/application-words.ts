import {
  LifecyclePhase,
  LifecyclePhaseState,
  type Application,
  type LifecyclePhaseStatus,
  type Ownership,
  type Release,
} from "@/gen/paprika/v1/api_pb"
import { counted } from "@/components/dashboard/application-parts"
import type { FleetApplicationSummary } from "@/lib/fleet-client"
import { STATUS_TONES, type StatusTone } from "@/lib/status-tone"

export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return ""
  const totalSeconds = Math.round(ms / 1000)
  if (totalSeconds < 60) return `${totalSeconds}s`
  const minutes = Math.floor(totalSeconds / 60)
  const seconds = totalSeconds % 60
  if (minutes < 60) return `${minutes}m ${String(seconds).padStart(2, "0")}s`
  const hours = Math.floor(minutes / 60)
  return `${hours}h ${String(minutes % 60).padStart(2, "0")}m`
}

/** Empty when the time was not reported: Go's zero time arrives as a negative number. */
export function formatAge(unixMs: number, now = Date.now()): string {
  if (!Number.isFinite(unixMs) || unixMs <= 0) return ""
  const delta = Math.max(0, now - unixMs)
  if (delta < 60_000) return "just now"
  const minutes = Math.floor(delta / 60_000)
  if (minutes < 60) return `${minutes}m ago`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours}h ago`
  return `${Math.floor(hours / 24)}d ago`
}

/** The application's own strings, as tones. */
export function phaseTone(phase: string | undefined): StatusTone {
  switch ((phase ?? "").trim().toLowerCase()) {
    case "healthy":
    case "succeeded":
    case "synced":
    case "ready":
    case "complete":
    case "approved":
      return "healthy"
    case "progressing":
    case "running":
    case "syncing":
    case "promoting":
    case "canarying":
    case "verifying":
      return "progressing"
    case "degraded":
    case "suspended":
    case "rolledback":
      return "degraded"
    case "failed":
    case "error":
    case "rejected":
      return "failed"
    case "missing":
      return "missing"
    case "pending":
    case "awaitingapproval":
      return "pending"
    default:
      return "unknown"
  }
}

export const LIFECYCLE_LABELS: Record<number, string> = {
  [LifecyclePhase.SOURCE]: "Source",
  [LifecyclePhase.BUILD]: "Build",
  [LifecyclePhase.TEST]: "Test",
  [LifecyclePhase.RENDER]: "Render",
  [LifecyclePhase.DEPLOY]: "Deploy",
  [LifecyclePhase.VERIFY]: "Verify",
}

export function lifecycleStateLabel(state: LifecyclePhaseState): string {
  switch (state) {
    case LifecyclePhaseState.NOT_APPLICABLE:
      return "Not needed"
    case LifecyclePhaseState.PENDING:
      return "Still to come"
    case LifecyclePhaseState.RUNNING:
      return "Running"
    case LifecyclePhaseState.BLOCKED:
      return "Blocked"
    case LifecyclePhaseState.SUCCEEDED:
      return "Done"
    case LifecyclePhaseState.FAILED:
      return "Failed"
    default:
      return "Nothing reported"
  }
}

const MOVING: Record<number, string> = {
  [LifecyclePhase.SOURCE]: "reading its source",
  [LifecyclePhase.BUILD]: "building",
  [LifecyclePhase.TEST]: "testing",
  [LifecyclePhase.RENDER]: "rendering",
  [LifecyclePhase.DEPLOY]: "deploying",
  [LifecyclePhase.VERIFY]: "checking the release",
}

/** How the application stands with Git, from the fleet index when it has it. */
export function syncState(application: Application, observation?: FleetApplicationSummary): {
  tone: StatusTone
  /** How many objects differ, or undefined when nobody knows. */
  differing: number | undefined
} {
  if (observation?.sync === "unknown" || observation?.sync === "unspecified") {
    return { tone: "unknown", differing: undefined }
  }
  const clean = observation
    ? observation.sync === "synced"
    : application.outOfSync === 0 && application.synced
  if (clean) return { tone: "healthy", differing: 0 }
  return { tone: "degraded", differing: observation?.driftCount ?? application.outOfSync }
}

/** How the application stands, in one or two plain sentences. */
export function applicationSay({
  application,
  observation,
  health,
  phases = [],
  ownership,
}: {
  application: Application
  observation?: FleetApplicationSummary
  health: StatusTone
  phases?: readonly LifecyclePhaseStatus[]
  ownership?: Ownership
}): string {
  const word = health === "unknown" ? "Its health is not reported" : STATUS_TONES[health].label
  const moving = phases.find((phase) => phase.state === LifecyclePhaseState.RUNNING)
  const stopped = phases.find(
    (phase) =>
      phase.state === LifecyclePhaseState.FAILED || phase.state === LifecyclePhaseState.BLOCKED,
  )
  const step = stopped
    ? `, ${health === "healthy" ? "but" : "and"} ${(LIFECYCLE_LABELS[stopped.phase] ?? "a step").toLowerCase()} ${
        stopped.state === LifecyclePhaseState.FAILED ? "failed" : "is blocked"
      }`
    : moving
      ? `, and ${MOVING[moving.phase] ?? "moving"} now`
      : ""

  const { differing } = syncState(application, observation)
  const git =
    differing === undefined
      ? "Nobody has reported how it compares with Git."
      : differing === 0
        ? health === "unknown" ? "It matches Git." : "Matches Git."
        : `${counted(differing, "object differs", "objects differ")} from Git.`

  const place = [
    ownership?.ownerLabel || ownership?.owner,
    ownership?.tier ? `tier ${ownership.tier}` : "",
    application.currentStage ? `on ${application.currentStage}` : "",
  ].filter(Boolean)
  // It starts a sentence: "On production", but "payments-core, on production".
  const where = place.length ? `${place.join(", ").replace(/^(tier|on) /, (m) => m[0].toUpperCase() + m.slice(1))}.` : ""

  return [`${word}${step}.`, git, where].filter(Boolean).join(" ")
}

/** What a release's phase says about it, for a list of what happened. */
export function releaseWords(release: Release): string {
  switch (release.phase.trim().toLowerCase()) {
    case "complete":
    case "succeeded":
      return "finished"
    case "failed":
      return "failed"
    case "rolledback":
      return release.rolledBackTo ? `went back to ${release.rolledBackTo}` : "went back"
    case "awaitingapproval":
      return "waits for approval"
    case "promoting":
    case "canarying":
    case "verifying":
    case "pending":
      return `is ${release.phase.toLowerCase()}`
    default:
      return release.phase ? `is ${release.phase}` : "was proposed"
  }
}
