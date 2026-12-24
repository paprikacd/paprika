import { useState, type CSSProperties } from "react"
import { GammaButton } from "./gamma/button"
import { GammaInput } from "./gamma/input"
import { GammaSelect } from "./gamma/select"
import { emptyTraceFilters, traceFilterError, traceSearchQuery, type TraceFilters } from "./trace-search"
import styles from "./trace-search.module.css"

export function TraceFilterFields({ value, onChange }: { value: TraceFilters; onChange: (value: TraceFilters) => void }) {
  return <>
    <label>Span status<GammaSelect size="sm" aria-label="Span status" value={value.status} onValueChange={status => onChange({ ...value, status })}
      options={[{ value: "", label: "Any status" }, { value: "error", label: "Error" }, { value: "ok", label: "OK" }]} /></label>
    <label>HTTP code<GammaInput size="sm" placeholder="503 or 5xx" maxLength={3} value={value.http} onChange={e => onChange({ ...value, http: e.target.value })} /></label>
    <label>Min trace duration (ms)<GammaInput size="sm" inputMode="decimal" maxLength={18} value={value.minMs} onChange={e => onChange({ ...value, minMs: e.target.value })} /></label>
    <label>Max trace duration (ms)<GammaInput size="sm" inputMode="decimal" maxLength={18} value={value.maxMs} onChange={e => onChange({ ...value, maxMs: e.target.value })} /></label>
  </>
}

export function TempoTraceSearch({ onChange }: { onChange: (query: string) => void }) {
  const [filters, setFilters] = useState(emptyTraceFilters)
  const [service, setService] = useState("")
  const [operation, setOperation] = useState("")
  const error = traceFilterError(filters)
  const query = error ? "" : traceSearchQuery(filters, service, operation)
  return <details className={styles.disclosure}>
    <summary>Build a trace search</summary>
    <div className={styles.fields}>
      <label>Service name<GammaInput size="sm" value={service} maxLength={128} onChange={e => setService(e.target.value)} /></label>
      <label>Span name<GammaInput size="sm" value={operation} maxLength={256} onChange={e => setOperation(e.target.value)} /></label>
      <TraceFilterFields value={filters} onChange={setFilters} />
    </div>
    {error ? <p role="alert">{error}</p> : <pre className={styles.expression} aria-label="Generated TraceQL">{query}</pre>}
    <GammaButton size="sm" disabled={!!error} onClick={() => onChange(query)}>Use generated TraceQL</GammaButton>
  </details>
}

/** The same search as a sentence with blanks in it, for a view that asks about requests. */
export function TraceSearchSentence({ onChange }: { onChange: (query: string) => void }) {
  const [filters, setFilters] = useState(emptyTraceFilters)
  const [service, setService] = useState("")
  const [operation, setOperation] = useState("")
  const error = traceFilterError(filters)
  const query = error ? "" : traceSearchQuery(filters, service, operation)
  const set = (patch: Partial<TraceFilters>) => setFilters({ ...filters, ...patch })
  const blank = (value: string, empty: number) => ({ "--letters": Math.min(32, Math.max(empty, value.length)) }) as CSSProperties
  return <div className={styles.sentence} role="group" aria-label="Build a trace search">
    <span>Requests to</span>
    <input aria-label="Service name" placeholder="any service" style={blank(service, 10)} value={service} maxLength={128} onChange={e => setService(e.target.value)} />
    <span>over</span>
    <input aria-label="Min trace duration (ms)" placeholder="any" inputMode="decimal" maxLength={18} style={blank(filters.minMs, 4)} value={filters.minMs} onChange={e => set({ minMs: e.target.value })} />
    <span>ms, up to</span>
    <input aria-label="Max trace duration (ms)" placeholder="any" inputMode="decimal" maxLength={18} style={blank(filters.maxMs, 4)} value={filters.maxMs} onChange={e => set({ maxMs: e.target.value })} />
    <span>ms, with</span>
    <select aria-label="Span status" value={filters.status} onChange={e => set({ status: e.target.value })}>
      <option value="">any result</option><option value="error">an error</option><option value="ok">no error</option>
    </select>
    <span>and code</span>
    <input aria-label="HTTP code" placeholder="any" maxLength={3} style={blank(filters.http, 4)} value={filters.http} onChange={e => set({ http: e.target.value })} />
    <span>touching</span>
    <input aria-label="Span name" placeholder="any step" style={blank(operation, 8)} value={operation} maxLength={256} onChange={e => setOperation(e.target.value)} />
    <GammaButton size="sm" disabled={!!error} title={query || undefined} onClick={() => onChange(query)}>Use generated TraceQL</GammaButton>
    {error ? <p role="alert">{error}</p> : null}
  </div>
}
