"use client"

import { useCallback, useMemo, useState } from "react"
import { GammaButton } from "./gamma/button"
import { GammaInput } from "./gamma/input"
import { TraceFetcherProvider } from "./trace-fetcher"
import { TraceList } from "./renderers/trace-list"
import { TraceFilterFields } from "./trace-search-controls"
import { emptyTraceFilters, matchesRecording, recordingSummary, traceFilterError } from "./trace-search"
import type { Dashboard, QueryResult } from "./schema"
import { recordNumberText } from "./units"
import styles from "./trace-waterfall.module.css"
import searchStyles from "./trace-search.module.css"

/**
 * A status code, process id or exit code names something rather than counting it, so its whole number is shown as
 * stored: no grouping and no decimals, as identifier columns are (units.ts recordNumberText).
 */
function identifierText(value: number | undefined): string | undefined {
  return value === undefined ? undefined : `${value}`
}

export function CapturedTrace({ capture, editing = false }: { capture: NonNullable<Dashboard["traceCapture"]>; editing?: boolean }) {
  const captures = useMemo(() => Array.isArray(capture) ? capture : [capture], [capture])
  const rows = useMemo(() => captures.map(item => ({ item, summary: recordingSummary(item) }))
    .sort((a, b) => b.summary.startTime - a.summary.startTime), [captures])
  const [search, setSearch] = useState("")
  const [filters, setFilters] = useState(emptyTraceFilters)
  const [from, setFrom] = useState("")
  const [before, setBefore] = useState("")
  const start = from ? new Date(from).getTime() : -Infinity
  const end = before ? new Date(before).getTime() : Infinity
  const error = traceFilterError(filters) || (start >= end ? "End time must be later than start time." : "")
  const active = !!(search || from || before || Object.values(filters).some(Boolean))
  const traces = useMemo(() => error ? [] : rows.filter(({ item, summary }) =>
    matchesRecording(item, summary, filters, search, start, end)).map(row => row.summary),
  [rows, filters, search, start, end, error])
  const fetchTrace = useCallback(async (id: string): Promise<QueryResult> => {
    const item = captures.find(candidate => candidate.traceId === id)
    if (!item) throw new Error("This recorded trace is unavailable.")
    return { spans: item.spans.map(({ httpStatus, processId, probeOutcome, exitCode, statusWrite, readiness, desiredPods, reconcileWake, ...span }) => ({
      ...span,
      attributes: Object.entries({
        "http.response.status_code": identifierText(httpStatus),
        "process.pid": identifierText(processId),
        "paprika.probe.outcome": probeOutcome,
        "process.exit.code": identifierText(exitCode),
        "paprika.pod.status_write": statusWrite,
        "paprika.pod.readiness": readiness,
        "paprika.pods.desired": desiredPods === undefined ? undefined : recordNumberText(desiredPods, "", "paprika.pods.desired"),
        "paprika.reconcile.wake": reconcileWake,
      }).flatMap(([key, value]) => value === undefined ? [] : [{ key, value }]),
    })) }
  }, [captures])
  function clear() {
    setSearch("")
    setFilters(emptyTraceFilters)
    setFrom("")
    setBefore("")
  }
  return <section aria-label="Recorded traces" className={styles.capture}>
    <h2>Recorded traces</h2>
    <div className={searchStyles.toolbar}>
      <GammaInput type="search" size="sm" aria-label="Search recorded traces" placeholder="Search runs, services, spans or IDs" maxLength={256} value={search} onChange={e => setSearch(e.target.value)} />
      <span className={searchStyles.count} role="status">{traces.length} of {rows.length} {rows.length === 1 ? "trace" : "traces"}</span>
      {active && <GammaButton size="sm" variant="quiet" onClick={clear}>Clear filters</GammaButton>}
    </div>
    <details className={searchStyles.disclosure}>
      <summary>Filter recorded traces</summary>
      <div className={searchStyles.fields}>
        <TraceFilterFields value={filters} onChange={setFilters} />
        <label>Started from (local time)<GammaInput size="sm" type="datetime-local" step="1" value={from} onChange={e => setFrom(e.target.value)} /></label>
        <label>Started before (local time)<GammaInput size="sm" type="datetime-local" step="1" value={before} onChange={e => setBefore(e.target.value)} /></label>
      </div>
    </details>
    <TraceFetcherProvider fetchTrace={fetchTrace}>
      <TraceList widget={{ title: "Recorded sandbox runs" }} traces={traces}
        initialTraceId={editing ? undefined : captures.find(item => item.openOnLoad)?.traceId}
        emptyState={error ? <p role="alert">{error}</p> : <p>No recorded traces match these filters.</p>} />
    </TraceFetcherProvider>
  </section>
}
