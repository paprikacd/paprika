"use client"

import Link from "next/link"

import { Facts } from "@/components/line/section"
import { StatusPill } from "@/components/ui/status-chip"
import {
  DataState,
  RolloutOutcome,
  type ListRolloutHistoryResponse,
  type RolloutHistoryEntry,
} from "@/gen/paprika/v1/api_pb"
import { numbersAreReal } from "@/lib/data-state"

import { StaleBadge } from "./rollout-chrome"
import {
  formatDurationMs,
  rolloutOutcomeLabel,
  rolloutOutcomeTone,
  type SurfaceGate,
} from "./rollout-model"
import { strategyWord } from "./rollout-story"
import { RowHead } from "./rollouts-table"
import { StepCount } from "./step-band"

/**
 * Rollouts that finished in the recent window. The caller mounts this only once
 * the `ROLLOUT_HISTORY` data class says the feed exists, so what is left is a
 * live feed's own states: a reason in place of numbers, or real numbers with
 * their age.
 */
export function RolloutHistoryBoard({
  gate,
  response,
  isPending,
  now,
}: {
  gate: SurfaceGate
  response: ListRolloutHistoryResponse | undefined
  isPending: boolean
  now: number
}) {
  const entries = response?.entries ?? []

  if (gate.disposition === "unavailable") {
    return (
      <Note>
        {gate.reason || "Rollout history is set up but can't be read right now."}
      </Note>
    )
  }
  if (isPending) return <Note>Reading what finished…</Note>

  return (
    <>
      {gate.disposition === "stale" ? (
        <p className="pt-3">
          <StaleBadge gate={gate} now={now} />
        </p>
      ) : null}
      {entries.length === 0 ? (
        <Note>No rollouts completed in this window.</Note>
      ) : (
        <HistoryTable entries={entries} now={now} />
      )}
      <WindowInNumbers response={response} />
    </>
  )
}

function Note({ children }: { children: string }) {
  return <p className="py-4 text-label text-(--text-secondary)">{children}</p>
}

function HistoryTable({
  entries,
  now,
}: {
  entries: readonly RolloutHistoryEntry[]
  now: number
}) {
  return (
    <table className="w-full table-fixed border-collapse text-label text-(--text-secondary)">
      <caption className="sr-only">
        Rollouts that finished in the last 7 days, newest first.
      </caption>
      <thead>
        <tr className="border-b border-rule-strong">
          <RowHead>Release</RowHead>
          <RowHead className="hidden w-[11%] md:table-cell">Stage</RowHead>
          <RowHead className="hidden w-[9%] lg:table-cell">Kind</RowHead>
          <RowHead className="hidden w-[15%] md:table-cell">Steps</RowHead>
          <RowHead className="w-[34%] md:w-[15%]">Outcome</RowHead>
          <RowHead className="hidden w-[9%] lg:table-cell">Commit</RowHead>
          <RowHead className="hidden w-[8%] pr-6 text-right md:table-cell">Took</RowHead>
          <RowHead className="w-[24%] pr-0 text-right md:w-[11%]">Finished</RowHead>
        </tr>
      </thead>
      <tbody>
        {entries.map((entry, index) => (
          <HistoryRow
            key={`${entry.identity?.namespace}/${entry.identity?.name}/${index}`}
            entry={entry}
            now={now}
          />
        ))}
      </tbody>
    </table>
  )
}

const WENT_BACK: ReadonlySet<RolloutOutcome> = new Set([
  RolloutOutcome.ABORTED,
  RolloutOutcome.FAILED,
  RolloutOutcome.ROLLED_BACK,
])

function HistoryRow({ entry, now }: { entry: RolloutHistoryEntry; now: number }) {
  const finishedMs = Number(entry.finishedAtUnixMs)
  const iso = finishedMs ? new Date(finishedMs).toISOString() : ""
  const age = now && finishedMs ? formatDurationMs(now - finishedMs) : ""
  const application = entry.application
  const commit = entry.commit?.shortRevision || entry.revision.slice(0, 7)
  const wentBack = WENT_BACK.has(entry.outcome)
  return (
    <tr className="h-11 border-b border-rule last:border-b-0 hover:bg-inset">
      <th scope="row" className="py-1.5 pr-4 text-left font-normal">
        <span className="flex min-w-0 flex-wrap items-baseline gap-x-3">
          {application?.name ? (
            <Link
              href={`/dashboard/application/?namespace=${encodeURIComponent(application.namespace)}&name=${encodeURIComponent(application.name)}`}
              title={application.name}
              className="min-w-0 truncate font-cond text-[20px] leading-6 font-semibold text-foreground"
            >
              {application.name}
            </Link>
          ) : (
            <span className="sr-only">Not reported</span>
          )}
          {entry.release?.name ? (
            <span className="min-w-0 truncate text-note text-muted-foreground">
              {entry.release.name}
            </span>
          ) : null}
        </span>
      </th>
      <td className="hidden truncate py-1.5 pr-4 md:table-cell">
        {entry.stage || <span className="sr-only">Not reported</span>}
      </td>
      <td className="hidden py-1.5 pr-4 lg:table-cell">
        {strategyWord(entry.strategy) || <span className="sr-only">Not reported</span>}
      </td>
      <td className="hidden py-1.5 pr-4 md:table-cell">
        <StepCount
          completed={entry.stepsCompleted}
          total={entry.stepsTotal}
          stopped={wentBack}
        />
      </td>
      <td className="py-1.5 pr-3">
        <StatusPill
          tone={rolloutOutcomeTone(entry.outcome)}
          label={`${rolloutOutcomeLabel(entry.outcome)}${
            wentBack && entry.finalWeight > 0 ? ` at ${entry.finalWeight}%` : ""
          }`}
          title={wentBack ? entry.message || entry.reason || undefined : undefined}
          className="max-w-full whitespace-normal"
        />
      </td>
      <td
        className="hidden py-1.5 pr-4 font-mono text-note lg:table-cell"
        title={[entry.revision, entry.commit?.message].filter(Boolean).join(" ") || undefined}
      >
        {commit || <span className="sr-only">Not reported</span>}
      </td>
      <td className="hidden py-1.5 pr-6 text-right whitespace-nowrap tabular-nums md:table-cell">
        {formatDurationMs(entry.durationMs) || (
          <span className="sr-only">Not reported</span>
        )}
      </td>
      <td className="py-1.5 text-right whitespace-nowrap tabular-nums">
        {iso ? (
          <time dateTime={iso} title={new Date(iso).toLocaleString()}>
            {age ? `${age} ago` : iso.slice(0, 10)}
          </time>
        ) : (
          <span className="sr-only">Not reported</span>
        )}
      </td>
    </tr>
  )
}

function sentence(parts: readonly string[]): string {
  const text = parts.join(", ")
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}.`
}

/**
 * Totals over the kept records, which are not all there ever were. How many
 * records, since when, and how many are kept stand beside them, because
 * without those "median 8m" reads as a lifetime figure.
 */
function WindowInNumbers({
  response,
}: {
  response: ListRolloutHistoryResponse | undefined
}) {
  if (!response) return null
  const stats = response.stats
  // In every other state the server sends zeros in place of its counts.
  const real = stats && numbersAreReal(stats.state)
  const windowStart = Number(stats?.windowStartUnixMs ?? BigInt(0))
  const horizon = Number(response.retentionHorizonUnixMs)
  const basis = [
    stats && stats.state === DataState.OK && stats.sampleSize
      ? `Worked out over ${stats.sampleSize} kept records`
      : "",
    windowStart ? `since ${new Date(windowStart).toLocaleString()}` : "",
    horizon ? `nothing kept from before ${new Date(horizon).toLocaleDateString()}` : "",
    response.retentionLimit ? `the last ${response.retentionLimit} are kept` : "",
    response.nextCursor ? "there are more than this page shows" : "",
  ].filter(Boolean)

  return (
    <div className="pt-4 text-label">
      {real ? (
        <details>
          <summary className="w-fit cursor-pointer font-medium text-(--text-link) focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring pointer-coarse:min-h-11">
            These records in numbers
          </summary>
          <Facts
            className="max-w-md py-3"
            items={[
              { label: "Completed", value: stats.total.toString() },
              { label: "Succeeded", value: stats.succeeded.toString() },
              { label: "Failed", value: stats.failed.toString() },
              { label: "Aborted", value: stats.aborted.toString() },
              { label: "Rolled back", value: stats.rolledBack.toString() },
              {
                label: "Half took under",
                value: formatDurationMs(stats.medianDurationMs) || "Not reported",
              },
              {
                label: "9 of 10 took under",
                value: formatDurationMs(stats.p90DurationMs) || "Not reported",
              },
            ]}
          />
        </details>
      ) : null}
      {basis.length > 0 ? (
        <p className="pt-1.5 text-note text-muted-foreground">{sentence(basis)}</p>
      ) : null}
    </div>
  )
}
