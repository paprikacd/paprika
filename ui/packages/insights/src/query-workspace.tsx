import { useRef, useState } from "react"
import type { InsightsClient } from "./client"
import { useMetadata } from "./query-builder"
import "./lazy-style-boundary.css?query-builder"
import styles from "./query-builder.module.css"

export type QueryMode = "builder" | "code"

const MODES: { value: QueryMode; label: string }[] = [
  { value: "code", label: "Code" },
  { value: "builder", label: "Builder" },
]
const METRICS_SHOWN = 8
const LABELS_SHOWN = 10
const VALUES_SHOWN = 6

/** Whether the question is typed, or put together from its words. */
export function QueryModeTabs({ id, value, onChange }: { id: string; value: QueryMode; onChange: (mode: QueryMode) => void }) {
  const tabs = useRef<Partial<Record<QueryMode, HTMLButtonElement | null>>>({})
  return (
    <div role="tablist" aria-label="Query editor mode" className={styles.modes}>
      {MODES.map((mode) => (
        <button
          key={mode.value}
          ref={(element) => { tabs.current[mode.value] = element }}
          type="button"
          role="tab"
          id={`${id}-${mode.value}-tab`}
          aria-selected={value === mode.value}
          aria-controls={`${id}-${mode.value}`}
          tabIndex={value === mode.value ? 0 : -1}
          onClick={() => onChange(mode.value)}
          onKeyDown={(event) => {
            if (event.key !== "ArrowRight" && event.key !== "ArrowLeft") return
            event.preventDefault()
            const next = mode.value === "code" ? "builder" : "code"
            onChange(next)
            tabs.current[next]?.focus()
          }}
        >
          {mode.label}
        </button>
      ))}
    </div>
  )
}

/** A few metrics to start from; the field above finds the rest. */
export function QueryShortlist({ values, truncated, onChoose }: { values: readonly string[]; truncated: boolean; onChoose: (metric: string) => void }) {
  if (!values.length) return null
  const shown = values.slice(0, METRICS_SHOWN)
  return (
    <div>
      <ul role="list" className={styles.shortlist} aria-label="Some metrics">
        {shown.map((value) => (
          <li key={value}>
            <button type="button" title={value} onClick={() => onChoose(value)}>{value}</button>
          </li>
        ))}
      </ul>
      {values.length > shown.length ? (
        <p className={styles.hint}>{shown.length} of {truncated ? "at least " : ""}{values.length.toLocaleString()} metrics.</p>
      ) : null}
    </div>
  )
}

/** The chosen metric's labels, and one label's values. Choosing a value keeps only the series that have it. */
export function QueryLabels({
  client,
  providerId,
  metric,
  labels,
  disabled,
  onFilter,
}: {
  client?: InsightsClient
  providerId: string
  metric: string
  labels: readonly string[]
  disabled: boolean
  onFilter: (label: string, value: string) => void
}) {
  const [chosen, setChosen] = useState<string>()
  const [all, setAll] = useState(false)
  const names = labels.filter((label) => label !== "__name__")
  const values = useMetadata(client, providerId, "values", chosen, metric)
  if (!names.length) return null
  const shown = all ? names : names.slice(0, LABELS_SHOWN)
  return (
    <div className={styles.labels}>
      <p className={styles.hint}>Its labels. Choose one to see its values.</p>
      <div role="group" aria-label="Labels of the metric" className={styles.labelNames}>
        {shown.map((name) => (
          <button key={name} type="button" aria-pressed={name === chosen} onClick={() => setChosen(name === chosen ? undefined : name)}>{name}</button>
        ))}
        {names.length > shown.length ? <button type="button" onClick={() => setAll(true)}>{names.length - shown.length} more</button> : null}
      </div>
      {chosen ? (
        <div>
          <p className={styles.hint}>
            {values.loading ? `Reading the values of ${chosen}…` : values.error ? `The values of ${chosen} are not available.` : `Values of ${chosen}. Choose one to keep only its series.`}
          </p>
          <ul role="list" className={styles.shortlist}>
            {values.values.slice(0, VALUES_SHOWN).map((value) => (
              <li key={value}>
                <button type="button" disabled={disabled} title={`${chosen} = ${value}`} aria-label={`Keep only ${chosen} ${value || "empty"}`} onClick={() => onFilter(chosen, value)}>{value || '""'}</button>
              </li>
            ))}
          </ul>
          {values.values.length > VALUES_SHOWN ? <p className={styles.hint}>{VALUES_SHOWN} of {values.truncated ? "at least " : ""}{values.values.length}. A label filter below finds the rest.</p> : null}
        </div>
      ) : null}
    </div>
  )
}
