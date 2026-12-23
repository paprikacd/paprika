"use client"

import Link from "next/link"

import { StatusPill } from "@/components/ui/status-chip"
import {
  RolloutOutcome,
  type ListRolloutHistoryResponse,
  type Rollout,
  type RolloutHistoryEntry,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

import { BoardEmpty, BoardFootnote } from "./overview-board"
import { UnavailableNote } from "./data-notice"
import { formatAge, formatDuration, numbersAreReal, plural } from "./data-state"
import { rolloutHref } from "./overview-links"

/**
 * `ListRollouts` is unpaginated, so the column caps what it draws and links to
 * the rollouts page for the rest. A control plane mid-fleet-wide promotion must
 * not be able to put a thousand rows on the overview.
 */
export const MAX_IN_FLIGHT_ROWS = 6

/** A rollout is in flight while the controller is still acting on it. */
export function isInFlight(rollout: Rollout): boolean {
  return rollout.phase === "Progressing" || rollout.phase === "Paused"
}

function outcomeTone(outcome: RolloutOutcome): StatusTone {
  switch (outcome) {
    case RolloutOutcome.SUCCEEDED:
      return "healthy"
    case RolloutOutcome.ABORTED:
    case RolloutOutcome.FAILED:
      return "failed"
    case RolloutOutcome.ROLLED_BACK:
      return "degraded"
    case RolloutOutcome.SUPERSEDED:
      return "unknown"
    default:
      return "unknown"
  }
}

function outcomeLabel(outcome: RolloutOutcome): string {
  switch (outcome) {
    case RolloutOutcome.SUCCEEDED:
      return "Finished"
    case RolloutOutcome.ABORTED:
      return "Stopped"
    case RolloutOutcome.FAILED:
      return "Failed"
    case RolloutOutcome.ROLLED_BACK:
      return "Rolled back"
    case RolloutOutcome.SUPERSEDED:
      return "Superseded"
    default:
      return "Outcome not reported"
  }
}

/**
 * The canary as a band: each step is a column and its red foot is the share of
 * traffic it gives the new version. What has not happened yet is pale.
 */
function CanaryBand({ rollout, className }: { rollout: Rollout; className?: string }) {
  const shares = rollout.canarySteps.map(
    (_step, index, steps) =>
      // A step that only waits keeps the share the step before it set.
      steps.slice(0, index + 1).findLast((step) => step.setWeight > 0)?.setWeight ?? 0
  )
  return (
    <span
      aria-hidden="true"
      data-slot="canary-band"
      className={cn("flex gap-px overflow-hidden", className)}
    >
      {shares.map((share, index) => {
        const ahead = index > rollout.currentStep
        const stopped = rollout.abort && index === rollout.currentStep
        return (
          <span
            key={index}
            className={cn("relative flex-1", ahead ? "bg-ahead-band" : "bg-line")}
          >
            <span
              style={{ height: `${Math.min(100, share)}%` }}
              className={cn(
                "absolute inset-x-0 bottom-0",
                stopped ? "bg-status-failed-text" : ahead ? "bg-live-band" : "bg-live"
              )}
            />
          </span>
        )
      })}
    </span>
  )
}

/**
 * What the controller is doing right now.
 *
 * Every figure is read straight off the `Rollout`: the band is its canary
 * steps, the place in it is `currentStep`, the share is `currentWeight`. An
 * analysis verdict would need a `ListAnalysisRuns` call per row, so the
 * controller's own message is shown instead.
 */
export function InFlightRollouts({ rollouts }: { rollouts: readonly Rollout[] }) {
  if (rollouts.length === 0) {
    return <BoardEmpty>Nothing is moving.</BoardEmpty>
  }

  const shown = rollouts.slice(0, MAX_IN_FLIGHT_ROWS)

  return (
    <>
      <ul className="list-none">
        {shown.map((rollout, index) => (
          <InFlightRow
            key={`${rollout.namespace}/${rollout.name}`}
            rollout={rollout}
            tall={index === 0}
          />
        ))}
      </ul>
      {rollouts.length > shown.length ? (
        <BoardFootnote>
          {shown.length} of {rollouts.length} moving.{" "}
          <Link href="/dashboard/rollouts/">Open all rollouts</Link>
        </BoardFootnote>
      ) : null}
    </>
  )
}

function InFlightRow({ rollout, tall }: { rollout: Rollout; tall: boolean }) {
  const total = rollout.canarySteps.length
  // `currentWeight`, `replicas` and `canaryReadyReplicas` are bare proto3
  // int32s: an unset field and a real zero decode identically. A rollout with
  // no canary steps has no canary, so those numbers say nothing about it.
  const hasCanary = total > 0
  const detail =
    rollout.message ||
    (hasCanary
      ? `${rollout.canaryReadyReplicas} of ${rollout.replicas} canary ${plural(rollout.replicas, "pod")} ready`
      : "")
  const step = hasCanary
    ? `step ${Math.min(rollout.currentStep + 1, total)} of ${total}`
    : "no canary steps"
  const paused = rollout.paused || rollout.phase === "Paused"

  return (
    <li className="border-b border-rule py-2.5 last:border-b-0">
      <span className="flex items-baseline gap-2.5">
        <Link
          href={rolloutHref(rollout.namespace, rollout.name)}
          title={`${rollout.namespace}/${rollout.name}`}
          className="min-w-0 truncate font-cond text-count leading-6 font-semibold text-foreground"
        >
          {rollout.name}
        </Link>
        <span className="mr-auto flex-none text-note text-muted-foreground">
          {step}
          {paused ? ", paused" : ""}
        </span>
        {hasCanary ? (
          <span className="flex-none font-cond text-count leading-6 font-semibold text-live-text tabular-nums">
            {rollout.currentWeight}%<span className="sr-only"> of traffic</span>
          </span>
        ) : null}
      </span>
      {hasCanary ? (
        <CanaryBand rollout={rollout} className={cn("mt-2", tall ? "h-[58px]" : "h-6")} />
      ) : null}
      <span
        title={detail || undefined}
        className="mt-1 block truncate text-note text-muted-foreground"
      >
        {[rollout.namespace, rollout.strategyType, detail].filter(Boolean).join(", ")}
      </span>
    </li>
  )
}

/**
 * Completed rollouts from the history recorder.
 *
 * The tab only exists when `DATA_CLASS_ROLLOUT_HISTORY` says a recorder does.
 * The sentence above the table carries its own `DataState` because an
 * aggregate can be missing while the individual records are fine.
 */
export function RecentRollouts({
  history,
  now,
}: {
  history: ListRolloutHistoryResponse
  now: number
}) {
  if (history.entries.length === 0) {
    return <BoardEmpty>No rollout finished this week.</BoardEmpty>
  }

  return (
    <>
      <RecentStats history={history} />
      <table className="w-full table-fixed border-collapse text-left">
        <caption className="sr-only">Rollouts that finished lately</caption>
        <thead>
          <tr className="border-b border-rule text-note text-muted-foreground">
            <th scope="col" className="h-8 font-medium">
              Rollout
            </th>
            <th scope="col" className="w-16 text-right font-medium">
              Took
            </th>
            <th scope="col" className="w-16 text-right font-medium">
              Ago
            </th>
          </tr>
        </thead>
        <tbody>
          {history.entries.map((entry) => (
            <RecentRow key={entryKey(entry)} entry={entry} now={now} />
          ))}
        </tbody>
      </table>
    </>
  )
}

function entryKey(entry: RolloutHistoryEntry): string {
  const identity = entry.identity
  return identity
    ? `${identity.namespace}/${identity.name}`
    : `${entry.application?.name ?? ""}/${entry.startedAtUnixMs}`
}

function RecentRow({
  entry,
  now,
}: {
  entry: RolloutHistoryEntry
  now: number
}) {
  const application = entry.application
  const name = application?.name ?? entry.rollout?.name ?? "name not reported"
  const steps =
    entry.stepsTotal > 0
      ? `${entry.stepsCompleted} of ${entry.stepsTotal} ${plural(entry.stepsTotal, "step")}`
      : ""
  const why = entry.message || entry.reason
  const rest = [entry.release?.name, entry.strategy, steps, why]
    .filter(Boolean)
    .join(", ")

  return (
    <tr className="border-b border-rule align-top last:border-b-0">
      <th scope="row" className="py-2 pr-2 font-normal">
        <span className="flex min-w-0 items-baseline gap-2">
          {application ? (
            <Link
              href={rolloutHref(application.namespace, name)}
              className="truncate font-medium text-foreground"
            >
              {name}
            </Link>
          ) : (
            <span className="truncate font-medium">{name}</span>
          )}
          <StatusPill
            tone={outcomeTone(entry.outcome)}
            label={outcomeLabel(entry.outcome)}
            className="flex-none"
          />
        </span>
        {rest ? (
          <span title={rest} className="block truncate text-note text-muted-foreground">
            {rest}
          </span>
        ) : null}
      </th>
      <td className="py-2 text-right text-note tabular-nums">
        {formatDuration(entry.durationMs)}
      </td>
      <td className="py-2 text-right text-note text-muted-foreground tabular-nums">
        {formatAge(entry.finishedAtUnixMs, now)}
      </td>
    </tr>
  )
}

function RecentStats({ history }: { history: ListRolloutHistoryResponse }) {
  const stats = history.stats
  if (!stats) return null
  if (!numbersAreReal(stats.state)) {
    return (
      <UnavailableNote
        className="py-1.5"
        reason="This server has no totals for them."
      />
    )
  }

  const others = [
    [stats.aborted, "stopped"],
    [stats.failed, "failed"],
    [stats.rolledBack, "rolled back"],
  ] as const
  const said = others
    .filter(([count]) => count > BigInt(0))
    .map(([count, word]) => `${count.toLocaleString()} ${word}`)

  return (
    <p className="flex items-baseline gap-2.5 pt-1.5 pb-1">
      <span className="font-cond text-figure leading-[42px] font-semibold tabular-nums">
        {stats.succeeded.toLocaleString()}
      </span>
      <span className="text-note text-(--text-secondary)">
        of {stats.total.toLocaleString()} finished
        {said.length > 0 ? `, ${said.join(", ")}` : ""}.
        {stats.sampleSize > BigInt(0)
          ? ` Half took under ${formatDuration(stats.medianDurationMs)}, over ${stats.sampleSize.toLocaleString()} measured.`
          : ""}
      </span>
    </p>
  )
}
