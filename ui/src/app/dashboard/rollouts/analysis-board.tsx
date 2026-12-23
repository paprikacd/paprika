"use client"

import { Section } from "@/components/line/section"
import { StatusPill } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

import { Absent } from "./rollout-chrome"
import {
  analysisColumns,
  failingRowCount,
  type AnalysisRow,
} from "./rollout-model"

/**
 * The checks the rollout declares, with what each last reported. The limit and
 * the result are typed fields. Baseline and canary are not: they are read out
 * of the text a check author wrote, so a column appears only when a row filled
 * it, and a cell stays blank when its row did not.
 */
export function AnalysisBoard({
  rows,
  paused,
}: {
  rows: readonly AnalysisRow[]
  paused: boolean
}) {
  const columns = analysisColumns(rows)
  const failing = failingRowCount(rows)
  const explained = rows.filter((row) => row.tone === "failed" && row.message)

  return (
    <Section
      title={paused && failing > 0 ? "Why it paused" : "Its own checks"}
      meta={
        <span className={failing > 0 ? "text-status-failed-text" : undefined}>
          {failing > 0
            ? `${failing} of ${rows.length} ${rows.length === 1 ? "fails" : "fail"}`
            : `${rows.length} ${rows.length === 1 ? "check" : "checks"}`}
        </span>
      }
    >
      {explained.length > 0 ? (
        <ul className="space-y-1 pt-1 pb-2 text-label text-status-failed-text">
          {explained.slice(0, 3).map((row) => (
            <li key={row.key}>
              <strong className="font-semibold">{row.name}</strong> {row.message}
            </li>
          ))}
        </ul>
      ) : null}
      <div className="relative overflow-x-auto">
        <table className="w-full border-collapse">
          <caption className="sr-only">
            Analysis checks for this rollout, with the limit each declares and
            the result it last reported.
          </caption>
          <thead>
            <tr className="border-b border-rule-strong">
              <Head className="text-left">Check</Head>
              {columns.baseline ? <Head>Baseline</Head> : null}
              {columns.canary ? <Head>Canary</Head> : null}
              {columns.threshold ? <Head>Limit</Head> : null}
              <Head>Result</Head>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr key={row.key} className="border-b border-rule last:border-b-0">
                <td className="w-full max-w-0 py-2 pr-3">
                  <span className="block truncate font-cond text-count leading-6 font-semibold">
                    {row.name}
                  </span>
                  {row.query && row.query !== row.name ? (
                    <span
                      title={row.query}
                      className="block truncate font-mono text-meta text-muted-foreground"
                    >
                      {row.query}
                    </span>
                  ) : null}
                </td>
                {columns.baseline ? <Value value={row.baseline} /> : null}
                {columns.canary ? (
                  <Value
                    value={row.canary}
                    className={cn(
                      "text-foreground",
                      row.tone === "failed" && "text-status-failed-text",
                    )}
                  />
                ) : null}
                {columns.threshold ? <Value value={row.threshold} /> : null}
                <td className="py-2 pl-3 text-right whitespace-nowrap">
                  <StatusPill tone={row.tone} label={row.result} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Section>
  )
}

function Head({
  children,
  className = "pl-3 text-right",
}: {
  children: React.ReactNode
  className?: string
}) {
  return (
    <th
      scope="col"
      className={cn(
        "h-9 text-note font-medium whitespace-nowrap text-muted-foreground",
        className,
      )}
    >
      {children}
    </th>
  )
}

function Value({ value, className }: { value?: string; className?: string }) {
  return (
    <td
      className={cn(
        "py-2 pl-3 text-right text-label whitespace-nowrap text-muted-foreground tabular-nums",
        className,
      )}
    >
      {value ?? <Absent />}
    </td>
  )
}
