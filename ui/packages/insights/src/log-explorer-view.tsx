"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { ChevronDown, RefreshCw } from "lucide-react"
import type { InsightsClient } from "./client"
import { GammaActionMenu } from "./gamma/action-menu"
import { GammaButton } from "./gamma/button"
import { useWorkspaceOperations } from "./workspace-events-context"
import {
  buildLogHistogram,
  computeLogFacets,
  describeLogs,
  filterLogEntries,
  synthesizeLogStream,
  type LogEntry,
  type LogFacetCount,
  type LogLevel,
} from "./log-explorer"
import { LEVEL_WORD, LogLines } from "./log-lines"
import { LogVolume } from "./log-volume"
import { SearchField, Seg } from "./page/controls"
import { LineState, PageHead } from "./page/page"
import "./lazy-style-boundary.css?log-explorer-view"
import styles from "./log-explorer-view.module.css"

const QUICK_QUERIES = [
  { label: "All logs", query: "" },
  { label: "Errors only", query: '{level="error"}' },
  { label: "Payments pool", query: '{service="payments"} |= "pool"' },
  { label: "Checkout timeouts", query: '{service="checkout"} |= "deadline"' },
  { label: "GPU KV cache", query: '{service="vllm-inference"}' },
]
const RANGES = [
  { value: "15", label: "15 min" },
  { value: "60", label: "1 h" },
  { value: "360", label: "6 h" },
  { value: "1440", label: "24 h" },
] as const
const LEVELS: LogLevel[] = ["error", "warn", "info", "debug"]
/** The most lines one question asks for. */
const QUERY_LIMIT = 120
const LINES_SHOWN = 80
const FACETS_SHOWN = 6
const BUCKETS = 40

export interface LogExplorerViewProps {
  client: InsightsClient
  onClose?: () => void
}

export function LogExplorerView({ client, onClose }: LogExplorerViewProps) {
  const { saveEvent } = useWorkspaceOperations()
  const [queryText, setQueryText] = useState("")
  const [windowMinutes, setWindowMinutes] = useState(60)
  const [levelFilter, setLevelFilter] = useState<LogLevel | "all">("all")
  const [liveTail, setLiveTail] = useState(false)
  const [loading, setLoading] = useState(true)
  const [entries, setEntries] = useState<LogEntry[]>([])
  const [rangeBounds, setRangeBounds] = useState(() => {
    const end = Date.now()
    return { startMs: end - 60 * 60_000, endMs: end }
  })
  const [recordedNotice, setRecordedNotice] = useState("")
  const [recordedIds, setRecordedIds] = useState<ReadonlySet<string>>(new Set())
  const [openId, setOpenId] = useState<string | null>(null)
  const [aroundId, setAroundId] = useState<string | null>(null)
  /** Where the list starts, when that is not the newest line. */
  const [momentMs, setMomentMs] = useState<number | null>(null)
  const [queryError, setQueryError] = useState<string | null>(null)

  const runQuery = useCallback(
    async (nextQuery = queryText, minutes = windowMinutes) => {
      setLoading(true)
      setQueryError(null)
      setMomentMs(null)
      const endMs = Date.now()
      const startMs = endMs - minutes * 60_000
      setRangeBounds({ startMs, endMs })
      try {
        if (client.queryLogs) {
          const effectiveQuery = nextQuery.trim() || '{job=~".+"}'
          const fetched = await client.queryLogs({ query: effectiveQuery, startMs, endMs, limit: QUERY_LIMIT })
          setEntries(fetched)
        } else {
          setEntries(filterLogEntries(synthesizeLogStream(startMs, endMs, 110, 42), nextQuery))
        }
      } catch (err) {
        setEntries([])
        setQueryError(
          err instanceof Error && err.message
            ? err.message
            : "Log query failed or no authorized log provider is configured.",
        )
      } finally {
        setLoading(false)
      }
    },
    [client, queryText, windowMinutes],
  )

  useEffect(() => {
    let cancelled = false
    void Promise.resolve().then(() => {
      if (!cancelled) void runQuery(queryText, windowMinutes)
    })
    return () => {
      cancelled = true
    }
    // Run on initial mount and when time window changes
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [windowMinutes])

  useEffect(() => {
    if (!liveTail) return
    const timer = setInterval(() => {
      const now = Date.now()
      if (client.queryLogs) {
        const effectiveQuery = queryText.trim() || '{job=~".+"}'
        void client
          .queryLogs({ query: effectiveQuery, startMs: now - 30_000, endMs: now, limit: 40 })
          .then((fresh) => {
            if (fresh.length > 0) {
              setEntries((prev) => {
                const seen = new Set(prev.map((item) => item.id))
                const added = fresh.filter((item) => !seen.has(item.id))
                return [...added, ...prev].slice(0, 180)
              })
              setRangeBounds((prev) => ({ startMs: prev.startMs, endMs: now }))
            }
          })
          .catch(() => {
            // Keep existing entries while live tail retries on next tick.
          })
        return
      }
      const sample = synthesizeLogStream(now - 5_000, now, 2, Math.floor(now / 1000))
      const matched = filterLogEntries(sample, queryText)
      if (matched.length > 0) {
        setEntries((prev) => [...matched, ...prev].slice(0, 180))
        setRangeBounds((prev) => ({ startMs: prev.startMs, endMs: now }))
      }
    }, 3000)
    return () => clearInterval(timer)
  }, [client, liveTail, queryText])

  const visibleEntries = useMemo(
    () => (levelFilter === "all" ? entries : entries.filter((entry) => entry.level === levelFilter)),
    [entries, levelFilter],
  )
  const shown = useMemo(
    () => (momentMs === null ? visibleEntries : visibleEntries.filter((entry) => entry.timestampMs <= momentMs)).slice(0, LINES_SHOWN),
    [momentMs, visibleEntries],
  )
  const facets = useMemo(() => computeLogFacets(entries), [entries])
  const allBuckets = useMemo(() => buildLogHistogram(entries, rangeBounds.startMs, rangeBounds.endMs, BUCKETS), [entries, rangeBounds])
  const buckets = useMemo(
    () => (levelFilter === "all" ? allBuckets : buildLogHistogram(visibleEntries, rangeBounds.startMs, rangeBounds.endMs, BUCKETS)),
    [allBuckets, levelFilter, rangeBounds, visibleEntries],
  )
  const clock = useMemo(() => {
    const seconds = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false })
    const minutes = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", hour12: false })
    return {
      seconds: (ms: number) => seconds.format(new Date(ms)),
      minutes: (ms: number) => minutes.format(new Date(ms)),
    }
  }, [])
  const step = (rangeBounds.endMs - rangeBounds.startMs) / 8
  const opened = openId === null ? undefined : shown.find((entry) => entry.id === openId)
  const atMs = momentMs ?? rangeBounds.endMs
  const firstShown = shown.length && momentMs !== null ? visibleEntries.length - visibleEntries.filter((entry) => entry.timestampMs <= momentMs).length : 0

  function ask(next: string) {
    setQueryText(next)
    void runQuery(next, windowMinutes)
  }

  function goTo(ms: number | null) {
    setOpenId(null)
    setMomentMs(ms === null || ms >= rangeBounds.endMs ? null : Math.max(rangeBounds.startMs, ms))
  }

  async function recordLogAsEvent(entry: LogEntry) {
    await saveEvent({
      title: `${entry.service}: ${entry.message.slice(0, 62)}`,
      description: `Recorded from Logs (trace=${entry.traceId ?? "n/a"}, region=${entry.region}). ${entry.message}`,
      category: entry.level === "error" ? "incident" : entry.level === "warn" ? "alert" : "annotation",
      severity: entry.level === "error" ? "critical" : entry.level === "warn" ? "warning" : "info",
      timestamp: entry.timestamp,
      service: entry.service,
      tags: ["log-explorer", entry.level, entry.service],
      source: "manual",
    })
    setRecordedIds((previous) => new Set(previous).add(entry.id))
    setRecordedNotice(`Every chart now shows this ${entry.service} line at ${clock.seconds(entry.timestampMs)}.`)
  }

  const say = queryError
    ? "The question did not get an answer."
    : loading && !entries.length
      ? "Reading the logs…"
      : describeLogs(entries, allBuckets, { minutes: windowMinutes, limit: QUERY_LIMIT, clock: clock.minutes })

  return (
    <section className={styles.page} aria-label="Log explorer">
      <PageHead
        title="Logs"
        say={<span role="status">{say}</span>}
        line={false}
        actions={
          <>
            {onClose ? <GammaButton variant="quiet" onClick={onClose}>Dashboards</GammaButton> : null}
            <GammaButton variant="quiet" aria-label="Refresh logs" loading={loading} onClick={() => void runQuery(queryText, windowMinutes)}>
              {loading ? null : <RefreshCw size={15} aria-hidden="true" />} Refresh
            </GammaButton>
            <GammaButton aria-pressed={liveTail} onClick={() => setLiveTail((on) => !on)}>
              {liveTail ? "Live tail is on" : "Live tail"}
            </GammaButton>
            <Seg
              label="Log time range"
              value={String(windowMinutes)}
              options={RANGES}
              onChange={(value) => setWindowMinutes(Number(value))}
            />
          </>
        }
      />

      <form
        className={styles.question}
        onSubmit={(event) => {
          event.preventDefault()
          void runQuery(queryText, windowMinutes)
        }}
      >
        <SearchField
          label="LogQL query"
          className={styles.query}
          placeholder={'Plain words, or LogQL such as {service="payments"} |= "pool"'}
          value={queryText}
          onChange={(event) => setQueryText(event.target.value)}
        />
        <GammaButton variant="primary" type="submit" disabled={loading}>
          Run query
        </GammaButton>
        <GammaActionMenu
          label="Quick questions"
          iconOnly={false}
          className={styles.quick}
          trigger={<>Quick questions <ChevronDown size={15} aria-hidden="true" /></>}
          items={QUICK_QUERIES.map((preset) => ({
            id: preset.label,
            label: preset.label,
            description: preset.query || "Every line from every service",
            selected: queryText === preset.query,
            onSelect: () => ask(preset.query),
          }))}
        />
        <Seg
          label="Filter logs by severity"
          value={levelFilter}
          options={[
            { value: "all", label: "All", count: entries.length },
            ...LEVELS.map((level) => ({
              value: level,
              label: level === "error" ? "Errors" : level === "warn" ? "Warnings" : LEVEL_WORD[level],
              count: facets.levels[level],
            })),
          ]}
          onChange={setLevelFilter}
        />
      </form>

      {queryError ? (
        <LineState
          entry
          kind="failed"
          title="The logs could not be read"
          className={styles.state}
          actions={<GammaButton onClick={() => void runQuery(queryText, windowMinutes)}>Try again</GammaButton>}
        >
          {queryError}
        </LineState>
      ) : !entries.length ? (
        <LineState
          entry
          kind={loading ? "loading" : "empty"}
          title={loading ? "Reading the logs" : "No line matches"}
          className={styles.state}
          actions={!loading && queryText ? <GammaButton onClick={() => ask("")}>Show every line</GammaButton> : undefined}
        >
          {loading ? undefined : "Try other words, or a longer time."}
        </LineState>
      ) : (
        <>
          <LogVolume
            buckets={buckets}
            label={levelFilter === "all" ? "All lines" : levelFilter === "warn" ? "Warnings" : LEVEL_WORD[levelFilter]}
            onlyErrors={levelFilter === "error"}
            cursorMs={opened?.timestampMs ?? momentMs ?? undefined}
            live={liveTail}
            clock={clock.minutes}
            onPick={goTo}
          />
          <div className={styles.from}>
            <Facets label="From" items={facets.services} onPick={(value) => ask(`{service="${value}"}`)} />
            <Facets label="in" items={facets.regions} onPick={(value) => ask(`{region="${value}"}`)} />
            <span className={styles.shown}>
              {visibleEntries.length
                ? `${firstShown + 1} to ${firstShown + shown.length} of ${visibleEntries.length} lines`
                : "No line at this level"}
            </span>
            <span className={styles.moves}>
              <GammaButton size="sm" variant="quiet" disabled={atMs <= rangeBounds.startMs} onClick={() => goTo(atMs - step)}>Earlier</GammaButton>
              <GammaButton size="sm" variant="quiet" disabled={momentMs === null} onClick={() => goTo(atMs + step)}>Later</GammaButton>
              <GammaButton size="sm" variant="quiet" disabled={momentMs === null} onClick={() => goTo(null)}>Latest</GammaButton>
            </span>
          </div>
          <p role="status" className={styles.notice}>{recordedNotice}</p>
          {shown.length ? (
            <LogLines
              lines={shown}
              all={entries}
              openId={openId}
              aroundId={aroundId}
              recordedIds={recordedIds}
              clock={clock.seconds}
              onToggle={(entry) => setOpenId((current) => (current === entry.id ? null : entry.id))}
              onAround={(entry) => setAroundId((current) => (current === entry.id ? null : entry.id))}
              onRecord={(entry) => void recordLogAsEvent(entry)}
            />
          ) : (
            <p className={styles.none}>
              {visibleEntries.length
                ? "Nothing came in before this moment."
                : "No line at this level. The other levels have some."}
            </p>
          )}
        </>
      )}
    </section>
  )
}

/** Where the lines come from, most first. Choosing one asks for it alone. */
function Facets({ label, items, onPick }: { label: string; items: readonly LogFacetCount[]; onPick: (value: string) => void }) {
  const [all, setAll] = useState(false)
  const named = items.filter((item) => item.value)
  if (!named.length) return null
  const visible = all ? named : named.slice(0, FACETS_SHOWN)
  return (
    <span className={styles.facets}>
      <span className={styles.shown}>{label}</span>
      {visible.map((item) => (
        <button key={item.value} type="button" className={styles.facet} onClick={() => onPick(item.value)}>
          {item.value} <span>{item.count}</span>
        </button>
      ))}
      {named.length > visible.length ? (
        <button type="button" className={styles.more} onClick={() => setAll(true)}>
          {named.length - visible.length} more
        </button>
      ) : null}
    </span>
  )
}
