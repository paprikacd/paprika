import { lazy, Suspense, useEffect, useId, useRef, useState, type CSSProperties } from "react"
import { ScanSearch, X } from "lucide-react"
import type { InsightsClient, MetricSeriesMetadata, ProviderMetadata } from "./client"
import { GammaButton } from "./gamma/button"
import { lockBodyScroll } from "./gamma/scroll-lock"
import { usePortalContainer } from "./platform/portal-container"
import "./lazy-style-boundary.css?metric-inspector"
import styles from "./metric-inspector.module.css"
import { activeElementFrom, focusLeftWith } from "./platform/dom-root"

const MetricInspectorCompare = lazy(() =>
  import("./metric-inspector-compare").then((module) => ({ default: module.MetricInspectorCompare })),
)

interface InspectionProps {
  client?: InsightsClient
  providerId: string
  metric: string
  labels: string[]
  labelsLoading: boolean
  labelsUnavailable: boolean
  labelsTruncated: boolean
  canAddFilter: boolean
  onAddFilter: (label: string, value: string) => void
  /** Shows the word beside the icon, where there is room for it. */
  named?: boolean
}

const VALUES_SHOWN = 12
const FILTERABLE_LABEL = /^[a-zA-Z_][a-zA-Z0-9_]*$/

interface LabelValues {
  values?: string[]
  /** There are more values than these. */
  more: boolean
  error: boolean
}

/** A label's values: the ones the series sample already lists, or a look at the source for them. */
function useLabelValues(client: InsightsClient | undefined, providerId: string, metric: string, name: string | undefined, known: MetricSeriesMetadata["labels"][number] | undefined, waiting: boolean): LabelValues {
  const [state, setState] = useState<{ name: string; data?: ProviderMetadata; error?: boolean }>()
  const listed = !!known
  useEffect(() => {
    if (!name || listed || waiting || !client) return
    const controller = new AbortController()
    client.metadata(providerId, { kind: "values", label: name, metric }, controller.signal)
      .then((data) => { if (!controller.signal.aborted) setState({ name, data }) })
      .catch(() => { if (!controller.signal.aborted) setState({ name, error: true }) })
    return () => controller.abort()
  }, [client, providerId, metric, name, listed, waiting])
  if (known) return { values: known.values, more: !!known.valuesTruncated, error: false }
  const current = state?.name === name ? state : undefined
  const values = current?.data?.values
  return { values: values?.slice(0, VALUES_SHOWN), more: !!current?.data?.truncated || (values?.length ?? 0) > VALUES_SHOWN, error: !!current?.error }
}

/** The metric's series as one line that splits into the values of a label. */
function MetricFan({ figure, name, split, found, rest, disabled, onChoose }: {
  figure: string
  name?: string
  split?: string
  found: LabelValues
  /** How many values are not drawn, where that is known. */
  rest?: string
  disabled: boolean
  onChoose: (value: string) => void
}) {
  const values = found.values ?? []
  const rows = Math.max(1, values.length + (rest ? 1 : 0))
  const middle = rows * 5
  return (
    <div className={styles.fan} style={{ "--rows": rows } as CSSProperties}>
      <div className={styles.trunk}>
        <p><strong>{figure}</strong><span>Stored series · last 24h</span></p>
        <i aria-hidden="true" />
        <div>
          {split ? <h3>{split}</h3> : null}
          {values.length ? <span>{disabled ? "The builder supports up to 20 filters. Remove one to add another." : "Choose a value to keep only its series."}</span> : null}
        </div>
      </div>
      <svg className={styles.branches} viewBox={`0 0 100 ${rows * 10}`} preserveAspectRatio="none" aria-hidden="true">
        {Array.from({ length: rows }, (_, row) => (
          <path key={row} className={row < values.length ? styles.branch : styles.faint} d={`M0 ${middle}C45 ${middle} 40 ${row * 10 + 5} 100 ${row * 10 + 5}`} />
        ))}
      </svg>
      <ul role="list" className={styles.ends} aria-label={name ? `Values of ${name}` : undefined}>
        {values.map((value) => (
          <li key={value}>
            <button
              type="button"
              disabled={disabled || !name || !FILTERABLE_LABEL.test(name)}
              title={`Add filter ${name} = ${JSON.stringify(value)}`}
              aria-label={`Filter ${name} = ${JSON.stringify(value)}`}
              onClick={() => onChoose(value)}
            >
              {value || '""'}
            </button>
          </li>
        ))}
        {rest ? <li className={styles.rest}>{rest}</li> : null}
        {!values.length && !rest ? (
          <li className={styles.rest} role="status">
            {!name ? "No label to split it by." : found.error ? "Values unavailable. You can still enter a filter manually." : found.values ? "No displayable values in this sample." : "Loading label values…"}
          </li>
        ) : null}
      </ul>
    </div>
  )
}

function Inspection({
  client,
  providerId,
  metric,
  labels,
  labelsLoading,
  labelsUnavailable,
  labelsTruncated,
  canAddFilter,
  onAddFilter,
  mode,
}: InspectionProps & { mode: "labels" | "compare" }) {
  const [attempt, setAttempt] = useState(0)
  const [state, setState] = useState<{ key: string; data?: MetricSeriesMetadata; error?: boolean }>()
  const [picked, setPicked] = useState<string>()
  const key = `${providerId}\0${metric}\0${attempt}`
  useEffect(() => {
    if (!client) return
    const controller = new AbortController()
    client.metadata(providerId, { kind: "series", metric }, controller.signal)
      .then((data) => {
        if (!controller.signal.aborted) setState({ key, data: data.series, error: !data.series })
      })
      .catch(() => { if (!controller.signal.aborted) setState({ key, error: true }) })
    return () => controller.abort()
  }, [client, providerId, metric, key])
  const current = state?.key === key ? state : undefined
  const stats = current?.data
  const counts = new Map(stats?.labels.map((label) => [label.name, label]))
  const names = [...new Set([...labels, ...counts.keys()])]
    .filter((name) => name !== "__name__")
    .sort((a, b) => (counts.get(b)?.cardinality ?? -1) - (counts.get(a)?.cardinality ?? -1) || a.localeCompare(b))
  // Opens on the label that splits the metric most while every value still fits.
  const name = picked && names.includes(picked)
    ? picked
    : names.find((item) => (counts.get(item)?.cardinality ?? Infinity) <= VALUES_SHOWN) ?? names[0]
  const known = name === undefined ? undefined : counts.get(name)
  const found = useLabelValues(client, providerId, metric, mode === "labels" ? name : undefined, known, !current)
  if (mode === "compare") {
    return (
      <Suspense fallback={<p className={styles.note} role="status">Loading cardinality comparison…</p>}>
        <MetricInspectorCompare
          providerId={providerId}
          metric={metric}
          stats={stats}
          loading={!current}
          onRefreshLive={() => setAttempt((value) => value + 1)}
        />
      </Suspense>
    )
  }
  const least = stats?.truncated ? "≥ " : ""
  const left = known ? known.cardinality - (found.values?.length ?? 0) : 0
  const date = (seconds: number) => new Date(seconds * 1000).toLocaleString()
  return <>
    {!current && <p className={styles.note} role="status">Loading cardinality…</p>}
    {current?.error && <div className={styles.failure} role="status"><p>Cardinality unavailable. Available labels and their values can still be explored.</p><GammaButton size="sm" onClick={() => setAttempt((value) => value + 1)}>Retry cardinality</GammaButton></div>}
    <MetricFan
      figure={stats ? `${least}${stats.count.toLocaleString()}` : "—"}
      name={name}
      split={name && known ? `${name} splits it ${least}${known.cardinality.toLocaleString()} ${known.cardinality === 1 ? "way" : "ways"}` : name}
      found={found}
      rest={left > 0 && found.values ? `and ${least}${left.toLocaleString()} more` : undefined}
      disabled={!canAddFilter}
      onChoose={(value) => { if (name) onAddFilter(name, value) }}
    />
    {found.more && <p className={styles.note}>Showing up to 12 short values. More values may be available in the filter picker.</p>}
    {names.length ? (
      <div role="group" aria-label="Labels, by how many values each has" className={styles.labels}>
        {names.map((item) => {
          const count = counts.get(item)
          return (
            <button key={item} type="button" aria-pressed={item === name} onClick={() => setPicked(item)}>
              <span>{item}</span>
              <strong>{count ? `${least}${count.cardinality.toLocaleString()}` : "—"}</strong>
            </button>
          )
        })}
      </div>
    ) : (
      <p className={styles.note}>{labelsLoading && !stats ? "Loading available labels…" : labelsUnavailable && !stats ? "Label discovery is unavailable. Enter label names manually in the builder." : "No labels found for this metric in the discovery window."}</p>
    )}
    <div className={styles.notes}>
      {stats?.sample && <p>Example metadata for the sample workspace.</p>}
      {stats?.truncated && <p>Partial discovery: series and cardinalities are lower bounds from up to {stats.limit.toLocaleString()} returned series, not global active-series counts.</p>}
      {(labelsTruncated || stats?.labelsTruncated) && <p>The label list is limited. Other labels may be available in the filter picker.</p>}
      <p>
        Each figure is the number of distinct values of that label in the returned series. The 24-hour window is approximate and may include inactive series.
        {stats ? ` Counted from ${date(stats.start)} to ${date(stats.end)}.` : ""}
      </p>
    </div>
  </>
}

/** What the source says the metric is. Best effort: without it the name stands alone. */
function MetricMeaning({ client, providerId, metric }: Pick<InspectionProps, "client" | "providerId" | "metric">) {
  const [info, setInfo] = useState<ProviderMetadata["metricInfo"]>()
  useEffect(() => {
    if (!client) return
    const controller = new AbortController()
    client.metadata(providerId, { kind: "metric_metadata", metric }, controller.signal)
      .then((data) => { if (!controller.signal.aborted) setInfo(data?.metricInfo) })
      .catch(() => { /* The labels and counts below do not need it. */ })
    return () => controller.abort()
  }, [client, providerId, metric])
  if (!info?.help && !info?.type) return null
  const kind = info.type && info.type !== "unknown" ? `A ${info.type}${info.unit ? `, in ${info.unit}` : ""}.` : ""
  return <p>{info.help ? `${info.help.replace(/\.?\s*$/, ".")} ` : ""}{kind}</p>
}

export function MetricInspector(props: InspectionProps) {
  const [open, setOpen] = useState(false)
  const [mode, setMode] = useState<"labels" | "compare">("labels")
  const id = useId()
  const dialog = useRef<HTMLDialogElement>(null)
  const close = useRef<HTMLButtonElement>(null)
  const valid = /^[a-zA-Z_:][a-zA-Z0-9_:]{0,255}$/.test(props.metric)
  const scrollRoot = usePortalContainer()
  useEffect(() => {
    const element = dialog.current
    if (!open || !element) return
    const opener = activeElementFrom(element)
    element.showModal()
    close.current?.focus()
    const unlock = lockBodyScroll(scrollRoot)
    return () => {
      const restore = focusLeftWith(element)
      element.close()
      unlock()
      if (restore && opener instanceof HTMLElement && opener.isConnected) opener.focus()
    }
  }, [open, scrollRoot])
  return <>
    <GammaButton size="sm" iconOnly={!props.named} variant="quiet" aria-label="Inspect metric" title={valid ? "Inspect metric labels and cardinality" : "Choose a metric to inspect its labels and cardinality"} disabled={!props.client || !valid} onClick={() => { setMode("labels"); setOpen(true) }}>
      {props.named ? "Inspect" : <ScanSearch size={16} aria-hidden="true" />}
    </GammaButton>
    <dialog ref={dialog} className={styles.dialog} data-compare={mode === "compare" ? "true" : undefined} aria-labelledby={`${id}-title`}
      onKeyDown={(event) => event.stopPropagation()}
      onCancel={(event) => { event.preventDefault(); setOpen(false) }}>
      {open && <>
        <header className={styles.header}>
          <div>
            <h2 id={`${id}-title`}>{props.metric}</h2>
            <MetricMeaning key={`${props.providerId}\0${props.metric}`} client={props.client} providerId={props.providerId} metric={props.metric} />
          </div>
          <GammaButton ref={close} size="sm" iconOnly variant="quiet" aria-label="Close metric inspector" onClick={() => setOpen(false)}><X size={18} aria-hidden="true" /></GammaButton>
        </header>
        <div className={styles.modes} role="group" aria-label="Metric inspector view">
          <button type="button" aria-pressed={mode === "labels"} onClick={() => setMode("labels")}>Labels</button>
          <button type="button" aria-pressed={mode === "compare"} onClick={() => setMode("compare")}>Compare snapshots</button>
        </div>
        <Inspection key={`${props.providerId}\0${props.metric}`} {...props} mode={mode} onAddFilter={(label, value) => { props.onAddFilter(label, value); setOpen(false) }} />
      </>}
    </dialog>
  </>
}
