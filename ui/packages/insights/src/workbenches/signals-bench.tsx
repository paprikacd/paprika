import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { GammaButton } from "../gamma/button"
import { evaluateMultiQueryExpression } from "../multi-query"
import { Facts, LineState, Section } from "../page/page"
import { Columns, Field } from "../page/parts"
import { DEFAULT_TARGET_POINTS, queryStep } from "../query-step"
import type { Provider, QueryResult } from "../schema"
import { Note } from "./bench"
import { messageOf, now, type Query } from "./bench-data"
import { PlainLine } from "./plain-line"
import "../lazy-style-boundary.css?benches"
import styles from "./benches.module.css"

const PRESETS = [
  { value: "(A - B) / B * 100", label: "How far A is from B" },
  { value: "A / B", label: "A for each B" },
  { value: "rolling_avg(A, 5)", label: "A, smoothed" },
  { value: "anomaly_zscore(A)", label: "Where A is unusual" },
]
const HOUR = 3600
const figure = (value: number | undefined) => value?.toLocaleString("en-US", { maximumFractionDigits: 2 }) ?? "None"

/** Two signals, from one source or two, put through one sum. */
export function SignalsBench({ providers, query, first, second }: { providers: readonly Provider[]; query: Query; first: string; second: string }) {
  const metrics = providers.filter((provider) => provider.capabilities.includes("metrics"))
  const [sources, setSources] = useState({ A: metrics[0]?.id ?? "", B: metrics[1]?.id ?? metrics[0]?.id ?? "" })
  const [asked, setAsked] = useState({ A: first, B: second })
  const [sum, setSum] = useState(PRESETS[0]!.value)
  const [results, setResults] = useState<Record<string, QueryResult | undefined>>({})
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  const running = useRef<AbortController | null>(null)
  const connected = metrics.length > 0

  const read = useCallback(async () => {
    if (!sources.A || !sources.B) return
    running.current?.abort()
    const controller = new AbortController()
    running.current = controller
    setBusy(true)
    setProblem(null)
    const end = now()
    const ask = (side: "A" | "B") =>
      query({ providerId: sources[side], query: asked[side], kind: "metrics", start: end - HOUR, end, step: queryStep(HOUR, DEFAULT_TARGET_POINTS) }, controller.signal)
    try {
      const [A, B] = await Promise.all([ask("A"), ask("B")])
      if (!controller.signal.aborted) setResults({ A, B })
    } catch (error) {
      if (!controller.signal.aborted) {
        setResults({})
        setProblem(messageOf(error, "The source gave no reason."))
      }
    } finally {
      if (!controller.signal.aborted) setBusy(false)
    }
  }, [query, sources, asked])

  const latest = useRef(read)
  useEffect(() => {
    latest.current = read
  })
  useEffect(() => {
    void Promise.resolve().then(() => latest.current())
    return () => running.current?.abort()
  }, [])

  const answer = useMemo(() => evaluateMultiQueryExpression(sum, results, "Computed"), [sum, results])
  const line = (answer.series[0]?.points ?? []).map((point) => ({ timestampMs: point.timestamp, value: point.value }))
  const has = results.A !== undefined

  if (!connected)
    return (
      <LineState kind="empty" title="No metrics source is connected" className={styles.apart}>
        Two signals can be put together once Paprika reads metrics from somewhere. Connect one under Sources.
      </LineState>
    )

  return (
    <Columns widths="minmax(0, 1fr) minmax(0, 1.4fr)" data-bench="signals">
      <Section title="The two signals">
        <form
          className={styles.signals}
          onSubmit={(event) => {
            event.preventDefault()
            void read()
          }}
        >
          {(["A", "B"] as const).map((side) => (
            <fieldset key={side}>
              <legend>Signal {side}</legend>
              <Field label="Source">
                <select aria-label={`Source of ${side}`} value={sources[side]} onChange={(event) => setSources({ ...sources, [side]: event.target.value })}>
                  {metrics.map((provider) => (
                    <option key={provider.id} value={provider.id}>
                      {provider.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Query">
                <textarea aria-label={`Query of ${side}`} spellCheck={false} value={asked[side]} onChange={(event) => setAsked({ ...asked, [side]: event.target.value })} />
              </Field>
            </fieldset>
          ))}
          <Field label="Put together as">
            <input aria-label="How A and B are put together" className={styles.sum} spellCheck={false} value={sum} onChange={(event) => setSum(event.target.value)} />
          </Field>
          <div className={styles.presets}>
            {PRESETS.map((preset) => (
              <GammaButton key={preset.value} size="sm" variant="quiet" title={preset.value} aria-pressed={preset.value === sum} onClick={() => setSum(preset.value)}>
                {preset.label}
              </GammaButton>
            ))}
          </div>
          <GammaButton type="submit" loading={busy} disabled={!asked.A.trim() || !asked.B.trim()}>
            Read them again
          </GammaButton>
        </form>
      </Section>
      <Section title={<code className={styles.answer}>{sum || "Nothing yet"}</code>} meta="the last hour">
        {problem ? (
          <LineState kind="failed" title="One of them could not be read">
            {problem}
          </LineState>
        ) : !has ? (
          <LineState kind="loading" title="Reading both signals" />
        ) : answer.error ? (
          <p role="alert" className={styles.said} data-failed>
            {answer.error}
          </p>
        ) : (
          <>
            <PlainLine readings={line} height={260} label={`${sum} over the last hour`} />
            {line.length < 2 ? <Note>Only one reading came, so there is no line to draw.</Note> : null}
            <Facts
              className={styles.figures}
              items={[
                { label: "Now", value: figure(answer.summary.latest) },
                { label: "On average", value: figure(answer.summary.mean) },
                { label: "Lowest", value: figure(answer.summary.min) },
                { label: "Highest", value: figure(answer.summary.max) },
                { label: "Unusual readings", value: `${answer.summary.anomalies}, more than two standard deviations away` },
                { label: "Readings lined up", value: answer.alignedTimestamps.length.toLocaleString("en-US") },
              ]}
            />
          </>
        )}
      </Section>
    </Columns>
  )
}
