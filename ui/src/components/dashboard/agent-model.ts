import type { StationState } from "@/components/line/station"
import type { MarkTone } from "@/components/ui/status-chip"
import type {
  AgentBudgetAccountingProto,
  AgentTaskSummary,
  AgentToolCallRecordProto,
} from "@/gen/paprika/workflows/v1/workflows_pb"

import { plainWords } from "./page-bits"

interface Words {
  mark: MarkTone
  station: StationState
  label: string
  /** How a sentence counts it: "one is working". */
  said: string
}

const TASK_WORDS: Record<string, Words> = {
  running: { mark: "live", station: "live", label: "Working", said: "working" },
  completed: { mark: "healthy", station: "done", label: "Done", said: "done" },
  inconclusive: { mark: "degraded", station: "warn", label: "Can't tell", said: "unable to tell" },
  budget_exhausted: { mark: "degraded", station: "fail", label: "At its limit", said: "at its limit" },
  cancelled: { mark: "unknown", station: "open", label: "Stopped", said: "stopped" },
  failed: { mark: "failed", station: "fail", label: "Failed", said: "failed" },
}

export function taskWords(status: string): Words {
  return (
    TASK_WORDS[status] ?? {
      mark: "unknown",
      station: "open",
      label: plainWords(status || "not known"),
      said: plainWords(status || "not known").toLowerCase(),
    }
  )
}

const SOURCE_WORDS: Record<string, { mark: MarkTone; label: string }> = {
  ok: { mark: "healthy", label: "Fine" },
  stale: { mark: "degraded", label: "Too old" },
  partial: { mark: "degraded", label: "Only part of it" },
  unavailable: { mark: "failed", label: "Not there" },
  failed: { mark: "failed", label: "Failed" },
}

export function sourceWords(state: string) {
  return SOURCE_WORDS[state] ?? { mark: "unknown" as const, label: plainWords(state || "not known") }
}

const IDEA_WORDS: Record<string, { mark: MarkTone; label: string }> = {
  supported: { mark: "healthy", label: "Holds" },
  refuted: { mark: "failed", label: "Ruled out" },
  inconclusive: { mark: "degraded", label: "Can't tell" },
}

export function ideaWords(status: string) {
  return IDEA_WORDS[status] ?? { mark: "unknown" as const, label: plainWords(status || "open") }
}

const CALL_WORDS: Record<string, { mark: MarkTone; label: string }> = {
  ok: { mark: "healthy", label: "Answered" },
  succeeded: { mark: "healthy", label: "Answered" },
  completed: { mark: "healthy", label: "Answered" },
  failed: { mark: "failed", label: "Failed" },
  blocked_policy: { mark: "failed", label: "Not on its list" },
  blocked_scope: { mark: "failed", label: "Out of its reach" },
  blocked_budget: { mark: "degraded", label: "Over its limit" },
  blocked_auth: { mark: "failed", label: "Not allowed" },
}

export function callWords(status: string) {
  return CALL_WORDS[status] ?? { mark: "unknown" as const, label: plainWords(status || "not known") }
}

const SMALL = ["none", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"]
const inWords = (count: number) => SMALL[count] ?? String(count)

/** "3 tasks. One is at its limit, one is working, one is done." */
export function agentsSentence(tasks: readonly AgentTaskSummary[]): string {
  const order = ["budget_exhausted", "failed", "inconclusive", "running", "completed", "cancelled"]
  const counts = new Map<string, number>()
  for (const task of tasks) counts.set(task.status, (counts.get(task.status) ?? 0) + 1)
  const parts = [...counts]
    .sort(([a], [b]) => (order.indexOf(a) + 1 || 99) - (order.indexOf(b) + 1 || 99))
    .map(([status, count]) => `${inWords(count)} ${count === 1 ? "is" : "are"} ${taskWords(status).said}`)
    .join(", ")
  return `${tasks.length} ${tasks.length === 1 ? "task" : "tasks"}. ${parts.charAt(0).toUpperCase()}${parts.slice(1)}.`
}

/** How much of a limit is used, from 0 to 1. Nothing is known without a limit. */
export function shareUsed(spent: number, total: number): number {
  return total > 0 ? Math.min(1, Math.max(0, spent / total)) : 0
}

export interface PlacedCall {
  call: AgentToolCallRecordProto
  /** Where it falls along the whole task, from 0 to 1. */
  at: number
}

/**
 * Calls carry the round they were made in and no finer time, so the calls of a
 * round are spread evenly over it.
 */
export function placeCalls(
  calls: readonly AgentToolCallRecordProto[],
  accounting: AgentBudgetAccountingProto | undefined,
): PlacedCall[] {
  const rounds = Math.max(
    accounting?.totalIterations ?? 0,
    ...calls.map((call) => call.iteration),
    1,
  )
  const byRound = new Map<number, AgentToolCallRecordProto[]>()
  for (const call of calls) {
    const round = Math.max(1, call.iteration)
    byRound.set(round, [...(byRound.get(round) ?? []), call])
  }
  return [...byRound].flatMap(([round, inRound]) =>
    inRound.map((call, index) => ({
      call,
      at: (round - 1 + (index + 1) / (inRound.length + 1)) / rounds,
    })),
  )
}

/** How far along the task is: the round it is in, and never before its last call. */
export function reachedAt(
  accounting: AgentBudgetAccountingProto | undefined,
  placed: readonly PlacedCall[],
): number {
  const spent = accounting
    ? accounting.totalIterations > 0
      ? shareUsed(accounting.spentIterations, accounting.totalIterations)
      : shareUsed(accounting.spentToolQueries, accounting.totalToolQueries)
    : 0
  return Math.max(spent, ...placed.map((item) => item.at))
}

/** The labels that fit without running into each other, refusals first. */
export function callsToName(placed: readonly PlacedCall[], gap = 0.2, most = 4): PlacedCall[] {
  const refused = (item: PlacedCall) => callWords(item.call.status).mark !== "healthy"
  const kept: PlacedCall[] = []
  for (const item of [...placed].sort((a, b) => Number(refused(b)) - Number(refused(a)))) {
    if (kept.length >= most) break
    if (kept.every((other) => Math.abs(other.at - item.at) >= gap)) kept.push(item)
  }
  return kept.sort((a, b) => a.at - b.at)
}
