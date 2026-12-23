"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { BookmarkPlus, Play, Radio, RefreshCw } from "lucide-react"
import type { InsightsClient } from "./client"
import { GammaButton } from "./gamma/button"
import { useWorkspaceOperations } from "./workspace-events-context"
import {
  buildLogHistogram,
  computeLogFacets,
  filterLogEntries,
  synthesizeLogStream,
  type LogEntry,
  type LogLevel,
} from "./log-explorer"
import "./lazy-style-boundary.css?log-explorer-view"
import styles from "./log-explorer-view.module.css"

const QUICK_QUERIES = [
  { label: "All logs", query: "" },
  { label: "Errors only", query: '{level="error"}' },
  { label: "Payments pool", query: '{service="payments"} |= "pool"' },
  { label: "Checkout timeouts", query: '{service="checkout"} |= "deadline"' },
  { label: "GPU KV cache", query: '{service="vllm-inference"}' },
]

export interface LogExplorerViewProps {
  client: InsightsClient
  onClose?: () => void
}

export function LogExplorerView({ client, onClose: _onClose }: LogExplorerViewProps) {
  const { saveEvent } = useWorkspaceOperations()
  const [queryText, setQueryText] = useState("")
  const [windowMinutes, setWindowMinutes] = useState(60)
  const [levelFilter, setLevelFilter] = useState<LogLevel | "all">("all")
  const [liveTail, setLiveTail] = useState(false)
  const [loading, setLoading] = useState(false)
  const [entries, setEntries] = useState<LogEntry[]>([])
  const [rangeBounds, setRangeBounds] = useState(() => {
    const end = Date.now()
    return { startMs: end - 60 * 60_000, endMs: end }
  })
  const [recordedNotice, setRecordedNotice] = useState("")
  const [queryError, setQueryError] = useState<string | null>(null)

  const runQuery = useCallback(
    async (nextQuery = queryText, minutes = windowMinutes) => {
      setLoading(true)
      setQueryError(null)
      const endMs = Date.now()
      const startMs = endMs - minutes * 60_000
      setRangeBounds({ startMs, endMs })
      try {
        if (client.queryLogs) {
          const effectiveQuery = nextQuery.trim() || '{job=~".+"}'
          const fetched = await client.queryLogs({ query: effectiveQuery, startMs, endMs, limit: 120 })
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

  const facets = useMemo(() => computeLogFacets(entries), [entries])
  const histogram = useMemo(
    () => buildLogHistogram(visibleEntries, rangeBounds.startMs, rangeBounds.endMs, 28),
    [visibleEntries, rangeBounds],
  )
  const maxBucket = useMemo(
    () => Math.max(1, ...histogram.map((b) => b.total)),
    [histogram],
  )

  const clockFormat = useMemo(
    () =>
      new Intl.DateTimeFormat(undefined, {
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
        hour12: false,
      }),
    [],
  )

  async function recordLogAsEvent(entry: LogEntry) {
    await saveEvent({
      title: `${entry.service}: ${entry.message.slice(0, 62)}`,
      description: `Recorded from Log Explorer (trace=${entry.traceId ?? "n/a"}, region=${entry.region}). ${entry.message}`,
      category: entry.level === "error" ? "incident" : entry.level === "warn" ? "alert" : "annotation",
      severity: entry.level === "error" ? "critical" : entry.level === "warn" ? "warning" : "info",
      timestamp: entry.timestamp,
      service: entry.service,
      tags: ["log-explorer", entry.level, entry.service],
      source: "manual",
    })
    setRecordedNotice(`Saved "${entry.service}" log as a chart event.`)
  }

  return (
    <section className={styles.page} aria-label="Log explorer">
      <header className={styles.header}>
        <div>
          <h1>Log Explorer</h1>
          <p>
            Search structured application logs with LogQL selectors, inspect severity volume, tail live streams, and pin notable log lines directly onto dashboard charts.
          </p>
        </div>
        <GammaButton
          size="sm"
          variant={liveTail ? "primary" : "secondary"}
          aria-pressed={liveTail}
          onClick={() => setLiveTail((v) => !v)}
        >
          <Radio size={14} /> {liveTail ? "Live tail: On" : "Live tail"}
        </GammaButton>
      </header>

      <form
        className={styles.queryBar}
        onSubmit={(e) => {
          e.preventDefault()
          void runQuery(queryText, windowMinutes)
        }}
      >
        <input
          className={styles.queryInput}
          aria-label="LogQL query"
          placeholder='e.g. {service="payments", level="error"} |= "pool" != "healthz"'
          value={queryText}
          onChange={(e) => setQueryText(e.target.value)}
        />
        <select
          className={styles.select}
          aria-label="Log time range"
          value={String(windowMinutes)}
          onChange={(e) => setWindowMinutes(Number(e.target.value))}
        >
          <option value="15">Last 15m</option>
          <option value="60">Last 1h</option>
          <option value="360">Last 6h</option>
          <option value="1440">Last 24h</option>
        </select>
        <GammaButton size="sm" variant="primary" type="submit" disabled={loading}>
          <Play size={13} /> {loading ? "Querying…" : "Run query"}
        </GammaButton>
        <GammaButton
          size="sm"
          variant="quiet"
          type="button"
          aria-label="Refresh logs"
          onClick={() => void runQuery(queryText, windowMinutes)}
        >
          <RefreshCw size={13} />
        </GammaButton>
      </form>

      <div className={styles.chipRow} role="group" aria-label="Quick log queries">
        {QUICK_QUERIES.map((preset) => (
          <button
            key={preset.label}
            type="button"
            className={styles.chip}
            data-active={queryText === preset.query}
            onClick={() => {
              setQueryText(preset.query)
              void runQuery(preset.query, windowMinutes)
            }}
          >
            {preset.label}
          </button>
        ))}
        {recordedNotice && (
          <span role="status" style={{ marginLeft: "auto", fontSize: 12, color: "var(--gamma-status-ok, #4b9864)" }}>
            {recordedNotice}
          </span>
        )}
      </div>

      {queryError && (
        <p role="alert" style={{ margin: 0, fontSize: 12, color: "var(--gamma-status-critical)" }}>
          {queryError}
        </p>
      )}

      <div className={styles.histogramCard}>
        <div className={styles.histogramTop}>
          <strong>
            Log volume · {visibleEntries.length} matching lines
          </strong>
          <div className={styles.levelFilters} role="group" aria-label="Filter logs by severity">
            <button
              type="button"
              className={styles.levelBtn}
              data-active={levelFilter === "all"}
              onClick={() => setLevelFilter("all")}
            >
              All ({entries.length})
            </button>
            {(["error", "warn", "info", "debug"] as LogLevel[]).map((lvl) => (
              <button
                key={lvl}
                type="button"
                className={styles.levelBtn}
                data-active={levelFilter === lvl}
                onClick={() => setLevelFilter(levelFilter === lvl ? "all" : lvl)}
              >
                <span
                  className={styles.dot}
                  style={{
                    background:
                      lvl === "error"
                        ? "var(--gamma-status-critical)"
                        : lvl === "warn"
                          ? "var(--gamma-status-warning)"
                          : lvl === "info"
                            ? "var(--gamma-status-info)"
                            : "var(--gamma-muted)",
                  }}
                />
                {lvl} ({facets.levels[lvl]})
              </button>
            ))}
          </div>
        </div>
        <svg
          viewBox="0 0 700 68"
          width="100%"
          height="68"
          role="img"
          aria-label="Log volume histogram by severity"
          style={{ display: "block" }}
        >
          {histogram.map((bucket, idx) => {
            const barW = 700 / histogram.length - 3
            const x = idx * (700 / histogram.length) + 1.5
            const scale = (n: number) => (n / maxBucket) * 58
            const hErr = scale(bucket.error)
            const hWarn = scale(bucket.warn)
            const hInfo = scale(bucket.info)
            const hDebug = scale(bucket.debug)
            let y = 64
            const segments = [
              { h: hDebug, fill: "var(--gamma-muted)" },
              { h: hInfo, fill: "var(--gamma-status-info)" },
              { h: hWarn, fill: "var(--gamma-status-warning)" },
              { h: hErr, fill: "var(--gamma-status-critical)" },
            ]
            return (
              <g key={bucket.startMs}>
                {segments.map((seg, sIdx) => {
                  if (seg.h <= 0.4) return null
                  y -= seg.h
                  return (
                    <rect
                      key={sIdx}
                      x={x}
                      y={y}
                      width={Math.max(2, barW)}
                      height={seg.h}
                      rx={1}
                      fill={seg.fill}
                      fillOpacity={0.85}
                    />
                  )
                })}
              </g>
            )
          })}
        </svg>
      </div>

      <div className={styles.layout}>
        <aside className={styles.facets} aria-label="Log facets">
          <div className={styles.facetGroup}>
            <h3>Services</h3>
            {facets.services.map((item) => (
              <button
                key={item.value}
                type="button"
                className={styles.facetItem}
                onClick={() => {
                  const next = `{service="${item.value}"}`
                  setQueryText(next)
                  void runQuery(next, windowMinutes)
                }}
              >
                <span>{item.value}</span>
                <span style={{ color: "var(--gamma-muted)", fontVariantNumeric: "tabular-nums" }}>
                  {item.count}
                </span>
              </button>
            ))}
          </div>
          <div className={styles.facetGroup}>
            <h3>Regions</h3>
            {facets.regions.map((item) => (
              <button
                key={item.value}
                type="button"
                className={styles.facetItem}
                onClick={() => {
                  const next = `{region="${item.value}"}`
                  setQueryText(next)
                  void runQuery(next, windowMinutes)
                }}
              >
                <span>{item.value}</span>
                <span style={{ color: "var(--gamma-muted)", fontVariantNumeric: "tabular-nums" }}>
                  {item.count}
                </span>
              </button>
            ))}
          </div>
        </aside>

        <div className={styles.logStream} role="region" aria-label="Log lines">
          {visibleEntries.length === 0 ? (
            <p style={{ padding: 20, margin: 0, fontSize: 13, color: "var(--gamma-muted)" }}>
              No log lines match your current selector and severity filter.
            </p>
          ) : (
            visibleEntries.slice(0, 80).map((entry) => (
              <details key={entry.id} className={styles.logRow}>
                <summary className={styles.logSummary}>
                  <span className={styles.ts}>{clockFormat.format(new Date(entry.timestampMs))}</span>
                  <span className={styles.levelBadge} data-level={entry.level}>
                    {entry.level}
                  </span>
                  <span className={styles.serviceCell}>{entry.service}</span>
                  <span className={styles.messageCell}>{entry.message}</span>
                  <span className={styles.ts}>
                    {entry.durationMs !== undefined ? `${entry.durationMs}ms` : entry.region}
                  </span>
                </summary>
                <div className={styles.expandedBody}>
                  <div className={styles.attrGrid}>
                    <span className={styles.attrChip}>timestamp={entry.timestamp}</span>
                    <span className={styles.attrChip}>region={entry.region}</span>
                    {entry.traceId && <span className={styles.attrChip}>trace_id={entry.traceId}</span>}
                    {entry.statusCode && <span className={styles.attrChip}>status={entry.statusCode}</span>}
                    {Object.entries(entry.attributes).map(([k, v]) => (
                      <span key={k} className={styles.attrChip}>
                        {k}={String(v)}
                      </span>
                    ))}
                  </div>
                  <div>
                    <GammaButton
                      size="sm"
                      variant="secondary"
                      onClick={() => void recordLogAsEvent(entry)}
                    >
                      <BookmarkPlus size={13} /> Mark as chart event
                    </GammaButton>
                  </div>
                </div>
              </details>
            ))
          )}
        </div>
      </div>
    </section>
  )
}
