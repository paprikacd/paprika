import { useState } from "react"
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
