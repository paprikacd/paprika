import type { StationState } from "@/components/line/station"
import type { MarkTone } from "@/components/ui/status-chip"
import type {
  EffectInvocationDetail,
  EffectInvocationSummary,
} from "@/gen/paprika/workflows/v1/workflows_pb"

import { plainWords } from "./page-bits"

/**
 * How the way back is drawn. `back`: an answer proves it. `lost`: no answer,
 * so both endings are open. `unproven`: the target is as wanted, and nothing
 * proves this run did it. `stopped`: it never left. `refused`: it came back
 * and nothing was changed. `going`: still on its way.
 */
export type WayBack = "back" | "lost" | "unproven" | "stopped" | "refused" | "going"

type Outcome = Pick<EffectInvocationSummary, "phase" | "attribution" | "actionCompletion">

export function wayBack(effect: Outcome): WayBack {
  if (effect.phase === "conflict_stale_target") return "stopped"
  if (effect.attribution === "attributed_to_this_invocation") return "back"
  if (effect.attribution === "confirmed_not_applied") return "refused"
  if (effect.attribution === "desired_state_unattributed") return "unproven"
  if (effect.phase === "outcome_unknown" || effect.phase === "reconciling") return "lost"
  if (effect.phase === "cancelled_effect_active") return "lost"
  if (effect.phase === "failed" || effect.actionCompletion === "failed") return "refused"
  if (effect.actionCompletion === "completed") return "back"
  return "going"
}

export const isUnsettled = (effect: Pick<Outcome, "phase">) =>
  effect.phase === "outcome_unknown" || effect.phase === "reconciling"

export const WAY_WORDS: Record<WayBack, { station: StationState; said: string; count: string }> = {
  back: { station: "done", said: "The receipt came back. This run did it.", count: "proved" },
  lost: { station: "warn", said: "", count: "never answered" },
  unproven: { station: "warn", said: "Nothing proves that this run did it", count: "unproved" },
  stopped: {
    station: "fail",
    said: "It never left. The target had changed since the plan was made.",
    count: "stopped before it left",
  },
  refused: { station: "fail", said: "It came back, and nothing was changed.", count: "not applied" },
  going: { station: "next", said: "No answer yet.", count: "on the way" },
}

export interface EffectLane {
  id: string
  title: string
  /** The action and where it was asked. */
  about: string
  way: WayBack
  cancelled: boolean
  target: string
  where: string
}

const actionName = (actionId: string) => plainWords(actionId.split(".").pop() ?? actionId)

/** The server writes "cluster/namespace Kind/name". Anything else is shown as it came. */
export function readTarget(summary: string): { target: string; where: string } {
  const [, place, kind, name] = /^(.*) ([^ /]+)\/([^ /]+)$/.exec(summary) ?? []
  if (!name) return { target: summary, where: "" }
  const cluster = place.slice(0, place.lastIndexOf("/"))
  return { target: name, where: cluster ? `${kind} on ${cluster}` : kind }
}

export function laneOf(effect: EffectInvocationSummary): EffectLane {
  return {
    id: effect.invocationId,
    title: actionName(effect.actionId),
    about: `${effect.actionId}@v${effect.actionVersion}`,
    way: wayBack(effect),
    cancelled: effect.phase === "cancelled_effect_active",
    ...readTarget(effect.targetSummary),
  }
}

export function laneOfDetail(effect: EffectInvocationDetail): EffectLane {
  const binding = effect.binding
  return {
    id: effect.invocationId,
    title: actionName(effect.actionRef?.actionId ?? effect.invocationId),
    about: `${effect.actionRef?.actionId ?? ""}@v${effect.actionRef?.version ?? ""}`,
    way: wayBack(effect),
    cancelled: effect.phase === "cancelled_effect_active",
    target: binding?.targetName ?? "",
    where: [binding?.targetKind, binding?.targetCluster ? `on ${binding.targetCluster}` : ""]
      .filter(Boolean)
      .join(" "),
  }
}

/** "3 effects left Paprika. 1 proved, 2 never answered." */
export function effectsSentence(effects: readonly EffectInvocationSummary[]): string {
  const counts = new Map<WayBack, number>()
  for (const effect of effects) {
    const way = wayBack(effect)
    counts.set(way, (counts.get(way) ?? 0) + 1)
  }
  const parts = (Object.keys(WAY_WORDS) as WayBack[])
    .filter((way) => counts.has(way))
    .map((way) => `${counts.get(way)} ${WAY_WORDS[way].count}`)
  return `${effects.length} ${effects.length === 1 ? "effect" : "effects"}: ${parts.join(", ")}.`
}

export interface Question {
  ask: string
  mark: MarkTone
  answer: string
}

/** Three separate questions. A yes to one is never a yes to the next. */
export function questionsOf(effect: EffectInvocationDetail): Question[] {
  return [
    happened(effect),
    {
      ask: "Does it check out?",
      ...verdict(effect.postChangeVerification, {
        passed: "Yes.",
        failed: "No.",
        inconclusive: "It can't be told.",
      }),
      ...(effect.verificationSummary ? { answer: effect.verificationSummary } : {}),
    },
    {
      ask: "Did it help?",
      ...verdict(effect.recoveryOutcome, {
        recovered: "Yes, what was wrong is over.",
        not_recovered: "No, what was wrong is still there.",
        inconclusive: "It can't be told.",
      }),
      ...(effect.recoverySummary ? { answer: effect.recoverySummary } : {}),
    },
  ]
}

function happened(effect: EffectInvocationDetail): Question {
  const ask = "Did it happen?"
  switch (wayBack(effect)) {
    case "back":
      return { ask, mark: "healthy", answer: "Yes, and this run did it." }
    case "unproven":
      return { ask, mark: "degraded", answer: "It is as wanted, but nothing proves that this run did it." }
    case "lost":
      return {
        ask,
        mark: "degraded",
        answer:
          effect.phase === "cancelled_effect_active"
            ? "It was cancelled when it was already on its way."
            : "Nobody knows. The answer got lost.",
      }
    case "stopped":
      return { ask, mark: "failed", answer: "No. It was stopped before it left." }
    case "refused":
      return { ask, mark: "failed", answer: "No. Nothing was changed." }
    default:
      return { ask, mark: "pending", answer: "Not known yet." }
  }
}

function verdict(state: string, words: Record<string, string>): { mark: MarkTone; answer: string } {
  const answer = words[state]
  if (!answer) return { mark: "pending", answer: "Not checked yet." }
  if (state === "passed" || state === "recovered") return { mark: "healthy", answer }
  return { mark: state === "inconclusive" ? "degraded" : "failed", answer }
}
