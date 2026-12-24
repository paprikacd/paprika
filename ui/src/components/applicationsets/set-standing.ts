import type { ApplicationSet, RollingSyncProgress } from "@/gen/paprika/v1/api_pb"
import type { MarkTone } from "@/components/ui/status-chip"

export interface AppRef {
  namespace: string
  name: string
  display: string
}

export function isRollingSyncActive(progress?: RollingSyncProgress): boolean {
  if (!progress) return false
  return (
    progress.step > 0 ||
    progress.pending.length > 0 ||
    progress.waitingFor.trim() !== ""
  )
}

/** A name on its own belongs to the set's namespace. */
export function parseAppRef(raw: string, fallbackNamespace: string): AppRef {
  const trimmed = raw.trim()
  const slash = trimmed.indexOf("/")
  if (slash > 0 && slash < trimmed.length - 1) {
    return {
      namespace: trimmed.slice(0, slash),
      name: trimmed.slice(slash + 1),
      display: trimmed,
    }
  }
  return { namespace: fallbackNamespace, name: trimmed, display: trimmed }
}

export function appHref(ref: AppRef): string {
  return `/dashboard/application/?namespace=${encodeURIComponent(ref.namespace)}&name=${encodeURIComponent(ref.name)}`
}

export function setHref(set: { namespace: string; name: string }): string {
  return `/dashboard/applicationsets/detail/?namespace=${encodeURIComponent(set.namespace)}&name=${encodeURIComponent(set.name)}`
}

export type SetState = "moving" | "held" | "broken" | "empty" | "ready"

export interface SetStanding {
  state: SetState
  tone: MarkTone
  words: string
}

/**
 * One state for a set. The API says whether it is ready, which step of a
 * rolling sync it is at, what still waits for its update and what holds it;
 * how many steps there are it does not say.
 */
export function standingOf(set: ApplicationSet): SetStanding {
  const progress = set.rollingSync
  if (progress && isRollingSyncActive(progress)) {
    const step = progress.step > 0 ? ` step ${progress.step}` : ""
    return progress.waitingFor
      ? { state: "held", tone: "degraded", words: `Held${step ? ` at${step}` : ""}` }
      : { state: "moving", tone: "live", words: `Moving${step ? `,${step}` : ""}` }
  }
  if (set.phase === "NotReady") {
    return { state: "broken", tone: "degraded", words: "Not ready" }
  }
  if (set.applications === 0) {
    return { state: "empty", tone: "pending", words: "Nothing made yet" }
  }
  return set.phase === "Ready"
    ? { state: "ready", tone: "healthy", words: "Ready" }
    : { state: "ready", tone: "unknown", words: set.phase || "State not reported" }
}

export function appCount(count: number): string {
  return `${count.toLocaleString()} ${count === 1 ? "application" : "applications"}`
}

/** What the list is about, in one sentence counted from it. */
export function setsSentence(sets: readonly ApplicationSet[]): string {
  const made = sets.reduce((sum, set) => sum + set.applications, 0)
  const states = sets.map((set) => standingOf(set).state)
  const say = (state: SetState, one: string, many: string) => {
    const count = states.filter((entry) => entry === state).length
    return count === 0 ? [] : [`${count.toLocaleString()} ${count === 1 ? one : many}`]
  }
  const parts = [
    ...say("held", "is held", "are held"),
    ...say("broken", "is not ready", "are not ready"),
    ...say("moving", "is moving", "are moving"),
    ...say("empty", "has made nothing yet", "have made nothing yet"),
  ]
  const start = `${sets.length.toLocaleString()} ${sets.length === 1 ? "set makes" : "sets make"} ${appCount(made)}.`
  if (parts.length === 0) return `${start} None of them is moving.`
  const list =
    parts.length === 1 ? parts[0] : `${parts.slice(0, -1).join(", ")} and ${parts.at(-1)}`
  return `${start} ${list}.`
}

/** What one set is doing, in one sentence. */
export function setSentence(set: ApplicationSet): string {
  const start = `A set of ${appCount(set.applications)}.`
  const progress = set.rollingSync
  const waiting = progress?.pending.length ?? 0
  const step = progress && progress.step > 0 ? `Step ${progress.step}` : "The update"
  switch (standingOf(set).state) {
    case "held":
      return `${start} ${step} is held until ${progress?.waitingFor} is healthy.`
    case "moving":
      return waiting > 0
        ? `${start} ${step} is moving, and ${waiting.toLocaleString()} still ${waiting === 1 ? "waits" : "wait"} for the update.`
        : `${start} ${step} is moving, and every application has its update.`
    case "broken":
      return `${start} It is not ready.`
    case "empty":
      return "This set has not made any applications yet."
    default:
      return `${start} Nothing is moving.`
  }
}
