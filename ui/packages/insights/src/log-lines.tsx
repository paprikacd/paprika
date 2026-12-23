import { useId, useMemo } from "react"
import { GammaButton } from "./gamma/button"
import type { LogEntry, LogLevel } from "./log-explorer"
import { Mark, type MarkKind } from "./page/controls"
import "./lazy-style-boundary.css?log-explorer-view"
import styles from "./log-explorer-view.module.css"

export const LEVEL_WORD: Record<LogLevel, string> = { error: "Error", warn: "Warning", info: "Info", debug: "Debug" }
const LEVEL_MARK: Record<LogLevel, MarkKind> = { error: "critical", warn: "warning", info: "none", debug: "none" }
const AROUND = 4

/** The lines as a plain list. One opens where it stands, with its fields and what can be done with it. */
export function LogLines({
  lines,
  all,
  openId,
  aroundId,
  recordedIds,
  clock,
  onToggle,
  onAround,
  onRecord,
}: {
  lines: readonly LogEntry[]
  /** Every line on hand, whatever its level, for what came around one. */
  all: readonly LogEntry[]
  openId: string | null
  aroundId: string | null
  recordedIds: ReadonlySet<string>
  clock: (timestampMs: number) => string
  onToggle: (entry: LogEntry) => void
  onAround: (entry: LogEntry) => void
  onRecord: (entry: LogEntry) => void
}) {
  return (
    <ol className={styles.lines} role="list" aria-label="Log lines">
      {lines.map((entry) => {
        const open = entry.id === openId
        return (
          <li key={entry.id} data-open={open || undefined}>
            <button type="button" className={styles.lineRow} data-level={entry.level} aria-expanded={open} onClick={() => onToggle(entry)}>
              <time dateTime={entry.timestamp}>{clock(entry.timestampMs)}</time>
              <Mark kind={LEVEL_MARK[entry.level]}>{LEVEL_WORD[entry.level]}</Mark>
              <span className={styles.service}>{entry.service}</span>
              <span className={styles.message}>{entry.message}</span>
              <span className={styles.tail}>{entry.durationMs !== undefined ? `${entry.durationMs} ms` : entry.region}</span>
            </button>
            {open ? (
              <OpenLine
                entry={entry}
                all={all}
                around={entry.id === aroundId}
                recorded={recordedIds.has(entry.id)}
                clock={clock}
                onAround={onAround}
                onRecord={onRecord}
              />
            ) : null}
          </li>
        )
      })}
    </ol>
  )
}

function OpenLine({
  entry,
  all,
  around,
  recorded,
  clock,
  onAround,
  onRecord,
}: {
  entry: LogEntry
  all: readonly LogEntry[]
  around: boolean
  recorded: boolean
  clock: (timestampMs: number) => string
  onAround: (entry: LogEntry) => void
  onRecord: (entry: LogEntry) => void
}) {
  const aroundId = useId()
  const neighbours = useMemo(() => {
    if (!around) return []
    const at = all.findIndex((candidate) => candidate.id === entry.id)
    // The list runs newest first; what happened reads oldest first.
    return at < 0 ? [] : all.slice(Math.max(0, at - AROUND), at + AROUND + 1).reverse()
  }, [all, around, entry.id])
  const fields: [string, string][] = [
    ["Time", entry.timestamp],
    ["Region", entry.region],
    ...(entry.traceId ? [["Trace", entry.traceId] as [string, string]] : []),
    ...(entry.spanId ? [["Span", entry.spanId] as [string, string]] : []),
    ...(entry.statusCode ? [["Status", String(entry.statusCode)] as [string, string]] : []),
    ...Object.entries(entry.attributes).map(([key, value]): [string, string] => [key, String(value)]),
  ]
  return (
    <div className={styles.opened}>
      <dl className={styles.fields}>
        {fields
          .filter(([, value]) => value)
          .map(([label, value]) => (
            <div key={label}>
              <dt>{label}</dt>
              <dd>{value}</dd>
            </div>
          ))}
      </dl>
      <div className={styles.lineActs}>
        <GammaButton size="sm" aria-expanded={around} aria-controls={around ? aroundId : undefined} onClick={() => onAround(entry)}>
          {around ? "Hide what came around it" : "Show what came around it"}
        </GammaButton>
        <GammaButton size="sm" disabled={recorded} onClick={() => onRecord(entry)}>
          {recorded ? "Marked on charts" : "Mark it on charts"}
        </GammaButton>
      </div>
      {around ? (
        <ol id={aroundId} role="list" className={styles.around} aria-label="Lines around this one">
          {neighbours.map((line) => (
            <li key={line.id} aria-current={line.id === entry.id || undefined}>
              <time dateTime={line.timestamp}>{clock(line.timestampMs)}</time>
              <span>{line.service}</span>
              <span>{line.message}</span>
            </li>
          ))}
        </ol>
      ) : null}
    </div>
  )
}
